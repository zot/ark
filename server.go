package ark

// CRC: crc-Server.md | Seq: seq-server-startup.md, seq-reconcile.md, seq-file-change.md

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	lua "github.com/yuin/gopher-lua"
	"github.com/zot/frictionless/applink"
	"github.com/zot/frictionless/flib"
	"github.com/zot/microfts2"
	"github.com/zot/ui-engine/cli"
)

// Server is an HTTP server on a Unix domain socket.
type Server struct {
	db                 *DB
	listener           net.Listener
	shuttingDown       atomic.Bool // R3778: set once by gracefulShutdown before it closes the listener, so the serve loop waits for the teardown instead of returning
	pidPath            string
	noScan             bool
	uiRuntime          *flib.Runtime
	updates            *UpdateBridge // R3540: the UI's requested-update runs; nil if os.Executable failed
	watcher            *fsnotify.Watcher
	ignoredPaths       map[string]struct{} // negative cache: non-indexable paths; watch loop only, cleared by takeConfig (R3868)
	watchConfig        *Config             // the watch loop's own copy, which classifies its events (R3867)
	configHandoff      chan *Config        // where installConfig leaves each new Config for the watch loop (R3866)
	indexingMu         sync.Mutex
	indexingSources    []string // source dirs currently being indexed
	uiPort             int      // HTTP port the ui-engine is listening on (0 if not started)
	uiPortTaken        int      // R3953: port the UI wanted and could not have (fallback or refusal), else 0
	sessionsMu         sync.Mutex
	sessions           map[string]*Session // R641: named sessions, autocreated on demand
	pubsub             *PubSub             // R799: subscription registry
	scheduler          *EventScheduler     // R805: time-based event queue
	librarian          *Librarian          // local embedding work and the related-tags lookup
	embedding          bool                // R3416: re-entrancy guard for the post-reconcile embed pass; read/set on the DB actor only
	curation           *Curation           // R2355: Go-owned curation workshop state; sys.curation in Lua
	recallWatcher      *RecallWatcher      // R2687: ambient simple-recall subsystem; nil when [recall].enabled is false
	recallAgentBuilder *RecallAgentBuilder // R2754, R2755-R2758: curation + result doc builders; in-flight per-fire state

	// R3579, R3580: files stored between reconciles, embedded by a limited pass
	// once quiet. embedHeld collects a due set that found a pass already
	// running; embedFullPending records a full pass that found the same. All
	// three are DB-actor state, like embedding.
	embedWait        embedDebounce
	embedHeld        map[string]struct{}
	embedFullPending bool

	// Bloodhound-CLI orchestrator drain tube (S1). The luhmannOwner lease
	// keeps exactly one session draining `ark luhmann next`; nextQueue is the
	// watcher→Luhmann handoff of curation tasks + supervisor directives. Both
	// are in-memory server state — a bounce clears them (R3012, R3011).
	luhmannMu    sync.Mutex // R3012, R3145, R3321: guards luhmannOwner + the lease liveness pair + luhmannDrain + eventOwner/eventPumpCancel
	luhmannOwner string     // R3012: session holding the Luhmann seat; "" when unowned
	// R3321: the seat lease is held by the drain, not by a timer. luhmannActive
	// counts the owner's in-flight `next` calls — the server is the party
	// blocking on them, so a non-zero count is proof of life and a cancelled
	// request is proof of death. luhmannLiveUntil carries the lease through the
	// gap between calls, while the orchestrator is away doing work `next` just
	// handed it; it is the zero time when the last call was cancelled, because
	// then there is nobody to come back.
	luhmannActive    int
	luhmannLiveUntil time.Time
	// R3578: the seat has one drain. luhmannDrain is the supersede signal of the
	// newest claimed `next` call; the next claim closes it, so an older call —
	// an orphan from a stopped session, or a displaced owner's — stands down
	// instead of competing for nextQueue. Nil when nothing is draining.
	luhmannDrain chan struct{}

	nextQueue   chan LuhmannWork // R3011: curation tasks + supervisor directives for `next`
	sendCounter atomic.Uint64    // R3131: monotonic nonce source for `ark luhmann send`; a bounce resets it

	// R3145, R3148: Frictionless event routing. eventOwner shares luhmannMu
	// with the seat rather than taking a lock of its own — the two are
	// lifecycle-coupled (routing clears on a seat change), so one lock keeps
	// the invariant "eventOwner is empty or equals luhmannOwner" indivisible.
	eventOwner      string             // R3145: session owning event routing; "" when unowned
	eventPumpCancel context.CancelFunc // R3145: stops the running pump; nil when none runs
	uiMux           *http.ServeMux     // R3146: the mux flib registered /wait on; the pump reads it in-process

	// R3116: the managed-PTY host — holds the pty master + `claude` child of a
	// hosted Luhmann session and fans its output out to attached clients. nil of
	// no session hosted; never proactively started (R3114).
	ptyHost *PtyHost
	// luhmannSetup owns the setup page's sign-in (R3969); nil until Serve builds it.
	luhmannSetup *LuhmannSetup

	// openFile opens a file in the desktop's viewer for POST /file/open
	// (R3939); nil means OpenExternal. Tests set it so nothing really opens.
	openFile func(string) error

	// R2294, R2299, R2300: Lua-side subscription scaffolding. Each
	// sessionID with at least one mcp.subscribe gets a listening
	// goroutine that drains pubsub.Listen, compresses by (path, tag),
	// and dispatches to its registered onpublish callback via WithLua.
	// listenMu protects both maps below.
	listenMu     sync.Mutex
	listenLoops  map[string]chan struct{}  // sessionID → stop signal
	onpublishCBs map[string]*lua.LFunction // sessionID → onpublish callback (R2291)
}

// ServeOpts controls server behavior.
type ServeOpts struct {
	NoScan    bool
	Verbosity int  // R735: verbose level (0–4)
	Force     bool // R1558: accept config changes, clear E records
	Compact   bool // R2085: compact LMDB via mdb_env_copy2 before opening
	// R2988: rebuild read-only mode. Background subsystems (watcher, UI
	// engine, scheduler scans, pubsub reaper, recall watcher, startup
	// reconcile) are not started; the mux is read-only; Serve runs the
	// scan once and exits when the write queue drains. Used by cmdRebuild
	// so reads stay live during a rebuild despite bbolt's single-process
	// file lock. See rebuild-read-serve.md.
	Rebuild bool
	// AskEmptied asks the user about a source whose indexed files are all
	// gone from disk (R3812); nil when no dialog can be shown here, which
	// makes Serve refuse to start instead (R3813).
	AskEmptied func(EmptiedSource) EmptiedChoice
}

// EmptiedChoice is the user's answer about an emptied source. R3812
type EmptiedChoice int

const (
	EmptiedQuit    EmptiedChoice = iota // stop: mount it and start again
	EmptiedDisable                      // keep the entry, switch the source off
	EmptiedRemove                       // drop the source from ark.toml
)

// resolveEmptied puts each emptied source to the user. Disable and remove edit
// and save ark.toml on the DB actor, and startup continues (the next reconcile
// sweeps the files). A quit, or no way to ask, returns an error naming every
// source still undecided, its file count, and the fix.
// CRC: crc-Server.md | R3812, R3813
func resolveEmptied(db *DB, emptied []EmptiedSource, ask func(EmptiedSource) EmptiedChoice) error {
	var left []EmptiedSource
	for i, src := range emptied {
		choice := EmptiedQuit
		if ask != nil {
			choice = ask(src)
		}
		var op func(*Config, string) error
		switch choice {
		case EmptiedDisable:
			op = (*Config).DisableSource
		case EmptiedRemove:
			op = (*Config).RemoveSource
		default:
			left = append(left, emptied[i:]...)
		}
		if op == nil {
			break
		}
		if err := SyncVoid(db, func(db *DB) error {
			if err := db.MutateConfig(func(c *Config) error { return op(c, src.Dir) }); err != nil {
				return err
			}
			return db.SaveConfig()
		}); err != nil {
			return fmt.Errorf("source %s: %w", src.Dir, err)
		}
	}
	if len(left) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("ark will not start: these sources have files in the index but none on disk (an unmounted drive?):\n")
	for _, src := range left {
		fmt.Fprintf(&b, "  %s (%d indexed files)\n", src.Dir, src.Files)
	}
	b.WriteString("Mount it and start ark again, or run `ark config disable-source DIR` (keeps its settings) or `ark config remove-source DIR`, then start ark.")
	return errors.New(b.String())
}

// ServerAlreadyRunning is returned when `ark serve` finds an existing server.
// The CLI uses this to exit 0 (idempotent "make sure it's up").
var ServerAlreadyRunning = errors.New("server already running")

const maxLogSize = 10 * 1024 * 1024 // 10MB
const keepLogSize = 1 * 1024 * 1024 // 1MB

// setupLogging configures file logging for the server.
// Logs go to both stderr and ~/.ark/logs/ark.log.
// CRC: crc-Server.md | R210, R211, R212, R213 — creates the logs dir if absent
// (R211), truncates ark.log to the last 1MB when it exceeds 10MB on startup
// (R213), and routes the default logger through io.MultiWriter(stderr, file)
// (R210, R212).
func setupLogging(dbPath string) {
	logsDir := filepath.Join(dbPath, "logs")
	if err := os.MkdirAll(logsDir, 0755); err != nil {
		log.Printf("warning: could not create logs dir: %v", err)
		return
	}
	logPath := filepath.Join(logsDir, "ark.log")

	// Truncate if over size cap — keep the last 1MB
	if info, err := os.Stat(logPath); err == nil && info.Size() > maxLogSize {
		data, err := os.ReadFile(logPath)
		if err == nil && len(data) > keepLogSize {
			os.WriteFile(logPath, data[len(data)-keepLogSize:], 0644)
		}
	}

	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		log.Printf("warning: could not open log file: %v", err)
		return
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	// R3860: the runtime writes a fatal error or unrecovered panic straight
	// to fd 2, bypassing the logger, so copy it into ark.log as well. The
	// runtime dups the descriptor, and stderr still gets its copy.
	if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		log.Printf("warning: crash output will reach stderr only: %v", err)
	}
}

// Serve starts the ark server: binds socket, opens DB, reconciles, serves.
func Serve(dbPath string, opts ServeOpts) error {
	// R736: Verbosity can be set via opts or pre-set via SetVerbosity
	if opts.Verbosity > 0 {
		SetVerbosity(opts.Verbosity)
	}
	setupLogging(dbPath)
	socketPath := filepath.Join(dbPath, "ark.sock")

	// Highlander: try to bind the socket. The socket bind IS the lock —
	// only one server per database (R61: bound in the db dir; R68: one
	// server per db). A live peer answering the dial means another server
	// holds it, so exit (R69). A stale socket (dial fails) is removed and
	// rebound for cold-start (R70).
	// CRC: crc-Server.md | R61, R68, R69, R70
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		// Check if it's a stale socket
		conn, dialErr := net.Dial("unix", socketPath)
		if dialErr == nil {
			conn.Close()
			return ServerAlreadyRunning
		}
		// Stale socket — remove and retry
		os.Remove(socketPath)
		listener, err = net.Listen("unix", socketPath)
		if err != nil {
			return fmt.Errorf("bind socket: %w", err)
		}
	}

	// Write PID file — never removed by server (stale PID is safe,
	// ark stop verifies before killing)
	pidPath := PidFilePath(dbPath)
	if err := os.WriteFile(pidPath, []byte(strconv.Itoa(os.Getpid())), 0644); err != nil {
		log.Printf("warning: could not write PID file: %v", err)
	}

	// CRC: crc-Server.md | R2086, R2088, R2089, R2091
	// Compact before Open: socket lock is held, no clients connected,
	// no transactions in flight. Failure logs and continues.
	// R3772: check an index left dirty by an unclean stop before compaction
	// reads it; a damaged one is rebuilt empty here.
	if err := EnsureIndexSound(dbPath); err != nil {
		listener.Close()
		return fmt.Errorf("index check: %w", err)
	}
	if opts.Compact {
		if err := CompactDB(dbPath); err != nil {
			log.Printf("compact: %v (continuing with uncompacted DB)", err)
		}
	}

	// Open database
	db, err := Open(dbPath)
	if err != nil {
		listener.Close()
		return fmt.Errorf("open database: %w", err)
	}

	// CRC: crc-Server.md | R1556, R1557, R1558, R1559, R1560
	// Config tracking: diff loaded config against stored I records
	changes, err := db.DiffConfig()
	if err != nil {
		log.Printf("config diff: %v", err)
	}
	if len(changes) > 0 {
		deferred := db.ApplyConfigChanges(changes)
		if len(deferred) > 0 {
			// Check for existing E records too
			eRecords, _ := db.store.ReadERecords()
			if !opts.Force {
				listener.Close()
				db.Close()
				msg := "config changes require --force or ark rebuild:\n"
				for _, c := range deferred {
					msg += fmt.Sprintf("  %s: %q → %q\n", c.Field, c.OldValue, c.NewValue)
				}
				for name := range eRecords {
					msg += fmt.Sprintf("  unresolved: %s\n", name)
				}
				return errors.New(msg)
			}
			// --force: accept all changes, clear E records
			log.Printf("--force: accepting deferred config changes")
			for _, c := range deferred {
				db.store.IPut(c.Field, c.NewValue)
			}
			db.store.ClearERecords()
		}
	} else {
		// No config changes — check for leftover E records
		eRecords, _ := db.store.ReadERecords()
		if len(eRecords) > 0 && !opts.Force {
			listener.Close()
			db.Close()
			msg := "unresolved error conditions (use --force or ark rebuild):\n"
			for name, payload := range eRecords {
				msg += fmt.Sprintf("  %s: %s\n", name, string(payload))
			}
			return errors.New(msg)
		}
		if opts.Force && len(eRecords) > 0 {
			db.store.ClearERecords()
		}
	}

	// Ensure ~/.ark is always a source (hardcoded, not in ark.toml), and the
	// orchestrator's own session log is indexed (R3135). R3673: on a copy.
	db.MutateConfig(func(c *Config) error {
		c.EnsureArkSource()
		c.EnsureLuhmannSource()
		return nil
	})

	// R3811-R3813: a source whose indexed files are all gone (an unmounted
	// drive) stops startup until the user disables or removes it, or mounts it.
	if !opts.Rebuild {
		emptied, err := db.EmptiedSources()
		if err != nil {
			log.Printf("emptied sources: %v", err)
		} else if len(emptied) > 0 {
			if err := resolveEmptied(db, emptied, opts.AskEmptied); err != nil {
				listener.Close()
				db.Close()
				return err
			}
		}
	}

	// R2659, R2663: warn if [recall].discussed_ttl can't be parsed —
	// we fall back to 24h either way, but the user should see typos.
	if _, badTTL := db.Config().Recall.DiscussedTTLDuration(); badTTL {
		log.Printf("warning: [recall].discussed_ttl=%q is not a valid duration; falling back to 24h",
			db.Config().Recall.DiscussedTTL)
	}

	// R799: Create pubsub and scheduler
	ps := NewPubSub(10*time.Minute, 100)
	// R2281: wire centralized tmp:// publish — DB's AddTmpFile /
	// UpdateTmpFile / AppendTmpFile / RemoveTmpFile call into pubsub
	// after the actor write commits. PubSub already has SetDB for
	// its watchdog-write path; the wiring is bidirectional.
	db.SetPubSub(ps)
	ps.SetExcludes(db.Config().SystemExcludes(), db.Config().SearchExcludes()) // R3586, R3595
	schedDir := scheduleDirFor(dbPath)                                         // R3581: the fence default names the same dir
	sched := NewEventScheduler(ps, nil, schedDir, nil)                         // TODO: wire ErrorReporter when tmp:// append lands
	sched.cfg = db.cfg                                                         // R4039: the server's scheduler reads the vendor
	// R2780: auto-create ~/.ark/chimes.md so the indexer can pick up
	// chime tag declarations on the normal `[schedule].tags` path.
	// EnsureUpcoming now enqueues live (R2778), so the events fire in
	// this session without waiting for a restart. Source-file
	// duplication (e.g. literal `@chime-15m: every 15m` in code) is
	// prevented at config level via `[schedule].exclude_files`.
	if err := EnsureChimesFile(dbPath); err != nil {
		log.Printf("chimes: ensure file failed: %v", err)
	}

	// CRC: crc-Server.md | R3899: the librarian looks for no Claude Code CLI
	lib := NewLibrarian(db, dbPath)

	srv := &Server{
		db:        db,
		embedWait: embedDebounce{quiet: embedQuietWindow, maxWait: embedMaxWait}, // R3579
		listener:  listener,
		pidPath:   pidPath,
		noScan:    opts.NoScan,
		pubsub:    ps,
		scheduler: sched,
		librarian: lib,
		curation:  newCuration(dbPath),                         // R2355, R2381
		nextQueue: make(chan LuhmannWork, luhmannNextQueueCap), // R3011: watcher→Luhmann handoff
	}
	srv.curation.Load() // R2383: hydrate pinned slice from curation.toml before luaTable is wired
	// R3251: drop pins whose chunkID no longer resolves to the persisted path
	srv.curation.validatePins(func(chunkID uint64) (string, bool) {
		info, err := db.ChunkInfo(chunkID)
		if err != nil {
			return "", false
		}
		return info.Path, true
	})

	// Wire librarian into searcher for about filters
	db.search.librarian = lib

	// Wire pubsub into the indexer so tag extraction publishes events
	db.indexer.SetPubSub(ps)
	db.indexer.SetScheduler(sched)
	ps.SetDB(db)

	// CRC: crc-Server.md | Seq: seq-recall-watcher.md#1, seq-recall-agent.md#1 | R2687, R2753, R2754
	// Construct the simple-recall v2 agent-builder and watcher.
	// The watcher's master switch lives in [recall].enabled; OnAppend
	// is a no-op when the switch is off, so we wire unconditionally
	// and let the watcher gate itself. The builder is wired
	// unconditionally too — it's a passive state machine until the
	// watcher or the CLI verbs touch it.
	srv.recallAgentBuilder = NewRecallAgentBuilder(db)
	srv.recallWatcher = NewRecallWatcher(db, lib, db.store, srv.recallAgentBuilder)
	srv.recallWatcher.SetLuhmannHub(srv) // R3020: S1 seat bridge for the CLI-hunt Fixer
	// R3300: the close path frees the recall-class secretary that held the doc.
	// Wired here rather than passed to the constructor because the two are
	// mutually referential — the watcher already holds the builder.
	srv.recallAgentBuilder.SetCurationFreer(srv.recallWatcher)
	db.indexer.SetRecallWatcher(srv.recallWatcher)

	// R3116: the managed-PTY host. Constructed unconditionally (its actor is
	// idle until Launch), but it never starts `claude` on its own (R3114).
	srv.ptyHost = NewPtyHost(srv)
	srv.luhmannSetup = srv.newServerLuhmannSetup() // R3969

	// CRC: crc-Server.md | Seq: seq-rebuild-read-serve.md#2.2 | R2988
	// In rebuild read-only mode, skip every background subsystem — recall
	// watcher, pubsub reaper, UI engine, scheduler scans, startup reconcile.
	// The objects above are constructed (so handlers and the indexer have
	// non-nil references) but their goroutines never start.
	if !opts.Rebuild {
		srv.recallWatcher.Start()

		// R804: Start pubsub reaper ticker
		go func() {
			ticker := time.NewTicker(1 * time.Minute)
			defer ticker.Stop()
			for range ticker.C {
				ps.Reap()
			}
		}()
	}

	// Reconciliation goes through the DB actor via srv.reconcile()
	// CRC: crc-DB.md | R990

	// Signal handling: catch SIGTERM/SIGINT (Ctrl+C) and run the shared graceful
	// teardown — the same path the /shutdown endpoint (R3441) drives, so it is no
	// longer the only way to stop the server (nothing external delivers SIGTERM
	// on Windows).
	// CRC: crc-Server.md | R175, R3440
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		sig := <-sigCh
		srv.gracefulShutdown(fmt.Sprintf("received %s", sig))
	}()

	// The server's route table exists before the UI engine starts, because
	// registerLuaFunctions (run by startUIEngine) gives every UI session
	// ui.arkOp, which serves requests through it. Routes are added below; a
	// ServeMux may be served and added to at once, so a call before a route is
	// registered gets a 404, which arkOp reports. Assigning srv.uiMux here,
	// before any UI goroutine exists, also orders the write before their reads.
	// CRC: crc-ArkOp.md | R3992, R3993
	mux := http.NewServeMux()
	srv.uiMux = mux

	// Start embedded UI engine (optional — failure is non-fatal). R2988:
	// skipped in rebuild mode.
	if !opts.Rebuild {
		srv.startUIEngine(dbPath)
	}

	// Start filesystem watches BEFORE reconciliation so nothing
	// changes unseen during the scan. Watching is optional — failure
	// is non-fatal. R2988: a rebuild does not watch (it runs the scan
	// once and exits).
	// CRC: crc-Server.md | R358, R359
	if !opts.NoScan && !opts.Rebuild {
		srv.startWatching()
	}

	// Startup reconciliation — background so server accepts requests
	// immediately. R2988: a rebuild drives its own scan in runRebuildScan
	// (below) so it can wait for the write queue to drain, so skip the
	// background reconcile here.
	// R66: startup reconciliation (scan then refresh) runs by default;
	// R67: --no-scan (opts.NoScan) skips it.
	// CRC: crc-Server.md | R66, R67, R343
	if !opts.NoScan && !opts.Rebuild {
		srv.reconcile()
	}

	// R2988: the schedule subsystem (config check, log scan, chime arming,
	// check-gap sweep) is background work a rebuild has no use for.
	if !opts.Rebuild {
		// R927-R932: Check for schedule config changes, re-materialize if needed
		srv.CheckScheduleConfig()

		// R874, R875, R876: Scan schedule logs and populate queue
		if err := sched.ScanScheduleLogs(); err != nil {
			log.Printf("schedule: scan error: %v", err)
		}
		// R2825, R2834: Arm chimes from chimes.md. With chime tags
		// defaulting to lifecycle="none", there's no on-disk audit
		// chunk for ScanScheduleLogs to arm from; and the indexer
		// won't re-process chimes.md if its mtime hasn't changed. This
		// startup pass closes that gap. Wire the tmp:// callbacks
		// briefly so EnsureUpcoming works for any chime that the user
		// overrode to lifecycle="tmp".
		sched.WriteTmpLog = func(path string, content []byte) error {
			return SyncVoid(srv.db, func(db *DB) error {
				err := db.UpdateTmpFile(path, "markdown", content)
				if err != nil {
					_, err = db.AddTmpFile(path, "markdown", content)
				}
				return err
			})
		}
		sched.ReadTmpLog = func(path string) ([]byte, error) {
			return Sync(srv.db, func(db *DB) ([]byte, error) {
				return db.TmpContent(path)
			})
		}
		if err := sched.ArmChimesFromFile(dbPath); err != nil {
			log.Printf("schedule: ArmChimesFromFile error: %v", err)
		}
		sched.WriteTmpLog = nil
		sched.ReadTmpLog = nil
		// R972, R973: scan for unresolved check-gaps on startup
		if missed := sched.ScanCheckGaps(7); len(missed) > 0 && srv.db != nil {
			content := strings.Join(missed, "")
			SyncVoid(srv.db, func(db *DB) error {
				_, err := db.AppendTmpFile("tmp://watchdog/missed-events", "markdown", []byte(content))
				return err
			})
		}
		// R2783: AddChime() retired. Chime ticks now route through the
		// normal schedule-log path — see ~/.ark/chimes.md and
		// EnsureChimesFile (called above before reconcile).
	} // end if !opts.Rebuild — schedule subsystem (R2988)

	// CRC: crc-Server.md | Seq: seq-rebuild-read-serve.md#2.5 | R2985, R2986, R2989
	// Rebuild read-only mode: serve a read-only mux, run the scan once, and
	// exit when the write queue drains. The socket stays live so reads from
	// another terminal return live progress instead of blocking on bbolt's
	// single-process file lock.
	if opts.Rebuild {
		return srv.runRebuildScan(listener)
	}

	// Set up routes on the mux created before the UI engine started.

	// Mount Frictionless API routes (/api/*, /wait, /state, /variables)
	// on the same unix socket — no separate MCP port needed.
	if srv.uiRuntime != nil {
		srv.uiRuntime.RegisterAPI(mux)
	}
	// R3146: srv.uiMux (assigned above) is the mux the event pump reads /wait
	// from in-process. External callers reach it only through
	// gateFrictionlessWait (installed at Serve below), so the pump bypasses
	// its own gate by construction.

	mux.HandleFunc("POST /search", srv.handleSearch)              // R90
	mux.HandleFunc("POST /add", srv.handleAdd)                    // R91
	mux.HandleFunc("POST /remove", srv.handleRemove)              // R92
	mux.HandleFunc("POST /scan", srv.handleScan)                  // R93
	mux.HandleFunc("POST /refresh", srv.handleRefresh)            // R94
	mux.HandleFunc("GET /status", handle(srv, statusOp{}))        // R95, R3167
	mux.HandleFunc("POST /status/chunks", srv.handleStatusChunks) // R3393
	mux.HandleFunc("POST /status/heap", srv.handleStatusHeap)     // R3606
	mux.HandleFunc("POST /status/cpu", srv.handleStatusCPU)       // R3614
	mux.HandleFunc("GET /files", srv.handleFiles)                 // R96
	mux.HandleFunc("POST /files/status", srv.handleFilesStatus)
	mux.HandleFunc("POST /files/expand", srv.handleFilesExpand) // R3378, R3379
	mux.HandleFunc("GET /stale", srv.handleStale)               // R97
	mux.HandleFunc("GET /ui/conflicts", srv.handleUIConflicts)  // R3524
	mux.HandleFunc("GET /config", srv.handleConfig)             // R100
	mux.HandleFunc("GET /unresolved", srv.handleUnresolved)     // R101
	mux.HandleFunc("POST /resolve", srv.handleResolve)          // R102
	mux.HandleFunc("GET /tags", srv.handleTags)                 // R132
	mux.HandleFunc("POST /tags/counts", srv.handleTagCounts)    // R133
	mux.HandleFunc("POST /tags/files", srv.handleTagFiles)      // R134
	mux.HandleFunc("POST /tags/chunk", srv.handleTagChunk)      // R3086, R3087, R3089
	mux.HandleFunc("POST /tags/inspect", srv.handleTagInspect)
	mux.HandleFunc("POST /inbox", srv.handleInbox)
	mux.HandleFunc("POST /tags/defs", srv.handleTagDefs)
	mux.HandleFunc("POST /chats/list", srv.handleChatsList)                 // R3284, R3285, R3287
	mux.HandleFunc("POST /sources/pair", srv.handleSourcesPair)             // R3290
	mux.HandleFunc("POST /config/set-logs-for", srv.handleConfigSetLogsFor) // R3288, R3290
	mux.HandleFunc("POST /config/add-source", srv.handleConfigAddSource)
	mux.HandleFunc("POST /config/remove-source", srv.handleConfigRemoveSource)
	mux.HandleFunc("POST /config/disable-source", srv.handleConfigDisableSource) // R3808
	mux.HandleFunc("POST /config/enable-source", srv.handleConfigEnableSource)   // R3808
	mux.HandleFunc("POST /config/add-include", srv.handleConfigAddInclude)
	mux.HandleFunc("POST /config/add-exclude", srv.handleConfigAddExclude)
	mux.HandleFunc("POST /config/remove-pattern", srv.handleConfigRemovePattern)
	mux.HandleFunc("POST /config/show-why", srv.handleConfigShowWhy)
	mux.HandleFunc("POST /config/add-strategy", srv.handleConfigAddStrategy)
	mux.HandleFunc("POST /fetch", handle(srv, fetchOp{})) // R3167
	mux.HandleFunc("POST /chunks", srv.handleChunks)
	mux.HandleFunc("POST /chunks/anchor", srv.handleAnchor) // R3077
	mux.HandleFunc("POST /grams", srv.handleGrams)
	mux.HandleFunc("POST /config/sources-check", srv.handleSourcesCheck)
	mux.HandleFunc("POST /ext/set", srv.handleExtSet)             // R3049
	mux.HandleFunc("POST /ext/add", srv.handleExtAdd)             // R3049
	mux.HandleFunc("POST /ext/remove", srv.handleExtRemove)       // R3049
	mux.HandleFunc("POST /ext/candidate", srv.handleExtCandidate) // R3057
	mux.HandleFunc("POST /ext/accept", srv.handleExtAccept)       // R3057
	mux.HandleFunc("POST /ext/reject", srv.handleExtReject)       // R3057
	mux.HandleFunc("POST /ext/amend", srv.handleExtAmend)         // R3257
	mux.HandleFunc("GET /ext/pending", srv.handleExtPending)      // R3259
	mux.HandleFunc("POST /ui/reload", srv.handleUIReload)
	mux.HandleFunc("POST /tmp/add", srv.handleTmpAdd)
	mux.HandleFunc("POST /tmp/update", srv.handleTmpUpdate)
	mux.HandleFunc("POST /tmp/remove", srv.handleTmpRemove)
	mux.HandleFunc("GET /tmp/list", srv.handleTmpList)
	mux.HandleFunc("POST /tmp/append", srv.handleTmpAppend)
	mux.HandleFunc("POST /subscribe", srv.handleSubscribe)
	mux.HandleFunc("GET /subscribers", srv.handleSubscribers)
	mux.HandleFunc("POST /monitor/control", srv.handleMonitorControl)
	mux.HandleFunc("POST /luhmann/record", srv.handleLuhmannRecord)
	// Orchestrator drain tube (bloodhound-CLI S1): blocking long-poll, R3010.
	mux.HandleFunc("GET /luhmann/next", srv.handleLuhmannNext)
	// Synchronous command bridge (#35): enqueue → wait → render, R3129.
	mux.HandleFunc("POST /luhmann/send", srv.handleLuhmannSend)
	mux.HandleFunc("POST /luhmann/events", srv.handleLuhmannEvents) // R3145
	// Managed-PTY lifecycle (#35 phase 1): launch/attach/status/stop. attach
	// hijacks into a raw pty stream. R3122–R3126.
	mux.HandleFunc("POST /luhmann/launch", srv.handleLuhmannLaunch)
	mux.HandleFunc("GET /luhmann/attach", srv.handleLuhmannAttach)
	mux.HandleFunc("GET /luhmann/pty-status", srv.handleLuhmannStatus)
	mux.HandleFunc("POST /luhmann/stop", srv.handleLuhmannStop)
	// Portable graceful shutdown (windows-support Item 2): respond then tear
	// down, so `ark stop` works without a signal on every platform. R3441.
	mux.HandleFunc("POST /shutdown", srv.handleShutdown)
	// External CLI directed hunt (bloodhound-CLI S3): submit + blocking result.
	mux.HandleFunc("POST /bloodhound/search", srv.handleBloodhoundSearch)
	mux.HandleFunc("GET /bloodhound/result", srv.handleBloodhoundResult)
	mux.HandleFunc("POST /bloodhound/prep", srv.handleBloodhoundPrep)
	// Luhmann's result stencil (bloodhound-CLI S4): append one curated finding /
	// flip the result tag. R3027, R3028
	mux.HandleFunc("POST /bloodhound/add", srv.handleBloodhoundAdd)
	mux.HandleFunc("GET /listen", srv.handleListen)
	mux.HandleFunc("POST /schedule/search", srv.handleScheduleSearch)
	mux.HandleFunc("POST /schedule/change", srv.handleScheduleChange)
	mux.HandleFunc("POST /schedule/upcoming", srv.handleScheduleUpcoming)
	mux.HandleFunc("POST /schedule/logs", srv.handleScheduleLogs)
	mux.HandleFunc("POST /schedule/suppress", srv.handleScheduleSuppress)
	mux.HandleFunc("POST /schedule/tags", srv.handleScheduleTags)
	mux.HandleFunc("POST /search/grouped", srv.handleSearchGrouped)
	mux.HandleFunc("POST /tags/complete", srv.handleTagComplete)
	mux.HandleFunc("POST /tags/values", srv.handleTagValues)
	mux.HandleFunc("POST /save", srv.handleSave)
	mux.HandleFunc("POST /set-tags", srv.handleSetTags)
	mux.HandleFunc("POST /curation/pin", srv.handleCuratePin)
	mux.HandleFunc("POST /curation/dismiss", srv.handleCurateDismiss)
	mux.HandleFunc("GET /curation/pinned", srv.handleCuratePinned)
	// Discussed-tag store (per-session recall dedup). R2650-R2653
	mux.HandleFunc("POST /discussed/add", srv.handleDiscussedAdd)
	mux.HandleFunc("POST /discussed/list", srv.handleDiscussedList)
	mux.HandleFunc("POST /discussed/clear", srv.handleDiscussedClear)
	mux.HandleFunc("POST /discussed/prune", srv.handleDiscussedPrune)
	if srv.librarian != nil {
		// The related-tags lookup. CRC: crc-Server.md | R3893, R3894
		mux.HandleFunc("POST /search/related", srv.librarian.HandleRelated)
		mux.HandleFunc("POST /search/related/files", handle(srv, relatedFilesOp{})) // R3167
		mux.HandleFunc("POST /sweep/correlations", srv.librarian.HandleSweepCorrelations)
		// Find Connections (1G) — sidecar lotto-tube endpoints.
		// CRC: crc-Server.md | Seq: seq-find-connections.md | R2315, R2316, R2317, R2318
		mux.HandleFunc("GET /connections/wait", srv.librarian.HandleConnectionsWait)
		mux.HandleFunc("GET /connections/fetch", srv.librarian.HandleConnectionsFetch)
		mux.HandleFunc("POST /connections/result", srv.librarian.HandleConnectionsResult)
		mux.HandleFunc("POST /connections/error", srv.librarian.HandleConnectionsError)
		mux.HandleFunc("POST /connections/find", srv.librarian.HandleConnectionsFind)
		mux.HandleFunc("GET /connections/list", srv.librarian.HandleConnectionsList)
		// Connections cleanup (testing/reset). R2744
		mux.HandleFunc("POST /connections/clean", srv.handleConnectionsClean)
		// Recall v2 result-builder endpoints. R2755, R2900, R2757, R2758
		// CRC: crc-Server.md, crc-RecallAgentBuilder.md | Seq: seq-recall-agent.md
		mux.HandleFunc("POST /connections/recall/reserve-nonce", srv.handleRecallReserveNonce)
		mux.HandleFunc("POST /connections/recall/surface", srv.handleRecallSurface)
		mux.HandleFunc("POST /connections/recall/recommend", srv.handleRecallRecommend)
		mux.HandleFunc("POST /connections/recall/finding", srv.handleRecallFinding)
		mux.HandleFunc("POST /connections/recall/close", srv.handleRecallClose)
		mux.HandleFunc("POST /connections/recall/context", srv.handleRecallContext)
		// Recall daemon loop verb (batteries-included crank handle). R2857, R2858
		mux.HandleFunc("GET /connections/recall/next", srv.handleRecallNext)
		// Recall consumer loop verb (assistant side). R2865
		mux.HandleFunc("GET /connections/recall/listen", srv.handleRecallListen)
		// Recall (Phase 2B) HTTP endpoint.
		// CRC: crc-Server.md | Seq: seq-recall.md#1.3 | R2629
		mux.HandleFunc("POST /recall", srv.librarian.HandleRecall)
	}

	log.Printf("ark server listening on %s", socketPath)
	// R65, R89: HTTP API accepts requests over the unix-socket listener, mirroring the CLI with JSON request/response.
	// R3146: the gate wraps the whole mux so `ark ui event` is refused while an
	// orchestrator owns event routing. A wrapper rather than a route because
	// flib already registered /wait and a second registration would collide.
	// R3873: the outermost gate answers 503 once a shutdown has begun.
	// CRC: crc-Server.md | R3778, R3873
	return srv.serveExitError(http.Serve(listener, srv.gateShutdown(srv.gateFrictionlessWait(mux))))
}

// gateShutdown answers every request with 503 once a graceful shutdown has
// begun. The socket stays open while the database drains, so that its release
// can mean the index is released, and nothing may start work against a
// closing database meanwhile.
// CRC: crc-Server.md | Seq: seq-db-close.md#3.1 | R3873
func (srv *Server) gateShutdown(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if srv.shuttingDown.Load() {
			http.Error(w, "ark is shutting down", http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// serveExitError maps the main serve loop's exit error to what Serve should
// return. A graceful shutdown closes the listener (gracefulShutdown), which
// makes http.Serve's Accept fail; during a shutdown it does not return at
// all, so gracefulShutdown's own os.Exit(0), after db.Close() has synced the
// index, is the sole exit — returning, even nil, would end the program through
// main mid-teardown. Without the latch, net.ErrClosed (a listener closed by any
// other path) maps to nil and other errors propagate. R3778
// CRC: crc-Server.md | R3778
func (srv *Server) serveExitError(err error) error {
	if srv.shuttingDown.Load() {
		// R3778: the teardown ends the process with os.Exit(0) once the
		// index is synced. Returning here would let main return first,
		// and a Go program ends when main does, mid-teardown.
		select {}
	}
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// gracefulShutdown tears the server down cleanly and exits 0: stop the
// scheduler, close the watcher, close the listener, close the DB, shut the UI
// runtime. It is the single teardown path shared by the SIGTERM/SIGINT handler
// (R175) and the POST /shutdown endpoint (R3441), so the sequence is identical
// on every platform — nothing external need deliver a signal, which Windows
// does not do for SIGTERM.
// CRC: crc-Server.md | Seq: seq-db-close.md#3 | R175, R3778, R3873, R3875
func (srv *Server) gracefulShutdown(reason string) {
	// R3778: latch first, before closing the listener below, so the main serve
	// loop waits for this teardown's exit instead of returning or reporting the
	// closed listener as a fatal error (either would end the process early).
	srv.shuttingDown.Store(true)
	log.Printf("%s, shutting down", reason)
	start := time.Now()
	if srv.scheduler != nil {
		srv.scheduler.Stop()
	}
	if srv.watcher != nil {
		srv.watcher.Close()
	}
	// R3978: a sign-in outlives the server otherwise, waiting forever.
	if srv.luhmannSetup != nil {
		srv.luhmannSetup.Close()
	}
	// R3873: the database drains and closes while the socket stays open,
	// answering 503 (gateShutdown); the listener closes only after, so the
	// socket's release, which `ark stop` polls for, means the index is
	// released. The UI runtime stops last, so its own bounded shutdown cannot
	// use up `ark stop`'s wait before the index is synced.
	step := time.Now()
	if err := srv.db.Close(); err != nil { // Seq: seq-db-close.md#3.3
		log.Printf("shutdown: closing the database failed after %v: %v", time.Since(step).Round(time.Millisecond), err)
	} else {
		log.Printf("shutdown: database synced and closed in %v", time.Since(step).Round(time.Millisecond))
	}
	srv.listener.Close() // Seq: seq-db-close.md#3.4
	if srv.uiRuntime != nil {
		step = time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		srv.uiRuntime.Shutdown(ctx)
		cancel()
		log.Printf("shutdown: UI stopped in %v", time.Since(step).Round(time.Millisecond))
	}
	log.Printf("shutdown: done in %v", time.Since(start).Round(time.Millisecond))
	os.Exit(0)
}

// handleShutdown responds and flushes, then runs the graceful teardown, so the
// client receives its reply before the process exits — tearing down first would
// drop the connection mid-request. This is the portable stop path `ark stop`
// uses on every platform, since nothing external delivers SIGTERM on Windows.
// CRC: crc-Server.md | R3441
func (srv *Server) handleShutdown(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]string{"status": "shutting down"})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	srv.gracefulShutdown("received POST /shutdown")
}

// CRC: crc-Server.md | Seq: seq-rebuild-read-serve.md#2.3 | R2987
// registerReadOnlyRoutes mounts only the database-read endpoints used
// during a rebuild's read-only window. A catch-all returns HTTP 503
// "rebuild in progress" for every other path, so writes can't race the
// rebuild (R2987). The handlers are the normal server handlers — they
// ride the DB actor, so they stay responsive and race-free against the
// concurrent scan (R2986).
func (srv *Server) registerReadOnlyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /status", handle(srv, statusOp{})) // R3167
	mux.HandleFunc("POST /search", srv.handleSearch)
	mux.HandleFunc("GET /files", srv.handleFiles)
	mux.HandleFunc("POST /files/status", srv.handleFilesStatus)
	mux.HandleFunc("POST /files/expand", srv.handleFilesExpand)
	mux.HandleFunc("GET /stale", srv.handleStale)
	mux.HandleFunc("GET /unresolved", srv.handleUnresolved)
	mux.HandleFunc("GET /config", srv.handleConfig)
	mux.HandleFunc("GET /tags", srv.handleTags)
	mux.HandleFunc("POST /tags/counts", srv.handleTagCounts)
	mux.HandleFunc("POST /tags/files", srv.handleTagFiles)
	mux.HandleFunc("POST /tags/inspect", srv.handleTagInspect)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "rebuild in progress", http.StatusServiceUnavailable)
	})
}

// CRC: crc-Server.md | Seq: seq-rebuild-read-serve.md#2.5 | R2985, R2986, R2989
// runRebuildScan serves the read-only mux in the background while running
// the scan once on the DB actor, then exits when the write queue drains.
// The socket stays live so `ark status` / `ark search` from another
// terminal proxy in and see live, growing progress instead of blocking on
// bbolt's single-process file lock. Returns when indexing is committed.
func (srv *Server) runRebuildScan(listener net.Listener) error {
	mux := http.NewServeMux()
	srv.registerReadOnlyRoutes(mux)

	httpSrv := &http.Server{Handler: mux}
	go func() {
		if err := httpSrv.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Printf("rebuild: read-only server: %v", err)
		}
	}()
	log.Printf("ark rebuild: read-only server listening on %s", listener.Addr())

	// ScanAsync runs ON the actor (enqueueWrite's contract) but only does
	// the filesystem walk + small metadata writes there; the heavy chunking
	// and bbolt writes are enqueued for the off-actor write goroutine, so
	// Sync returns quickly and the actor stays free to answer reads while
	// indexing drains. (The synchronous db.Scan would hold the actor for the
	// whole rebuild and block every read.) (R2986)
	results, err := Sync(srv.db, func(db *DB) (*ScanResults, error) {
		return db.ScanAsync()
	})
	srv.waitIfShuttingDown()
	if err != nil {
		httpSrv.Close()
		srv.db.Close()
		return fmt.Errorf("rebuild scan: %w", err)
	}
	// Block until every enqueued write has committed. (R2989)
	srv.db.WaitWritesIdle()
	srv.waitIfShuttingDown()
	log.Printf("ark rebuild: %d files indexed, %d unresolved",
		len(results.NewFiles), len(results.NewUnresolved))

	httpSrv.Close()
	return srv.db.Close()
}

// waitIfShuttingDown parks the caller for good once a graceful teardown has
// begun: the teardown is the sole closer of the database, and it ends the
// process after syncing the index. A rebuild that went on to close the
// database itself, or returned and so let main return, raced the teardown and
// left the index unsynced (measured 2026-11-02: exit in ~100 ms, state dirty).
// CRC: crc-Server.md | R3779
func (srv *Server) waitIfShuttingDown() {
	if srv.shuttingDown.Load() {
		select {}
	}
}

// startUIEngine configures and starts the embedded Frictionless runtime.
// If the UI assets aren't present or the server fails to start, it logs
// a warning and continues — the UI is optional.
func (srv *Server) startUIEngine(dbPath string) {
	// Project points to a staging area under ~/.ark/ so auto-install
	// doesn't write skills into uncontrolled directories. Skills land
	// in ~/.ark/staging/.claude/skills/ — ark init copies them to
	// ~/.ark/skills/ where projects can symlink to them.
	stagingDir := filepath.Join(dbPath, "staging")
	// CRC: crc-Server.md | R4001
	applink.Repair(dbPath, log.Printf)
	// CRC: crc-Server.md | Seq: seq-server-startup.md | R3947, R3950, R3951
	ui := srv.uiPortConfig()
	choice := chooseUIPort(ui.EffectivePort(), ui.EffectivePortFallback())
	srv.uiPortTaken = choice.taken
	if choice.refused {
		return
	}
	rt, err := flib.New(flib.Config{
		Dir:     dbPath,
		Host:    uiHost,
		Project: stagingDir,
		// CRC: crc-Server.md | R3515
		BuiltinApps: BundledAppNames(),
		Port:        choice.port,
	})
	if err != nil {
		log.Printf("ui: failed to create runtime: %v", err)
		return
	}
	// R737: Propagate ark verbosity to ui-engine
	rt.Cfg.Logging.Verbosity = verbosity
	if err := rt.Configure(); err != nil {
		log.Printf("ui: configure failed: %v", err)
		return
	}
	srv.uiRuntime = rt

	go func() {
		url, err := rt.Start()
		if err != nil {
			log.Printf("ui: start failed: %v", err)
			srv.uiRuntime = nil
			return
		}
		if p := parseURLPort(url); p != 0 {
			srv.uiPort = p
		}
		log.Printf("ui: engine started on %s (dir: %s)", url, dbPath)
		// Inject theme blocks into all HTML files with frictionless markers
		if err := flib.InjectAllThemeBlocks(dbPath); err != nil {
			log.Printf("ui: theme injection: %v", err)
		}
		// Register Go functions on the Lua mcp table (passive path)
		srv.registerLuaFunctions()
		// Register content fetching routes on the UI HTTP server
		srv.registerContentRoutes()
	}()
}

// parseURLPort extracts the port number from a URL like "http://127.0.0.1:8080".
func parseURLPort(url string) int {
	if parts := strings.SplitN(url, ":", 3); len(parts) == 3 {
		if p, err := strconv.Atoi(parts[2]); err == nil {
			return p
		}
	}
	return 0
}

// ReloadUIEngine stops the current ui-engine and starts a fresh one
// on the same port, or as [ui] port_fallback says when it is taken.
// Re-registers Lua functions and re-displays the ark app.
// CRC: crc-Server.md | Seq: seq-server-startup.md | R417, R3952
func (srv *Server) ReloadUIEngine() error {
	if srv.uiRuntime == nil {
		return fmt.Errorf("ui engine not running")
	}
	dbPath := srv.db.Path()
	savedPort := srv.uiPort

	// Shutdown current runtime
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	srv.uiRuntime.Shutdown(ctx)
	cancel()
	srv.uiRuntime = nil

	// Ask for the saved port under the same rule as a start (R3952).
	choice := chooseUIPort(savedPort, srv.uiPortConfig().EffectivePortFallback())
	if choice.taken != 0 {
		srv.uiPortTaken = choice.taken
	}
	if choice.refused {
		srv.uiPort = 0
		return fmt.Errorf("ui reload: port %d is taken and [ui] port_fallback is false", savedPort)
	}
	stagingDir := filepath.Join(dbPath, "staging")
	rt, err := flib.New(flib.Config{
		Dir:     dbPath,
		Host:    uiHost,
		Project: stagingDir,
		// CRC: crc-Server.md | R3515
		BuiltinApps: BundledAppNames(),
		Port:        choice.port,
	})
	if err != nil {
		return fmt.Errorf("ui reload: create runtime: %w", err)
	}
	if err := rt.Configure(); err != nil {
		return fmt.Errorf("ui reload: configure: %w", err)
	}

	url, err := rt.Start()
	if err != nil {
		return fmt.Errorf("ui reload: start: %w", err)
	}
	srv.uiRuntime = rt

	if p := parseURLPort(url); p != 0 {
		srv.uiPort = p
	}

	log.Printf("ui: reloaded on %s", url)
	srv.registerLuaFunctions()
	srv.registerContentRoutes()
	return nil
}

// indexPaths schedules per-path index updates through the DB actor.
// Called by the watcher with the set of paths that have changed in a
// throttle window. Fire-and-forget. (R991)
//
// CRC: crc-Server.md | Seq: seq-file-change.md#1.4 | R991
func (srv *Server) indexPaths(paths []string) {
	if len(paths) == 0 {
		return
	}
	srv.db.Do(func(db *DB) {
		if err := db.IndexPathsAsync(paths); err != nil {
			log.Printf("watch: index paths: %v", err)
		}
	})
}

// reconcile sends a reconciliation cycle through the DB actor.
// Fire-and-forget — the watcher doesn't need the result. R992. The dispatch
// returns immediately so HTTP handlers don't block (R345).
//
// **At most one reconcile is active and one pending** (R346, R3351). A request
// arriving while one already waits merges into it rather than queueing a scan of
// its own: the waiting scan has not begun, so it will observe everything each
// merged request was asking about. That matters because a reconcile is a full
// pass over every source — N requests during one run would otherwise buy N
// further full passes to reach a state one pass already reaches.
//
// The gate is a **separate, earlier closure** than the scan, and that is the
// mechanism rather than a stylistic choice. The pending mark must clear when the
// scan *begins*, not when it ends, so that a request arriving mid-run queues a
// fresh scan — a running scan cannot be relied on to have seen a change made
// after it passed that part of the tree. Deciding in one closure and scanning in
// the next is what makes "clears at the start" expressible. It is the
// post-the-follow-up-behind-the-message idiom, and it is sound only because
// delivery is ordered (R3344).
//
// Same rule, same reason, as the per-path refresh coalescing (R3005).
// CRC: crc-DB.md | R345, R346, R987, R990, R3351
func (srv *Server) reconcile() {
	srv.db.postCoalescedReconcile(func(db *DB) {
		// Wire schedule callback for async write goroutines.
		// CRC: crc-Server.md | R1014 — schedule processing is deferred outside the
		// DB actor: items accumulate during indexing, drain after scan/refresh, and
		// run in a goroutine so EnsureUpcoming I/O never blocks the actor.
		db.onWriteComplete = func(items []scheduleItem) {
			go srv.processScheduleItems(items)
		}
		// R3579: a scan whose writes landed feeds the edited-files embed set.
		db.onFileStored = func(path string, cfg *Config) { srv.noteStoredFile(db, cfg, path) }
		srv.doReconcile(db)
		// The schedule drain from synchronous config indexing moved into
		// finishReconcile (seq-reconcile.md#2.4): config files are now indexed in
		// the off-actor walk's apply step, so draining here — before the walk has
		// run — would miss them. R3433
	})
}

// doReconcile runs the actual reconciliation: sources-check, sweep,
// scan, refresh. After sources-check, updates watches for any
// new/removed sources. Sweep drops files that no longer
// classify as Included (R2138, R2142). Called inside the DB actor.
//
// CRC: crc-Server.md | Seq: seq-reconcile.md | R204, R347, R351, R2138, R2142, R3433, R3434
func (srv *Server) doReconcile(db *DB) {
	// A reconcile scan enumeration is already in flight off the actor: coalesce.
	// Mark pending so the walk's completion re-triggers one reconcile, and return
	// without re-running sources-check / sweep / a second walk. R3434
	if db.reconcileWalking {
		db.reconcileWalkPending = true
		return
	}
	if result, err := db.SourcesCheck(); err != nil {
		log.Printf("reconcile: sources check error: %v", err)
	} else {
		if len(result.Added) > 0 {
			log.Printf("reconcile: added %d new source(s)", len(result.Added))
		}
		// An orphaned glob source is reported, not removed (R199), so it is still
		// scanned and stays watched (R3671).
	}
	// R3671, R3670: stop watching what the scan rule no longer covers, then
	// watch every concrete source not yet watched (glob additions among them),
	// before the walk, so a new source is watched before it is scanned.
	srv.unwatchStaleDirs(db)
	srv.watchNewSources(db.Config())
	// Collect source dirs for indexing state
	var sourceDirs []string
	for _, src := range db.Config().Sources {
		sourceDirs = append(sourceDirs, src.Dir)
	}
	srv.setIndexing(sourceDirs)

	// The sweep has no step of its own here: its paths come from the walk's one
	// classification and are removed in the apply turn (R4046).
	// The scan enumeration (8k os.Stat + CheckFile) runs OFF the actor. The
	// stale-file refresh, the indexing-state clear, and the embed pass run when
	// the walk returns — see startReconcileWalk / finishReconcile. R3433
	srv.startReconcileWalk(db)
}

// startReconcileWalk runs the reconcile scan enumeration off the DB actor and,
// when it returns, applies its results and runs the stale-file refresh, the
// schedule drain, the indexing-state clear, and the embed pass back on the actor.
// A walk in flight coalesces (launchReconcileWalk). On the DB actor. R3433, R3434
// CRC: crc-Server.md | Seq: seq-reconcile.md#2.2 | R3433, R3434
func (srv *Server) startReconcileWalk(db *DB) {
	// Snapshots captured on the actor so the walk touches no shared state.
	cfg := db.Config()
	matcher := db.matcher
	ftsCopy := db.fts.Copy()
	empties := db.scanner.emptyFiles.Clone()
	var results *ScanResults
	var walkErr error
	var statuses []microfts2.FileStatus
	var classifyErr error
	var classifyTook time.Duration
	db.launchReconcileWalk(
		func() {
			// Off the actor: a throwaway Scanner bound to private copies. Deferred
			// links keep it from touching the shared, actor-owned LinkTable. R3433
			walker := NewScanner(cfg, matcher, ftsCopy, empties)
			walker.deferLinks = true
			results, walkErr = walker.Scan()
			// Seq: seq-reconcile.md#2.2.2 | R4046: classify once, on the same private
			// copy; the sweep and the refresh both act on this one result.
			start := time.Now()
			statuses, classifyErr = ftsCopy.StaleFiles()
			classifyTook = time.Since(start)
		},
		func() {
			// On the actor: apply the walk's result and act on the classification,
			// in one turn, then the tail.
			log.Printf("reconcile: classified %d files in %v, off the actor", len(statuses), classifyTook.Round(time.Millisecond)) // R4047
			start := time.Now()
			if walkErr != nil {
				log.Printf("reconcile: scan error: %v", walkErr)
			} else {
				db.scanner.emptyFiles = empties // swap the refreshed empty-set in
				db.applyReconcileScan(results)
				srv.watchWalkedDirs(db, results.Dirs) // R3672: fill in the scanned tree
			}
			if classifyErr != nil {
				log.Printf("reconcile: classify error: %v", classifyErr)
			} else {
				db.applyReconcileStatuses(statuses, cfg) // Seq: seq-reconcile.md#2.3.3 | R4046
			}
			log.Printf("reconcile: apply held the actor %v", time.Since(start).Round(time.Millisecond)) // R4047
			srv.finishReconcile(db)
		},
		func() { srv.reconcile() }, // re-trigger a reconcile requested during the walk
	)
}

// finishReconcile runs the reconcile tail on the DB actor after the off-actor
// walk's results have been applied: drain schedule items from the synchronous
// config indexing, clear the indexing state once all queued writes complete, and
// kick the off-slot embed pass. Split out of doReconcile because the enumeration
// now runs off the actor, so the tail must run when the walk returns rather than
// synchronously inside doReconcile. On the DB actor. R3433
// CRC: crc-Server.md | Seq: seq-reconcile.md#2.4 | R1014, R1058, R1292, R1295, R1609, R3414, R3416, R3433
func (srv *Server) finishReconcile(db *DB) {
	// R1014, R3433: schedule items from synchronous config indexing (now in the
	// walk's apply step) drain here, on the actor, after that indexing has run.
	if pending := db.indexer.DrainSchedule(); len(pending) > 0 {
		go srv.processScheduleItems(pending)
	}

	// Clear indexing state after all queued writes complete. R1058
	db.enqueueWrite(func(_ *microfts2.DB) {
		svc(db.svc, func() {
			srv.setIndexing(nil)
			log.Println("reconcile: complete")
		})
	})
	srv.launchFullEmbed(db)
	log.Println("reconcile: queued")
}

// beginEmbedPass claims the single embed-pass slot, returning false if a pass
// is already running. It must run on the db.svc actor (doReconcile does), so
// srv.embedding needs no lock or atomic — the actor serializes the
// check-and-set (R1067's actor discipline, applied to a launch decision).
// CRC: crc-Server.md | R3416
func (srv *Server) beginEmbedPass() bool {
	if srv.embedding {
		return false
	}
	srv.embedding = true
	return true
}

// endEmbedPass releases the embed-pass slot, then starts whatever waited for it:
// a full pass first, which covers any held files, else the held files. Must run
// on the db.svc actor.
// CRC: crc-Server.md | R3416, R3580
func (srv *Server) endEmbedPass() {
	srv.embedding = false
	if srv.db.Closing() {
		return // R3870: no deferred pass starts once the database is closing
	}
	switch {
	case srv.embedFullPending:
		srv.launchFullEmbed(srv.db)
	case len(srv.embedHeld) > 0:
		paths := make([]string, 0, len(srv.embedHeld))
		for p := range srv.embedHeld {
			paths = append(paths, p)
		}
		srv.embedHeld = nil
		srv.launchLimitedEmbed(srv.db, paths)
	}
}

// launchFullEmbed starts the post-reconcile embed pass over the whole index. On
// the db.svc actor. A pass already running defers it to that pass's end, and a
// full pass starting drops the pending and held files, since it covers every
// file stored before it began.
// CRC: crc-Server.md | Seq: seq-reconcile.md#2.4 | R1292, R1295, R1609, R3414, R3416, R3580
func (srv *Server) launchFullEmbed(db *DB) {
	if srv.librarian == nil || !srv.librarian.EmbeddingAvailable() {
		return
	}
	if !srv.beginEmbedPass() {
		srv.embedFullPending = true
		return
	}
	srv.embedFullPending = false
	srv.embedWait.clear()
	srv.embedHeld = nil
	srv.runEmbedPass(db, "reconcile", nil)
}

// noteStoredFile is the scan machinery's report that path's index writes have
// landed (R3579). A path search_exclude covers is never embedded, so it neither
// joins the pending set nor moves its timer — the chat logs change every few
// seconds. On the db.svc actor.
// CRC: crc-Server.md | R3579
func (srv *Server) noteStoredFile(db *DB, cfg *Config, path string) {
	if srv.librarian == nil || !srv.librarian.EmbeddingAvailable() {
		return
	}
	if matchesAnyGlob(path, cfg.SearchExcludes()) { // R4041: the stored scan's snapshot
		return
	}
	if arm, delay := srv.embedWait.note(path, time.Now()); arm {
		srv.armEmbedWait(db, delay)
	}
}

// armEmbedWait arms the debounce's one outstanding timer, which posts its
// firing back to the actor that owns the set. R3579
func (srv *Server) armEmbedWait(db *DB, delay time.Duration) {
	time.AfterFunc(delay, func() {
		svc(db.svc, func() {
			paths, again := srv.embedWait.fire(time.Now())
			if again > 0 {
				srv.armEmbedWait(db, again)
				return
			}
			if len(paths) > 0 {
				srv.launchLimitedEmbed(db, paths)
			}
		})
	})
}

// launchLimitedEmbed embeds just paths. On the db.svc actor. A pass already
// running holds them until it ends (R3580).
// CRC: crc-Server.md | R3580
func (srv *Server) launchLimitedEmbed(db *DB, paths []string) {
	if !srv.beginEmbedPass() {
		if srv.embedHeld == nil {
			srv.embedHeld = make(map[string]struct{}, len(paths))
		}
		for _, p := range paths {
			srv.embedHeld[p] = struct{}{}
		}
		return
	}
	log.Printf("embed: %d file(s) stored since the last pass", len(paths))
	srv.runEmbedPass(db, "stored files", paths)
}

// runEmbedPass runs one embed pass — tag embeddings, then chunk embeddings for
// paths, or for the whole index when paths is nil — off the write slot in a
// plain goroutine (holding no write transaction), so a long embed never freezes
// interleaving UI writes; the pass's EC/EF and tag store writes route back onto
// the write actor in small per-batch closures. The caller has claimed the
// embed-pass guard on the db.svc actor.
// CRC: crc-Server.md | Seq: seq-reconcile.md#2.4 | R1292, R1295, R1609, R3414, R3416, R3580
func (srv *Server) runEmbedPass(db *DB, label string, paths []string) {
	started := db.spawn(workerEmbedPass, func() { // R3870
		// Clear the guard only after this pass's store writes drain, so the
		// next pass's Pass-1 EC check sees them committed (the old
		// one-closure ordering, preserved). The clear is enqueued as a
		// trailing write closure — it runs after every embed write already
		// queued (FIFO) and posts endEmbedPass back to the actor. R3416
		defer func() {
			SyncVoid(db, func(d *DB) error {
				d.enqueueWrite(func(_ *microfts2.DB) {
					svc(d.svc, func() { srv.endEmbedPass() })
				})
				return nil
			})
		}()
		if err := srv.librarian.BatchEmbed(); err != nil {
			log.Printf("%s: batch embed tags: %v", label, err)
		}
		var err error
		if paths == nil {
			err = srv.librarian.BatchEmbedChunks()
		} else {
			err = srv.librarian.BatchEmbedChunksFor(paths)
		}
		if err != nil {
			log.Printf("%s: batch embed chunks: %v", label, err)
		}
	})
	if !started {
		srv.embedding = false // closing: release the slot the caller claimed
	}
}

// processScheduleItems runs EnsureUpcoming for accumulated schedule items
// outside the DB actor so file I/O doesn't block indexing.
func (srv *Server) processScheduleItems(items []scheduleItem) {
	if len(items) == 0 || srv.scheduler == nil {
		return
	}
	// Wire tmp:// log read/write so EnsureUpcoming can shuttle audit
	// chunks through the centralized tmp:// path (R2281 actor route).
	// (R2824)
	srv.scheduler.WriteTmpLog = func(path string, content []byte) error {
		return SyncVoid(srv.db, func(db *DB) error {
			err := db.UpdateTmpFile(path, "markdown", content)
			if err != nil {
				_, err = db.AddTmpFile(path, "markdown", content)
			}
			return err
		})
	}
	srv.scheduler.ReadTmpLog = func(path string) ([]byte, error) {
		return Sync(srv.db, func(db *DB) ([]byte, error) {
			return db.TmpContent(path)
		})
	}
	for _, item := range items {
		if err := srv.scheduler.EnsureUpcoming(item.tag, item.value, item.path); err != nil {
			log.Printf("schedule: EnsureUpcoming error for @%s in %s: %v", item.tag, item.path, err)
		}
	}
	srv.scheduler.WriteTmpLog = nil // clean up
	srv.scheduler.ReadTmpLog = nil
	// Scan picks up new schedule log files for indexing, off the DB actor; this
	// goroutine waits for it, and a failed file is logged by the scan itself.
	// CRC: crc-Server.md | Seq: seq-add.md#2 | R4028
	if _, _, err := srv.db.ScanOffActor(); err != nil {
		log.Printf("schedule: post-scan error: %v", err)
	}
}

// PidFileName is the emergency-kill PID file, ark infrastructure that lives in
// the ark home directory beside ark.sock and index.db — not corpus content.
const PidFileName = "ark.pid"

// CRC: crc-Server.md | R3417 — PID file in the ark home dir, for emergency kill only.
// DECIDED (Bill, 2026-09-17): the PID file lives in the ark home directory, not
// os.TempDir(). The old temp path honored TMPDIR, so a server started from a
// plain shell wrote /tmp/ark_..._.pid while `ark stop` from a nix-shell
// (TMPDIR=/tmp/nix-shell.*) looked elsewhere and reported "no PID file found"
// against a running server. Beside ark.sock the path is TMPDIR-independent.
func PidFilePath(dbPath string) string {
	return filepath.Join(dbPath, PidFileName)
}

// LegacyPidFilePath returns the pre-2026-09-17 temp-dir PID path (a flat
// TMPDIR-derived name). `ark stop` falls back to it once (R3418) so a server
// started by the old binary is still stoppable.
// CRC: crc-Server.md | R3418
func LegacyPidFilePath(dbPath string) string {
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		absPath = dbPath
	}
	name := strings.ReplaceAll(absPath, string(filepath.Separator), "_")
	return filepath.Join(os.TempDir(), "ark"+name+".pid")
}

// JSON request/response helpers

// CRC: crc-Server.md | R229
type searchRequest struct {
	Query           string           `json:"query"`
	About           string           `json:"about"`
	Contains        string           `json:"contains"`
	ContainsTerms   []string         `json:"contains_terms,omitempty"` // R3789: the contains entry's terms, as a list
	Regex           []string         `json:"regex"`
	ExceptRegex     []string         `json:"exceptRegex"`
	LikeFile        string           `json:"likeFile"`
	K               int              `json:"k"`
	Scores          bool             `json:"scores"`
	After           string           `json:"after"`
	Before          string           `json:"before"`
	Chunks          bool             `json:"chunks"`
	Files           bool             `json:"files"`
	Tags            bool             `json:"tags"`
	Filter          []string         `json:"filter"`
	Except          []string         `json:"except"`
	FilterFiles     []string         `json:"filterFiles"`
	ExcludeFiles    []string         `json:"excludeFiles"`
	FilterFileTags  []string         `json:"filterFileTags"`
	ExcludeFileTags []string         `json:"excludeFileTags"`
	Session         string           `json:"session,omitempty"`      // R657: optional session name
	Fuzzy           bool             `json:"fuzzy,omitempty"`        // R748: typo-tolerant search
	NoTmp           bool             `json:"noTmp,omitempty"`        // R687: exclude tmp:// documents
	System          bool             `json:"system,omitempty"`       // R3590: lift the system_exclude fence
	OnlyIfTmp       bool             `json:"onlyIfTmp,omitempty"`    // R686: return 204 if no tmp files
	ChunkFilters    []ChunkFilterRow `json:"chunkFilters,omitempty"` // CRC: crc-Server.md | R1783, R1784
	// R2442, R2453: primary tag predicate in sigil form. Set when
	// `-tag <sigil>` (or `-file-tag <sigil>`) is the only primary
	// driver; the server resolves chunkIDs via the shared TagMatcher
	// and bypasses FTS entirely. Empty string means no primary tag.
	// The accompanying boolean PrimaryFileTag switches the resolver
	// to a file-scoped predicate (every chunk on a matching file).
	PrimaryTagQuery string `json:"primaryTagQuery,omitempty"`
	PrimaryFileTag  bool   `json:"primaryFileTag,omitempty"`
}

// tmpRequest is the body for tmp:// add/update/remove endpoints.
type tmpRequest struct {
	Path     string `json:"path"`
	Strategy string `json:"strategy,omitempty"`
	Content  string `json:"content,omitempty"`
	Encoding string `json:"encoding,omitempty"` // "base64" for binary content
}

// contentBytes returns the decoded content. If Encoding is "base64",
// the content is base64-decoded; otherwise returned as raw bytes.
func (r *tmpRequest) contentBytes() ([]byte, error) {
	if r.Encoding == "base64" {
		return base64.StdEncoding.DecodeString(r.Content)
	}
	return []byte(r.Content), nil
}

type addRequest struct {
	Paths    []string `json:"paths"`
	Strategy string   `json:"strategy"`
}

type removeRequest struct {
	Patterns []string `json:"patterns"`
}

type refreshRequest struct {
	Patterns []string `json:"patterns"`
	Force    bool     `json:"force"` // R3568
}

type resolveRequest struct {
	Patterns []string `json:"patterns"`
}

func buildSearchOpts(req searchRequest) SearchOpts {
	opts := SearchOpts{
		K:               req.K,
		Scores:          req.Scores,
		About:           req.About,
		Contains:        req.Contains,
		ContainsTerms:   req.ContainsTerms, // R3789
		Regex:           req.Regex,
		ExceptRegex:     req.ExceptRegex,
		LikeFile:        req.LikeFile,
		Tags:            req.Tags,
		Filter:          req.Filter,
		Except:          req.Except,
		FilterFiles:     req.FilterFiles,
		ExcludeFiles:    req.ExcludeFiles,
		FilterFileTags:  req.FilterFileTags,
		ExcludeFileTags: req.ExcludeFileTags,
		Fuzzy:           req.Fuzzy,
		NoTmp:           req.NoTmp,
		System:          req.System,
		ChunkFilters:    req.ChunkFilters,
	}
	if req.After != "" {
		if t, err := ParseDate(req.After); err == nil {
			opts.After = t
		}
	}
	if req.Before != "" {
		if t, err := ParseDate(req.Before); err == nil {
			opts.Before = t
		}
	}
	return opts
}

// GetOrCreateSession returns the named session, creating it if needed.
// R641, R648
func (srv *Server) GetOrCreateSession(name string) *Session {
	srv.sessionsMu.Lock()
	defer srv.sessionsMu.Unlock()
	if srv.sessions == nil {
		srv.sessions = make(map[string]*Session)
	}
	s, ok := srv.sessions[name]
	if !ok {
		ttl := srv.db.Config().ParseSessionTTL()
		s = NewSession(name, srv.db.FTS(), ttl)
		srv.sessions[name] = s
	}
	return s
}

// CRC: crc-Server.md | R986, R988
// validateSearchRequest reports what the server can decide about a search
// request from the request alone. A failure here is the caller's, so the
// handler answers 400 — bad input is not an internal failure (R3165,
// specs/http-operations.md), and `/search` is an ordinary handler rather than
// an operation, so it does not inherit that mapping and has to draw the line
// itself.
//
// Patterns are checked with regexp.Compile, the same call microfts2 makes, so
// validation and execution cannot disagree about the dialect. Left to the FTS
// layer an uncompilable pattern surfaces several frames down, where nothing
// can tell a caller's mistake from ark's own — which is how `ark search
// --regex '['` came to report that the server had malfunctioned.
//
// Pure over the decoded request, so the whole table is testable with no
// server. It is the single door: a new decidable-at-the-door rule belongs
// here rather than as another early return in the handler.
// CRC: crc-Server.md | R3399, R110
func validateSearchRequest(req searchRequest) error {
	if req.Chunks && req.Files {
		return errors.New("--chunks and --files are mutually exclusive")
	}
	for _, pat := range req.Regex {
		if _, err := regexp.Compile(pat); err != nil {
			return fmt.Errorf("bad --regex %q: %w", pat, err)
		}
	}
	for _, pat := range req.ExceptRegex {
		if _, err := regexp.Compile(pat); err != nil {
			return fmt.Errorf("bad --except-regex %q: %w", pat, err)
		}
	}
	// The CLI puts only the *first* regex in Regex; every later `-regex` row
	// arrives here as a chunk filter, and BuildChunkFilters hands those
	// straight to microfts2 uncompiled. So this loop, not the one above, is
	// the one that catches what a user actually typed — found by running the
	// real command rather than by re-reading the request struct.
	for _, row := range req.ChunkFilters {
		if row.Mode != "regex" || row.Query == "" {
			continue
		}
		if _, err := regexp.Compile(row.Query); err != nil {
			return fmt.Errorf("bad -regex filter %q: %w", row.Query, err)
		}
	}
	return nil
}

func (srv *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	var req searchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// CRC: crc-Server.md | R3399 — refuse at the door, 400 not 500.
	if err := validateSearchRequest(req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	opts := buildSearchOpts(req)

	// R2442, R2453: primary tag/file-tag predicate. V/F records pin
	// chunkIDs (and fileIDs for file-tag mode) — bypass FTS entirely
	// when no other text primary is set. Stale IDs are skipped.
	if req.PrimaryTagQuery != "" && req.About == "" && req.Contains == "" && len(req.Regex) == 0 && req.LikeFile == "" && !req.Fuzzy {
		chunkIDs, routed := srv.resolvePrimaryTagChunks(req.PrimaryTagQuery, req.PrimaryFileTag)
		results, err := Sync(srv.db, func(db *DB) ([]SearchResultEntry, error) {
			entries, terr := db.SearchTagChunks(chunkIDs, routed, opts)
			if terr != nil {
				return nil, terr
			}
			if req.Tags || req.Chunks {
				return db.FillChunks(entries)
			}
			if req.Files {
				return db.FillFiles(entries)
			}
			return entries, nil
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if req.Tags {
			writeJSON(w, ExtractResultTags(results, srv.db.StrategyTagless))
		} else {
			writeJSON(w, results)
		}
		return
	}

	// R657, R658, R659: session-scoped search
	if req.Session != "" {
		sess := srv.GetOrCreateSession(req.Session)
		var results []SearchResultEntry
		err := sess.RunSearch(req.Query, func(cache *microfts2.ChunkCache) error {
			return SyncVoid(srv.db, func(db *DB) error {
				// R1784, R1787, R1935: combined about coordination.
				if len(opts.ChunkFilters) > 0 || opts.About != "" {
					k := opts.K
					if k == 0 {
						k = 20
					}
					ar, err := ResolveAboutFilters(opts.ChunkFilters, opts.About, k*2, srv.librarian, db.Store(), db.Config())
					if err != nil {
						return err
					}
					if ar.HasAboutResults {
						opts.SetAboutResults(ar.AboutResults)
					}
					opts.SetAboutFilterSets(ar.AboutFilterSets)
					opts.extraOpts = append(opts.extraOpts, ar.Early...)
					opts.extraOpts = append(opts.extraOpts, ar.ChunkFilterOpts...)
					if paths, pathErr := db.FTS().FileIDPaths(); pathErr == nil {
						opts.extraOpts = append(opts.extraOpts, BuildChunkFilters(ar.Remaining, db.LinkTable(), cache, paths, db.Store())...)
					}
					opts.extraOpts = append(opts.extraOpts, ar.Late...)
				}
				var searchErr error
				if req.Fuzzy {
					results, searchErr = db.SearchFuzzy(req.Query, opts)
				} else if req.About != "" || req.Contains != "" || len(req.Regex) > 0 || req.LikeFile != "" {
					results, searchErr = db.SearchSplit(opts)
				} else {
					results, searchErr = db.SearchCombined(req.Query, opts)
				}
				if searchErr != nil {
					return searchErr
				}
				if req.Tags || req.Chunks {
					results, searchErr = db.FillChunksUsing(results, cache)
				} else if req.Files {
					results, searchErr = db.FillFiles(results)
				}
				return searchErr
			})
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if req.Tags {
			writeJSON(w, ExtractResultTags(results, srv.db.StrategyTagless))
		} else {
			writeJSON(w, results)
		}
		return
	}

	// No session — direct through DB actor
	results, err := Sync(srv.db, func(db *DB) ([]SearchResultEntry, error) {
		// R686: onlyIfTmp — return 204 if no tmp files exist
		if req.OnlyIfTmp && !db.HasTmp() {
			return nil, nil // sentinel: caller checks
		}

		done := db.NewSearchCache()
		defer done()

		// R1784, R1787, R1935: combined about coordination.
		if len(opts.ChunkFilters) > 0 || opts.About != "" {
			k := opts.K
			if k == 0 {
				k = 20
			}
			ar, err := ResolveAboutFilters(opts.ChunkFilters, opts.About, k*2, srv.librarian, db.Store(), db.Config())
			if err != nil {
				return nil, err
			}
			if ar.HasAboutResults {
				opts.SetAboutResults(ar.AboutResults)
			}
			opts.SetAboutFilterSets(ar.AboutFilterSets)
			opts.extraOpts = append(opts.extraOpts, ar.Early...)
			opts.extraOpts = append(opts.extraOpts, ar.ChunkFilterOpts...)
			if paths, pathErr := db.FTS().FileIDPaths(); pathErr == nil {
				cache := db.FTS().NewChunkCache()
				opts.extraOpts = append(opts.extraOpts, BuildChunkFilters(ar.Remaining, db.LinkTable(), cache, paths, db.Store())...)
			}
			opts.extraOpts = append(opts.extraOpts, ar.Late...)
		}

		var results []SearchResultEntry
		var err error
		// CRC: crc-Server.md | R749
		if req.Fuzzy {
			results, err = db.SearchFuzzy(req.Query, opts)
		} else if req.About != "" || req.Contains != "" || len(req.Regex) > 0 || req.LikeFile != "" {
			results, err = db.SearchSplit(opts)
		} else {
			results, err = db.SearchCombined(req.Query, opts)
		}
		if err != nil {
			return nil, err
		}

		if req.Tags || req.Chunks {
			results, err = db.FillChunks(results)
		} else if req.Files {
			results, err = db.FillFiles(results)
		}
		return results, err
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// onlyIfTmp sentinel
	if req.OnlyIfTmp && results == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if req.Tags {
		writeJSON(w, ExtractResultTags(results, srv.db.StrategyTagless))
	} else {
		writeJSON(w, results)
	}
}

// CRC: crc-Server.md | Seq: seq-add.md#1.7 | R2955, R4020, R4024
func (srv *Server) handleAdd(w http.ResponseWriter, r *http.Request) {
	var req addRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// R4020: AddScan runs on this handler goroutine, entering the DB actor only
	// for short steps; the chunking runs off it.
	failed, err := srv.db.AddScan(req.Paths, req.Strategy)
	if err != nil {
		// R2955: a file outside every source with no strategy is a
		// client error (nothing to chunk against), not a server fault.
		status := http.StatusInternalServerError
		if errors.Is(err, ErrFileOutsideSource) {
			status = http.StatusBadRequest
		}
		http.Error(w, err.Error(), status)
		return
	}
	// R4024: files that failed to index come back as data. The request itself
	// succeeded (the other files are indexed), so it is a 200; the CLI renders
	// the list and exits non-zero.
	if len(failed) > 0 {
		writeJSON(w, addResponse{Status: "failed", Failed: failed})
		return
	}
	writeJSON(w, addResponse{Status: "ok"})
}

// addResponse is POST /add's reply: "ok", or "failed" with the files that could
// not be indexed. R4024
type addResponse struct {
	Status string       `json:"status"`
	Failed []AddFailure `json:"failed,omitempty"`
}

func (srv *Server) handleRemove(w http.ResponseWriter, r *http.Request) {
	var req removeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := SyncVoid(srv.db, func(db *DB) error {
		return db.Remove(req.Patterns)
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"status": "ok"})
}

// handleScan runs the scan on the handler goroutine, not inside an actor turn,
// so the DB actor stays free while the walk and the chunking run and the request
// waits for them.
// CRC: crc-Server.md | Seq: seq-add.md#2, seq-add.md#2.6 | R4025, R4026, R4027
func (srv *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	results, failed, err := srv.db.ScanOffActor()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// R1014: schedule items from a config file the scan indexed on the actor.
	pending, _ := Sync(srv.db, func(db *DB) ([]scheduleItem, error) {
		return db.indexer.DrainSchedule(), nil
	})
	if len(pending) > 0 {
		go srv.processScheduleItems(pending)
	}
	reply := map[string]any{
		"newFiles":      len(results.NewFiles),
		"newUnresolved": len(results.NewUnresolved),
	}
	if len(failed) > 0 {
		reply["failed"] = failed // R4027
	}
	writeJSON(w, reply)
}

func (srv *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var req refreshRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	queued := 0
	var failed []AddFailure
	var err error
	if req.Force {
		// R3568: dispatch only; each file's scan chunks off the actor.
		err = SyncVoid(srv.db, func(db *DB) error {
			queued, err = db.ForceRefresh(req.Patterns)
			return err
		})
	} else {
		// CRC: crc-Server.md | Seq: seq-add.md#3 | R4029, R4030: on this
		// goroutine, so the actor stays free while the files are re-chunked.
		failed, err = srv.db.RefreshOffActor(req.Patterns)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// Seq: seq-add.md#3.5 | R4030
	pending, _ := Sync(srv.db, func(db *DB) ([]scheduleItem, error) {
		return db.indexer.DrainSchedule(), nil
	})
	if len(pending) > 0 {
		go srv.processScheduleItems(pending)
	}
	reply := map[string]any{"status": "ok", "queued": queued}
	if len(failed) > 0 { // R4031
		reply["status"], reply["failed"] = "failed", failed
	}
	writeJSON(w, reply)
}

// statusOp serves GET /status. The simplest operation shape: one query
// parameter, one actor read, two possible response shapes, and no
// classified errors (any failure is internal).
//
// CRC: crc-HTTPOperation.md | Seq: seq-http-operation.md#1.3 | R3166
type statusOp struct {
	srv    *Server
	wantDB bool
}

func (o *statusOp) init(srv *Server, r *http.Request) {
	o.srv = srv
	o.wantDB = r.URL.Query().Get("db") == "true"
}

// CRC: crc-Server.md | R257, R2477, R2480, R3436
func (o *statusOp) run() (any, error) {
	type statusResult struct {
		status   *StatusInfo
		dbCounts *DBRecordCounts
	}
	// R3436: bind an fts.Copy() view + snapshot the last-reconcile counts and the
	// tmp count in one trivial actor hop, then run the file-record enumeration
	// (Status) and the record-count scan (StatusDB) OFF the actor — so a
	// cold-cache status never holds the actor for the index-wide walk.
	result, err := readStatusOffActor(o.srv.db, func(b statusBinding) (statusResult, error) {
		status, err := b.view.Status(b.counts, b.tmpCount)
		if err != nil {
			return statusResult{}, err
		}
		var dbCounts *DBRecordCounts
		if o.wantDB {
			dbCounts, err = b.view.StatusDB()
			if err != nil {
				return statusResult{}, err
			}
			if dbCounts.Bolt != nil {
				dbCounts.Bolt.Served = true // R3817: the view shares the server's handle
			}
		}
		return statusResult{status, dbCounts}, nil
	})
	if err != nil {
		return nil, err
	}

	// R437-R441: Enrich with UI fields (not DB state — safe outside actor)
	if o.srv.uiRuntime != nil {
		result.status.UIRunning = true
		result.status.UIPort = o.srv.uiPort
	}
	result.status.UIPortTaken = o.srv.uiPortTaken // R3953
	result.status.UIIndexing = len(o.srv.currentlyIndexing()) > 0
	result.status.Memory = memoryStatus() // R3605
	// R3613: the scan backlog lives on the DB actor.
	result.status.Scans, _ = Sync(o.srv.db, func(db *DB) (*ScanBacklog, error) {
		return db.scanBacklog(), nil
	})

	if result.dbCounts != nil {
		return struct {
			*StatusInfo
			DB *DBRecordCounts `json:"db"`
		}{result.status, result.dbCounts}, nil
	}
	return result.status, nil
}

// handleStatusHeap serves POST /status/heap: collect, then write this process's
// Go heap profile to the absolute path given, for `go tool pprof`. It never
// touches the DB, so it runs off the actor.
// CRC: crc-Server.md | R3606
func (srv *Server) handleStatusHeap(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !filepath.IsAbs(req.Path) {
		http.Error(w, "heap profile path must be absolute", http.StatusBadRequest)
		return
	}
	if err := writeHeapProfile(req.Path); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"path": req.Path})
}

// handleStatusCPU serves POST /status/cpu: profile this process's CPU for the
// requested seconds and write the profile to the absolute path given. R3614
// CRC: crc-Server.md | R3614
func (srv *Server) handleStatusCPU(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		Seconds int    `json:"seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !filepath.IsAbs(req.Path) || req.Seconds <= 0 {
		http.Error(w, "cpu profile needs an absolute path and a positive duration", http.StatusBadRequest)
		return
	}
	if err := writeCPUProfile(req.Path, time.Duration(req.Seconds)*time.Second); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"path": req.Path})
}

// handleStatusChunks serves POST /status/chunks — the chunk size statistics
// that `ark status --chunks` used to compute from an index open of its own.
// That open could never succeed: `--chunks` runs *after* the status block has
// already been proxied and printed, so this server was holding the lock
// (R3392, R3393).
//
// There is no tokenize mode here, deliberately. Tokenizing loads the embedding
// model for its vocabulary, which makes the command exclusive-access like
// `embed bench` (R3394), so it never reaches this endpoint. The nil size
// function is the byte fast path — `ChunkContentLens` off the C records, no
// disk I/O — which is what keeps this cheap enough to run on the actor.
// CRC: crc-Server.md | R3393
func (srv *Server) handleStatusChunks(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FilterFiles  []string `json:"filterFiles,omitempty"`
		ExcludeFiles []string `json:"excludeFiles,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	result, err := Sync(srv.db, func(db *DB) (*ChunkStatsResult, error) {
		return db.ChunkStats(req.FilterFiles, req.ExcludeFiles, nil)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, result)
}

// R3379: `?view=` carries the link-view selector, so the proxied door answers
// in the same address space the cold one does. Without it the CLI would have to
// hold a link table of its own while a server holds the index — and a listing
// that differs depending on whether a server is up is exactly the disagreement
// R3359 exists to prevent. An absent or unrecognised value is the default view,
// since an old client asking for no view means the view it always got.
// CRC: crc-Server.md | R3375, R3378, R3379, R3380
func (srv *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	view := LinkViewDefault
	switch r.URL.Query().Get("view") {
	case LinkViewExpand.String():
		view = LinkViewExpand
	case LinkViewCanonical.String():
		view = LinkViewCanonical
	}
	files, err := Sync(srv.db, func(db *DB) ([]string, error) {
		canonical, err := db.Files()
		if err != nil {
			return nil, err
		}
		return db.LinkTable().AddressSpaceFor(canonical, view), nil
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, files)
}

// handleFilesExpand performs R3378's post-match half where the link table
// lives, so `--links` answers the same set through both doors (R3379).
//
// The split is deliberate and mirrors the cold path exactly: matching stays
// client-side (`matchBaseSet`/`filterPaths` take flags and globs the server
// never sees), and only the expansion — which needs the table the CLI cannot
// hold while a server owns the index — crosses the wire. Pushing the match
// across instead would move two CLI helpers server-side to buy nothing.
// CRC: crc-Server.md | R3378, R3379
func (srv *Server) handleFilesExpand(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths []string `json:"paths"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out, err := Sync(srv.db, func(db *DB) ([]string, error) {
		return db.LinkTable().ExpandMatches(req.Paths), nil
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, out)
}

// fileStatusEntry is the JSON response for /files/status.
type fileStatusEntry struct {
	Path       string `json:"path"`
	Status     string `json:"status"` // G=good, S=stale, M=missing, T=tmp
	Bytes      int64  `json:"bytes"`
	ChunkCount int    `json:"chunk_count"`
	ChunkSizes []int  `json:"chunk_sizes,omitempty"`
}

// chunkEntry is the JSON response for /files/chunks.
type chunkEntry struct {
	Path     string `json:"path"`
	Location string `json:"location"`
	Size     int    `json:"size"`
}

func (srv *Server) handleFilesStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Patterns []string `json:"patterns"`
		Chunks   bool     `json:"chunks"` // if true, return per-chunk detail instead
	}
	json.NewDecoder(r.Body).Decode(&req)

	if req.Chunks {
		srv.handleFilesChunks(w, req.Patterns)
		return
	}

	type result struct {
		entries []fileStatusEntry
		err     error
	}
	res, err := Sync(srv.db, func(db *DB) ([]fileStatusEntry, error) {
		files, err := db.Files()
		if err != nil {
			return nil, err
		}
		// R3805: S and M from one walk; M is a file gone from disk now.
		staleList, missingList, _ := db.StaleAndMissing()
		staleSet := make(map[string]bool, len(staleList))
		for _, s := range staleList {
			staleSet[s] = true
		}
		missingSet := make(map[string]bool, len(missingList))
		for _, m := range missingList {
			missingSet[m] = true
		}

		// Build tmp lookup
		tmpInfos := make(map[string]microfts2.TmpFileInfo)
		for _, ti := range db.fts.TmpFileInfos() {
			tmpInfos[ti.Path] = ti
		}

		// R3376: --status answers in the canonical namespace whatever spelling
		// the query used. `files` is db.Files(), which is canonical by
		// construction (R3363), so an alias-spelled query matches nothing
		// until it is resolved into that namespace. GET /files is the door
		// that must NOT resolve — it answers in the address namespace and
		// keeps the caller's prefix (R3364).
		// CRC: crc-Server.md | R3363, R3376
		patterns := req.Patterns
		if lt := db.LinkTable(); lt != nil {
			patterns = make([]string, len(req.Patterns))
			for i, p := range req.Patterns {
				patterns[i] = lt.ResolvePattern(p)
			}
		}

		var entries []fileStatusEntry
		for _, f := range files {
			if len(patterns) > 0 && !matchAny(f, patterns) {
				continue
			}
			if ti, ok := tmpInfos[f]; ok {
				entries = append(entries, fileStatusEntry{
					Path:       ti.Path,
					Status:     "T",
					Bytes:      int64(ti.ContentLen),
					ChunkCount: ti.ChunkCount,
					ChunkSizes: ti.ChunkSizes,
				})
				continue
			}
			status := "G"
			if missingSet[f] {
				status = "M"
			} else if staleSet[f] {
				status = "S"
			}
			var fileBytes int64
			if fi, err := os.Stat(f); err == nil {
				fileBytes = fi.Size()
			}
			sizes := db.ChunkSizes(f)
			entries = append(entries, fileStatusEntry{
				Path:       f,
				Status:     status,
				Bytes:      fileBytes,
				ChunkCount: len(sizes),
				ChunkSizes: sizes,
			})
		}
		return entries, nil
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, res)
}

func (srv *Server) handleFilesChunks(w http.ResponseWriter, patterns []string) {
	res, err := Sync(srv.db, func(db *DB) ([]chunkEntry, error) {
		files, err := db.Files()
		if err != nil {
			return nil, err
		}
		// Build tmp lookup for fast path
		tmpInfos := make(map[string]microfts2.TmpFileInfo)
		for _, ti := range db.fts.TmpFileInfos() {
			tmpInfos[ti.Path] = ti
		}

		var entries []chunkEntry
		for _, f := range files {
			if len(patterns) > 0 && !matchAny(f, patterns) {
				continue
			}
			// tmp files: use overlay info directly
			if ti, ok := tmpInfos[f]; ok {
				for _, ci := range ti.Chunks {
					entries = append(entries, chunkEntry{Path: f, Location: ci.Location, Size: ci.Size})
				}
				continue
			}
			// persistent files: use FTS index
			info, err := db.fts.CheckFile(f)
			if err != nil || info.FileID == 0 {
				continue
			}
			finfo, err := db.fts.FileInfoByID(info.FileID)
			if err != nil {
				continue
			}
			lens, err := db.fts.ChunkContentLens(info.FileID)
			if err != nil {
				continue
			}
			for i, fce := range finfo.Chunks {
				sz := 0
				if i < len(lens) {
					sz = lens[i]
				}
				entries = append(entries, chunkEntry{Path: f, Location: fce.Location, Size: sz})
			}
		}
		return entries, nil
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, res)
}

// matchAny checks if path matches any of the patterns (glob or substring).
func matchAny(path string, patterns []string) bool {
	for _, p := range patterns {
		if strings.Contains(path, p) {
			return true
		}
	}
	return false
}

func (srv *Server) handleStale(w http.ResponseWriter, r *http.Request) {
	stale, err := Sync(srv.db, func(db *DB) ([]string, error) {
		return db.Stale()
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, stale)
}

// handleUIConflicts answers `ark ui conflicts` from the running ui-engine,
// or from disk when the UI is not running.
// CRC: crc-Server.md | R3524
func (srv *Server) handleUIConflicts(w http.ResponseWriter, r *http.Request) {
	if srv.uiRuntime != nil {
		writeJSON(w, srv.uiRuntime.ViewdefCollisions())
		return
	}
	writeJSON(w, ViewdefConflicts(srv.db.Path()))
}

// Discussed-tag store handlers (per-session recall dedup).
// CRC: crc-Server.md | Seq: seq-discussed.md | R2650-R2653, R2659

type discussedAddRequest struct {
	Session string      `json:"session"`
	Tags    []Discussed `json:"tags"`
}

func (srv *Server) handleDiscussedAdd(w http.ResponseWriter, r *http.Request) {
	var req discussedAddRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Session == "" {
		http.Error(w, "session ID required", http.StatusBadRequest)
		return
	}
	if len(req.Tags) == 0 {
		http.Error(w, "no tags specified", http.StatusBadRequest)
		return
	}
	if err := SyncVoid(srv.db, func(db *DB) error {
		for _, t := range req.Tags {
			if err := db.AddDiscussed(req.Session, t.Tag, t.Value); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"status": "ok", "count": len(req.Tags)})
}

type discussedListRequest struct {
	Session string `json:"session"`
	Since   string `json:"since,omitempty"` // duration string
}

func (srv *Server) handleDiscussedList(w http.ResponseWriter, r *http.Request) {
	var req discussedListRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Session == "" {
		http.Error(w, "session ID required", http.StatusBadRequest)
		return
	}
	var since time.Duration
	if req.Since != "" {
		d, err := time.ParseDuration(req.Since)
		if err != nil {
			http.Error(w, "invalid since: "+err.Error(), http.StatusBadRequest)
			return
		}
		since = d
	}
	entries, err := Sync(srv.db, func(db *DB) ([]Discussed, error) {
		return db.ListDiscussed(req.Session, since)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if entries == nil {
		entries = []Discussed{}
	}
	writeJSON(w, entries)
}

type discussedClearRequest struct {
	Session string `json:"session"`
}

func (srv *Server) handleDiscussedClear(w http.ResponseWriter, r *http.Request) {
	var req discussedClearRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Session == "" {
		http.Error(w, "session ID required", http.StatusBadRequest)
		return
	}
	count, err := Sync(srv.db, func(db *DB) (int, error) {
		return db.ClearDiscussed(req.Session)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"status": "ok", "count": count})
}

type discussedPruneRequest struct {
	TTL string `json:"ttl,omitempty"`
}

func (srv *Server) handleDiscussedPrune(w http.ResponseWriter, r *http.Request) {
	var req discussedPruneRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var ttl time.Duration
	if req.TTL != "" {
		d, err := time.ParseDuration(req.TTL)
		if err != nil {
			http.Error(w, "invalid ttl: "+err.Error(), http.StatusBadRequest)
			return
		}
		ttl = d
	}
	count, err := Sync(srv.db, func(db *DB) (int, error) {
		return db.PruneDiscussed(ttl)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"status": "ok", "count": count})
}

// connectionsCleanRequest carries the parameters for POST
// /connections/clean. Sessions limits RD wipes to a specific list
// (empty = wipe across every session). All toggles whether the
// optional record classes (RF, RJ) and tmp:// artifacts are wiped
// alongside the defaults (RC, RD). Checkpoint toggles advancing
// the indexer's FileLength on session JSONLs scoped by Sessions.
// CRC: crc-Server.md | R2744, R2745
type connectionsCleanRequest struct {
	Sessions   []string `json:"sessions,omitempty"`
	All        bool     `json:"all,omitempty"`
	Checkpoint bool     `json:"checkpoint,omitempty"`
}

// connectionsCleanResponse reports per-class deletion counts. tmp://
// artifact counts are reported under tmpConnections / tmpRecall when
// `all` was set. CheckpointFiles reports how many session JSONLs
// had their FileLength advanced when `checkpoint` was set.
// CRC: crc-Server.md | R2744, R2745
type connectionsCleanResponse struct {
	Status          string `json:"status"`
	RC              int    `json:"rc"`
	RD              int    `json:"rd"`
	RM              int    `json:"rm,omitempty"`
	RF              int    `json:"rf,omitempty"`
	RJ              int    `json:"rj,omitempty"`
	TmpConnections  int    `json:"tmpConnections,omitempty"`
	TmpRecall       int    `json:"tmpRecall,omitempty"`
	CheckpointFiles int    `json:"checkpointFiles,omitempty"`
}

// handleConnectionsClean wipes recall-substrate accumulated state to
// help with testing. Default scope is RC across the corpus and RD
// across the specified sessions (or all sessions if Sessions is
// empty). With All=true, also wipes RF, RJ, tmp://connections/* and
// tmp://ARK-RECALL/* documents.
// CRC: crc-Server.md | R2744
func (srv *Server) handleConnectionsClean(w http.ResponseWriter, r *http.Request) {
	var req connectionsCleanRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var resp connectionsCleanResponse
	resp.Status = "ok"

	// RC — always
	rc, err := srv.db.ClearAllDerivedProposals()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	resp.RC = rc

	// RD — scoped by Sessions list or wiped globally
	if len(req.Sessions) == 0 {
		c, err := srv.db.ClearAllDiscussed()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		resp.RD = c
	} else {
		for _, sess := range req.Sessions {
			c, err := srv.db.ClearDiscussed(sess)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			resp.RD += c
		}
	}

	// RM — surface-cooldown, same session scope as RD (R2887)
	if len(req.Sessions) == 0 {
		c, err := srv.db.ClearAllSurfaceCooldown()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		resp.RM = c
	} else {
		for _, sess := range req.Sessions {
			c, err := srv.db.ClearSurfaceCooldown(sess)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			resp.RM += c
		}
	}

	if req.All {
		rf, err := srv.db.ClearAllDerivedFreshness()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		resp.RF = rf

		rj, err := srv.db.ClearAllDerivedRejections()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		resp.RJ = rj

		for _, path := range srv.db.TmpFiles() {
			switch {
			case strings.HasPrefix(path, "tmp://connections/"):
				if err := srv.db.RemoveTmpFile(path); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				resp.TmpConnections++
			case strings.HasPrefix(path, "tmp://ARK-RECALL/"):
				if err := srv.db.RemoveTmpFile(path); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				resp.TmpRecall++
			}
		}
	}
	if req.Checkpoint {
		paths, err := srv.db.SessionJSONLs(req.Sessions)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		for _, p := range paths {
			if _, err := srv.db.CheckpointFile(p); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			resp.CheckpointFiles++
		}
		if srv.recallWatcher != nil {
			srv.recallWatcher.ClearPending(req.Sessions)
		}
	}
	writeJSON(w, resp)
}

func (srv *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	cfg, _ := Sync(srv.db, func(db *DB) (*Config, error) {
		return db.Config(), nil
	})
	writeJSON(w, cfg)
}

func (srv *Server) handleUnresolved(w http.ResponseWriter, r *http.Request) {
	unresolved, err := Sync(srv.db, func(db *DB) ([]UnresolvedRecord, error) {
		return db.Unresolved()
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, unresolved)
}

func (srv *Server) handleResolve(w http.ResponseWriter, r *http.Request) {
	var req resolveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := SyncVoid(srv.db, func(db *DB) error {
		return db.Resolve(req.Patterns)
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"status": "ok"})
}

type tagRequest struct {
	Tags    []string `json:"tags"`
	Context bool     `json:"context"`
}

func (srv *Server) handleTags(w http.ResponseWriter, r *http.Request) {
	tags, err := Sync(srv.db, func(db *DB) ([]TagCount, error) {
		return db.TagList()
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, tags)
}

func (srv *Server) handleTagCounts(w http.ResponseWriter, r *http.Request) {
	var req tagRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	counts, err := Sync(srv.db, func(db *DB) ([]TagCount, error) {
		return db.TagCounts(req.Tags)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, counts)
}

func (srv *Server) handleTagFiles(w http.ResponseWriter, r *http.Request) {
	var req tagRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if req.Context {
		entries, err := Sync(srv.db, func(db *DB) ([]TagContextEntry, error) {
			return db.TagContext(req.Tags)
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, entries)
		return
	}

	files, err := Sync(srv.db, func(db *DB) ([]TagFileInfo, error) {
		return db.TagFiles(req.Tags)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, files)
}

// handleTagChunk returns the tag union at a file or chunk address. An empty
// range yields the file-wide union (DB.AllTagsForFilePath); a non-empty range
// yields the addressed chunk's union (DB.AllTagsAtLocation). Returns
// []TagValue. Backs the index-backed `ark tag chunk` / `ark tag get -all`
// forms.
// CRC: crc-Server.md | R3086, R3087, R3089
func (srv *Server) handleTagChunk(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path  string `json:"path"`
		Range string `json:"range"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	tags, err := Sync(srv.db, func(db *DB) ([]TagValue, error) {
		if req.Range == "" {
			return db.AllTagsForFilePath(req.Path)
		}
		return db.AllTagsAtLocation(req.Path, req.Range)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, tags)
}

// handleTagInspect dumps disk + in-memory @ext state. Read-only.
// CRC: crc-Server.md | R2117
func (srv *Server) handleTagInspect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Scope  string `json:"scope"`
		Target string `json:"target,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Scope == "" {
		req.Scope = ScopeExt
	}
	rep, err := Sync(srv.db, func(db *DB) (*ExtInspectReport, error) {
		return db.InspectExt(InspectOptions{Scope: req.Scope, Target: req.Target})
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, rep)
}

// handleInbox returns inbox entries from the running server. Lets the
// CLI's `ark message inbox` see tmp:// messages that only live in
// server memory.
// CRC: crc-Server.md | R1952
func (srv *Server) handleInbox(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ShowAll         bool `json:"showAll,omitempty"`
		IncludeArchived bool `json:"includeArchived,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	entries, err := Sync(srv.db, func(db *DB) ([]InboxEntry, error) {
		return db.Inbox(req.ShowAll, req.IncludeArchived)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, entries)
}

func (srv *Server) handleTagDefs(w http.ResponseWriter, r *http.Request) {
	var req tagRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defs, err := Sync(srv.db, func(db *DB) ([]TagDefInfo, error) {
		return db.TagDefs(req.Tags)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, defs)
}

// curatePinRequest is the JSON payload for POST /curation/pin.
// CRC: crc-Server.md | R2363
type curatePinRequest struct {
	ChunkID uint64 `json:"chunkID"`
	FileID  uint64 `json:"fileID"`
	Path    string `json:"path"`
}

// handleCuratePin pins a chunk from a web-component context that
// can't reach Lua directly (chunk-row buttons in <ark-search>,
// content-view iframes). Enters the Lua executor so the Go mutation
// and Lua mirror refresh share a single tick.
//
// CRC: crc-Server.md | R2363
func (srv *Server) handleCuratePin(w http.ResponseWriter, r *http.Request) {
	var req curatePinRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.ChunkID == 0 {
		http.Error(w, "chunkID required", http.StatusBadRequest)
		return
	}
	if srv.uiRuntime == nil {
		http.Error(w, "ui runtime not available", http.StatusServiceUnavailable)
		return
	}
	err := srv.uiRuntime.WithLua(func(rt *cli.LuaRuntime) error {
		srv.curation.pin(rt.State, req.ChunkID, req.FileID, req.Path)
		return nil
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// curateDismissRequest is the JSON payload for POST /curation/dismiss.
type curateDismissRequest struct {
	ChunkID uint64 `json:"chunkID"`
}

// handleCurateDismiss removes a pinned chunk from a web-component
// context (the toggle-off path of the content-view pin button).
// Mirror of handleCuratePin; silent no-op when the chunkID is not
// currently pinned.
//
// CRC: crc-Server.md | R2411, R2412
func (srv *Server) handleCurateDismiss(w http.ResponseWriter, r *http.Request) {
	var req curateDismissRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.ChunkID == 0 {
		http.Error(w, "chunkID required", http.StatusBadRequest)
		return
	}
	if srv.uiRuntime == nil {
		http.Error(w, "ui runtime not available", http.StatusServiceUnavailable)
		return
	}
	err := srv.uiRuntime.WithLua(func(rt *cli.LuaRuntime) error {
		srv.curation.dismiss(rt.State, req.ChunkID)
		return nil
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// handleCuratePinned returns the current pinned chunk IDs as JSON
// for web-component consumers (the inline pin-button script reads
// this on DOMContentLoaded to seed visual state). Read-only — no
// Lua-executor entry; reads through Curation.pinnedSnapshot().
//
// CRC: crc-Server.md | R2413, R2414
func (srv *Server) handleCuratePinned(w http.ResponseWriter, r *http.Request) {
	if srv.curation == nil {
		http.Error(w, "curation not available", http.StatusServiceUnavailable)
		return
	}
	snap := srv.curation.pinnedSnapshot()
	ids := make([]uint64, len(snap))
	for i, p := range snap {
		ids[i] = p.ChunkID
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"chunkIDs": ids})
}

// Seq: seq-config-mutate.md

type configPatternRequest struct {
	Pattern string `json:"pattern"`
	Source  string `json:"source"`
}

type configSourceRequest struct {
	Dir string `json:"dir"`
}

type configWhyRequest struct {
	Path string `json:"path"`
}

// configMutate decodes a request, applies a config mutation inside the
// DB actor, saves, and triggers reconciliation. Every config mutation
// handler routes through here, so each one triggers a reconcile (R344).
// CRC: crc-Server.md | R344
func (srv *Server) configMutate(w http.ResponseWriter, r *http.Request, v any, fn func(*Config) error) {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := SyncVoid(srv.db, func(db *DB) error {
		// R3673: fn edits a copy, installed whole; the walk keeps the old one.
		if err := db.MutateConfig(fn); err != nil {
			return err
		}
		// The scheduler reads the vendor, so nothing re-points it. R4039
		return db.SaveConfig()
	}); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	srv.reconcile()
	w.WriteHeader(http.StatusOK)
}

// CRC: crc-Server.md | R152
func (srv *Server) handleConfigAddSource(w http.ResponseWriter, r *http.Request) {
	var req configSourceRequest
	srv.configMutate(w, r, &req, func(c *Config) error { return c.AddSource(req.Dir) })
}

// CRC: crc-Server.md | R160
func (srv *Server) handleConfigRemoveSource(w http.ResponseWriter, r *http.Request) {
	var req configSourceRequest
	srv.configMutate(w, r, &req, func(c *Config) error { return c.RemoveSource(req.Dir) })
}

// CRC: crc-Server.md | R3808 — the reconcile configMutate starts sweeps the
// disabled source's files, or re-indexes an enabled one.
func (srv *Server) handleConfigDisableSource(w http.ResponseWriter, r *http.Request) {
	var req configSourceRequest
	srv.configMutate(w, r, &req, func(c *Config) error { return c.DisableSource(req.Dir) })
}

// CRC: crc-Server.md | R3808
func (srv *Server) handleConfigEnableSource(w http.ResponseWriter, r *http.Request) {
	var req configSourceRequest
	srv.configMutate(w, r, &req, func(c *Config) error { return c.EnableSource(req.Dir) })
}

// configLogsForRequest pairs a log source with the source it records.
type configLogsForRequest struct {
	Dir     string `json:"dir"`
	LogsFor string `json:"logs_for"`
}

// handleConfigSetLogsFor writes one source's logs_for. `ark sources pair` goes
// through here rather than editing ark.toml directly, per the standing rule
// that config mutation never bypasses a running server.
// CRC: crc-Server.md | R3288, R3290
func (srv *Server) handleConfigSetLogsFor(w http.ResponseWriter, r *http.Request) {
	var req configLogsForRequest
	srv.configMutate(w, r, &req, func(c *Config) error {
		return c.SetLogsFor(req.Dir, req.LogsFor)
	})
}

// handleSourcesPair returns the proposed pairings without writing any — the
// caller decides which to accept and writes them back through
// /config/set-logs-for.
// CRC: crc-Server.md | R3290
func (srv *Server) handleSourcesPair(w http.ResponseWriter, r *http.Request) {
	report, err := Sync(srv.db, func(db *DB) (PairingReport, error) {
		return db.Config().ProposeLogsFor(), nil
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, report)
}

// handleChatsList serves `ark chats list` so the CLI reaches the same index the
// server holds (the index is single-process).
// CRC: crc-Server.md | R3284, R3285, R3287
func (srv *Server) handleChatsList(w http.ResponseWriter, r *http.Request) {
	var opts ChatSessionOptions
	if err := json.NewDecoder(r.Body).Decode(&opts); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	sessions, err := Sync(srv.db, func(db *DB) ([]ChatSession, error) {
		return db.ChatSessions(opts)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, sessions)
}

// CRC: crc-Server.md | R153
func (srv *Server) handleConfigAddInclude(w http.ResponseWriter, r *http.Request) {
	var req configPatternRequest
	srv.configMutate(w, r, &req, func(c *Config) error { return c.AddInclude(req.Pattern, req.Source) })
}

// CRC: crc-Server.md | R154
func (srv *Server) handleConfigAddExclude(w http.ResponseWriter, r *http.Request) {
	var req configPatternRequest
	srv.configMutate(w, r, &req, func(c *Config) error { return c.AddExclude(req.Pattern, req.Source) })
}

// CRC: crc-Server.md | R155
func (srv *Server) handleConfigRemovePattern(w http.ResponseWriter, r *http.Request) {
	var req configPatternRequest
	srv.configMutate(w, r, &req, func(c *Config) error { return c.RemovePattern(req.Pattern, req.Source) })
}

type configStrategyRequest struct {
	Pattern  string `json:"pattern"`
	Strategy string `json:"strategy"`
}

func (srv *Server) handleConfigAddStrategy(w http.ResponseWriter, r *http.Request) {
	var req configStrategyRequest
	srv.configMutate(w, r, &req, func(c *Config) error { return c.AddStrategy(req.Pattern, req.Strategy) })
}

// CRC: crc-Server.md | R156
func (srv *Server) handleConfigShowWhy(w http.ResponseWriter, r *http.Request) {
	var req configWhyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	result, err := Sync(srv.db, func(db *DB) (*WhyResult, error) {
		return db.Config().ShowWhy(req.Path)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, result)
}

// extRequest is the shared body for the /ext/* endpoints. value is the
// new value for set/add and the optional filter for remove/accept/
// reject; insight is the optional quoted rationale for candidate, and
// disposition (internal|external) is candidate's accept-target hint.
type extRequest struct {
	Target      string `json:"target"`
	Tag         string `json:"tag"`
	Value       string `json:"value"`
	Insight     string `json:"insight"`
	Disposition string `json:"disposition"`
	Replace     string `json:"replace"` // candidate: "true" collapses on accept (R3105)
}

// extMutate decodes an extRequest and runs an `@ext` mirror mutation
// inside the DB actor. The mirror-file write happens on the actor
// goroutine (temp+rename), not through enqueueWrite. Backs the
// `ark ext` CLI's server-proxy path.
// CRC: crc-Server.md | R3049
func (srv *Server) extMutate(w http.ResponseWriter, r *http.Request, fn func(*DB, extRequest) error) {
	var req extRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := SyncVoid(srv.db, func(db *DB) error { return fn(db, req) }); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// CRC: crc-Server.md | R3049
func (srv *Server) handleExtSet(w http.ResponseWriter, r *http.Request) {
	srv.extMutate(w, r, func(db *DB, req extRequest) error { return db.SetExtTag(req.Target, req.Tag, req.Value) })
}

// CRC: crc-Server.md | R3049
func (srv *Server) handleExtAdd(w http.ResponseWriter, r *http.Request) {
	srv.extMutate(w, r, func(db *DB, req extRequest) error { return db.AddExtTag(req.Target, req.Tag, req.Value) })
}

// CRC: crc-Server.md | R3049, R3246
func (srv *Server) handleExtRemove(w http.ResponseWriter, r *http.Request) {
	srv.extMutate(w, r, func(db *DB, req extRequest) error {
		if req.Disposition == extDispositionInternal {
			return db.RemoveInternalTag(req.Target, req.Tag)
		}
		return db.RemoveExtTag(req.Target, req.Tag, req.Value)
	})
}

// CRC: crc-Server.md | R3057
func (srv *Server) handleExtCandidate(w http.ResponseWriter, r *http.Request) {
	srv.extMutate(w, r, func(db *DB, req extRequest) error {
		return db.CandidateExtTag(req.Target, req.Tag, req.Value, req.Insight, req.Disposition, req.Replace == "true")
	})
}

// CRC: crc-Server.md | R3057
func (srv *Server) handleExtAccept(w http.ResponseWriter, r *http.Request) {
	srv.extMutate(w, r, func(db *DB, req extRequest) error {
		_, err := db.AcceptExtTag(req.Target, req.Tag, req.Value)
		return err
	})
}

// CRC: crc-Server.md | R3057
func (srv *Server) handleExtReject(w http.ResponseWriter, r *http.Request) {
	srv.extMutate(w, r, func(db *DB, req extRequest) error { return db.RejectExtTag(req.Target, req.Tag, req.Value) })
}

// extAmendRequest is POST /ext/amend's body. Every field but Tvid and Tag
// is a pointer because **absent must stay distinguishable from empty**: a
// JSON key the CLI never sent decodes to nil and carries the old line's
// value forward (ExtAmendOpts), whereas an explicitly-sent empty string is
// a real revision — clear the insight, make the proposal name-only.
// CRC: crc-Server.md | R3257
type extAmendRequest struct {
	Tvid        uint64  `json:"tvid"`
	Tag         string  `json:"tag"`
	Value       string  `json:"value"`
	Target      *string `json:"target,omitempty"`
	Insight     *string `json:"insight,omitempty"`
	Disposition *string `json:"disposition,omitempty"`
	Replace     *bool   `json:"replace,omitempty"`
}

// handleExtAmend serves POST /ext/amend — revise one `@ext-candidate` line
// in place. Runs inside the DB actor (SyncVoid), the same
// temp+rename-on-actor path the other /ext mutations take.
// CRC: crc-Server.md | Seq: seq-ext-author.md#6.2.1.1 | R3257
func (srv *Server) handleExtAmend(w http.ResponseWriter, r *http.Request) {
	var req extAmendRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	err := SyncVoid(srv.db, func(db *DB) error {
		return db.AmendExtCandidate(req.Tvid, req.Tag, req.Value, ExtAmendOpts{
			Target:      req.Target,
			Insight:     req.Insight,
			Disposition: req.Disposition,
			Replace:     req.Replace,
		})
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// handleExtPending serves GET /ext/pending — the ledger read. Takes
// repeatable `target` (a TARGET spec, resolved here) and `chunk` (a raw
// chunkid) filters plus `limit`, and returns the ranked []CandidateRow as
// JSON. TARGET resolution is server-side for the same reason every mutating
// verb's is: the index lives here, and the CLI cannot open it while the
// server holds the file lock.
//
// The one /ext handler that is a **read**, so it binds one private read
// view at the top rather than running on the actor — ResolveExtTarget
// reaches the fts Go-side caches, which race the write actor's
// InvalidateCaches off-actor (the O154 class).
// CRC: crc-Server.md | Seq: seq-ext-author.md#7.2.1 | R3259
func (srv *Server) handleExtPending(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rdb := srv.db.withFTS(srv.db.fts.Copy())
	var filter []uint64
	for _, target := range q["target"] {
		filter = append(filter, rdb.ResolveExtTarget(target, "")...)
	}
	for _, raw := range q["chunk"] {
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			http.Error(w, fmt.Sprintf("chunk %q: %v", raw, err), http.StatusBadRequest)
			return
		}
		filter = append(filter, id)
	}
	limit := 0
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil {
			http.Error(w, fmt.Sprintf("limit %q: %v", s, err), http.StatusBadRequest)
			return
		}
		limit = n
	}
	rows, err := rdb.store.PendingCandidates(filter, limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if rows == nil {
		rows = []CandidateRow{} // an empty ledger is `[]`, never JSON null
	}
	writeJSON(w, rows)
}

type fetchRequest struct {
	Path string `json:"path"`
}

// fetchOp serves POST /fetch. Shows the two things statusOp does not: a
// decoded request body, and a failure that is semantically *not found*
// rather than internal — so the wrapper picks 404 without run() naming a
// status code.
//
// CRC: crc-HTTPOperation.md | Seq: seq-http-operation.md#1.4 | R3166, R3168
type fetchOp struct {
	srv       *Server
	req       fetchRequest
	decodeErr error
}

func (o *fetchOp) init(srv *Server, r *http.Request) {
	o.srv = srv
	o.decodeErr = decodeBody(r, &o.req)
}

// CRC: crc-Server.md | R164, R165
func (o *fetchOp) run() (any, error) {
	if o.decodeErr != nil {
		return nil, o.decodeErr
	}
	data, err := Sync(o.srv.db, func(db *DB) ([]byte, error) {
		return db.Fetch(o.req.Path)
	})
	if err != nil {
		return nil, notFound(err)
	}
	return map[string]string{"content": string(data)}, nil
}

// handleChunks serves chunk content for `ark chunks` while the server
// holds the index. Mirrors the CLI's resolution via FetchChunkContent so
// proxy and local output match. R2998
func (srv *Server) handleChunks(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path   string `json:"path"`
		Range  string `json:"range"`
		Anchor string `json:"anchor"`
		Before int    `json:"before"`
		After  int    `json:"after"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	res, err := Sync(srv.db, func(db *DB) (ChunkFetchResult, error) {
		return db.FetchChunkContent(req.Path, req.Range, req.Anchor, req.Before, req.After)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, res)
}

// handleAnchor serves the opinionated @ext TARGET string for a chunk
// (`ark chunks -anchor`) while the server holds the index — the CLI
// counterpart to mcp.suggestExtLocator. R3077
func (srv *Server) handleAnchor(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path  string `json:"path"`
		Range string `json:"range"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	target, err := Sync(srv.db, func(db *DB) (string, error) {
		return db.SuggestAnchor(req.Path, req.Range)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]string{"target": target})
}

// handleGrams serves trigram counts for `ark grams`. R2999
func (srv *Server) handleGrams(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query string `json:"query"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	grams, err := Sync(srv.db, func(db *DB) ([]GramCount, error) {
		return db.GramCounts(req.Query)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, grams)
}

// handleScheduleTags serves the `ark schedule tags` summary lines. R3000
func (srv *Server) handleScheduleTags(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Values bool `json:"values"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	lines, err := Sync(srv.db, func(db *DB) ([]string, error) {
		return db.ScheduleTagSummary(req.Values), nil
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, lines)
}

// CRC: crc-Server.md | R202 — POST /config/sources-check runs glob reconciliation
func (srv *Server) handleSourcesCheck(w http.ResponseWriter, r *http.Request) {
	result, err := Sync(srv.db, func(db *DB) (*SourcesCheckResult, error) {
		return db.SourcesCheck()
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, result)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("json encode error: %v", err)
	}
}

// CRC: crc-Server.md | Seq: seq-server-startup.md
func (srv *Server) handleUIReload(w http.ResponseWriter, r *http.Request) {
	if err := srv.ReloadUIEngine(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{
		"status": "ok",
		"port":   srv.uiPort,
	})
}

// currentlyIndexing returns the list of source dirs currently being indexed.
// CRC: crc-Server.md
func (srv *Server) currentlyIndexing() []string {
	srv.indexingMu.Lock()
	defer srv.indexingMu.Unlock()
	if srv.indexingSources == nil {
		return []string{}
	}
	result := make([]string, len(srv.indexingSources))
	copy(result, srv.indexingSources)
	return result
}

// setIndexing updates the list of currently indexing sources.
func (srv *Server) setIndexing(sources []string) {
	srv.indexingMu.Lock()
	defer srv.indexingMu.Unlock()
	if sources == nil {
		srv.indexingSources = nil
		return
	}
	srv.indexingSources = append([]string{}, sources...)
}

// handleTmpAdd adds a tmp:// document.
// CRC: crc-Server.md | R685
func (srv *Server) handleTmpAdd(w http.ResponseWriter, r *http.Request) {
	var req tmpRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Path == "" {
		http.Error(w, "path required", http.StatusBadRequest)
		return
	}
	strategy := req.Strategy
	if strategy == "" {
		strategy = "lines"
	}
	content, err := req.contentBytes()
	if err != nil {
		http.Error(w, "invalid base64 content: "+err.Error(), http.StatusBadRequest)
		return
	}
	log.Printf("tmp add: path=%s encoding=%q content_len=%d raw_len=%d", req.Path, req.Encoding, len(content), len(req.Content))
	fid, err := Sync(srv.db, func(db *DB) (uint64, error) {
		return db.AddTmpFile(req.Path, strategy, content)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	// CRC: crc-Server.md | R2282 — pubsub publish is now centralized
	// in db.AddTmpFile via PubSub.PublishTmpDiff; the manual
	// PublishAndWatch call that used to live here is removed.
	// Schedule processing still needs the extracted tags.
	tagValues := ExtractTagValues(content, strategy)
	if srv.scheduler != nil {
		var pending []scheduleItem
		cfg := srv.db.Config()
		for _, tv := range tagValues {
			if cfg.IsScheduleTag(tv.Tag) && tv.Value != "" {
				pending = append(pending, scheduleItem{tag: tv.Tag, value: tv.Value, path: req.Path})
			}
		}
		if len(pending) > 0 {
			go srv.processScheduleItems(pending)
		}
	}
	writeJSON(w, map[string]uint64{"fileid": fid})
}

// handleTmpUpdate updates an existing tmp:// document.
// CRC: crc-Server.md | R685
func (srv *Server) handleTmpUpdate(w http.ResponseWriter, r *http.Request) {
	var req tmpRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Path == "" {
		http.Error(w, "path required", http.StatusBadRequest)
		return
	}
	strategy := req.Strategy
	if strategy == "" {
		strategy = "lines"
	}
	content, err := req.contentBytes()
	if err != nil {
		http.Error(w, "invalid base64 content: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := SyncVoid(srv.db, func(db *DB) error {
		return db.UpdateTmpFile(req.Path, strategy, content)
	}); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	// R2282: publish is now centralized in db.UpdateTmpFile.
	w.WriteHeader(http.StatusOK)
}

// handleTmpRemove removes a tmp:// document.
// CRC: crc-Server.md | R685
func (srv *Server) handleTmpRemove(w http.ResponseWriter, r *http.Request) {
	var req tmpRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := SyncVoid(srv.db, func(db *DB) error {
		return db.RemoveTmpFile(req.Path)
	}); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// handleTmpList lists all tmp:// paths.
// CRC: crc-Server.md | R685
func (srv *Server) handleTmpList(w http.ResponseWriter, r *http.Request) {
	paths, _ := Sync(srv.db, func(db *DB) ([]string, error) {
		return db.TmpFiles(), nil
	})
	writeJSON(w, paths)
}

// handleTmpAppend appends content to a tmp:// document (creating it if needed).
// CRC: crc-Server.md | Seq: seq-pubsub.md
func (srv *Server) handleTmpAppend(w http.ResponseWriter, r *http.Request) {
	var req tmpRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Path == "" || req.Content == "" {
		http.Error(w, "path and content required", http.StatusBadRequest)
		return
	}
	if req.Strategy == "" {
		req.Strategy = "markdown"
	}
	content, err := req.contentBytes()
	if err != nil {
		http.Error(w, "invalid base64 content: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := SyncVoid(srv.db, func(db *DB) error {
		_, err := db.AppendTmpFile(req.Path, req.Strategy, content)
		return err
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// R2282: publish is now centralized in db.AppendTmpFile.
	w.WriteHeader(http.StatusOK)
}

// handleSubscribe processes subscribe/cancel/list/stats requests. R778-R788
// CRC: crc-Server.md | Seq: seq-pubsub.md | R2782
// CRC: crc-PubSub.md | R814, R820
func (srv *Server) handleSubscribe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Session string `json:"session"`
		Cancel  bool   `json:"cancel"`
		List    bool   `json:"list"`
		Stats   bool   `json:"stats"`
		Subs    []struct {
			// R2442, R2457, R2460: sigil-form tag query. The leading
			// sigil and internal separator carry name/value match
			// modes. `Kind` selects "tag" (chunk-precise) or
			// "file-tag" (file-scoped). Default is "tag".
			Tag          string   `json:"tag"`
			Kind         string   `json:"kind"`
			FilterFiles  []string `json:"filter_files"`
			ExcludeFiles []string `json:"exclude_files"`
		} `json:"subs"`
		// For cancel: the sigil-form predicate to drop. Name-only
		// cancels all subs whose name matches; name+value cancels
		// subs whose stored predicate accepts (name, value).
		Tag string `json:"tag"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.List {
		writeJSON(w, srv.pubsub.List(req.Session))
		return
	}
	if req.Stats {
		writeJSON(w, srv.pubsub.Stats(req.Session))
		return
	}
	if req.Cancel {
		// R2458: the cancel target is a sigil-form predicate; we
		// forward the name and value strings to PubSub.Cancel which
		// drops every entry whose stored Predicate accepts them.
		name, value := "", ""
		if req.Tag != "" {
			p, err := ParseMatchSyntax(req.Tag)
			if err != nil {
				http.Error(w, fmt.Sprintf("bad cancel tag %q: %v", req.Tag, err), http.StatusBadRequest)
				return
			}
			name = strings.ToLower(p.NameStr)
			if p.ValueMode != ValueAny {
				value = p.ValueStr
			}
		}
		srv.pubsub.Cancel(req.Session, name, value)
		w.WriteHeader(http.StatusOK)
		return
	}
	// Subscribe
	var subs []*TagSub
	for _, s := range req.Subs {
		// R941, R3595: a sub with no file filters inherits search_exclude,
		// read from the current config at delivery rather than copied here.
		inheritNoise := len(s.FilterFiles) == 0 && len(s.ExcludeFiles) == 0
		p, err := ParseMatchSyntax(s.Tag)
		if err != nil {
			http.Error(w, fmt.Sprintf("bad tag %q: %v", s.Tag, err), http.StatusBadRequest)
			return
		}
		kind := TagSubChunk
		if s.Kind == "file-tag" {
			kind = TagSubFile
		}
		sub := &TagSub{
			Kind:         kind,
			Predicate:    p,
			FilterFiles:  s.FilterFiles,
			ExcludeFiles: s.ExcludeFiles,
			InheritNoise: inheritNoise,
		}
		subs = append(subs, sub)
	}
	srv.pubsub.Subscribe(req.Session, subs)
	w.WriteHeader(http.StatusOK)
}

// handleSubscribers returns the count of subscriptions whose predicate
// would accept a synthesized (tag, value) pair. Read-only.
// CRC: crc-Server.md | Seq: seq-subscriber-presence.md | R2805
func (srv *Server) handleSubscribers(w http.ResponseWriter, r *http.Request) {
	tag := r.URL.Query().Get("tag")
	if tag == "" {
		http.Error(w, "tag required", http.StatusBadRequest)
		return
	}
	p, err := ParseMatchSyntax(tag)
	if err != nil {
		http.Error(w, fmt.Sprintf("bad tag %q: %v", tag, err), http.StatusBadRequest)
		return
	}
	name := strings.ToLower(p.NameStr)
	value := ""
	if p.ValueMode != ValueAny {
		value = p.ValueStr
	}
	count := srv.pubsub.SubscriberCount(name, value)
	writeJSON(w, map[string]int{"count": count})
}

// handleMonitorControl appends one pause/resume record to
// `~/.ark/monitoring/<class>.jsonl` via the write actor. Enforces the
// state-already-set guard before the append.
// CRC: crc-Server.md | Seq: seq-luhmann-supervisor.md | R2787, R2788, R2863
func (srv *Server) handleMonitorControl(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Class  string `json:"class"`
		Kind   string `json:"kind"`
		Reason string `json:"reason,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !IsKnownMonitorClass(req.Class) {
		http.Error(w, fmt.Sprintf("unknown monitor class %q", req.Class), http.StatusBadRequest)
		return
	}
	if req.Kind != "pause" && req.Kind != "resume" {
		http.Error(w, fmt.Sprintf("kind must be pause or resume, got %q", req.Kind), http.StatusBadRequest)
		return
	}
	if err := CheckMonitorControlGuard(srv.db.Path(), req.Class, req.Kind); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err := AppendMonitorControl(srv.db, srv.db.Path(), req.Class, req.Kind, req.Reason); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// handleLuhmannRecord appends one supervisor record to
// `~/.ark/monitoring/luhmann.jsonl` via the write actor.
// CRC: crc-Server.md | Seq: seq-luhmann-supervisor.md | R2794, R2795, R2861
func (srv *Server) handleLuhmannRecord(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind      string `json:"kind"`
		Class     string `json:"class"`
		Nonce     int    `json:"nonce"`
		TaskID    string `json:"task_id"`
		Reason    string `json:"reason"`
		Crashes   *int   `json:"crashes,omitempty"`
		QuitEarly *int   `json:"quit_early,omitempty"`
		Backoff   int    `json:"backoff"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Class == "" {
		http.Error(w, "class required", http.StatusBadRequest)
		return
	}
	switch req.Kind {
	case "spawn", "respawn":
		if req.TaskID == "" {
			http.Error(w, "task_id required for spawn/respawn", http.StatusBadRequest)
			return
		}
	case "exit", "crash", "quit-early":
		if req.Reason == "" {
			http.Error(w, "reason required for exit/crash/quit-early", http.StatusBadRequest)
			return
		}
	default:
		http.Error(w, fmt.Sprintf("kind must be spawn/respawn/exit/crash/quit-early, got %q", req.Kind), http.StatusBadRequest)
		return
	}
	// Both counters recompute from the previous record (R2861): a
	// healthy exit resets both; a crash increments crashes and holds
	// quit_early; a quit-early increments quit_early and holds crashes;
	// spawn/respawn carry both forward (the default branches).
	prevCrashes, prevQuitEarly, _ := PrevCounters(srv.db.Path(), req.Class)
	var crashes int
	switch {
	case req.Crashes != nil:
		crashes = *req.Crashes
	case req.Kind == "exit":
		crashes = 0
	case req.Kind == "crash":
		crashes = prevCrashes + 1
	default:
		crashes = prevCrashes
	}
	var quitEarly int
	switch {
	case req.QuitEarly != nil:
		quitEarly = *req.QuitEarly
	case req.Kind == "exit":
		quitEarly = 0
	case req.Kind == "quit-early":
		quitEarly = prevQuitEarly + 1
	default:
		quitEarly = prevQuitEarly
	}
	rec := LuhmannRecord{
		Kind:      req.Kind,
		Class:     req.Class,
		Nonce:     req.Nonce,
		TaskID:    req.TaskID,
		Reason:    req.Reason,
		Crashes:   crashes,
		QuitEarly: quitEarly,
		Backoff:   req.Backoff,
	}
	if err := AppendLuhmannRecord(srv.db, srv.db.Path(), rec); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// R3034: a terminal exit for the bloodhound class deregisters the pool
	// secretary from the watcher's roster (symmetric with reserve-nonce
	// --luhmann's registration, R3033). Self-gated on class + kind, so a
	// spawn/respawn or another class is a no-op.
	srv.recallWatcher.DeregisterPoolSecretary(req.Class, req.Kind, uint64(req.Nonce))
	writeJSON(w, map[string]int{"crashes": crashes, "quit_early": quitEarly})
}

// handleLuhmannNext is the orchestrator's blocking drain tube (R3010): GET so
// any client drives it like recall's `next`. The ownership lease is keyed on
// ?session; ?mode ∈ {plain,first,force} is the claim intent (R3013); ?keepalive
// overrides the idle window in seconds (R3016). Disposition → headers:
// X-Luhmann-Exit signals stand-down (you don't have ownership); X-Luhmann-Reclaim
// signals re-invoke --first (there are no sessions); neither on a normal
// work/keepalive return. The body is crank-handle prose the skill acts on.
// CRC: crc-Server.md, crc-LuhmannCLI.md | Seq: seq-bloodhound-cli.md#1.5 | R3010, R3013, R3014, R3016, R3317
func (srv *Server) handleLuhmannNext(w http.ResponseWriter, r *http.Request) {
	// R3317: the seat claimant identifies itself in the identity field. Note the
	// sibling `handleListen` keeps a plain `session` parameter on purpose — that
	// one names a pubsub *subscription*, not a Claude Code session.
	session := r.URL.Query().Get(ClientSessionField)
	if session == "" {
		http.Error(w, ClientSessionField+" required", http.StatusBadRequest)
		return
	}
	mode := luhmannModePlain
	switch r.URL.Query().Get("mode") {
	case "first":
		mode = luhmannModeFirst
	case "force":
		mode = luhmannModeForce
	}
	var keepalive time.Duration
	if s := r.URL.Query().Get("keepalive"); s != "" {
		if n, err := strconv.Atoi(s); err == nil {
			keepalive = time.Duration(n) * time.Second
		}
	}
	body, disp, rerr := srv.LuhmannNext(r.Context(), session, mode, keepalive)
	if rerr != nil {
		return // client disconnect or cancellation — nothing to deliver
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	switch disp {
	case luhmannDispExit:
		w.Header().Set("X-Luhmann-Exit", "1") // R3014: foreign owner → stand down
	case luhmannDispReclaim:
		w.Header().Set("X-Luhmann-Reclaim", "1") // R3014: unowned → re-invoke --first
	}
	w.Write([]byte(body))
}

// handleBloodhoundSearch creates a CLI-hunt request doc (R3021) after gating on a
// live Luhmann (R3020) and — without `--wait` — a non-busy pool (R3022). Returns
// the hunt id the CLI blocks on and prints under. Submits nothing on either gate.
// CRC: crc-Server.md | Seq: seq-bloodhound-cli.md#1.1 | R3020, R3021, R3022
func (srv *Server) handleBloodhoundSearch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Payload string `json:"payload"`
		Wait    bool   `json:"wait"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Payload) == "" {
		http.Error(w, "payload required", http.StatusBadRequest)
		return
	}
	// R3020: Luhmann-or-error — no orchestrator, no curator; submit nothing.
	if srv.LuhmannOwner() == "" {
		http.Error(w, "orchestrator not running (no Luhmann session is draining `next`)", http.StatusServiceUnavailable)
		return
	}
	// R3022: without --wait, a full pool fails fast rather than queueing.
	if !req.Wait && srv.recallWatcher != nil && srv.recallWatcher.PoolBusy() {
		http.Error(w, "bloodhound pool is busy; retry with --wait", http.StatusTooManyRequests)
		return
	}
	id, err := srv.recallAgentBuilder.BloodhoundCLIOpen(req.Payload)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"id": id})
}

// handleBloodhoundPrep answers `ark bloodhound search --prep`: the prepared
// hunt doc, built and returned in one round trip. It skips the Luhmann gate
// (R3020) and the busy gate (R3022) because it borrows neither Luhmann nor a
// pool slot, and it opens no request doc, so nothing is left to reap.
// CRC: crc-Server.md | Seq: seq-bloodhound-cli.md#3.2 | R4051, R4053
func (srv *Server) handleBloodhoundPrep(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Payload string `json:"payload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Payload) == "" {
		http.Error(w, "payload required", http.StatusBadRequest)
		return
	}
	if srv.recallWatcher == nil {
		http.Error(w, "recall watcher not running", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Write([]byte(srv.recallWatcher.PrepHunt(req.Payload)))
}

// handleBloodhoundResult blocks until the hunt's result tag fires or the timeout
// elapses (R3021, R3022), then returns the result-doc JSONL. A clean timeout sets
// X-Bloodhound-Timeout with an empty body; an empty hunt returns an empty body.
// CRC: crc-Server.md | Seq: seq-bloodhound-cli.md#1.6 | R3021, R3029
func (srv *Server) handleBloodhoundResult(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		http.Error(w, "id required", http.StatusBadRequest)
		return
	}
	timeout := 300 * time.Second
	if s := r.URL.Query().Get("timeout"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			timeout = time.Duration(n) * time.Second
		}
	}
	jsonl, ok, rerr := srv.recallAgentBuilder.BloodhoundCLIResult(r.Context(), id, timeout)
	if rerr != nil {
		return // client disconnect or cancellation
	}
	if !ok {
		w.Header().Set("X-Bloodhound-Timeout", "1") // R3022: bounded wait elapsed
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Write([]byte(jsonl))
}

// handleBloodhoundAdd is Luhmann's result stencil (R3027): each call appends one
// curated finding to the result-doc accumulator; `{"done": true}` writes the
// result doc and flips its tag to @ark-bloodhound-cli-result: <id>, waking the
// CLI. The hunt id is derived from the request-doc path in `result`.
// CRC: crc-Server.md | Seq: seq-bloodhound-cli.md#1.5.2 | R3027, R3028
func (srv *Server) handleBloodhoundAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Result string `json:"result"` // request-doc path tmp://BLOODHOUND-CLI/<id>
		Loc    string `json:"loc"`    // curated finding <path>:<range>
		Note   string `json:"note"`
		Chunk  string `json:"chunk"`
		Done   bool   `json:"done"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !strings.HasPrefix(req.Result, bloodhoundCLIPrefix) {
		http.Error(w, "result must be a tmp://BLOODHOUND-CLI/<id> path", http.StatusBadRequest)
		return
	}
	id := cliRequestID(req.Result)
	if req.Done {
		if err := srv.recallAgentBuilder.BloodhoundCLIAddDone(id); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"status": "ok"})
		return
	}
	if err := srv.recallAgentBuilder.BloodhoundCLIAdd(id, req.Loc, req.Note, req.Chunk); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"status": "ok"})
}

// handleListen long-polls for notifications.
// CRC: crc-Server.md | Seq: seq-pubsub.md
// CRC: crc-PubSub.md | R789-R794
func (srv *Server) handleListen(w http.ResponseWriter, r *http.Request) {
	session := r.URL.Query().Get("session")
	if session == "" {
		http.Error(w, "session required", http.StatusBadRequest)
		return
	}
	timeoutStr := r.URL.Query().Get("timeout")
	timeout := 120 * time.Second
	if timeoutStr != "" {
		if secs, err := strconv.Atoi(timeoutStr); err == nil {
			timeout = time.Duration(secs) * time.Second
		}
	}
	events := srv.pubsub.Listen(session, timeout)
	if len(events) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Write([]byte(FormatMarkdown(events)))
}

// registerLuaFunctions registers Go functions on the Lua mcp table
// via the passive execution path (no UI update push).
// handleScheduleSearch queries the schedule range via EventScheduler.QueryRange
// (recurrence specs + schedule logs, no DB buckets). R914-R920
// CRC: crc-Server.md | Seq: seq-scheduling.md
func (srv *Server) handleScheduleSearch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Date string `json:"date"`
		Tag  string `json:"tag"`
		Gaps bool   `json:"gaps"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Parse using same grammar as schedule tags
	// CRC: crc-CLI.md | R915, R1015
	loc := time.Now().Location()
	dr, err := ParseDateValue(req.Date, "", loc)
	if err != nil {
		http.Error(w, "bad date: "+err.Error(), http.StatusBadRequest)
		return
	}
	// R1027: compute events from schedule logs
	events := srv.scheduler.QueryRange(dr.Start, dr.End, req.Tag, req.Gaps)
	// CRC: crc-Server.md | R3397 — suppression travels with the events, so
	// the CLI never opens the index this server is holding to look it up.
	srv.scheduler.MarkSuppressed(events)
	writeJSON(w, events)
}

// errScheduleTagNotFound reports that the requested @tag was not present in
// the file rescheduleTag was asked to rewrite. R925
var errScheduleTagNotFound = errors.New("tag not found in file")

// errScheduleBadValue: rescheduleTag refused a new value that does not parse. R3724
var errScheduleBadValue = errors.New("new schedule value does not parse")

// rescheduleResult reports the value rewrite computed by rescheduleTag.
type rescheduleResult struct {
	Old string
	New string
}

// rescheduleTag rewrites the date portion of the @tag value in the file at
// path to newStart (and ..newEnd when non-empty), preserving the trailing
// description text. Disk paths write via os.WriteFile + reconcile; tmp:// paths
// route through db.UpdateTmpFile (the centralized write actor + publish path,
// R2281). When dryRun is true the change is computed without writing. Shared by
// the HTTP handler (handleScheduleChange) and the mcp:reschedule Lua binding.
// CRC: crc-Server.md | Seq: seq-scheduling.md | R894, R921, R922, R923, R925, R2842, R2843
func (srv *Server) rescheduleTag(path, tag, newStart, newEnd string, dryRun bool) (rescheduleResult, error) {
	// R3724: refuse a new value that would not parse, before touching the file.
	// CRC: crc-Server.md | R3724
	newRange := newStart
	if newEnd != "" {
		newRange += ".." + newEnd
	}
	if err := ScheduleParseError(newRange, time.Local); err != nil {
		return rescheduleResult{}, fmt.Errorf("%w: %q: %v", errScheduleBadValue, newRange, err)
	}
	isTmp := strings.HasPrefix(path, "tmp://")

	// Read source content. A tmp:// document is UTF-8; a file keeps its own encoding (R3662).
	var content []byte
	enc := EncodingUTF8
	if isTmp {
		c, err := Sync(srv.db, func(db *DB) ([]byte, error) {
			return db.TmpContent(path)
		})
		if err != nil {
			return rescheduleResult{}, fmt.Errorf("read tmp:// content: %w", err)
		}
		content = c
	} else {
		c, e, err := ReadEditableText(path) // R3662
		if err != nil {
			return rescheduleResult{}, fmt.Errorf("read file: %w", err)
		}
		content, enc = c, e
	}

	// Find the tag line and rewrite the date portion. R922
	prefix := "@" + tag + ":"
	lines := strings.Split(string(content), "\n")
	var result rescheduleResult
	found := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		pos := strings.Index(trimmed, prefix)
		if pos < 0 {
			continue
		}
		oldValue := strings.TrimSpace(trimmed[pos+len(prefix):])
		// Parse old value to extract description text.
		loc := time.Now().Location()
		dr, err := ParseDateValue(oldValue, "", loc)
		if err != nil {
			continue
		}

		// Build new value: newStart [..newEnd] description.
		newValue := newStart
		if newEnd != "" {
			newValue += ".." + newEnd
		}
		if dr.Description != "" {
			newValue += " " + dr.Description
		}
		result = rescheduleResult{Old: oldValue, New: newValue}

		if dryRun {
			return result, nil
		}

		// Replace the line.
		lines[i] = strings.Replace(line, oldValue, newValue, 1)
		found = true
		break
	}

	if !found {
		return rescheduleResult{}, errScheduleTagNotFound
	}

	// Write back via the appropriate destination. (R2842, R2843)
	newContent := []byte(strings.Join(lines, "\n"))
	if isTmp {
		if err := SyncVoid(srv.db, func(db *DB) error {
			return db.UpdateTmpFile(path, "markdown", newContent)
		}); err != nil {
			return rescheduleResult{}, fmt.Errorf("write tmp:// content: %w", err)
		}
	} else {
		if err := os.WriteFile(path, EncodeText(newContent, enc), 0644); err != nil {
			return rescheduleResult{}, fmt.Errorf("write file: %w", err)
		}
		// Disk path: trigger re-index via reconcile. tmp:// path already
		// publishes through UpdateTmpFile's R2281-wired path.
		srv.reconcile()
	}

	return result, nil
}

// handleScheduleChange rewrites a date in a schedule tag value. Thin HTTP
// wrapper over rescheduleTag, which handles disk vs tmp:// routing and the
// centralized write actor + publish path per R2281.
// CRC: crc-Server.md | Seq: seq-scheduling.md | R921, R922, R923, R925, R2842, R2843
func (srv *Server) handleScheduleChange(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path     string `json:"path"`
		Tag      string `json:"tag"`
		NewStart string `json:"new_start"`
		NewEnd   string `json:"new_end"`
		DryRun   bool   `json:"dry_run"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Path == "" || req.Tag == "" || req.NewStart == "" {
		http.Error(w, "path, tag, and new_start are required", http.StatusBadRequest)
		return
	}

	result, err := srv.rescheduleTag(req.Path, req.Tag, req.NewStart, req.NewEnd, req.DryRun)
	if err != nil {
		if errors.Is(err, errScheduleBadValue) {
			http.Error(w, err.Error(), http.StatusBadRequest)
		} else if errors.Is(err, errScheduleTagNotFound) {
			http.Error(w, err.Error(), http.StatusNotFound)
		} else {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
		return
	}
	if req.DryRun {
		writeJSON(w, map[string]string{"old": result.Old, "new": result.New})
		return
	}
	w.WriteHeader(http.StatusOK)
}

// upcomingEntry is the JSON shape returned by handleScheduleUpcoming.
type upcomingEntry struct {
	Tag      string    `json:"tag"`
	Value    string    `json:"value"`
	Path     string    `json:"path"`
	NextFire time.Time `json:"next_fire"`
}

// handleScheduleUpcoming reports next-fire entries from the in-memory
// priority queue. POST body: {"tag": "name" or ""} (empty = all tags).
// CRC: crc-Server.md | R2838
func (srv *Server) handleScheduleUpcoming(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tag string `json:"tag"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if srv.scheduler == nil {
		writeJSON(w, []upcomingEntry{})
		return
	}
	events := srv.scheduler.Upcoming(req.Tag)
	out := make([]upcomingEntry, len(events))
	for i, e := range events {
		out[i] = upcomingEntry{
			Tag:      e.Tag,
			Value:    e.Value,
			Path:     e.Path,
			NextFire: e.NextFire,
		}
	}
	writeJSON(w, out)
}

// scheduleLogResponse is the JSON shape returned by handleScheduleLogs
// for a single (tag, source) chunk.
type scheduleLogResponse struct {
	Tag       string                  `json:"tag"`
	Source    string                  `json:"source"`
	Lifecycle string                  `json:"lifecycle"`
	Fired     []string                `json:"fired"`
	Specs     []scheduleLogSpecMarker `json:"specs"`
	CheckGaps []string                `json:"check_gaps,omitempty"`
}

type scheduleLogSpecMarker struct {
	Kind string    `json:"kind"`
	Time time.Time `json:"time"`
	Spec string    `json:"spec"`
}

// handleScheduleLogs reads the audit log for a tag and (optional)
// source. tmp:// reads go through the tmp:: overlay so they only work
// while the server is up; disk reads also work cold (handled directly
// by the CLI for disk paths), but the server-side handler covers both
// for cases where the CLI proxies regardless.
// CRC: crc-Server.md | R2839
func (srv *Server) handleScheduleLogs(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tag    string `json:"tag"`
		Source string `json:"source"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Tag == "" {
		http.Error(w, "tag is required", http.StatusBadRequest)
		return
	}
	cfg := srv.db.Config()
	if !cfg.IsScheduleTag(req.Tag) {
		http.Error(w, "tag is not declared in [schedule.tag.*]", http.StatusNotFound)
		return
	}
	lifecycle := cfg.Lifecycle(req.Tag)
	if lifecycle == LifecycleNone {
		writeJSON(w, map[string]string{"lifecycle": LifecycleNone, "note": "no log — lifecycle = \"none\""})
		return
	}
	if req.Source == "" {
		// List sources that have a chunk for this tag.
		sources := srv.listScheduleLogSources(req.Tag, lifecycle)
		writeJSON(w, map[string]any{"tag": req.Tag, "lifecycle": lifecycle, "sources": sources})
		return
	}
	chunk, ok := srv.readScheduleLogChunk(req.Tag, req.Source, lifecycle)
	if !ok {
		http.Error(w, "no chunk for (tag, source)", http.StatusNotFound)
		return
	}
	out := scheduleLogResponse{
		Tag:       chunk.Event,
		Source:    chunk.Source,
		Lifecycle: lifecycle,
		Fired:     chunk.Fired,
		CheckGaps: chunk.CheckGaps,
	}
	for _, m := range chunk.SpecMarkers {
		out.Specs = append(out.Specs, scheduleLogSpecMarker{Kind: m.Kind, Time: m.Time, Spec: m.Spec})
	}
	writeJSON(w, out)
}

// listScheduleLogSources lists source paths with a log chunk for the
// given tag, by reading the appropriate audit destination.
func (srv *Server) listScheduleLogSources(tag, lifecycle string) []string {
	var sources []string
	if lifecycle == LifecycleDisk {
		entries, err := os.ReadDir(filepath.Join(srv.db.Path(), "schedule"))
		if err != nil {
			return nil
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			chunks, err := ReadLogFile(filepath.Join(srv.db.Path(), "schedule", e.Name()))
			if err != nil {
				continue
			}
			for _, c := range chunks {
				if c.Event == tag {
					sources = append(sources, c.Source)
				}
			}
		}
		return sources
	}
	// tmp:// — enumerate tmp:// paths from the DB and match the schedule prefix.
	SyncVoid(srv.db, func(db *DB) error {
		for _, p := range db.TmpFiles() {
			prefix := "tmp://schedule/" + tag + "/"
			if !strings.HasPrefix(p, prefix) {
				continue
			}
			content, err := db.TmpContent(p)
			if err != nil {
				continue
			}
			chunks, err := parseLogChunks(content)
			if err != nil {
				continue
			}
			for _, c := range chunks {
				if c.Event == tag {
					sources = append(sources, c.Source)
				}
			}
		}
		return nil
	})
	return sources
}

// readScheduleLogChunk reads a single chunk by (tag, source) from the
// appropriate audit destination.
func (srv *Server) readScheduleLogChunk(tag, source, lifecycle string) (*LogChunk, bool) {
	if lifecycle == LifecycleDisk {
		path := filepath.Join(srv.db.Path(), "schedule", logFileHash(source)+".md")
		chunks, err := ReadLogFile(path)
		if err != nil {
			return nil, false
		}
		for i := range chunks {
			if chunks[i].Event == tag && chunks[i].Source == source {
				return &chunks[i], true
			}
		}
		return nil, false
	}
	path := "tmp://schedule/" + tag + "/" + logFileHash(source) + ".md"
	content, err := Sync(srv.db, func(db *DB) ([]byte, error) {
		return db.TmpContent(path)
	})
	if err != nil || len(content) == 0 {
		return nil, false
	}
	chunks, err := parseLogChunks(content)
	if err != nil {
		return nil, false
	}
	for i := range chunks {
		if chunks[i].Event == tag && chunks[i].Source == source {
			return &chunks[i], true
		}
	}
	return nil, false
}

// handleScheduleSuppress toggles `[schedule.tag.X] suppress` in
// ark.toml. POST body: {"tag": "...", "suppress": true|false}.
// On successful write, ReloadConfig fires so the scheduler's
// EnsureUpcoming becomes a no-op for suppressed tags on the next
// indexer notification (R2836). Past audit history in
// ~/.ark/schedule/ is left untouched (R2837).
// CRC: crc-Server.md | R2836, R2837, R2840, R2841
func (srv *Server) handleScheduleSuppress(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tag      string `json:"tag"`
		Suppress bool   `json:"suppress"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Tag == "" {
		http.Error(w, "tag is required", http.StatusBadRequest)
		return
	}
	cfg := srv.db.Config()
	if !cfg.IsScheduleTag(req.Tag) {
		http.Error(w, fmt.Sprintf("tag %q is not declared — add a [schedule.tag.%s] block first", req.Tag, req.Tag), http.StatusNotFound)
		return
	}
	configPath := filepath.Join(srv.db.Path(), "ark.toml")
	if err := setScheduleTagSuppress(configPath, req.Tag, req.Suppress); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// Reload config so the scheduler sees the change on its next pass.
	if err := SyncVoid(srv.db, (*DB).ReloadConfig); err != nil { // R3865: install on the actor
		log.Printf("schedule suppress: config reload failed: %v", err)
	}
	// R2836: drain queue entries for the now-suppressed tag so
	// suppression takes effect immediately, without waiting for the
	// next scheduled fire. On unsuppress, re-scan schedule logs so
	// arm-from-chunk picks up the tag without waiting for a source
	// file edit to trigger the indexer.
	if srv.scheduler != nil {
		if req.Suppress {
			if n := srv.scheduler.RemoveByTag(req.Tag); n > 0 {
				log.Printf("schedule suppress: drained %d queue entry/entries for @%s", n, req.Tag)
			}
		} else {
			if err := srv.scheduler.ScanScheduleLogs(); err != nil {
				log.Printf("schedule unsuppress: re-scan error: %v", err)
			}
		}
	}
	w.WriteHeader(http.StatusOK)
}

// setScheduleTagSuppress edits `ark.toml` to set or clear the
// `suppress` key under `[schedule.tag.X]`. Preserves the rest of the
// file by line-oriented edit; assumes the block already exists (the
// caller checks via IsScheduleTag). R2840, R2841
func setScheduleTagSuppress(configPath, tag string, suppress bool) error {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	header := "[schedule.tag." + tag + "]"
	lines := strings.Split(string(data), "\n")
	headerIdx := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == header {
			headerIdx = i
			break
		}
	}
	if headerIdx < 0 {
		return fmt.Errorf("[schedule.tag.%s] block not found in ark.toml", tag)
	}
	// Locate the next [...] header or EOF to scope the block.
	blockEnd := len(lines)
	for i := headerIdx + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "[") {
			blockEnd = i
			break
		}
	}
	// Find existing `suppress = ...` line in the block (if any).
	// Match "suppress=" / "suppress " forms; "suppression" etc. won't match.
	suppressIdx := -1
	for i := headerIdx + 1; i < blockEnd; i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "suppress=") || strings.HasPrefix(trimmed, "suppress ") {
			suppressIdx = i
			break
		}
	}
	switch {
	case suppressIdx >= 0 && suppress:
		lines[suppressIdx] = "  suppress = true"
	case suppressIdx >= 0 && !suppress:
		lines = slices.Delete(lines, suppressIdx, suppressIdx+1)
	case suppressIdx < 0 && suppress:
		// Insert right after the header line.
		lines = slices.Insert(lines, headerIdx+1, "  suppress = true")
	}
	// Atomic write — fsnotify watchers (including ark's own
	// config-reload watch) can fire on the empty intermediate state of
	// a non-atomic os.WriteFile, causing ReloadConfig to parse a
	// zero-source config and write a `sources_catastrophe` E-record.
	// Write to .tmp then rename, mirroring the pattern in db.go:1848.
	newData := []byte(strings.Join(lines, "\n"))
	tmpPath := configPath + ".tmp"
	if err := os.WriteFile(tmpPath, newData, 0644); err != nil {
		return fmt.Errorf("write %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, configPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("rename %s → %s: %w", tmpPath, configPath, err)
	}
	return nil
}

// handleSearchGrouped serves grouped search results for the standalone editor.
// CRC: crc-Server.md | Seq: seq-editor-endpoints.md | R1069-R1075
func (srv *Server) handleSearchGrouped(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query           string           `json:"query"`
		Mode            string           `json:"mode"`
		K               int              `json:"k"`
		Session         string           `json:"session"`
		FilterFiles     []string         `json:"filter_files"`
		ExcludeFiles    []string         `json:"exclude_files"`
		FilterFileTags  []string         `json:"filter_file_tags"`
		ExcludeFileTags []string         `json:"exclude_file_tags"`
		Filter          []string         `json:"filter"`
		Except          []string         `json:"except"`
		ChunkFilters    []ChunkFilterRow `json:"chunk_filters"`
		// R2442, R2453: primary tag predicate in sigil form. Same
		// semantics as the /search field of the same name.
		PrimaryTagQuery string `json:"primary_tag_query"`
		PrimaryFileTag  bool   `json:"primary_file_tag"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	opts := SearchOpts{K: req.K}
	if opts.K == 0 {
		opts.K = 20
	}
	opts.FilterFiles = req.FilterFiles
	opts.ExcludeFiles = req.ExcludeFiles
	opts.FilterFileTags = req.FilterFileTags
	opts.ExcludeFileTags = req.ExcludeFileTags
	opts.Filter = req.Filter
	opts.Except = req.Except
	opts.ChunkFilters = req.ChunkFilters

	query := req.Query

	// CRC: crc-Server.md | R2442, R2453, R2129
	// Primary tag predicate — V/F records pin chunkIDs, so when no
	// other text primary is set we bypass FTS entirely and build
	// results straight from ChunksByID. R2129: empty query means no
	// text primary regardless of mode, so leftover UI mode state
	// doesn't force a regex-with-chunk-filter.
	tagOnly := false
	var tagChunkIDs []uint64
	var tagRouted map[uint64]bool // R3587
	if req.PrimaryTagQuery != "" {
		tagChunkIDs, tagRouted = srv.resolvePrimaryTagChunks(req.PrimaryTagQuery, req.PrimaryFileTag)
		hasTextPrimary := query != "" && (req.Mode == "contains" || req.Mode == "about" || req.Mode == "regex" || req.Mode == "fuzzy")
		tagOnly = !hasTextPrimary
		if !tagOnly {
			set := make(map[uint64]bool, len(tagChunkIDs))
			for _, cid := range tagChunkIDs {
				set[cid] = true
			}
			opts.extraOpts = append(opts.extraOpts, microfts2.WithChunkFilter(chunkIDChunkFilter(set)))
		}
	}
	if !tagOnly {
		switch req.Mode {
		case "contains":
			opts.Contains = query
			query = ""
		case "about":
			opts.About = query
			query = ""
		case "regex": // R1228
			opts.Regex = []string{query}
			query = ""
		case "fuzzy":
			opts.Fuzzy = true
		}
	}

	shellContainsTerms(&opts) // R3791: the field's text, read like a command line

	// Multi-strategy for combined queries — exclude regex
	// CRC: crc-Server.md | R1229
	if !tagOnly && !opts.Fuzzy && opts.Contains == "" && opts.About == "" && len(opts.Regex) == 0 {
		opts.Multi = true
	}

	var results []GroupedResult
	var err error
	if tagOnly {
		results, err = Sync(srv.db, func(db *DB) ([]GroupedResult, error) {
			return db.GroupTagChunks(tagChunkIDs, tagRouted, opts)
		})
	} else if req.Session != "" {
		sess := srv.GetOrCreateSession(req.Session)
		err = sess.RunSearch(query, func(cache *microfts2.ChunkCache) error {
			return SyncVoid(srv.db, func(db *DB) error {
				opts.Cache = cache
				var searchErr error
				results, searchErr = db.SearchGrouped(query, opts)
				return searchErr
			})
		})
	} else {
		results, err = Sync(srv.db, func(db *DB) ([]GroupedResult, error) {
			return db.SearchGrouped(query, opts)
		})
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, results)
}

// resolvePrimaryTagChunks parses the sigil-form predicate and returns
// the chunkIDs (file-scoped or tag-scoped) selected by the predicate.
// CRC: crc-Server.md | R2442, R2453
// The second result is the candidates a routed value reached, which the
// noise filter spares (R3587).
func (srv *Server) resolvePrimaryTagChunks(query string, fileTag bool) ([]uint64, map[uint64]bool) {
	p, err := ParseMatchSyntax(query)
	if err != nil {
		return nil, nil
	}
	var routed map[uint64]bool
	ids, _ := Sync(srv.db, func(db *DB) ([]uint64, error) {
		chunkIDs, fileIDs := resolvePredicateLocations(p, db.Store())
		if !fileTag {
			out := make([]uint64, 0, len(chunkIDs))
			for cid := range chunkIDs {
				out = append(out, cid)
			}
			routed = routedPrimaryChunks(p, db.Store(), out)
			return out, nil
		}
		// File-tag primary: every chunk on a matching file. Walk the
		// known files and pull each one's chunks.
		out := make([]uint64, 0)
		fts := db.FTS()
		if fts == nil {
			return out, nil
		}
		for fid := range fileIDs {
			info, err := fts.FileInfoByID(fid)
			if err != nil {
				continue
			}
			for _, ch := range info.Chunks {
				out = append(out, ch.ChunkID)
			}
		}
		routed = routedPrimaryChunks(p, db.Store(), out)
		return out, nil
	})
	return ids, routed
}

// handleTagComplete returns tag name completions matching a prefix.
// CRC: crc-Server.md | Seq: seq-editor-endpoints.md | R1076-R1080
func (srv *Server) handleTagComplete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Prefix string `json:"prefix"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	type completion struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
	}

	prefix := strings.ToLower(req.Prefix)

	// Get all D records for descriptions
	defs, err := Sync(srv.db, func(db *DB) ([]TagDefInfo, error) {
		return db.TagDefs(nil)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Build description map (first description wins)
	descMap := make(map[string]string)
	for _, d := range defs {
		if _, ok := descMap[d.Tag]; !ok {
			descMap[d.Tag] = d.Description
		}
	}

	if prefix == "" {
		// Return all tags with descriptions
		tags, err := Sync(srv.db, func(db *DB) ([]TagCount, error) {
			return db.TagList()
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		result := make([]completion, 0, len(tags))
		for _, t := range tags {
			result = append(result, completion{
				Name:        t.Tag,
				Description: descMap[t.Tag],
			})
		}
		writeJSON(w, result)
		return
	}

	// Filter D records by prefix, deduplicate
	seen := make(map[string]bool)
	var result []completion
	for _, d := range defs {
		if strings.HasPrefix(d.Tag, prefix) && !seen[d.Tag] {
			seen[d.Tag] = true
			result = append(result, completion{
				Name:        d.Tag,
				Description: d.Description,
			})
		}
	}
	writeJSON(w, result)
}

// handleTagValues returns known values for a tag, optionally filtered by prefix.
// CRC: crc-Server.md | Seq: seq-editor-endpoints.md, seq-tag-value-index.md | R1081-R1085, R1111
func (srv *Server) handleTagValues(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tag    string `json:"tag"`
		Prefix string `json:"prefix"`
		// Files makes the response []TagValueFileInfo (value + resolved
		// files) for the `ark tag values --files`/filter path; default
		// false returns []TagValueCount, unchanged for the editor. R3001
		Files bool `json:"files"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Tag == "" {
		http.Error(w, "tag is required", http.StatusBadRequest)
		return
	}

	tag := strings.ToLower(req.Tag)
	prefix := strings.ToLower(req.Prefix)

	// R3001: file-resolved variant for the CLI; QueryTagValues (and thus
	// TagValuesWithFiles) already sorts by count desc, so order matches
	// the CLI's local arm.
	if req.Files {
		results, err := Sync(srv.db, func(db *DB) ([]TagValueFileInfo, error) {
			return db.TagValuesWithFiles(tag, prefix)
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, results)
		return
	}

	results, err := Sync(srv.db, func(db *DB) ([]TagValueCount, error) {
		return db.store.QueryTagValues(tag, prefix)
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sort.Slice(results, func(i, j int) bool {
		return results[i].Count > results[j].Count
	})
	writeJSON(w, results)
}

// refuseSave answers a save the server will not make with 403 and logs it,
// so a refusal reaches ark.log as well as the page.
// CRC: crc-Server.md | R3668
func refuseSave(w http.ResponseWriter, path, reason string) {
	log.Printf("save refused: %s: %s", path, reason)
	http.Error(w, reason, http.StatusForbidden)
}

// saveIndexFailedPrefix begins a save's indexWarning when the file was saved but
// its re-index failed; the cause follows. R4034
const saveIndexFailedPrefix = "the file was saved, but the index still has its old content: "

// saveReply is a save's answer when its re-index failed: the save succeeded, so
// the status is 200 and the warning rides in the body. R4034
type saveReply struct {
	IndexWarning string `json:"indexWarning"`
}

// handleSave writes file content and re-indexes it.
// CRC: crc-Server.md | Seq: seq-editor-endpoints.md | R1086, R1087, R4032, R4033, R4034
func (srv *Server) handleSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Path == "" {
		http.Error(w, "path is required", http.StatusBadRequest)
		return
	}
	req.Path = filepath.Clean(req.Path)

	// Verify path is within an indexed source
	indexed, _ := Sync(srv.db, func(db *DB) (bool, error) {
		return db.IsIndexed(req.Path), nil
	})
	if !indexed {
		refuseSave(w, req.Path, "path not within indexed source")
		return
	}

	content := NormalizeTagLines([]byte(req.Content)) // R1193
	// R3662: written in the encoding the file has now; one that would not
	// survive re-encoding is refused rather than altered.
	content, err := EncodeForFile(req.Path, content)
	if errors.Is(err, errNotWritable) {
		refuseSave(w, req.Path, err.Error())
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := os.WriteFile(req.Path, content, 0644); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// R4032, R4033: re-index on this goroutine, off the DB actor, coalescing
	// with the watcher's scan of the same write.
	failure, err := srv.db.ReindexSaved(req.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if failure != nil {
		// R4034: the file is saved, so the save succeeded; a client checking
		// only for success is right, and the page shows the warning (R4035).
		writeJSON(w, saveReply{IndexWarning: saveIndexFailedPrefix + failure.Error})
		return
	}
	w.WriteHeader(http.StatusOK)
}

// handleSetTags atomically updates tags in a file's tag block.
// CRC: crc-Server.md | Seq: seq-editor-endpoints.md | R1090-R1093
func (srv *Server) handleSetTags(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string            `json:"path"`
		Tags map[string]string `json:"tags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Path == "" || len(req.Tags) == 0 {
		http.Error(w, "path and tags are required", http.StatusBadRequest)
		return
	}
	req.Path = filepath.Clean(req.Path)

	// R3662: the tag block is edited as text and written back in the file's encoding.
	data, enc, err := ReadEditableText(req.Path)
	if errors.Is(err, errNotWritable) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	tb := ParseTagBlock(data)
	applyTagUpdates(tb, req.Tags, time.Now())

	if err := os.WriteFile(req.Path, EncodeText(tb.Render(), enc), 0644); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

// handleShowInFolder opens the native file manager with the file selected.
// CRC: crc-Server.md | Seq: seq-editor-endpoints.md | R1216-R1221
// isLoopbackRequest reports whether r came from the server's own machine. The
// platform opener runs here, so only such a request can see what it opens.
// CRC: crc-Server.md | R3939, R3940
func isLoopbackRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// handleFileOpen opens an indexed file in the desktop's viewer for a local
// request: the content page's open button (R3939, R3940).
// CRC: crc-Server.md | R3939
func (srv *Server) handleFileOpen(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Path == "" {
		http.Error(w, "path is required", http.StatusBadRequest)
		return
	}
	if !isLoopbackRequest(r) {
		http.Error(w, "opening a file is only possible from the server's machine", http.StatusForbidden)
		return
	}
	path := filepath.Clean(req.Path)
	indexed, _ := Sync(srv.db, func(db *DB) (bool, error) {
		return db.IsIndexed(path), nil
	})
	if !indexed {
		http.Error(w, "file not indexed", http.StatusForbidden)
		return
	}
	open := srv.openFile
	if open == nil {
		open = OpenExternal // R3781: the one platform opener
	}
	if err := open(path); err != nil {
		http.Error(w, fmt.Sprintf("open: %v", err), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (srv *Server) handleShowInFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Path == "" {
		http.Error(w, "path is required", http.StatusBadRequest)
		return
	}
	req.Path = filepath.Clean(req.Path)

	// Validate path is within an indexed source
	inSource, _ := Sync(srv.db, func(db *DB) (bool, error) {
		return db.Config().IsInSource(req.Path), nil
	})
	if !inSource {
		http.Error(w, "path not within indexed source", http.StatusForbidden)
		return
	}

	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = hiddenCommand("open", "-R", req.Path)
	case "windows":
		cmd = hiddenCommand("explorer.exe", "/select,"+req.Path)
	default: // Linux
		cmd = hiddenCommand("gdbus", "call", "--session",
			"--dest", "org.freedesktop.FileManager1",
			"--object-path", "/org/freedesktop/FileManager1",
			"--method", "org.freedesktop.FileManager1.ShowItems",
			fmt.Sprintf("['file://%s']", req.Path), "")
	}
	if err := cmd.Start(); err != nil {
		http.Error(w, "show in folder: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// registerContentRoutes registers GET routes on the UI server for serving
// indexed file content to the browser.
// CRC: crc-Server.md | Seq: seq-content-fetching.md | R1151-R1153
func (srv *Server) registerContentRoutes() {
	// R3974: the Luhmann setup endpoints, loopback-only.
	if srv.luhmannSetup != nil {
		for pattern, h := range srv.luhmannSetup.routes() {
			srv.uiRuntime.UIHandleFunc(pattern, h)
		}
	}
	srv.uiRuntime.UIHandleFunc("GET /fetch/", srv.handleContentFetch)
	srv.uiRuntime.UIHandleFunc("GET /content/", srv.handleContentView)
	srv.uiRuntime.UIHandleFunc("GET /raw/", srv.handleContentRaw)
	// Mirror editor endpoints on the UI server so browser JS can reach them.
	// These are the same handlers registered on the unix socket API mux.
	srv.uiRuntime.UIHandleFunc("POST /search/grouped", srv.handleSearchGrouped)
	srv.uiRuntime.UIHandleFunc("POST /tags/complete", srv.handleTagComplete)
	srv.uiRuntime.UIHandleFunc("POST /tags/values", srv.handleTagValues)
	srv.uiRuntime.UIHandleFunc("POST /file/save", srv.handleSave)
	srv.uiRuntime.UIHandleFunc("POST /tags/set", srv.handleSetTags)
	srv.uiRuntime.UIHandleFunc("POST /file/show", srv.handleShowInFolder)
	srv.uiRuntime.UIHandleFunc("POST /file/open", srv.handleFileOpen)                // R3939
	srv.uiRuntime.UIHandleFunc("POST /content-links", handle(srv, contentLinksOp{})) // R3928
	mountDocsRoute(srv.uiRuntime.UIHandleFunc, srv.uiRuntime.RegisterAPI)            // R3934
	// The search component's related tags and bloodhound hunts, reached from
	// the content pages' host object (crc-ContentHost.md). R3917, R3918
	if srv.librarian != nil {
		srv.uiRuntime.UIHandleFunc("POST /search/related", srv.librarian.HandleRelated)
		srv.uiRuntime.UIHandleFunc("POST /search/related/files", handle(srv, relatedFilesOp{}))
	}
	srv.uiRuntime.UIHandleFunc("POST /bloodhound/search", srv.handleBloodhoundSearch)
	srv.uiRuntime.UIHandleFunc("GET /bloodhound/result", srv.handleBloodhoundResult)
	// Curation endpoints — pin/dismiss/pinned are also registered on the
	// unix-socket mux for CLI/test access; the UI mirrors here let the
	// content-view inline JS reach them from the browser. R2411-R2414
	srv.uiRuntime.UIHandleFunc("POST /curation/pin", srv.handleCuratePin)
	srv.uiRuntime.UIHandleFunc("POST /curation/dismiss", srv.handleCurateDismiss)
	srv.uiRuntime.UIHandleFunc("GET /curation/pinned", srv.handleCuratePinned)
	// Managed-PTY browser transport: ark's own websocket for the hosted pty,
	// distinct from ui-engine's view-diff socket, so raw terminal bytes never
	// route through the per-session view executor (R3141).
	srv.uiRuntime.UIHandleFunc("GET /luhmann/pty", srv.handleLuhmannPty)
	// R3149: the same status handler the unix-socket mux serves, mirrored here so
	// a browser client can ask why a /luhmann/pty handshake failed. The WebSocket
	// API surfaces a rejected upgrade as an unexplained 1006 close, so without
	// this a page cannot tell R3141's no-session 409 from a bouncing server.
	srv.uiRuntime.UIHandleFunc("GET /luhmann/pty-status", srv.handleLuhmannStatus)
	log.Printf("ui: content routes registered (/fetch/, /content/, /raw/, editor endpoints, /luhmann/pty)")
	// NOTE: /content/ markdown shell references /ark-markdown-editor.js.
	// The UI server serves from ~/.ark/html/ — the Makefile must copy
	// the built bundle there (see O48 in design.md gaps).
}

// ContentURLPath is a file path's form in a content-route URL: its slash
// spelling behind a single `/`, so a Windows path keeps its drive
// (`/C:/Users/me/x.md`) as `file:///C:/` URLs do. Appending a Windows path
// straight to a route prefix gives `/contentC:/…`, which no route matches.
// CRC: crc-Server.md, crc-FilenameCase.md | R3654, R3655
func ContentURLPath(path string) string {
	path = filepath.ToSlash(path)
	if strings.HasPrefix(path, "/") {
		return path
	}
	return "/" + path
}

// filePathFromURL inverts ContentURLPath for a route: the `/` in front of a
// drive is dropped. Off Windows DriveLen is 0, so a path passes unchanged.
// CRC: crc-Server.md, crc-FilenameCase.md | R3654
func filePathFromURL(p string) string {
	if len(p) > 1 && p[0] == '/' && DriveLen(p[1:]) > 0 {
		return p[1:]
	}
	return p
}

// docsRoute is Frictionless's documentation route, the one /api/* route the UI
// port mirrors from the unix socket (R3934).
const docsRoute = "GET /api/resource/"

// mountDocsRoute serves docsRoute on the UI port through the handler Frictionless
// mounts on the unix socket: register fills a private mux with the Frictionless
// API routes, and only docsRoute is routed to it, so nothing else under /api/
// moves. The method-qualified pattern outranks ui-engine's POST-only /api/
// catch-all, which otherwise answers it with 405.
// CRC: crc-Server.md | R3934
func mountDocsRoute(handle func(string, http.HandlerFunc), register func(*http.ServeMux)) {
	api := http.NewServeMux()
	register(api)
	handle(docsRoute, api.ServeHTTP)
}

// Route prefixes a file's link is built on (R3654).
const (
	contentRoute = "/content"
	rawRoute     = "/raw"
)

// ContentURL is the one rule for a file's `/content` link (R3925): every builder
// of one asks it — the markdown renderer's file: rewrite (R3926), the
// mcp.contentURL facade (R3927), and POST /content-links (R3928) — so the rule
// is written once. ref is an absolute path or a file: URL.
// CRC: crc-Server.md | R3925
func ContentURL(ref string) (string, error) {
	return fileRouteURL(contentRoute, ref)
}

// fileRouteURL builds route + R3654's PATH form for ref, percent-encoded, with
// a file: URL's fragment carried through unchanged (no line-range mapping yet,
// R3925).
// CRC: crc-Server.md | R3925
func fileRouteURL(route, ref string) (string, error) {
	path, fragment, err := fileRefPath(ref)
	if err != nil {
		return "", err
	}
	u := route + (&url.URL{Path: ContentURLPath(path)}).EscapedPath()
	if fragment != "" {
		u += "#" + fragment
	}
	return u, nil
}

// hasFileScheme reports whether s is a file: URL, case-insensitively.
func hasFileScheme(s string) bool {
	return len(s) >= len("file:") && strings.EqualFold(s[:len("file:")], "file:")
}

// fileRefPath turns a ref into a cleaned absolute file path and, for a file:
// URL, its escaped fragment. A path must be absolute; a file: URL may name no
// host or localhost, its percent-encoding is decoded, and a Windows URL's `/`
// before the drive is dropped.
// CRC: crc-Server.md | R3925
func fileRefPath(ref string) (path, fragment string, err error) {
	path = ref
	if hasFileScheme(ref) {
		u, err := url.Parse(ref)
		if err != nil {
			return "", "", fmt.Errorf("bad file URL %q: %v", ref, err)
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return "", "", fmt.Errorf("file URL %q names another host", ref)
		}
		path = filePathFromURL(u.Path)
		fragment = u.EscapedFragment()
	}
	if path == "" || (path[0] != '/' && DriveLen(path) == 0) {
		return "", "", fmt.Errorf("%q is not an absolute path or file: URL", ref)
	}
	return filepath.Clean(path), fragment, nil
}

// contentPath extracts and validates the file path from a content route URL.
// Returns the cleaned absolute path, or writes an error response and returns "".
// CRC: crc-Server.md, crc-FilenameCase.md | Seq: seq-content-fetching.md | R1154-R1156, R3654
func (srv *Server) contentPath(w http.ResponseWriter, r *http.Request, prefix string) (path string, data []byte, ok bool) {
	path = filePathFromURL(strings.TrimPrefix(r.URL.Path, prefix))
	if path == "" || (path[0] != '/' && DriveLen(path) == 0) {
		http.Error(w, "absolute path required", http.StatusBadRequest)
		return "", nil, false
	}
	path = filepath.Clean(path)

	result, err := Sync(srv.db, func(db *DB) ([]byte, error) {
		return db.ReadSourceFile(path)
	})
	if err != nil {
		if strings.Contains(err.Error(), "not in source") {
			http.Error(w, "forbidden", http.StatusForbidden)
		} else {
			http.Error(w, "not found", http.StatusNotFound)
		}
		return "", nil, false
	}
	return path, result, true
}

// handleContentFetch returns file content as JSON with path, content, and contentType.
// CRC: crc-Server.md | Seq: seq-content-fetching.md | R1157-R1159
func (srv *Server) handleContentFetch(w http.ResponseWriter, r *http.Request) {
	path, data, ok := srv.contentPath(w, r, "/fetch")
	if !ok {
		return
	}
	data, _, _ = DecodeText(data) // R3663: the page edits text, never a UTF-16 file's raw bytes
	// R1423: resolve chunk range if specified
	if rangeParam := r.URL.Query().Get("range"); rangeParam != "" {
		chunkData, _ := Sync(srv.db, func(db *DB) ([]byte, error) {
			return db.ChunkText(path, rangeParam), nil
		})
		if chunkData != nil {
			data = chunkData
		}
	}
	strategy, _ := Sync(srv.db, func(db *DB) (string, error) {
		return db.FileStrategy(path), nil
	})
	writeJSON(w, map[string]string{
		"path":        path,
		"content":     string(data),
		"contentType": StrategyToContentType(strategy),
	})
}

// staleChunkHTML is the stale-chunk placeholder as an ark-chunk body: the
// same text as StaleChunkPlaceholder, with the command set in <code>.
// CRC: crc-Server.md | R3572
func staleChunkHTML(path string) string {
	return `<p class="ark-stale-chunk"><em>` + template.HTMLEscapeString(staleChunkLead) +
		` <code>` + template.HTMLEscapeString(staleChunkCommand(path)) + `</code> ` +
		template.HTMLEscapeString(staleChunkTail) + `</em></p>`
}

// writeArkChunkOpen writes the opening tag of a chunk div with range,
// chunkID, and fileID data attributes for the curate-button inline JS.
// chunkID == 0 emits an empty attribute (the inline JS treats those
// chunks as not-pinnable). R2415
func writeArkChunkOpen(buf *strings.Builder, rangeStr string, chunkID, fileID uint64) {
	buf.WriteString(`<div class="ark-chunk" data-range="`)
	buf.WriteString(template.HTMLEscapeString(rangeStr))
	buf.WriteString(`" data-chunkid="`)
	if chunkID != 0 {
		fmt.Fprintf(buf, "%d", chunkID)
	}
	buf.WriteString(`" data-fileid="`)
	if fileID != 0 {
		fmt.Fprintf(buf, "%d", fileID)
	}
	buf.WriteString(`">`)
}

// contentRender carries the per-request state the /content/ render cases
// share: the R3165 read view every off-actor read goes through, the resolved
// file and optional chunk range, the file's chunking strategy, the per-file
// fileID the curate-pin buttons need, and the shell being filled.
// handleContentView builds one and dispatches to the renderer for the content
// kind, so a kind is a case rather than a branch inside one long function.
// CRC: crc-Server.md | Seq: seq-content-fetching.md | R1160-R1164, R1168-R1189
type contentRender struct {
	srv        *Server
	rdb        *DB
	path       string
	data       []byte
	rangeParam string
	isChunk    bool
	// run: the chunks a `?range=…&end=…` view shows, in file order; nil for
	// any other view (R3936).
	run []microfts2.ChunkResult
	// stale: the `?range=` chunk is in the index but its file's current
	// chunker no longer produces it, so the view shows the placeholder (R3574).
	stale    bool
	strategy string
	fileID   uint64
	shell    contentShellData

	// isBible selects the verse-aware XHTML render (R3181). Bible files take
	// the markdown template like any other content; only the per-chunk render
	// differs.
	isBible bool
	// raw is the file's whole text (decoded, R3663; the bytes on disk for a
	// UTF-8 file), kept even when data is replaced by a `?range=` chunk. The bible render needs them: a bible
	// chunk's stored content is stripped prose (R3211), so the verse marks
	// exist only in the publisher's XHTML. R3181
	raw []byte
	// extOverride, when non-nil, supplies the chunk-level <ark-ext-tags>
	// block instead of the ordinary lookup — the bible render places
	// verse-targeted routings inside their verses and leaves only the rest
	// for the chunk top (R3182). Keyed by chunkID, populated per chunk
	// before chunkDiv emits it.
	extOverride map[uint64]string
}

// newContentRender resolves everything the render cases share: the private
// read view, the `?range=` chunk or `&end=` run (refusing a label that names
// no chunk of the file), the strategy, the fileID, and the template shell.
// CRC: crc-Server.md | R1423, R1424, R1426-R1428, R2415, R3165, R3935-R3938
func (srv *Server) newContentRender(r *http.Request, path string, data []byte) (*contentRender, error) {
	// R3663: the view renders the decoded text; R3661: a file that would not
	// survive re-encoding gets no editor.
	data, _, roundTrips := DecodeText(data)
	// R3387: step 1.1, verify this file's link premises on the actor, ONCE for
	// the whole render, and do it BEFORE the read view is bound below. Order is
	// load-bearing rather than tidy: a premise that moved rewrites X records
	// and the ExtMap maps, so an fts copy taken first would freeze the state
	// this render is about to correct — and the page would render the
	// pre-correction answer while looking entirely normal.
	//
	// Once here rather than per chunk, because the per-chunk
	// ExtRoutingsForTargetChunk calls below then read verified state. The
	// common path walks a short list and does nothing: single-hop premises are
	// recomputed at their own event, not here.
	Sync(srv.db, func(db *DB) (struct{}, error) {
		// Resolved, because a /content URL may name the file through an alias
		// (R3367) and the premises are filed under the canonical fileid.
		if status, err := db.fts.CheckFile(db.resolvePath(path)); err == nil {
			db.VerifyExtPremisesForFile(status.FileID)
		}
		return struct{}{}, nil
	})

	// R3165: one private read view for the whole render. handleContentView
	// runs on the HTTP goroutine, and its render subtree reads the fts
	// Go-side caches all over — ChunkIDByLocation / ChunkIDsForPath
	// (CheckFile + FileInfoByID), ResolveLink via wrapTagElements,
	// resolveFilePath via ExtRoutingsForTargetChunk, and ChunkIDsForPath
	// again inside renderPdfChunksByPage. Off the actor, every one of those
	// races the write actor's InvalidateCaches (the O154 class). Binding a
	// single fts.Copy() here and threading it through fixes the whole
	// subtree at once: rdb is the sole door for off-actor reads below.
	// The Sync(srv.db, ...) calls keep the live DB — the view carries no
	// actor. CRC: crc-Server.md | R3165
	cr := &contentRender{
		srv:  srv,
		rdb:  srv.db.withFTS(srv.db.fts.Copy()),
		path: path,
		data: data,
		raw:  data,
	}

	// R1423-R1427: query params for iframe previews
	cr.rangeParam = r.URL.Query().Get("range")

	// R3936, R3937: `end` turns the view into a run of chunks.
	endParam := r.URL.Query().Get("end")
	if endParam != "" && cr.rangeParam == "" {
		return nil, contentRefusal{http.StatusBadRequest, "end= needs range="}
	}

	switch {
	case endParam != "" && endParam != cr.rangeParam:
		chunks, _ := Sync(srv.db, func(db *DB) ([]microfts2.ChunkResult, error) {
			return db.AllChunks(path), nil
		})
		lo, hi, err := chunkRun(chunks, cr.rangeParam, endParam)
		if err != nil {
			return nil, err
		}
		cr.run = chunks[lo : hi+1]
	case cr.rangeParam != "":
		// R1423, R1424: one chunk.
		chunkData, _ := Sync(srv.db, func(db *DB) ([]byte, error) {
			return db.ChunkText(path, cr.rangeParam), nil
		})
		if chunkData != nil {
			cr.data = chunkData
			cr.isChunk = true
		} else if missing, _ := Sync(srv.db, func(db *DB) (bool, error) {
			return db.ChunkMissing(path, cr.rangeParam), nil
		}); missing {
			// R3574: a stale chunk is shown as the placeholder, not the file.
			cr.isChunk = true
			cr.stale = true
		} else {
			// R3935: say so, rather than silently showing the whole file.
			return nil, notAChunk(cr.rangeParam, path)
		}
	}

	cr.strategy, _ = Sync(srv.db, func(db *DB) (string, error) {
		return db.FileStrategy(path), nil
	})

	cr.isBible = cr.strategy == bibleStrategy

	// R2415: per-file fileID for the curate-button data attributes.
	// One CheckFile call here is shared across every chunk div emitted
	// below; the inline pin-button script reads data-fileid from each
	// div to POST {chunkID, fileID, path}.
	cr.fileID, _ = Sync(srv.db, func(db *DB) (uint64, error) {
		info, err := db.fts.CheckFile(path)
		if err != nil {
			return 0, nil
		}
		return info.FileID, nil
	})

	// Cache-busting hash for JS bundle
	bundleHash := ""
	if info, err := os.Stat(filepath.Join(cr.rdb.Path(), "html", "ark-markdown-editor.js")); err == nil {
		bundleHash = fmt.Sprintf("?v=%d", info.ModTime().Unix())
	}

	// R3231: a non-writable strategy gets no edit affordance. Without this the
	// toggle is suppressed only when a caller asks (`?toggle=false`), so a
	// bible page draws the pencil and opens the publisher's XHTML in the
	// markdown editor with a save action — against R3178, which makes
	// non-writability the reason the view has no edit affordance at all.
	// R3665: the pencil appears only where handleSave would accept the file,
	// so the same IsIndexed check. The view opens any file under a source,
	// and one no pattern covers (~/.ark/resources) would refuse every save.
	var indexed bool
	writable, _ := Sync(srv.db, func(db *DB) (bool, error) {
		w, _ := db.chunkerMetadata(cr.strategy)
		indexed = db.IsIndexed(path)
		return w && indexed, nil
	})
	cr.shell = contentShellData{
		Title:      path,
		Path:       path,
		BundleHash: bundleHash,
		// R3938: a run is read-only; the editor edits one chunk or the file.
		HideToggle: !writable || !roundTrips || isReadOnlyPath(path) || r.URL.Query().Get("toggle") == "false" || cr.run != nil,
		AutoEdit:   r.URL.Query().Get("edit") == "true" && cr.run == nil,
		IsChunk:    cr.isChunk || cr.run != nil,
		IsSearch:   r.URL.Query().Get("highlight") != "",
		ShowOpen:   isLoopbackRequest(r) && indexed && r.URL.Query().Get("toggle") != "false", // R3940
	}
	return cr, nil
}

// contentRefusal is a /content request the route refuses, with its status.
// CRC: crc-Server.md | R3935, R3937
type contentRefusal struct {
	status int
	msg    string
}

func (e contentRefusal) Error() string { return e.msg }

// notAChunk refuses a range or end that names none of path's chunks (R3935,
// R3937).
func notAChunk(rangeLabel, path string) contentRefusal {
	return contentRefusal{http.StatusNotFound, fmt.Sprintf("%q is not a chunk of %s", rangeLabel, path)}
}

// chunkRun finds the run from the chunk at start through the chunk at end in
// chunks (one file's, in order): a label naming no chunk is a 404, and end
// before start a 400 (R3936, R3937).
// CRC: crc-Server.md | R3936, R3937
func chunkRun(chunks []microfts2.ChunkResult, start, end string) (lo, hi int, err error) {
	lo, hi = -1, -1
	for i, ch := range chunks {
		if ch.Range == start {
			lo = i
		}
		if ch.Range == end {
			hi = i
		}
	}
	path := ""
	if len(chunks) > 0 {
		path = chunks[0].Path
	}
	switch {
	case lo < 0:
		return 0, 0, notAChunk(start, path)
	case hi < 0:
		return 0, 0, notAChunk(end, path)
	case hi < lo:
		return 0, 0, contentRefusal{http.StatusBadRequest, fmt.Sprintf("end %q comes before range %q", end, start)}
	}
	return lo, hi, nil
}

// handleContentView returns an HTML page that presents the file richly.
// Markdown: goldmark-rendered HTML with pencil/eye toggle to ink-mde editor.
// Other types: <pre> block.
// CRC: crc-Server.md | Seq: seq-content-fetching.md | R1160-R1164, R1168-R1189
func (srv *Server) handleContentView(w http.ResponseWriter, r *http.Request) {
	path, data, ok := srv.contentPath(w, r, "/content")
	if !ok {
		return
	}
	cr, err := srv.newContentRender(r, path, data)
	if err != nil {
		status := http.StatusBadRequest
		var refusal contentRefusal
		if errors.As(err, &refusal) {
			status = refusal.status
		}
		http.Error(w, err.Error(), status)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// R3181: a bible file is XHTML, so StrategyToContentType calls it "text" —
	// truthfully, since it is not markdown and must not be offered as editable
	// markdown anywhere else. It still takes this branch, because the
	// per-chunk render that intermediates its XHTML lives here; only that
	// render differs from an ordinary rich content view.
	if cr.isBible || StrategyToContentType(cr.strategy) == "markdown" || strings.HasSuffix(path, ".md") {
		cr.serveMarkdown(w)
		return
	}
	cr.servePlain(w)
}

// serveMarkdown renders the markdown case through content-markdown.html.
// CRC: crc-Server.md | R1160-R1164, R2074, R2075
func (cr *contentRender) serveMarkdown(w http.ResponseWriter) {
	tmpl, err := cr.srv.loadContentTemplate("content-markdown.html")
	if err != nil {
		http.Error(w, "template error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	// R2074, R2075: id anchors for sidebar — applied across the assembled
	// chunked HTML.
	cr.shell.Content = template.HTML(assignSidebarIDs(cr.markdownBody()))
	tmpl.Execute(w, cr.shell)
}

// markdownBody assembles the markdown chunk divs. R2065, R2073, R2079:
// per-chunk rendering so each chunk can carry its own <ark-ext-tags>
// indicator. Single-chunk views (?range=) render just that chunk; full-file
// views walk AllChunks; a file with no indexed chunks falls back to
// single-blob rendering.
// CRC: crc-Server.md | R2065, R2073, R2079
func (cr *contentRender) markdownBody() string {
	var buf strings.Builder
	if cr.isChunk {
		cid := cr.rdb.ChunkIDByLocation(cr.path, cr.rangeParam)
		// Rendered before chunkDiv, not inline in the call: the bible path
		// populates extOverride for this chunk as a side effect, and chunkDiv
		// reads it.
		body := staleChunkHTML(cr.path) // R3574
		if !cr.stale {
			body = cr.markdownChunk(cr.data, cr.rangeParam, cid)
		}
		cr.chunkDiv(&buf, cr.rangeParam, cid, body)
		return buf.String()
	}

	chunks := cr.chunkList()
	if len(chunks) == 0 {
		return cr.markdownChunk(cr.data, "", 0)
	}
	chunkIDs := cr.rdb.ChunkIDsForPath(cr.path)
	for _, ch := range chunks {
		cid := chunkIDAt(chunkIDs, ch.Index) // Index, not position: a run starts mid-file
		body := staleChunkHTML(cr.path)      // R3572
		if !ch.Missing {
			body = cr.markdownChunk([]byte(ch.Content), ch.Range, cid)
		}
		cr.chunkDiv(&buf, ch.Range, cid, body)
	}
	return buf.String()
}

// markdownChunk renders one chunk. An ordinary file goes straight through
// goldmark; a bible file is intermediated from the publisher's XHTML, which
// also places each verse-targeted routing inside its verse and hands the rest
// back to the chunk-level block via extOverride (R3181, R3182).
//
// rangeLabel is the chunk's line span. The bible branch needs it because it
// renders the *file's* markup for those lines rather than the chunk's stored
// content: that content is stripped prose (R3211), so it carries no verse
// marks to wrap. Empty (or unresolvable) falls back to content.
// CRC: crc-Server.md | R3181, R3182
func (cr *contentRender) markdownChunk(content []byte, rangeLabel string, cid uint64) string {
	if !cr.isBible {
		return wrapTagElements(renderMarkdownForContent(content, cr.path), cr.rdb)
	}

	byVerse, leftover := cr.partitionVerseRoutings(cid)
	if cr.extOverride == nil {
		cr.extOverride = map[uint64]string{}
	}
	cr.extOverride[cid] = renderExtTagsBlock(leftover, "")

	block := bibleLineSlice(cr.raw, rangeLabel)
	if block == nil {
		block = content
	}
	// insertVerseExtBlocks runs after wrapTagElements on purpose — see its
	// doc comment (design gap C2).
	html := wrapTagElements(renderBibleXHTML(block), cr.rdb)
	return insertVerseExtBlocks(html, byVerse)
}

// partitionVerseRoutings splits a chunk's incoming @ext routings by whether
// their recorded target anchor names a verse (R2073 supplies the anchor,
// R3182 the rule). Verse-targeted routings come back as pre-rendered blocks
// keyed by verse number; everything else — a bare path target, a quoted-text
// or regex anchor — comes back as the leftover for the chunk-level block, so
// nothing is dropped for lacking a verse.
// CRC: crc-Server.md | R3182
func (cr *contentRender) partitionVerseRoutings(cid uint64) (map[int]string, []IncomingExtRouting) {
	if cid == 0 {
		return nil, nil
	}
	routings := cr.rdb.extmap.ExtRoutingsForTargetChunk(cid, cr.rdb)
	if len(routings) == 0 {
		return nil, nil
	}

	grouped := map[int][]IncomingExtRouting{}
	var leftover []IncomingExtRouting
	for _, r := range routings {
		// The chapter needs no re-check: a routing only reaches this chunk by
		// having matched its chapter and verse span at resolution (R3179).
		if _, verse, ok := parseChapterVerse(r.TargetAnchor); ok {
			grouped[verse] = append(grouped[verse], r)
			continue
		}
		leftover = append(leftover, r)
	}

	byVerse := make(map[int]string, len(grouped))
	for verse, rs := range grouped {
		byVerse[verse] = renderExtTagsBlock(rs, "")
	}
	return byVerse, leftover
}

// servePlain renders every non-markdown case through content-plain.html.
// R1495-R1496, R1499, R1501: chunks become divs; PDFs aggregate by page;
// a file with no indexed chunks (or a single-chunk ?range= view) renders as
// one body.
// CRC: crc-Server.md | R1495-R1496, R1499, R1501, R1739, R1740
func (cr *contentRender) servePlain(w http.ResponseWriter) {
	tmpl, err := cr.srv.loadContentTemplate("content-plain.html")
	if err != nil {
		http.Error(w, "template error: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Single-chunk views use the already-resolved data, so they never walk
	// the chunk list — they land in the unchunked case below.
	var chunks []microfts2.ChunkResult
	if !cr.isChunk {
		chunks = cr.chunkList()
	}

	switch {
	case len(chunks) == 0:
		// Only a ranged view emits a wrapping div (see unchunkedBody), so
		// only it needs the chunked shell container.
		cr.shell.IsChunked = cr.isChunk
		cr.shell.Content = template.HTML(cr.unchunkedBody())
	case cr.strategy == "pdf":
		// R1739, R1740: PDFs use page-level aggregation — one <pdf-chunk>
		// per page covering the full page, carrying every tag_rects entry
		// from every chunk on that page. Block rects alone would leave gaps
		// between text regions. R2074, R2075, R2076: id anchors for sidebar
		// — applied to <ark-tag> and <ark-heading> overlays inside
		// <pdf-chunk>.
		cr.shell.IsChunked = true
		cr.shell.Content = template.HTML(assignSidebarIDs(renderPdfChunksByPage(chunks, cr.path, cr.fileID, cr.rdb)))
	default:
		// R2074, R2075: id anchors for sidebar — applied across the
		// assembled chunked HTML (covers inline <ark-tag> from
		// wrapTagElements and <ark-tag> children inside <ark-ext-tags>).
		cr.shell.IsChunked = true
		cr.shell.Content = template.HTML(assignSidebarIDs(cr.chunkedBody(chunks)))
	}
	tmpl.Execute(w, cr.shell)
}

// chunkedBody assembles the non-markdown chunk divs, grouping consecutive
// same-role chunks (chat-jsonl) into ark-role-group wrappers.
// CRC: crc-Server.md | R1505-R1506, R1509-R1512, R2065, R2073, R2079
func (cr *contentRender) chunkedBody(chunks []microfts2.ChunkResult) string {
	// R1505-R1506: JSONL chunks are markdown (human/AI conversation);
	// render through goldmark by voice segment (R3619). Other strategies stay
	// pre-wrapped.
	useMarkdown := cr.strategy == "chat-jsonl"
	// R2065, R2073, R2079: chunkIDs for per-chunk ext-routing lookup.
	chunkIDs := cr.rdb.ChunkIDsForPath(cr.path)

	var buf strings.Builder
	// prevRole stays "" until the first group opens and is only ever set to a
	// non-empty role, so it doubles as the "a group is open" flag.
	prevRole := ""
	for _, ch := range chunks {
		if ch.Missing {
			// R3572: the placeholder, inside whatever role group is open;
			// its stored role attr is stale, so it neither opens nor closes one.
			cr.chunkDiv(&buf, ch.Range, chunkIDAt(chunkIDs, ch.Index), staleChunkHTML(cr.path))
			continue
		}
		var rendered string
		if useMarkdown {
			rendered = wrapTagElements(renderChatContent([]byte(ch.Content), cr.path), cr.rdb) // R3619
		} else {
			rendered = wrapTagElements(template.HTMLEscapeString(ch.Content), cr.rdb)
		}
		// R1509-R1512: role grouping for chat-jsonl chunks.
		role, _ := microfts2.PairGet(ch.Attrs, "role")
		roleStr := string(role)
		if roleStr != "" && roleStr != prevRole {
			if prevRole != "" {
				closeRoleGroup(&buf, prevRole)
			}
			openRoleGroup(&buf, roleStr, ch.Attrs)
			prevRole = roleStr
		}
		cr.chunkDiv(&buf, ch.Range, chunkIDAt(chunkIDs, ch.Index), rendered)
	}
	if prevRole != "" {
		closeRoleGroup(&buf, prevRole)
	}
	return buf.String()
}

// unchunkedBody renders a file with no indexed chunks, or the single chunk a
// ?range= view resolved: chat-jsonl through goldmark, a ranged PDF chunk as
// <pdf-chunk>, plain-text escaping otherwise (R1703-R1708).
//
// When the URL specified a range we know exactly which chunk we're showing,
// so the body is wrapped in a <div class="ark-chunk" data-chunkid
// data-fileid> for the curate-pin inline JS to install a pin button (R2415).
// That wrapper carries no <ark-ext-tags> block — unlike chunkDiv — so a
// ranged view of an unchunked file shows no ext routings (design.md O157).
// CRC: crc-CuratePinButton.md | R1703-R1708, R2415, R2417
func (cr *contentRender) unchunkedBody() string {
	var body string
	switch {
	case cr.stale:
		body = staleChunkHTML(cr.path) // R3574
	case cr.strategy == "chat-jsonl":
		body = wrapTagElements(renderChatContent(cr.data, cr.path), cr.rdb) // R3619
	case cr.strategy == "pdf" && cr.isChunk:
		attrs, _ := Sync(cr.srv.db, func(db *DB) ([]microfts2.Pair, error) {
			return db.ChunkAttrs(cr.path, cr.rangeParam), nil
		})
		pdfZoom := cr.rdb.Config().PdfPreviewZoom
		if pdfZoom <= 0 {
			pdfZoom = 1.5
		}
		if pdfHTML, ok := renderPdfPreview(attrs, cr.path, pdfZoom); ok {
			body = pdfHTML
		} else {
			body = wrapTagElements(template.HTMLEscapeString(string(cr.data)), cr.rdb)
		}
	default:
		body = wrapTagElements(template.HTMLEscapeString(string(cr.data)), cr.rdb)
	}

	if !cr.isChunk {
		return body
	}
	var buf strings.Builder
	writeArkChunkOpen(&buf, cr.rangeParam, cr.rdb.ChunkIDByLocation(cr.path, cr.rangeParam), cr.fileID)
	buf.WriteString(body)
	buf.WriteString("</div>")
	return buf.String()
}

// chunkList is the chunks a walking view shows: the run for a
// `?range=…&end=…` view (R3936), else the whole file's.
// CRC: crc-Server.md | R3936
func (cr *contentRender) chunkList() []microfts2.ChunkResult {
	if cr.run != nil {
		return cr.run
	}
	chunks, _ := Sync(cr.srv.db, func(db *DB) ([]microfts2.ChunkResult, error) {
		return db.AllChunks(cr.path), nil
	})
	return chunks
}

// chunkDiv emits one chunk: the ark-chunk open tag with its range and
// identity attributes, the chunk's <ark-ext-tags> block, then its rendered
// body. Every chunk-walking case funnels through here, so this is the single
// place a chunk's ext routings are attached — the seam a strategy needing
// finer-grained placement overrides.
// CRC: crc-Server.md | R2065, R2073, R2415
func (cr *contentRender) chunkDiv(buf *strings.Builder, rangeStr string, cid uint64, body string) {
	writeArkChunkOpen(buf, rangeStr, cid, cr.fileID)
	buf.WriteString(cr.extBlock(cid))
	buf.WriteString(body)
	buf.WriteString("</div>\n")
}

// extBlock returns a chunk's <ark-ext-tags> block — empty when the chunk has
// no ID, since there is nothing to route from. R2065, R2073
func (cr *contentRender) extBlock(cid uint64) string {
	// R3182: the bible render has already placed this chunk's verse-targeted
	// routings inside their verses and left only the remainder here.
	if cr.extOverride != nil {
		return cr.extOverride[cid]
	}
	if cid == 0 {
		return ""
	}
	return renderExtTagsBlock(cr.rdb.extmap.ExtRoutingsForTargetChunk(cid, cr.rdb), "")
}

// chunkIDAt returns the chunk ID at index i, or 0 when the ID list is shorter
// than the chunk list. R2415
func chunkIDAt(ids []uint64, i int) uint64 {
	if i < len(ids) {
		return ids[i]
	}
	return 0
}

// openRoleGroup starts an ark-role-group wrapper with its sticky icon header;
// a skill group collapses inside <details> with 📋 and the skill name.
// R1509-R1512
func openRoleGroup(buf *strings.Builder, role string, attrs []microfts2.Pair) {
	buf.WriteString(`<div class="ark-role-group ark-role-`)
	buf.WriteString(role)
	buf.WriteString(`">`)
	switch role {
	case "skill":
		skillName, _ := microfts2.PairGet(attrs, "skill")
		buf.WriteString(`<details><summary class="ark-role-header">📋 `)
		if len(skillName) > 0 {
			buf.WriteString(template.HTMLEscapeString(string(skillName)))
		} else {
			buf.WriteString("skill")
		}
		buf.WriteString("</summary>")
	case "human":
		buf.WriteString(`<div class="ark-role-header">👤</div>`)
	case "assistant":
		buf.WriteString(`<div class="ark-role-header">🤖</div>`)
	}
}

// closeRoleGroup closes the open ark-role-group, closing a skill group's
// <details> first. R1509-R1512
func closeRoleGroup(buf *strings.Builder, role string) {
	if role == "skill" {
		buf.WriteString("</details>")
	}
	buf.WriteString("</div>\n")
}

// handleContentRaw returns file content verbatim with appropriate Content-Type.
// CRC: crc-Server.md | Seq: seq-content-fetching.md | R1165-R1167
func (srv *Server) handleContentRaw(w http.ResponseWriter, r *http.Request) {
	path, data, ok := srv.contentPath(w, r, "/raw")
	if !ok {
		return
	}
	ct := mime.TypeByExtension(filepath.Ext(path))
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	w.Header().Set("Content-Type", ct)
	w.Write(data)
}

// contentLinkRewriter rewrites relative links and images in goldmark AST.
// Images: relative src → /raw/BASEDIR/src; file: src → its /raw URL
// Links: relative .md href → /content/BASEDIR/href; file: href → ContentURL
// A file: URL is checked first: isRelativeURL would take it for relative.
// CRC: crc-Server.md | Seq: seq-content-fetching.md | R1170-R1173, R3926
type contentLinkRewriter struct {
	baseDir string
}

func isRelativeURL(s string) bool {
	return s != "" && !strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://")
}

func (lr *contentLinkRewriter) Transform(node *ast.Document, reader text.Reader, pc parser.Context) {
	ast.Walk(node, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch v := n.(type) {
		case *ast.Image:
			if dest := string(v.Destination); hasFileScheme(dest) {
				if u, err := fileRouteURL(rawRoute, dest); err == nil { // R3926
					v.Destination = []byte(u)
				}
			} else if isRelativeURL(dest) {
				v.Destination = []byte("/raw" + ContentURLPath(lr.baseDir) + "/" + dest) // R3655
			}
		case *ast.Link:
			if dest := string(v.Destination); hasFileScheme(dest) {
				if u, err := ContentURL(dest); err == nil { // R3926
					v.Destination = []byte(u)
				}
			} else if isRelativeURL(dest) && strings.HasSuffix(dest, ".md") {
				v.Destination = []byte("/content" + ContentURLPath(lr.baseDir) + "/" + dest) // R3655
			}
		}
		return ast.WalkContinue, nil
	})
}

// renderMarkdownForContent renders markdown to HTML with link/image rewriting
// for the /content/ route. R1168-R1173
func renderMarkdownForContent(data []byte, filePath string) string {
	return renderMarkdownOpts(data, filePath)
}

// renderMarkdownOpts is the shared body. Raw HTML stays disabled: nothing
// stored ever reaches the page as markup (R3183). A bible file does not come
// through here at all — it is XHTML, intermediated by renderBibleXHTML.
// CRC: crc-Server.md | R1168-R1173
func renderMarkdownOpts(data []byte, filePath string) string {
	baseDir := filepath.Dir(filePath)
	// R1194: Normalize tag lines so they render as line breaks even if the file
	// on disk lacks trailing spaces (hand-edited files).
	data = NormalizeTagLines(data)

	transformers := []util.PrioritizedValue{
		util.Prioritized(&contentLinkRewriter{baseDir: baseDir}, 100),
	}
	opts := []goldmark.Option{
		goldmark.WithExtensions(
			extension.GFM,
			extension.Typographer,
			extension.DefinitionList,
		),
	}
	opts = append(opts, goldmark.WithParserOptions(
		parser.WithAttribute(),
		parser.WithASTTransformers(transformers...),
	))

	md := goldmark.New(opts...)
	var buf bytes.Buffer
	if err := md.Convert(data, &buf); err != nil {
		return template.HTMLEscapeString(string(data))
	}
	return buf.String()
}

// wrapTagElements post-processes rendered HTML to wrap @tag: value patterns
// in <ark-tag> elements for interactive tag widgets in read views.
// Skips tags preceded by backtick (code context) or inside <code> elements.
// CRC: crc-Server.md | Seq: seq-ark-tag-click.md | R1485-R1489, R1979, R1980, R1981
var arkTagRe = regexp.MustCompile(`(?m)@([a-zA-Z][\w.-]*):[ \t]*([^\n<]*)`)

func wrapTagElements(html string, db *DB) string {
	matches := arkTagRe.FindAllStringSubmatchIndex(html, -1)
	if len(matches) == 0 {
		return html
	}
	var buf strings.Builder
	buf.Grow(len(html) + len(matches)*40)
	prev := 0
	for _, m := range matches {
		start := m[0]
		// Skip if preceded by backtick (mentioned in code context).
		if start > 0 && html[start-1] == '`' {
			continue
		}
		// Skip if inside a <code> element (scan backward for unclosed <code>).
		// Match "<code" to catch both <code> and <code class="...">.
		prefix := html[:start]
		lastOpen := strings.LastIndex(prefix, "<code")
		lastClose := strings.LastIndex(prefix, "</code>")
		if lastOpen > lastClose {
			continue
		}
		buf.WriteString(html[prev:start])
		name := html[m[2]:m[3]]
		value := strings.TrimRight(html[m[4]:m[5]], " \t")
		if name == "link" && value != "" {
			renderLinkElement(&buf, value, db)
		} else if value == "" {
			buf.WriteString(`<ark-tag><name>` + name + `</name></ark-tag>`)
		} else {
			buf.WriteString(`<ark-tag><name>` + name + `</name> <value>` + value + `</value></ark-tag>`)
		}
		prev = m[1]
	}
	buf.WriteString(html[prev:])
	return buf.String()
}

// renderLinkElement emits the @link: rendering — an <a> for resolved
// links, an <ark-tag class="ark-link-broken"> wrapper for broken or
// unresolvable values. The value text comes from a regex match over
// already-rendered HTML, so it is inserted into element text without
// re-escaping. The href is HTML-attribute-escaped because we assemble
// it from the path. CRC: crc-Server.md | R1980, R1981
func renderLinkElement(buf *strings.Builder, value string, db *DB) {
	if db != nil {
		if path, loc, ok := db.ResolveLink(value); ok {
			href := "/content" + ContentURLPath(path) // R3655
			if loc != "" {
				href += "?range=" + url.QueryEscape(loc)
			}
			buf.WriteString(`<a class="ark-link" href="`)
			buf.WriteString(template.HTMLEscapeString(href))
			buf.WriteString(`">@link: `)
			buf.WriteString(value)
			buf.WriteString(`</a>`)
			return
		}
	}
	buf.WriteString(`<ark-tag class="ark-link-broken"><name>link</name> <value>`)
	buf.WriteString(value)
	buf.WriteString(`</value></ark-tag>`)
}

// renderExtTagsBlock emits the <ark-ext-tags> indicator block for a
// chunk's incoming ext routings. Each routing contributes one or
// more <ark-tag> children carrying externalFile and externalTarget.
// rect is empty for HTML chunks (the element positions itself at the
// top of its `<div class="ark-chunk">` container) and "X,Y,W,H" for
// PDF chunks (the element positions absolutely over the `<pdf-chunk>`
// canvas). Returns "" when routings is empty.
// CRC: crc-Server.md | R2065, R2073, R2082
func renderExtTagsBlock(routings []IncomingExtRouting, rect string) string {
	if len(routings) == 0 {
		return ""
	}
	var buf strings.Builder
	buf.WriteString(`<ark-ext-tags`)
	if rect != "" {
		buf.WriteString(` rect="`)
		buf.WriteString(template.HTMLEscapeString(rect))
		buf.WriteString(`"`)
	}
	buf.WriteString(`>`)
	for _, r := range routings {
		for _, tv := range r.Routed {
			buf.WriteString(`<ark-tag externalFile="`)
			buf.WriteString(template.HTMLEscapeString(r.SourceFilePath))
			buf.WriteString(`" externalTarget="`)
			buf.WriteString(template.HTMLEscapeString(r.TargetAnchor))
			buf.WriteString(`"><name>`)
			buf.WriteString(template.HTMLEscapeString(tv.Tag))
			buf.WriteString(`</name>`)
			if tv.Value != "" {
				buf.WriteString(` <value>`)
				buf.WriteString(template.HTMLEscapeString(tv.Value))
				buf.WriteString(`</value>`)
			}
			buf.WriteString(`</ark-tag>`)
		}
	}
	buf.WriteString(`</ark-ext-tags>`)
	return buf.String()
}

// arkTagOpenRe and headingOpenRe match the open-tag of <ark-tag>,
// HTML headings (<h1>-<h6>), and <ark-heading> (PDF) for sidebar
// id-anchor assignment.
var arkTagOpenRe = regexp.MustCompile(`<ark-tag(\s|>)`)
var headingOpenRe = regexp.MustCompile(`<(h[1-6]|ark-heading)(\s|>)`)

// assignSidebarIDs adds id attributes to <ark-tag> elements
// (id="ark-tag-N"), HTML headings, and <ark-heading> (id="ark-heading-N")
// so the sidebar can DOM-anchor entries. Numbers are sequential within
// the supplied HTML; the heading counter spans <h1>-<h6> and
// <ark-heading> together.
// CRC: crc-Server.md | R2074, R2075, R2076
func assignSidebarIDs(html string) string {
	var tagN int
	html = arkTagOpenRe.ReplaceAllStringFunc(html, func(m string) string {
		tagN++
		return fmt.Sprintf(`<ark-tag id="ark-tag-%d"%s`, tagN, m[len("<ark-tag"):])
	})
	var hN int
	html = headingOpenRe.ReplaceAllStringFunc(html, func(m string) string {
		hN++
		boundary := strings.IndexAny(m[1:], " \t\n>") + 1
		return fmt.Sprintf(`<%s id="ark-heading-%d"%s`, m[1:boundary], hN, m[boundary:])
	})
	return html
}

// contentShellData holds the template data for content HTML shells.
type contentShellData struct {
	Title      string
	Path       string        // R3654: the file's path, which the page cannot read off its URL
	Content    template.HTML // raw HTML, not escaped
	BundleHash string        // cache-busting query param for JS bundle
	HideToggle bool          // R1426, R1429: hide pencil/eye toggle button
	AutoEdit   bool          // R1427, R1430: auto-load CM6 editor on page load
	IsChunk    bool          // R1423: serving a chunk range, not full file
	IsChunked  bool          // R1495: content is chunk divs, not raw text
	IsSearch   bool          // highlight query params present
	ShowOpen   bool          // R3940: offer the open button (local request, indexed, not a preview)
}

// loadContentTemplate reads an HTML template from the html/ dir under dbPath.
// Templates are read from disk on each request so CSS edits take effect immediately.
// Injects the frictionless theme block between <!-- #frictionless --> markers.
// CRC: crc-Server.md | Seq: seq-content-fetching.md | R1196-R1199
func (srv *Server) loadContentTemplate(name string) (*template.Template, error) {
	dbPath := srv.db.Path()
	path := filepath.Join(dbPath, "html", name)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// Theme block is already injected on disk at startup by InjectAllThemeBlocks.
	// No per-request injection needed.
	return template.New(name).Parse(string(data))
}

// parseDateToYMD parses a flexible date string into YYYYMMDD format.

// CheckScheduleConfig compares current [schedule] config with stored version.
// If different, re-materializes day buckets for affected tags. R927-R932
// CRC: crc-Server.md
func (srv *Server) CheckScheduleConfig() {
	changed, _ := Sync(srv.db, func(db *DB) (bool, error) {
		cfg := db.Config()
		current := serializeScheduleConfig(cfg)

		stored, err := db.store.GetScheduleConfig()
		if err != nil {
			log.Printf("schedule: cannot read stored config: %v", err)
			stored = ""
		}

		if current == stored {
			return false, nil
		}

		log.Printf("schedule: config changed, triggering reconcile")
		if err := db.store.PutScheduleConfig(current); err != nil {
			log.Printf("schedule: cannot store config: %v", err)
		}
		return true, nil
	})
	if changed {
		srv.reconcile()
	}
}

// serializeScheduleConfig produces a deterministic string from the
// schedule config — used to detect [schedule] section changes between
// startups. Updated for the [schedule.tag.X] block schema
// (R2830, R2831): each tag is serialized as
// "name:lifecycle:log_cap:default_duration:suppress" so changes to
// per-tag knobs trigger re-materialization just like tag-set changes.
// CRC: crc-Server.md | R975
func serializeScheduleConfig(cfg *Config) string {
	tags := cfg.ScheduleTags()
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		tc := tags[k]
		lc := tc.Lifecycle
		if lc == "" {
			lc = LifecycleDisk
		}
		cap := defaultLogCap
		if tc.LogCap != nil {
			cap = *tc.LogCap
		}
		parts = append(parts, fmt.Sprintf("%s=lc:%s,cap:%d,dur:%s,sup:%v",
			k, lc, cap, tc.DefaultDuration, tc.Suppress))
	}
	s := cfg.Schedule
	ff := slices.Clone(s.FilterFiles)
	sort.Strings(ff)
	ef := slices.Clone(s.ExcludeFiles)
	sort.Strings(ef)
	parts = append(parts,
		"ff:"+strings.Join(ff, ";"),
		"ef:"+strings.Join(ef, ";"),
	)
	return strings.Join(parts, ",")
}

// ensureListenLoop starts a per-session listening goroutine if one
// isn't already running for sessionID. Idempotent; called from
// mcp.subscribe after the sub is registered.
// CRC: crc-Server.md | Seq: seq-tmp-subscription.md | R2294, R2299
func (srv *Server) ensureListenLoop(sessionID string) {
	srv.listenMu.Lock()
	if srv.listenLoops == nil {
		srv.listenLoops = make(map[string]chan struct{})
	}
	if _, running := srv.listenLoops[sessionID]; running {
		srv.listenMu.Unlock()
		return
	}
	stop := make(chan struct{})
	srv.listenLoops[sessionID] = stop
	srv.listenMu.Unlock()
	go srv.runListenLoop(sessionID, stop)
}

// maybeStopListenLoop stops the per-session listening goroutine and
// clears the onpublish callback when the session has no remaining
// subscriptions. Called from mcp.cancel after pubsub.Cancel returns.
// CRC: crc-Server.md | R2300
func (srv *Server) maybeStopListenLoop(sessionID string) {
	if srv.pubsub == nil {
		return
	}
	if srv.pubsub.SubCount(sessionID) > 0 {
		return
	}
	srv.listenMu.Lock()
	if stop, ok := srv.listenLoops[sessionID]; ok {
		close(stop)
		delete(srv.listenLoops, sessionID)
	}
	delete(srv.onpublishCBs, sessionID)
	srv.listenMu.Unlock()
}

// runListenLoop drains pubsub.Listen for sessionID, compresses each
// batch by (path, tag), and dispatches the survivors into the Lua
// VM via uiRuntime.WithLuaUpdate. One call per batch, not per
// event. Exits when stop is closed or when the session's pubsub
// state is gone.
// CRC: crc-Server.md | Seq: seq-tmp-subscription.md | R2294, R2295, R2296, R2297, R2298, R2302, R3990
func (srv *Server) runListenLoop(sessionID string, stop <-chan struct{}) {
	const listenTimeout = 5 * time.Second
	for {
		// Cheap pre-check so a fast cancel doesn't pay one more Listen.
		select {
		case <-stop:
			return
		default:
		}
		if srv.pubsub == nil {
			return
		}
		events := srv.pubsub.Listen(sessionID, listenTimeout)
		// After Listen returns, re-check stop — Cancel might have run
		// concurrently and we don't want to dispatch into a dead session.
		select {
		case <-stop:
			return
		default:
		}
		if len(events) == 0 {
			continue
		}
		compressed := CompressBatch(events)
		srv.listenMu.Lock()
		cb := srv.onpublishCBs[sessionID]
		srv.listenMu.Unlock()
		if cb == nil || srv.uiRuntime == nil {
			continue
		}
		// R3990: the active path, so the callback's Lua changes reach the
		// browser now; the passive WithLua waited for its next message.
		_ = srv.uiRuntime.WithLuaUpdate(func(rt *cli.LuaRuntime) error {
			L := rt.State
			arr := buildEventArray(L, compressed)
			if err := L.CallByParam(lua.P{Fn: cb, NRet: 0, Protect: true}, arr); err != nil {
				log.Printf("onpublish(%s): %v", sessionID, err)
			}
			return nil
		})
	}
}

// CRC: crc-Server.md | Seq: seq-search.md
func (srv *Server) registerLuaFunctions() {
	if srv.uiRuntime == nil {
		return
	}
	// R3992: ui.arkOp in every session of this runtime.
	// CRC: crc-ArkOp.md | R3992
	srv.registerArkOp()
	err := srv.uiRuntime.WithLua(func(rt *cli.LuaRuntime) error {
		L := rt.State
		mcpTable := L.GetGlobal("mcp")
		if mcpTable == lua.LNil {
			return fmt.Errorf("mcp table not found")
		}
		tbl, ok := mcpTable.(*lua.LTable)
		if !ok {
			return fmt.Errorf("mcp is not a table")
		}

		// R2356: register the global `sys` Lua table with a curation subtable.
		// State is Go-owned (srv.curation.pinned); sys.curation.pinned is the
		// Lua-side mirror Frictionless watches. Mutators (sys.curation.pin /
		// .dismiss / .sweepOlder) run in the Lua executor — they update the
		// Go slice and refresh the mirror in the same tick.
		sysTable := L.NewTable()
		curationTable := L.NewTable()
		L.SetField(curationTable, "pinned", L.NewTable())
		L.SetField(sysTable, "curation", curationTable)
		L.SetGlobal("sys", sysTable)
		srv.curation.luaTable = curationTable

		// sys.findConnections(inputs, opts) — unified entry point for
		// both normal and turbo modes. inputs is a Lua array of entry
		// tables ({chunkID = N} | {path = P, range = R} | {text = T})
		// OR a bare integer array (sugar for chunkID entries; preserves
		// 1G call shape). opts is a table with mode/purpose/k/timeoutSeconds.
		// Returns (requestID, nil) on success or (nil, errstring) on failure.
		// R2567, R2568, R2600, R2601, R2602, R2603
		L.SetField(sysTable, "findConnections", L.NewFunction(func(L *lua.LState) int {
			arr := L.CheckTable(1)
			inputs := luaTableToConnectionsInputs(arr)
			opts := FindConnectionsOpts{}
			if optsTbl, ok := L.Get(2).(*lua.LTable); ok && optsTbl != nil {
				if v, ok := optsTbl.RawGetString("timeoutSeconds").(lua.LNumber); ok {
					opts.TimeoutSeconds = int(v)
				}
				if v, ok := optsTbl.RawGetString("mode").(lua.LString); ok {
					opts.Mode = string(v)
				}
				if v, ok := optsTbl.RawGetString("purpose").(lua.LString); ok {
					opts.Purpose = string(v)
				}
				if v, ok := optsTbl.RawGetString("k").(lua.LNumber); ok {
					opts.K = int(v)
				}
			}
			if srv.librarian == nil {
				L.Push(lua.LNil)
				L.Push(lua.LString("librarian unavailable"))
				return 2
			}
			id, err := srv.librarian.FindConnections(inputs, opts)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LString(id))
			return 1
		}))

		// sys.checkForUpdate() / sys.requestUpdate() / sys.updateStatus() — the
		// UI's side of a requested update. The first two start a background run
		// of this binary (`update --check` / `update --stage`, no shell) and
		// return at once; the third is a cheap snapshot for the UI to poll. The
		// server never restarts itself: the next `ark serve` takes a staged
		// update. CRC: crc-UpdateBridge.md | Seq: seq-install.md#6 | R3540, R3541, R3542, R3543
		if exe, err := os.Executable(); err == nil {
			srv.updates = NewUpdateBridge(srv.db.Path(), exe)
		}
		L.SetField(sysTable, "checkForUpdate", L.NewFunction(func(L *lua.LState) int {
			if srv.updates != nil {
				srv.updates.CheckForUpdate()
			}
			return 0
		}))
		L.SetField(sysTable, "requestUpdate", L.NewFunction(func(L *lua.LState) int {
			if srv.updates != nil {
				srv.updates.RequestUpdate()
			}
			return 0
		}))
		L.SetField(sysTable, "updateStatus", L.NewFunction(func(L *lua.LState) int {
			st := UpdateStatus{Current: Version, State: UpdateFailed, Error: "no executable path"}
			if srv.updates != nil {
				st = srv.updates.Status()
			}
			t := L.NewTable()
			t.RawSetString("current", lua.LString(st.Current))
			t.RawSetString("latest", lua.LString(st.Latest))
			t.RawSetString("newer", lua.LBool(st.Newer))
			t.RawSetString("state", lua.LString(st.State))
			t.RawSetString("error", lua.LString(st.Error))
			t.RawSetString("stagedVersion", lua.LString(st.StagedVersion)) // R3543
			L.Push(t)
			return 1
		}))

		// sys.luhmannLaunch([bootstrap]) — start a managed-pty launch and return
		// at once: (true, nil) if the host accepted it, (nil, errstring) if one is
		// already hosted or launching, or there is no host.
		//
		// Asynchronous by necessity (R3325). PtyHost.Launch waits out the seat
		// claim under a timeout generous enough to cover Claude Code's startup
		// plus a skill load; waiting with it here would hold this session's Lua
		// executor for minutes and freeze the very UI the launch serves. So the
		// return value is the *acceptance*, and the outcome arrives instead as the
		// launch's own publication (R3326) — which is also why a launch typed at
		// the CLI reaches this UI.
		//
		// Not a proactive start (R3114): the caller is the app's paid-session
		// confirm dialog, so a human opened this door.
		// CRC: crc-Server.md | R3325
		L.SetField(sysTable, "luhmannLaunch", L.NewFunction(func(L *lua.LState) int {
			if srv.ptyHost == nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(ptyNoHostMsg))
				return 2
			}
			bootstrap := L.OptString(1, "")
			// R3332: the model for this launch, the same parameter the CLI
			// --model flag sets. Present so a model chooser in the Luhmann view
			// is a Lua-only change — the binding is a view's only door, and one
			// added later would cost a second Go pass for a dropdown.
			model := L.OptString(2, "")
			// Reserve synchronously so "already hosted" is reported to the caller
			// rather than lost inside the goroutine, where nothing would surface
			// it: the publication only speaks for launches that actually started.
			if err := srv.ptyHost.Reserve(); err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			// A bare goroutine, deliberately: it guards no state of its own, so
			// there is no lock here for an actor to replace. Everything mutable
			// LaunchReserved touches is already behind the PtyHost actor, and the
			// reservation keeps a single launch in flight, which is what keeps the
			// trust fields single-writer. Neither existing actor could host this
			// anyway — a 150s protocol on the write actor or on h.jobs would stall
			// every DB write, or every attach and resize, for its whole duration.
			//
			// It does need its own recover, though. On the synchronous path this
			// ran on an HTTP handler goroutine, where net/http contains a panic;
			// here a panic would take the server down instead. Releasing the
			// reservation matters as much as surviving: without it the host would
			// refuse every later launch as "already hosted".
			go func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("luhmann: launch panicked: %v\n%s", r, debug.Stack())
						srv.ptyHost.ReleaseReservation()
					}
				}()
				if _, err := srv.ptyHost.LaunchReserved(bootstrap, model); err != nil {
					Logv(1, "luhmann: launch failed: %v", err)
				}
			}()
			L.Push(lua.LTrue)
			return 1
		}))

		// sys.luhmannSetupURL() — the Luhmann setup page's URL on the UI port,
		// or nil when the UI is not running. Runs no check (R3963).
		// CRC: crc-Server.md | R3963
		L.SetField(sysTable, "luhmannSetupURL", L.NewFunction(func(L *lua.LState) int {
			if url := srv.luhmannSetupURL(); url != "" {
				L.Push(lua.LString(url))
			} else {
				L.Push(lua.LNil)
			}
			return 1
		}))

		// sys.luhmannStatus() — hosted, sessionID: whether a Luhmann session is
		// hosted and its Claude Code id; false, "" when none is or there is no
		// pty host. A cheap actor read, so a view binds a method that calls it
		// and the per-cycle re-read keeps the control current with no polling.
		// CRC: crc-Server.md | R3923
		L.SetField(sysTable, "luhmannStatus", L.NewFunction(func(L *lua.LState) int {
			hosted, sessionID := false, ""
			if srv.ptyHost != nil {
				hosted, sessionID = srv.ptyHost.Status()
			}
			L.Push(lua.LBool(hosted))
			L.Push(lua.LString(sessionID))
			return 2
		}))

		// sys.luhmannStop() — stop the hosted session and return at once: true
		// when its teardown has started, (nil, errstring) when nothing is hosted.
		// The teardown runs off this executor (PtyHost.StopAsync); the next
		// sys.luhmannStatus() read shows it.
		// CRC: crc-Server.md | R3924
		L.SetField(sysTable, "luhmannStop", L.NewFunction(func(L *lua.LState) int {
			if srv.ptyHost == nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(ptyNoHostMsg))
				return 2
			}
			if err := srv.ptyHost.StopAsync(); err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LTrue)
			return 1
		}))

		// sys.recall(inputs, opts) — delegates to Librarian.Recall.
		// inputs is a Lua array of entry tables or bare integers (chunkIDs).
		// opts is a table with k/includeContent.
		// Returns (resultTable, nil) on success or (nil, errstring) on failure.
		// CRC: crc-Server.md | Seq: seq-recall.md#2.1 | R2628
		L.SetField(sysTable, "recall", L.NewFunction(func(L *lua.LState) int {
			arr := L.CheckTable(1)
			inputs := luaTableToConnectionsInputs(arr)
			opts := RecallOpts{
				IncludeContent: true,
			}
			if optsTbl, ok := L.Get(2).(*lua.LTable); ok && optsTbl != nil {
				if v, ok := optsTbl.RawGetString("includeContent").(lua.LBool); ok {
					opts.IncludeContent = bool(v)
				}
				if v, ok := optsTbl.RawGetString("k").(lua.LNumber); ok {
					opts.K = int(v)
				}
				// R2647: substrate filter exposed via Lua.
				if v, ok := optsTbl.RawGetString("keepTagless").(lua.LBool); ok {
					opts.KeepTagless = bool(v)
				}
				// R2655: --session SID equivalent — substrate loads the
				// session's RD records into the exclusion set.
				if v, ok := optsTbl.RawGetString("session").(lua.LString); ok {
					opts.Session = string(v)
				}
				// R2660: caller-supplied discussed list, as
				// {{tag=..., value=...}, ...}.
				if dt, ok := optsTbl.RawGetString("discussed").(*lua.LTable); ok && dt != nil {
					dt.ForEach(func(_, item lua.LValue) {
						entry, _ := item.(*lua.LTable)
						if entry == nil {
							return
						}
						var d Discussed
						if v, ok := entry.RawGetString("tag").(lua.LString); ok {
							d.Tag = string(v)
						}
						if v, ok := entry.RawGetString("value").(lua.LString); ok {
							d.Value = string(v)
						}
						if d.Tag == "" {
							return
						}
						opts.Discussed = append(opts.Discussed, d)
					})
				}
				// R2677: --propose equivalent — run the statistical
				// derivation pass and surface proposedTags on result chunks.
				if v, ok := optsTbl.RawGetString("propose").(lua.LBool); ok {
					opts.Propose = bool(v)
				}
			}
			if srv.librarian == nil {
				L.Push(lua.LNil)
				L.Push(lua.LString("librarian unavailable"))
				return 2
			}
			res, err := srv.librarian.Recall(inputs, opts)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}

			resTbl := L.NewTable()
			if res.Warning != "" {
				L.SetField(resTbl, "warning", lua.LString(res.Warning))
			}
			chunksTbl := L.NewTable()
			for _, chunk := range res.Chunks {
				chunkTbl := L.NewTable()
				L.SetField(chunkTbl, "chunkID", lua.LNumber(chunk.ChunkID))
				L.SetField(chunkTbl, "path", lua.LString(chunk.Path))
				L.SetField(chunkTbl, "range", lua.LString(chunk.Range))
				L.SetField(chunkTbl, "score", lua.LNumber(chunk.Score))

				subTbl := L.NewTable()
				L.SetField(subTbl, "vectorEc", lua.LNumber(chunk.PerSubstrate.VectorEC))
				L.SetField(subTbl, "trigramEc", lua.LNumber(chunk.PerSubstrate.TrigramEC))
				L.SetField(chunkTbl, "perSubstrate", subTbl)

				tagsTbl := L.NewTable()
				for _, tv := range chunk.Tags {
					tagTbl := L.NewTable()
					L.SetField(tagTbl, "tag", lua.LString(tv.Tag))
					if tv.Value != "" {
						L.SetField(tagTbl, "value", lua.LString(tv.Value))
					}
					tagsTbl.Append(tagTbl)
				}
				L.SetField(chunkTbl, "tags", tagsTbl)

				if chunk.Content != "" {
					L.SetField(chunkTbl, "content", lua.LString(chunk.Content))
				}
				// R2686: derived-tag candidate names, similarity-desc order.
				// Present only when opts.propose was set and the chunk has
				// at least one accumulated RC record. R2743 mirrors scores.
				if len(chunk.ProposedTags) > 0 {
					propTbl := L.NewTable()
					for _, name := range chunk.ProposedTags {
						propTbl.Append(lua.LString(name))
					}
					L.SetField(chunkTbl, "proposedTags", propTbl)
					if len(chunk.ProposedTagScores) > 0 {
						scoreTbl := L.NewTable()
						for _, s := range chunk.ProposedTagScores {
							scoreTbl.Append(lua.LNumber(s))
						}
						L.SetField(chunkTbl, "proposedTagScores", scoreTbl)
					}
				}
				chunksTbl.Append(chunkTbl)
			}
			L.SetField(resTbl, "chunks", chunksTbl)

			L.Push(resTbl)
			return 1
		}))

		// sys.discussed — per-session recall dedup state. Four methods
		// mirroring `ark discussed add/list/clear/prune`.
		// CRC: crc-Server.md | Seq: seq-discussed.md | R2661
		discussedTable := L.NewTable()
		L.SetField(sysTable, "discussed", discussedTable)
		L.SetField(discussedTable, "add", L.NewFunction(func(L *lua.LState) int {
			session := L.CheckString(1)
			if session == "" {
				L.Push(lua.LNil)
				L.Push(lua.LString("session ID required"))
				return 2
			}
			tagsTbl, ok := L.Get(2).(*lua.LTable)
			if !ok || tagsTbl == nil || tagsTbl.Len() == 0 {
				L.Push(lua.LNil)
				L.Push(lua.LString("no tags specified"))
				return 2
			}
			var count int
			var firstErr error
			tagsTbl.ForEach(func(_, item lua.LValue) {
				if firstErr != nil {
					return
				}
				entry, _ := item.(*lua.LTable)
				if entry == nil {
					return
				}
				tag, _ := entry.RawGetString("tag").(lua.LString)
				val, _ := entry.RawGetString("value").(lua.LString)
				if tag == "" {
					return
				}
				if err := srv.db.AddDiscussed(session, string(tag), string(val)); err != nil {
					firstErr = err
					return
				}
				count++
			})
			if firstErr != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(firstErr.Error()))
				return 2
			}
			L.Push(lua.LNumber(count))
			return 1
		}))
		L.SetField(discussedTable, "list", L.NewFunction(func(L *lua.LState) int {
			session := L.CheckString(1)
			if session == "" {
				L.Push(lua.LNil)
				L.Push(lua.LString("session ID required"))
				return 2
			}
			var since time.Duration
			if optsTbl, ok := L.Get(2).(*lua.LTable); ok && optsTbl != nil {
				if v, ok := optsTbl.RawGetString("since").(lua.LString); ok && string(v) != "" {
					d, err := time.ParseDuration(string(v))
					if err != nil {
						L.Push(lua.LNil)
						L.Push(lua.LString("invalid since: " + err.Error()))
						return 2
					}
					since = d
				}
			}
			entries, err := srv.db.ListDiscussed(session, since)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			out := L.NewTable()
			for _, e := range entries {
				row := L.NewTable()
				L.SetField(row, "tag", lua.LString(e.Tag))
				L.SetField(row, "value", lua.LString(e.Value))
				L.SetField(row, "timestamp", lua.LString(e.Timestamp.Format(time.RFC3339Nano)))
				out.Append(row)
			}
			L.Push(out)
			return 1
		}))
		L.SetField(discussedTable, "clear", L.NewFunction(func(L *lua.LState) int {
			session := L.CheckString(1)
			if session == "" {
				L.Push(lua.LNil)
				L.Push(lua.LString("session ID required"))
				return 2
			}
			count, err := srv.db.ClearDiscussed(session)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LNumber(count))
			return 1
		}))
		L.SetField(discussedTable, "prune", L.NewFunction(func(L *lua.LState) int {
			var ttl time.Duration
			if optsTbl, ok := L.Get(1).(*lua.LTable); ok && optsTbl != nil {
				if v, ok := optsTbl.RawGetString("ttl").(lua.LString); ok && string(v) != "" {
					d, err := time.ParseDuration(string(v))
					if err != nil {
						L.Push(lua.LNil)
						L.Push(lua.LString("invalid ttl: " + err.Error()))
						return 2
					}
					ttl = d
				}
			}
			count, err := srv.db.PruneDiscussed(ttl)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LNumber(count))
			return 1
		}))

		// R2383: populate the Lua mirror from state loaded during Server.New.
		srv.curation.refreshLuaTable(L)
		// R2358: pin mutator — append/move-to-top, refresh mirror.
		L.SetField(curationTable, "pin", L.NewFunction(func(L *lua.LState) int {
			chunkID := uint64(L.CheckNumber(1))
			fileID := uint64(L.OptNumber(2, 0))
			path := L.OptString(3, "")
			srv.curation.pin(L, chunkID, fileID, path)
			return 0
		}))
		// R2360: dismiss mutator — remove by chunkID, silent no-op when absent.
		L.SetField(curationTable, "dismiss", L.NewFunction(func(L *lua.LState) int {
			chunkID := uint64(L.CheckNumber(1))
			srv.curation.dismiss(L, chunkID)
			return 0
		}))
		// R2361: sweepOlder mutator — keep only the topmost pin.
		L.SetField(curationTable, "sweepOlder", L.NewFunction(func(L *lua.LState) int {
			srv.curation.sweepOlder(L)
			return 0
		}))

		// mcp:indexing() — returns array of source dirs currently being indexed
		L.SetField(tbl, "indexing", L.NewFunction(func(L *lua.LState) int {
			sources := srv.currentlyIndexing()
			result := L.NewTable()
			for i, dir := range sources {
				result.RawSetInt(i+1, lua.LString(dir))
			}
			L.Push(result)
			return 1
		}))

		// luaStringSlice extracts a []string from a Lua value:
		// string → single-element slice, table → iterate array part.
		luaStringSlice := func(v lua.LValue) []string {
			switch val := v.(type) {
			case lua.LString:
				return []string{string(val)}
			case *lua.LTable:
				var ss []string
				val.ForEach(func(k, v lua.LValue) {
					if _, ok := k.(lua.LNumber); ok {
						ss = append(ss, v.String())
					}
				})
				return ss
			}
			return nil
		}

		// mcp:search_grouped(query, opts) — grouped search results as Lua tables
		L.SetField(tbl, "search_grouped", L.NewFunction(func(L *lua.LState) int {
			query := L.CheckString(1)
			opts := SearchOpts{K: 20}
			if L.GetTop() >= 2 {
				optsTable := L.CheckTable(2)
				if v := optsTable.RawGetString("k"); v != lua.LNil {
					if n, ok := v.(lua.LNumber); ok {
						opts.K = int(n)
					}
				}
				if v := optsTable.RawGetString("mode"); v != lua.LNil {
					mode := v.String()
					switch mode {
					case "contains":
						opts.Contains = query
						query = ""
					case "about":
						opts.About = query
						query = ""
					case "regex":
						opts.Regex = []string{query}
						query = ""
					case "fuzzy":
						opts.Fuzzy = true
					}
					// "combined" is the default — uses query as-is
				}
				if v := optsTable.RawGetString("filter_files"); v != lua.LNil {
					opts.FilterFiles = ExpandTildeSlice(luaStringSlice(v))
				}
				if v := optsTable.RawGetString("exclude_files"); v != lua.LNil {
					opts.ExcludeFiles = ExpandTildeSlice(luaStringSlice(v))
				}
				if v := optsTable.RawGetString("filter_file_tags"); v != lua.LNil {
					opts.FilterFileTags = luaStringSlice(v)
				}
				if v := optsTable.RawGetString("exclude_file_tags"); v != lua.LNil {
					opts.ExcludeFileTags = luaStringSlice(v)
				}
				if v := optsTable.RawGetString("filter"); v != lua.LNil {
					opts.Filter = luaStringSlice(v)
				}
				if v := optsTable.RawGetString("except"); v != lua.LNil {
					opts.Except = luaStringSlice(v)
				}
			}

			// R660, R661, R662: session-scoped search for UI — Lua search_grouped builds SearchOpts (incl. session) and submits to the named session (R662 = the designed SearchCmd's Lua construction path)
			var sessionName string
			if L.GetTop() >= 2 {
				optsTable := L.CheckTable(2)
				if v := optsTable.RawGetString("session"); v != lua.LNil {
					sessionName = v.String()
				}
			}

			var results []GroupedResult
			var err error
			// Multi-strategy only for combined queries; split modes
			// (contains/about/regex) need SearchSplit, not SearchMulti.
			shellContainsTerms(&opts) // R3791: as /search/grouped reads it
			if !opts.Fuzzy && opts.Contains == "" && opts.About == "" && len(opts.Regex) == 0 {
				opts.Multi = true
			}
			if sessionName != "" {
				sess := srv.GetOrCreateSession(sessionName)
				err = sess.RunSearch(query, func(cache *microfts2.ChunkCache) error {
					return SyncVoid(srv.db, func(db *DB) error {
						opts.Cache = cache
						var searchErr error
						results, searchErr = db.SearchGrouped(query, opts)
						return searchErr
					})
				})
			} else {
				results, err = Sync(srv.db, func(db *DB) ([]GroupedResult, error) {
					return db.SearchGrouped(query, opts)
				})
			}
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}

			resultTable := L.NewTable()
			for i, group := range results {
				groupTable := L.NewTable()
				L.SetField(groupTable, "path", lua.LString(group.Path))
				L.SetField(groupTable, "strategy", lua.LString(group.Strategy))
				chunksTable := L.NewTable()
				for j, chunk := range group.Chunks {
					chunkTable := L.NewTable()
					L.SetField(chunkTable, "range", lua.LString(chunk.Range))
					L.SetField(chunkTable, "score", lua.LNumber(chunk.Score))
					L.SetField(chunkTable, "content", lua.LString(chunk.Content))
					L.SetField(chunkTable, "contentType", lua.LString(chunk.ContentType))
					L.SetField(chunkTable, "preview", lua.LString(chunk.Preview))
					chunksTable.RawSetInt(j+1, chunkTable)
				}
				L.SetField(groupTable, "chunks", chunksTable)
				resultTable.RawSetInt(i+1, groupTable)
			}
			L.Push(resultTable)
			return 1
		}))

		// mcp:scheduled(startDate, endDate) — schedule events overlapping the
		// date range, computed from schedule logs via EventScheduler.QueryRange
		// (no DB buckets). endDate is inclusive (whole day).
		// CRC: crc-Server.md | Seq: seq-scheduling.md | R893
		L.SetField(tbl, "scheduled", L.NewFunction(func(L *lua.LState) int {
			startStr := L.CheckString(1)
			endStr := L.CheckString(2)
			loc := time.Now().Location()
			startDR, err := ParseDateValue(startStr, "", loc)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString("bad startDate: " + err.Error()))
				return 2
			}
			endDR, err := ParseDateValue(endStr, "", loc)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString("bad endDate: " + err.Error()))
				return 2
			}
			end := time.Date(endDR.Start.Year(), endDR.Start.Month(), endDR.Start.Day(), 23, 59, 59, 0, loc)
			if endDR.End.After(end) {
				end = endDR.End
			}
			result := L.NewTable()
			if srv.scheduler != nil {
				for i, e := range srv.scheduler.QueryRange(startDR.Start, end, "", false) {
					item := L.NewTable()
					L.SetField(item, "date", lua.LString(e.Date))
					L.SetField(item, "endDate", lua.LString(e.End.Format("20060102")))
					L.SetField(item, "tag", lua.LString(e.Tag))
					L.SetField(item, "summary", lua.LString(e.Summary))
					L.SetField(item, "path", lua.LString(e.Source))
					L.SetField(item, "recurring", lua.LString(e.Spec))
					L.SetField(item, "allDay", lua.LBool(e.AllDay))
					result.RawSetInt(i+1, item)
				}
			}
			L.Push(result)
			return 1
		}))

		// mcp:reschedule(path, tag, newDate, newEndDate) — rewrite the date in
		// the @tag value (preserving the trailing description) and re-index.
		// Returns {old, new}. Delegates to the shared rescheduleTag helper.
		// CRC: crc-Server.md | Seq: seq-scheduling.md | R894
		L.SetField(tbl, "reschedule", L.NewFunction(func(L *lua.LState) int {
			path := L.CheckString(1)
			tag := L.CheckString(2)
			newDate := L.CheckString(3)
			newEndDate := L.OptString(4, "")
			result, err := srv.rescheduleTag(path, tag, newDate, newEndDate, false)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			out := L.NewTable()
			L.SetField(out, "old", lua.LString(result.Old))
			L.SetField(out, "new", lua.LString(result.New))
			L.Push(out)
			return 1
		}))

		// mcp:tagComplete(prefix) — tag-name completions (with descriptions),
		// or value completions when prefix is "tag:valuePrefix". Names from
		// T/D records, values from V records.
		// CRC: crc-Server.md | Seq: seq-tag-value-index.md | R895
		L.SetField(tbl, "tagComplete", L.NewFunction(func(L *lua.LState) int {
			prefix := L.CheckString(1)
			result := L.NewTable()
			if idx := strings.IndexByte(prefix, ':'); idx >= 0 {
				tag := strings.TrimSpace(prefix[:idx])
				valPrefix := strings.TrimSpace(prefix[idx+1:])
				values, err := Sync(srv.db, func(db *DB) ([]TagValueCount, error) {
					return db.TagValues(tag, valPrefix)
				})
				if err != nil {
					L.Push(lua.LNil)
					L.Push(lua.LString(err.Error()))
					return 2
				}
				for i, v := range values {
					item := L.NewTable()
					L.SetField(item, "kind", lua.LString("value"))
					L.SetField(item, "tag", lua.LString(tag))
					L.SetField(item, "value", lua.LString(v.Value))
					L.SetField(item, "count", lua.LNumber(v.Count))
					result.RawSetInt(i+1, item)
				}
				L.Push(result)
				return 1
			}
			lower := strings.ToLower(prefix)
			defs, err := Sync(srv.db, func(db *DB) ([]TagDefInfo, error) {
				return db.TagDefs(nil)
			})
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			descMap := make(map[string]string)
			for _, d := range defs {
				if _, ok := descMap[d.Tag]; !ok {
					descMap[d.Tag] = d.Description
				}
			}
			tags, err := Sync(srv.db, func(db *DB) ([]TagCount, error) {
				return db.TagList()
			})
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			n := 0
			for _, t := range tags {
				if lower != "" && !strings.HasPrefix(strings.ToLower(t.Tag), lower) {
					continue
				}
				n++
				item := L.NewTable()
				L.SetField(item, "kind", lua.LString("name"))
				L.SetField(item, "name", lua.LString(t.Tag))
				L.SetField(item, "description", lua.LString(descMap[t.Tag]))
				L.SetField(item, "count", lua.LNumber(t.Count))
				result.RawSetInt(n, item)
			}
			L.Push(result)
			return 1
		}))

		// mcp:fileStatus(path) — indexed?, the file's per-chunk tags (iterate
		// its chunks, read F records via AllTagsForChunk — chunk-level, not a
		// flat file rollup), and upcoming schedule fires for the file.
		// CRC: crc-Server.md | R896
		L.SetField(tbl, "fileStatus", L.NewFunction(func(L *lua.LState) int {
			path := L.CheckString(1)
			out := L.NewTable()
			indexed, _ := Sync(srv.db, func(db *DB) (bool, error) {
				return db.IsIndexed(path), nil
			})
			L.SetField(out, "indexed", lua.LBool(indexed))
			if !indexed {
				L.Push(out)
				return 1
			}
			type chunkTags struct {
				chunkID uint64
				pairs   []TagValue
			}
			var chunks []chunkTags
			SyncVoid(srv.db, func(db *DB) error {
				fileID, ok := db.PathFileID(path)
				if !ok {
					return nil
				}
				for _, chunkID := range db.ChunkIDsForFile(fileID) {
					pairs, err := db.store.AllTagsForChunk(chunkID)
					if err != nil {
						continue
					}
					chunks = append(chunks, chunkTags{chunkID, pairs})
				}
				return nil
			})
			chunksTable := L.NewTable()
			for ci, ct := range chunks {
				chunkTable := L.NewTable()
				L.SetField(chunkTable, "chunkID", lua.LNumber(ct.chunkID))
				tagsTable := L.NewTable()
				for ti, tv := range ct.pairs {
					pair := L.NewTable()
					L.SetField(pair, "tag", lua.LString(tv.Tag))
					L.SetField(pair, "value", lua.LString(tv.Value))
					tagsTable.RawSetInt(ti+1, pair)
				}
				L.SetField(chunkTable, "tags", tagsTable)
				chunksTable.RawSetInt(ci+1, chunkTable)
			}
			L.SetField(out, "chunks", chunksTable)
			scheduleTable := L.NewTable()
			if srv.scheduler != nil {
				si := 0
				for _, e := range srv.scheduler.Upcoming("") {
					if e.Path != path {
						continue
					}
					si++
					ev := L.NewTable()
					L.SetField(ev, "tag", lua.LString(e.Tag))
					L.SetField(ev, "value", lua.LString(e.Value))
					L.SetField(ev, "nextFire", lua.LString(e.NextFire.Format(time.RFC3339)))
					scheduleTable.RawSetInt(si, ev)
				}
			}
			L.SetField(out, "schedule", scheduleTable)
			L.Push(out)
			return 1
		}))

		// mcp:open(path) — open indexed file with system viewer
		L.SetField(tbl, "open", L.NewFunction(func(L *lua.LState) int {
			path := L.CheckString(1)
			indexed, _ := Sync(srv.db, func(db *DB) (bool, error) {
				return db.IsIndexed(path), nil
			})
			if !indexed {
				L.Push(lua.LNil)
				L.Push(lua.LString("file not indexed"))
				return 2
			}
			// R3781: the one platform opener
			if err := OpenExternal(path); err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(fmt.Sprintf("open: %v", err)))
				return 2
			}
			L.Push(lua.LTrue)
			return 1
		}))

		// mcp.contentURL(ref) — a path or file: URL's /content link, or nil, err.
		// CRC: crc-Server.md | R3927
		L.SetField(tbl, "contentURL", L.NewFunction(func(L *lua.LState) int {
			u, err := ContentURL(L.CheckString(1))
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LString(u))
			return 1
		}))

		// mcp:chatSessions(opts) — indexed conversations, newest first.
		// opts is an optional table {source=, ["for"]=, limit=}, honoring the
		// same narrowing as `ark chats list`.
		// CRC: crc-Server.md | R3284, R3285, R3286, R3287, R3291
		L.SetField(tbl, "chatSessions", L.NewFunction(func(L *lua.LState) int {
			opts := chatSessionOptionsFromLua(L, L.Get(1))
			sessions, err := Sync(srv.db, func(db *DB) ([]ChatSession, error) {
				return db.ChatSessions(opts)
			})
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			result := L.NewTable()
			for i, s := range sessions {
				row := L.NewTable()
				L.SetField(row, "label", lua.LString(s.Label))
				L.SetField(row, "path", lua.LString(s.Path))
				L.SetField(row, "source", lua.LString(s.Source))
				L.SetField(row, "turns", lua.LNumber(s.Turns))
				// RFC3339 so mcp:sort's date comparison orders it correctly.
				L.SetField(row, "modified", lua.LString(s.Modified.Format(time.RFC3339)))
				result.RawSetInt(i+1, row)
			}
			L.Push(result)
			return 1
		}))

		// mcp:chatTranscript(path, opts) — the rendered markdown for one
		// session. Calls the same renderer `ark chats` uses, so CLI and UI
		// output cannot drift (R3291) — the drift being the whole reason this
		// is a binding rather than a reimplementation in Lua.
		// opts is an optional table {withTools=, withThinking=, sidechain=, lineLength=}.
		// CRC: crc-Server.md | R3291
		L.SetField(tbl, "chatTranscript", L.NewFunction(func(L *lua.LState) int {
			path := L.CheckString(1)
			opts := chatRenderOptionsFromLua(L, L.Get(2))
			var buf bytes.Buffer
			if err := RenderChatFile(&buf, path, opts); err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LString(buf.String()))
			return 1
		}))

		// mcp:inbox(show_all) — cross-project message entries as Lua tables
		// CRC: crc-Server.md | Seq: seq-message.md | R563-R568, R620, R623
		L.SetField(tbl, "inbox", L.NewFunction(func(L *lua.LState) int {
			showAll := false
			if L.GetTop() >= 1 {
				showAll = L.ToBool(1)
			}
			entries, err := Sync(srv.db, func(db *DB) ([]InboxEntry, error) {
				return db.Inbox(showAll, false)
			})
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			result := L.NewTable()
			for i, e := range entries {
				row := L.NewTable()
				L.SetField(row, "status", lua.LString(e.Status))
				L.SetField(row, "to", lua.LString(e.To))
				L.SetField(row, "from", lua.LString(e.From))
				L.SetField(row, "summary", lua.LString(e.Summary))
				L.SetField(row, "path", lua.LString(e.Path))
				L.SetField(row, "requestId", lua.LString(e.RequestID))
				L.SetField(row, "kind", lua.LString(e.Kind))
				L.SetField(row, "responseHandled", lua.LString(e.ResponseHandled))
				L.SetField(row, "requestHandled", lua.LString(e.RequestHandled))
				L.SetField(row, "statusDate", lua.LString(e.StatusDate)) // R767
				result.RawSetInt(i+1, row)
			}
			L.Push(result)
			return 1
		}))

		// mcp:sort(table, property, isDate, descending) — sort Lua table in place
		// R758-R764
		L.SetField(tbl, "sort", L.NewFunction(func(L *lua.LState) int {
			tbl := L.CheckTable(1)
			property := L.CheckString(2)
			isDate := false
			if L.GetTop() >= 3 {
				isDate = L.CheckBool(3)
			}
			descending := false
			if L.GetTop() >= 4 {
				descending = L.CheckBool(4)
			}
			_ = isDate // date format (YYYY-MM-DD) sorts correctly as string

			// Collect array entries
			n := tbl.Len()
			entries := make([]lua.LValue, n)
			for i := 1; i <= n; i++ {
				entries[i-1] = tbl.RawGetInt(i)
			}

			// Sort
			sort.SliceStable(entries, func(i, j int) bool {
				vi := getField(entries[i], property)
				vj := getField(entries[j], property)
				// Nil/missing sort to end
				if vi == "" && vj == "" {
					return false
				}
				if vi == "" {
					return false
				}
				if vj == "" {
					return true
				}
				cmp := strings.Compare(strings.ToLower(vi), strings.ToLower(vj))
				if descending {
					return cmp > 0
				}
				return cmp < 0
			})

			// Write back
			for i, v := range entries {
				tbl.RawSetInt(i+1, v)
			}

			L.Push(tbl)
			return 1
		}))

		// mcp:parseJson(str) — parse JSON string into Lua table
		// R569, R571
		L.SetField(tbl, "parseJson", L.NewFunction(func(L *lua.LState) int {
			str := L.CheckString(1)
			var data any
			if err := json.Unmarshal([]byte(str), &data); err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(jsonToLua(L, data))
			return 1
		}))

		// mcp:readJsonFile(path) — read file and parse JSON into Lua table
		// R570, R571
		L.SetField(tbl, "readJsonFile", L.NewFunction(func(L *lua.LState) int {
			path := L.CheckString(1)
			raw, err := os.ReadFile(path)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			var data any
			if err := json.Unmarshal(raw, &data); err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(jsonToLua(L, data))
			return 1
		}))

		// mcp.setTags(path, tags) — bulk tag write on a file
		// CRC: crc-Server.md | Seq: seq-message.md | R768-R772
		L.SetField(tbl, "setTags", L.NewFunction(func(L *lua.LState) int {
			path := L.CheckString(1)
			tagsTable := L.CheckTable(2)

			data, enc, err := ReadEditableText(path) // R3662
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}

			tb := ParseTagBlock(data)
			tagsTable.ForEach(func(k, v lua.LValue) {
				name := k.String()
				value := v.String()
				tb.Set(name, value)
				if name == "status" {
					tb.Set("status-date", time.Now().Format("2006-01-02"))
				}
			})

			if err := os.WriteFile(path, EncodeText(tb.Render(), enc), 0644); err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LTrue)
			return 1
		}))

		// mcp.readMessage(path) — read message file, return tags + rendered body
		// CRC: crc-Server.md | Seq: seq-message.md | R773-R777
		L.SetField(tbl, "readMessage", L.NewFunction(func(L *lua.LState) int {
			path := L.CheckString(1)

			data, err := ReadText(path) // R3663
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}

			tb := ParseTagBlock(data)

			// Build tags table from tag block only
			// CRC: crc-Server.md | R776
			tagsResult := L.NewTable()
			for _, tag := range tb.Tags() {
				L.SetField(tagsResult, tag.Name, lua.LString(tag.Value))
			}

			// Render body via goldmark
			var buf bytes.Buffer
			body := tb.Body()
			if body != nil {
				goldmark.Convert(body, &buf)
			}

			result := L.NewTable()
			L.SetField(result, "tags", tagsResult)
			L.SetField(result, "html", lua.LString(buf.String()))
			L.Push(result)
			return 1
		}))

		// mcp.tmp_add(path, content, strategy) — add a tmp:// document
		// R688
		L.SetField(tbl, "tmp_add", L.NewFunction(func(L *lua.LState) int {
			path := L.CheckString(1)
			content := L.CheckString(2)
			strategy := "lines"
			if L.GetTop() >= 3 {
				if s := L.CheckString(3); s != "" {
					strategy = s
				}
			}
			fid, err := Sync(srv.db, func(db *DB) (uint64, error) {
				return db.AddTmpFile(path, strategy, []byte(content))
			})
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LNumber(fid))
			return 1
		}))

		// mcp.tmp_update(path, content, strategy) — update tmp:// document
		// R689
		L.SetField(tbl, "tmp_update", L.NewFunction(func(L *lua.LState) int {
			path := L.CheckString(1)
			content := L.CheckString(2)
			strategy := "lines"
			if L.GetTop() >= 3 {
				if s := L.CheckString(3); s != "" {
					strategy = s
				}
			}
			if err := SyncVoid(srv.db, func(db *DB) error {
				return db.UpdateTmpFile(path, strategy, []byte(content))
			}); err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LTrue)
			return 1
		}))

		// mcp.tmp_remove(path) — remove tmp:// document
		// R690
		L.SetField(tbl, "tmp_remove", L.NewFunction(func(L *lua.LState) int {
			path := L.CheckString(1)
			if err := SyncVoid(srv.db, func(db *DB) error {
				return db.RemoveTmpFile(path)
			}); err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LTrue)
			return 1
		}))

		// mcp.tmp_list() — list all tmp:// paths
		// R691
		L.SetField(tbl, "tmp_list", L.NewFunction(func(L *lua.LState) int {
			paths, _ := Sync(srv.db, func(db *DB) ([]string, error) {
				return db.TmpFiles(), nil
			})
			result := L.NewTable()
			for i, p := range paths {
				result.RawSetInt(i+1, lua.LString(p))
			}
			L.Push(result)
			return 1
		}))

		// mcp.tmp_get(path) — return the stored content of an existing
		// tmp:// document. Errors when the path lacks the tmp:// prefix
		// or the document is absent from the overlay.
		// CRC: crc-Server.md | R2406
		L.SetField(tbl, "tmp_get", L.NewFunction(func(L *lua.LState) int {
			path := L.CheckString(1)
			content, err := Sync(srv.db, func(db *DB) ([]byte, error) {
				return db.TmpContent(path)
			})
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LString(content))
			return 1
		}))

		// mcp:listSource(sourcePath, prototype) — list one directory level
		// with in-process classification. Replaces per-node subprocess calls.
		// CRC: crc-Server.md | R835-R848
		L.SetField(tbl, "listSource", L.NewFunction(func(L *lua.LState) int {
			sourcePath := L.CheckString(1)

			// Find matching source in config
			cfg, _ := Sync(srv.db, func(db *DB) (*Config, error) {
				return db.Config(), nil
			})
			var matchedSource *Source
			for i := range cfg.Sources {
				if cfg.Sources[i].Dir == sourcePath || strings.HasPrefix(sourcePath, cfg.Sources[i].Dir+"/") {
					matchedSource = &cfg.Sources[i]
					break
				}
			}
			if matchedSource == nil {
				L.Push(L.NewTable()) // R837: empty table if not in a source
				return 1
			}

			// Check prototype argument
			// CRC: crc-Server.md | R845
			var prototype *lua.LTable
			var hasNew bool
			var sessionCreate *lua.LFunction
			if L.GetTop() >= 2 && L.Get(2) != lua.LNil {
				proto, ok := L.Get(2).(*lua.LTable)
				if !ok {
					L.ArgError(2, "prototype must be a table")
					return 0
				}
				prototype = proto
				// Check for type-specific "new" method via rawget (only on
				// the prototype itself). The inherited new() from the root
				// prototype captures the wrong prototype in its closure,
				// creating Object instances instead of the target type.
				// Types with their own new() override this correctly.
				newMethod := prototype.RawGetString("new")
				hasNew = newMethod != lua.LNil && newMethod.Type() == lua.LTFunction
				// Get session:create for the standard path
				sessionGlobal := L.GetGlobal("session")
				if sessionTbl, ok := sessionGlobal.(*lua.LTable); ok {
					if createVal := L.GetField(sessionTbl, "create"); createVal.Type() == lua.LTFunction {
						sessionCreate = createVal.(*lua.LFunction)
					}
				}
			}

			// wirePrototype applies prototype wiring to an entry table
			// CRC: crc-Server.md | R845
			wirePrototype := func(entryTbl *lua.LTable) *lua.LTable {
				if prototype == nil {
					return entryTbl
				}
				if hasNew {
					if err := L.CallByParam(lua.P{
						Fn:      L.GetField(prototype, "new"),
						NRet:    1,
						Protect: true,
					}, prototype, entryTbl); err != nil {
						log.Printf("listSource: prototype:new() failed: %v", err)
					} else {
						entryTbl = L.CheckTable(-1)
						L.Pop(1)
					}
				} else if sessionCreate != nil {
					if err := L.CallByParam(lua.P{
						Fn:      sessionCreate,
						NRet:    1,
						Protect: true,
					}, L.GetGlobal("session"), prototype, entryTbl); err != nil {
						log.Printf("listSource: session:create() failed: %v", err)
					} else {
						entryTbl = L.CheckTable(-1)
						L.Pop(1)
					}
				} else {
					L.SetMetatable(entryTbl, prototype)
				}
				return entryTbl
			}

			// Read directory entries
			// CRC: crc-Server.md | R836
			entries, err := os.ReadDir(sourcePath)
			if err != nil {
				L.Push(L.NewTable())
				return 1
			}

			// Sort: dirs first, then alphabetically
			// CRC: crc-Server.md | R841
			sort.Slice(entries, func(i, j int) bool {
				di, dj := entries[i].IsDir(), entries[j].IsDir()
				if di != dj {
					return di
				}
				return entries[i].Name() < entries[j].Name()
			})

			result := L.NewTable()
			idx := 0

			for _, entry := range entries {
				name := entry.Name()
				fullPath := filepath.Join(sourcePath, name)
				isDir := entry.IsDir()

				// Compute relPath from source root
				relPath, _ := filepath.Rel(matchedSource.Dir, fullPath)

				// Classify via ShowWhy
				// CRC: crc-Server.md | R839, R840
				why, err := cfg.ShowWhy(fullPath)
				state := "unresolved"
				var whyPatterns, whySources string
				whyConflict := false
				if err == nil && why != nil {
					state = why.Status
					whyPatterns = strings.Join(why.Patterns, ", ")
					whySources = strings.Join(why.Sources, ", ")
					whyConflict = why.Conflict
				}

				// Check for ignore files in directories
				// CRC: crc-Server.md | R842
				hasIgnoreFile := false
				if isDir {
					for _, ignName := range []string{".gitignore", ".arkignore"} {
						if _, err := os.Stat(filepath.Join(fullPath, ignName)); err == nil {
							hasIgnoreFile = true
							break
						}
					}
				}

				// Build entry table
				// CRC: crc-Server.md | R838
				entryTbl := L.NewTable()
				L.SetField(entryTbl, "name", lua.LString(name))
				L.SetField(entryTbl, "relPath", lua.LString(relPath))
				L.SetField(entryTbl, "fullPath", lua.LString(fullPath))
				L.SetField(entryTbl, "isDir", lua.LBool(isDir))
				L.SetField(entryTbl, "state", lua.LString(state))
				L.SetField(entryTbl, "whyPatterns", lua.LString(whyPatterns))
				L.SetField(entryTbl, "whySources", lua.LString(whySources))
				L.SetField(entryTbl, "whyConflict", lua.LBool(whyConflict))
				L.SetField(entryTbl, "hasIgnoreFile", lua.LBool(hasIgnoreFile))

				entryTbl = wirePrototype(entryTbl)

				idx++
				result.RawSetInt(idx, entryTbl)
			}

			L.Push(result)
			return 1
		}))

		// mcp.definedTags() — read-only list of defined tags + descriptions.
		// Same store as POST /tags/defs. Sorted ascending by tag; duplicate
		// tag names deduplicated, keeping the first non-empty description.
		// CRC: crc-Server.md | R2364
		L.SetField(tbl, "definedTags", L.NewFunction(func(L *lua.LState) int {
			defs, err := Sync(srv.db, func(db *DB) ([]TagDefInfo, error) {
				return db.TagDefs(nil)
			})
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			seen := make(map[string]int, len(defs))
			unique := defs[:0]
			for _, d := range defs {
				if i, ok := seen[d.Tag]; ok {
					if unique[i].Description == "" && d.Description != "" {
						unique[i].Description = d.Description
					}
					continue
				}
				seen[d.Tag] = len(unique)
				unique = append(unique, d)
			}
			sort.Slice(unique, func(i, j int) bool { return unique[i].Tag < unique[j].Tag })
			result := L.NewTable()
			for i, d := range unique {
				row := L.NewTable()
				L.SetField(row, "tag", lua.LString(d.Tag))
				L.SetField(row, "description", lua.LString(d.Description))
				result.RawSetInt(i+1, row)
			}
			L.Push(result)
			return 1
		}))

		// mcp.chunkInfo(chunkID) — per-chunk metadata bundle for the
		// curation workshop's chunk card. Sync read; errors follow
		// (nil, errstring); unknown chunk → (nil, "chunk not found").
		// CRC: crc-Server.md | R2386, R2389
		L.SetField(tbl, "chunkInfo", L.NewFunction(func(L *lua.LState) int {
			chunkID := uint64(L.CheckNumber(1))
			info, err := Sync(srv.db, func(db *DB) (ChunkInfo, error) {
				return db.ChunkInfo(chunkID)
			})
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			row := L.NewTable()
			L.SetField(row, "chunkID", lua.LNumber(info.ChunkID))
			L.SetField(row, "fileID", lua.LNumber(info.FileID))
			L.SetField(row, "path", lua.LString(info.Path))
			L.SetField(row, "range", lua.LString(info.Range))
			L.SetField(row, "byteStart", lua.LNumber(info.ByteStart))
			L.SetField(row, "byteEnd", lua.LNumber(info.ByteEnd))
			L.SetField(row, "writable", lua.LBool(info.Writable))
			L.SetField(row, "commentSyntax", lua.LString(info.CommentSyntax))
			L.SetField(row, "strategy", lua.LString(info.Strategy)) // R3864
			L.Push(row)
			return 1
		}))

		// mcp.chunkText(chunkID) — chunk text bytes by chunkID. Wraps
		// DB.ChunkTextByID, which routes through ChunkInfo + ChunkText.
		// CRC: crc-Server.md | R2402
		L.SetField(tbl, "chunkText", L.NewFunction(func(L *lua.LState) int {
			chunkID := uint64(L.CheckNumber(1))
			text, err := Sync(srv.db, func(db *DB) ([]byte, error) {
				return db.ChunkTextByID(chunkID)
			})
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LString(text))
			return 1
		}))

		// mcp.parseTagBlock(text) — parse the leading @name: value block
		// of text. Pure function; wraps ParseTagBlock. Returns a Lua
		// table {tags = [{name, value}, ...], body}.
		// CRC: crc-Server.md | R2404, R2405
		L.SetField(tbl, "parseTagBlock", L.NewFunction(func(L *lua.LState) int {
			text := L.CheckString(1)
			tb := ParseTagBlock([]byte(text))
			result := L.NewTable()
			tags := L.NewTable()
			for i, t := range tb.Tags() {
				row := L.NewTable()
				L.SetField(row, "name", lua.LString(t.Name))
				L.SetField(row, "value", lua.LString(t.Value))
				tags.RawSetInt(i+1, row)
			}
			L.SetField(result, "tags", tags)
			L.SetField(result, "body", lua.LString(tb.Body()))
			L.Push(result)
			return 1
		}))

		// mcp.extractTagValues(text, strategy) — extract every
		// @name: value found anywhere in the text, using the same
		// scanner the indexer uses. Catches mid-chunk tags and @id
		// lines that ParseTagBlock (leading-block-only) misses. Pure
		// function over content + chunker strategy name.
		// CRC: crc-Server.md | R2426
		L.SetField(tbl, "extractTagValues", L.NewFunction(func(L *lua.LState) int {
			text := L.CheckString(1)
			strategy := L.OptString(2, "markdown")
			result := L.NewTable()
			if srv.db.StrategyTagless(strategy) { // R3863: a tagless chunker's text yields nothing
				L.Push(result)
				return 1
			}
			values := ExtractTagValues([]byte(text), strategy)
			for i, tv := range values {
				row := L.NewTable()
				L.SetField(row, "name", lua.LString(tv.Tag))
				L.SetField(row, "value", lua.LString(tv.Value))
				result.RawSetInt(i+1, row)
			}
			L.Push(result)
			return 1
		}))

		// mcp.suggestExtLocator(chunkID) — three-layer locator algorithm.
		// CRC: crc-Server.md | R2397, R2398, R2399, R2400, R2401
		L.SetField(tbl, "suggestExtLocator", L.NewFunction(func(L *lua.LState) int {
			chunkID := uint64(L.CheckNumber(1))
			sug, err := Sync(srv.db, func(db *DB) (LocatorSuggestion, error) {
				return db.SuggestExtLocator(chunkID)
			})
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			row := L.NewTable()
			L.SetField(row, "base", lua.LString(sug.Base))
			L.SetField(row, "baseValue", lua.LString(sug.BaseValue))
			L.SetField(row, "locator", lua.LString(sug.LocatorText))
			L.SetField(row, "locatorKind", lua.LString(sug.LocatorKind))
			L.SetField(row, "locatorText", lua.LString(sug.LocatorText))
			L.SetField(row, "withinFileDupCount", lua.LNumber(sug.WithinFileDupCount))
			scope := L.NewTable()
			L.SetField(scope, "chunks", lua.LNumber(sug.CrossFileScope.Chunks))
			L.SetField(scope, "files", lua.LNumber(sug.CrossFileScope.Files))
			L.SetField(row, "crossFileScope", scope)
			L.Push(row)
			return 1
		}))

		// mcp.setExtTag(targetSpec, tag, value) — author an @ext routing
		// into the mirror tree. CRC: crc-Server.md | R2393, R2395
		L.SetField(tbl, "setExtTag", L.NewFunction(func(L *lua.LState) int {
			targetSpec := L.CheckString(1)
			tag := L.CheckString(2)
			value := L.CheckString(3)
			err := SyncVoid(srv.db, func(db *DB) error {
				return db.SetExtTag(targetSpec, tag, value)
			})
			if err != nil {
				L.Push(lua.LFalse)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LTrue)
			return 1
		}))

		// mcp.removeExtTag(targetSpec, tag) — remove an @ext routing
		// from its mirror file (silent no-op when missing).
		// CRC: crc-Server.md | R2396
		L.SetField(tbl, "removeExtTag", L.NewFunction(func(L *lua.LState) int {
			targetSpec := L.CheckString(1)
			tag := L.CheckString(2)
			err := SyncVoid(srv.db, func(db *DB) error {
				return db.RemoveExtTag(targetSpec, tag, "")
			})
			if err != nil {
				L.Push(lua.LFalse)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LTrue)
			return 1
		}))

		// mcp.extAccept(targetSpec, tag, value, opts) — the workshop's
		// one-shot fire: candidate+accept composed inside a single Sync
		// closure on the DB actor, so nothing interleaves and the ledger
		// trail matches the CLI pair. Returns {disposition = <applied>}
		// (honest about the capability degrade) or (nil, errstring).
		// CRC: crc-Server.md | Seq: seq-ext-author.md#5.1 | R3247, R3248, R3250
		L.SetField(tbl, "extAccept", L.NewFunction(func(L *lua.LState) int {
			targetSpec := L.CheckString(1)
			tag := L.CheckString(2)
			value := L.OptString(3, "")
			disposition, replace, insight := extDispositionExternal, false, ""
			if optsTbl, ok := L.Get(4).(*lua.LTable); ok && optsTbl != nil {
				if v, ok := optsTbl.RawGetString("disposition").(lua.LString); ok {
					disposition = string(v)
				}
				if v, ok := optsTbl.RawGetString("replace").(lua.LBool); ok {
					replace = bool(v)
				}
				if v, ok := optsTbl.RawGetString("insight").(lua.LString); ok {
					insight = string(v)
				}
			}
			if err := checkExtDisposition(disposition); err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			applied, err := Sync(srv.db, func(db *DB) (string, error) {
				if err := db.CandidateExtTag(targetSpec, tag, value, insight, disposition, replace); err != nil {
					return "", err
				}
				return db.AcceptExtTag(targetSpec, tag, value)
			})
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			row := L.NewTable()
			L.SetField(row, "disposition", lua.LString(applied))
			L.Push(row)
			return 1
		}))

		// mcp.extRemove(targetSpec, tag, opts) — disposition-dispatched
		// remove: external (default) drops the (TARGET, tag) mirror
		// routings; internal deletes the inline line via the removal
		// stencil and never degrades. Returns {disposition = <applied>}
		// or (nil, errstring).
		// CRC: crc-Server.md | Seq: seq-ext-author.md#5.4 | R3248, R3249, R3250
		L.SetField(tbl, "extRemove", L.NewFunction(func(L *lua.LState) int {
			targetSpec := L.CheckString(1)
			tag := L.CheckString(2)
			disposition := extDispositionExternal
			if optsTbl, ok := L.Get(3).(*lua.LTable); ok && optsTbl != nil {
				if v, ok := optsTbl.RawGetString("disposition").(lua.LString); ok {
					disposition = string(v)
				}
			}
			if err := checkExtDisposition(disposition); err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			// Dispatch inside the actor closure — the shape handleExtRemove uses.
			err := SyncVoid(srv.db, func(db *DB) error {
				if disposition == extDispositionInternal {
					return db.RemoveInternalTag(targetSpec, tag)
				}
				return db.RemoveExtTag(targetSpec, tag, "")
			})
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			row := L.NewTable()
			L.SetField(row, "disposition", lua.LString(disposition))
			L.Push(row)
			return 1
		}))

		// mcp.extReject(targetSpec, tag, value) — the third judgment
		// gesture. Without it extAccept/extRemove make a review console
		// that can only say yes. `value` is optional; empty rejects every
		// value of the tag on that TARGET. Returns true or (nil, errstring).
		// CRC: crc-Server.md | Seq: seq-ext-author.md#4.4 | R3260
		L.SetField(tbl, "extReject", L.NewFunction(func(L *lua.LState) int {
			targetSpec := L.CheckString(1)
			tag := L.CheckString(2)
			value := L.OptString(3, "")
			if err := SyncVoid(srv.db, func(db *DB) error {
				return db.RejectExtTag(targetSpec, tag, value)
			}); err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LTrue)
			return 1
		}))

		// mcp.extAmend(sourceTvid, tag, value, opts) — revise a pending
		// proposal in place. opts is an optional table {target, insight,
		// disposition, replace}; a key **absent from the table** becomes a
		// nil ExtAmendOpts field, i.e. carry the old line's value forward.
		// Lua's absent-vs-false distinction maps onto the pointer fields
		// directly, which is why each key is read with a presence check
		// rather than an OptString/OptBool default. Returns true or
		// (nil, errstring).
		// CRC: crc-Server.md | Seq: seq-ext-author.md#6 | R3261
		L.SetField(tbl, "extAmend", L.NewFunction(func(L *lua.LState) int {
			sourceTvid := uint64(L.CheckInt64(1))
			tag := L.CheckString(2)
			value := L.OptString(3, "")
			var opts ExtAmendOpts
			if optsTbl, ok := L.Get(4).(*lua.LTable); ok && optsTbl != nil {
				if v, ok := optsTbl.RawGetString("target").(lua.LString); ok {
					opts.Target = ptrTo(string(v))
				}
				if v, ok := optsTbl.RawGetString("insight").(lua.LString); ok {
					opts.Insight = ptrTo(string(v))
				}
				if v, ok := optsTbl.RawGetString("disposition").(lua.LString); ok {
					if err := checkExtDisposition(string(v)); err != nil {
						L.Push(lua.LNil)
						L.Push(lua.LString(err.Error()))
						return 2
					}
					opts.Disposition = ptrTo(string(v))
				}
				if v, ok := optsTbl.RawGetString("replace").(lua.LBool); ok {
					opts.Replace = ptrTo(bool(v))
				}
			}
			if err := SyncVoid(srv.db, func(db *DB) error {
				return db.AmendExtCandidate(sourceTvid, tag, value, opts)
			}); err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LTrue)
			return 1
		}))

		// mcp.extPending(opts) — the ledger read behind {chunk, limit},
		// both optional. Returns a Lua array of row tables carrying the
		// CandidateRow fields (chunks as a nested array), already ranked
		// (R3253), or (nil, errstring). The only mcp.ext* binding taking a
		// chunkid rather than a TARGET spec, and only because it reads: the
		// mutating bindings resolve TARGETs server-side at fire time so
		// they cannot race a reindex into a stale identity (R3250).
		// CRC: crc-Server.md | Seq: seq-ext-author.md#7.4 | R3262
		L.SetField(tbl, "extPending", L.NewFunction(func(L *lua.LState) int {
			var filter []uint64
			limit := 0
			if optsTbl, ok := L.Get(1).(*lua.LTable); ok && optsTbl != nil {
				if v, ok := optsTbl.RawGetString("chunk").(lua.LNumber); ok {
					filter = append(filter, uint64(v))
				}
				if v, ok := optsTbl.RawGetString("limit").(lua.LNumber); ok {
					limit = int(v)
				}
			}
			rows, err := Sync(srv.db, func(db *DB) ([]CandidateRow, error) {
				return db.store.PendingCandidates(filter, limit)
			})
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			out := L.NewTable()
			for _, row := range rows {
				t := L.NewTable()
				L.SetField(t, "tvid", lua.LNumber(row.SourceTvid))
				L.SetField(t, "target", lua.LString(row.Target))
				L.SetField(t, "tag", lua.LString(row.Tagname))
				L.SetField(t, "value", lua.LString(row.Value))
				L.SetField(t, "insight", lua.LString(row.Insight))
				L.SetField(t, "disposition", lua.LString(row.Disposition))
				L.SetField(t, "replace", lua.LBool(row.Replace))
				L.SetField(t, "tally", lua.LNumber(row.Tally))
				L.SetField(t, "date", lua.LString(row.Date))
				chunks := L.NewTable()
				for _, c := range row.Chunks {
					chunks.Append(lua.LNumber(c))
				}
				L.SetField(t, "chunks", chunks)
				out.Append(t)
			}
			L.Push(out)
			return 1
		}))

		// mcp.replaceRegion(path, byteStart, byteEnd, newText) — atomic
		// byte-range write through DB.ReplaceRegion. Returns (true, nil)
		// or (false, errstring). CRC: crc-Server.md | R2390, R2391
		L.SetField(tbl, "replaceRegion", L.NewFunction(func(L *lua.LState) int {
			path := L.CheckString(1)
			byteStart := uint64(L.CheckNumber(2))
			byteEnd := uint64(L.CheckNumber(3))
			newText := L.CheckString(4)
			err := SyncVoid(srv.db, func(db *DB) error {
				return db.ReplaceRegion(path, byteStart, byteEnd, []byte(newText))
			})
			if err != nil {
				L.Push(lua.LFalse)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LTrue)
			return 1
		}))

		// mcp.suggestTagNames(chunkID, k) — chunk → tag-name candidates.
		// CRC: crc-Server.md | R2258, R2266, R2267, R2268, R2269, R2270
		L.SetField(tbl, "suggestTagNames", L.NewFunction(func(L *lua.LState) int {
			chunkID := uint64(L.CheckNumber(1))
			k := int(L.CheckNumber(2))
			out, err := srv.librarian.SuggestTagNames(chunkID, k)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			result := L.NewTable()
			for i, s := range out {
				row := L.NewTable()
				L.SetField(row, "tag", lua.LString(s.Tag))
				L.SetField(row, "score", lua.LNumber(s.Score))
				files := L.NewTable()
				for j, f := range s.MotivatingFiles {
					fr := L.NewTable()
					L.SetField(fr, "fileID", lua.LNumber(f.FileID))
					L.SetField(fr, "path", lua.LString(f.Path))
					L.SetField(fr, "score", lua.LNumber(f.Score))
					files.RawSetInt(j+1, fr)
				}
				L.SetField(row, "motivatingFiles", files)
				result.RawSetInt(i+1, row)
			}
			L.Push(result)
			return 1
		}))

		// mcp.chunksForTag(tag, k) — tag → chunk candidates (live).
		// CRC: crc-Server.md | R2259, R2266, R2267, R2268, R2269, R2270
		L.SetField(tbl, "chunksForTag", L.NewFunction(func(L *lua.LState) int {
			tag := L.CheckString(1)
			k := int(L.CheckNumber(2))
			out, err := srv.librarian.ChunksForTag(tag, k)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			result := L.NewTable()
			for i, s := range out {
				result.RawSetInt(i+1, chunkSuggestionToLua(L, s))
			}
			L.Push(result)
			return 1
		}))

		// mcp.chunksForTagDef(tag, fileID, k) — tag-def → chunk candidates (live).
		// CRC: crc-Server.md | R2260, R2266, R2267, R2268, R2269, R2270
		L.SetField(tbl, "chunksForTagDef", L.NewFunction(func(L *lua.LState) int {
			tag := L.CheckString(1)
			fileID := uint64(L.CheckNumber(2))
			k := int(L.CheckNumber(3))
			out, err := srv.librarian.ChunksForTagDef(tag, fileID, k)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			result := L.NewTable()
			for i, s := range out {
				result.RawSetInt(i+1, chunkSuggestionToLua(L, s))
			}
			L.Push(result)
			return 1
		}))

		// mcp.topKChunksForTag(tag, k) — cached top-K with alibi-stamp filter.
		// CRC: crc-Server.md | R2261, R2266, R2267, R2268, R2269, R2270
		L.SetField(tbl, "topKChunksForTag", L.NewFunction(func(L *lua.LState) int {
			tag := L.CheckString(1)
			k := int(L.CheckNumber(2))
			out, err := srv.librarian.TopKChunksForTag(tag, k)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			result := L.NewTable()
			for i, s := range out {
				result.RawSetInt(i+1, chunkSuggestionToLua(L, s))
			}
			L.Push(result)
			return 1
		}))

		// mcp.relatedTags(tag, k) — tags whose ED vectors are nearest the
		// focused tag's ED records.
		// CRC: crc-Server.md | R2262, R2266, R2267, R2268, R2269, R2270
		L.SetField(tbl, "relatedTags", L.NewFunction(func(L *lua.LState) int {
			tag := L.CheckString(1)
			k := int(L.CheckNumber(2))
			out, err := srv.librarian.RelatedTags(tag, k)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			result := L.NewTable()
			for i, s := range out {
				result.RawSetInt(i+1, tagSimilarityToLua(L, s))
			}
			L.Push(result)
			return 1
		}))

		// mcp.tagPairConflict(tagA, tagB) — max-pair cosine across two tags'
		// ED records. Returns a single table (not an array).
		// CRC: crc-Server.md | R2263, R2266, R2267, R2268, R2269, R2270
		L.SetField(tbl, "tagPairConflict", L.NewFunction(func(L *lua.LState) int {
			tagA := L.CheckString(1)
			tagB := L.CheckString(2)
			out, err := srv.librarian.TagPairConflict(tagA, tagB)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(tagSimilarityToLua(L, out))
			return 1
		}))

		// mcp.tagDrift(tag) — within-tag pairwise cosine across one tag's
		// ED records, sorted by score descending.
		// CRC: crc-Server.md | R2264, R2266, R2267, R2268, R2269, R2270
		L.SetField(tbl, "tagDrift", L.NewFunction(func(L *lua.LState) int {
			tag := L.CheckString(1)
			out, err := srv.librarian.TagDrift(tag)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			result := L.NewTable()
			for i, p := range out {
				row := L.NewTable()
				L.SetField(row, "fileIDA", lua.LNumber(p.FileIDA))
				L.SetField(row, "pathA", lua.LString(p.PathA))
				L.SetField(row, "fileIDB", lua.LNumber(p.FileIDB))
				L.SetField(row, "pathB", lua.LString(p.PathB))
				L.SetField(row, "score", lua.LNumber(p.Score))
				result.RawSetInt(i+1, row)
			}
			L.Push(result)
			return 1
		}))

		// mcp.sweepHotCorrelationsAsync() — fire-and-forget HC sweep.
		// Enqueues through Librarian.SweepHotCorrelationsAsync; returns
		// nothing. Caller subscribes to tmp://sweep/hot-correlations.md
		// via mcp.subscribe for progress/terminal state.
		// CRC: crc-Server.md | R2408, R2410
		L.SetField(tbl, "sweepHotCorrelationsAsync", L.NewFunction(func(L *lua.LState) int {
			srv.librarian.SweepHotCorrelationsAsync()
			return 0
		}))

		// mcp.sweepHotCorrelations() — corpus-wide HC sweep through
		// enqueueWrite. Mirrors HandleSweepCorrelations exactly.
		// CRC: crc-Server.md | R2265, R2270
		L.SetField(tbl, "sweepHotCorrelations", L.NewFunction(func(L *lua.LState) int {
			type outcome struct {
				result *HCSweepResult
				err    error
			}
			ch := make(chan outcome, 1)
			if err := SyncVoid(srv.db, func(db *DB) error {
				accepted := db.enqueueWrite(func(_ *microfts2.DB) {
					res, err := srv.librarian.SweepHotCorrelations()
					ch <- outcome{res, err}
				})
				if !accepted {
					return ErrDBClosing // R3878
				}
				return nil
			}); err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			o := <-ch
			if o.err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(o.err.Error()))
				return 2
			}
			result := L.NewTable()
			if o.result == nil {
				L.SetField(result, "status", lua.LString("embedding-unavailable"))
				L.Push(result)
				return 1
			}
			L.SetField(result, "startedAt", lua.LString(o.result.StartedAt.Format(time.RFC3339)))
			L.SetField(result, "completedAt", lua.LString(o.result.CompletedAt.Format(time.RFC3339)))
			L.SetField(result, "durationMs", lua.LNumber(o.result.DurationMS))
			L.SetField(result, "changedEDs", lua.LNumber(o.result.ChangedEDs))
			L.SetField(result, "changedECs", lua.LNumber(o.result.ChangedECs))
			L.SetField(result, "tagsRebuilt", lua.LNumber(o.result.TagsRebuilt))
			L.SetField(result, "tagsTouched", lua.LNumber(o.result.TagsTouched))
			L.SetField(result, "orphanTotal", lua.LNumber(o.result.OrphanTotal))
			L.SetField(result, "fromScratch", lua.LBool(o.result.FromScratch))
			L.Push(result)
			return 1
		}))

		// mcp.findConnections(chunkIDs, opts) — fire-and-forget bridge
		// for the find-connections sidecar. Returns the request ID
		// string immediately. Returns (nil, "agent unavailable") when
		// no `ark connections --wait` consumer has been observed
		// inside the availability window; returns (nil, "chunkIDs
		// empty") when the array is empty.
		// CRC: crc-Server.md | Seq: seq-find-connections.md | R2313, R2322, R2323, R2324, R2325
		L.SetField(tbl, "findConnections", L.NewFunction(func(L *lua.LState) int {
			arr := L.CheckTable(1)
			ids := make([]uint64, 0, arr.Len())
			arr.ForEach(func(_, v lua.LValue) {
				if n, ok := v.(lua.LNumber); ok {
					if n >= 0 {
						ids = append(ids, uint64(n))
					}
				}
			})
			opts := FindConnectionsOpts{}
			if optsTbl, ok := L.Get(2).(*lua.LTable); ok && optsTbl != nil {
				if v, ok := optsTbl.RawGetString("timeoutSeconds").(lua.LNumber); ok {
					opts.TimeoutSeconds = int(v)
				}
			}
			if srv.librarian == nil {
				L.Push(lua.LNil)
				L.Push(lua.LString("agent unavailable"))
				return 2
			}
			// mcp.findConnections is the 1G call shape (chunkID array,
			// turbo mode). The unified sys.findConnections supports
			// path:range + text inputs and the normal-mode pipeline.
			// R2568
			id, err := srv.librarian.FindConnectionsByChunkIDs(ids, opts)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LString(id))
			return 1
		}))

		// mcp.subscribe(sessionID, filter) — register/replace a
		// subscription for sessionID. Filter mirrors TagSub with
		// lowerCamelCase fields. Replace-by-(session, tag): drops any
		// prior sub on the same tag for this session, then appends
		// the new one. Starts the listening goroutine on first sub
		// for the session.
		// CRC: crc-Server.md | Seq: seq-tmp-subscription.md | R897, R898, R2277, R2288, R2289, R2290, R2293, R2299
		L.SetField(tbl, "subscribe", L.NewFunction(func(L *lua.LState) int {
			sessionID := L.CheckString(1)
			filterTbl := L.CheckTable(2)
			sub, err := buildTagSubFromLua(filterTbl)
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			if srv.pubsub == nil {
				L.Push(lua.LNil)
				L.Push(lua.LString("pubsub unavailable"))
				return 2
			}
			// R2289: replace-by-(session, predicate). Drop any prior
			// sub on the same name for this session, then append the
			// new one.
			srv.pubsub.Cancel(sessionID, strings.ToLower(sub.Predicate.NameStr), "")
			srv.pubsub.Subscribe(sessionID, []*TagSub{sub})
			srv.ensureListenLoop(sessionID)
			return 0
		}))

		// mcp.onpublish(sessionID, callback) — register/replace the
		// per-session callback. One callback per session.
		// CRC: crc-Server.md | Seq: seq-tmp-subscription.md | R2291
		L.SetField(tbl, "onpublish", L.NewFunction(func(L *lua.LState) int {
			sessionID := L.CheckString(1)
			cb := L.CheckFunction(2)
			srv.listenMu.Lock()
			if srv.onpublishCBs == nil {
				srv.onpublishCBs = make(map[string]*lua.LFunction)
			}
			srv.onpublishCBs[sessionID] = cb
			srv.listenMu.Unlock()
			return 0
		}))

		// mcp.cancel(sessionID, tag) — drop the subscription on tag
		// for session. Empty tag drops all subs for the session and
		// stops the listening goroutine.
		// CRC: crc-Server.md | Seq: seq-tmp-subscription.md | R2292, R2300
		L.SetField(tbl, "cancel", L.NewFunction(func(L *lua.LState) int {
			sessionID := L.CheckString(1)
			tag := L.OptString(2, "")
			if srv.pubsub == nil {
				return 0
			}
			srv.pubsub.Cancel(sessionID, tag, "")
			srv.maybeStopListenLoop(sessionID)
			return 0
		}))

		return nil
	})
	if err != nil {
		log.Printf("ui: register lua functions failed: %v", err)
	}
}

// checkExtDisposition rejects anything but the two legal `@ext` dispositions,
// naming both in the error. Shared by the mcp.extAccept and mcp.extRemove
// bindings so the same rule reads the same way in both.
func checkExtDisposition(disposition string) error {
	if disposition != extDispositionExternal && disposition != extDispositionInternal {
		return fmt.Errorf("disposition must be %s or %s, got %q", extDispositionExternal, extDispositionInternal, disposition)
	}
	return nil
}

// buildTagSubFromLua decodes a Lua filter table into a TagSub.
// Field shape (R2289, R2442, R2462):
//   - `tag` (required string): sigil-form match query
//   - `kind` (optional string): "tag" (default) or "file-tag"
//   - `filterFiles` / `excludeFiles` (optional string arrays)
//
// CRC: crc-Server.md | R2289, R2442, R2462
func buildTagSubFromLua(t *lua.LTable) (*TagSub, error) {
	tagV := t.RawGetString("tag")
	tag, ok := tagV.(lua.LString)
	if !ok || string(tag) == "" {
		return nil, fmt.Errorf("subscribe: tag (string) required")
	}
	p, err := ParseMatchSyntax(string(tag))
	if err != nil {
		return nil, fmt.Errorf("subscribe: bad tag %q: %w", string(tag), err)
	}
	kind := TagSubChunk
	if v := t.RawGetString("kind"); v != lua.LNil {
		s, ok := v.(lua.LString)
		if !ok {
			return nil, fmt.Errorf("subscribe: kind must be a string")
		}
		switch string(s) {
		case "", "tag":
			kind = TagSubChunk
		case "file-tag":
			kind = TagSubFile
		default:
			return nil, fmt.Errorf("subscribe: unknown kind %q (want \"tag\" or \"file-tag\")", string(s))
		}
	}
	sub := &TagSub{Kind: kind, Predicate: p}
	if v := t.RawGetString("filterFiles"); v != lua.LNil {
		arr, ok := v.(*lua.LTable)
		if !ok {
			return nil, fmt.Errorf("subscribe: filterFiles must be an array")
		}
		sub.FilterFiles = luaArrayToStrings(arr)
	}
	if v := t.RawGetString("excludeFiles"); v != lua.LNil {
		arr, ok := v.(*lua.LTable)
		if !ok {
			return nil, fmt.Errorf("subscribe: excludeFiles must be an array")
		}
		sub.ExcludeFiles = luaArrayToStrings(arr)
	}
	return sub, nil
}

// luaArrayToStrings extracts the array part of a Lua table into a
// []string. Non-string entries are skipped.
func luaArrayToStrings(t *lua.LTable) []string {
	var out []string
	t.ForEach(func(k, v lua.LValue) {
		if _, ok := k.(lua.LNumber); !ok {
			return
		}
		if s, ok := v.(lua.LString); ok {
			out = append(out, string(s))
		}
	})
	return out
}

// buildEventArray builds a 1-indexed Lua array of event tables from
// the compressed []Event. Each event table mirrors the Go Event
// struct field-for-field with lowerCamelCase naming (R2266).
// Future Event fields can be added to the struct and surfaced here.
// CRC: crc-Server.md | R2297, R2298
func buildEventArray(L *lua.LState, events []Event) *lua.LTable {
	arr := L.NewTable()
	for i, e := range events {
		row := L.NewTable()
		L.SetField(row, "tag", lua.LString(e.Tag))
		L.SetField(row, "value", lua.LString(e.Value))
		L.SetField(row, "path", lua.LString(e.Path))
		L.SetField(row, "time", lua.LString(e.Time.Format(time.RFC3339Nano)))
		arr.RawSetInt(i+1, row)
	}
	return arr
}

// chunkSuggestionToLua converts a ChunkSuggestion into the Lua table
// shape shared by mcp.chunksForTag, mcp.chunksForTagDef, and
// mcp.topKChunksForTag (R2266 lowerCamelCase fields, R2267 IDs as
// numbers).
func chunkSuggestionToLua(L *lua.LState, s ChunkSuggestion) *lua.LTable {
	row := L.NewTable()
	L.SetField(row, "chunkID", lua.LNumber(s.ChunkID))
	L.SetField(row, "fileID", lua.LNumber(s.FileID))
	L.SetField(row, "path", lua.LString(s.Path))
	L.SetField(row, "score", lua.LNumber(s.Score))
	defs := L.NewTable()
	for i, d := range s.MotivatingDefs {
		dr := L.NewTable()
		L.SetField(dr, "fileID", lua.LNumber(d.FileID))
		L.SetField(dr, "path", lua.LString(d.Path))
		L.SetField(dr, "score", lua.LNumber(d.Score))
		defs.RawSetInt(i+1, dr)
	}
	L.SetField(row, "motivatingDefs", defs)
	return row
}

// tagSimilarityToLua converts a TagSimilarity into the Lua table
// shape shared by mcp.relatedTags and mcp.tagPairConflict (R2266,
// R2267).
func tagSimilarityToLua(L *lua.LState, s TagSimilarity) *lua.LTable {
	row := L.NewTable()
	L.SetField(row, "tag", lua.LString(s.Tag))
	L.SetField(row, "score", lua.LNumber(s.Score))
	L.SetField(row, "srcFileID", lua.LNumber(s.SrcFileID))
	L.SetField(row, "srcPath", lua.LString(s.SrcPath))
	L.SetField(row, "dstFileID", lua.LNumber(s.DstFileID))
	L.SetField(row, "dstPath", lua.LString(s.DstPath))
	return row
}

// getField extracts a string field from a Lua table value.
// Returns "" if the value is not a table or the field is nil.
func getField(v lua.LValue, field string) string {
	if tbl, ok := v.(*lua.LTable); ok {
		if fv := tbl.RawGetString(field); fv != lua.LNil {
			return fv.String()
		}
	}
	return ""
}

// jsonToLua converts a Go value (from json.Unmarshal) to a Lua value.
func jsonToLua(L *lua.LState, v any) lua.LValue {
	switch val := v.(type) {
	case map[string]any:
		tbl := L.NewTable()
		for k, v := range val {
			L.SetField(tbl, k, jsonToLua(L, v))
		}
		return tbl
	case []any:
		tbl := L.NewTable()
		for i, v := range val {
			tbl.RawSetInt(i+1, jsonToLua(L, v))
		}
		return tbl
	case string:
		return lua.LString(val)
	case float64:
		return lua.LNumber(val)
	case bool:
		return lua.LBool(val)
	case nil:
		return lua.LNil
	default:
		return lua.LString(fmt.Sprintf("%v", val))
	}
}

// applyTagUpdates sets each requested tag on tb, restamping @status-date whenever
// @status changes. It never writes @created, so a message's creation date is
// preserved across every later status or bookmark change — the write-once half of
// R3439. Pure (no I/O), so the preservation is testable without a server.
// CRC: crc-Server.md | R3439
func applyTagUpdates(tb *TagBlock, tags map[string]string, now time.Time) {
	for name, value := range tags {
		tb.Set(name, value)
		if name == "status" {
			tb.Set("status-date", now.Format("2006-01-02"))
		}
	}
}

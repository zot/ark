# Server
**Requirements:** R4, R61-70, R89-97, R100-102, R132-134, R152-156, R160, R164, R165, R170, R171, R175-177, R202, R204, R210-213, R229, R257, R261-272, R338, R339, R342-359, R387-391, R393-395, R410-412, R414-417, R420, R437-441, R541-546, R563-571, R620, R623, R641, R648, R657-662, R685-691, R735-737, R748-750, R758-764, R767-777, R789, R790, R799, R804, R805, R812, R813, R835-842, R845-848, R893-898, R914, R917, R919-921, R923, R927-932, R961-963, R975, R990-992, R994, R1014, R1015, R1069-1093, R1098, R1111, R1112, R1151-1199, R1216-1221, R1225-1234, R1243, R1292, R1295, R1402-1405, R1423, R1424, R1426-1432, R1469, R1485-1489, R1495, R1496, R1499, R1501, R1504-1506, R1509-1513, R1556-1564, R1703, R1739, R1740, R1761, R1783-1785, R1859, R1860, R1889, R1979-1982, R2065, R2073-2076, R2078-2080, R2085, R2086, R2089, R2091, R2117, R2129, R2258-2270, R2277, R2280, R2282, R2288-2294, R2296-2301, R2305, R2308, R2313, R2322-2325, R2355, R2356, R2358, R2360, R2361, R2363, R2364, R2379, R2386, R2389-2391, R2393, R2395-2402, R2404-2406, R2408, R2410-2415, R2421, R2426, R2432-2456, R2472, R2480, R2628-2630, R2660, R2661, R2687, R2688, R2694, R2695, R2700, R2701, R2713-2715, R2780, R2787, R2788, R2794, R2795, R2805, R2842, R2843, R2955, R2984-2989, R2998-3001, R3049, R3057, R3077, R3094, R3165, R3231, R3246-3250, R3257, R3259-3262, R3291, R3325, R3329, R3332, R3366, R3370, R3371, R3378, R3379, R3390, R3393, R3395, R3397, R3399, R3414, R3416-3418, R3433, R3434, R3436, R3439, R3441, R3515, R3524, R3572, R3574, R3579, R3580, R3587, R3590, R3595, R3605, R3606, R3613, R3614, R3619, R3625, R3654, R3655, R3661-3663, R3665-3668, R3670-3673, R3724, R3765, R3776-3779, R3781, R3789, R3791, R3808, R3811-3813, R3817, R3860, R3863-3868, R3870, R3872, R3873, R3875, R3893, R3894, R3899, R3917, R3918, R3923-3928, R3934-3941, R3949-3953, R3956, R3962, R3963, R3979-3981, R3990, R4001, R4020, R4024-4035, R4044, R4046, R4047, R4051, R4053

HTTP server on Unix domain socket. Highlander (one per database).
Keeps embedding model warm. Runs reconciliation on startup and
after config changes. Watches filesystem for changes.
Optionally starts the embedded ui-engine alongside.

## Knows
- db: *DB — ark database facade
- listener: net.Listener — Unix socket
- shuttingDown: atomic.Bool — set once by the graceful teardown before the listener closes, so the serve loop waits for the teardown instead of returning (R3778)
- pidPath: string — PID file location (`<ark-home>/ark.pid`, R3417)
- noScan: bool — skip startup reconciliation
- verbosity: int — verbose level (0–4), propagated to Logv and ui-engine
- uiRuntime: *flib.Runtime — embedded Frictionless runtime (nil if UI disabled/failed)
- watcher: *fsnotify.Watcher — filesystem watcher (nil if watching disabled)
- reconcileCh: removed — reconcile closures go through DB actor (R990)
- ignoredPaths: map[string]struct{} — negative cache of non-indexable paths, owned by the watch loop, cleared whenever it takes a new Config (R3868)
- watchConfig: *Config — the watch loop's own copy of the configuration, which every event classification reads (R3867); first taken from the actor by startWatching, then replaced from configHandoff (R3866)
- configHandoff: chan *Config, cap 1 — where the actor's installConfig leaves each new Config for the watch loop (R3866)
- uiPort: int — HTTP port the ui-engine is listening on (0 if not started)
- uiPortTaken: int — the port the UI wanted and could not have, set on a fallback (R3950) or a refusal (R3951), 0 otherwise; reported as `uiPortTaken` by GET /status (R3953)
- sessions: map[string]*Session — named sessions, autocreated on demand (mutex-protected)
- pubsub: *PubSub — subscription registry and notification delivery
- scheduler: *EventScheduler — time-based event queue
- librarian: *Librarian — local embedding work: tag and chunk embeddings, the related-tags lookup, recall
- embedding: bool — re-entrancy guard for the post-reconcile embed pass; checked and set on the DB actor so only one pass runs at a time (R3416)
- embedWait: embedDebounce — files stored since the last pass, awaiting a limited embed pass, with its quiet/max-wait timing; DB-actor state (R3579)
- embedHeld: set — a due set that found a pass running, embedded when it ends; DB-actor state (R3580)
- embedFullPending: bool — a full pass that found a pass running, run first when it ends; DB-actor state (R3580)
- recallWatcher: *RecallWatcher — ambient simple-recall subsystem; nil when `[recall].enabled` is false (R2687, R2688)

## Does
- File encodings (crc-FileEncoding.md): handleContentFetch and newContentRender serve decoded text, and the view hides the editor for a file that does not round-trip; /raw stays raw (R3661, R3663). handleSave writes through EncodeForFile, and handleSetTags, rescheduleTag and the Lua setTags read with ReadEditableText and write EncodeText in the file's encoding; the Lua readMessage reads with ReadText (R3662, R3663).
- ContentURLPath(path) / filePathFromURL: a file path's form in a content-route URL is its slash spelling behind one `/`, and the routes read the file path back by dropping the `/` before a drive (R3654). Every Go builder uses it: the markdown link and image rewrites, `@link` rendering, and rawURLFor (R3655). contentShellData.Path hands the content page its file path, which the page cannot read off its URL on Windows (R3654).
- ContentURL(ref) / fileRouteURL / fileRefPath: the one rule for a file's `/content` link (R3925). ref is an absolute path or a `file:` URL (no host or `localhost`, percent-decoded, a Windows URL's `/` before the drive dropped); the answer is the route plus ContentURLPath's form, percent-encoded, with a `file:` URL's fragment kept as is. Its callers: contentLinkRewriter, which rewrites `file:` link destinations to ContentURL and `file:` image sources to the `/raw` form, checking the scheme before the relative rewrite would claim it (R3926); the `mcp.contentURL` facade (R3927); and contentLinksOp.
- contentLinksOp (`POST /content-links`, UI port): decodes a JSON array of refs, maps each by ContentURL with a failed entry failing alone, then takes one DB-actor visit for the whole batch's indexed flags; answers `{url, indexed, path, error}` per entry, in order (R3928, R3941).
- mountDocsRoute: serves Frictionless's documentation route, `GET /api/resource/`, on the UI port through the handler `flib.RegisterAPI` mounts on the unix socket, via a private mux so no other `/api/*` route moves; the method-qualified pattern outranks ui-engine's POST-only `/api/` catch-all, which answered it with 405 (R3934).
- handleFileOpen (`POST /file/open`, UI port): opens an indexed file in the desktop's viewer through `openFile` (nil means OpenExternal, R3781; tests stub it), refusing a non-loopback request and an unindexed file with 403 (R3939). `isLoopbackRequest` is the shared test, also behind the content shell's `ShowOpen`, which shows the pages' open button only for a local request, an indexed file, and not an embedded preview (R3940).
- Status enrichment adds the scan backlog, read on the DB actor via scanBacklog (R3613).
- handleStatusCPU (POST /status/cpu {path, seconds}): profile the CPU for the duration and write it to path (R3614).
- Status enrichment adds the process's memoryStatus to StatusInfo (R3605).
- handleStatusHeap (POST /status/heap {path}): runtime.GC, then write the heap
  profile to path; answers {path} (R3606).
- Serve(dbPath, opts): bind socket (highlander lock), write PID file,
  open DB, ensure ~/.ark source. After Open, check for deferred config
  changes or unresolved E records — if found and !opts.Force, error out
  with diagnostic. If opts.Force, clear E records and accept current
  config. Apply fix-minimal and benign changes. Start watches, run
  Reconcile, start ui-engine (propagate opts.Verbosity to
  cfg.Logging.Verbosity), start HTTP server. Store opts.Verbosity for
  Logv calls. (R1556, R1557, R1558, R1559, R1560)
- setupLogging(dbPath): create logs dir, cap ark.log, route the default logger to stderr + ark.log (R210-R213), and hand the same file to `debug.SetCrashOutput` so a runtime fatal error or unrecovered panic is copied into ark.log too, not only stderr (R3860).
- startUIEngine / restartUIEngine: build `flib.Config` with `BuiltinApps` = AppActivation.BundledAppNames(), so ark's own apps outrank user apps on a viewdef-name collision (R3515). startUIEngine first runs `applink.Repair(dbPath, log.Printf)` (R4001), then reads `[ui]` from the config on the DB actor and passes `EffectivePort()` through chooseUIPort (R3947, R3949); a refusal logs the taken port and returns without a runtime, the API server running on (R3951).
- handleUIConflicts (`GET /ui/conflicts`): the running ui-engine's list (`flib.Runtime.ViewdefCollisions`), or AppActivation.ViewdefConflicts(dbPath) when the UI is not running; JSON array (R3524)
- Serve(dbPath, opts) — **rebuild mode** (`opts.Rebuild`): the same
  bind-socket / open-DB path, but the **background subsystems are not
  started** — no filesystem watcher, no embedded UI engine, no
  scheduler scans / chime-arming / check-gaps, no pubsub reaper, no
  recall-watcher Start, no startup reconcile. The coordination objects
  are still constructed so the handlers and indexer have non-nil
  references; only their background goroutines are skipped (the indexer
  already tolerates idle subsystems — its cold-start path). The mux is
  **read-only**: only the curated read handlers (status, search, files,
  stale, missing, unresolved, tags, config) are registered; any other
  path returns HTTP 503 "rebuild in progress". After serving starts,
  Serve runs the scan once on the actor (`Sync(db, db.Scan)`) so reads
  proxying in stay responsive (heavy writes off the actor) and
  race-free (reads ride the actor), then blocks on `db.WaitWritesIdle()`
  and shuts down — it does **not** block on a signal the way the
  interactive server does. This is how `ark rebuild` keeps `ark status`
  live despite bbolt's single-process file lock.
  (R2984, R2985, R2986, R2987, R2988, R2989; seq-rebuild-read-serve.md)
- Reconcile phase timing: the walk goroutine logs how long the one
  classification took off the actor, and the apply callback how long its turn
  held the actor (R4047).
- doReconcile(db) (on the DB actor): sources-check → unwatch stale →
  watch new sources → setIndexing, then kick the off-actor scan walk
  (startReconcileWalk). unwatchStaleDirs removes each WatchList directory
  IsWatchableDir rejects, one entry at a time, sparing the ark.toml watch;
  orphaned glob sources stay watched, being still sources (R3671).
  watchNewSources watches each concrete config source absent from the
  watcher's WatchList, so a source from add-source or an ark.toml edit is
  watched as a glob addition is, and a watched one is not re-walked (R3670).
  After the walk, the apply step calls watchWalkedDirs over ScanResults.Dirs,
  adding each walked directory the watcher lacks that IsWatchableDir still
  accepts, so watches fill in the whole scanned tree (R3672). A walk in flight coalesces —
  doReconcile marks reconcileWalkPending and returns without re-running
  sources-check/sweep or a second walk. (R3433, R3434)
- startReconcileWalk(db) (on the DB actor): capture the Config/Matcher snapshot,
  a private fts.Copy, and a cloned empty-file set, then launchReconcileWalk with a
  throwaway deferLinks Scanner as the off-actor walk, which then classifies once
  (StaleFiles on the same copy, R4046). Its apply step (on the actor) swaps the
  empty-set in, applyReconcileScan, applyReconcileStatuses, and finishReconcile;
  its relaunch re-triggers a reconcile requested during the walk. (R3433, R3434)
- finishReconcile(db) (on the DB actor): the reconcile tail after the walk — drain
  schedule items from synchronous config indexing, clear the indexing state once
  queued writes complete, and kick the off-slot embed pass. (R1014, R1058, R3433)
- Reconcile(): sources-check → scan → refresh. Idempotent. Runs in
  background goroutine. If already running, waits then runs again.
  Called by: startup, config mutation handlers, ark.toml fsnotify.
  On ark.toml reload: diff new config against I records, apply
  classified changes (deferred → E record + log, fix-minimal → apply,
  benign → update I records), then proceed with reconcile using the
  effective config. (R1561, R1562, R1563, R1564)
- watchLoop's ark.toml branch: after the reload and the scheduler's log
  rescan, prunes the watchdog tmp:// documents in one SyncVoid, so each
  document's read and rewrite is one DB-actor turn (R4044).
- StartWatching(dirs): add fsnotify watches for source directories
  and ark.toml. Recursive — walks subdirectories. Starts the
  throttled event loop goroutine.
- StopWatching(dirs): remove fsnotify watches for removed sources
- handleFileEvent(path): throttled on-notify — immediate index on
  first event, then throttle window. During window, accumulates
  specific changed/removed paths. Window expiry sends one closure
  to DB actor processing only those paths (R991). Max wait ceiling
  prevents starvation. Full reconcile on config change/startup (R992).
- handleWatchError(err): log every watcher error; an `ErrEventOverflow`
  also calls reconcile, since the events behind it are gone (R3625).
- isIgnored(path): check negative cache, then watchConfig.IsIndexable if miss.
  Non-indexable paths are cached. Directory events and ark.toml bypass.
- startWatching(): in one actor turn, subscribe configHandoff (db.configSink)
  and take the first watchConfig, then watch the sources against that copy and
  start the loop (R3866).
- takeConfig(cfg): the watch loop's receive arm: replace watchConfig and clear
  the negative cache (R3866, R3868).
- the ark.toml debounce arm and the schedule-suppress handler run
  ReloadConfig on the DB actor (Sync), and the arm reads the Config it
  installed from the Sync's result, never from the DB (R3865).
- watchDirRecursive(cfg, dir): walks against the Config it is given: the
  watch loop's copy from the loop, the actor's from watchNewSources (R3867).
- classifyEvent(path) (R3390): the watch loop's three-way disposition —
  **index** it as a file, hand it to the **link table**, or **ignore** it.
  The link arm exists because a directory symlink matches no *file* pattern,
  so an indexability filter alone drops the very event that repoints a
  tracked link and then caches the path as uninteresting for the life of
  the process; the single-hop tier is defined on that event (R3384), so the
  cheapest and most-used tier would verify against a premise nothing
  re-derives. A link path is therefore **never** added to the negative
  cache
  - the test is `lstat`-only by necessity: this runs on the watch-loop
    goroutine while the link table is DB-actor state (R3349), so a test
    needing the table could not be asked here. Not a plain regular file, or
    gone → hand to the link table
  - a link event skips the throttle. It carries no content, costs one
    `readlink` chain, and coalescing it with file writes would put it
    behind the write actor, which runs off the actor that owns the table
- clearIgnoredPaths(): reset the negative cache — done by takeConfig (R3868)
- EnsureArkSource(): ensure ~/.ark is a source — hardcoded, not in
  ark.toml, cannot be removed. Scoped with include patterns:
  `["ark.toml", "schedule/**", "apps/**", "storage/**"]`. (R961, R962)
- CheckScheduleConfig(): compare current [schedule] config with stored
  version in the index. On change: re-scan affected files, re-arm the
  in-memory priority queue (R2836). Includes filter/lifecycle changes. (R975)
- StartUIEngine(dbPath): configure ui-engine (Dir=dbPath), start in
  goroutine. On failure, log error and continue without UI.
- BindSocket(path): create Unix domain socket, fail if already bound
- WritePID(path): write PID file for emergency kill. PidFilePath is `<dbPath>/ark.pid` (R3417); LegacyPidFilePath is the old TMPDIR path stop falls back to once (R3418)
- CleanupStaleSocket(path): remove socket file if exists and no server
- HandleSearch, HandleAdd, HandleRemove, HandleScan, HandleRefresh,
  HandleStatus, HandleFiles, HandleStale,
  HandleConfig, HandleUnresolved, HandleResolve: HTTP route handlers,
  each delegates to DB methods, returns JSON.
  HandleStatus (statusOp): marks the bbolt counters Served, since the view
  shares the server's handle (R3817); binds an fts.Copy() view + snapshots the
  last-reconcile counts and tmp-file count in one trivial actor hop, then runs
  DB.Status() — and, when ?db=true, DB.StatusDB() — OFF the actor on that view
  (readStatusOffActor), so a cold-cache status never holds the actor for the
  file-record enumeration or the record-count scan. (R2480, R3436)
  The response carries the E-record warnings (R3395) — before, they were
  read from the index in whatever local open the CLI happened to make,
  so a proxied `ark status` printed none, and a condition serious enough
  to warrant a warning was invisible in exactly the state ark normally
  runs in.
- HandleStatusChunks: POST /status/chunks — decode the filter stack
  (`filterFiles` / `excludeFiles`), run `DB.ChunkStats(ff, ef, nil)` on
  the actor, return the `ChunkStatsResult`. The nil size function is the
  byte fast path (CRecord `ContentLen`); tokenizing needs the embedding
  model loaded for its vocabulary and stays a server-must-be-stopped
  command (R3394), so this endpoint has no tokenize mode and does not
  load a model. Exists because `--chunks` runs *after* the status block
  has already been proxied, and a second local open there cannot succeed
  while this server holds the lock (R3392, R3393).
  HandleSearch: validates the request through `validateSearchRequest`
  before dispatching, and answers **400** when it cannot honour it —
  never a 500 (R3399). Two things are decidable from the request alone:
  the mutually-exclusive output modes (R110), and whether every
  `regex`/`exceptRegex` pattern compiles. Checking the patterns here is
  what makes the status class honest; left to the FTS layer, a caller's
  malformed pattern surfaces from several frames down, where nothing can
  distinguish it from ark's own failure. `validateSearchRequest` is a
  pure function over the decoded request so the whole table is testable
  with no server, and it is the single door — a new decidable-at-the-door
  rule belongs in it rather than as another early return.
  HandleSearch: if `onlyIfTmp` is set and `HasTmp()` is false, return
  HTTP 204 (no content) — CLI proceeds with local search. If `noTmp`
  is set, apply `WithNoTmp()` search option. Accepts optional
  `chunk_filters` field — wires through BuildChunkFilters as
  chunk-level post-filters (R1783, R1784, R1785).
  HandleAdd: calls `DB.AddScan` directly, not inside SyncVoid, so the
  handler goroutine waits for the add and the DB actor stays free
  (R4020); answers 200 with `{"status":"ok"}`, or `{"status":"failed",
  "failed":[{path,error}]}` when files failed to index (the rest were
  indexed, so the request itself succeeded) (R4024); maps its `ErrFileOutsideSource` sentinel to HTTP 400 (client
  error — unknown how to chunk a file outside any source with no
  `--strategy`); other errors stay 500. (R2955)
  HandleScan: calls `DB.ScanOffActor` directly, not inside Sync, so the
  handler goroutine waits for the scan and the DB actor stays free (R4025,
  R4026); then drains the schedule items of a config file the scan indexed
  and hands them to processScheduleItems; answers 200 with `newFiles`,
  `newUnresolved`, and `failed:[{path,error}]` when any file failed (R4027).
  processScheduleItems ends with the same `ScanOffActor`, on its own
  goroutine, logging an error (R4028).
  HandleRefresh: `--force` dispatches inside SyncVoid as before (R3568); a
  plain refresh calls `DB.RefreshOffActor` on the handler goroutine (R4048,
  R4030), then drains the schedule items for processScheduleItems; answers
  200 with `{"status":"ok","queued":0}`, or `"status":"failed"` with
  `failed:[{path,error}]` (R4031).
- HandleTags: GET /tags — list all tags
- HandleTagCounts: POST /tags/counts — counts for specified tags
- HandleTagFiles: POST /tags/files — files for specified tags
- HandleTagChunk: POST /tags/chunk {path, range} — tag union at an
  address; empty range → DB.AllTagsForFilePath (file-wide), non-empty
  range → DB.AllTagsAtLocation (one chunk). Returns []TagValue. Backs
  the index-backed `ark tag chunk` / `ark tag get -all` forms. (R3086,
  R3087, R3089)
- configMutate(fn): the config routes' shared body. fn changes the *Config it
  is handed; configMutate runs it through DB.MutateConfig on the actor, saves
  and reconciles. The scheduler reads the vendor, so nothing re-points it (R4039).
- HandleConfigAddSource: POST /config/add-source
- HandleConfigRemoveSource: POST /config/remove-source
- Serve, after Open and the config diff, unless Rebuild: EmptiedSources; if any,
  resolveEmptied(db, emptied, opts.AskEmptied). For each source ask returns
  disable, remove or quit; disable/remove run MutateConfig + SaveConfig on the
  DB actor; quit, or a nil ask (no dialog), makes Serve close and return an
  error naming every source left, its file count, and the fix. (R3811, R3812, R3813)
- HandleConfigDisableSource / HandleConfigEnableSource: POST /config/disable-source and /config/enable-source, through configMutate (save, then reconcile, which sweeps or re-indexes). (R3808)
- HandleConfigAddInclude: POST /config/add-include
- HandleConfigAddExclude: POST /config/add-exclude
- HandleConfigRemovePattern: POST /config/remove-pattern
- HandleConfigShowWhy: POST /config/show-why
- HandleFetch: POST /fetch — return file content for indexed path
- HandleTmpAdd: POST /tmp/add — add tmp:// document (path, strategy, content)
- HandleTmpUpdate: POST /tmp/update — update existing tmp:// document
- HandleTmpRemove: POST /tmp/remove — remove tmp:// document
- HandleTmpList: GET /tmp/list — list all tmp:// paths
- HandleSourcesCheck: POST /config/sources-check — run glob reconciliation
- HandleExtSet / HandleExtAdd / HandleExtRemove: POST /ext/set,
  /ext/add, /ext/remove — decode `{target, tag, value}` and run
  `DB.SetExtTag` / `DB.AddExtTag` / `DB.RemoveExtTag` inside the DB
  actor via `extMutate` (SyncVoid); the mirror-file write happens on
  the actor goroutine (temp+rename, not `enqueueWrite`). Backs the
  `ark ext` CLI's server-proxy path. 200 on success, 400 with error
  text otherwise. (R3049)
- HandleExtCandidate / HandleExtAccept / HandleExtReject: POST
  /ext/candidate, /ext/accept, /ext/reject — decode the request
  (`{target, tag, value, insight, disposition}` for candidate; `{target, tag, value}`
  for accept/reject) and run `DB.CandidateExtTag` / `AcceptExtTag` /
  `RejectExtTag` inside the DB actor via `extMutate` (SyncVoid), the same
  temp+rename-on-actor path as the set/add/remove handlers. 200 on
  success, 400 with error text otherwise. (R3057)
- HandleExtAmend: POST /ext/amend — decode `{tvid, tag, value, target,
  insight, disposition, replace}` and run `DB.AmendExtCandidate` inside the
  DB actor via `extMutate` (SyncVoid), the same temp+rename-on-actor path.
  Every field but `tvid` and `tag` is optional, and **absent must stay
  distinguishable from empty** — the request struct uses pointer fields so
  a JSON key the CLI never sent decodes to nil and carries the old line's
  value forward (`ExtAmendOpts`, crc-DB.md). 200 on success, 400 with error
  text otherwise. (R3257)
- HandleExtPending: GET /ext/pending — read the pending ledger via
  `Store.PendingCandidates`, taking repeatable `chunk` and a `limit` query
  parameter, and return the ranked `[]CandidateRow` as JSON. The one `/ext`
  handler that is a **read**, so it takes the off-actor read discipline (a
  read view bound at the top of the handler) rather than `SyncVoid`.
  (R3259)
- HandleSubscribers: GET /subscribers — return the count for a
  `(tag, value)` query by calling `PubSub.SubscriberCount` (R2805).
- HandleMonitorControl: POST /monitor/control — append one
  `kind: "pause"` or `"resume"` record to
  `~/.ark/monitoring/<class>.jsonl` via the write actor (R2787,
  R2788). The handler enforces the state-already-set guard before
  the append.
- HandleLuhmannRecord: POST /luhmann/record — append one supervisor
  record (`spawn` / `exit` / `crash`) to
  `~/.ark/monitoring/luhmann.jsonl` via the write actor (R2794,
  R2795). The handler computes `crashes` by tailing the log if the
  caller doesn't override.
- During `Serve()` startup (before `Reconcile`), call
  `scheduler.EnsureChimesFile()` so `~/.ark/chimes.md` exists when
  `ScanScheduleLogs` runs (R2780).
- RegisterLuaFunctions(): called after flib.Start(). Uses
  flib.WithLua (passive path) to register Go functions on the
  Lua mcp table:
  - mcp.search_grouped(query, opts) — calls Searcher.SearchGrouped,
    returns results as nested Lua tables. Registered as plain function
    (dot syntax, not colon — no self parameter). opts supports mode
    (combined/contains/about/regex), k, filter_files, exclude_files,
    filter_file_tags, exclude_file_tags, filter, except. Array-valued
    fields accept Lua string or table via luaStringSlice helper.
  - mcp:open(path) — open indexed file with system viewer
    through OpenExternal (crc-Opener). Returns immediately.
    Error if not indexed.
  - mcp:indexing() — returns Lua array of source dirs currently
    being indexed. Empty table when idle.
  - mcp:chatSessions(opts) — returns a Lua array of chat sessions
    (label, path, modified, turns), newest first, honoring the same
    `source` / `for` / `limit` narrowing as `ark chats list`
    (R3284–R3287, R3291).
  - mcp:chatTranscript(path, opts) — returns the rendered markdown
    transcript for one session. Calls the **same** renderer
    `ark chats` uses, so CLI and UI output cannot drift (R3291) —
    the drift being the whole reason this is a binding rather than a
    reimplementation in Lua.
  - mcp:inbox(show_all) — returns Lua table of InboxEntry records
    from the tag index. Calls DB.Inbox(). Each entry includes requestId,
    kind, responseHandled, requestHandled, and statusDate fields
    alongside status, to, from, summary, path.
  - mcp:sort(table, property, isDate, descending) — sort a Lua array
    of tables in place by a named field. Case-insensitive string
    comparison; nil/missing values sort to end. Returns the table.
  - mcp:parseJson(str) — parse JSON string into Lua table.
    Uses jsonToLua recursive converter.
  - mcp:readJsonFile(path) — read file, parse JSON into Lua table.
  - mcp.tmp_add(path, content, strategy) — add tmp:// document
  - mcp.tmp_update(path, content, strategy) — update tmp:// document
  - mcp.tmp_remove(path) — remove tmp:// document
  - mcp.tmp_list() — list all tmp:// paths
  - mcp.tmp_get(path) — thin wrapper over `DB.TmpContent`.
    Returns the stored content of an existing tmp:// document as
    a Lua string on success, or `(nil, errstring)` on failure
    (missing `tmp://` prefix, document absent from the overlay,
    Sync error). Read-only; no overlay mutation. Used by the
    curation workshop's Find-Connections-as-service flow to read
    a result document's body on terminal-status transitions.
    (R2406)
  - mcp.setTags(path, tags) — bulk tag write. Reads file, parses
    tag block, sets each key/value pair, auto-sets status-date when
    setting status, writes file back. Dot syntax, no self.
  - mcp.readMessage(path) — read message file. Returns Lua table
    with tags (name/value pairs from tag block only) and html (body
    rendered via goldmark). Dot syntax, no self.
  - mcp:scheduled(startDate, endDate) — query scheduled items
    overlapping the date range (via QueryRange). Returns Lua array of
    tables with date, endDate, tag, summary, path, recurring, allDay.
    (R893 — function presence unverified, see IMPL-COVERAGE item 4)
  - mcp:reschedule(path, tag, newDate, newEndDate) — rewrite date
    in tag value, preserve trailing text, re-index. (R894)
  - mcp:tagComplete(prefix) — tag name/value completions from
    the index (D records + tag values). (R895)
  - mcp:fileStatus(path) — indexed? tags? schedule info? (R896)
  - mcp:subscribe(opts, callback) — UI-side tag-change subscription.
    opts: tag, value (RE2), filterFiles, exceptFiles. Callback fires
    on matching events. (R897, R898)
  - mcp:listSource(sourcePath, prototype) — list one directory level
    within a configured source. Returns Lua array of entry tables
    with name, relPath, fullPath, isDir, state, whyPatterns,
    whySources, whyConflict, hasIgnoreFile. Classification
    uses Config.ShowWhy logic in-process. If prototype is non-nil, all entries
    go through session:create for mutation tracking. Checks once
    for `new` in prototype chain: if present, calls
    prototype:new(table) instead (session:create + init). Entries
    sorted dirs-first then alphabetically.
  - mcp.suggestTagNames(chunkID, k) — thin wrapper over
    Librarian.SuggestTagNames. Returns Lua array of suggestion tables
    {tag, score, motivatingFiles=[{fileID, path, score}, ...]}.
    Empty result → empty table; error → (nil, errstring). Read-only,
    Sync read txn. (R2258, R2266-R2270)
  - mcp.chunksForTag(tag, k) — thin wrapper over
    Librarian.ChunksForTag. Returns Lua array of suggestion tables
    {chunkID, fileID, path, score, motivatingDefs=[{fileID, path,
    score}, ...]} ranked by max-aggregate score across the tag's
    defs. Same shape as mcp.topKChunksForTag — swappable. Read-only.
    (R2259, R2266-R2270)
  - mcp.chunksForTagDef(tag, fileID, k) — thin wrapper over
    Librarian.ChunksForTagDef. Same shape as mcp.chunksForTag;
    motivatingDefs has length 1 (the requested definition file).
    Read-only. (R2260, R2266-R2270)
  - mcp.topKChunksForTag(tag, k) — thin wrapper over
    Librarian.TopKChunksForTag. HC-cached read with the alibi-stamp
    staleness filter (R2218, R2219). Same shape as mcp.chunksForTag.
    Read-only. (R2261, R2266-R2270)
  - mcp.relatedTags(tag, k) — thin wrapper over Librarian.RelatedTags.
    Returns Lua array of {tag, score, srcFileID, srcPath, dstFileID,
    dstPath} ranked by ED↔ED cosine. Read-only. (R2262, R2266-R2270)
  - mcp.tagPairConflict(tagA, tagB) — thin wrapper over
    Librarian.TagPairConflict. Returns a single Lua table
    {tag="", score, srcFileID, srcPath, dstFileID, dstPath} (tag empty
    because both tag names are inputs; src/dst identify the
    best-matching definition file from each side). Read-only.
    (R2263, R2266-R2270)
  - mcp.tagDrift(tag) — thin wrapper over Librarian.TagDrift. Returns
    Lua array of {fileIDA, pathA, fileIDB, pathB, score} (fileIDA <
    fileIDB by convention) sorted by score descending. Read-only.
    (R2264, R2266-R2270)
  - mcp.sweepHotCorrelations() — thin wrapper that triggers the
    corpus-wide sweep through enqueueWrite, identical to HTTP POST
    /sweep/correlations. Returns HCSweepResult table {startedAt
    (RFC3339), completedAt (RFC3339), durationMs, changedEDs,
    changedECs, tagsRebuilt, tagsTouched, orphanTotal, fromScratch}.
    Returns {status = "embedding-unavailable"} when the embedding
    model is missing, matching the HTTP path's degraded reply. The
    one writer in this bridge set. (R2265, R2270)
  - mcp.sweepHotCorrelationsAsync() — fire-and-forget variant.
    Enqueues the same corpus-wide sweep through enqueueWrite but
    does not wait for the result; returns nothing. The Lua VM is
    released immediately. Callers observe progress and terminal
    state via the existing `tmp://sweep/hot-correlations.md`
    document (subscribe to `@sweep-status` through `mcp.subscribe`
    before invoking). Multiple async calls queue serially through
    the write actor; UI callers debounce if rapid clicks become a
    problem. (R2408, R2410)
  - mcp.subscribe(sessionID string, filter table) — register a
    subscription for the named session. Filter table mirrors
    `TagSub` with lowerCamelCase fields: `tag` (required),
    `valueRE` (regex string, optional), `filterFiles` (string array,
    optional), `excludeFiles` (string array, optional). Replace-by-
    (session, tag): the wrapper calls `PubSub.Cancel(session, tag, "")`
    followed by `PubSub.Subscribe(session, [newSub])`. First
    `mcp.subscribe` call for a session starts the listening
    goroutine. (R2288, R2289, R2290, R2299)
  - mcp.onpublish(sessionID string, callback function) — register
    (or replace) the per-session callback. One callback per session.
    Stored in `onpublishCallbacks[sessionID]`; the listening goroutine
    pulls it on every batch dispatch. (R2291)
  - mcp.cancel(sessionID string, tag string) — drop the sub on `tag`
    for `sessionID`; empty tag drops all subs for the session. When
    the session's subscription count hits zero, the listening goroutine
    stops and PubSub state for the session is cleaned up via the
    existing `Cancel` empty-tag path. (R2292, R2300)
  - All three subscription bridges take sessionID as the first
    argument explicitly, mirroring Go's PubSub APIs. Cross-session
    admin use (e.g. the Ark monitor watching `"otherapp"`) works
    via the same surface. (R2293)
  - mcp.definedTags() — read-only Lua bridge returning an array of
    {tag, description} tables drawn from the same store as POST
    /tags/defs. Sorted by tag ascending; duplicate tag names are
    deduplicated keeping the first non-empty description seen.
    Empty result is an empty Lua table; errors follow
    (nil, errstring). Replaces the curation view's text-parse of
    `io.popen("ark tag defs")`. (R2364)
  - mcp.extractTagValues(text, strategy) — `ExtractTagValues` over text with
    the given strategy's mention rules (default markdown); an empty array when
    that strategy's chunker is tagless (R2426, R3863).
  - mcp.chunkInfo(chunkID) — thin wrapper over `DB.ChunkInfo`.
    Returns a Lua table `{chunkID, fileID, path, range, byteStart,
    byteEnd, writable, commentSyntax, strategy}` (strategy: R3864) with the workshop's
    per-chunk metadata bundle. `writable` is `false` for chunkers
    reporting `IsWritable() == false` or paths under
    `~/.claude/projects/**`. `commentSyntax` is the line-comment
    delimiter (`""` for markdown / raw text). Sync read; errors
    follow `(nil, errstring)`; unknown chunk → `(nil, "chunk not
    found")`. (R2386, R2389)
  - mcp.chunkText(chunkID) — thin wrapper over
    `DB.ChunkTextByID`. Returns the chunk's text bytes as a Lua
    string on success or `(nil, errstring)` on failure (unknown
    chunkID, unresolvable range, Sync error). Used by the
    workshop's `<ark-markdown-editor>` per-card embed and by the
    `> current tags` reflection (combined with `mcp.parseTagBlock`
    below). Sync read; UTF-8 preserved verbatim. (R2402)
  - mcp.parseTagBlock(text) — wraps the existing `ParseTagBlock`
    helper. Returns a Lua table `{tags = [{name, value}, ...],
    body}` parsed from the leading `@name: value` block of
    `text`. A chunk with no tag block returns
    `{tags = {}, body = text}`. Pure function: no DB lookup, no
    Sync; only a non-string argument raises a Lua type error.
    (R2404, R2405)
  - mcp.replaceRegion(path, byteStart, byteEnd, newText) — thin
    wrapper over `DB.ReplaceRegion`. Atomic byte-range write
    through the DB write actor; reindex fires in the same
    transaction. Rejects tmp:// paths and out-of-bounds ranges
    with `(false, errstring)`; success returns `(true, nil)`.
    The fundamental file-region write primitive — chunk-text edits
    in the workshop call this with the chunk's byteStart/byteEnd
    from `mcp.chunkInfo`. (R2390, R2391)
  - mcp.setExtTag(targetSpec, tag, value) — thin wrapper over
    `DB.SetExtTag`. Authors an `@ext` routing into the mirror tree
    at `~/.ark/external/<source-slug>/<target-path>.md`. Returns
    `(true, nil)` on success or `(false, errstring)` (source root
    not found, write denied, malformed targetSpec). Routes through
    the write actor; the watcher / indexer reindex the mirror
    file so the ext map updates. (R2393, R2395)
  - mcp.removeExtTag(targetSpec, tag) — thin wrapper over
    `DB.RemoveExtTag(targetSpec, tag, "")` (empty value → remove
    every (TARGET, tag) routing in the mirror file). Silent no-op
    when the file or matching line is missing. (R2396)
  - mcp.extAccept(targetSpec, tag, value, opts) — the workshop's
    one-shot fire: `DB.CandidateExtTag` then `DB.AcceptExtTag`
    composed inside a **single Sync closure** on the DB actor, so
    nothing interleaves and the ledger trail matches the CLI pair.
    `opts` (optional table): `disposition` (default external),
    `replace`, `insight`. Returns `{disposition = <applied>}` —
    the disposition the accept actually landed after capability
    degrade — or `(nil, errstring)`. Target resolution is
    server-side at fire time (no client byte ranges).
    (R3247, R3248, R3250)
  - mcp.extRemove(targetSpec, tag, opts) — disposition-dispatched
    remove: external (default) → `DB.RemoveExtTag(target, tag, "")`;
    internal → `DB.RemoveInternalTag(target, tag)`, which never
    degrades (errors when it cannot apply). Returns
    `{disposition = <applied>}` or `(nil, errstring)`.
    (R3248, R3249, R3250)
  - mcp.extReject(targetSpec, tag, value) — `DB.RejectExtTag` on the
    DB actor (`SyncVoid`). `value` optional; empty rejects every
    value of the tag on that TARGET. Returns `true` or
    `(nil, errstring)`. The third judgment gesture — without it
    `extAccept`/`extRemove` make a console that can only say yes.
    (R3260)
  - mcp.extAmend(sourceTvid, tag, value, opts) — `DB.AmendExtCandidate`
    on the DB actor (`SyncVoid`). `opts` (optional table): `target`,
    `insight`, `disposition`, `replace`. A **key absent from the table**
    becomes a nil `ExtAmendOpts` field, i.e. carry the old line's value
    forward — Lua's absent-vs-false distinction maps onto the pointer
    fields directly, so the binding reads each key with a presence check
    rather than a defaulted `Opt*`. Returns `true` or `(nil, errstring)`.
    (R3261)
  - mcp.extPending(opts) — `Store.PendingCandidates` behind
    `{chunk, limit}` (both optional). Returns a Lua array of row tables
    carrying the `CandidateRow` fields with `chunks` as a nested array,
    already ranked (R3253), or `(nil, errstring)`. The only `mcp.ext*`
    binding taking a chunkid rather than a TARGET spec, and only because
    it reads: the mutating bindings resolve TARGETs server-side at fire
    time so they cannot race a reindex into a stale identity (R3250).
    (R3262)
  - mcp.suggestExtLocator(chunkID) — thin wrapper over
    `DB.SuggestExtLocator`. Returns a Lua table `{base, baseValue,
    locator, locatorKind, locatorText, withinFileDupCount,
    crossFileScope = {chunks, files}}` for the workshop's
    `@ext` authoring widget. Runs the three-layer locator
    algorithm (line-prefix → rare-trigram → absolute). Layer 3
    (`absolute`) is unavailable when the chunk's range string
    starts with `"` or `/` (non-conforming per the soft chunker
    contract); the algorithm falls back to the best non-`absolute`
    result, or `locatorKind = "bare"` if no layer produced
    anything. Cross-file scope is computed by running the
    actual resolver path. (R2397, R2398, R2399, R2400, R2401)
  - POST /chunks/anchor {path, range} → {target}: resolve the location
    to a chunkID and return `DB.SuggestAnchor`'s opinionated `@ext` TARGET
    string, on the DB actor — the CLI counterpart to mcp.suggestExtLocator,
    backing `ark chunks -anchor` when the server holds the index. (R3077)
  - sys.curation.dismiss(chunkID) — Go-registered mutator on the
    `sys` global. Removes the matching pinned entry (silent no-op
    if absent) and refreshes the Lua mirror in the same tick.
    Lua-executor-only. (R2360)
  - sys.curation.sweepOlder() — Go-registered mutator on the `sys`
    global. Drops every pin except the topmost (silent no-op for
    ≤1 pin) and refreshes the Lua mirror in the same tick.
    Lua-executor-only. (R2361)
  - mcp.findConnections(chunkIDs table, opts table) — fire-and-forget
    bridge that enqueues a Find Connections request via
    `Librarian.FindConnections` and returns the request ID string
    immediately. chunkIDs is a 1-indexed Lua array of numbers
    (Lua numbers → Go uint64). opts is an optional table:
    `timeoutSeconds` (number, default 60, clamped to [5, 300] in
    the orchestrator). Returns `(nil, "agent unavailable")` when
    `Librarian.ConnectionsAvailable()` reports false; returns
    `(nil, "chunkIDs empty")` when the array is empty. Unknown
    chunk IDs are not checked at enqueue time — they surface
    later via the sidecar's `--fetch` failure. Sub-millisecond,
    never blocks the Lua VM. Field/error conventions follow R2266.
    (R2313, R2322, R2323, R2324, R2325)
  - sys.recall(inputs table, opts table) — Go-registered Lua bridge
    function that canonicalizes inputs and retrieves the top-K chunks
    relevant to the inputs via `Librarian.Recall`. (R2628). `opts.discussed`
    is accepted as a Lua array of `{tag=..., value=...}` tables and
    mapped to `RecallOpts.Discussed`; an empty/missing array disables
    the discussed filter. `opts.session` is accepted as a string and
    forwarded so the substrate loads the session's RD records. (R2660)
  - sys.luhmannLaunch(bootstrap?, model?) — Go-registered Lua bridge that
    starts a managed-pty launch and returns immediately: `(true, nil)`
    when the host accepted it, `(nil, errstring)` when a session is
    already hosted or launching, or no host exists. **Asynchronous by
    necessity** — `PtyHost.Launch` waits out the seat claim, and
    holding a UI session's Lua executor for that long would freeze the
    interface the launch serves. So the acceptance is the return value
    and the *outcome* is not: it arrives as the launch's own
    publication (R3326), which is also why a CLI launch reaches the
    same UI. Never starts a session on its own — the caller is the
    app's confirm dialog, so R3114 is untouched. Runs the launch on a
    **bare goroutine, deliberately** — it guards no state of its own
    (everything mutable is already behind the PtyHost actor), so there
    is no lock for an actor to replace, and neither existing actor
    could host a 150s protocol without stalling every DB write or
    every attach for its duration. It does carry its own recover +
    `ReleaseReservation`, since leaving the request goroutine also
    left the HTTP server's panic containment. (R3325) The optional
    second argument is the **model** for this launch (R3332) — the same
    parameter the CLI `--model` flag sets, resolved by the three-level
    chain in R3329. It exists now so a later model chooser in the
    Luhmann view is a Lua-and-viewdefs change with no Go work: the
    binding is the only door a view has, and a door added afterwards
    would mean a second Go pass for a dropdown.
  - sys.luhmannStatus() — returns `hosted, sessionID` from
    `PtyHost.Status()`, or `false, ""` with no pty host. A cheap actor
    read, so the app's Luhmann control binds a method that calls it and
    the per-cycle re-read keeps it current with no polling. (R3923)
  - sys.luhmannStop() — `(nil, errstring)` with no pty host or nothing
    hosted, else starts `PtyHost.StopAsync()` and returns `true` at once,
    so the UI's Lua executor never sits through the graceful teardown.
    (R3924)
  - handleLuhmannLaunch — reads `bootstrap` and `model` from the POST
    body and passes both to the host (R3329). The CLI sends `model`
    only when `--model` was given, so an absent field and an empty
    string mean the same thing: fall back to config.
  - sys.discussed table — exposes four methods that mirror the CLI verbs:
    `add(session, tags...)`, `list(session, opts)`, `clear(session)`,
    `prune(opts)`. Each delegates to `Store.AddDiscussed` /
    `ListDiscussed` / `ClearDiscussed` / `PruneDiscussed` through the
    write actor for mutations; reads run on a View txn. (R2661)
- listenLoops: map[string]chan struct{} — per-session stop signal for
  the listening goroutine that drains PubSub.Listen. Created on first
  mcp.subscribe for a session (R2299); closed when subscription count
  hits zero (R2300) or on server shutdown (R2301).
- onpublishCallbacks: map[string]*lua.LFunction — per-session Lua
  callback registered via mcp.onpublish. Looked up by the listening
  goroutine for each event batch. (R2291)
- runListenLoop(sessionID): goroutine body — repeatedly call
  `pubsub.Listen(sessionID, timeout)`, compress the returned batch via
  `pubsub.CompressBatch`, call `srv.uiRuntime.WithLuaUpdate(...)` once per
  batch (the active path: change detection runs after the callback, so
  its Lua changes reach a connected browser at once; never the passive
  `WithLua`, under which they waited for the browser's next message) with a 1-indexed Lua array of event tables built from the
  surviving Go Events. The callback signature is one argument: the
  array of event tables, each table mirroring the Go `Event` struct
  with lowerCamelCase fields. Future Event fields surface automatically
  because the table is built from the struct's field set. (R2294,
  R2295, R2296, R2297, R2298, R3990)
- Listening-goroutine backpressure: if `WithLuaUpdate` queues (Lua VM busy),
  events accumulate in the per-session pubsub channel; overflow
  increments `sub.Drops` per existing logic. No new flow control.
  (R2302)
- HTTP tmp:// handlers (`handleTmpAdd`, `handleTmpUpdate`,
  `handleTmpAppend`) stop calling `srv.pubsub.PublishAndWatch` manually.
  Publishing now happens inside `db.AddTmpFile` / `db.UpdateTmpFile` /
  `db.AppendTmpFile` (R2281); the handlers just commit the actor write
  and return. (R2282)
- currentlyIndexing(): returns []string of source dirs with active
  scan or refresh in progress. Read by HandleIndexing and the
  mcp:indexing() Lua function.
- ReloadUIEngine(): stop current ui-engine, then ask for the port it
  had (uiPort) through chooseUIPort with `[ui] port_fallback` (R3952):
  a taken port falls back to a random one, logged, or with fallback off
  the reload returns an error and the UI stays down. Re-registers Lua
  functions after restart.
- hiddenCommand / hiddenCommandContext (proc.go): build every subprocess the library starts, so it opens no console window on Windows (`CREATE_NO_WINDOW`, proc_windows.go) and is plain `exec.Command` elsewhere (proc_other.go) (R3979, R3981). The single door, kept single by a source-scan test (R3980): the GPU probes, `_check-index`, `claude auth status`/`login`, the update bridge, the opener and show-in-folder all go through it. The ConPTY child is not an exec subprocess and is untouched.
- chooseUIPort(want, fallback) → uiPortChoice{port, taken, refused}
  (ui_port.go): for a nonzero port, listen on `127.0.0.1:want` and close
  at once; free → want; taken → 0 with `taken` set when fallback is on
  (R3950), `refused` when it is off (R3951). Port 0 needs no check
  (R3949). Pure apart from the listen, so a held listener tests every
  branch.
- UIStatus(): returns struct with running bool, port int, browser
  count int, indexing state. Browser count queried from ui-engine
  server connection state.
- HandleUIStatus: enriches GET /status with UI fields (port, browsers,
  indexing) when ui-engine is running.
- SetupLogging(dbPath): create ~/.ark/logs/ dir, open log file, truncate if >10MB (keep last 1MB), set log.SetOutput to MultiWriter(stderr, file)
- GetOrCreateSession(name): look up session by name, create if not
  found. Session receives DB reference and TTL from config. Mutex
  protects the map; session actor runs in its own goroutine.
- HandleScheduleSearch: POST /schedule/search — query via EventScheduler.QueryRange (specs + schedule logs), return events with ack status (R914-R920). Stamps each event's suppression through `EventScheduler.MarkSuppressed` before writing the response (R3397), so the CLI renders `[suppressed]` from the event alone. The side that computed the events is the side that read the config: asking the server for events and then opening the index to look suppression up is what made the command unusable (R3392).
- HandleScheduleChange: POST /schedule/change — rewrite date in
  tag, re-index. Detects `tmp://` prefix: tmp:// paths read via the
  in-memory tmp:: overlay and write via `db.UpdateTmpFile` (the
  centralized tmp:// publish path, R2281); disk paths use the
  existing `os.ReadFile`/`os.WriteFile` flow. Both routes publish
  the tag-value-change notification through pubsub so
  EnsureUpcoming re-arms the chunk via its normal indexer path.
  (R921, R922, R923, R925, R2842, R2843)
- CheckScheduleConfig(): on startup and config reload, compare current
  [schedule] vs stored in the index. If different, re-scan affected tags
  and re-arm the in-memory priority queue (R2836). Store new config after. (R927-R932)
- HandleSubscribe: POST /subscribe — add or cancel subscriptions, delegates to PubSub
- HandleListen: GET /listen — long-poll for notifications, delegates to PubSub.Listen + FormatMarkdown
- StartPubSub(): create PubSub, start reaper ticker (1 minute)
- StartScheduler(): create EventScheduler, call ScanDayBuckets to
  read upcoming events from the index, crank forward any expired recurring
  events, add quarter chime, fire overdue events, set timer to head.
  (R874, R875, R876)
- HandleSearchGrouped: POST /search/grouped — grouped search with
  content + contentType + preview in each chunk. Accepts query, mode,
  k, session, filter/exclude options. Delegates to SearchGrouped.
  Also accepts optional `primary_tag_query` (sigil form) and
  `primary_file_tag` (bool) — when present, the shared TagMatcher
  parses the predicate and `resolvePrimaryTagChunks` produces the
  chunkID set straight from V/F records, bypassing FTS. With a text
  primary, the same chunkID set overlays as a WithChunkFilter.
  (R1069-R1075, R2442, R2453)
- The tag primary passes `routedPrimaryChunks` (crc-Searcher.md) to
  SearchTagChunks/GroupTagChunks as `routed` (R3587).
- buildSearchOpts carries `System` from the search request (`-system`) (R3590).
- handleSubscribe sets `TagSub.InheritNoise` for a sub with no file filters
  instead of copying search_exclude into its ExcludeFiles (R941, R3595).
  Startup and every config reload call `pubsub.SetExcludes(cfg.SystemExcludes(),
  cfg.SearchExcludes())` (R3595).
- HandleTagComplete: POST /tags/complete — tag name completion from
  D records. Accepts prefix, returns {name, description} array.
  Empty prefix returns all tags from T records with D descriptions.
  Deduplicates by tag name. (R1076-R1080)
- HandleTagValues: POST /tags/values — tag value completion. Accepts
  tag + prefix, returns {value, count} array. Delegates to
  Store.QueryTagValues for O(1) index lookup. (R1081-R1085, R1111)
- HandleSave: POST /save — write file + re-index. Refuses (403) a
  path that is not an indexed file (IsIndexed), logging each refusal
  with path and reason. Writes content, then calls DB.ReindexSaved on
  the handler goroutine, so the re-index never holds the DB actor and
  coalesces with the watcher's scan of the same write; answers 200,
  with `{"indexWarning": "the file was saved, but the index still has
  its old content: CAUSE"}` when the re-index failed. (R1086, R1087,
  R3668, R4032-R4034)
- HandleSetTags: POST /set-tags — atomic tag block update via HTTP.
  Same logic as Lua mcp.setTags: read file, parse tag block, set
  tags, auto-set status-date, write back. (R1090-R1093)
- HandleCuratePin: POST /curation/pin — pin a chunk from a
  web-component context that can't reach Lua directly (chunk-row
  buttons in `<ark-search>`, content-view iframes). Accepts JSON
  `{chunkID, fileID, path}`; chunkID required. Enters the Lua
  executor via `srv.uiRuntime.WithLua` and calls `Curation.pin`,
  so the Go mutation and Lua mirror refresh share a single tick.
  503 when the Lua runtime is not wired; 400 on missing chunkID
  or malformed JSON. (R2363)
- HandleCurateDismiss: POST /curation/dismiss — mirror of
  HandleCuratePin for the toggle path. Accepts JSON `{chunkID}`;
  enters the Lua executor and calls `Curation.dismiss`. Silent
  no-op when the chunkID is not pinned (200 OK regardless,
  matching the Lua semantic). 400 / 503 follow the same shape
  as `/curation/pin`. (R2411, R2412)
- HandleCuratePinned: GET /curation/pinned — read-only snapshot
  of the pinned chunkID list for web-component consumers.
  Returns `{chunkIDs: [uint64, ...]}` in newest-first order
  (same as the in-memory slice). Reads through
  `Curation.pinnedSnapshot()`; no Lua-executor entry needed.
  503 when the curation store is not wired. Used by the
  content-view pin buttons to seed pinned-state on load.
  (R2413, R2414)
- HandleShowInFolder: POST /file/show — open native file manager with
  file selected. Linux: gdbus FileManager1.ShowItems. macOS: open -R.
  Windows: explorer /select. Validates path in source. (R1216-R1221)
- RegisterContentRoutes(): called after flib.Start() succeeds.
  Registers three GET routes on the UI server via UIHandleFunc:
  - GET /fetch/PATH — JSON content retrieval ({path, content, contentType}).
    contentType from strategy mapping. (R1157-R1159)
  - GET /content/PATH — rich HTML presentation. Markdown: server-side
    goldmark rendering with link/image rewriting, plus a pencil/eye
    toggle button that lazy-loads ink-mde editor on demand via the
    ark-markdown-editor.js bundle. The pencil is drawn only where
    HandleSave would accept the file: newContentRender hides it for a
    file IsIndexed rejects, as well as for a non-writable strategy, a
    lossy encoding or a read-only path (R3665). The page's HostAPI
    save rejects on a non-OK response, alerts the server's reason and
    leaves the text dirty; the eye button stays in Edit View when its
    save fails (R3666, R3667). A 200 whose JSON body carries
    `indexWarning` resolves as saved (savedContent updated) after
    alerting the warning, so every save path shows it and the eye
    button leaves Edit View (R4035). Other types: chunked view —
    reads all chunks via ChunkCache, renders each as
    `<div class="ark-chunk" data-range="..." data-chunkid="..." data-fileid="...">`
    with per-chunk wrapTagElements. `data-chunkid` sourced from
    `srv.db.ChunkIDsForPath(path)` (already called in this path for
    `@ext` block lookup); `data-fileid` sourced once per file via
    `db.fts.CheckFile(path).FileID`. The two new identifier
    attributes power the curate-button inline JS in
    content-markdown.html / content-plain.html. (R2415)
    JSONL chunks rendered through goldmark. PDF chunks grouped by
    `page` — one `<pdf-chunk>` per page covering the full page,
    carrying every `tag_rects` entry from every chunk on that page,
    producing all `<ark-tag>` overlays on the rendered page (R1739,
    R1740). Groups consecutive same-role chunks in `ark-role-group`
    wrappers with sticky icon headers (👤/🤖). Skill groups use
    `<details>` collapse with 📋 + skill name. Single-chunk views
    get role border/icon without grouping. Falls back to raw `<pre>`
    if no chunks exist.
    (R1160-R1164, R1168-R1189, R1495-R1496, R1499, R1504-R1513, R1739, R1740, R2415)

    **Render structure — one case per content kind.** `handleContentView`
    resolves the request into a `contentRender` value (the bound R3165
    read view, the path/data/`?range=`, whether the view is a single
    chunk, the file's strategy, the per-file fileID, and the shell being
    filled), then dispatches. Each content kind is a named method on that
    value rather than a branch inside one long function, so adding a kind
    is adding a case:
    - `serveMarkdown` — content-markdown.html. Single chunk when
      `?range=` resolved, else the chunk walk (`chunkList`: the run for
      `?range=…&end=…`, else AllChunks), else a whole-file goldmark blob
      when the file is not indexed.
    - **Refusals and runs** (R3935-R3938). A `range` naming no chunk of the
      file is a 404 (`notAChunk`), not the old whole-file fallback; a missing
      chunk is still the placeholder. `end` turns the view into a run:
      `chunkRun` (pure) finds the chunks from `range` through `end` in the
      file's chunk list, refusing a label that is no chunk (404) and `end`
      before `range` (400); `end` without `range` is a 400. The walks address
      chunk IDs by `ChunkResult.Index`, not loop position, so a run that
      starts mid-file keeps each chunk's own ID. A run hides the pencil and
      ignores `edit=true`.
    - A missing chunk (design.md "Stale Chunks") renders as
      `staleChunkHTML(path)` inside its usual `ark-chunk` div in both chunk
      walks, its stale `role` attr ignored; a `?range=` naming one
      (`DB.ChunkMissing`) renders the same body as a single-chunk view
      rather than being refused as no chunk (R3935); `renderPdfChunksByPage`
      skips it, drawing no overlay. (R3572, R3574)
    - `servePlain` — content-plain.html. PDFs delegate to
      `renderPdfChunksByPage` and return; other chunked files go through
      the role-grouping chunk loop (`renderChunks`); unchunked files go
      through the single-body fallback (`renderUnchunked`: chat-jsonl
      through goldmark, a ranged PDF chunk through `renderPdfPreview`,
      everything else HTML-escaped).
    - `chunkDiv` — the shared per-chunk emission every case funnels
      through: the `<div class="ark-chunk">` open tag with `data-range`
      / `data-chunkid` / `data-fileid`, then the chunk's
      `<ark-ext-tags>` block, then its rendered body. It is the single
      place a chunk's ext routings are attached, which is the seam a
      strategy needing finer-grained ext placement overrides.
  - GET /raw/PATH — raw file bytes with mime-type Content-Type
    header. (R1165-R1167)
  All three validate path is within a source dir (R1154-R1156). Registered on
  the UI server HTTP port only (R1151-R1153).
- StartLibrarian(): create the Librarian during Serve() and register its
  related-tags endpoints, `POST /search/related` and `POST
  /search/related/files` (owned by crc-Librarian.md). No Claude Code CLI
  is looked for (R3899, R3893, R3894)
- handleBloodhoundPrep (`POST /bloodhound/prep`, R4051, R4053): decode the
  payload, answer 503 when no recall watcher exists, else return
  `RecallWatcher.PrepHunt(payload)` as `text/markdown`. It applies neither
  the Luhmann gate (R3020) nor the busy gate (R3022) and opens no request
  doc. Main mux only; the browser mode does not use it.
- registerContentRoutes also mirrors `POST /search/related`, `POST
  /search/related/files`, `POST /bloodhound/search` and `GET
  /bloodhound/result` onto the UI port, so the content pages' host object
  can reach them from the browser (R3917, R3918)
- EmbedAfterReconcile(): launch the post-reconcile embed pass
  (Librarian.BatchEmbed + BatchEmbedChunks) in a plain goroutine
  off the write slot, not inside one write closure — the GPU
  compute holds no write transaction, so a long embed never
  freezes interleaving UI writes; the pass's EC/EF/tag store
  writes route back onto the write actor in small per-batch
  closures (crc-Librarian.md). Guarded by srv.embedding, checked
  and set on the DB actor in doReconcile and cleared on the actor
  when the pass ends, so a second reconcile does not launch a
  concurrent embed goroutine. The embedding model loads eagerly
  when the goroutine starts. (R1292, R1295, R3414, R3416) A full pass
  that finds a pass running is deferred to its end (embedFullPending)
  rather than skipped, and on starting clears the edited-files set and
  any held files, which it covers (R3580).
- Embed stored files (R3579, R3580): DB.onFileStored reports, on the DB
  actor, each path whose scan writes landed (finishFileScan). A path
  outside search_exclude (`Config.SearchExcludes()`, so the default applies; R1611, R3588) joins embedWait (embed_debounce.go), which arms
  at most one timer: due 15s after the latest path, but no later than
  one minute after the first. The timer posts back to the actor; firing
  early it re-arms for the remainder, firing due it takes the set and
  starts a limited pass (Librarian.BatchEmbed + BatchEmbedChunksFor)
  through the same guard. A set due while a pass runs is held
  (embedHeld); endEmbedPass starts the deferred full pass first, else
  the held files.
- wrapTagElements(html, db): post-process rendered HTML to wrap `@tag: value`
  patterns in `<ark-tag><name>TAG</name> <value>VALUE</value></ark-tag>`
  elements. Matches tag names `[a-zA-Z][\w.-]*`, values to end of line
  or `<br>`. Skips tags already inside `<ark-tag>`. Must not match inside
  HTML attributes. When `name == "link"` and `db != nil`, calls
  `db.ResolveLink(value)`: a resolved value renders as
  `<a class="ark-link" href="/content/PATH?range=LOC">@link: VALUE</a>`,
  unresolved values fall back to `<ark-tag class="ark-link-broken">`.
  Applied to both goldmark output and HTML-escaped plain text in
  handleContentView. (R1485-R1489, R1979, R1980, R1981, R1982)
- enrichContent(html, chunks, db): tag-overview enrichment of the
  /content/ response — emits `<ark-ext-tags>` containers at the
  top of any chunk that has ext routings, with one `<ark-tag>`
  child per ext-routed tag carrying `externalFile` and
  `externalTarget` attributes (R2065, R2073). Also assigns `id`
  attributes to inline `<ark-tag>` elements and to `<h1>`–`<h6>`
  headings for sidebar DOM anchoring (R2074, R2075). For PDF
  content, emits `<ark-heading rect="...">` elements positioned
  over `<pdf-chunk>` for each Heading-kind chunk (R2076). All
  inline in the existing `/content/` response — no separate
  endpoint (R2078). Consults the inline tag store via
  `tagsForChunk` and `chunkToTargets` (ext routings) plus
  chunker / pdftext heading data (R2079).
- tagsForChunk(chunkID): new Go method — returns the inline tags
  for a single chunk. Used by enrichContent for per-chunk
  ext-tag and inline-tag enumeration. No equivalent method
  exists today (R2080).
- StartRecallWatcher(): on Serve() and on every `[recall]` config
  reload, construct (or reload) the RecallWatcher with current
  `[recall]` values. Wires `composeDM` for in-process emission;
  registers Enqueue with the indexer's post-chunk-append callback.
  When `enabled = false`, the field stays nil and the indexer skips
  the hook entirely. (R2687, R2688, R2694, R2695)
- composeDM(sender, recipients, subject, ref, body): shared
  internal DM-compose function used by both `cmdMessageDM`
  (crc-CLI.md) and the RecallWatcher worker. Identical tag-block
  output and tmp:// destination for the same inputs; the watcher
  invokes the Go path directly without HTTP. (R2700, R2727)
- HandleRecallEmit (worker-internal): the RecallWatcher's worker
  goroutine emits DMs via composeDM and writes RD records via the
  Store write actor. Hot-reload of `[recall]` does not restart the
  worker; the config struct is swapped in place. (R2713, R2714,
  R2715)
- Graceful teardown (R3875, R3873): a single reusable method — stop
  scheduler, close watcher, close DB (draining it, logging its result and
  each step's duration), close listener, shut down ui-engine, exit 0 — the DB
  before the listener so the socket's release means the index is released,
  which is what `ark stop` polls for, and before the UI so a stop timeout
  cannot cut the index off — invoked both by the signal handler and the
  `/shutdown` endpoint so every platform shares one shutdown path. It sets
  the `shuttingDown` latch (R3778) as its first act. Seq: seq-db-close.md#3
- gateShutdown(h): wraps the socket's handler; once `shuttingDown` is set,
  every new request gets 503, so nothing starts work against a closing
  database while the socket stays open for the drain (R3873).
- Embed pass under close (R3870, R3872): runEmbedPass starts its goroutine
  through DB.spawn, and a refusal releases the embed-pass slot; endEmbedPass
  starts no deferred pass once the DB is closing.
- Shutdown latch (R3778): `shuttingDown atomic.Bool`, set once at the top
  of the graceful teardown. `serveExitError` maps the main serve loop's
  exit error through it: with the latch set it does not return at all
  (`select {}`) and the teardown's `os.Exit(0)` ends the process, because a
  returning serve loop would end the program through `main` mid-teardown,
  before `db.Close()` synced the index; without the latch, `net.ErrClosed`
  maps to nil and other errors propagate.
- Signal handling (R175): catch SIGTERM/SIGINT (Ctrl+C) and run the
  graceful teardown
- `POST /shutdown` (R3441): respond and flush, then run the graceful
  teardown — the portable stop path (`ark stop` uses it on every
  platform), since nothing external delivers SIGTERM on Windows
- Never remove PID file (stale PID is safe — stop verifies before kill)

- rescheduleTag refuses a new value ScheduleParseError rejects, before reading the file, and writes nothing (R3724).

## Collaborators
- Session: named closure actors for cross-query caching
- DB: all operations delegated through the facade
- Scanner: reconciliation scan
- Indexer: reconciliation refresh, append detection
- Config: RemoveSource guard for ~/.ark
- fsnotify: filesystem change detection
- ui-engine (cli.Server): embedded UI server, started alongside ark API
- flib.Runtime: WithLua for passive Lua function registration; WithLuaUpdate
  (active, pushes to the browser) for the onpublish listen loop (R3990)
- ChatVoice: chunkedBody / unchunkedBody render chat-jsonl chunk text by voice segment (R3619)
- PubSub: subscription registry and notification delivery
- EventScheduler: time-based event queue
- Librarian: local embedding work and the related-tags endpoints
- TagBlock: parse/set/render tag blocks for setTags and readMessage
- goldmark: markdown→HTML rendering for readMessage body and /content/ view
- ArkTagElement: server wraps tag patterns in `<ark-tag>` elements for content pages
- RecallWatcher: ambient-recall subsystem; Server constructs it on
  Serve() and reload, shares `composeDM` for in-process emit

## Sequences
- seq-server-startup.md
- seq-reconcile.md
- seq-file-change.md
- seq-session-search.md
- seq-pubsub.md
- seq-editor-endpoints.md
- seq-content-fetching.md
- seq-related-tags.md
- seq-ark-tag-click.md
- seq-recall-watcher.md

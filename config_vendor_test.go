package ark

// CRC: crc-ConfigVendor.md | Test: test-ConfigVendor.md

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"
	"time"

	"github.com/zot/microfts2"
)

// setTestConfig replaces a test DB's Config the way the old field assignment
// did: publish it to the vendor when the DB has one, else fix it. It installs
// nothing else (no holders, no announce), which is what the tests relied on.
func setTestConfig(db *DB, cfg *Config) {
	if db.cfg.vendor != nil {
		db.cfg.vendor.publish(cfg)
		return
	}
	db.cfg = fixedConfig(cfg)
}

// vendCount reads how many gets the vendor answered by closure. Test-only; it
// posts like get does.
func (v *configVendor) vendCount() uint64 {
	reply := make(chan uint64, 1)
	v.svc.post(func() { reply <- v.vends })
	return <-reply
}

// within fails the test if fn has not returned after d.
func within(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s did not return within %v", what, d)
	}
}

// CRC: crc-ConfigVendor.md | Test: test-ConfigVendor.md | R4040
// The vendor is safe to call synchronously from inside the DB actor only
// because it never calls another actor synchronously. Read its source and fail
// on any such call: the rule is invisible at runtime until the day a callback
// deadlocks.
func TestConfigVendorIsALeaf(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "config_vendor.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	forbidden := map[string]bool{"Sync": true, "SyncVoid": true, "svcSync": true, "svcSyncVoid": true, "svc": true, "Do": true}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		var name string
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			name = fn.Name
		case *ast.IndexExpr: // a generic call, Sync[T](…)
			if id, ok := fn.X.(*ast.Ident); ok {
				name = id.Name
			}
		case *ast.SelectorExpr:
			name = fn.Sel.Name
			// The vendor may post only to its own actor.
			if name == "post" {
				if inner, ok := fn.X.(*ast.SelectorExpr); !ok || inner.Sel.Name != "svc" || fmt.Sprint(inner.X) != "v" {
					t.Errorf("%s: post to something other than v.svc: the vendor must call no other actor (R4040)", fset.Position(call.Pos()))
				}
			}
		}
		if forbidden[name] {
			t.Errorf("%s: %s called in the config vendor: it must make no synchronous actor call (R4040)", fset.Position(call.Pos()), name)
		}
		return true
	})
}

// CRC: crc-ConfigVendor.md | Test: test-ConfigVendor.md | R4039, R4041
// An install made on the DB actor is what every later vend answers, from any
// goroutine; a withFTS view keeps the Config it bound.
func TestConfigVendorAnswersTheInstall(t *testing.T) {
	db, src := newAddTestDB(t)
	before := db.Config()
	view := db.withFTS(db.fts.Copy())

	// Publishing synchronously from inside the DB actor must not deadlock.
	within(t, 5*time.Second, "MutateConfig on the actor", func() {
		if err := SyncVoid(db, func(db *DB) error {
			return db.MutateConfig(func(c *Config) error {
				c.Sources = append(c.Sources, Source{Dir: filepath.Join(src, "more")})
				return nil
			})
		}); err != nil {
			t.Error(err)
		}
	})

	var offActor *Config
	within(t, 5*time.Second, "an off-actor vend", func() { offActor = db.Config() })
	if offActor == before || len(offActor.Sources) != len(before.Sources)+1 {
		t.Errorf("an off-actor vend after the install answered the old Config (%d sources, want %d)",
			len(offActor.Sources), len(before.Sources)+1)
	}
	if view.Config() != before {
		t.Error("a withFTS view's Config changed after a later install: the view must keep its bind's snapshot (R4041)")
	}
	if db.scanner.cfg.get() != offActor || db.search.cfg.get() != offActor || db.indexer.cfg.get() != offActor {
		t.Error("the live scanner, searcher or indexer answered a Config other than the vendor's")
	}
}

// CRC: crc-ConfigVendor.md | Test: test-ConfigVendor.md | R4043
// After close, a get answers the last Config without running a closure, so a
// late reader on a shutdown path cannot wait forever on a stopped actor.
func TestConfigVendorAnswersAfterClose(t *testing.T) {
	first, last := &Config{}, &Config{}
	v := newConfigVendor(first)
	v.publish(last)
	v.close()
	within(t, 5*time.Second, "get after close", func() {
		for range configVendorSlots * 3 { // more than the buffer could hold if gets still posted
			if got := v.get(); got != last {
				t.Errorf("get after close = %p, want the last published %p", got, last)
				return
			}
		}
	})
	within(t, 5*time.Second, "publish after close", func() { v.publish(&Config{}) })
	if got := v.get(); got != last {
		t.Error("a publish after close changed the final Config")
	}
	within(t, 5*time.Second, "a second close", v.close)
}

// CRC: crc-DB.md | Test: test-ConfigVendor.md | R4041
// A batch of file scans reads its dispatcher's snapshot: the vends an add makes
// do not grow with the number of files. A vend per file is 1.6 µs and
// invisible in any output, which is why it is counted.
func TestScanBatchVendsOnce(t *testing.T) {
	db, src := newAddTestDB(t)
	vendsFor := func(n int, dir string) uint64 {
		paths := make([]string, n)
		for i := range paths {
			paths[i] = filepath.Join(src, dir, fmt.Sprintf("f%02d.md", i))
			writeAddFile(t, paths[i], fmt.Sprintf("# note %d\n\nbody %d\n", i, i))
		}
		before := db.cfg.vendor.vendCount()
		if failed, err := db.AddScan(paths, ""); err != nil || len(failed) != 0 {
			t.Fatalf("AddScan: err %v, failed %+v", err, failed)
		}
		db.WaitWritesIdle()
		return db.cfg.vendor.vendCount() - before
	}
	small, large := vendsFor(5, "a"), vendsFor(25, "b")
	t.Logf("vends: 5 files %d, 25 files %d", small, large)
	if large-small >= 20 {
		t.Errorf("an add of 25 files vended %d times, one of 5 files %d: the scans vend per file instead of reading the batch's snapshot (R4041)", large, small)
	}
}

// CRC: crc-Server.md | Test: test-ConfigVendor.md | R4044
// The watchdog prune after a reload reads a tmp:// doc and rewrites it, so it
// runs inside one DB-actor turn: while the actor is busy it must wait, and
// rewrite nothing.
func TestWatchdogPruneWaitsForTheActor(t *testing.T) {
	_, db := setupRecall(t)
	if err := db.fts.AddChunker("markdown", microfts2.MarkdownChunker{}); err != nil {
		t.Fatal(err)
	}
	const doc = "tmp://watchdog/orphan-schedules"
	body := "@watchdog: orphan @meeting: monday\n@watchdog: orphan @other: tuesday\n"
	if err := SyncVoid(db, func(db *DB) error { _, e := db.AddTmpFile(doc, "markdown", []byte(body)); return e }); err != nil {
		t.Fatal(err)
	}
	ps := NewPubSub(time.Minute, 32)
	ps.SetDB(db)
	srv := &Server{db: db, pubsub: ps}
	cfg := &Config{Schedule: ScheduleConfig{Tag: map[string]ScheduleTagConfig{"meeting": {}}}}

	entered, release := make(chan struct{}), make(chan struct{})
	go SyncVoid(db, func(*DB) error { close(entered); <-release; return nil })
	<-entered
	pruned := make(chan struct{})
	go func() { srv.pruneWatchdogOnActor(cfg); close(pruned) }()

	time.Sleep(300 * time.Millisecond) // long enough for an off-actor prune to land
	held, _ := db.TmpContent(doc)
	close(release)
	if string(held) != body {
		t.Errorf("the watchdog doc was rewritten while the DB actor was held: the prune ran off the actor (R4044)\n%s", held)
	}
	within(t, 5*time.Second, "the prune after release", func() { <-pruned })
	after, _ := db.TmpContent(doc)
	if want := "@watchdog: orphan @other: tuesday\n"; string(after) != want {
		t.Errorf("after the prune the doc is %q, want %q", after, want)
	}
}

// CRC: crc-DB.md | Test: test-ConfigVendor.md | R4041
// A withFTS bind is one vend: the DB view and its Searcher view share the
// snapshot, so the whole operation reads one Config.
func TestWithFTSBindVendsOnce(t *testing.T) {
	db, _ := newAddTestDB(t)
	before := db.cfg.vendor.vendCount()
	view := db.withFTS(db.fts.Copy())
	if n := db.cfg.vendor.vendCount() - before; n != 1 {
		t.Errorf("one withFTS bind vended %d times, want 1 (R4041)", n)
	}
	if view.search.cfg.get() != view.Config() {
		t.Error("the view's Searcher answers a different Config from the view")
	}
}

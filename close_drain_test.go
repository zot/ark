package ark

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zot/microfts2"
)

const testWorker = "test worker"

// spawnBlocked starts a counted worker on db's actor that runs until release
// is closed.
func spawnBlocked(t *testing.T, db *DB, release <-chan struct{}) {
	t.Helper()
	started, err := Sync(db, func(db *DB) (bool, error) {
		return db.spawn(testWorker, func() { <-release }), nil
	})
	if err != nil || !started {
		t.Fatalf("setup: spawn refused (%v)", err)
	}
}

// CRC: crc-DB.md | Test: test-CloseDrain.md | R3869, R3870
//
// Close does not stop the actor or close the index while a worker it started
// is still running.
func TestCloseWaitsForRunningWorker(t *testing.T) {
	db := encodingDB(t)
	release := make(chan struct{})
	spawnBlocked(t, db, release)

	closed := make(chan error, 1)
	go func() { closed <- db.Close() }()
	select {
	case <-closed:
		close(release)
		t.Fatal("Close returned while a worker was still running")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not return after the worker ended")
	}
}

// CRC: crc-DB.md | Test: test-CloseDrain.md | R3869, R3870
//
// Once closing has begun, nothing new starts: spawn refuses, a reconcile walk
// does not launch, and a write is not queued.
func TestClosingRefusesNewWorkers(t *testing.T) {
	db := newWalkDB(t)
	ran := make(chan string, 2)
	type outcome struct {
		spawned, walking bool
		queued           int
	}
	got, _ := Sync(db, func(db *DB) (outcome, error) {
		db.writeQueue = append(db.writeQueue, func(*microfts2.DB) {}) // queued before the close
		db.beginClose()
		var o outcome
		o.spawned = db.spawn(testWorker, func() { ran <- "spawned worker" })
		db.launchReconcileWalk(func() { ran <- "reconcile walk" }, func() {}, func() {})
		o.walking = db.reconcileWalking
		db.enqueueWrite(func(*microfts2.DB) {})
		o.queued = len(db.writeQueue)
		return o, nil
	})
	if got.spawned {
		t.Error("spawn started a worker after closing began")
	}
	if got.walking {
		t.Error("a reconcile walk is marked running after closing began")
	}
	if got.queued != 0 {
		t.Errorf("%d write(s) still queued after closing began; queued writes are abandoned", got.queued)
	}
	select {
	case what := <-ran:
		t.Errorf("the %s ran after closing began", what)
	case <-time.After(100 * time.Millisecond):
	}
}

// CRC: crc-DB.md | Test: test-CloseDrain.md | R3871
//
// The drain is bounded: past its limit the close goes on, and the log names
// the kind of worker it left running.
func TestDrainLimitLogsOutstandingWork(t *testing.T) {
	buf := captureCurationLog(t)
	db := newWalkDB(t)
	db.drainLimit = 100 * time.Millisecond
	release := make(chan struct{})
	defer close(release)
	spawnBlocked(t, db, release)

	done := make(chan struct{})
	go func() { db.drain(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the drain did not give up at its limit")
	}
	if !strings.Contains(buf.String(), "1 "+testWorker) {
		t.Fatalf("the drain's timeout log does not name the running worker: %q", buf.String())
	}
}

// CRC: crc-Librarian.md | Test: test-CloseDrain.md | R3872
//
// The embedding pass's stop check turns true once closing has begun.
func TestEmbedPassStopCheckFollowsClose(t *testing.T) {
	buf := captureCurationLog(t)
	db := newWalkDB(t)
	l := &Librarian{db: db}
	if l.stopForClose() {
		t.Fatal("stopForClose before any close")
	}
	SyncVoid(db, func(db *DB) error { db.beginClose(); return nil })
	if !l.stopForClose() {
		t.Fatal("stopForClose stayed false after closing began")
	}
	if !strings.Contains(buf.String(), "stopping the embedding pass") {
		t.Fatalf("no log of the stop: %q", buf.String())
	}
}

// CRC: crc-Server.md | Test: test-CloseDrain.md | R3873
//
// Once a shutdown has begun, the socket answers every request with 503.
func TestShutdownGateAnswers503(t *testing.T) {
	srv := &Server{}
	h := srv.gateShutdown(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	serve := func() int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/status", nil))
		return rec.Code
	}
	if code := serve(); code != http.StatusOK {
		t.Fatalf("before shutdown: %d, want 200", code)
	}
	srv.shuttingDown.Store(true)
	if code := serve(); code != http.StatusServiceUnavailable {
		t.Fatalf("during shutdown: %d, want 503", code)
	}
}

// CRC: crc-DB.md | Test: test-CloseDrain.md | R3876
//
// A reconcile walk that ends after closing began applies nothing, and its
// running mark still clears.
func TestWalkEndingDuringCloseAppliesNothing(t *testing.T) {
	db := newWalkDB(t)
	walkStarted, walkRelease := make(chan struct{}), make(chan struct{})
	applied, walkDone := make(chan struct{}, 1), make(chan struct{})
	SyncVoid(db, func(db *DB) error {
		db.launchReconcileWalk(
			func() { close(walkStarted); <-walkRelease },
			func() { applied <- struct{}{} },
			func() {},
		)
		return nil
	})
	<-walkStarted
	SyncVoid(db, func(db *DB) error { db.beginClose(); return nil })
	SyncVoid(db, func(db *DB) error {
		db.drainWaiters = append(db.drainWaiters, walkDone) // released when the walk's worker ends
		return nil
	})
	close(walkRelease)
	select {
	case <-walkDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the walk's worker never ended")
	}
	select {
	case <-applied:
		t.Fatal("a walk that ended after closing began applied its results")
	default:
	}
	if walking, _ := Sync(db, func(db *DB) (bool, error) { return db.reconcileWalking, nil }); walking {
		t.Fatal("reconcileWalking not cleared after a discarded walk")
	}
}

// CRC: crc-DB.md | Test: test-CloseDrain.md | R3877
//
// A file scan still waiting for a slot gives up once closing begins, so the
// drain does not wait out its limit on a slot nobody will release.
func TestWaitingScanGivesUpOnClose(t *testing.T) {
	db := newWalkDB(t)
	db.closeSignal = make(chan struct{})
	db.scanSem = make(chan struct{}, 1)
	db.scanSem <- struct{}{} // the one slot, held by a scan whose store closing dropped
	db.drainLimit = 3 * time.Second
	ran := make(chan struct{}, 1)
	SyncVoid(db, func(db *DB) error {
		db.spawn(workerFileScan, func() {
			db.runScanBounded(func(release func()) { ran <- struct{}{}; release() })
		})
		return nil
	})
	start := time.Now()
	db.drain()
	if waited := time.Since(start); waited > 2*time.Second {
		t.Fatalf("the drain waited %v on a scan blocked for a slot", waited)
	}
	select {
	case <-ran:
		t.Fatal("a scan ran after closing began")
	default:
	}
}

// CRC: crc-DB.md | Test: test-CloseDrain.md | R3877
//
// A prepared scan whose store closing would drop releases its slot itself.
func TestPreparedScanReleasesSlotOnClose(t *testing.T) {
	db := newWalkDB(t)
	released := false
	queued, _ := Sync(db, func(db *DB) (int, error) {
		my := db.stampFileScan("/x/note.md")
		db.beginClose()
		db.finishFileScan("/x/note.md", nil, configRef{}, my, func() { released = true })
		return len(db.writeQueue), nil
	})
	if !released {
		t.Fatal("a prepared scan kept its slot through the close; its store, which releases it, is dropped")
	}
	if queued != 0 {
		t.Fatalf("%d store(s) queued after closing began", queued)
	}
}

package ark

// CRC: crc-DB.md | Test: test-ScanOffActor.md | R3358, R4025, R4026, R4027, R4028

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

// scanReply is what POST /scan answers. R4026, R4027
type scanReply struct {
	NewFiles      int          `json:"newFiles"`
	NewUnresolved int          `json:"newUnresolved"`
	Failed        []AddFailure `json:"failed"`
}

type scanReturn struct {
	results *ScanResults
	failed  []AddFailure
	err     error
}

// startScan runs ScanOffActor on a goroutine.
func startScan(db *DB) chan scanReturn {
	out := make(chan scanReturn, 1)
	go func() {
		r, f, err := db.ScanOffActor()
		out <- scanReturn{r, f, err}
	}()
	return out
}

// holdScanAt holds a scan at stage, then asserts the DB actor answers and the
// scan has not returned; it returns the scan's result once released. The scan
// is started by start, so the same check covers ScanOffActor and its callers.
func holdScanAt(t *testing.T, db *DB, stage string, start func() <-chan error) error {
	t.Helper()
	reached, release := holdAdd(t, db, stage)
	done := start()
	select {
	case <-reached:
	case err := <-done:
		t.Fatalf("scan finished (err %v) without reaching its off-actor %s: it ran on the DB actor", err, stage)
	case <-time.After(addTestTimeout):
		t.Fatalf("scan never reached its off-actor %s", stage)
	}
	probeActor(t, db, "the scan was at its "+stage)
	select {
	case err := <-done:
		t.Fatalf("scan returned (err %v) while its %s was still running", err, stage)
	default:
	}
	release()
	select {
	case err := <-done:
		return err
	case <-time.After(addTestTimeout):
		t.Fatalf("scan did not return after its %s was released", stage)
	}
	return nil
}

func scanErrs(db *DB) func() <-chan error {
	return func() <-chan error {
		out := make(chan error, 1)
		go func() { r := <-startScan(db); out <- r.err }()
		return out
	}
}

// R4025: the walk of every source runs off the DB actor. Invisible when
// violated: a walk on the actor finds the same files, only every other request
// waits for it.
func TestScanOffActorWalkLeavesActorFree(t *testing.T) {
	db, src := newAddTestDB(t)
	writeAddFile(t, filepath.Join(src, "a.md"), "# A\n\nalpha\n")
	if err := holdScanAt(t, db, addHookWalk, scanErrs(db)); err != nil {
		t.Fatal(err)
	}
}

// R4025, R4026: a new file's chunking runs off the DB actor, the scan waits for
// it, and returns with the file indexed and counted.
func TestScanOffActorChunkingLeavesActorFree(t *testing.T) {
	db, src := newAddTestDB(t)
	fp := filepath.Join(src, "a.md")
	writeAddFile(t, fp, "# A\n\nalpha\n")
	var got scanReturn
	err := holdScanAt(t, db, addHookScan, func() <-chan error {
		out := make(chan error, 1)
		go func() { got = <-startScan(db); out <- got.err }()
		return out
	})
	if err != nil {
		t.Fatal(err)
	}
	if !isAddIndexed(t, db, fp) {
		t.Fatal("scan returned before its new file was indexed")
	}
	if len(got.results.NewFiles) != 1 || len(got.failed) != 0 {
		t.Fatalf("scan found %d new files, %d failed; want 1 and 0", len(got.results.NewFiles), len(got.failed))
	}
}

// noChunksTranscript is a chat transcript holding only a summary record:
// chat-jsonl reads message records only, so it has content and no chunks.
const noChunksTranscript = "{\"type\":\"summary\",\"summary\":\"x\"}\n"

// newNoChunksTestDB is newAddTestDB with `*.jsonl` admitted as chat-jsonl too.
func newNoChunksTestDB(t *testing.T) (*DB, string) {
	t.Helper()
	dbDir, src := t.TempDir(), t.TempDir()
	seed := "[[source]]\n  dir = '" + src + "'\n  include = [\"*.md\", \"*.jsonl\"]\n" +
		"  [source.strategies]\n    \"*.jsonl\" = \"chat-jsonl\"\n"
	if err := Init(dbDir, InitOpts{ConfigSeed: []byte(seed)}); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dbDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, src
}

// R4024, R4026: a file with no chunks now reaches an add's waiter as that
// outcome, and the add still does not count it as a failure.
func TestAddScanNoChunksIsNotFailure(t *testing.T) {
	db, src := newNoChunksTestDB(t)
	blank := filepath.Join(src, "blank.jsonl")
	writeAddFile(t, blank, noChunksTranscript)
	failed, err := db.AddScan([]string{blank}, "")
	if err != nil || len(failed) != 0 {
		t.Fatalf("add of a file with no chunks: err %v, failed %+v; want neither", err, failed)
	}
}

// R3358, R4026: through the per-file path, a file with no chunks is recorded as
// an unindexable candidate and counted, and a file that indexes loses the
// candidate an earlier run recorded for it. Both invisible when violated: a
// missing candidate looks exactly like a clean scan, and a stale one like a real
// one.
func TestScanOffActorRecordsUnindexable(t *testing.T) {
	db, src := newNoChunksTestDB(t)
	blank, good := filepath.Join(src, "blank.jsonl"), filepath.Join(src, "good.md")
	writeAddFile(t, blank, noChunksTranscript)
	writeAddFile(t, good, "# Good\n\nfine\n")
	if _, err := db.store.SyncUnresolved([]UnresolvedRecord{{Path: good, Dir: good, Reason: UnresolvedReasonUnindexable}}); err != nil {
		t.Fatal(err)
	}
	r := <-startScan(db)
	if r.err != nil || len(r.failed) != 0 {
		t.Fatalf("scan: err %v, failed %+v", r.err, r.failed)
	}
	recs, err := db.store.ListUnresolved()
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]string{}
	for _, rec := range recs {
		reasons[rec.Path] = rec.Reason
	}
	if reasons[blank] != UnresolvedReasonUnindexable {
		t.Fatalf("a file with no chunks has unresolved reason %q; want %q (records %+v)", reasons[blank], UnresolvedReasonUnindexable, recs)
	}
	if _, ok := reasons[good]; ok {
		t.Fatalf("a file that indexed kept its unindexable candidate (records %+v)", recs)
	}
	counted := false
	for _, u := range r.results.NewUnresolved {
		counted = counted || u.Path == blank
	}
	if !counted {
		t.Fatalf("the unindexable file is not among the scan's new unresolved %+v", r.results.NewUnresolved)
	}
}

// R4027: a file whose store fails is returned with its cause, and the scan's
// other new file is still indexed.
func TestScanOffActorReportsFailedStore(t *testing.T) {
	db, src := newAddTestDB(t)
	good, bad := filepath.Join(src, "good.md"), filepath.Join(src, "bad.md")
	writeAddFile(t, good, "# Good\n\nfine\n")
	writeAddFile(t, bad, "# Bad\n\nwill not store\n")
	db.storeFailHook = func(path string) error {
		if path != bad {
			return nil
		}
		return fmt.Errorf("store %s: %w", path, errInjectedStore)
	}
	r := <-startScan(db)
	if r.err != nil {
		t.Fatal(r.err)
	}
	if len(r.failed) != 1 || r.failed[0].Path != bad || r.failed[0].Error != errInjectedStore.Error() {
		t.Fatalf("scan reported %+v; want exactly %s failing with the cause %q", r.failed, bad, errInjectedStore)
	}
	if !isAddIndexed(t, db, good) {
		t.Fatal("the scan's other new file was not stored")
	}
}

// R4026, R4027: POST /scan answers with the counts and, only when a file failed,
// the failures.
func TestHandleScanReply(t *testing.T) {
	db, src := newAddTestDB(t)
	bad := filepath.Join(src, "bad.md")
	writeAddFile(t, bad, "# Bad\n\nwill not store\n")
	db.storeFailHook = func(string) error { return errInjectedStore }
	srv := &Server{db: db}
	post := func() scanReply {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.handleScan(rec, httptest.NewRequest(http.MethodPost, "/scan", nil))
		var reply scanReply
		if rec.Code != http.StatusOK {
			t.Fatalf("scan: HTTP %d %s", rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatalf("reply %q: %v", rec.Body.String(), err)
		}
		return reply
	}
	if reply := post(); reply.NewFiles != 1 || len(reply.Failed) != 1 || reply.Failed[0].Path != bad {
		t.Fatalf("failing scan replied %+v; want 1 new file and %s failed", reply, bad)
	}
	db.storeFailHook = nil
	if reply := post(); reply.NewFiles != 1 || len(reply.Failed) != 0 {
		t.Fatalf("clean scan replied %+v; want 1 new file and none failed", reply)
	}
}

// R4028: the scan after a schedule fires walks off the DB actor too.
func TestScheduleScanLeavesActorFree(t *testing.T) {
	db, src := newAddTestDB(t)
	writeAddFile(t, filepath.Join(src, "a.md"), "# A\n\nalpha\n")
	srv := &Server{db: db, scheduler: &EventScheduler{}} // nil config: EnsureUpcoming is a no-op
	err := holdScanAt(t, db, addHookWalk, func() <-chan error {
		out := make(chan error, 1)
		go func() {
			srv.processScheduleItems([]scheduleItem{{tag: "due", value: "2026-11-24", path: "x"}})
			out <- nil
		}()
		return out
	})
	if err != nil {
		t.Fatal(err)
	}
}

package ark

// CRC: crc-DB.md | Test: test-AddScan.md | R73, R2955, R3403, R4020, R4021, R4022, R4023, R4024

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// addTestTimeout bounds every wait in these tests. A probe that has not
// answered by then is waiting behind the add, which is the defect.
const addTestTimeout = 5 * time.Second

// newAddTestDB opens a real DB (the add path crosses the DB actor and the write
// actor) with one source holding markdown files.
func newAddTestDB(t *testing.T) (*DB, string) {
	t.Helper()
	dbDir, srcDir := t.TempDir(), t.TempDir()
	seed := "[[source]]\n  dir = '" + srcDir + "'\n  include = [\"*.md\"]\n"
	if err := Init(dbDir, InitOpts{ConfigSeed: []byte(seed)}); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dbDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, srcDir
}

func writeAddFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func isAddIndexed(t *testing.T, db *DB, path string) bool {
	t.Helper()
	st, err := db.fts.Copy().CheckFile(path)
	return err == nil && st.FileID != 0
}

// probeActor asserts the DB actor answers a request within the timeout.
func probeActor(t *testing.T, db *DB, while string) {
	t.Helper()
	answered := make(chan struct{})
	go func() {
		SyncVoid(db, func(*DB) error { return nil })
		close(answered)
	}()
	select {
	case <-answered:
	case <-time.After(addTestTimeout):
		t.Fatalf("a DB request waited behind the add while %s: the add holds the DB actor", while)
	}
}

// holdAdd installs an addHook that blocks the given stage until released, and
// returns a channel that receives once the stage is reached. The hold is also
// released at cleanup, so a test that fails while holding it does not leave
// db.Close waiting on the held scan.
func holdAdd(t *testing.T, db *DB, stage string) (reached chan string, release func()) {
	reached, gate := make(chan string, 1), make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	db.addHook = func(s, path string) {
		if s != stage {
			return
		}
		reached <- path
		<-gate
	}
	return reached, release
}

// R4020, R4022: while an added file is being chunked, the DB actor still answers,
// and the add has not returned; once the chunking is released the add returns
// with the file indexed. Invisible when violated: an add on the actor gives the
// same index, only every other request waits.
func TestAddScanLeavesActorFree(t *testing.T) {
	db, src := newAddTestDB(t)
	fp := filepath.Join(src, "note.md")
	writeAddFile(t, fp, "# Orchards\n\nPears and apples.\n")
	reached, release := holdAdd(t, db, addHookScan)

	added := make(chan error, 1)
	go func() { _, err := db.AddScan([]string{fp}, ""); added <- err }()
	select {
	case <-reached:
	case err := <-added:
		// Returned before the scan was reached: either the add never dispatched
		// one (the old on-actor path), or it dispatched it and did not wait.
		select {
		case <-reached:
			t.Fatalf("add returned (err %v) while its file's scan was still running", err)
		case <-time.After(time.Second):
			t.Fatalf("add finished (err %v) without passing through the off-actor scan: it chunked on the DB actor", err)
		}
	case <-time.After(addTestTimeout):
		t.Fatal("add never reached its off-actor scan")
	}

	probeActor(t, db, "the file was being chunked")
	select {
	case err := <-added:
		t.Fatalf("add returned (err %v) while its file's scan was still running", err)
	default:
	}

	release()
	select {
	case err := <-added:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(addTestTimeout):
		t.Fatal("add did not return after its scan finished")
	}
	if !isAddIndexed(t, db, fp) {
		t.Fatal("add returned before its file was indexed")
	}
}

// R4021: adding a directory walks the sources off the actor, then indexes only
// the new files under that directory.
func TestAddScanDirectoryWalkOffActor(t *testing.T) {
	db, src := newAddTestDB(t)
	sub := filepath.Join(src, "sub")
	inside := filepath.Join(sub, "a.md")
	nested := filepath.Join(sub, "deeper", "b.md")
	outside := filepath.Join(src, "elsewhere.md")
	writeAddFile(t, inside, "# A\n\nalpha\n")
	writeAddFile(t, nested, "# B\n\nbeta\n")
	writeAddFile(t, outside, "# C\n\ngamma\n")
	reached, release := holdAdd(t, db, addHookWalk)

	added := make(chan error, 1)
	go func() { _, err := db.AddScan([]string{sub}, ""); added <- err }()
	select {
	case <-reached:
	case err := <-added:
		t.Fatalf("directory add finished (err %v) without its off-actor walk: it walked on the DB actor", err)
	case <-time.After(addTestTimeout):
		t.Fatal("directory add never reached its walk")
	}
	probeActor(t, db, "the sources were being walked")
	release()
	if err := <-added; err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{inside, nested} {
		if !isAddIndexed(t, db, p) {
			t.Errorf("%s under the added directory was not indexed", p)
		}
	}
	if isAddIndexed(t, db, outside) {
		t.Errorf("%s is outside the added directory but was indexed", outside)
	}
}

// R73, R2955, R3403, R4023: the add path keeps Add's contract.
func TestAddScanKeepsAddContract(t *testing.T) {
	db, src := newAddTestDB(t)

	// R2955: outside every source, no strategy → client error, nothing added.
	stray := filepath.Join(t.TempDir(), "stray.md")
	writeAddFile(t, stray, "# Stray\n\nnowhere\n")
	if _, err := db.AddScan([]string{stray}, ""); !errors.Is(err, ErrFileOutsideSource) {
		t.Fatalf("outside-source add with no strategy: err %v, want ErrFileOutsideSource", err)
	}
	if isAddIndexed(t, db, stray) {
		t.Fatal("refused outside-source file was indexed anyway")
	}
	// R4023: an explicit strategy is honoured outside every source.
	if _, err := db.AddScan([]string{stray}, "lines"); err != nil {
		t.Fatal(err)
	}
	if !isAddIndexed(t, db, stray) {
		t.Fatal("explicit strategy: outside-source file was not indexed")
	}

	// R73, R4023: re-adding an indexed file leaves it as it is, even when stale.
	fp := filepath.Join(src, "kept.md")
	writeAddFile(t, fp, "# Kept\n\nfirst\n")
	if _, err := db.AddScan([]string{fp}, ""); err != nil {
		t.Fatal(err)
	}
	before, err := db.fts.Copy().CheckFile(fp)
	if err != nil || before.FileID == 0 {
		t.Fatalf("first add did not index: %+v %v", before, err)
	}
	time.Sleep(10 * time.Millisecond) // a later mtime, so the change reads as stale
	writeAddFile(t, fp, "# Kept\n\nsecond, and longer than the first\n")
	if _, err := db.AddScan([]string{fp}, ""); err != nil {
		t.Fatalf("re-adding an indexed file: %v", err)
	}
	db.WaitWritesIdle()
	after, err := db.fts.Copy().CheckFile(fp)
	if err != nil || after.FileID != before.FileID || after.Status != "stale" {
		t.Fatalf("re-add changed an indexed file: before %+v, after %+v (%v); want it left stale", before, after, err)
	}

	// A missing path is skipped, not an error.
	if _, err := db.AddScan([]string{filepath.Join(src, "missing.md")}, ""); err != nil {
		t.Fatalf("missing path: %v", err)
	}

	// R3403: a relative path resolves against the process's cwd.
	rel := filepath.Join(src, "rel.md")
	writeAddFile(t, rel, "# Rel\n\nrelative\n")
	t.Chdir(src)
	if _, err := db.AddScan([]string{"rel.md"}, ""); err != nil {
		t.Fatal(err)
	}
	if !isAddIndexed(t, db, rel) {
		t.Fatal("relative path was not indexed under its absolute name")
	}
}

// R4022: a path's waiters are released when its entry retires, by whichever
// scan of the path retires it, and not before.
func TestFileScanDoneClosesOnRetire(t *testing.T) {
	db := &DB{}
	closed := func(ch <-chan error) bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	}
	if !closed(db.fileScanDone("none")) {
		t.Fatal("no registry entry: the add would wait forever on a scan that already finished")
	}
	my1 := db.stampFileScan("a")
	done := db.fileScanDone("a")
	my2 := db.stampFileScan("a") // a newer event supersedes the add's scan
	db.retireFileScanIfCurrent("a", my1)
	if closed(done) {
		t.Fatal("waiter released by a superseded scan, before the path's latest scan finished")
	}
	db.retireFileScanIfCurrent("a", my2)
	if !closed(done) {
		t.Fatal("waiter not released when the path's latest scan retired: the add hangs")
	}
}

// errInjectedStore stands in for a store that fails.
var errInjectedStore = errors.New("injected store failure")

// R4024, R3425: a file whose store keeps failing is reported to the add's caller with
// its error, after the one carried retry, while the other file of the add is
// still stored. Invisible when violated: the old path only logged it, and the
// add looked clean.
func TestAddScanReportsFailedStore(t *testing.T) {
	db, src := newAddTestDB(t)
	good, bad := filepath.Join(src, "good.md"), filepath.Join(src, "bad.md")
	writeAddFile(t, good, "# Good\n\nfine\n")
	writeAddFile(t, bad, "# Bad\n\nwill not store\n")
	var mu sync.Mutex
	tries := 0
	db.storeFailHook = func(path string) error {
		if path != bad {
			return nil
		}
		mu.Lock()
		tries++
		mu.Unlock()
		// Wrapped as storeScan wraps a real store error, so the reported cause
		// has a layer to shed.
		return fmt.Errorf("store %s: %w", path, errInjectedStore)
	}
	failed, err := db.AddScan([]string{good, bad}, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 1 || failed[0].Path != bad || failed[0].Error != errInjectedStore.Error() {
		t.Fatalf("add reported %+v; want exactly %s failing with the cause %q", failed, bad, errInjectedStore)
	}
	if !isAddIndexed(t, db, good) {
		t.Fatal("the other file of the add was not stored")
	}
	// R3425: the retry's failure is final. Give a re-emit loop time to show.
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if tries != 2 {
		t.Fatalf("store tried %d times for the failing file; want 2 (the store and its one retry, R3425)", tries)
	}
}

// R4024: a store that fails once and succeeds on the retry is not a failure:
// the add waits for the retry and reports nothing.
func TestAddScanRetryOutcomeCounts(t *testing.T) {
	db, src := newAddTestDB(t)
	fp := filepath.Join(src, "flaky.md")
	writeAddFile(t, fp, "# Flaky\n\nsecond time lucky\n")
	var once sync.Once
	db.storeFailHook = func(path string) error {
		var err error
		once.Do(func() { err = errInjectedStore })
		return err
	}
	failed, err := db.AddScan([]string{fp}, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 0 {
		t.Fatalf("add reported %+v for a store its retry fixed", failed)
	}
	if !isAddIndexed(t, db, fp) {
		t.Fatal("the add returned before its retried file was stored")
	}
}

// R4024: POST /add answers 200 with the failed files as data, and plain "ok"
// for a clean add.
func TestHandleAddReturnsFailures(t *testing.T) {
	db, src := newAddTestDB(t)
	bad := filepath.Join(src, "bad.md")
	writeAddFile(t, bad, "# Bad\n\nwill not store\n")
	db.storeFailHook = func(string) error { return errInjectedStore }
	srv := &Server{db: db}
	post := func(paths ...string) (int, addResponse) {
		t.Helper()
		body, _ := json.Marshal(addRequest{Paths: paths})
		rec := httptest.NewRecorder()
		srv.handleAdd(rec, httptest.NewRequest(http.MethodPost, "/add", strings.NewReader(string(body))))
		var resp addResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("reply %q: %v", rec.Body.String(), err)
		}
		return rec.Code, resp
	}
	code, resp := post(bad)
	if code != http.StatusOK || resp.Status != "failed" || len(resp.Failed) != 1 || resp.Failed[0].Path != bad {
		t.Fatalf("failing add: HTTP %d %+v; want 200 status failed naming %s", code, resp, bad)
	}
	db.storeFailHook = nil
	good := filepath.Join(src, "good.md")
	writeAddFile(t, good, "# Good\n\nfine\n")
	if code, resp := post(good); code != http.StatusOK || resp.Status != "ok" || len(resp.Failed) != 0 {
		t.Fatalf("clean add: HTTP %d %+v; want 200 status ok", code, resp)
	}
}

// R4024: the reason an add reports is the cause, the error without the leading
// layers that only name an operation and the path, over the shapes that really
// reach it (prepareScan's and storeScan's wraps around os, microfts2 and chunker
// errors). A layer saying anything else stops the trim, so nothing the bullet's
// path does not already carry is dropped.
func TestAddFailureCause(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "bad.md")
	writeAddFile(t, p, "# Bad\n")
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(p, 0o644) })
	_, readErr := os.ReadFile(p)
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"read, as prepareScan wraps it", fmt.Errorf("read %s: %w", p, readErr), "permission denied"},
		{"store", fmt.Errorf("store %s: %w", p, errInjectedStore), "injected store failure"},
		{"two operation words", fmt.Errorf("split file %s: %w", p, errors.New("unknown chunking strategy: foo")), "unknown chunking strategy: foo"},
		{"three operation words", fmt.Errorf("reindex orphan cleanup %s: %w", p, errors.New("bucket missing")), "bucket missing"},
		{"an encoding explanation is kept", fmt.Errorf("split file %s: %w", p, fmt.Errorf("the file is UTF-16 and the markdown chunker reads UTF-8 only: %w", errors.New("invalid UTF-8"))),
			"the file is UTF-16 and the markdown chunker reads UTF-8 only: invalid UTF-8"},
		{"a chunker's name is kept", fmt.Errorf("split file %s: %w", p, fmt.Errorf("chunker %q: %w", "pdf", errors.New("exit status 1"))), `chunker "pdf": exit status 1`},
		{"a non-path context stops the trim", fmt.Errorf("prepare append %s: %w", p, fmt.Errorf("append resume: read file: %w", &fs.PathError{Op: "open", Path: p, Err: syscall.ENOENT})),
			"append resume: read file: open " + p + ": no such file or directory"},
		{"microfts2's trailing path is dropped", fmt.Errorf("fts add %s: %w", p, fmt.Errorf("chunk %q contains invalid UTF-8 in %s", "13-13", p)), `chunk "13-13" contains invalid UTF-8`},
		{"no layer names the path", errors.New("microfts2: database closed"), "microfts2: database closed"},
		{"a longer path is not this path", fmt.Errorf("read %s: %w", p+"x", errors.New("gone")), "read " + p + "x: gone"},
	}
	for _, c := range cases {
		if c.err == nil {
			t.Fatalf("%s: no error to trim (running as root? the file is mode 000)", c.name)
		}
		if got := addFailureCause(p, c.err); got != c.want {
			t.Errorf("%s: cause of %q = %q, want %q", c.name, c.err, got, c.want)
		}
	}
}

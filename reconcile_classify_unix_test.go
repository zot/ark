//go:build unix

package ark

// CRC: crc-DB.md | Test: test-ReconcileClassify.md

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

// fifoTrap replaces an indexed file with a named pipe whose mtime has moved, so
// classifying it (stat, then read to hash) blocks in open until a writer comes.
func fifoTrap(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

// awaitTrapped waits until a reader is blocked opening the pipe (a non-blocking
// writer can open it only then) and returns the writer, still open.
func awaitTrapped(t *testing.T, path, what string) *os.File {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if w, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			return w
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s never read the trapped file", what)
	return nil
}

// release puts a regular file back under the pipe's name, then closes the
// writer, so the trapped reader gets EOF and every later read finds a file.
func release(t *testing.T, w *os.File, path string) {
	t.Helper()
	os.Remove(path)
	writeAddFile(t, path, "# Restored\n")
	w.Close()
}

// actorAnswers reports whether a no-op DB request completes within d.
func actorAnswers(db *DB, d time.Duration) bool {
	done := make(chan struct{})
	go func() { SyncVoid(db, func(*DB) error { return nil }); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// CRC: crc-DB.md | Test: test-ReconcileClassify.md | R4046
// A reconcile's classification (which stats every indexed file and reads and
// hashes the moved ones) runs off the DB actor: while it is stuck reading a
// file, the actor still answers.
func TestReconcileClassifiesOffTheActor(t *testing.T) {
	db, src := newAddTestDB(t)
	note := filepath.Join(src, "note.md")
	writeAddFile(t, note, "# Note\n")
	if failed, err := db.AddScan([]string{note}, ""); err != nil || len(failed) != 0 {
		t.Fatalf("add: err %v, failed %+v", err, failed)
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	srv := &Server{db: db, watcher: w}
	fifoTrap(t, note)

	go SyncVoid(db, func(db *DB) error { srv.doReconcile(db); return nil })
	writer := awaitTrapped(t, note, "the reconcile")
	answered := actorAnswers(db, 2*time.Second)
	release(t, writer, note)
	if !answered {
		t.Fatal("the DB actor did not answer while the reconcile was reading an indexed file: classification runs on the actor (R4046)")
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		busy, _ := Sync(db, func(db *DB) (bool, error) { return db.reconcileWalking, nil })
		if !busy {
			db.WaitWritesIdle()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the reconcile did not finish after the file was released")
}

// CRC: crc-DB.md | Test: test-ReconcileClassify.md | R4048
// The server's `ark refresh` classifies on the request's goroutine: while it is
// stuck reading a file, the actor still answers.
func TestRefreshClassifiesOffTheActor(t *testing.T) {
	db, src := newAddTestDB(t)
	note := filepath.Join(src, "note.md")
	writeAddFile(t, note, "# Note\n")
	if failed, err := db.AddScan([]string{note}, ""); err != nil || len(failed) != 0 {
		t.Fatalf("add: err %v, failed %+v", err, failed)
	}
	fifoTrap(t, note)
	refreshed := make(chan error, 1)
	go func() { _, err := db.RefreshOffActor(nil); refreshed <- err }()
	writer := awaitTrapped(t, note, "the refresh")
	answered := actorAnswers(db, 2*time.Second)
	release(t, writer, note)
	if !answered {
		t.Fatal("the DB actor did not answer while `ark refresh` was reading an indexed file: its classification runs on the actor (R4048)")
	}
	select {
	case err := <-refreshed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the refresh did not return after the file was released")
	}
}

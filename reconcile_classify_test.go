package ark

// CRC: crc-DB.md | Test: test-ReconcileClassify.md

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// reconcileRefresh runs a reconcile's refresh half the way the reconcile does:
// classify off the actor on a private copy, then act on the actor. It is what
// the tests that once called RefreshAsync drive.
func reconcileRefresh(db *DB) error {
	statuses, err := db.fts.Copy().StaleFiles()
	if err != nil {
		return fmt.Errorf("stale files: %w", err)
	}
	return SyncVoid(db, func(db *DB) error {
		db.refreshFrom(statuses, db.Config())
		return nil
	})
}

// CRC: crc-DB.md | Test: test-ReconcileClassify.md | R4046
// One classification serves the sweep and the refresh: a stale file the sweep
// removes (no source admits it any more) is not also re-scanned, which would
// put it straight back in the index.
func TestSweptFileIsNotRescanned(t *testing.T) {
	db, src := newAddTestDB(t) // the source admits *.md only
	excluded := filepath.Join(src, "notes.txt")
	writeAddFile(t, excluded, "plain text\n")
	if err := SyncVoid(db, func(db *DB) error { _, e := db.indexer.AddFile(excluded, "markdown"); return e }); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	writeAddFile(t, excluded, "plain text, changed\n") // stale as well as swept
	os.Chtimes(excluded, later, later)

	if !isAddIndexed(t, db, excluded) {
		t.Fatal("setup: the excluded file is not indexed")
	}
	statuses, err := db.fts.Copy().StaleFiles()
	if err != nil {
		t.Fatal(err)
	}
	classified := false
	for _, st := range statuses {
		classified = classified || (st.Path == excluded && st.Status == statusStale)
	}
	if !classified {
		t.Fatalf("setup: the excluded file is not classified stale: %+v", statuses)
	}
	if err := SyncVoid(db, func(db *DB) error {
		db.applyReconcileStatuses(statuses, db.Config())
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	waitScansAndWrites(t, db)
	if isAddIndexed(t, db, excluded) {
		t.Error("a file the sweep removed was scanned back into the index: the refresh acted on a swept path (R4046)")
	}
}

// CRC: crc-DB.md | Test: test-ReconcileClassify.md | R4049
// A file classified missing but back on disk by the time its batch runs stays
// indexed; one still gone is removed.
func TestVanishedFileRestoredIsKept(t *testing.T) {
	db, src := newAddTestDB(t)
	back, gone := filepath.Join(src, "back.md"), filepath.Join(src, "gone.md")
	writeAddFile(t, back, "# Back\n")
	writeAddFile(t, gone, "# Gone\n")
	if failed, err := db.AddScan([]string{back, gone}, ""); err != nil || len(failed) != 0 {
		t.Fatalf("add: err %v, failed %+v", err, failed)
	}
	// Both were missing when classified; back.md has returned since, gone.md
	// has not.
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	var done <-chan struct{}
	if err := SyncVoid(db, func(db *DB) error {
		done = db.removeVanished([]string{back, gone}, db.Config())
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	<-done
	if !isAddIndexed(t, db, back) {
		t.Error("a file back on disk before its removal ran was removed anyway: the batch did not re-check it (R4049)")
	}
	if isAddIndexed(t, db, gone) {
		t.Error("a file still missing when its batch ran was not removed")
	}
}

// waitScansAndWrites waits until no file scan is registered and the write
// queue is idle.
func waitScansAndWrites(t *testing.T, db *DB) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		n, _ := Sync(db, func(db *DB) (int, error) { return len(db.fileScans), nil })
		if n == 0 {
			db.WaitWritesIdle()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("file scans did not finish")
}

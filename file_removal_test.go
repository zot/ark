package ark

// CRC: crc-Indexer.md | Test: test-FileRemoval.md | R3801, R3802, R3803, R3804, R3805

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zot/microfts2"
)

// removalFixture indexes one file per name, each with a tag definition and a
// page-content blob of its own, and returns name -> fileid and name -> path.
func removalFixture(t *testing.T, names ...string) (*DB, map[string]uint64, map[string]string) {
	t.Helper()
	_, db := setupRecall(t)
	ids := map[string]uint64{}
	paths := map[string]string{}
	for _, n := range names {
		_, fp := indexLine(t, db, n+".md", "unique "+n+" text\n")
		st, err := db.fts.CheckFile(fp)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.store.UpdateTagDefs(st.FileID, map[string]string{"def-" + n: "about " + n}); err != nil {
			t.Fatal(err)
		}
		if err := db.store.WritePageContent(st.FileID, 1, []byte("page of "+n)); err != nil {
			t.Fatal(err)
		}
		ids[n], paths[n] = st.FileID, fp
	}
	return db, ids, paths
}

// fileRecordsLeft reports whether a fileid still has its tag definition and
// its page blob.
func fileRecordsLeft(t *testing.T, db *DB, name string, id uint64) (def, page bool) {
	t.Helper()
	defs, err := db.store.ListTagDefs([]string{"def-" + name})
	if err != nil {
		t.Fatal(err)
	}
	blob, err := db.store.ReadPageContent(id, 1)
	if err != nil {
		t.Fatal(err)
	}
	return len(defs) > 0, blob != nil
}

// TestRemoveFileTakesTagDefsAndPages: a single removal deletes the file's tag
// definitions and page contents inside its transaction, and only its own.
func TestRemoveFileTakesTagDefsAndPages(t *testing.T) {
	db, ids, paths := removalFixture(t, "gone", "kept")
	if err := db.indexer.RemoveFile(paths["gone"]); err != nil {
		t.Fatal(err)
	}
	if def, page := fileRecordsLeft(t, db, "gone", ids["gone"]); def || page {
		t.Errorf("removed file kept records: tag def %v, page %v", def, page)
	}
	if def, page := fileRecordsLeft(t, db, "kept", ids["kept"]); !def || !page {
		t.Errorf("other file lost records: tag def %v, page %v", def, page)
	}
}

// TestRemoveFilesBatch: a batch removes every file's records and chunks,
// skips a path never indexed, and leaves a file outside the batch alone.
func TestRemoveFilesBatch(t *testing.T) {
	db, ids, paths := removalFixture(t, "one", "two", "three")
	never := filepath.Join(db.dbPath, "never.md")
	if err := db.indexer.RemoveFiles([]string{paths["one"], never, paths["two"]}); err != nil {
		t.Fatalf("RemoveFiles: %v", err)
	}
	for _, n := range []string{"one", "two"} {
		if def, page := fileRecordsLeft(t, db, n, ids[n]); def || page {
			t.Errorf("%s kept records: tag def %v, page %v", n, def, page)
		}
		if _, err := db.fts.CheckFile(paths[n]); err == nil {
			t.Errorf("%s still indexed", n)
		}
	}
	if def, page := fileRecordsLeft(t, db, "three", ids["three"]); !def || !page {
		t.Errorf("three lost records: tag def %v, page %v", def, page)
	}
	if _, err := db.fts.CheckFile(paths["three"]); err != nil {
		t.Errorf("three no longer indexed: %v", err)
	}
}

// TestVanishedBatches: a directory source whose indexed files are all missing
// is held; the other missing files, including one under no source, are cut
// into batches of the given size. R3803, R3804
func TestVanishedBatches(t *testing.T) {
	cfg := &Config{Sources: []Source{{Dir: "/s/held"}, {Dir: "/s/live"}}}
	st := func(path, status string) microfts2.FileStatus {
		return microfts2.FileStatus{Path: path, Status: status}
	}
	statuses := []microfts2.FileStatus{
		st("/s/held/a.md", statusMissing),
		st("/s/held/b.md", statusMissing),
		st("/s/live/keep.md", "fresh"),
		st("/s/live/x.md", statusMissing),
		st("/s/live/y.md", statusMissing),
		st("/s/live/z.md", statusMissing),
		st("/elsewhere/loose.md", statusMissing),
	}
	batches, held := vanishedBatches(cfg, statuses, 2)
	if len(held) != 1 || held[0] != "/s/held" {
		t.Errorf("held: got %v, want [/s/held]", held)
	}
	got := map[string]bool{}
	for _, b := range batches {
		if len(b) > 2 {
			t.Errorf("batch of %d, want at most 2: %v", len(b), b)
		}
		for _, p := range b {
			got[p] = true
		}
	}
	for _, p := range []string{"/s/live/x.md", "/s/live/y.md", "/s/live/z.md", "/elsewhere/loose.md"} {
		if !got[p] {
			t.Errorf("%s missing from the batches", p)
		}
	}
	for _, p := range []string{"/s/held/a.md", "/s/held/b.md", "/s/live/keep.md"} {
		if got[p] {
			t.Errorf("%s should not be removed", p)
		}
	}
}

// TestRefreshRemovesVanishedAndHoldsEmptied: Refresh removes a file deleted
// from disk, and keeps the last one when its source's files are all gone.
// R3803, R3804
func TestRefreshRemovesVanishedAndHoldsEmptied(t *testing.T) {
	db, _, paths := removalFixture(t, "first", "second")
	setTestConfig(db, &Config{Sources: []Source{{Dir: db.dbPath}}})
	if err := os.Remove(paths["first"]); err != nil {
		t.Fatal(err)
	}
	if err := db.Refresh(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.fts.CheckFile(paths["first"]); err == nil {
		t.Error("deleted file still indexed after Refresh")
	}
	if _, err := db.fts.CheckFile(paths["second"]); err != nil {
		t.Errorf("surviving file dropped: %v", err)
	}
	if err := os.Remove(paths["second"]); err != nil {
		t.Fatal(err)
	}
	if err := db.Refresh(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.fts.CheckFile(paths["second"]); err != nil {
		t.Errorf("the emptied source's last file was removed, want it held: %v", err)
	}
}

// TestStaleAndMissing: a file gone from disk is reported missing by the walk,
// with no stored record. R3805
func TestStaleAndMissing(t *testing.T) {
	db, _, paths := removalFixture(t, "gone", "here")
	if err := os.Remove(paths["gone"]); err != nil {
		t.Fatal(err)
	}
	stale, missing, err := db.StaleAndMissing()
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0] != paths["gone"] {
		t.Errorf("missing: got %v, want [%s]", missing, paths["gone"])
	}
	for _, p := range stale {
		if p == paths["here"] {
			t.Errorf("unchanged file reported stale")
		}
	}
}

// TestRefreshAsyncRemovesVanished: the server's reconcile path removes a file
// deleted from disk, through the write actor. R3803
func TestRefreshAsyncRemovesVanished(t *testing.T) {
	db, _, paths := removalFixture(t, "first", "second")
	if err := SyncVoid(db, func(db *DB) error {
		setTestConfig(db, &Config{Sources: []Source{{Dir: db.dbPath}}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(paths["first"]); err != nil {
		t.Fatal(err)
	}
	if err := SyncVoid(db, func(db *DB) error { return db.RefreshAsync() }); err != nil {
		t.Fatal(err)
	}
	indexed := func(p string) bool {
		ok, _ := Sync(db, func(db *DB) (bool, error) {
			_, err := db.fts.CheckFile(p)
			return err == nil, nil
		})
		return ok
	}
	for deadline := time.Now().Add(5 * time.Second); indexed(paths["first"]) && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
	}
	if indexed(paths["first"]) {
		t.Error("deleted file still indexed after the async refresh")
	}
	if !indexed(paths["second"]) {
		t.Error("surviving file dropped by the async refresh")
	}
}

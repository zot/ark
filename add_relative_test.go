package ark

// CRC: crc-DB.md | Test: test-DBAdd.md | R73, R3403

import (
	"os"
	"path/filepath"
	"testing"
)

// TestAddRelativePathIndexesAbsolute: a relative path given to Add is
// indexed under its absolute path, so a later lookup by absolute path finds
// it. Before the fix the local `ark add requests/foo.md` stat'd the file
// against the cwd but keyed the index by the relative string, so it exited 0
// and `ark fetch $PWD/requests/foo.md` said "not indexed" (frictionless,
// 2026-11-19).
func TestAddRelativePathIndexesAbsolute(t *testing.T) {
	db := openTaglessDB(t)
	dir := db.Config().Sources[0].Dir
	if err := os.WriteFile(filepath.Join(dir, "probe.md"), []byte("# probe\n\nrelative add\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if err := db.Add([]string{"probe.md"}, ""); err != nil {
		t.Fatal(err)
	}
	if !db.IsIndexed(filepath.Join(dir, "probe.md")) {
		t.Fatal("relative add did not index the file under its absolute path")
	}
}

// TestAddAlreadyIndexedIsNoOp: adding a file that is already indexed
// succeeds and leaves it indexed, as the directory form of add already does
// (it walks only new files). Before, the single-file branch returned
// microfts2.ErrAlreadyIndexed, which the server reported as a 500.
func TestAddAlreadyIndexedIsNoOp(t *testing.T) {
	db := openTaglessDB(t)
	path := filepath.Join(db.Config().Sources[0].Dir, "twice.md")
	if err := os.WriteFile(path, []byte("# twice\n\nadded twice\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if err := db.Add([]string{path}, ""); err != nil {
			t.Fatalf("add #%d: %v", i+1, err)
		}
	}
	if !db.IsIndexed(path) {
		t.Fatal("file not indexed after re-add")
	}
}

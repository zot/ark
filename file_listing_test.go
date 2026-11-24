//go:build unix

package ark

// CRC: crc-DB.md | Test: test-FileListing.md

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// indexLineFiles writes n small files under dir and indexes each with the
// "line" chunker, returning their paths in creation order.
func indexLineFiles(t *testing.T, db *DB, dir string, n int) []string {
	t.Helper()
	paths := make([]string, 0, n)
	for i := range n {
		p := filepath.Join(dir, fmt.Sprintf("f%02d.txt", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("line one %d\nline two %d\n", i, i)), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := db.indexer.AddFile(p, "line"); err != nil {
			t.Fatalf("AddFile(%s): %v", p, err)
		}
		paths = append(paths, p)
	}
	return paths
}

// addTmpDoc writes a tmp:// document on the DB actor, as production does.
func addTmpDoc(t *testing.T, db *DB, path, body string) {
	t.Helper()
	if err := SyncVoid(db, func(db *DB) error {
		_, e := db.AddTmpFile(path, "line", []byte(body))
		return e
	}); err != nil {
		t.Fatalf("AddTmpFile(%s): %v", path, err)
	}
}

// returnsWithoutReading runs fn and fails the test if it blocks: fifo is an
// indexed path swapped for a named pipe, so anything that reads it waits for
// a writer that never comes. On a timeout it opens the pipe for writing and
// closes it, which hands the stuck reader EOF, so the goroutine ends.
func returnsWithoutReading(t *testing.T, fifo, name string, fn func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	case <-time.After(5 * time.Second):
		t.Errorf("%s blocked reading an indexed file: it classified the index (StaleFiles) instead of listing it (R4037)", name)
		if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
		<-done
	}
}

// CRC: crc-DB.md | Test: test-FileListing.md | R4037
func TestFileListingReadsNoIndexedFile(t *testing.T) {
	_, db := setupRecall(t)
	paths := indexLineFiles(t, db, t.TempDir(), 3)

	// Swap one indexed file for a FIFO whose mtime has moved. Classifying it
	// stats it, sees the new mtime and reads it to hash, which blocks.
	fifo := paths[1]
	if err := os.Remove(fifo); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(fifo, future, future); err != nil {
		t.Fatal(err)
	}

	returnsWithoutReading(t, fifo, "Files", func() error {
		files, err := db.Files()
		if err == nil && !slices.Contains(files, fifo) {
			err = fmt.Errorf("the swapped path is indexed but not listed: %v", files)
		}
		return err
	})
	returnsWithoutReading(t, fifo, "AllChunkIDs", func() error { _, err := db.AllChunkIDs(); return err })
	returnsWithoutReading(t, fifo, "AllChunkIDsPartitioned", func() error {
		_, _, err := db.AllChunkIDsPartitioned(nil)
		return err
	})
	returnsWithoutReading(t, fifo, "FileChunkCounts", func() error { _, err := db.FileChunkCounts(); return err })
	// Remove lists the whole index before matching, so a pattern that matches
	// nothing still exercises its listing.
	returnsWithoutReading(t, fifo, "Remove", func() error { return db.Remove([]string{"/no/such/dir/*"}) })
}

// CRC: crc-DB.md | Test: test-FileListing.md | R671, R4037
func TestFilesKeepsStaleFilesOrderThenTmp(t *testing.T) {
	_, db := setupRecall(t)
	indexLineFiles(t, db, t.TempDir(), 12)
	addTmpDoc(t, db, "tmp://listing/a", "alpha\n")
	addTmpDoc(t, db, "tmp://listing/b", "beta\n")

	statuses, err := db.fts.StaleFiles()
	if err != nil {
		t.Fatal(err)
	}
	want := make([]string, 0, len(statuses))
	for _, s := range statuses {
		want = append(want, s.Path)
	}

	got, err := db.Files()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want)+2 {
		t.Fatalf("Files() has %d paths, want %d persistent + 2 tmp:\n%v", len(got), len(want), got)
	}
	if !slices.Equal(got[:len(want)], want) {
		t.Errorf("persistent paths not in StaleFiles' order:\n got %v\nwant %v", got[:len(want)], want)
	}
	tail := slices.Sorted(slices.Values(got[len(want):]))
	if !slices.Equal(tail, []string{"tmp://listing/a", "tmp://listing/b"}) {
		t.Errorf("tmp:// paths after the persistent ones = %v", tail)
	}
}

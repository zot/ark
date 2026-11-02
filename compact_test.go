package ark

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.etcd.io/bbolt"
)

// Test: test-Compact.md | CRC: crc-DB.md | R3744, R3745

func TestCompactDecision(t *testing.T) {
	cases := []struct {
		free, size int64
		share      float64
		run        bool
	}{
		{0, 100, 0, false},
		{14, 100, 0.14, false},
		{15, 100, 0.15, true},
		{50, 100, 0.5, true},
		{10, 0, 0, false},
	}
	for _, c := range cases {
		share, run := compactDecision(c.free, c.size)
		if run != c.run || share != c.share {
			t.Errorf("compactDecision(%d, %d) = (%v, %v), want (%v, %v)", c.free, c.size, share, run, c.share, c.run)
		}
	}
}

func indexKey(i int) string {
	return fmt.Sprintf("k%06d", i)
}

// fillIndex creates the bbolt index under dir with n keys of valSize bytes,
// then deletes every key whose index is not a multiple of keepEvery.
func fillIndex(t *testing.T, dir string, n, valSize, keepEvery int) map[string][]byte {
	t.Helper()
	db, err := bbolt.Open(IndexPath(dir), 0644, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	kept := map[string][]byte{}
	err = db.Update(func(tx *bbolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte("fts"))
		if err != nil {
			return err
		}
		for i := 0; i < n; i++ {
			k := fmt.Sprintf("k%06d", i)
			v := bytes.Repeat([]byte{byte(i)}, valSize)
			if err := b.Put([]byte(k), v); err != nil {
				return err
			}
			if i%keepEvery == 0 {
				kept[k] = v
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if keepEvery > 1 {
		err = db.Update(func(tx *bbolt.Tx) error {
			b := tx.Bucket([]byte("fts"))
			for i := 0; i < n; i++ {
				if i%keepEvery == 0 {
					continue
				}
				if err := b.Delete([]byte(indexKey(i))); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return kept
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	return &buf
}

// Test: test-Compact.md | CRC: crc-DB.md | R3745
func TestCompactSkipsWhenLittleFree(t *testing.T) {
	dir := t.TempDir()
	fillIndex(t, dir, 300, 100, 1)
	before, err := os.Stat(IndexPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	out := captureLog(t)

	if err := CompactDB(dir); err != nil {
		t.Fatalf("CompactDB: %v", err)
	}
	logged := out.String()
	if strings.Contains(logged, "compacting ark") {
		t.Errorf("copy ran on a database with little free space; log:\n%s", logged)
	}
	if !strings.Contains(logged, "under the 15% threshold; skipping") {
		t.Errorf("no skip line naming the threshold; log:\n%s", logged)
	}
	after, err := os.Stat(IndexPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("live file was rewritten: mtime %v → %v", before.ModTime(), after.ModTime())
	}
	if _, err := os.Stat(filepath.Join(dir, ".compact-tmp")); !os.IsNotExist(err) {
		t.Errorf("compaction directory left behind: %v", err)
	}
}

// Test: test-Compact.md | CRC: crc-DB.md | R3744, R3746, R3747, R3748
func TestCompactShrinksWhenMuchFree(t *testing.T) {
	dir := t.TempDir()
	kept := fillIndex(t, dir, 2000, 2000, 10)
	before, err := os.Stat(IndexPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	out := captureLog(t)

	if err := CompactDB(dir); err != nil {
		t.Fatalf("CompactDB: %v", err)
	}
	logged := out.String()
	if !strings.Contains(logged, "compacting ark") || !strings.Contains(logged, "estimated") {
		t.Errorf("no result line with the estimate; log:\n%s", logged)
	}
	after, err := os.Stat(IndexPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() >= before.Size() {
		t.Fatalf("file did not shrink: %d → %d; log:\n%s", before.Size(), after.Size(), logged)
	}

	db, err := bbolt.Open(IndexPath(dir), 0644, &bbolt.Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte("fts"))
		if n := b.Stats().KeyN; n != len(kept) {
			t.Errorf("key count after compaction = %d, want %d", n, len(kept))
		}
		for k, v := range kept {
			if !bytes.Equal(b.Get([]byte(k)), v) {
				t.Errorf("key %s lost or changed", k)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

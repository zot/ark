package ark

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zot/microfts2"
	"go.etcd.io/bbolt"
)

// Test: test-Compact.md | CRC: crc-DB.md | R3744, R3818, R3819, R3820, R3821, R3822, R3823

func TestCompactDecision(t *testing.T) {
	cases := []struct {
		free, size int64
		share      float64
		run        bool
	}{
		{0, 100, 0, false},
		{4, 100, 0.04, false},
		{5, 100, 0.05, true},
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

// Test binaries carry no dependency versions in their build info, so the
// guard would always fall back to the copy; stand in the version a production
// build records (checked with `go version -m bin/ark`, 2026-11-04).
func init() {
	if bboltVersionOf() == "" {
		bboltVersionOf = func() string { return packBboltVersion }
	}
}

func indexKey(i int) string {
	return fmt.Sprintf("k%06d", i)
}

// fillIndex creates the bbolt index under dir with n keys of valSize bytes,
// then deletes every key whose index is not a multiple of keepEvery.
// fixtureFill is the fill fillIndex writes its pages at: above compactMinFill.
const fixtureFill = 0.9

func fillIndex(t *testing.T, dir string, n, valSize, keepEvery int) map[string][]byte {
	t.Helper()
	// A real microfts2 index underneath, as CompactDB always finds: its purge
	// step opens the file through microfts2 (R3834).
	fts, err := microfts2.Create(IndexPath(dir), microfts2.Options{})
	if err != nil {
		t.Fatal(err)
	}
	fts.Close()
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
		if err := b.ForEach(func(k, v []byte) error { // microfts2's own records
			kept[string(k)] = bytes.Clone(v)
			return nil
		}); err != nil {
			return err
		}
		b.FillPercent = fixtureFill // pages as full as a settled index's, so the fill check passes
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

// Test: test-Compact.md | CRC: crc-DB.md | R3818
func TestCompactSkipsWhenLittleFree(t *testing.T) {
	dir := t.TempDir()
	// Enough data that bbolt's few always-free pages are under 5% of the file.
	fillIndex(t, dir, 5000, 200, 1)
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
	if !strings.Contains(logged, "under the 5% threshold; skipping") {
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

// Test: test-Compact.md | CRC: crc-DB.md | R3744, R3820, R3821, R3822, R3823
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
	if !strings.Contains(logged, "; packing") || !strings.Contains(logged, "highest live page") {
		t.Errorf("did not pack and truncate; log:\n%s", logged)
	}
	if _, err := os.Stat(filepath.Join(dir, ".compact-tmp")); !os.IsNotExist(err) {
		t.Errorf("the copy's directory was made: %v", err)
	}
	checkBolt(t, dir, kept)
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

// checkBolt opens the index read-write (tx.Check needs the freelist), runs
// bbolt's consistency check, and compares every key with kept.
func checkBolt(t *testing.T, dir string, kept map[string][]byte) {
	t.Helper()
	db, err := bbolt.Open(IndexPath(dir), 0644, nil)
	if err != nil {
		t.Fatalf("open after compaction: %v", err)
	}
	defer db.Close()
	err = db.Update(func(tx *bbolt.Tx) error {
		for cerr := range tx.Check() {
			t.Errorf("tx.Check: %v", cerr)
		}
		b := tx.Bucket([]byte("fts"))
		if n := b.Stats().KeyN; n != len(kept) {
			t.Errorf("key count = %d, want %d", n, len(kept))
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

// TestCompactFallsBackToCopy: when the guard refuses, compaction copies
// instead and says why. R3819
// Test: test-Compact.md | CRC: crc-DB.md | R3819
func TestCompactFallsBackToCopy(t *testing.T) {
	dir := t.TempDir()
	kept := fillIndex(t, dir, 2000, 2000, 10)
	before, _ := os.Stat(IndexPath(dir))
	prev := bboltVersionOf
	bboltVersionOf = func() string { return "v9.9.9" }
	t.Cleanup(func() { bboltVersionOf = prev })
	out := captureLog(t)
	if err := CompactDB(dir); err != nil {
		t.Fatalf("CompactDB: %v", err)
	}
	logged := out.String()
	if !strings.Contains(logged, "bbolt v9.9.9, not "+packBboltVersion+": copying instead of packing") {
		t.Errorf("no fallback line; log:\n%s", logged)
	}
	if strings.Contains(logged, "highest live page") {
		t.Errorf("packed despite the guard; log:\n%s", logged)
	}
	after, _ := os.Stat(IndexPath(dir))
	if after.Size() >= before.Size() {
		t.Errorf("file did not shrink: %d → %d", before.Size(), after.Size())
	}
	checkBolt(t, dir, kept)
}

// TestCompactSurvivesLosingNewestMeta: truncation comes after the commit that
// rewrites the other meta slot, so with the newest meta unreadable bbolt's
// fallback slot still describes the short file. R3821, R3822
// Test: test-Compact.md | CRC: crc-DB.md | R3821, R3822
func TestCompactSurvivesLosingNewestMeta(t *testing.T) {
	dir := t.TempDir()
	kept := fillIndex(t, dir, 2000, 2000, 10)
	packTruncateStop = "after-truncate"
	t.Cleanup(func() { packTruncateStop = "" })
	captureLog(t)
	if err := CompactDB(dir); err != nil {
		t.Fatalf("CompactDB: %v", err)
	}
	metas, _, err := readMetas(IndexPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	newest := 0
	if metas[1].u64(metaTxid) > metas[0].u64(metaTxid) {
		newest = 1
	}
	// Lose the newest meta: flip a checksum byte, as a torn write would.
	f, err := os.OpenFile(IndexPath(dir), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	b := []byte{metas[newest].raw[metaChecksum] ^ 0xff}
	if _, err := f.WriteAt(b, metas[newest].offset+metaChecksum); err != nil {
		t.Fatal(err)
	}
	f.Close()
	checkBolt(t, dir, kept)
}

// TestMorePasses: passes continue while they pay, at most packMaxPasses. R3820
// Test: test-Compact.md | CRC: crc-DB.md | R3820
func TestMorePasses(t *testing.T) {
	cases := []struct {
		passes, before, after, total int
		want                         bool
	}{
		{1, 1000, 1100, 1000, true}, // a first pass that moved the page up
		{2, 1000, 860, 1000, true},  // lowered by 14%
		{2, 1000, 995, 1000, false}, // lowered by 0.5%
		{3, 1000, 500, 1000, false}, // the cap
	}
	for _, c := range cases {
		if got := morePasses(c.passes, c.before, c.after, c.total); got != c.want {
			t.Errorf("morePasses(%d, %d, %d, %d) = %v, want %v", c.passes, c.before, c.after, c.total, got, c.want)
		}
	}
}

// TestPackTruncateOrder: the commit that rewrites the other meta slot comes
// before the truncation, and marking the index clean comes last. On a small
// file a wrong order still opens cleanly, so the order is checked directly.
// Test: test-Compact.md | CRC: crc-DB.md | R3822
func TestPackTruncateOrder(t *testing.T) {
	dir := t.TempDir()
	fillIndex(t, dir, 2000, 2000, 10)
	var steps []string
	packTruncateStep = func(s string) { steps = append(steps, s) }
	t.Cleanup(func() { packTruncateStep = nil })
	captureLog(t)
	if err := CompactDB(dir); err != nil {
		t.Fatalf("CompactDB: %v", err)
	}
	if got := strings.Join(steps, " "); got != "meta commit truncate clean" {
		t.Errorf("steps %q, want %q", got, "meta commit truncate clean")
	}
}

// TestCompactPurgesDeadPostings: startup compaction purges removed chunks'
// postings first, and does so even when the savings check then skips the
// compaction itself.
// Test: test-Compact.md | CRC: crc-DB.md | R3834
func TestCompactPurgesDeadPostings(t *testing.T) {
	dir := t.TempDir()
	fillIndex(t, dir, 5000, 200, 1) // the skip test's fixture: little free space
	fts, err := microfts2.Open(IndexPath(dir), microfts2.Options{})
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, []byte("doomed purge text\n"), 0644); err != nil {
		t.Fatal(err)
	}
	fts.AddStrategyFunc("line", microfts2.LineChunkFunc)
	if _, err := fts.AddFile(src, "line"); err != nil {
		t.Fatal(err)
	}
	if err := fts.RemoveFile(src); err != nil {
		t.Fatal(err)
	}
	fts.Close()
	logged := captureLog(t)
	if err := CompactDB(dir); err != nil {
		t.Fatalf("CompactDB: %v", err)
	}
	if !strings.Contains(logged.String(), "purged 1 dead chunks") {
		t.Errorf("no purge line; log:\n%s", logged.String())
	}
	if !strings.Contains(logged.String(), "skipping") {
		t.Errorf("expected the savings check to skip; log:\n%s", logged.String())
	}
	fts, err = microfts2.Open(IndexPath(dir), microfts2.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer fts.Close()
	if st, err := fts.Purge(); err != nil || st.Dead != 0 {
		t.Errorf("dead set after CompactDB: %+v (%v), want empty", st, err)
	}
}

// TestCompactCopiesWhenPagesAreSparse: values shrunk in place leave pages
// nearly empty with no free pages to show for it; compaction notices the low
// fill and copies at 90%, keeping every key and value.
// Test: test-Compact.md | CRC: crc-DB.md | R3835, R3836
func TestCompactCopiesWhenPagesAreSparse(t *testing.T) {
	dir := t.TempDir()
	fillIndex(t, dir, 5000, 600, 1)
	db, err := bbolt.Open(IndexPath(dir), 0644, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = db.Update(func(tx *bbolt.Tx) error { // shrink every value in place, as the format-6 conversion did
		b := tx.Bucket([]byte("fts"))
		c := b.Cursor()
		for k, _ := c.Seek([]byte("k")); k != nil && k[0] == 'k'; k, _ = c.Next() {
			if err := b.Put(bytes.Clone(k), []byte("x")); err != nil {
				return err
			}
		}
		return nil
	})
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if bucket, fill, err := lowFillBucket(IndexPath(dir)); err != nil || bucket != "fts" {
		t.Fatalf("fixture: lowFillBucket = %q %.2f %v, want fts under %.0f%%", bucket, fill, err, compactMinFill*100)
	}
	want := map[string][]byte{}
	readAll(t, IndexPath(dir), want)
	before, _ := fileSize(IndexPath(dir))
	logged := captureLog(t)
	if err := CompactDB(dir); err != nil {
		t.Fatalf("CompactDB: %v", err)
	}
	if !strings.Contains(logged.String(), "copying at 90% fill") {
		t.Errorf("no low-fill copy line; log:\n%s", logged.String())
	}
	if strings.Contains(logged.String(), "packing") {
		t.Errorf("packed sparse pages instead of copying; log:\n%s", logged.String())
	}
	if after, _ := fileSize(IndexPath(dir)); after >= before {
		t.Errorf("file did not shrink: %d -> %d", before, after)
	}
	got := map[string][]byte{}
	readAll(t, IndexPath(dir), got)
	if len(got) != len(want) {
		t.Fatalf("keys after the copy: %d, want %d", len(got), len(want))
	}
	for k, v := range want {
		if !bytes.Equal(got[k], v) {
			t.Fatalf("key %q changed", k)
		}
	}
	if bucket, fill, _ := lowFillBucket(IndexPath(dir)); bucket != "" || fill < 0.8 {
		t.Errorf("after the copy: lowest fill %q %.2f, want every bucket near 90%%", bucket, fill)
	}
}

// readAll loads every key and value of the "fts" bucket into m.
func readAll(t *testing.T, path string, m map[string][]byte) {
	t.Helper()
	db, err := bbolt.Open(path, 0644, &bbolt.Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.View(func(tx *bbolt.Tx) error {
		return tx.Bucket([]byte("fts")).ForEach(func(k, v []byte) error {
			m[string(k)] = bytes.Clone(v)
			return nil
		})
	})
}

// putFill writes a compact_fill record claiming fills, stamped with the
// writing transaction's own id, as writeFillRecord stamps it.
func putFill(t *testing.T, path string, fills map[string]float64) {
	t.Helper()
	db, err := bbolt.Open(path, 0644, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.Update(func(tx *bbolt.Tx) error {
		ab, err := tx.CreateBucketIfNotExists(arkBucketName)
		if err != nil {
			return err
		}
		data, _ := json.Marshal(fillRecord{TxID: uint64(tx.ID()), Buckets: fills})
		return ab.Put(makeIKey(compactFillField), data)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestFillCheckTrustsOnlyACurrentRecord: the fill check takes compact_fill's
// fills while the transaction that wrote it is the file's latest, and walks
// the pages once anything has been written since.
// Test: test-Compact.md | CRC: crc-DB.md | R3839
func TestFillCheckTrustsOnlyACurrentRecord(t *testing.T) {
	dir := t.TempDir()
	fillIndex(t, dir, 5000, 200, 1) // pages about 90% full, over compactFillMinPages
	putFill(t, IndexPath(dir), map[string]float64{"fts": 0.10})
	if b, f, err := lowFillBucket(IndexPath(dir)); err != nil || b != "fts" || f != 0.10 {
		t.Errorf("current record: got %q %.2f %v, want the record's fts 0.10", b, f, err)
	}
	db, err := bbolt.Open(IndexPath(dir), 0644, nil)
	if err != nil {
		t.Fatal(err)
	}
	db.Update(func(tx *bbolt.Tx) error { return tx.Bucket([]byte("fts")).Put([]byte("later"), []byte("write")) })
	db.Close()
	if b, f, err := lowFillBucket(IndexPath(dir)); err != nil || b != "" {
		t.Errorf("stale record: got %q %.2f %v, want the walked fills, none under the threshold", b, f, err)
	}
}

// TestCloseWritesFillRecord: closing the DB records each bucket's fill with
// the id of the transaction that wrote it, so the next fill check can trust it.
// Test: test-Compact.md | CRC: crc-DB.md | R3838
func TestCloseWritesFillRecord(t *testing.T) {
	dir := initIndexDB(t)
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := bbolt.Open(IndexPath(dir), 0644, &bbolt.Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.View(func(tx *bbolt.Tx) error {
		var rec fillRecord
		v := tx.Bucket(arkBucketName).Get(makeIKey(compactFillField))
		if v == nil || json.Unmarshal(v, &rec) != nil {
			t.Fatalf("no compact_fill record after Close: %q", v)
		}
		if rec.TxID != uint64(tx.ID()) {
			t.Errorf("record txid %d, file's latest %d", rec.TxID, tx.ID())
		}
		if len(rec.Buckets) != 0 { // a fresh index's buckets are too small to count
			t.Errorf("fresh index recorded fills %+v, want none under %d pages", rec.Buckets, compactFillMinPages)
		}
		return nil
	})
}

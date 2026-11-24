package ark

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/zot/microfts2"
	"go.etcd.io/bbolt"
)

// txid is the store's current transaction id; every write commit adds one.
func txid(t *testing.T, s *Store) int {
	t.Helper()
	var id int
	err := s.bolt.View(func(tx *bbolt.Tx) error {
		id = int(tx.ID())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Test: test-UnresolvedBatch.md | CRC: crc-Store.md | R3762
func TestSyncUnresolvedOneTransactionOnlyChanges(t *testing.T) {
	s := testStore(t)
	recs := []UnresolvedRecord{
		{Path: "/src/a.bin", Dir: "/src", Reason: UnresolvedReasonUncovered},
		{Path: "/src/b.bin", Dir: "/src", Reason: UnresolvedReasonUncovered},
		{Path: "/src/c.bin", Dir: "/src", Reason: UnresolvedReasonUncovered},
	}

	before := txid(t, s)
	n, err := s.SyncUnresolved(recs)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 || txid(t, s)-before != 1 {
		t.Fatalf("first sync wrote %d in %d transactions, want 3 in 1", n, txid(t, s)-before)
	}
	firstSeen := map[string]int64{}
	stored, err := s.ListUnresolved()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range stored {
		firstSeen[r.Path] = r.FirstSeen
	}

	before = txid(t, s)
	n, err = s.SyncUnresolved(recs)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 || txid(t, s) != before {
		t.Fatalf("unchanged sync wrote %d in %d transactions, want 0 in 0", n, txid(t, s)-before)
	}

	changed := append([]UnresolvedRecord(nil), recs...)
	changed[1].Reason = UnresolvedReasonUnindexable
	n, err = s.SyncUnresolved(changed)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("changed sync wrote %d, want 1", n)
	}
	stored, err = s.ListUnresolved()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range stored {
		if r.FirstSeen != firstSeen[r.Path] {
			t.Errorf("%s: FirstSeen %d, want the original %d", r.Path, r.FirstSeen, firstSeen[r.Path])
		}
		if r.Path == "/src/b.bin" && r.Reason != UnresolvedReasonUnindexable {
			t.Errorf("b.bin reason %q, want unindexable", r.Reason)
		}
	}
}

// Test: test-UnresolvedBatch.md | CRC: crc-Store.md | R3763
func TestCleanUnresolvedOneTransaction(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	live := filepath.Join(dir, "live.bin")
	if err := os.WriteFile(live, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	recs := []UnresolvedRecord{{Path: live, Dir: dir, Reason: UnresolvedReasonUncovered}}
	for _, name := range []string{"gone1.bin", "gone2.bin", "gone3.bin"} {
		recs = append(recs, UnresolvedRecord{Path: filepath.Join(dir, name), Dir: dir, Reason: UnresolvedReasonUncovered})
	}
	if _, err := s.SyncUnresolved(recs); err != nil {
		t.Fatal(err)
	}

	before := txid(t, s)
	if err := s.CleanUnresolved(); err != nil {
		t.Fatal(err)
	}
	if d := txid(t, s) - before; d != 1 {
		t.Fatalf("CleanUnresolved used %d write transactions, want 1", d)
	}
	stored, err := s.ListUnresolved()
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 1 || stored[0].Path != live {
		t.Fatalf("after clean: %+v, want only %s", stored, live)
	}

	before = txid(t, s)
	if err := s.CleanUnresolved(); err != nil {
		t.Fatal(err)
	}
	if d := txid(t, s) - before; d != 0 {
		t.Errorf("clean with nothing dead used %d write transactions, want 0", d)
	}
}

// Test: test-UnresolvedBatch.md | CRC: crc-DB.md | R3766
func TestScanStoresUnresolvedInOneTransaction(t *testing.T) {
	src := t.TempDir()
	const n = 50
	for i := 0; i < n; i++ {
		if err := os.WriteFile(filepath.Join(src, fmt.Sprintf("blob-%02d.bin", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dbPath := filepath.Join(t.TempDir(), "db")
	if err := os.MkdirAll(dbPath, 0o755); err != nil {
		t.Fatal(err)
	}
	fts, err := microfts2.Create(IndexPath(dbPath), microfts2.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fts.Close() })
	store, err := OpenStore(fts.DB())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{Sources: []Source{{Dir: src}}}
	db := &DB{fts: fts, store: store, cfg: fixedConfig(cfg), dbPath: dbPath,
		scanner: NewScanner(cfg, &Matcher{}, fts, NewEmptyFiles())}

	before := txid(t, store)
	if _, err := db.Scan(); err != nil {
		t.Fatal(err)
	}
	stored, err := store.ListUnresolved()
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != n {
		t.Fatalf("first scan stored %d unresolved records, want %d", len(stored), n)
	}
	if d := txid(t, store) - before; d >= n {
		t.Fatalf("first scan used %d write transactions for %d unresolved files: one per file", d, n)
	}

	before = txid(t, store)
	if _, err := db.Scan(); err != nil {
		t.Fatal(err)
	}
	if d := txid(t, store) - before; d != 0 {
		t.Errorf("unchanged rescan used %d write transactions, want 0", d)
	}
}

package ark

// CRC: crc-DB.md | Test: test-BoltStats.md | R3816

import (
	"fmt"
	"strings"
	"testing"
)

// TestStatusDBBoltShowsPinnedPages: a read transaction held across a write
// shows as an open transaction, and the pages the write freed as pending. R3816
func TestStatusDBBoltShowsPinnedPages(t *testing.T) {
	_, db := setupRecall(t)
	var b strings.Builder
	for i := range 400 {
		fmt.Fprintf(&b, "line %d with some distinct words zeta%d omega%d\n", i, i, i*7)
	}
	_, fp := indexLine(t, db, "big.md", b.String())

	reader, err := db.fts.DB().Begin(false)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.indexer.RemoveFile(fp); err != nil {
		reader.Rollback()
		t.Fatal(err)
	}
	held, err := db.StatusDB()
	if err != nil {
		reader.Rollback()
		t.Fatal(err)
	}
	if held.Bolt == nil {
		reader.Rollback()
		t.Fatal("StatusDB returned no bbolt counters")
	}
	if held.Bolt.OpenReadTxns < 1 || held.Bolt.PendingPages < 1 {
		t.Errorf("with a reader held across the removal: %+v, want an open read transaction and pending pages", *held.Bolt)
	}
	if err := reader.Rollback(); err != nil {
		t.Fatal(err)
	}
	after, err := db.StatusDB()
	if err != nil {
		t.Fatal(err)
	}
	if after.Bolt.OpenReadTxns != 0 {
		t.Errorf("after the reader closed: %d open read transactions, want 0", after.Bolt.OpenReadTxns)
	}
}

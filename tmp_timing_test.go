package ark

// CRC: crc-DB.md | Test: test-TmpTiming.md | R4036

import (
	"strings"
	"testing"
)

// bigTmpDoc is a markdown document large enough that writing it holds the
// caller well past tmpSlowWrite (about 100 ms on the Deck, measured 2026-11-24).
func bigTmpDoc() []byte {
	var b strings.Builder
	for b.Len() < 200_000 {
		b.WriteString("- @recall-candidate: chunk  the orchard pears and the apple harvest note about pruning in spring\n")
	}
	return []byte(b.String())
}

// R4036: a tmp write that holds its caller 5 ms or more logs one line naming the
// operation, path, size and the four phases. Invisible when violated: nothing
// else reports a slow tmp write.
func TestTmpSlowWriteIsLogged(t *testing.T) {
	db, _ := newAddTestDB(t)
	buf := captureLog(t)
	if err := SyncVoid(db, func(db *DB) error {
		_, err := db.AddTmpFile("tmp://probe/big.md", "markdown", bigTmpDoc())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "tmp: slow write add tmp://probe/big.md") ||
		!strings.Contains(out, "(index ") || !strings.Contains(out, "publish ") {
		t.Fatalf("a 200 KB tmp write logged %q; want a slow-write line naming op, path and phases", out)
	}
}

// R4036: a small tmp write logs nothing, so the line stays rare; its timing still
// reaches the hook with the index phase counted.
func TestTmpFastWriteIsQuiet(t *testing.T) {
	db, _ := newAddTestDB(t)
	buf := captureLog(t)
	var got []tmpTiming
	db.tmpTimingHook = func(tm tmpTiming) { got = append(got, tm) }
	if err := SyncVoid(db, func(db *DB) error {
		_, err := db.AddTmpFile("tmp://probe/small.md", "markdown", []byte("@status: open  \n"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "tmp: slow write") {
		t.Fatalf("a tiny tmp write was logged as slow: %q", buf.String())
	}
	if len(got) != 1 || got[0].op != "add" || got[0].phase[tmpPhaseIndex] <= 0 || got[0].total() < got[0].phase[tmpPhaseIndex] {
		t.Fatalf("hook got %+v; want one add timing with its index phase counted", got)
	}
}

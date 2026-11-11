package ark

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zot/microfts2"
	"go.etcd.io/bbolt"
)

func initIndexDB(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := Init(dir, InitOpts{}); err != nil {
		t.Fatal(err)
	}
	return dir
}

// stubCheck replaces the child-process check for one test and records calls.
func stubCheck(t *testing.T, code int, started bool) *int {
	t.Helper()
	calls := 0
	prev := checkIndex
	checkIndex = func(string) (int, string, bool) {
		calls++
		return code, "stub", started
	}
	t.Cleanup(func() { checkIndex = prev })
	return &calls
}

// Test: test-IndexDurability.md | CRC: crc-DB.md | R3767, R3768, R3769, R3770
func TestIndexStateLifecycle(t *testing.T) {
	dir := initIndexDB(t)
	stubCheck(t, CheckIndexSound, true)
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !db.fts.DB().NoSync {
		t.Errorf("index opened without NoSync")
	}
	if got := readIndexState(dir); got != indexStateDirty {
		t.Errorf("state while open = %q, want %q", got, indexStateDirty)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if got := readIndexState(dir); got != indexStateClean {
		t.Errorf("state after close = %q, want %q", got, indexStateClean)
	}
}

// Test: test-IndexDurability.md | CRC: crc-DB.md | R3771, R3772, R3774, R3775
func TestEnsureIndexSoundOutcomes(t *testing.T) {
	t.Run("no state file means no check", func(t *testing.T) {
		dir := initIndexDB(t)
		os.Remove(indexStatePath(dir))
		calls := stubCheck(t, CheckIndexDamaged, true)
		if err := EnsureIndexSound(dir); err != nil {
			t.Fatal(err)
		}
		if *calls != 0 {
			t.Errorf("checked %d times with no state file, want 0", *calls)
		}
	})
	for _, c := range []struct {
		name      string
		code      int
		started   bool
		wantState string
	}{
		{"sound becomes clean", CheckIndexSound, true, indexStateClean},
		{"busy changes nothing", CheckIndexBusy, true, indexStateDirty},
		{"unstarted changes nothing", 0, false, indexStateDirty},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := initIndexDB(t)
			markIndexDirty(dir)
			before, _ := os.Stat(IndexPath(dir))
			stubCheck(t, c.code, c.started)
			if err := EnsureIndexSound(dir); err != nil {
				t.Fatal(err)
			}
			if got := readIndexState(dir); got != c.wantState {
				t.Errorf("state = %q, want %q", got, c.wantState)
			}
			if _, err := os.Stat(IndexPath(dir) + corruptIndexSuffix); !os.IsNotExist(err) {
				t.Errorf("index was moved aside on a %q check", c.name)
			}
			after, err := os.Stat(IndexPath(dir))
			if err != nil || !os.SameFile(before, after) {
				t.Errorf("index file replaced on a %q check", c.name)
			}
		})
	}
	t.Run("damaged is moved aside and rebuilt empty", func(t *testing.T) {
		dir := initIndexDB(t)
		markIndexDirty(dir)
		stubCheck(t, CheckIndexDamaged, true)
		if err := EnsureIndexSound(dir); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(IndexPath(dir) + corruptIndexSuffix); err != nil {
			t.Errorf("damaged index not kept as %s: %v", corruptIndexSuffix, err)
		}
		if got := readIndexState(dir); got != indexStateClean {
			t.Errorf("state after rebuild = %q, want clean", got)
		}
		db, err := Open(dir)
		if err != nil {
			t.Fatalf("rebuilt index does not open: %v", err)
		}
		db.Close()
	})
}

// Test: test-IndexDurability.md | CRC: crc-DB.md | R3773
func TestCheckIndexFile(t *testing.T) {
	dir := initIndexDB(t)
	idx := IndexPath(dir)
	if code, err := CheckIndexFile(idx); code != CheckIndexSound {
		t.Fatalf("sound index: exit %d (%v), want %d", code, err, CheckIndexSound)
	}

	held, err := bbolt.Open(idx, 0644, nil)
	if err != nil {
		t.Fatal(err)
	}
	code, _ := CheckIndexFile(idx)
	held.Close()
	if code != CheckIndexBusy {
		t.Errorf("index held by another open: exit %d, want %d", code, CheckIndexBusy)
	}

	junk := filepath.Join(t.TempDir(), "junk.db")
	if err := os.WriteFile(junk, make([]byte, 8192), 0644); err != nil {
		t.Fatal(err)
	}
	if code, _ := CheckIndexFile(junk); code != CheckIndexDamaged {
		t.Errorf("garbage file: exit %d, want %d", code, CheckIndexDamaged)
	}
}

// Test: test-IndexDurability.md | CRC: crc-DB.md | R3779, R3780
func TestCloseWithWriteInFlight(t *testing.T) {
	dir := initIndexDB(t)
	stubCheck(t, CheckIndexSound, true)
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// R3871: the write outlives the drain's limit, the case where a write's
	// completion can still arrive after the actor stops (R3780).
	db.drainLimit = 100 * time.Millisecond
	release, started := make(chan struct{}), make(chan struct{})
	finished := make(chan struct{})
	SyncVoid(db, func(db *DB) error {
		db.enqueueWrite(func(_ *microfts2.DB) {
			close(started)
			<-release // still running when Close happens
		})
		return nil
	})
	<-started
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	go func() {
		close(release) // the write finishes after the close and reports back
		time.Sleep(200 * time.Millisecond)
		close(finished)
	}()
	<-finished
	if got := readIndexState(dir); got != indexStateClean {
		t.Errorf("state = %q after closing with a write in flight, want clean", got)
	}
}

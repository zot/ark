package ark

// Index durability (specs/index-durability.md). The index is derived data, so
// it is opened with bbolt's NoSync: commits reach the OS file cache without a
// disk sync, which cost 17.5 ms per commit on the Windows test VM. A commanded
// shutdown is safe without the syncs, since bbolt writes a commit's data pages
// before its meta page and an orderly shutdown flushes the cache. A power cut
// or OS crash is not, so `index-state` records whether the index was left in
// a known-good state, and a dirty one is checked, and rebuilt if damaged,
// before anything reads it.

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"go.etcd.io/bbolt"
	berrors "go.etcd.io/bbolt/errors"
)

const (
	indexStateFile  = "index-state"
	indexStateDirty = "dirty"
	indexStateClean = "clean"

	// Exit codes of `ark _check-index`. A Go panic exits with 2, and a panic
	// is one way bbolt reports damage, so "busy" must not be 2. R3773
	CheckIndexSound   = 0
	CheckIndexDamaged = 1
	CheckIndexBusy    = 3

	checkIndexLockTimeout = time.Second
	corruptIndexSuffix    = ".corrupt"
)

// checkIndex runs the soundness check on an index file and returns the
// checker's exit code; started is false when the check could not be run at
// all. A variable so tests can stand in for the child process.
// CRC: crc-DB.md | R3772
var checkIndex = checkIndexInChild

// checkIndexInChild runs `ark _check-index PATH` in a child process: bbolt
// reports some damage by panicking in a goroutine of its own, which this
// process could not recover from. R3772
func checkIndexInChild(indexPath string) (code int, detail string, started bool) {
	self, err := os.Executable()
	if err != nil {
		return 0, err.Error(), false
	}
	// Under `go test` the executable is the test binary, which would ignore
	// `_check-index` and run the whole suite again; check in-process there.
	if base := strings.TrimSuffix(filepath.Base(self), ".exe"); strings.HasSuffix(base, ".test") {
		code, err := CheckIndexFile(indexPath)
		if err != nil {
			return code, err.Error(), true
		}
		return code, "", true
	}
	out, err := hiddenCommand(self, "_check-index", indexPath).CombinedOutput()
	if err == nil {
		return CheckIndexSound, "", true
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return 0, err.Error(), false
	}
	return exit.ExitCode(), firstLine(string(out)), true
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func indexStatePath(dbPath string) string { return filepath.Join(dbPath, indexStateFile) }

// readIndexState returns the recorded state; a missing file is clean. R3771
// CRC: crc-DB.md | R3771
func readIndexState(dbPath string) string {
	data, err := os.ReadFile(indexStatePath(dbPath))
	if err != nil {
		return indexStateClean
	}
	return strings.TrimSpace(string(data))
}

// writeIndexState rewrites the state file's contents in place, syncing it
// when asked. The file is rewritten rather than created and deleted: a
// directory change would need a directory sync, which Windows does not offer.
func writeIndexState(dbPath, state string, sync bool) error {
	f, err := os.OpenFile(indexStatePath(dbPath), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(state + "\n"); err != nil {
		f.Close()
		return err
	}
	if sync {
		if err := f.Sync(); err != nil {
			f.Close()
			return err
		}
	}
	return f.Close()
}

// markIndexDirty records that the index is about to be written without
// syncs, and syncs that record before any index write can reach the disk.
// CRC: crc-DB.md | R3769
func markIndexDirty(dbPath string) error {
	return writeIndexState(dbPath, indexStateDirty, true)
}

// markIndexClean records a clean close; it needs no sync, since losing it
// only costs the next start an unneeded check. R3770
// CRC: crc-DB.md | R3770
func markIndexClean(dbPath string) error {
	return writeIndexState(dbPath, indexStateClean, false)
}

// EnsureIndexSound checks an index left dirty by an unclean stop, before
// anything reads it, and replaces a damaged one with a new empty index built
// from the existing ark.toml, so the next reconcile indexes every file again.
// A busy index (another process holds it) or a check that could not run is
// evidence of nothing and changes nothing.
// CRC: crc-DB.md | R3772, R3774, R3775
func EnsureIndexSound(dbPath string) error {
	if readIndexState(dbPath) != indexStateDirty {
		return nil
	}
	idx := IndexPath(dbPath)
	if _, err := os.Stat(idx); err != nil {
		return markIndexClean(dbPath)
	}
	start := time.Now()
	code, detail, started := checkIndex(idx)
	switch {
	case !started:
		log.Printf("index: not checked after an unclean stop: %s", detail)
		return nil
	case code == CheckIndexBusy:
		return nil // a running process holds it; dirty is its normal state
	case code == CheckIndexSound:
		log.Printf("index: sound after an unclean stop (checked in %v)", time.Since(start).Round(time.Millisecond))
		return markIndexClean(dbPath)
	}
	// Any other exit is damage (a panic ends the child with a code of its own).
	corrupt := idx + corruptIndexSuffix
	log.Printf("index: damaged after an unclean stop (check exit %d: %s); moving it to %s and rebuilding", code, detail, corrupt)
	if err := os.Remove(corrupt); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove old %s: %w", corrupt, err)
	}
	if err := os.Rename(idx, corrupt); err != nil {
		return fmt.Errorf("move damaged index aside: %w", err)
	}
	if err := Init(dbPath, InitOpts{}); err != nil {
		return fmt.Errorf("recreate index: %w", err)
	}
	return markIndexClean(dbPath)
}

// CheckIndexFile is `ark _check-index`'s body: open the index read-only with
// a short lock timeout and run bbolt's consistency check. It returns
// CheckIndexBusy when another process holds the index. Damage that bbolt
// reports by panicking ends the process, which the parent also reads as
// damage.
// CRC: crc-DB.md | R3773
func CheckIndexFile(indexPath string) (int, error) {
	db, err := bbolt.Open(indexPath, 0644, &bbolt.Options{ReadOnly: true, Timeout: checkIndexLockTimeout})
	if errors.Is(err, berrors.ErrTimeout) {
		return CheckIndexBusy, err
	}
	if err != nil {
		return CheckIndexDamaged, err
	}
	defer db.Close()
	var problems []string
	err = db.View(func(tx *bbolt.Tx) error {
		for e := range tx.Check() {
			problems = append(problems, e.Error())
		}
		return nil
	})
	if err != nil {
		return CheckIndexDamaged, err
	}
	if len(problems) > 0 {
		return CheckIndexDamaged, fmt.Errorf("%d problems; first: %s", len(problems), problems[0])
	}
	return CheckIndexSound, nil
}

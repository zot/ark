package ark

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"go.etcd.io/bbolt"
)

// compactTxMaxSize bounds each write transaction of the compaction copy.
// bbolt.Compact with 0 copies the whole database in one transaction, whose
// dirty pages stay in the Go heap until commit, so the peak heap tracks the
// database size. Committing every compactTxMaxSize bytes keeps it bounded.
// R3747
const compactTxMaxSize = 64 << 20

// compactMinSavings is the estimated saving, as a share of the file, below
// which the copy is skipped: copying a 1.6 GB index costs about a minute
// (measured 2026-11-02), so it is made only when expected to pay. R3745
const compactMinSavings = 0.15

// compactDecision estimates the saving from free-page bytes over the file
// size and says whether it reaches compactMinSavings.
// CRC: crc-DB.md | R3744, R3745
func compactDecision(free, size int64) (share float64, run bool) {
	if size <= 0 {
		return 0, false
	}
	share = float64(free) / float64(size)
	return share, share >= compactMinSavings
}

// CRC: crc-DB.md | R2087, R2088, R2981, R3744, R3745, R3746, R3747, R3748
//
// CompactDB rewrites the bbolt index at IndexPath(dbPath) using
// bbolt.Compact, which copies every key/value into a fresh file and so drops
// the free pages bbolt does not reclaim in place. It first estimates the
// saving from the freelist and skips the copy when it is under
// compactMinSavings. A copy that ran replaces the live file whenever it is
// smaller. Must run before the file is opened by microfts2/store. Failure is
// logged and ignored — startup continues with the uncompacted DB.
func CompactDB(dbPath string) error {
	live := IndexPath(dbPath)
	oldSize, err := fileSize(live)
	if err != nil {
		return nil // nothing to compact yet (fresh install)
	}

	// A read-only open loads the freelist only when asked, and Stats().FreeAlloc
	// is filled in by a write commit, so the free bytes come from the page
	// count the load sets.
	src, err := bbolt.Open(live, 0644, &bbolt.Options{ReadOnly: true, PreLoadFreelist: true})
	if err != nil {
		return fmt.Errorf("open live db: %w", err)
	}
	// Close is idempotent: the deferred call covers early returns, and the
	// explicit one after the copy releases src before the rename.
	defer src.Close()
	free := int64(src.Stats().FreePageN) * int64(src.Info().PageSize)
	share, run := compactDecision(free, oldSize)
	if !run {
		log.Printf("compact: %s free of %s (%.1f%%), under the %.0f%% threshold; skipping",
			formatBytesInternal(free), formatBytesInternal(oldSize), share*100, compactMinSavings*100)
		return nil
	}
	log.Printf("compact: %s free of %s (%.1f%%); compacting",
		formatBytesInternal(free), formatBytesInternal(oldSize), share*100)

	compactDir := filepath.Join(dbPath, ".compact-tmp")
	if err := os.RemoveAll(compactDir); err != nil {
		return fmt.Errorf("clear compact dir: %w", err)
	}
	if err := os.MkdirAll(compactDir, 0755); err != nil {
		return fmt.Errorf("create compact dir: %w", err)
	}
	defer os.RemoveAll(compactDir)

	compacted := filepath.Join(compactDir, IndexFileName)
	dst, err := bbolt.Open(compacted, 0644, nil)
	if err != nil {
		return fmt.Errorf("open compact db: %w", err)
	}
	err = bbolt.Compact(dst, src, compactTxMaxSize)
	dst.Close()
	src.Close()
	if err != nil {
		return fmt.Errorf("compact: %w", err)
	}

	newSize, err := fileSize(compacted)
	if err != nil {
		return fmt.Errorf("stat compacted db: %w", err)
	}
	actual := 1 - float64(newSize)/float64(oldSize)
	log.Printf("compacting ark: %s → %s (estimated %.1f%%, actual %.1f%%)",
		formatBytesInternal(oldSize), formatBytesInternal(newSize), share*100, actual*100)
	if newSize >= oldSize {
		return nil
	}

	// bbolt is a single file with no lock sidecar; both files live under
	// dbPath, so the rename is atomic on the same filesystem.
	if err := os.Rename(compacted, live); err != nil {
		return fmt.Errorf("rename compacted db: %w", err)
	}
	return nil
}

func fileSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// formatBytesInternal mirrors cmd/ark/main.go's formatBytes for log
// output without depending on the cmd package.
func formatBytesInternal(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(b)/float64(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(b)/float64(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(b)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

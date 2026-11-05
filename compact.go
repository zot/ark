package ark

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/zot/microfts2"
	"go.etcd.io/bbolt"
)

// compactTxMaxSize bounds each write transaction of the fallback copy.
// bbolt.Compact with 0 copies the whole database in one transaction, whose
// dirty pages stay in the Go heap until commit, so the peak heap tracks the
// database size. Committing every compactTxMaxSize bytes keeps it bounded.
// R3819
const compactTxMaxSize = 64 << 20

// compactMinSavings is the estimated saving, as a share of the file, below
// which compaction is skipped. It was 15% while compaction meant a minute-long
// copy; packing and truncating costs seconds (measured 2026-11-04). R3818
const compactMinSavings = 0.05

const (
	purgeOpenTimeout = time.Second // the server is not running yet; the lock is free or held by a stale peer
	packBatchKeys    = 2000        // keys rewritten per packing transaction (R3820)
	packMaxPasses    = 3           // packing passes at most (R3820)
	packMinGain      = 0.01        // a pass must lower the highest live page by this share of the pages to earn another (R3820)
	packBboltVersion = "v1.5.0"    // the bbolt the hand-written meta edit was last checked against (R3819); written for v1.4.3
	boltMagic        = 0xED0CDAED
	boltVersion      = 2
	boltMetaOffset   = 16                 // the meta struct follows the 16-byte page header
	boltMetaSumLen   = 56                 // bytes of the meta the checksum covers (all before the checksum)
	boltNoFreelist   = ^uint64(0)         // bbolt's PgidNoFreelist: rebuild the freelist at open
	boltDep          = "go.etcd.io/bbolt" // module path in the build info
)

// Offsets of the meta fields this edit reads or writes, within the meta struct.
const (
	metaMagic    = 0
	metaVersion  = 4
	metaPageSize = 8
	metaFreelist = 32
	metaPgid     = 40
	metaTxid     = 48
	metaChecksum = 56
)

// bboltVersionOf reports the bbolt version this binary was built with; a var
// so a test can stand in for another version. R3819
var bboltVersionOf = func() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, d := range info.Deps {
			if d.Path == boltDep {
				if d.Replace != nil {
					return d.Replace.Version
				}
				return d.Version
			}
		}
	}
	return ""
}

// packTruncateStop ends packTruncate early after the named step, standing in
// for a crash in tests: "after-meta" or "after-truncate". Empty in production.
var packTruncateStop string

// packTruncateStep is called after each crash-relevant step of packTruncate
// ("meta", "commit", "truncate", "clean"), so a test can check their order,
// which nothing else observes on a small file. Nil in production.
var packTruncateStep func(step string)

func packStep(step string) {
	if packTruncateStep != nil {
		packTruncateStep(step)
	}
}

// compactDecision estimates the saving from free-page bytes over the file
// size and says whether it reaches compactMinSavings.
// CRC: crc-DB.md | R3744, R3818
func compactDecision(free, size int64) (share float64, run bool) {
	if size <= 0 {
		return 0, false
	}
	share = float64(free) / float64(size)
	return share, share >= compactMinSavings
}

// morePasses says whether packing should run another pass: always after the
// first (one pass can move the highest live page up, since a transaction
// cannot reuse the pages it freed until it commits), never after
// packMaxPasses, and otherwise while the last pass lowered the highest live
// page by at least packMinGain of the pages.
// CRC: crc-DB.md | R3820
func morePasses(passes, before, after, total int) bool {
	if passes >= packMaxPasses {
		return false
	}
	if passes <= 1 {
		return true
	}
	return float64(before-after) >= packMinGain*float64(total)
}

// CRC: crc-DB.md | R2088, R2981, R3744, R3818, R3819, R3823
//
// CompactDB gives the bbolt index at IndexPath(dbPath) back its free space. It
// estimates the saving from the freelist and skips under compactMinSavings;
// otherwise it packs and truncates the file, or, when packTruncateSupported
// refuses, copies it with bbolt.Compact as before. Must run before the file is
// opened by microfts2/store. Failure is logged and ignored by the caller:
// startup continues with the uncompacted DB.
func CompactDB(dbPath string) error {
	live := IndexPath(dbPath)
	oldSize, err := fileSize(live)
	if err != nil {
		return nil // nothing to compact yet (fresh install)
	}
	if err := purgeDeadPostings(live); err != nil {
		return err
	}
	free, err := freeBytes(live)
	if err != nil {
		return err
	}
	share, run := compactDecision(free, oldSize)
	if !run {
		log.Printf("compact: %s free of %s (%.1f%%), under the %.0f%% threshold; skipping",
			formatBytesInternal(free), formatBytesInternal(oldSize), share*100, compactMinSavings*100)
		return nil
	}
	if ok, why := packTruncateSupported(live); !ok {
		log.Printf("compact: %s free of %s (%.1f%%); %s: copying instead of packing",
			formatBytesInternal(free), formatBytesInternal(oldSize), share*100, why)
		return copyCompact(dbPath, share, oldSize)
	}
	log.Printf("compact: %s free of %s (%.1f%%); packing",
		formatBytesInternal(free), formatBytesInternal(oldSize), share*100)
	return packTruncate(dbPath, share, oldSize)
}

// purgeDeadPostings drops removed chunks' postings through microfts2's Purge,
// before the estimate, since the pages it frees are part of what compaction can
// reclaim. It runs even when compaction is then skipped; with nothing dead,
// Purge writes nothing and this logs nothing.
// CRC: crc-DB.md | R3834
func purgeDeadPostings(live string) error {
	fts, err := microfts2.Open(live, microfts2.Options{Timeout: purgeOpenTimeout})
	if err != nil {
		return fmt.Errorf("open for purge: %w", err)
	}
	st, err := fts.Purge()
	if cerr := fts.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("purge: %w", err)
	}
	if st.Dead > 0 {
		log.Printf("compact: purged %d dead chunks: %d postings from %d trigram records",
			st.Dead, st.Postings, st.Lists)
	}
	return nil
}

// freeBytes reads the freelist's free-page bytes. A read-only open loads the
// freelist only when asked, and Stats().FreeAlloc is filled in by a write
// commit, so the bytes come from the page count the load sets. R3744
func freeBytes(live string) (int64, error) {
	src, err := bbolt.Open(live, 0644, &bbolt.Options{ReadOnly: true, PreLoadFreelist: true})
	if err != nil {
		return 0, fmt.Errorf("open live db: %w", err)
	}
	defer src.Close()
	return int64(src.Stats().FreePageN) * int64(src.Info().PageSize), nil
}

// packTruncateSupported says whether the hand-written meta edit can be trusted
// on this file: the binary's bbolt is the version it was written against, and
// both meta pages carry bbolt's magic and format version. Otherwise it names
// why not.
// CRC: crc-DB.md | R3819
func packTruncateSupported(live string) (bool, string) {
	if v := bboltVersionOf(); v != packBboltVersion {
		return false, fmt.Sprintf("bbolt %s, not %s", v, packBboltVersion)
	}
	if _, _, err := readMetas(live); err != nil {
		return false, err.Error()
	}
	return true, ""
}

// boltMeta is one meta page: where it sits and its raw meta struct.
type boltMeta struct {
	offset int64
	raw    []byte // the meta struct, boltMetaSumLen+8 bytes
}

func (m boltMeta) u32(off int) uint32 { return binary.LittleEndian.Uint32(m.raw[off:]) }
func (m boltMeta) u64(off int) uint64 { return binary.LittleEndian.Uint64(m.raw[off:]) }
func (m boltMeta) valid() bool {
	h := fnv.New64a()
	h.Write(m.raw[:boltMetaSumLen])
	return m.u32(metaMagic) == boltMagic && m.u32(metaVersion) == boltVersion && h.Sum64() == m.u64(metaChecksum)
}

// readMetas reads both meta pages and the page size, refusing a file whose
// metas do not look like this bbolt's.
func readMetas(live string) ([2]boltMeta, int, error) {
	var metas [2]boltMeta
	f, err := os.Open(live)
	if err != nil {
		return metas, 0, err
	}
	defer f.Close()
	first := make([]byte, boltMetaOffset+boltMetaSumLen+8)
	if _, err := f.ReadAt(first, 0); err != nil {
		return metas, 0, fmt.Errorf("read meta: %w", err)
	}
	pageSize := int(binary.LittleEndian.Uint32(first[boltMetaOffset+metaPageSize:]))
	if pageSize < 1024 || pageSize&(pageSize-1) != 0 {
		return metas, 0, fmt.Errorf("meta page size %d is not one this edit knows", pageSize)
	}
	for i := range metas {
		off := int64(i*pageSize + boltMetaOffset)
		raw := make([]byte, boltMetaSumLen+8)
		if _, err := f.ReadAt(raw, off); err != nil {
			return metas, 0, fmt.Errorf("read meta %d: %w", i, err)
		}
		metas[i] = boltMeta{offset: off, raw: raw}
		if m := metas[i]; m.u32(metaMagic) != boltMagic || m.u32(metaVersion) != boltVersion {
			return metas, 0, fmt.Errorf("meta %d is not bbolt format %d", i, boltVersion)
		}
	}
	return metas, pageSize, nil
}

// packTruncate packs the file and cuts off its free tail. Truncation is the
// last step, after a commit has rewritten the second meta slot, so a crash at
// any point leaves a file whose metas fit it; the index is marked dirty
// throughout, so the next start checks it.
// CRC: crc-DB.md | R3820, R3821, R3822, R3823
func packTruncate(dbPath string, share float64, oldSize int64) error {
	live := IndexPath(dbPath)
	if err := markIndexDirty(dbPath); err != nil { // R3820
		return err
	}
	db, err := bbolt.Open(live, 0644, &bbolt.Options{FreelistType: bbolt.FreelistArrayType, NoSync: true})
	if err != nil {
		return fmt.Errorf("open for packing: %w", err)
	}
	high, total, err := highestLivePage(db)
	if err != nil {
		db.Close()
		return err
	}
	first, passes := high, 0
	for {
		if err := packIndex(db); err != nil {
			db.Close()
			return err
		}
		passes++
		before := high
		if high, total, err = highestLivePage(db); err != nil {
			db.Close()
			return err
		}
		if !morePasses(passes, before, high, total) {
			break
		}
	}
	pageSize := db.Info().PageSize
	if err := db.Sync(); err != nil {
		db.Close()
		return fmt.Errorf("sync after packing: %w", err)
	}
	if err := db.Close(); err != nil {
		return err
	}
	log.Printf("compact: %d passes, highest live page %d → %d", passes, first, high)

	if err := setMetaHighWater(live, uint64(high+1)); err != nil { // R3821
		return err
	}
	packStep("meta")
	if packTruncateStop == "after-meta" {
		return nil
	}
	// R3822: the commit rewrites the other meta slot and saves the rebuilt
	// freelist, so both slots describe the shorter file before it is cut.
	db, err = bbolt.Open(live, 0644, nil)
	if err != nil {
		return fmt.Errorf("reopen after the meta edit: %w", err)
	}
	err = db.Update(func(*bbolt.Tx) error { return nil })
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("commit after the meta edit: %w", err)
	}
	packStep("commit")
	newSize := int64(high+1) * int64(pageSize)
	if err := truncateSynced(live, newSize); err != nil {
		return err
	}
	packStep("truncate")
	if packTruncateStop == "after-truncate" {
		return nil
	}
	actual := 1 - float64(newSize)/float64(oldSize)
	log.Printf("compacting ark: %s → %s (estimated %.1f%%, actual %.1f%%)",
		formatBytesInternal(oldSize), formatBytesInternal(newSize), share*100, actual*100)
	if err := markIndexClean(dbPath); err != nil {
		return err
	}
	packStep("clean")
	return nil
}

// packIndex rewrites every key of every top-level bucket with its own value,
// packBatchKeys a transaction. bbolt is copy-on-write and its array freelist
// hands out the lowest free pages, so the live data moves toward the front.
// Each transaction collects its keys first, seeking past the last one done,
// since bbolt does not support changing a bucket under a moving cursor.
// CRC: crc-DB.md | R3820
func packIndex(db *bbolt.DB) error {
	var names [][]byte
	if err := db.View(func(tx *bbolt.Tx) error {
		return tx.ForEach(func(name []byte, _ *bbolt.Bucket) error {
			names = append(names, append([]byte(nil), name...))
			return nil
		})
	}); err != nil {
		return err
	}
	for _, name := range names {
		var after []byte // last key rewritten; nil before the first batch
		for done := false; !done; {
			err := db.Update(func(tx *bbolt.Tx) error {
				b := tx.Bucket(name)
				c := b.Cursor()
				k, v := c.First()
				if after != nil {
					if k, v = c.Seek(after); k != nil && bytes.Equal(k, after) {
						k, v = c.Next()
					}
				}
				type kv struct{ k, v []byte }
				batch := make([]kv, 0, packBatchKeys)
				for ; k != nil && len(batch) < packBatchKeys; k, v = c.Next() {
					if v == nil && b.Bucket(k) != nil {
						continue // a nested bucket, not a value
					}
					batch = append(batch, kv{append([]byte(nil), k...), append([]byte{}, v...)})
				}
				for _, e := range batch {
					if err := b.Put(e.k, e.v); err != nil {
						return err
					}
				}
				if len(batch) == 0 || k == nil {
					done = true
				}
				if len(batch) > 0 {
					after = batch[len(batch)-1].k
				}
				return nil
			})
			if err != nil {
				return fmt.Errorf("pack %s: %w", name, err)
			}
		}
	}
	return nil
}

// highestLivePage finds the highest page id holding live data, counting an
// overflow chain's continuation pages, and the file's page count. A read-only
// open loads no freelist, so tx.Page describes nothing there: this maps the
// pages inside a write transaction it never commits.
// CRC: crc-DB.md | R3820
func highestLivePage(db *bbolt.DB) (high, total int, err error) {
	tx, err := db.Begin(true)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	total = int(tx.Size() / int64(db.Info().PageSize))
	for id := 0; id < total; {
		p, err := tx.Page(id)
		if err != nil {
			return 0, 0, err
		}
		if p == nil || p.Type == "free" {
			id++
			continue
		}
		if p.Type != "freelist" { // the old freelist is discarded by the meta edit
			high = id + p.OverflowCount
		}
		id += 1 + p.OverflowCount
	}
	return high, total, nil
}

// setMetaHighWater edits the current meta page (valid, larger txid) so bbolt
// rebuilds its freelist at the next open and takes pgid as its page count.
// CRC: crc-DB.md | R3821
func setMetaHighWater(live string, pgid uint64) error {
	metas, _, err := readMetas(live)
	if err != nil {
		return err
	}
	cur := -1
	for i, m := range metas {
		if m.valid() && (cur < 0 || m.u64(metaTxid) > metas[cur].u64(metaTxid)) {
			cur = i
		}
	}
	if cur < 0 {
		return fmt.Errorf("no valid meta page")
	}
	m := metas[cur]
	binary.LittleEndian.PutUint64(m.raw[metaFreelist:], boltNoFreelist)
	binary.LittleEndian.PutUint64(m.raw[metaPgid:], pgid)
	h := fnv.New64a()
	h.Write(m.raw[:boltMetaSumLen])
	binary.LittleEndian.PutUint64(m.raw[metaChecksum:], h.Sum64())
	f, err := os.OpenFile(live, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteAt(m.raw, m.offset); err != nil {
		return fmt.Errorf("write meta: %w", err)
	}
	return f.Sync()
}

// truncateSynced cuts the file to size and syncs it. R3822
func truncateSynced(path string, size int64) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		return fmt.Errorf("truncate: %w", err)
	}
	return f.Sync()
}

// copyCompact is the fallback when the meta edit cannot be trusted: copy every
// key and value into a fresh file with bbolt.Compact, in transactions of at
// most compactTxMaxSize, and rename it over the original when smaller.
// CRC: crc-DB.md | R3819, R3823
func copyCompact(dbPath string, share float64, oldSize int64) error {
	live := IndexPath(dbPath)
	src, err := bbolt.Open(live, 0644, &bbolt.Options{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("open live db: %w", err)
	}
	// Close is idempotent: the deferred call covers early returns, and the
	// explicit one after the copy releases src before the rename.
	defer src.Close()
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

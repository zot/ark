package ark

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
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

// compactTxMaxSize bounds each write transaction of the copy.
// bbolt.Compact with 0 copies the whole database in one transaction, whose
// dirty pages stay in the Go heap until commit, so the peak heap tracks the
// database size. Committing every compactTxMaxSize bytes keeps it bounded.
// R3819
const compactTxMaxSize = 64 << 20

// compactMinSavings is the estimated saving, as a share of the file, below
// which compaction is skipped. It was 15% while compaction meant a minute-long
// copy; packing and truncating costs seconds (measured 2026-11-04). R3818
const compactMinSavings = 0.05

// compactMinFill is the leaf fill (bytes in use over bytes allocated) below
// which any one bucket sends compaction to the copy: packing moves pages but
// cannot refill them (storage carve Item 18). R3835
const compactMinFill = 0.60

// compactCopyFill is the fill the copy leaves each destination bucket's pages
// at. bbolt.Compact forces 1.0, and a full page splits on the next write into
// it; measured 2026-11-05, 0.9 came out 10% larger than 1.0 but regrew a
// quarter less under the same writes. R3836
const compactCopyFill = 0.9

// compactFillMinPages is the leaf pages (4 KB each) a bucket needs before its
// fill counts: a fresh index's buckets are a few pages and read 38% full. R3835
const compactFillMinPages = 256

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

// CRC: crc-DB.md | R2088, R2981, R3744, R3818, R3835, R3837, R3823
//
// CompactDB gives the bbolt index at IndexPath(dbPath) back its free space.
// After purging dead postings, it copies the file when any bucket's pages are
// under compactMinFill full (packing cannot refill them); otherwise it
// estimates the saving from the freelist and skips under compactMinSavings,
// or packs and truncates the file, or copies it when packTruncateSupported
// refuses. Must run before the file is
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
	bucket, fill, err := lowFillBucket(live)
	if err != nil {
		return err
	}
	if bucket != "" { // R3835: packing cannot refill pages
		log.Printf("compact: bucket %s %.1f%% full, under the %.0f%% threshold; copying at %.0f%% fill",
			bucket, fill*100, compactMinFill*100, compactCopyFill*100)
		return copyCompact(dbPath, share, oldSize)
	}
	if !run {
		log.Printf("compact: %s free of %s (%.1f%%), under the %.0f%% threshold; skipping",
			formatBytesInternal(free), formatBytesInternal(oldSize), share*100, compactMinSavings*100)
		return nil
	}
	if ok, why := packTruncateSupported(live); !ok { // R3837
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

// compactFillField names the I record holding each bucket's leaf fill at the
// last clean shutdown. R3838
const compactFillField = "compact_fill"

// fillRecord is compact_fill's value: the fills, and the id of the transaction
// that wrote them.
type fillRecord struct {
	TxID    uint64             `json:"txid"`
	Buckets map[string]float64 `json:"buckets"`
}

// bucketFills walks every top-level bucket's pages for its leaf fill: bytes in
// use over bytes allocated. A bucket of fewer than compactFillMinPages leaf
// pages is left out: a tree of a few pages cannot be full, and its fill says
// nothing about waste.
func bucketFills(tx *bbolt.Tx) map[string]float64 {
	fills := map[string]float64{}
	tx.ForEach(func(name []byte, b *bbolt.Bucket) error {
		if st := b.Stats(); st.LeafPageN >= compactFillMinPages {
			fills[string(name)] = float64(st.LeafInuse) / float64(st.LeafAlloc)
		}
		return nil
	})
	return fills
}

// writeFillRecord records each bucket's fill in compact_fill, with the id of
// the transaction writing it, so the next start's fill check need not walk a
// cold file. Close calls it after the write actor stops, when nothing else
// can write and the file is warm.
// CRC: crc-DB.md | R3838
func writeFillRecord(bolt *bbolt.DB) error {
	return bolt.Update(func(tx *bbolt.Tx) error {
		ab := tx.Bucket(arkBucketName)
		if ab == nil {
			return nil
		}
		data, err := json.Marshal(fillRecord{TxID: uint64(tx.ID()), Buckets: bucketFills(tx)})
		if err != nil {
			return err
		}
		return ab.Put(makeIKey(compactFillField), data)
	})
}

// lowFillBucket returns the top-level bucket whose leaf pages are least full
// and its fill, when that is under compactMinFill; "" when every bucket is
// full enough. The fills come from compact_fill when its transaction is still
// the file's latest (nothing written since), else from bucket statistics,
// which walk every page: 85 ms warm on the 2026-11-05 index, 16 s cold.
// CRC: crc-DB.md | R3835, R3839
func lowFillBucket(live string) (string, float64, error) {
	db, err := bbolt.Open(live, 0644, &bbolt.Options{ReadOnly: true})
	if err != nil {
		return "", 0, fmt.Errorf("open live db: %w", err)
	}
	defer db.Close()
	var fills map[string]float64
	err = db.View(func(tx *bbolt.Tx) error {
		if ab := tx.Bucket(arkBucketName); ab != nil {
			var rec fillRecord
			if v := ab.Get(makeIKey(compactFillField)); v != nil && json.Unmarshal(v, &rec) == nil && rec.TxID == uint64(tx.ID()) {
				fills = rec.Buckets
				return nil
			}
		}
		fills = bucketFills(tx)
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	low, lowFill := "", 1.0
	for name, f := range fills {
		if f < lowFill || (f == lowFill && name < low) {
			low, lowFill = name, f
		}
	}
	if lowFill >= compactMinFill {
		return "", lowFill, nil
	}
	return low, lowFill, nil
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

// copyCompact copies the index, when a bucket's pages are mostly empty or the
// meta edit cannot be trusted: every key and value into a fresh file through
// denseCopy at compactCopyFill, in transactions of at most compactTxMaxSize,
// renamed over the original when smaller.
// CRC: crc-DB.md | R3836, R3837, R3823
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
	err = denseCopy(dst, src, compactTxMaxSize, compactCopyFill) // R3836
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

// denseCopy copies every bucket of src into dst, nested buckets and sequences
// included, with each destination bucket's FillPercent set to fill in every
// write transaction (bbolt.Compact forces 1.0), committing whenever the next
// key and value would take a transaction past txMax bytes.
// CRC: crc-DB.md | R3836
func denseCopy(dst, src *bbolt.DB, txMax int64, fill float64) error {
	c := &denseCopier{dst: dst, txMax: txMax, fill: fill}
	var err error
	if c.tx, err = dst.Begin(true); err != nil {
		return err
	}
	err = src.View(func(stx *bbolt.Tx) error {
		return stx.ForEach(func(name []byte, b *bbolt.Bucket) error {
			return c.copyBucket([][]byte{bytes.Clone(name)}, b)
		})
	})
	if err != nil {
		c.tx.Rollback()
		return err
	}
	return c.tx.Commit()
}

type denseCopier struct {
	dst   *bbolt.DB
	tx    *bbolt.Tx
	size  int64
	txMax int64
	fill  float64
}

// bucket opens (creating) the destination bucket at path in the current
// transaction, setting the fill on every level.
func (c *denseCopier) bucket(path [][]byte) (*bbolt.Bucket, error) {
	b, err := c.tx.CreateBucketIfNotExists(path[0])
	if err != nil {
		return nil, err
	}
	b.FillPercent = c.fill
	for _, name := range path[1:] {
		if b, err = b.CreateBucketIfNotExists(name); err != nil {
			return nil, err
		}
		b.FillPercent = c.fill
	}
	return b, nil
}

func (c *denseCopier) copyBucket(path [][]byte, src *bbolt.Bucket) error {
	b, err := c.bucket(path)
	if err != nil {
		return err
	}
	if err := b.SetSequence(src.Sequence()); err != nil {
		return err
	}
	cur := src.Cursor()
	for k, v := cur.First(); k != nil; k, v = cur.Next() {
		if v == nil { // a nested bucket
			child := src.Bucket(k)
			if child == nil {
				continue
			}
			if err := c.copyBucket(append(path[:len(path):len(path)], bytes.Clone(k)), child); err != nil {
				return err
			}
			if b, err = c.bucket(path); err != nil { // the child may have committed
				return err
			}
			continue
		}
		if sz := int64(len(k) + len(v)); c.txMax > 0 && c.size+sz > c.txMax {
			if err := c.tx.Commit(); err != nil {
				return err
			}
			if c.tx, err = c.dst.Begin(true); err != nil {
				return err
			}
			c.size = 0
			if b, err = c.bucket(path); err != nil {
				return err
			}
		}
		if err := b.Put(k, v); err != nil {
			return err
		}
		c.size += int64(len(k) + len(v))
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

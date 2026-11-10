package ark

// CRC: crc-DB.md | R3855, R3856, R3857, R3858, R3859

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/zot/microfts2"
	"go.etcd.io/bbolt"
)

// TaglessClearResult reports what DB.ClearTaglessTags found and did. Before
// and After are the ark bucket's record counts by class, taken inside the
// operation's own transaction, so their difference is exactly what it
// removed (or, on a dry run, would remove).
type TaglessClearResult struct {
	Files  int // files indexed under a tagless chunker
	Chunks int // their chunks, less any shared with a file that yields tags
	DryRun bool
	Before map[string]RecordStats
	After  map[string]RecordStats
}

// errTaglessDryRun aborts a dry run's transaction after its second count.
var errTaglessDryRun = errors.New("tagless clear: dry run")

// ClearTaglessTags removes every tag record derived from a file indexed under
// a tagless chunker: its chunks' F records with their share of V and T, the
// @ext-family records those chunks are the source of, and the files' D and ED
// records; then it resets the hot-correlation sweep. Chunks, their EC
// embeddings, file centroids and every other file's tags are left alone, and
// an EV embedding for a removed value stays behind, as for every removed value.
// It brings an index built before a chunker became tagless into line.
//
// Offline only, like Verify's repair: the caller opened the index itself and
// no server holds it. ExtMap.CleanupSource edits ExtMap's in-memory maps as
// it runs, so after a dry run this process's ExtMap is ahead of the index;
// close the DB rather than go on using it.
func (db *DB) ClearTaglessTags(dryRun bool) (TaglessClearResult, error) {
	res := TaglessClearResult{DryRun: dryRun}
	fileIDs, chunkIDs, err := db.taglessTargets()
	if err != nil {
		return res, err
	}
	res.Files, res.Chunks = len(fileIDs), len(chunkIDs)

	err = db.store.WithTvidTxn(func(tt *TvidTxn) error {
		return db.store.bolt.Update(func(txn *bbolt.Tx) error {
			res.Before = recordCountsInTxn(txn)
			for _, cid := range chunkIDs {
				if err := db.indexer.clearChunkTagsInTxn(txn, tt, cid); err != nil {
					return fmt.Errorf("clear chunk %d: %w", cid, err)
				}
			}
			deleteTagDefsInTxn(txn, fileIDs)
			if err := resetHCSweepInTxn(txn); err != nil {
				return err
			}
			if err := taglessReadBack(txn, fileIDs, chunkIDs); err != nil {
				return err
			}
			res.After = recordCountsInTxn(txn)
			if dryRun {
				return errTaglessDryRun
			}
			return nil
		})
	})
	if errors.Is(err, errTaglessDryRun) {
		err = nil
	}
	return res, err
}

// taglessTargets collects the files indexed under a tagless chunker and their
// chunks. It runs before the write transaction, since FileInfoByID opens a
// read transaction of its own. A chunk shared by content with a file that
// yields tags is left out: its tag records are that file's too.
func (db *DB) taglessTargets() (map[uint64]bool, []uint64, error) {
	paths, err := db.fts.FileIDPaths()
	if err != nil {
		return nil, nil, err
	}
	fileIDs := map[uint64]bool{}
	tagless := map[uint64]bool{}
	tagged := map[uint64]bool{}
	for fid := range paths {
		frec, err := db.fts.FileInfoByID(fid)
		if err != nil {
			return nil, nil, fmt.Errorf("file %d: %w", fid, err)
		}
		dest := tagged
		if db.StrategyTagless(frec.Strategy) {
			fileIDs[fid] = true
			dest = tagless
		}
		for _, ce := range frec.Chunks {
			dest[ce.ChunkID] = true
		}
	}
	chunkIDs := make([]uint64, 0, len(tagless))
	for cid := range tagless {
		if !tagged[cid] {
			chunkIDs = append(chunkIDs, cid)
		}
	}
	return fileIDs, chunkIDs, nil
}

// taglessReadBack refuses the commit if any F record still names a cleared
// chunk or any D record a tagless file (R3858).
func taglessReadBack(txn *bbolt.Tx, fileIDs map[uint64]bool, chunkIDs []uint64) error {
	for _, cid := range chunkIDs {
		fPrefix := microfts2.AppendKeyID([]byte{byte(prefixTagFile)}, cid)
		c := arkBucket(txn).Cursor()
		if k, _ := c.Seek(fPrefix); k != nil && bytes.HasPrefix(k, fPrefix) {
			return fmt.Errorf("tagless clear: read-back found an F record for chunk %d", cid)
		}
	}
	var left uint64
	_ = scanPrefix(txn, []byte{byte(prefixTagDef)}, func(k, _ []byte) error {
		if _, fid, ok := parseTagIDKey(k, 1); ok && fileIDs[fid] && left == 0 {
			left = fid
		}
		return nil
	})
	if left != 0 {
		return fmt.Errorf("tagless clear: read-back found a D record for file %d", left)
	}
	return nil
}

package ark

// CRC: crc-Searcher.md | Test: test-Searcher.md | R3799, R1401

import (
	"os"
	"testing"

	"go.etcd.io/bbolt"
)

// TestChunkTextReadsThroughALiveFile: a chunk shared with a missing file is
// read through the file that still exists, so a filter row can reject it.
// Missing files keep their claims on their chunks until dismissed, and
// before R3799 a chunk listing one first was unverifiable and R1401 kept it.
//
// CRC: crc-Searcher.md | Test: test-Searcher.md "a filter reads a shared chunk through a file that still exists" | R3799, R1401
func TestChunkTextReadsThroughALiveFile(t *testing.T) {
	_, db := setupRecall(t)
	const content = "the heron waits by the reeds\n" // one line: the line chunker makes it one chunk
	chunkID, gone := indexLine(t, db, "moved-away.md", content)
	chunkID2, _ := indexLine(t, db, "still-here.md", content)
	if chunkID2 != chunkID {
		t.Fatalf("identical content should share one chunk: %d vs %d", chunkID, chunkID2)
	}
	// Deleted without a rescan: the index keeps the file, as it keeps any
	// missing file until someone dismisses it.
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}

	paths, err := db.fts.FileIDPaths()
	if err != nil {
		t.Fatal(err)
	}
	cache := db.fts.NewChunkCache()
	err = db.fts.DB().View(func(txn *bbolt.Tx) error {
		crec, err := db.fts.ReadCRecord(txn, chunkID)
		if err != nil {
			return err
		}
		crec.ChunkID = chunkID
		// Precondition: the missing file is the one listed first, or this
		// test proves nothing about reading past it.
		if len(crec.FileIDs) < 2 || paths[crec.FileIDs[0].FileID] != gone {
			t.Fatalf("precondition: want the deleted file first of 2+, got %v", crec.FileIDs)
		}

		if text := chunkText(crec, cache, paths); text == nil {
			t.Errorf("chunkText: nil, want the chunk's text through still-here.md")
		}
		if !ContainsTermsChunkFilter([]string{"heron"}, cache, paths)(crec) {
			t.Errorf("a row for a word in the chunk rejected it")
		}
		if ContainsTermsChunkFilter([]string{"zzqqxxnotaword"}, cache, paths)(crec) {
			t.Errorf("a row for a word not in the chunk kept it")
		}
		// The other way a file can fail: it does not resolve at all. The
		// next file must still be tried.
		unresolved := make(map[uint64]string, len(paths))
		for id, p := range paths {
			unresolved[id] = p
		}
		delete(unresolved, crec.FileIDs[0].FileID)
		if text := chunkText(crec, cache, unresolved); text == nil {
			t.Errorf("chunkText: nil when the first file does not resolve, want the text through still-here.md")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

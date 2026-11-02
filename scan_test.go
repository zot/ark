package ark

import (
	"container/heap"
	"math"
	"math/rand"
	"sort"
	"testing"

	"go.etcd.io/bbolt"
)

func sortedScores(h chunkScoreHeap) []ChunkScore {
	out := append([]ChunkScore(nil), h...)
	sort.Slice(out, func(a, b int) bool {
		if out[a].Score != out[b].Score {
			return out[a].Score > out[b].Score
		}
		return out[a].ChunkID < out[b].ChunkID
	})
	return out
}

// scanFixture writes n random dim-dimension vectors plus one of another
// dimension, and returns three requests: two plain, and one admitting only
// even ids whose query is chunk 1's own vector.
func scanFixture(t *testing.T, db *DB, n, dim int) ([]AboutRequest, []float64) {
	t.Helper()
	r := rand.New(rand.NewSource(7))
	var first []float32
	for id := uint64(1); id <= uint64(n); id++ {
		v := randVec(r, dim)
		if id == 1 {
			first = v
		}
		if err := db.store.WriteChunkEmbedding(id, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.store.WriteChunkEmbedding(uint64(n+1), randVec(r, dim+2)); err != nil {
		t.Fatal(err)
	}
	even := func(_ *bbolt.Tx, id uint64) bool { return id%2 == 0 }
	reqs := []AboutRequest{
		{QueryVec: randVec(r, dim), K: 5},
		{QueryVec: randVec(r, dim), K: 12},
		// Chunk 1 is this query's nearest neighbour but is odd, so only
		// the admit check can keep it out of the top K.
		{QueryVec: first, K: 5, Admit: even},
	}
	norms := make([]float64, len(reqs))
	for i, q := range reqs {
		var ns float64
		for _, x := range q.QueryVec {
			ns += float64(x) * float64(x)
		}
		norms[i] = math.Sqrt(ns)
	}
	return reqs, norms
}

// Test: test-Scan.md | CRC: crc-Librarian.md | R3758, R3759, R3760
func TestScanChunkVecsMatchesSerial(t *testing.T) {
	l, db, _ := suggestSetup(t)
	const dim = 16
	reqs, norms := scanFixture(t, db, 50, dim)

	want := make([]chunkScoreHeap, len(reqs))
	err := db.store.ViewChunkEmbeddings(func(txn *bbolt.Tx, id uint64, raw []byte) (bool, error) {
		if d, ok := chunkVecDim(raw); !ok || d != dim {
			return true, nil
		}
		for i, q := range reqs {
			if q.Admit == nil || q.Admit(txn, id) {
				pushTopK(&want[i], q.K, ChunkScore{ChunkID: id, Score: cosineFromBytes(raw, q.QueryVec, norms[i])})
			}
		}
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ batch, workers int }{{7, 3}, {4, 8}, {1000, 1}, {1, 2}} {
		heaps := make([]*chunkScoreHeap, len(reqs))
		for i := range heaps {
			heaps[i] = &chunkScoreHeap{}
			heap.Init(heaps[i])
		}
		if err := l.scanChunkVecs(reqs, norms, dim, heaps, c.batch, c.workers); err != nil {
			t.Fatal(err)
		}
		for i := range reqs {
			got, exp := sortedScores(*heaps[i]), sortedScores(want[i])
			if len(got) != len(exp) {
				t.Fatalf("batch %d workers %d request %d: %d results, want %d", c.batch, c.workers, i, len(got), len(exp))
			}
			for j := range exp {
				if got[j] != exp[j] {
					t.Fatalf("batch %d workers %d request %d rank %d: %+v, want %+v", c.batch, c.workers, i, j, got[j], exp[j])
				}
			}
			for _, s := range got {
				if reqs[i].Admit != nil && s.ChunkID%2 != 0 {
					t.Fatalf("request %d kept chunk %d, which its admit check refuses", i, s.ChunkID)
				}
			}
		}
	}
}

// Test: test-Scan.md | CRC: crc-Store.md | R3761
func TestViewChunkEmbeddingBatchesIncludesLast(t *testing.T) {
	s := testStore(t)
	for id := uint64(1); id <= 10; id++ {
		if err := s.WriteChunkEmbedding(id, []float32{1, 2}); err != nil {
			t.Fatal(err)
		}
	}
	var sizes []int
	seen := map[uint64]int{}
	err := s.ViewChunkEmbeddingBatches(4, func(_ *bbolt.Tx, ids []uint64, vals [][]byte) error {
		sizes = append(sizes, len(ids))
		for j, id := range ids {
			seen[id]++
			if len(vals[j]) == 0 {
				t.Errorf("chunk %d: empty value", id)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sizes) != 3 || sizes[0] != 4 || sizes[1] != 4 || sizes[2] != 2 {
		t.Errorf("batch sizes %v, want [4 4 2]", sizes)
	}
	if len(seen) != 10 {
		t.Errorf("saw %d distinct chunks, want 10", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("chunk %d seen %d times", id, n)
		}
	}
}

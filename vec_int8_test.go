package ark

import (
	"math"
	"math/rand"
	"testing"

	"go.etcd.io/bbolt"
)

func randVec(r *rand.Rand, n int) []float32 {
	v := make([]float32, n)
	for i := range v {
		v[i] = float32(r.NormFloat64() * 0.7)
	}
	return v
}

func floatCosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	return dot / math.Sqrt(na*nb)
}

// Test: test-VecInt8.md | CRC: crc-Store.md | R3749, R3750, R3754
func TestChunkVecRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	vec := randVec(r, 768)
	enc := encodeChunkVec(vec)
	if len(enc) != 777 || enc[0] != vecInt8Tag {
		t.Fatalf("encoded length %d tag %#x, want 777 and %#x", len(enc), enc[0], vecInt8Tag)
	}
	var maxAbs float64
	for _, x := range vec {
		maxAbs = math.Max(maxAbs, math.Abs(float64(x)))
	}
	halfStep := maxAbs / 127 / 2
	dec := decodeChunkVec(enc)
	for i := range vec {
		if d := math.Abs(float64(dec[i] - vec[i])); d > halfStep*1.001 {
			t.Fatalf("component %d decoded %v, original %v: off by %v, more than half a step %v", i, dec[i], vec[i], d, halfStep)
		}
	}
	zero := encodeChunkVec(make([]float32, 4))
	for i, x := range decodeChunkVec(zero) {
		if x != 0 {
			t.Errorf("zero vector component %d decoded %v", i, x)
		}
	}
}

// Test: test-VecInt8.md | CRC: crc-Store.md | R3751, R3752
func TestChunkVecDim(t *testing.T) {
	notTagged := make([]byte, 777)
	cases := []struct {
		name string
		b    []byte
		dim  int
		ok   bool
	}{
		{"float32", float32ToBytes(make([]float32, 768)), 768, true},
		{"int8", encodeChunkVec(make([]float32, 768)), 768, true},
		{"sentinel", nil, 0, false},
		{"untagged odd length", notTagged, 0, false},
	}
	for _, c := range cases {
		dim, ok := chunkVecDim(c.b)
		if dim != c.dim || ok != c.ok {
			t.Errorf("%s: chunkVecDim = (%d, %v), want (%d, %v)", c.name, dim, ok, c.dim, c.ok)
		}
	}
}

// Test: test-VecInt8.md | CRC: crc-Librarian.md | R3753
func TestCosineInt8UsesStoredNorm(t *testing.T) {
	const n = 16
	query := make([]float32, n)
	query[0] = 1
	aligned := make([]float32, n) // cosine 1 with the query
	aligned[0] = 1
	spread := make([]float32, n) // cosine 1/4 with the query
	for i := range spread {
		spread[i] = 1
	}
	a := cosineFromBytes(encodeChunkVec(aligned), query, 1)
	b := cosineFromBytes(encodeChunkVec(spread), query, 1)
	if !(a > b) {
		t.Fatalf("aligned scored %v, spread %v: the aligned vector must rank first", a, b)
	}
	if math.Abs(a-1) > 1e-6 || math.Abs(b-0.25) > 1e-6 {
		t.Errorf("scores (%v, %v), want (1, 0.25)", a, b)
	}

	r := rand.New(rand.NewSource(2))
	for i := 0; i < 20; i++ {
		q, v := randVec(r, 768), randVec(r, 768)
		var qn float64
		for _, x := range q {
			qn += float64(x) * float64(x)
		}
		got := cosineFromBytes(encodeChunkVec(v), q, math.Sqrt(qn))
		if want := floatCosine(q, v); math.Abs(got-want) > 0.01 {
			t.Errorf("int8 cosine %v, float cosine %v", got, want)
		}
	}
}

// Test: test-VecInt8.md | CRC: crc-Store.md | R3756
func TestConvertChunkEmbeddingsInt8(t *testing.T) {
	s := testStore(t)
	r := rand.New(rand.NewSource(3))
	orig := map[uint64][]float32{}
	err := s.bolt.Update(func(txn *bbolt.Tx) error {
		for id := uint64(1); id <= 10; id++ {
			orig[id] = randVec(r, 32)
			if err := bPut(txn, chunkEmbedKey(id), float32ToBytes(orig[id])); err != nil {
				return err
			}
		}
		return bPut(txn, chunkEmbedKey(99), nil) // the tag-only sentinel
	})
	if err != nil {
		t.Fatal(err)
	}

	var reports []int
	n, before, after, err := s.ConvertChunkEmbeddingsInt8(3, func(c int) { reports = append(reports, c) })
	if err != nil {
		t.Fatal(err)
	}
	if n != 10 || before != 10*32*4 || after != 10*(32+vecInt8Header) {
		t.Fatalf("converted %d, %d → %d bytes; want 10, %d → %d", n, before, after, 10*32*4, 10*(32+vecInt8Header))
	}
	if len(reports) != 4 || reports[len(reports)-1] != 10 {
		t.Errorf("progress reports %v, want four batches ending at 10", reports)
	}
	for id, v := range orig {
		got, err := s.ReadChunkEmbedding(id)
		if err != nil {
			t.Fatal(err)
		}
		if c := floatCosine(got, v); c < 0.999 {
			t.Errorf("chunk %d: cosine with the original %v after conversion", id, c)
		}
	}
	dims, err := s.ScanChunkEmbeddingKeys()
	if err != nil {
		t.Fatal(err)
	}
	if dims[1] != 32 || dims[99] != 0 {
		t.Errorf("dimensions after conversion: chunk 1 = %d, sentinel = %d; want 32, 0", dims[1], dims[99])
	}

	n, _, _, err = s.ConvertChunkEmbeddingsInt8(3, nil)
	if err != nil || n != 0 {
		t.Errorf("second run converted %d (err %v), want 0: converted values must be left alone", n, err)
	}
}

// Test: test-VecInt8.md | CRC: crc-Librarian.md | R3752, R3753, R3755
func TestSearchChunksScansInt8(t *testing.T) {
	l, db := setupRecall(t)
	aligned, _ := indexLine(t, db, "aligned.txt", "the aligned chunk")
	near, _ := indexLine(t, db, "near.txt", "the nearby chunk")
	far, _ := indexLine(t, db, "far.txt", "the distant chunk")
	for id, v := range map[uint64][]float32{
		aligned: vecFrom(1, 0, 0),
		near:    vecFrom(0.9, 0.1, 0),
		far:     vecFrom(0, 0, 1),
	} {
		if err := db.store.WriteChunkEmbedding(id, v); err != nil {
			t.Fatal(err)
		}
	}
	got, err := l.SearchChunks(vecFrom(1, 0, 0), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ChunkID != aligned || got[1].ChunkID != near {
		t.Fatalf("SearchChunks over int8 vectors = %+v, want chunks %d then %d", got, aligned, near)
	}
}

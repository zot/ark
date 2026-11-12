package ark

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// CRC: crc-Librarian.md | Test: test-RelatedTags.md | R3882, R3883
func TestTagTermsSplitsOnlyListValues(t *testing.T) {
	long := strings.Repeat("x", 45)
	cases := []struct {
		value string
		want  []string
	}{
		{"theology, vele, cosmology", []string{"theology", "vele", "cosmology"}},
		{"judaeo-christian, free-will.", []string{"judaeo-christian", "free-will"}},
		{"post, don't call: the work goroutine posts next", []string{"post, don't call: the work goroutine posts next"}},
		{"yes, but: not today", []string{"yes, but: not today"}},
		{"use LMDB", []string{"use LMDB"}},
		{"a, " + long, []string{"a, " + long}},
		{"a,,b", []string{"a,,b"}},
	}
	for _, c := range cases {
		if got := tagTerms(c.value); !reflect.DeepEqual(got, c.want) {
			t.Errorf("tagTerms(%q) = %q, want %q", c.value, got, c.want)
		}
	}
}

// unit vectors along one axis each, so cosines are 1 or 0 by construction.
func axis(i int) []float32 {
	v := make([]float32, 4)
	v[i] = 1
	return v
}

func entryNames(ms []TagMatch) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.Tag+": "+m.Value)
	}
	return out
}

// CRC: crc-Librarian.md | Test: test-RelatedTags.md | R3889, R3890
func TestRankRelatedSkipsDeadVectors(t *testing.T) {
	q := axis(0)
	values := map[uint64]TagAlt{1: {"topic", "theology, vele"}}
	evs := map[uint64][]float32{1: axis(0), 99: axis(0)}
	ews := map[TagTerm][]byte{
		{"topic", "theology"}: encodeChunkVec(axis(0)),
		{"topic", "vele"}:     encodeChunkVec(axis(0)),
		{"topic", "doctrine"}: encodeChunkVec(axis(0)),
	}
	got := entryNames(rankRelated(q, values, evs, ews))
	for _, dead := range []string{"topic: doctrine"} {
		for _, g := range got {
			if g == dead {
				t.Errorf("rankRelated returned %q, which no current value carries", dead)
			}
		}
	}
	want := map[string]bool{"topic: theology, vele": true, "topic: theology": true, "topic: vele": true}
	if len(got) != len(want) {
		t.Errorf("rankRelated = %q, want exactly %v", got, want)
	}
	for _, g := range got {
		if !want[g] {
			t.Errorf("unexpected entry %q", g)
		}
	}
}

// CRC: crc-Librarian.md | Test: test-RelatedTags.md | R3891, R3892
func TestRankRelatedMergesTermAndValue(t *testing.T) {
	q := axis(0)
	values := map[uint64]TagAlt{
		1: {"topic", "theology"},
		2: {"topic", "theology, vele"},
		3: {"topic", "vele, cosmology"},
	}
	// The EW theology vector matches the query exactly; the EV one only partly.
	evs := map[uint64][]float32{1: {0.6, 0.8, 0, 0}, 2: axis(1), 3: axis(2)}
	ews := map[TagTerm][]byte{
		{"topic", "theology"}:  encodeChunkVec(axis(0)),
		{"topic", "vele"}:      encodeChunkVec(axis(1)),
		{"topic", "cosmology"}: encodeChunkVec(axis(2)),
	}
	got := rankRelated(q, values, evs, ews)
	seen := map[string]int{}
	for _, m := range got {
		seen[m.Tag+": "+m.Value]++
	}
	if seen["topic: theology"] != 1 {
		t.Fatalf("topic: theology appears %d times, want once (a term equal to a whole value is one entry)", seen["topic: theology"])
	}
	counts := map[string]int{}
	for _, m := range got {
		counts[m.Value] = m.Count
		if m.Value == "theology" && m.Score < 0.99 {
			t.Errorf("theology scored %.3f, want the better of its two scores (~1)", m.Score)
		}
	}
	for term, want := range map[string]int{"theology": 2, "vele": 2, "cosmology": 1} {
		if counts[term] != want {
			t.Errorf("count of %q = %d, want %d", term, counts[term], want)
		}
	}
}

// CRC: crc-Librarian.md | Test: test-RelatedTags.md | R3886
func TestMissingTermsSubtractsExisting(t *testing.T) {
	values := map[uint64]TagAlt{1: {"topic", "theology, vele"}, 2: {"pattern", "baton"}}
	have := map[TagTerm][]byte{{"topic", "theology"}: nil, {"topic", "doctrine"}: nil}
	got := missingTerms(values, have)
	want := []TagTerm{{"pattern", "baton"}, {"topic", "vele"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("missingTerms = %v, want %v", got, want)
	}
}

// CRC: crc-Store.md | Test: test-RelatedTags.md | R3885, R3887
func TestTermEmbeddingsRoundTripAndDrop(t *testing.T) {
	s := testStore(t)
	terms := []TagTerm{{"topic", "theology"}, {"pattern", "baton"}}
	vecs := [][]float32{{0.1, 0.9, 0.3, -0.2}, {0.7, -0.1, 0.2, 0.5}}
	if err := s.WriteTermEmbeddings(terms, vecs); err != nil {
		t.Fatal(err)
	}
	got, err := s.ScanTermEmbeddings()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("scanned %d EW records, want 2", len(got))
	}
	for i, tt := range terms {
		raw, ok := got[tt]
		if !ok {
			t.Fatalf("EW %v missing after write", tt)
		}
		if c := cosineSimilarity(decodeChunkVec(raw), vecs[i]); c < 0.99 {
			t.Errorf("EW %v round-trips at cosine %.3f, want > 0.99", tt, c)
		}
	}
	if err := s.DropEmbeddings(); err != nil {
		t.Fatal(err)
	}
	got, err = s.ScanTermEmbeddings()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("DropEmbeddings left %d EW records, want 0", len(got))
	}
}

// CRC: crc-Librarian.md | Test: test-RelatedTags.md | R3893, R3897
func TestRelatedRefusesWithoutModel(t *testing.T) {
	l := &Librarian{}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/search/related", strings.NewReader(`{"query":"religion"}`))
	l.HandleRelated(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 when no model is configured", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "model") {
		t.Errorf("body %q does not name the missing model", rec.Body.String())
	}
}

// CRC: crc-Librarian.md | Test: test-RelatedTags.md | R3922
func TestTagDefinitionsTakeNoPart(t *testing.T) {
	q := axis(0)
	def := "issue -- An open issue"
	values := map[uint64]TagAlt{1: {"tag", def}, 2: {"topic", "theology"}}
	evs := map[uint64][]float32{1: axis(0), 2: axis(0)}
	ews := map[TagTerm][]byte{{"tag", def}: encodeChunkVec(axis(0)), {"topic", "theology"}: encodeChunkVec(axis(0))}
	for _, m := range rankRelated(q, values, evs, ews) {
		if m.Tag == "tag" {
			t.Errorf("rankRelated ranked the definition %q; @tag: values take no part", m.Value)
		}
	}
	want := []TagTerm{{"topic", "theology"}}
	if got := missingTerms(values, nil); !reflect.DeepEqual(got, want) {
		t.Errorf("missingTerms = %v, want %v (no terms from definitions)", got, want)
	}
}

// CRC: crc-Librarian.md | Test: test-RelatedTags.md | R3884
func TestTermEmbedTextSpacesHyphens(t *testing.T) {
	if got := termEmbedText("judaeo-christian"); got != "judaeo christian" {
		t.Errorf("termEmbedText = %q, want %q (hyphens become spaces so the model reads words)", got, "judaeo christian")
	}
}

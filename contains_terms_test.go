package ark

// CRC: crc-Searcher.md | Test: test-ContainsTerms.md | R3786, R3788, R3789

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// containsTermsDB indexes three files that tell the readings apart: the
// phrase in quotes, the bare phrase, and the two words apart.
func containsTermsDB(t *testing.T) (*DB, string) {
	t.Helper()
	db := encodingDB(t)
	dir := t.TempDir()
	for name, body := range map[string]string{
		"quoted.md": "# q\n\nshe said \"hello world\" twice\n",
		"bare.md":   "# b\n\nshe said hello world twice\n",
		"apart.md":  "# a\n\nthe world said hello to me\n",
	} {
		fp := filepath.Join(dir, name)
		if err := os.WriteFile(fp, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := db.indexer.AddFile(fp, "markdown"); err != nil {
			t.Fatalf("AddFile: %v", err)
		}
	}
	return db, dir
}

func hitNames(results []SearchResultEntry) []string {
	seen := map[string]bool{}
	var names []string
	for _, r := range results {
		n := filepath.Base(r.Path)
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

// TestContainsTermsAsGiven: the primary contains search and a contains filter
// row both take their terms as a list, each as-is, and both require every
// term; a request with only the string keeps reading it by the query syntax.
func TestContainsTermsAsGiven(t *testing.T) {
	db, _ := containsTermsDB(t)
	primary := []struct {
		name string
		opts SearchOpts
		want []string
	}{
		{"quote is a character", SearchOpts{Contains: `"hello world"`, ContainsTerms: []string{`"hello world"`}}, []string{"quoted.md"}},
		{"space is part of the term", SearchOpts{Contains: "hello world", ContainsTerms: []string{"hello world"}}, []string{"bare.md", "quoted.md"}},
		{"two terms, both required", SearchOpts{Contains: "hello world", ContainsTerms: []string{"hello", "world"}}, []string{"apart.md", "bare.md", "quoted.md"}},
		// no terms: the string, read by the query syntax (the Lua UI, an older client)
		{"string only", SearchOpts{Contains: `"hello world"`}, []string{"bare.md", "quoted.md"}},
	}
	for _, c := range primary {
		results, err := db.SearchSplit(c.opts)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := hitNames(results); !equalStrings(got, c.want) {
			t.Errorf("primary, %s: hit %v, want %v", c.name, got, c.want)
		}
	}

	// A filter row: primary "said" hits all three, the row narrows them.
	paths, err := db.FTS().FileIDPaths()
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		name string
		row  ChunkFilterRow
		want []string
	}{
		{"row: quote is a character", ChunkFilterRow{Polarity: "with", Mode: "contains", Query: `"hello world"`, Terms: []string{`"hello world"`}}, []string{"quoted.md"}},
		{"row: two terms, both required", ChunkFilterRow{Polarity: "with", Mode: "contains", Query: "hello world", Terms: []string{"hello", "world"}}, []string{"apart.md", "bare.md", "quoted.md"}},
		{"row: without the phrase", ChunkFilterRow{Polarity: "without", Mode: "contains", Query: "hello world", Terms: []string{"hello world"}}, []string{"apart.md"}},
	}
	for _, c := range rows {
		opts := SearchOpts{Contains: "said", ContainsTerms: []string{"said"}}
		opts.SetExtraOpts(BuildChunkFilters([]ChunkFilterRow{c.row}, db.LinkTable(), db.FTS().NewChunkCache(), paths, db.Store())...)
		results, err := db.SearchSplit(opts)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := hitNames(results); !equalStrings(got, c.want) {
			t.Errorf("%s: hit %v, want %v", c.name, got, c.want)
		}
	}
}

// TestBuildSearchOptsCarriesTerms: the server reads contains_terms into the
// options, so a running server searches the same terms the CLI parsed.
func TestBuildSearchOptsCarriesTerms(t *testing.T) {
	opts := buildSearchOpts(searchRequest{Contains: "a b", ContainsTerms: []string{"a b"}})
	if !equalStrings(opts.ContainsTerms, []string{"a b"}) {
		t.Errorf("ContainsTerms = %q, want [\"a b\"]", opts.ContainsTerms)
	}
}

// TestMultiContainsTermsAsGiven: --multi over a contains entry searches its
// terms as a list, so a quote stays a character there too.
func TestMultiContainsTermsAsGiven(t *testing.T) {
	db, _ := containsTermsDB(t)
	q := `"hello world"`
	results, err := db.SearchMulti(q, SearchOpts{Contains: q, ContainsTerms: []string{q}})
	if err != nil {
		t.Fatal(err)
	}
	if got := hitNames(results); !equalStrings(got, []string{"quoted.md"}) {
		t.Errorf("multi with the quoted term hit %v, want [quoted.md]", got)
	}
}

package ark

// CRC: crc-Searcher.md | Test: test-ContainsTerms.md | R3791, R3792

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// TestShellTerms: the shell's rules for double quotes and backslashes.
func TestShellTerms(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{`hello world`, []string{"hello", "world"}},
		{`  hello   world  `, []string{"hello", "world"}},
		{`"hello world" 2`, []string{"hello world", "2"}},
		{`"\"hello\""`, []string{`"hello"`}},                // Bill's example: the quotes are kept
		{`\"hello\"`, []string{`"hello"`}},                  // escaped outside quotes
		{`foo"bar baz"`, []string{"foobar baz"}},            // a quoted run joins its word
		{`a\ b`, []string{"a b"}},                           // an escaped space
		{`"C:\Users\zot"`, []string{`C:\Users\zot`}},        // other backslashes in quotes are themselves
		{`"a \\ b"`, []string{`a \ b`}},                     // an escaped backslash in quotes
		{`'single quotes'`, []string{"'single", "quotes'"}}, // ordinary characters
		{`"unterminated run`, []string{"unterminated run"}},
		{`trailing\`, []string{`trailing\`}},
		{`""`, []string{""}},
		{``, nil},
	}
	for _, c := range cases {
		if got := ShellTerms(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ShellTerms(%s) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestSearchGroupedReadsFieldLikeAShell drives the real /search/grouped
// handler: the primary's and a row's contains text are split by the shell
// rules and searched as the CLI searches its terms.
//
// CRC: crc-Searcher.md | Test: test-Searcher.md "rows apply to a grouped search with no session" | R3800
func TestSearchGroupedReadsFieldLikeAShell(t *testing.T) {
	_, db := setupRecall(t)
	indexLine(t, db, "quoted.md", "# q\n\nshe said \"hello world\" twice\n")
	indexLine(t, db, "bare.md", "# b\n\nshe said hello world twice\n")
	indexLine(t, db, "apart.md", "# a\n\nthe world said hello to me\n")
	srv := &Server{db: db}
	post := func(body map[string]any) []string {
		t.Helper()
		data, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		srv.handleSearchGrouped(w, httptest.NewRequest(http.MethodPost, "/search/grouped", bytes.NewReader(data)))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		var groups []GroupedResult
		if err := json.Unmarshal(w.Body.Bytes(), &groups); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, g := range groups {
			names = append(names, filepath.Base(g.Path))
		}
		sort.Strings(names)
		return names
	}
	cases := []struct {
		name string
		body map[string]any
		want []string
	}{
		{"escaped quotes are characters", map[string]any{"query": `"\"hello world\""`, "mode": "contains", "k": 20}, []string{"quoted.md"}},
		{"a quoted phrase", map[string]any{"query": `"hello world"`, "mode": "contains", "k": 20}, []string{"bare.md", "quoted.md"}},
		{"two words, both required", map[string]any{"query": `hello world`, "mode": "contains", "k": 20}, []string{"apart.md", "bare.md", "quoted.md"}},
		{"a row is read the same way", map[string]any{"query": "said", "mode": "contains", "k": 20,
			"chunk_filters": []map[string]any{{"polarity": "with", "mode": "contains", "query": `"\"hello world\""`}}}, []string{"quoted.md"}},
		{"a row of two words", map[string]any{"query": "said", "mode": "contains", "k": 20,
			"chunk_filters": []map[string]any{{"polarity": "with", "mode": "contains", "query": `hello world`}}}, []string{"apart.md", "bare.md", "quoted.md"}},
		// R3800: no session, as the search panel sends it; the row still applies.
		{"a row for a word found nowhere", map[string]any{"query": "said", "mode": "contains", "k": 20,
			"chunk_filters": []map[string]any{{"polarity": "with", "mode": "contains", "query": "zzqqxxnotaword"}}}, nil},
	}
	for _, c := range cases {
		if got := post(c.body); !equalStrings(got, c.want) {
			t.Errorf("%s: hit %v, want %v", c.name, got, c.want)
		}
	}
}

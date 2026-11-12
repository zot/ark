package ark

// CRC: crc-Server.md | Test: test-ContentLinks.md

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestContentURL — test-ContentLinks.md "one rule maps a path or file: URL".
// R3925.
func TestContentURL(t *testing.T) {
	ok := []struct{ ref, want string }{
		{"/home/me/x.md", "/content/home/me/x.md"},
		{"/home/me/a b#c?.md", "/content/home/me/a%20b%23c%3F.md"},
		{"/home/me/../me/x.md", "/content/home/me/x.md"},
		{"file:///home/me/x.md", "/content/home/me/x.md"},
		{"FILE:///home/me/x.md", "/content/home/me/x.md"},
		{"file://localhost/home/me/x.md", "/content/home/me/x.md"},
		{"file:///home/me/a%20b.md", "/content/home/me/a%20b.md"},
		{"file:///home/me/x.md#L10-20", "/content/home/me/x.md#L10-20"},
		{"file:///C:/Users/me/x.md", "/content/C:/Users/me/x.md"},
	}
	for _, c := range ok {
		got, err := ContentURL(c.ref)
		if err != nil || got != c.want {
			t.Errorf("ContentURL(%q) = %q, %v; want %q", c.ref, got, err, c.want)
		}
	}
	for _, ref := range []string{"", "rel.md", "http://example.com/x.md", "file://other/x.md", "file:rel.md"} {
		if got, err := ContentURL(ref); err == nil {
			t.Errorf("ContentURL(%q) = %q, want an error", ref, got)
		}
	}
}

// TestRenderRewritesFileLinks — test-ContentLinks.md "the renderer rewrites
// file: links". R3926.
func TestRenderRewritesFileLinks(t *testing.T) {
	md := "[a](file:///home/me/x.md) ![i](file:///home/me/p.png) [r](file://other/x.md) [l](rel.md)\n"
	html := renderMarkdownForContent([]byte(md), "/base/doc.md")
	for _, want := range []string{
		`href="/content/home/me/x.md"`,
		`src="/raw/home/me/p.png"`,
		`<a href="">r</a>`,            // refused by the rule: goldmark blanks the untrusted scheme
		`href="/content/base/rel.md"`, // the relative rewrite is unchanged
	} {
		if !strings.Contains(html, want) {
			t.Errorf("render lacks %s:\n%s", want, html)
		}
	}
}

// TestContentLinksBatch — test-ContentLinks.md "the batch answers in order and
// a failed entry fails alone". R3928.
func TestContentLinksBatch(t *testing.T) {
	db := encodingDB(t)
	indexed := addIndexed(t, db, "kept.md", mdSample, "markdown")
	loose := filepath.Join(db.dbPath, "loose.md")
	if err := os.WriteFile(loose, []byte(mdSample), 0o644); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /content-links", handle(&Server{db: db}, contentLinksOp{}))

	body, _ := json.Marshal([]string{indexed, "rel.md", "file://" + filepath.ToSlash(loose)})
	rec := serve(t, mux, "POST", "/content-links", string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /content-links → %d: %s", rec.Code, rec.Body.String())
	}
	var got []contentLinkAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d answers, want 3: %+v", len(got), got)
	}
	if got[0].Path != indexed || got[1].Path != "" { // R3941
		t.Errorf("paths = %q, %q; want the indexed file's path, then empty for the failure", got[0].Path, got[1].Path)
	}
	if want, _ := ContentURL(indexed); got[0].URL != want || !got[0].Indexed || got[0].Error != "" {
		t.Errorf("indexed entry = %+v, want url %q, indexed", got[0], want)
	}
	if got[1].URL != "" || got[1].Indexed || got[1].Error == "" {
		t.Errorf("relative entry = %+v, want only an error", got[1])
	}
	if want, _ := ContentURL(loose); got[2].URL != want || got[2].Indexed || got[2].Error != "" {
		t.Errorf("loose entry = %+v, want url %q, not indexed", got[2], want)
	}

	if rec := serve(t, mux, "POST", "/content-links", `{"not":"an array"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("non-array body → %d, want 400", rec.Code)
	}
}

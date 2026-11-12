package ark

// CRC: crc-Server.md | Test: test-FileOpen.md | R3939, R3940

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestFileOpen — test-FileOpen.md "the opener runs only for a local request
// and an indexed file". R3939.
func TestFileOpen(t *testing.T) {
	db := encodingDB(t)
	indexed := addIndexed(t, db, "kept.md", mdSample, "markdown")
	loose := filepath.Join(db.dbPath, "loose.md")
	if err := os.WriteFile(loose, []byte(mdSample), 0o644); err != nil {
		t.Fatal(err)
	}
	var opened []string
	srv := &Server{db: db, openFile: func(p string) error { opened = append(opened, p); return nil }}

	post := func(remote, body string) int {
		req := httptest.NewRequest("POST", "/file/open", strings.NewReader(body))
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		srv.handleFileOpen(rec, req)
		return rec.Code
	}
	body := func(p string) string { return `{"path":` + strconv.Quote(p) + `}` }

	if code := post("127.0.0.1:5000", body(indexed)); code != http.StatusNoContent {
		t.Errorf("local, indexed → %d, want 204", code)
	}
	if code := post("[::1]:5000", body(indexed)); code != http.StatusNoContent {
		t.Errorf("local IPv6, indexed → %d, want 204", code)
	}
	if code := post("192.0.2.7:5000", body(indexed)); code != http.StatusForbidden {
		t.Errorf("remote, indexed → %d, want 403", code)
	}
	if code := post("127.0.0.1:5000", body(loose)); code != http.StatusForbidden {
		t.Errorf("local, not indexed → %d, want 403", code)
	}
	if code := post("127.0.0.1:5000", `{}`); code != http.StatusBadRequest {
		t.Errorf("no path → %d, want 400", code)
	}
	if len(opened) != 2 || opened[0] != indexed || opened[1] != indexed {
		t.Errorf("opened %v, want the indexed file twice and nothing else", opened)
	}
}

// TestContentView_OpenButton — test-FileOpen.md "the open button shows only
// where it can work". R3940.
func TestContentView_OpenButton(t *testing.T) {
	db := encodingDB(t)
	encodingServer(t, db) // sources and templates
	indexed := addIndexed(t, db, "kept.md", mdSample, "markdown")
	loose := filepath.Join(db.dbPath, "loose.md")
	if err := os.WriteFile(loose, []byte(mdSample), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := &Server{db: db}
	show := func(remote, path, query string) bool {
		req := httptest.NewRequest("GET", "/content"+ContentURLPath(path)+query, nil)
		req.RemoteAddr = remote
		data, _ := os.ReadFile(path)
		cr, err := srv.newContentRender(req, path, data)
		if err != nil {
			t.Fatal(err)
		}
		return cr.shell.ShowOpen
	}
	if !show("127.0.0.1:5000", indexed, "") {
		t.Error("local request for an indexed file: no open button")
	}
	if show("192.0.2.7:5000", indexed, "") {
		t.Error("remote request: open button shown, but it would open on the server's machine")
	}
	if show("127.0.0.1:5000", loose, "") {
		t.Error("unindexed file: open button shown, but the endpoint refuses it")
	}
	if show("127.0.0.1:5000", indexed, "?toggle=false") {
		t.Error("embedded preview: open button shown")
	}
}

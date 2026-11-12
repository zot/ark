package ark

// CRC: crc-Server.md | Test: test-DocsRoute.md | R3934

import (
	"net/http"
	"testing"
)

// TestDocsRouteOnUIPort — test-DocsRoute.md "the documentation route reaches
// the browser past ui-engine's /api/ catch-all". R3934.
func TestDocsRouteOnUIPort(t *testing.T) {
	ui := http.NewServeMux()
	// ui-engine's catch-all on the UI port (internal/server/http.go): POST only.
	ui.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	})
	register := func(m *http.ServeMux) { // stands in for flib.RegisterAPI
		m.HandleFunc("/api/resource/", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("doc " + r.URL.Path)) })
		m.HandleFunc("/api/ui_run", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ran")) })
	}
	mountDocsRoute(func(p string, h http.HandlerFunc) { ui.HandleFunc(p, h) }, register)

	if rec := serve(t, ui, "GET", "/api/resource/intro.md", ""); rec.Code != http.StatusOK || rec.Body.String() != "doc /api/resource/intro.md" {
		t.Errorf("GET /api/resource/intro.md → %d %q, want the documentation handler", rec.Code, rec.Body.String())
	}
	if rec := serve(t, ui, "GET", "/api/resource/", ""); rec.Code != http.StatusOK {
		t.Errorf("GET /api/resource/ → %d, want the documentation index", rec.Code)
	}
	if rec := serve(t, ui, "POST", "/api/ui_run", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /api/ui_run → %d %q; only the documentation route may be mirrored", rec.Code, rec.Body.String())
	}
}

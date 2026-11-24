package ark

// CRC: crc-Server.md | Test: test-SaveOffActor.md | R4032, R4033, R4034

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type saveResult struct {
	code int
	body string
}

// indexedForSave returns a DB with one indexed markdown file and a server over it.
func indexedForSave(t *testing.T) (*DB, *Server, string) {
	t.Helper()
	db, src := newAddTestDB(t)
	fp := filepath.Join(src, "note.md")
	writeAddFile(t, fp, "# Note\n\nfirst\n")
	if failed, err := db.AddScan([]string{fp}, ""); err != nil || len(failed) != 0 {
		t.Fatalf("add: err %v, failed %+v", err, failed)
	}
	return db, &Server{db: db}, fp
}

// startSave posts a save on a goroutine.
func startSave(srv *Server, path, content string) chan saveResult {
	out := make(chan saveResult, 1)
	go func() {
		body, _ := json.Marshal(map[string]string{"path": path, "content": content})
		rec := httptest.NewRecorder()
		srv.handleSave(rec, httptest.NewRequest(http.MethodPost, "/save", strings.NewReader(string(body))))
		out <- saveResult{rec.Code, rec.Body.String()}
	}()
	return out
}

// R4032: a save's re-index runs off the DB actor, and the save answers only
// once the file is stored. Invisible when violated: a re-index on the actor
// gives the same index, only every other request waits for it.
func TestSaveReindexesOffActor(t *testing.T) {
	db, srv, fp := indexedForSave(t)
	reached, release := holdAdd(t, db, addHookScan)
	done := startSave(srv, fp, "# Note\n\nsecond\n")
	select {
	case <-reached:
	case r := <-done:
		t.Fatalf("save answered %d %q without reaching its off-actor re-index: it chunked on the DB actor", r.code, r.body)
	case <-time.After(addTestTimeout):
		t.Fatal("save never reached its off-actor re-index")
	}
	probeActor(t, db, "a saved file was being re-indexed")
	select {
	case r := <-done:
		t.Fatalf("save answered %d while its file was still being re-indexed", r.code)
	default:
	}
	release()
	select {
	case r := <-done:
		if r.code != http.StatusOK {
			t.Fatalf("save answered %d %q; want 200", r.code, r.body)
		}
	case <-time.After(addTestTimeout):
		t.Fatal("save did not answer after its re-index was released")
	}
	if !isFresh(t, db, fp) {
		t.Fatal("save answered before its file was re-indexed")
	}
}

// indexWarning reads a save reply's warning; "" for an empty body.
func indexWarning(t *testing.T, body string) string {
	t.Helper()
	if strings.TrimSpace(body) == "" {
		return ""
	}
	var reply saveReply
	if err := json.Unmarshal([]byte(body), &reply); err != nil {
		t.Fatalf("save reply %q is not JSON: %v", body, err)
	}
	return reply.IndexWarning
}

// R4034: a re-index that fails reaches the caller: the save succeeded, so it
// answers 200, with an indexWarning saying the file was saved and giving the
// cause. The old handler answered a bare 200, hiding it.
func TestSaveReportsReindexFailure(t *testing.T) {
	db, srv, fp := indexedForSave(t)
	db.storeFailHook = func(path string) error { return fmt.Errorf("store %s: %w", path, errInjectedStore) }
	r := <-startSave(srv, fp, "# Note\n\nsecond\n")
	want := saveIndexFailedPrefix + errInjectedStore.Error()
	if r.code != http.StatusOK || indexWarning(t, r.body) != want {
		t.Fatalf("save with a failing re-index answered %d %q; want 200 with indexWarning %q", r.code, r.body, want)
	}
	db.storeFailHook = nil
	if r := <-startSave(srv, fp, "# Note\n\nthird\n"); r.code != http.StatusOK || strings.TrimSpace(r.body) != "" {
		t.Fatalf("clean save answered %d %q; want 200 with an empty body", r.code, r.body)
	}
}

// R4033: the watcher's scan of the save's own write supersedes the save's scan
// rather than running beside it, so the file is stored once and the save hears
// the latest scan's outcome. The old path stored it twice: the save's refresh on
// the actor, then the watcher's scan.
func TestSaveCoalescesWithWatcher(t *testing.T) {
	db, srv, fp := indexedForSave(t)
	var mu sync.Mutex
	stores := 0
	db.storeFailHook = func(path string) error {
		if path == fp {
			mu.Lock()
			stores++
			mu.Unlock()
		}
		return nil
	}
	reached, release := holdAdd(t, db, addHookScan)
	done := startSave(srv, fp, "# Note\n\nsecond\n")
	select {
	case <-reached:
	case r := <-done:
		t.Fatalf("save answered %d without reaching its off-actor re-index", r.code)
	case <-time.After(addTestTimeout):
		t.Fatal("save never reached its off-actor re-index")
	}
	// The watcher's event for the write, while the save's scan is in flight.
	SyncVoid(db, func(db *DB) error { db.startFileScan(db.indexer, fp); return nil })
	select {
	case r := <-done:
		if r.code != http.StatusOK {
			t.Fatalf("save answered %d %q; want 200 from the watcher's scan", r.code, r.body)
		}
	case <-time.After(addTestTimeout):
		t.Fatal("save did not hear the watcher's newer scan finish")
	}
	release() // the save's own, superseded scan
	time.Sleep(200 * time.Millisecond)
	db.WaitWritesIdle()
	mu.Lock()
	defer mu.Unlock()
	if stores != 1 {
		t.Fatalf("the saved file was stored %d times; want 1", stores)
	}
	if !isFresh(t, db, fp) {
		t.Fatal("the saved file is not fresh in the index")
	}
}

// R4034: saving content that yields no chunks warns: the old content stays
// indexed, so the editor must hear it.
func TestSaveReportsNoChunks(t *testing.T) {
	db, src := newNoChunksTestDB(t)
	chat := filepath.Join(src, "chat.jsonl")
	writeAddFile(t, chat, `{"type":"user","origin":{"kind":"human"},"message":{"role":"user","content":"orchards"}}`+"\n")
	if failed, err := db.AddScan([]string{chat}, ""); err != nil || len(failed) != 0 {
		t.Fatalf("add: err %v, failed %+v", err, failed)
	}
	r := <-startSave(&Server{db: db}, chat, noChunksTranscript)
	if w := indexWarning(t, r.body); r.code != http.StatusOK || !strings.HasPrefix(w, saveIndexFailedPrefix) || !strings.Contains(w, "no chunks") {
		t.Fatalf("save of content with no chunks answered %d %q; want 200 with an indexWarning naming no chunks", r.code, r.body)
	}
}

// R4032: a save re-indexes with the strategy the file was indexed with, not its
// source's default. Invisible when violated: the save succeeds under the wrong
// chunker.
func TestSaveKeepsStoredStrategy(t *testing.T) {
	db, src := newAddTestDB(t) // the source's default strategy is lines
	fp := filepath.Join(src, "a.md")
	writeAddFile(t, fp, "# A\n\nalpha\n")
	if failed, err := db.AddScan([]string{fp}, "markdown"); err != nil || len(failed) != 0 {
		t.Fatalf("add: err %v, failed %+v", err, failed)
	}
	if r := <-startSave(&Server{db: db}, fp, "# A\n\nalpha and beta\n"); r.code != http.StatusOK {
		t.Fatalf("save answered %d %q", r.code, r.body)
	}
	st, err := db.fts.Copy().CheckFile(fp)
	if err != nil || st.Status != "fresh" || st.Strategy != "markdown" {
		t.Fatalf("after save: %+v (%v); want fresh under markdown", st, err)
	}
}

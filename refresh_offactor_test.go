package ark

// CRC: crc-DB.md | Test: test-RefreshOffActor.md | R4029, R4030, R4031

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// staleAfter rewrites an indexed file with body and moves its modification time
// forward, so the index judges it stale.
func staleAfter(t *testing.T, path, body string) {
	t.Helper()
	writeAddFile(t, path, body)
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

// indexThenStale adds each file with its first body, then makes it stale with
// its second.
func indexThenStale(t *testing.T, db *DB, files map[string][2]string) {
	t.Helper()
	var paths []string
	for p, bodies := range files {
		writeAddFile(t, p, bodies[0])
		paths = append(paths, p)
	}
	if failed, err := db.AddScan(paths, ""); err != nil || len(failed) != 0 {
		t.Fatalf("add: err %v, failed %+v", err, failed)
	}
	for p, bodies := range files {
		staleAfter(t, p, bodies[1])
	}
}

func isFresh(t *testing.T, db *DB, path string) bool {
	t.Helper()
	st, err := db.fts.Copy().CheckFile(path)
	return err == nil && st.Status == "fresh"
}

// holdRefresh runs RefreshOffActor held at its off-actor prepare: the hold is
// reached, a DB request answers, the refresh has not returned; it returns the
// refresh's result once released.
func holdRefresh(t *testing.T, db *DB) ([]AddFailure, error) {
	t.Helper()
	reached, release := holdAdd(t, db, addHookScan)
	type ret struct {
		failed []AddFailure
		err    error
	}
	done := make(chan ret, 1)
	go func() { f, err := db.RefreshOffActor(nil); done <- ret{f, err} }()
	select {
	case <-reached:
	case r := <-done:
		t.Fatalf("refresh finished (err %v) without reaching its off-actor prepare: it chunked on the DB actor", r.err)
	case <-time.After(addTestTimeout):
		t.Fatal("refresh never reached its off-actor prepare")
	}
	probeActor(t, db, "a stale file was being re-chunked")
	select {
	case r := <-done:
		t.Fatalf("refresh returned (err %v) while a file was still being re-chunked", r.err)
	default:
	}
	release()
	select {
	case r := <-done:
		return r.failed, r.err
	case <-time.After(addTestTimeout):
		t.Fatal("refresh did not return after its files were released")
	}
	return nil, nil
}

// R4029, R4030: one stale file (the old path's inline case) is re-chunked off
// the actor, and the refresh returns with it fresh.
func TestRefreshOffActorSingleFile(t *testing.T) {
	db, src := newAddTestDB(t)
	fp := filepath.Join(src, "a.md")
	indexThenStale(t, db, map[string][2]string{fp: {"# A\n\nalpha\n", "# A\n\nalpha and beta\n"}})
	failed, err := holdRefresh(t, db)
	if err != nil || len(failed) != 0 {
		t.Fatalf("refresh: err %v, failed %+v", err, failed)
	}
	if !isFresh(t, db, fp) {
		t.Fatal("refresh returned before its stale file was re-indexed")
	}
}

// R4029, R4030: several stale files (the old path's worker pool, which the actor
// waited on) are each re-chunked off the actor.
func TestRefreshOffActorSeveralFiles(t *testing.T) {
	db, src := newAddTestDB(t)
	a, b := filepath.Join(src, "a.md"), filepath.Join(src, "b.md")
	indexThenStale(t, db, map[string][2]string{
		a: {"# A\n\nalpha\n", "# A\n\nalpha and gamma\n"},
		b: {"# B\n\nbeta\n", "# B\n\nbeta and delta\n"},
	})
	failed, err := holdRefresh(t, db)
	if err != nil || len(failed) != 0 {
		t.Fatalf("refresh: err %v, failed %+v", err, failed)
	}
	if !isFresh(t, db, a) || !isFresh(t, db, b) {
		t.Fatal("refresh returned before every stale file was re-indexed")
	}
}

// R4031: a failed store and a file that now yields no chunks are both returned
// with their causes; the other stale file is refreshed.
func TestRefreshOffActorReportsFailures(t *testing.T) {
	db, src := newNoChunksTestDB(t)
	good, bad := filepath.Join(src, "good.md"), filepath.Join(src, "bad.md")
	chat := filepath.Join(src, "chat.jsonl")
	message := `{"type":"user","origin":{"kind":"human"},"message":{"role":"user","content":"orchards"}}` + "\n"
	indexThenStale(t, db, map[string][2]string{
		good: {"# Good\n\none\n", "# Good\n\none and two\n"},
		bad:  {"# Bad\n\none\n", "# Bad\n\none and two\n"},
		chat: {message, noChunksTranscript},
	})
	db.storeFailHook = func(path string) error {
		if path != bad {
			return nil
		}
		return fmt.Errorf("store %s: %w", path, errInjectedStore)
	}
	failed, err := db.RefreshOffActor(nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range failed {
		got[f.Path] = f.Error
	}
	if len(failed) != 2 || got[bad] != errInjectedStore.Error() || !strings.Contains(got[chat], "no chunks") {
		t.Fatalf("refresh reported %+v; want %s with the cause %q and %s with no chunks", failed, bad, errInjectedStore, chat)
	}
	if !isFresh(t, db, good) {
		t.Fatal("the refresh's other stale file was not re-indexed")
	}
}

// R4031: POST /refresh answers status ok, or status failed with the failures.
func TestHandleRefreshReply(t *testing.T) {
	db, src := newAddTestDB(t)
	bad := filepath.Join(src, "bad.md")
	indexThenStale(t, db, map[string][2]string{bad: {"# Bad\n\none\n", "# Bad\n\none and two\n"}})
	db.storeFailHook = func(string) error { return errInjectedStore }
	srv := &Server{db: db}
	post := func() addResponse {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.handleRefresh(rec, httptest.NewRequest(http.MethodPost, "/refresh", strings.NewReader(`{}`)))
		if rec.Code != http.StatusOK {
			t.Fatalf("refresh: HTTP %d %s", rec.Code, rec.Body.String())
		}
		var resp addResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("reply %q: %v", rec.Body.String(), err)
		}
		return resp
	}
	if resp := post(); resp.Status != "failed" || len(resp.Failed) != 1 || resp.Failed[0].Path != bad {
		t.Fatalf("failing refresh replied %+v; want status failed naming %s", resp, bad)
	}
	db.storeFailHook = nil
	staleAfter(t, bad, "# Bad\n\none, two and three\n")
	if resp := post(); resp.Status != "ok" || len(resp.Failed) != 0 {
		t.Fatalf("clean refresh replied %+v; want status ok", resp)
	}
}

// R4029: a file is re-chunked with the strategy it was indexed with, not the one
// its source would give it now. Invisible when violated: the file still
// refreshes, under the wrong chunker.
func TestRefreshOffActorKeepsStoredStrategy(t *testing.T) {
	db, src := newAddTestDB(t) // the source's default strategy is lines
	fp := filepath.Join(src, "a.md")
	writeAddFile(t, fp, "# A\n\nalpha\n")
	if failed, err := db.AddScan([]string{fp}, "markdown"); err != nil || len(failed) != 0 {
		t.Fatalf("add: err %v, failed %+v", err, failed)
	}
	staleAfter(t, fp, "# A\n\nalpha and beta\n")
	if failed, err := db.RefreshOffActor(nil); err != nil || len(failed) != 0 {
		t.Fatalf("refresh: err %v, failed %+v", err, failed)
	}
	st, err := db.fts.Copy().CheckFile(fp)
	if err != nil || st.Status != "fresh" || st.Strategy != "markdown" {
		t.Fatalf("after refresh: %+v (%v); want fresh under markdown", st, err)
	}
}

// R4029, R3803: a refresh still removes a file that vanished from disk (its
// source still has other files, so it is not held).
func TestRefreshOffActorRemovesVanished(t *testing.T) {
	db, src := newAddTestDB(t)
	keep, gone := filepath.Join(src, "keep.md"), filepath.Join(src, "gone.md")
	writeAddFile(t, keep, "# Keep\n")
	writeAddFile(t, gone, "# Gone\n")
	if failed, err := db.AddScan([]string{keep, gone}, ""); err != nil || len(failed) != 0 {
		t.Fatalf("add: err %v, failed %+v", err, failed)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RefreshOffActor(nil); err != nil {
		t.Fatal(err)
	}
	if isAddIndexed(t, db, gone) {
		t.Fatal("a file that vanished from disk is still indexed after the refresh")
	}
	if !isAddIndexed(t, db, keep) {
		t.Fatal("the refresh removed a file that is still on disk")
	}
}

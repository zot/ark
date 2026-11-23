package main

// CRC: crc-Checkpoint.md | Test: test-checkpoint.md
// Wiring tests only: the checkpoint behavior is Frictionless's and is tested in
// its checkpoint package. These run that package against the real fossil binary
// in a temporary ark home, with a stub HTTP server on the home's ark.sock.

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/zot/frictionless/checkpoint"
)

const testCheckpointApp = "demo"

// uiRunRecord is one request the stub server received.
type uiRunRecord struct {
	method, path, code string
}

// uiRunStub stands in for `ark serve` on the ark home's socket and records
// every request it receives.
type uiRunStub struct {
	mu   sync.Mutex
	reqs []uiRunRecord
}

func (s *uiRunStub) records() []uiRunRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uiRunRecord(nil), s.reqs...)
}

// startUIRunStub serves a stub on home/ark.sock until the test ends.
func startUIRunStub(t *testing.T, home string) *uiRunStub {
	t.Helper()
	listener, err := net.Listen("unix", filepath.Join(home, "ark.sock"))
	if err != nil {
		t.Fatal(err)
	}
	stub := &uiRunStub{}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload struct{ Code string }
		json.Unmarshal(body, &payload)
		stub.mu.Lock()
		stub.reqs = append(stub.reqs, uiRunRecord{r.Method, r.URL.Path, payload.Code})
		stub.mu.Unlock()
	})}
	go srv.Serve(listener)
	t.Cleanup(func() { srv.Close() })
	return stub
}

// checkpointHome makes a temporary ark home holding apps/demo/file.txt, points
// arkDir at it for the test, and skips when fossil is not installed.
func checkpointHome(t *testing.T) string {
	t.Helper()
	if _, err := checkpoint.Find(); err != nil {
		t.Skip("fossil not installed")
	}
	home := t.TempDir()
	appDir := filepath.Join(home, appSourceDir, testCheckpointApp)
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "file.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	saved := arkDir
	arkDir = home
	t.Cleanup(func() { arkDir = saved })
	return home
}

// Test: test-checkpoint.md#1 | R3997
func TestUICheckpointUsesArkAppsDir(t *testing.T) {
	home := checkpointHome(t)
	var out bytes.Buffer
	if err := uiCheckpoint([]string{"save", testCheckpointApp, "first"}, &out); err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, appSourceDir, testCheckpointApp, "checkpoint.fossil")); err != nil {
		t.Fatalf("no repository under the ark home's apps directory: %v", err)
	}
	if !strings.Contains(out.String(), "Created checkpoint: first") {
		t.Fatalf("output %q does not report the checkpoint", out.String())
	}
}

// Test: test-checkpoint.md#2 | R3998
func TestUICheckpointRefreshesOnChange(t *testing.T) {
	home := checkpointHome(t)
	stub := startUIRunStub(t, home)
	if err := uiCheckpoint([]string{"save", testCheckpointApp, "first"}, io.Discard); err != nil {
		t.Fatalf("save: %v", err)
	}
	if n := len(stub.records()); n != 1 {
		t.Fatalf("save sent %d refresh requests, want 1", n)
	}
	if err := uiCheckpoint([]string{"count", testCheckpointApp}, io.Discard); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n := len(stub.records()); n != 1 {
		t.Fatalf("count sent a refresh request: %d total, want 1", n)
	}
}

// Test: test-checkpoint.md#3 | R3998
func TestNotifyCheckpointChangeRequest(t *testing.T) {
	home := t.TempDir()
	saved := arkDir
	arkDir = home
	t.Cleanup(func() { arkDir = saved })
	stub := startUIRunStub(t, home)
	notifyCheckpointChange()
	// The literal, not checkpointRefreshLua: app-console reads this field.
	want := []uiRunRecord{{"POST", "/api/ui_run", "if appConsole then appConsole._checkpointsTime = 0 end"}}
	if got := stub.records(); len(got) != 1 || got[0] != want[0] {
		t.Fatalf("refresh requests %+v, want %+v", got, want)
	}
}

// Test: test-checkpoint.md#4 | R3998
func TestUICheckpointWithoutServer(t *testing.T) {
	home := checkpointHome(t)
	if err := uiCheckpoint([]string{"save", testCheckpointApp, "first"}, io.Discard); err != nil {
		t.Fatalf("save with no server: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, appSourceDir, testCheckpointApp, "checkpoint.fossil")); err != nil {
		t.Fatalf("checkpoint not saved: %v", err)
	}
}

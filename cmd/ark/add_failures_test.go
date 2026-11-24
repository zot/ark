package main

// CRC: crc-CLI.md | Test: test-AddScan.md | R4024

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zot/ark"
)

// addChildEnv marks the child process TestAddReportsFailuresToCaller re-runs
// itself as; its value is the ark dir to use.
const addChildEnv = "ARK_ADD_FAILURE_CHILD"

// R4024: through a server, `ark add` prints the files that failed to index as
// baby food (a heading line, one bullet per file) and exits non-zero. The
// command exits the process, so it runs in a child; the parent serves the
// reply a failed add gets and reads the child's stdout and exit status.
func TestAddReportsFailuresToCaller(t *testing.T) {
	if dir := os.Getenv(addChildEnv); dir != "" {
		arkDir = dir
		root := buildArkCommand()
		root.Run(context.Background(), []string{"ark", "--dir", dir, "add", filepath.Join(dir, "bad.md")})
		return // a clean add returns here, and the child exits 0
	}

	dir := t.TempDir()
	if err := ark.Init(dir, ark.InitOpts{}); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad.md")
	if err := os.WriteFile(bad, []byte("# Bad\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(dir, "ark.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/add" {
			json.NewEncoder(w).Encode(map[string]any{
				"status": "failed",
				"failed": []ark.AddFailure{{Path: bad, Error: "no space left\non device"}},
			})
			return
		}
		w.WriteHeader(http.StatusOK) // anything else the dial probes
	})}
	go srv.Serve(listener)
	defer srv.Close()

	cmd := exec.Command(os.Args[0], "-test.run=^TestAddReportsFailuresToCaller$", "-test.count=1")
	cmd.Env = append(os.Environ(), addChildEnv+"="+dir)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() == 0 {
		t.Fatalf("ark add with a failed file exited %v; want a non-zero exit. stdout:\n%s", err, stdout.String())
	}
	out := stdout.String()
	want := "Failed to index 1 file:\n\n- `" + bad + "`: no space left on device\n"
	if !strings.Contains(out, want) {
		t.Fatalf("ark add printed:\n%s\nwant it to contain:\n%s", out, want)
	}
	if strings.Contains(out, "{") {
		t.Fatalf("ark add printed JSON on the default path:\n%s", out)
	}
}

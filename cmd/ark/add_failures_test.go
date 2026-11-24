package main

// CRC: crc-CLI.md | Test: test-AddScan.md, test-ScanOffActor.md, test-RefreshOffActor.md | R4024, R4027, R4031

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

// failureChildEnv marks the child process a failure-report test re-runs itself
// as; its value is the ark dir to use.
const failureChildEnv = "ARK_FAILURE_CHILD"

// runFailureChild runs `ark ARGS...` in a child process (the command exits the
// process) against a socket serving reply on route, and returns the child's
// stdout after checking it exited non-zero. In the child it runs the command
// and returns "".
func runFailureChild(t *testing.T, route string, reply func(bad string) any, args func(dir string) []string) (out, bad string) {
	if dir := os.Getenv(failureChildEnv); dir != "" {
		arkDir = dir
		root := buildArkCommand()
		root.Run(context.Background(), append([]string{"ark", "--dir", dir}, args(dir)...))
		return "", "" // a clean command returns here, and the child exits 0
	}
	dir := t.TempDir()
	if err := ark.Init(dir, ark.InitOpts{}); err != nil {
		t.Fatal(err)
	}
	bad = filepath.Join(dir, "bad.md")
	if err := os.WriteFile(bad, []byte("# Bad\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(dir, "ark.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == route {
			json.NewEncoder(w).Encode(reply(bad))
			return
		}
		w.WriteHeader(http.StatusOK) // anything else the dial probes
	})}
	go srv.Serve(listener)
	defer srv.Close()

	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.count=1")
	cmd.Env = append(os.Environ(), failureChildEnv+"="+dir)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() == 0 {
		t.Fatalf("ark %s with a failed file exited %v; want a non-zero exit. stdout:\n%s", route, err, stdout.String())
	}
	return stdout.String(), bad
}

// R4024: through a server, `ark add` prints the files that failed to index as
// baby food (a heading line, one bullet per file) and exits non-zero.
func TestAddReportsFailuresToCaller(t *testing.T) {
	out, bad := runFailureChild(t, "/add",
		func(bad string) any {
			return map[string]any{"status": "failed", "failed": []ark.AddFailure{{Path: bad, Error: "no space left\non device"}}}
		},
		func(dir string) []string { return []string{"add", filepath.Join(dir, "bad.md")} })
	if bad == "" {
		return // the child
	}
	want := "Failed to index 1 file:\n\n- `" + bad + "`: no space left on device\n"
	if !strings.Contains(out, want) {
		t.Fatalf("ark add printed:\n%s\nwant it to contain:\n%s", out, want)
	}
	if strings.Contains(out, "{") {
		t.Fatalf("ark add printed JSON on the default path:\n%s", out)
	}
}

// R4027: through a server, `ark scan` prints its counts, then the files that
// failed to index exactly as an add does, and exits non-zero.
func TestScanReportsFailuresToCaller(t *testing.T) {
	out, bad := runFailureChild(t, "/scan",
		func(bad string) any {
			return map[string]any{"newFiles": 2, "newUnresolved": 0, "failed": []ark.AddFailure{{Path: bad, Error: "no space left on device"}}}
		},
		func(string) []string { return []string{"scan"} })
	if bad == "" {
		return // the child
	}
	want := "new files: 2, new unresolved: 0\n\nFailed to index 1 file:\n\n- `" + bad + "`: no space left on device\n"
	if !strings.Contains(out, want) {
		t.Fatalf("ark scan printed:\n%s\nwant it to contain:\n%s", out, want)
	}
}

// R4031: through a server, a plain `ark refresh` prints `refresh complete`, then
// the files it could not refresh exactly as an add does, and exits non-zero.
func TestRefreshReportsFailuresToCaller(t *testing.T) {
	out, bad := runFailureChild(t, "/refresh",
		func(bad string) any {
			return map[string]any{"status": "failed", "queued": 0, "failed": []ark.AddFailure{{Path: bad, Error: "permission denied"}}}
		},
		func(string) []string { return []string{"refresh"} })
	if bad == "" {
		return // the child
	}
	want := "refresh complete\n\nFailed to index 1 file:\n\n- `" + bad + "`: permission denied\n"
	if !strings.Contains(out, want) {
		t.Fatalf("ark refresh printed:\n%s\nwant it to contain:\n%s", out, want)
	}
}

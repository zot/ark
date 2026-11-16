package ark

// CRC: crc-Server.md | Test: test-HiddenCommand.md | R3980, R3981

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// processExempt are the files allowed to call exec directly, with the reason
// each is exempt (R3980). Every other subprocess goes through hiddenCommand.
var processExempt = map[string]string{
	"proc.go":             "the helper itself",
	"pty_backend_unix.go": "the Unix pty backend runs only on Unix",
	"nano.go":             "the nano shell runs from the `ark nano` REPL, in its terminal's console",
}

// TestOneDoorForSubprocesses scans the library's source: a new subprocess that
// skips hiddenCommand loses the no-window rule on Windows, and nothing on Linux
// would notice (R3980).
func TestOneDoorForSubprocesses(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var bad []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || processExempt[f] != "" {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, "exec.Command(") || strings.Contains(line, "exec.CommandContext(") {
				bad = append(bad, fmt.Sprintf("%s:%d: %s", f, i+1, strings.TrimSpace(line)))
			}
		}
	}
	if len(bad) > 0 {
		t.Fatalf("start subprocesses with hiddenCommand (R3979, R3980), not exec directly:\n%s", strings.Join(bad, "\n"))
	}
}

// TestHiddenCommandUnchangedOffWindows: off Windows the helper is exec.Command (R3981).
func TestHiddenCommandUnchangedOffWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows sets CREATE_NO_WINDOW; proc_windows_test.go checks it")
	}
	got, want := hiddenCommand("echo", "hi"), exec.Command("echo", "hi")
	if got.Path != want.Path || !reflect.DeepEqual(got.Args, want.Args) || got.SysProcAttr != nil {
		t.Fatalf("hiddenCommand changed the command: %+v vs %+v", got, want)
	}
	if out, err := got.Output(); err != nil || strings.TrimSpace(string(out)) != "hi" {
		t.Fatalf("run: %q, %v", out, err)
	}
}

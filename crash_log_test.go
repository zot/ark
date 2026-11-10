package ark

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// crashLogChildEnv names the temp dir the child logs into; its presence is
// what makes this test binary act as the crashing server.
const crashLogChildEnv = "ARK_CRASH_LOG_CHILD_DIR"

const crashLogMarker = "ark-crash-log-marker-3860"

// CRC: crc-Server.md | Test: test-CrashLog.md | R3860
func TestCrashOutputReachesLog(t *testing.T) {
	if dir := os.Getenv(crashLogChildEnv); dir != "" {
		setupLogging(dir)
		panic(crashLogMarker)
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashOutputReachesLog$", "-test.count=1")
	cmd.Env = append(os.Environ(), crashLogChildEnv+"="+dir)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("child did not crash; output:\n%s", out)
	}
	if !strings.Contains(string(out), crashLogMarker) {
		t.Fatalf("child crashed without the marker on stderr; output:\n%s", out)
	}
	logData, err := os.ReadFile(filepath.Join(dir, "logs", "ark.log"))
	if err != nil {
		t.Fatalf("reading ark.log: %v", err)
	}
	log := string(logData)
	if !strings.Contains(log, crashLogMarker) || !strings.Contains(log, "goroutine ") {
		t.Fatalf("ark.log lacks the crash trace; ark.log:\n%s", log)
	}
}

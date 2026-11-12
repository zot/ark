package ark

import (
	"bytes"
	"os"
	"os/exec"
	"runtime"
	"testing"

	"github.com/jupiterrider/ffi"
)

// ffiPrepChildEnv marks the child process TestFFIPrepSurvivesConcurrentMark
// re-runs itself as.
const ffiPrepChildEnv = "ARK_FFI_PREP_CHILD"

// CRC: crc-LlamaLibs.md | Test: test-FFIFloor.md | R3881
//
// Preparing libffi call descriptors while the collector is marking keeps every
// descriptor's argument-type array alive (JupiterRider/ffi#19). gccheckmark is
// read at process start, so the check runs in a child process: under it, the
// runtime re-marks with the world stopped and throws on any reachable object
// the concurrent mark missed.
func TestFFIPrepSurvivesConcurrentMark(t *testing.T) {
	if os.Getenv(ffiPrepChildEnv) == "1" {
		prepWhileMarking(t)
		return
	}
	if runtime.GOOS != "linux" {
		t.Skip("the child loads libc by its Linux name")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestFFIPrepSurvivesConcurrentMark$", "-test.count=1")
	cmd.Env = append(os.Environ(), ffiPrepChildEnv+"=1", "GODEBUG=gccheckmark=1", "GOGC=5")
	out, err := cmd.CombinedOutput()
	if err != nil || bytes.Contains(out, []byte("fatal error")) {
		line := out
		if i := bytes.Index(out, []byte("fatal error")); i >= 0 {
			line = out[i:]
			if j := bytes.IndexByte(line, '\n'); j >= 0 {
				line = line[:j]
			}
		}
		t.Fatalf("preparing ffi calls during a collection lost an argument-type array (ffi older than v0.8.0?): %v: %s", err, line)
	}
}

// prepWhileMarking prepares many call descriptors while another goroutine keeps
// the collector busy, holding the newest descriptors so the re-mark scans them.
func prepWhileMarking(t *testing.T) {
	libc, err := ffi.Load("libc.so.6")
	if err != nil {
		t.Fatalf("load libc: %v", err)
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		var garbage [][]byte
		for {
			select {
			case <-stop:
				return
			default:
			}
			garbage = append(garbage, make([]byte, 4096))
			if len(garbage) > 2000 {
				garbage = nil
			}
		}
	}()
	const held = 5000
	funs := make([]ffi.Fun, 0, held)
	for i := 0; i < 20000; i++ {
		f, err := libc.Prep("memcpy", &ffi.TypePointer, &ffi.TypePointer, &ffi.TypePointer, &ffi.TypeUint64)
		if err != nil {
			t.Fatalf("prep: %v", err)
		}
		if len(funs) == held {
			funs = funs[1:]
		}
		funs = append(funs, f)
	}
	close(stop)
	<-done
	runtime.GC()
	runtime.KeepAlive(funs)
}

package ark

// CRC: crc-Server.md | Test: test-UIPort.md | R3947-R3951

import (
	"net"
	"testing"

	"github.com/BurntSushi/toml"
)

// listenLocal opens a listener on a free port of the UI host.
func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", uiHost+":0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

// freePort finds a port nothing holds by listening on :0 and closing.
func freePort(t *testing.T) int {
	t.Helper()
	ln := listenLocal(t)
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// heldPort returns a port held by a listener for the rest of the test.
func heldPort(t *testing.T) int {
	t.Helper()
	ln := listenLocal(t)
	t.Cleanup(func() { ln.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

func TestChooseUIPortFreeIsKept(t *testing.T) {
	want := freePort(t)
	if got := chooseUIPort(want, true); got != (uiPortChoice{port: want}) {
		t.Fatalf("free port %d: got %+v", want, got)
	}
}

func TestChooseUIPortZeroUnchecked(t *testing.T) {
	if got := chooseUIPort(0, false); got != (uiPortChoice{}) {
		t.Fatalf("port 0: got %+v", got)
	}
}

func TestChooseUIPortTakenFallsBack(t *testing.T) {
	p := heldPort(t)
	if got := chooseUIPort(p, true); got != (uiPortChoice{taken: p}) {
		t.Fatalf("taken port %d with fallback: got %+v, want random port and taken=%d", p, got, p)
	}
}

func TestChooseUIPortTakenRefused(t *testing.T) {
	p := heldPort(t)
	if got := chooseUIPort(p, false); got != (uiPortChoice{taken: p, refused: true}) {
		t.Fatalf("taken port %d without fallback: got %+v, want refused", p, got)
	}
}

func TestUIConfigDefaults(t *testing.T) {
	var zero UIConfig
	if zero.EffectivePort() != 4214 || !zero.EffectivePortFallback() {
		t.Fatalf("absent [ui]: port %d fallback %v, want 4214 true", zero.EffectivePort(), zero.EffectivePortFallback())
	}
	var cfg Config
	if _, err := toml.Decode("[ui]\nport = 0\nport_fallback = false\n", &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.UI.EffectivePort() != 0 || cfg.UI.EffectivePortFallback() {
		t.Fatalf("explicit [ui]: port %d fallback %v, want 0 false", cfg.UI.EffectivePort(), cfg.UI.EffectivePortFallback())
	}
}

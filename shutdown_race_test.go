package ark

// CRC: crc-Server.md | Test: test-StopCommand.md | R3778

import (
	"errors"
	"fmt"
	"net"
	"testing"
	"time"
)

// TestServeExitErrorShutdownLatch pins the shutdown-race fix: when the
// shuttingDown latch is set, serveExitError must not return at all, so the
// serve loop cannot end the program through main while gracefulShutdown is
// still syncing the index; the teardown's os.Exit(0) is the sole exit. When
// the latch is clear, only the net.ErrClosed sentinel is swallowed and every
// other error propagates. R3778
func TestServeExitErrorShutdownLatch(t *testing.T) {
	otherErr := fmt.Errorf("accept unix /x/ark.sock: some other failure")

	for _, in := range []error{otherErr, net.ErrClosed, nil} {
		var srv Server
		srv.shuttingDown.Store(true)
		returned := make(chan error, 1)
		go func() { returned <- srv.serveExitError(in) }()
		select {
		case got := <-returned:
			t.Fatalf("latched serveExitError(%v) returned %v; it must wait for the teardown's exit", in, got)
		case <-time.After(100 * time.Millisecond):
		}
	}

	cases := []struct {
		name string
		in   error
		want error
	}{
		{"unlatched swallows ErrClosed", net.ErrClosed, nil},
		{"unlatched wrapped ErrClosed", fmt.Errorf("serve: %w", net.ErrClosed), nil},
		{"unlatched propagates other error", otherErr, otherErr},
		{"unlatched nil stays nil", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var srv Server // zero value: latch starts false
			got := srv.serveExitError(tc.in)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("serveExitError = %v, want nil", got)
				}
				return
			}
			if !errors.Is(got, tc.want) {
				t.Fatalf("serveExitError = %v, want %v", got, tc.want)
			}
		})
	}
}

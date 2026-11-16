package main

// CRC: crc-UIOpener.md | Test: test-UIOpener.md | R3982, R3983, R3984

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

// openerRig records what UIOpener.Run did.
type openerRig struct {
	starts   int
	limit    time.Duration
	opened   []string
	startErr error
	waitErr  error
	openErr  error
	out      bytes.Buffer
}

func (r *openerRig) opener(running bool, port int) *UIOpener {
	return &UIOpener{
		Running: func() bool { return running },
		Start:   func() error { r.starts++; return r.startErr },
		WaitUI: func(limit time.Duration) (int, error) {
			r.limit = limit
			return port, r.waitErr
		},
		Open: func(url string) error { r.opened = append(r.opened, url); return r.openErr },
		Out:  &r.out,
	}
}

// TestUIOpenStartsAbsentServer: no server → one start, the long wait, the
// reported port opened, the start announced. R3982, R3983
func TestUIOpenStartsAbsentServer(t *testing.T) {
	var r openerRig
	url, opened, err := r.opener(false, 4214).Run()
	if err != nil || !opened || url != "http://127.0.0.1:4214" {
		t.Fatalf("Run = %q, %v, %v; want the 4214 URL opened", url, opened, err)
	}
	if r.starts != 1 {
		t.Errorf("Start called %d times, want 1", r.starts)
	}
	if r.limit != uiStartWait {
		t.Errorf("WaitUI limit %s, want %s after a start", r.limit, uiStartWait)
	}
	if !strings.Contains(r.out.String(), "starting") {
		t.Errorf("the start was not announced; Out = %q", r.out.String())
	}
}

// TestUIOpenLeavesRunningServer: a running server is not started again and
// gets the short wait. R3983
func TestUIOpenLeavesRunningServer(t *testing.T) {
	var r openerRig
	url, opened, err := r.opener(true, 4215).Run()
	if err != nil || !opened || url != "http://127.0.0.1:4215" {
		t.Fatalf("Run = %q, %v, %v; want the 4215 URL opened", url, opened, err)
	}
	if r.starts != 0 {
		t.Errorf("Start called %d times for a running server", r.starts)
	}
	if r.limit != uiRunningWait {
		t.Errorf("WaitUI limit %s, want %s for a running server", r.limit, uiRunningWait)
	}
	if r.out.Len() != 0 {
		t.Errorf("announced %q with nothing started", r.out.String())
	}
}

// TestUIOpenFailures: a failed start or wait is an error and opens nothing; a
// browser that will not open is not an error. R3984
func TestUIOpenFailures(t *testing.T) {
	boom := errors.New("boom")
	for _, tc := range []struct {
		name    string
		rig     openerRig
		wantErr bool
		opens   int
	}{
		{"start fails", openerRig{startErr: boom}, true, 0},
		{"wait fails", openerRig{waitErr: boom}, true, 0},
		{"open fails", openerRig{openErr: boom}, false, 1},
	} {
		r := tc.rig
		url, opened, err := r.opener(false, 4214).Run()
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err = %v, want error %v", tc.name, err, tc.wantErr)
		}
		if len(r.opened) != tc.opens {
			t.Errorf("%s: opened %d URLs, want %d", tc.name, len(r.opened), tc.opens)
		}
		if !tc.wantErr && (opened || url == "") {
			t.Errorf("%s: Run = %q, opened %v; want the URL back, not opened", tc.name, url, opened)
		}
	}
}

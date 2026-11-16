package main

// CRC: crc-WingetInstall.md | Test: test-InstallLifecycle.md | R3793, R3794, R3795, R3988

import (
	"bytes"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zot/ark"
)

// TestWingetInstallLandsOnlyWhenFreshAndNotSilent: the dialog follows a
// successful fresh setup and nothing else. R3794, R3988
func TestWingetInstallLandsOnlyWhenFreshAndNotSilent(t *testing.T) {
	const running = "0.6.0"
	for _, tc := range []struct {
		name      string
		installed string // "" = no install
		silent    bool
		setupErr  bool
		want      []string
	}{
		{name: "fresh", want: []string{"setup", "land"}},
		{name: "fresh, silent", silent: true, want: []string{"setup"}},
		{name: "fresh, setup fails", setupErr: true, want: []string{"setup"}},
		{name: "upgrade", installed: "0.5.0", want: []string{"stop", "swap", "refresh", "register"}},
		{name: "same version", installed: running, want: []string{"register"}},
	} {
		dir := t.TempDir()
		if tc.installed != "" {
			putFile(t, filepath.Join(dir, ark.IndexFileName), "db")
			putFile(t, filepath.Join(dir, arkExeName()), "exe")
		}
		var got []string
		step := func(name string) func() error { return func() error { got = append(got, name); return nil } }
		w := &WingetInstall{
			ArkDir: dir, Version: running, GOOS: "windows", Silent: tc.silent,
			VersionOf: func(string) (string, error) { return tc.installed, nil },
			Setup: func() error {
				got = append(got, "setup")
				if tc.setupErr {
					return errors.New("setup failed")
				}
				return nil
			},
			Stop: step("stop"), Swap: step("swap"), Refresh: step("refresh"), Register: step("register"),
			Land: func() { got = append(got, "land") },
		}
		err := w.Run()
		if (err != nil) != tc.setupErr {
			t.Errorf("%s: err = %v", tc.name, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: steps = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestLandingAsksOnlyWhereSomeoneCanAnswer: each answer and failure, the
// effects recorded and the line printed. R3793, R3795, R3988
func TestLandingAsksOnlyWhereSomeoneCanAnswer(t *testing.T) {
	const port = 41234
	fail := errors.New("boom")
	for _, tc := range []struct {
		name       string
		desktop    bool
		yes        bool
		running    bool
		startErr   error
		waitErr    error
		openErr    error
		want       []string
		wantOutput string
	}{
		{name: "no desktop", want: nil, wantOutput: landStartLater},
		{name: "no", desktop: true, want: []string{"ask"}, wantOutput: landStartLater},
		{name: "yes, no server", desktop: true, yes: true,
			want: []string{"ask", "start", "wait", "open http://127.0.0.1:41234"}, wantOutput: "opened http://127.0.0.1:41234"},
		{name: "yes, server running", desktop: true, yes: true, running: true,
			want: []string{"ask", "wait", "open http://127.0.0.1:41234"}, wantOutput: "opened"},
		{name: "start fails", desktop: true, yes: true, startErr: fail,
			want: []string{"ask", "start"}, wantOutput: "could not start ark: boom"},
		{name: "ui never reports", desktop: true, yes: true, waitErr: fail,
			want: []string{"ask", "start", "wait"}, wantOutput: "ark did not come up: boom"},
		{name: "open fails", desktop: true, yes: true, openErr: fail,
			want: []string{"ask", "start", "wait", "open http://127.0.0.1:41234"}, wantOutput: "ark is running; visit http://127.0.0.1:41234"},
	} {
		var got []string
		var out bytes.Buffer
		l := &Landing{
			Desktop: func() bool { return tc.desktop },
			Ask:     func() bool { got = append(got, "ask"); return tc.yes },
			Running: func() bool { return tc.running },
			Start:   func() error { got = append(got, "start"); return tc.startErr },
			WaitUI:  func() (int, error) { got = append(got, "wait"); return port, tc.waitErr },
			Open:    func(url string) error { got = append(got, "open "+url); return tc.openErr },
			Out:     &out,
		}
		l.Run()
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: effects = %v, want %v", tc.name, got, tc.want)
		}
		if !strings.Contains(out.String(), tc.wantOutput) {
			t.Errorf("%s: output %q, want it to contain %q", tc.name, out.String(), tc.wantOutput)
		}
	}
}

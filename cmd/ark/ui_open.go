package main

// CRC: crc-UIOpener.md | Seq: seq-ui-open.md#1 | R273, R3982, R3983, R3984, R3985
//
// `ark ui` brings the UI up if it is not, then opens it in the browser. It is
// the way in for someone who does not live in a terminal (on Windows, the
// Start Menu shortcut), so it starts the server rather than saying to.

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/zot/ark"
)

const (
	// uiStartWait bounds the wait for a server ark ui started. R3982
	uiStartWait = 60 * time.Second
	// uiRunningWait bounds the wait for one already running, which may still
	// be starting. R3983
	uiRunningWait = 5 * time.Second
	// uiURLFormat is the UI's URL for a port.
	uiURLFormat = "http://127.0.0.1:%d"
	// uiStarting announces a start, so a cold start's wait is explained.
	uiStarting = "starting the ark server\n"
)

// UIOpener holds the effects as fields, so the decision is tested without a
// server or a browser.
// CRC: crc-UIOpener.md
type UIOpener struct {
	Running func() bool
	Start   func() error
	WaitUI  func(limit time.Duration) (int, error) // the UI port, from the server's own status
	Open    func(url string) error
	Out     io.Writer
}

// Run starts a server when none runs, waits for its UI and opens it. A failed
// start or a UI not reported in time is the error; a browser that will not
// open is not, and comes back as opened false with the URL to visit.
// Seq: seq-ui-open.md#1.2 | R3982, R3983, R3984
func (o *UIOpener) Run() (url string, opened bool, err error) {
	limit := uiRunningWait
	if !o.Running() {
		fmt.Fprint(o.Out, uiStarting)
		if err := o.Start(); err != nil {
			return "", false, fmt.Errorf("could not start the ark server: %w", err)
		}
		limit = uiStartWait
	}
	port, err := o.WaitUI(limit)
	if err != nil {
		return "", false, err
	}
	url = fmt.Sprintf(uiURLFormat, port)
	return url, o.Open(url) == nil, nil
}

// cmdUIOpen is `ark ui` and `ark ui open`. Started from the Start Menu it has
// a console of its own, which it hides; every report then goes to a message
// box too, since no one would see the console.
// CRC: crc-UIOpener.md | Seq: seq-ui-open.md#1 | R3782, R3985
func cmdUIOpen(args []string) {
	hidden := hideOwnConsole()
	report := func(msg string) {
		fmt.Fprintln(os.Stderr, msg)
		if hidden {
			alert(msg)
		}
	}
	opener := &UIOpener{
		Running: func() bool { return serverClient(arkDir) != nil },
		Start: func() error {
			self, err := os.Executable()
			if err != nil {
				return err
			}
			return startServerDetached(self, arkDir)
		},
		WaitUI: func(limit time.Duration) (int, error) { return waitForUI(arkDir, limit) },
		Open:   ark.OpenExternal,
		Out:    os.Stderr,
	}
	url, opened, err := opener.Run()
	switch {
	case err != nil:
		report("error: " + err.Error())
		os.Exit(1)
	case opened:
		fmt.Fprintf(os.Stderr, "opened %s\n", url)
	default:
		report("could not open browser — visit " + url) // R3782
	}
}

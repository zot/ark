package main

// CRC: crc-WingetInstall.md | Seq: seq-install.md#7.2 | R3793, R3794, R3795, R3796
//
// After a fresh winget install, offer to start ark and open it, so a desktop
// user lands somewhere instead of at a closed installer. The question is a
// Windows message box, asked only where someone can see it.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/zot/ark"
)

const (
	landCaption  = "Ark"
	landQuestion = "Ark is installed. Start ark and open it in your browser?"
	// landStartLater is what a user who did not land is told. R3796
	landStartLater = "To start ark later, open a new terminal and run `ark serve`, then `ark ui` to open it in your browser.\n"
	landUIWait     = 60 * time.Second
	landPoll       = 250 * time.Millisecond
	landStatusWait = 5 * time.Second
)

// Landing holds the landing's decision and its effects as fields, so the
// decision is tested without a desktop, a dialog or a server.
// CRC: crc-WingetInstall.md
type Landing struct {
	Desktop func() bool // the process's window station is visible
	Ask     func() bool // the Yes/No message box; true is Yes
	Running func() bool
	Start   func() error
	WaitUI  func() (int, error) // the UI port, once the server reports it
	Open    func(url string) error
	Out     io.Writer
}

// Run asks, and on Yes starts the server if needed, waits for its UI and opens
// it. It returns nothing: whatever happens here, the install succeeded. R3793
func (l *Landing) Run() {
	// R3796: no one to answer, or the answer was No.
	if !l.Desktop() || !l.Ask() {
		fmt.Fprint(l.Out, landStartLater)
		return
	}
	// R3795
	if !l.Running() {
		if err := l.Start(); err != nil {
			fmt.Fprintf(l.Out, "could not start ark: %v\n%s", err, landStartLater)
			return
		}
	}
	port, err := l.WaitUI()
	if err != nil {
		fmt.Fprintf(l.Out, "ark did not come up: %v\n%s", err, landStartLater)
		return
	}
	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	if err := l.Open(url); err != nil {
		fmt.Fprintf(l.Out, "ark is running; visit %s\n", url)
		return
	}
	fmt.Fprintf(l.Out, "opened %s\n", url)
}

// newLanding wires the real effects. The server started is the installed
// ~\.ark\ark.exe, never this binary, which is winget's temporary download.
// CRC: crc-WingetInstall.md | Seq: seq-install.md#7.2.3 | R3795, R3798
func newLanding(arkDir string) *Landing {
	return &Landing{
		Desktop: desktopVisible,
		Ask:     askLand,
		Running: func() bool { return serverClient(arkDir) != nil },
		Start:   func() error { return startServerDetached(filepath.Join(arkDir, arkExeName()), arkDir) },
		WaitUI:  func() (int, error) { return waitForUI(arkDir, landUIWait) },
		Open:    ark.OpenExternal,
		Out:     os.Stdout,
	}
}

// waitForUI polls the server's own status until it reports its UI running on
// a port. A socket that accepts is not enough, and `ark status` succeeding
// proves nothing, since it succeeds with no server at all.
// Seq: seq-install.md#7.2.4 | R3795
func waitForUI(arkDir string, limit time.Duration) (int, error) {
	deadline := time.Now().Add(limit)
	for {
		if client := serverClient(arkDir); client != nil {
			client.Timeout = landStatusWait
			var status ark.StatusInfo
			if proxyDecode(client, "GET", "/status", nil, &status) == nil && status.UIRunning && status.UIPort > 0 {
				return status.UIPort, nil
			}
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("the server did not report its UI within %s", limit)
		}
		time.Sleep(landPoll)
	}
}

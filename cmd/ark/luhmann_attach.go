package main

// The managed-PTY CLI verbs (#35 phase 1): `ark luhmann launch|attach|status|
// stop`. launch/status/stop proxy to the server; attach is a raw-mode terminal
// client that hijacks the unix socket into a bidirectional pty stream. See
// specs/managed-pty.md, crc-PtyAttach.md.
//
// CRC: crc-PtyAttach.md | Seq: seq-pty-attach.md | R3122, R3123, R3124, R3125

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	ucli "github.com/urfave/cli/v3"
	"github.com/zot/ark"
	"golang.org/x/term"
)

// ptyDetachPrefix is the tmux-style detach lead key: Ctrl-] (GS). Followed by
// 'd' it detaches (leaving the session running); doubled it sends a literal
// Ctrl-]; any other key cancels and is discarded — it was a mode key, not input
// (R3123, R3138). Under the kitty keyboard protocol the same key arrives as a
// CSI-u event instead; luhmann_detach.go recognises both (R4005).
const ptyDetachPrefix = 0x1d

// kittyKeyboardPopAll pops the kitty keyboard mode stack. The child may have
// pushed more than once, and popping more entries than the stack holds empties
// it, which resets every flag (the kitty keyboard protocol, "CSI < number u").
const kittyKeyboardPopAll = "\x1b[<99u"

// termSanitize undoes the DEC private modes a full-screen child (Ink) sets through
// its output but that term.Restore does not — term.Restore only resets the termios
// line discipline. Chiefly a hidden cursor (Ink hides it during a render, so
// detaching mid-render leaves the terminal looking frozen and "raw"), plus
// bracketed paste, mouse reporting, scroll region, and SGR. Emitted on exit so the
// shell returns clean instead of needing a manual `reset` (R3140). It also
// undoes the child's keyboard modes, which would otherwise make Ctrl-C and Esc
// arrive in the shell as escape codes (R4008).
// CRC: crc-PtyAttach.md | R3140, R4008
const termSanitize = "\x1b[?25h" + // show cursor
	"\x1b[?2004l" + // bracketed paste off
	"\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l" + // mouse reporting off
	"\x1b[r" + // reset scroll region
	"\x1b[0m" + // reset SGR attributes
	kittyKeyboardPopAll + // R4008: leave Claude's kitty keyboard mode
	"\x1b[>4m" // R4008: modifyOtherKeys back to its initial value

// luhmannLaunchAction proxies the launch verb: the server forks the pty and runs
// the content-free confirmation, blocking until the session claims the seat
// (R3122, R3126). The consent gate for spend.
// CRC: crc-PtyAttach.md | R3122
func luhmannLaunchAction(_ context.Context, c *ucli.Command) error {
	client := requireServer("luhmann launch")
	body := map[string]any{}
	if bs := c.String("bootstrap"); bs != "" {
		body["bootstrap"] = bs
	}
	// R3329: send the model only when --model was given. Omitting an unset flag
	// is what lets the server treat absent and empty as the same thing and fall
	// back to config, so the CLI never has to know what the default is.
	if m := c.String("model"); m != "" {
		body["model"] = m
	}
	var resp struct {
		Session string `json:"session"`
	}
	if err := proxyDecode(client, "POST", "/luhmann/launch", body, &resp); err != nil {
		// R3960: a missing or signed-out CLI points at the setup page.
		if msg, url := setupFromError(err); msg != "" {
			fmt.Fprintln(os.Stderr, "error: "+msg)
			if url != "" {
				fmt.Fprintln(os.Stderr, "Opening the setup page: "+url)
				_ = openSetupPage(url)
			}
			os.Exit(1)
		}
		fatal(err)
	}
	fmt.Printf("Luhmann session launched (session %s). Attach with `ark luhmann attach`.\n", resp.Session)
	return nil
}

// luhmannStatusAction reports whether a session is hosted plus the pool-secretary
// roster count — the source of truth the UI lamp and the CLI test read (R3124).
// CRC: crc-PtyAttach.md | R3124
func luhmannStatusAction(_ context.Context, c *ucli.Command) error {
	client := requireServer("luhmann status")
	var resp struct {
		Hosted      bool   `json:"hosted"`
		Session     string `json:"session"`
		Secretaries int    `json:"secretaries"`
	}
	if err := proxyDecode(client, "GET", "/luhmann/pty-status", nil, &resp); err != nil {
		fatal(err)
	}
	if c.Bool("json") {
		fmt.Printf("{\"hosted\":%t,\"session\":%q,\"secretaries\":%d}\n", resp.Hosted, resp.Session, resp.Secretaries)
		return nil
	}
	if !resp.Hosted {
		fmt.Println("Luhmann: asleep (no session hosted)")
		return nil
	}
	fmt.Printf("Luhmann: awake (session %s), %d pool secretary(ies)\n", resp.Session, resp.Secretaries)
	return nil
}

// luhmannStopAction proxies the graceful teardown (R3125).
// CRC: crc-PtyAttach.md | R3125
func luhmannStopAction(_ context.Context, _ *ucli.Command) error {
	client := requireServer("luhmann stop")
	if err := proxyOK(client, "POST", "/luhmann/stop", nil); err != nil {
		fatal(err)
	}
	fmt.Println("Luhmann session stopped.")
	return nil
}

// luhmannAttachAction is the raw-mode attach client (R3123): it hijacks the unix
// socket into a bidirectional pty stream, puts the local terminal in raw mode,
// pipes stdin → host and host → stdout, propagates SIGWINCH as smallest-wins
// resize (R3120), and detaches on the escape sequence without stopping the
// session. Multiple attach clients may run at once (R3117).
// CRC: crc-PtyAttach.md | Seq: seq-pty-attach.md#1.1 | R3117, R3120, R3123
func luhmannAttachAction(_ context.Context, _ *ucli.Command) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		fatal(fmt.Errorf("attach requires an interactive terminal"))
	}

	socketPath := filepath.Join(arkDir, "ark.sock")
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		fatal(fmt.Errorf("server not running (luhmann attach requires server)"))
	}

	// Send the attach request; the server either hijacks (200 then raw stream)
	// or returns an HTTP error (e.g. no session hosted).
	if _, err = io.WriteString(conn, "GET /luhmann/attach HTTP/1.1\r\nHost: ark\r\n\r\n"); err != nil {
		conn.Close()
		fatal(err)
	}
	br := bufio.NewReader(conn)
	status, err := br.ReadString('\n')
	if err != nil {
		conn.Close()
		fatal(fmt.Errorf("attach handshake failed: %w", err))
	}
	if !strings.Contains(status, " 200 ") {
		rest, _ := io.ReadAll(br)
		conn.Close()
		reason := strings.TrimSpace(status[strings.Index(status, " ")+1:])
		body := strings.TrimSpace(string(rest))
		fatal(fmt.Errorf("attach refused: %s %s", reason, body))
	}
	for { // consume response headers up to the blank line
		line, herr := br.ReadString('\n')
		if herr != nil {
			conn.Close()
			fatal(herr)
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}

	// Raw mode + a single restore-and-exit path shared by detach and disconnect.
	oldState, err := term.MakeRaw(fd)
	if err != nil {
		conn.Close()
		fatal(err)
	}
	var once sync.Once
	exit := func(msg string) {
		once.Do(func() {
			// R3140: undo the child's cursor/paste/mouse modes (term.Restore resets
			// only the termios) so the shell returns clean, not needing `reset`.
			fmt.Fprint(os.Stdout, termSanitize)
			_ = term.Restore(fd, oldState)
			conn.Close()
			if msg != "" {
				fmt.Fprint(os.Stdout, "\r\n"+msg+"\r\n")
			}
			os.Exit(0)
		})
	}

	// Report the initial size, then track local resizes (R3120, R3452).
	sendSize(conn)
	winch := make(chan os.Signal, 1)
	notifyWinch(winch) // SIGWINCH on Unix; a window-rect poll on Windows (R3452)
	go func() {
		for range winch {
			sendSize(conn)
		}
	}()

	fmt.Fprint(os.Stdout, "Attached to Luhmann. Detach: Ctrl-] then d.\r\n")

	// host → stdout: stream until the server closes the connection (stop or the
	// child exiting), then exit.
	go func() {
		_, _ = io.Copy(os.Stdout, br)
		exit("Luhmann session ended.")
	}()

	// R3137: request an initial repaint so this freshly attached client sees the
	// full screen at once, not only subsequent output.
	_ = ark.WritePtyRepaint(conn)

	// stdin → host, watching for the detach escape (R3123).
	pipeInput(conn, exit)
	return nil
}

// showDetachPrompt paints a transient one-line detach hint on the bottom row so
// pressing Ctrl-] is acknowledged instead of silent (R3138). It saves and
// restores the cursor so the child's cursor is undisturbed; the prompt is wiped
// when the child repaints (on cancel via the repaint frame, R3136) or the client
// exits (on detach).
func showDetachPrompt() {
	_, rows, err := term.GetSize(sizeFd())
	if err != nil || rows < 1 {
		return
	}
	const msg = " Ctrl-] pressed: d detaches, any other key cancels "
	// ESC 7 save cursor; go to bottom row; reverse video; msg; reset; clear to EOL; ESC 8 restore cursor.
	fmt.Fprintf(os.Stdout, "\x1b7\x1b[%d;1H\x1b[7m%s\x1b[0m\x1b[K\x1b8", rows, msg)
}

// clearDetachPrompt erases the detach prompt from the bottom row (R3138), used
// right before detaching so the help text does not linger on the abandoned
// frame. Instant and local — the client wipes the overlay it painted, with no
// child round-trip (a repaint frame would race the imminent disconnect).
func clearDetachPrompt() {
	_, rows, err := term.GetSize(sizeFd())
	if err != nil || rows < 1 {
		return
	}
	// ESC 7 save cursor; go to bottom row; clear the line; ESC 8 restore cursor.
	fmt.Fprintf(os.Stdout, "\x1b7\x1b[%d;1H\x1b[2K\x1b8", rows)
}

// sendSize reports the local terminal size as a resize frame (R3120). The size
// fd is platform-split (R3451): stdout on Windows, where GetConsoleScreenBufferInfo
// rejects the stdin console handle.
func sendSize(conn net.Conn) {
	w, h, err := term.GetSize(sizeFd())
	if err != nil {
		return
	}
	_ = ark.WritePtyResize(conn, ark.PtyWinsize{Cols: uint16(w), Rows: uint16(h)})
}

// pipeInput forwards stdin to the host as input frames, consuming the detach
// escape locally through the detach scanner: Ctrl-] (0x1D, or a CSI-u key event
// under the kitty keyboard protocol) then 'd' detaches; the prefix doubled sends
// a literal Ctrl-]; any other key cancels and is discarded (R3123, R3138,
// R4005, R4006). On the prefix it paints a transient detach prompt (R3138); a
// cancel or literal wipes the prompt by requesting a repaint (R3136), since only
// the child can redraw the screen. A reader goroutine feeds the loop so a
// sequence held unfinished at the end of a read is released after
// detachHoldDelay even when no more input comes (R4007).
// CRC: crc-PtyAttach.md | Seq: seq-pty-attach.md#1.4 | R3123, R3138, R4005, R4006, R4007
func pipeInput(conn net.Conn, exit func(string)) {
	chunks := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		for {
			buf := make([]byte, 4096)
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				chunks <- buf[:n]
			}
			if err != nil {
				readErr <- err
				return
			}
		}
	}()
	var scanner detachScanner
	for {
		var hold <-chan time.Time
		if scanner.holding() {
			hold = time.After(detachHoldDelay)
		}
		var out []byte
		var acts []detachAction
		select {
		case p := <-chunks:
			out, acts = scanner.feed(p)
		case <-hold:
			out, acts = scanner.flush()
		case <-readErr:
			if out, _ = scanner.flush(); len(out) > 0 {
				_ = ark.WritePtyInput(conn, out)
			}
			exit("")
			return
		}
		if len(out) > 0 {
			if werr := ark.WritePtyInput(conn, out); werr != nil {
				exit("Luhmann session ended.")
				return
			}
		}
		for _, a := range acts {
			switch a {
			case detachShowPrompt:
				showDetachPrompt() // R3138: acknowledge the escape
			case detachResolved:
				_ = ark.WritePtyRepaint(conn) // R3138: wipe the prompt (R3136)
			case detachNow:
				clearDetachPrompt() // R3138: wipe the help text before leaving
				exit("[detached]")
				return
			}
		}
	}
}

// openSetupPage opens the Luhmann setup page; a variable so tests open nothing.
var openSetupPage = ark.OpenExternal

// setupFromError reads a setup error out of a launch's failure: a 409 whose
// JSON body carries `error`, and `setup` when the UI can show the page. Any
// other failure gives "" (R3960).
// CRC: crc-PtyAttach.md | Seq: seq-luhmann-setup.md#1.6.1 | R3960
func setupFromError(err error) (msg, url string) {
	var pe *proxyStatusError
	if !errors.As(err, &pe) || pe.status != http.StatusConflict {
		return "", ""
	}
	var body struct {
		Error string `json:"error"`
		Setup string `json:"setup"`
	}
	if json.Unmarshal(pe.body, &body) != nil {
		return "", ""
	}
	return body.Error, body.Setup
}

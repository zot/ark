package ark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

// Setup reasons and states (R3957, R3958, R3975).
const (
	setupNoCLI     = "no CLI"
	setupSignedOut = "signed out"

	setupStateNoCLI     = "no-cli"
	setupStateSignedOut = "signed-out"
	setupStateSigningIn = "signing-in"
	setupStateReady     = "ready"

	// luhmannSetupPage is the page's path on the UI port (R3964).
	luhmannSetupPage = "/luhmann-setup.html"

	// signinVisit and signinPaste are what the CLI's sign-in prints before its
	// fallback URL and as its paste prompt (measured 2026-11-16; R3970).
	signinVisit = "visit: "
	signinPaste = "Paste code"
	// signinPromptEnd ends the paste prompt; the CLI's reply to a code follows
	// it on the same line (R3977).
	signinPromptEnd = ">"

	signinTimeout     = 10 * time.Minute // R3973
	authStatusTimeout = 30 * time.Second
	signinOutputCap   = 64 << 10 // keep the tail of a sign-in's output, never more
)

// LuhmannSetupError is a launch that cannot run because the CLI is missing or
// signed out. It carries the setup page's URL when the UI is running (R3959).
// CRC: crc-LuhmannSetup.md | R3957, R3958, R3959
type LuhmannSetupError struct {
	Reason string   // setupNoCLI or setupSignedOut
	Looked []string // the places searched, for setupNoCLI
	Detail string   // why the check read signed out
	URL    string   // the setup page, or "" with no UI
}

// Error says what is wrong, then where to fix it: the page when there is one,
// else what to do in words (R3959).
// CRC: crc-LuhmannSetup.md | R3959
func (e *LuhmannSetupError) Error() string {
	if e.Reason == setupNoCLI && e.URL == "" {
		return claudeNotFoundText(e.Looked)
	}
	var b strings.Builder
	if e.Reason == setupNoCLI {
		b.WriteString("Luhmann needs the Claude Code CLI, and ark could not find it.")
	} else {
		b.WriteString("Luhmann needs the Claude Code CLI signed in, and it is not")
		if e.Detail != "" {
			b.WriteString(" (" + e.Detail + ")")
		}
		b.WriteString(".")
	}
	if e.URL != "" {
		b.WriteString(" Set it up at " + e.URL)
	} else {
		b.WriteString(" Run `claude auth login` to sign it in.")
	}
	return b.String()
}

// parseAuthStatus reads `claude auth status` output. Only `loggedIn` decides;
// the JSON also carries the account's email and organization, which are never
// kept. Output that does not parse counts as signed out (R3958).
// CRC: crc-LuhmannSetup.md | R3958
func parseAuthStatus(out []byte) (bool, string) {
	var st struct {
		LoggedIn bool `json:"loggedIn"`
	}
	if err := json.Unmarshal(out, &st); err != nil {
		return false, "unreadable `claude auth status`: " + err.Error()
	}
	return st.LoggedIn, ""
}

// checkReady is the readiness check (R3957, R3958): a CLI, signed in. It is
// pure apart from the two functions it is handed, so every branch tests with
// fakes. It returns the CLI's path when ready.
// CRC: crc-LuhmannSetup.md | Seq: seq-luhmann-setup.md#1.3 | R3957, R3958, R3959
func checkReady(locate func() (string, error), authStatus func(string) ([]byte, error), url string) (string, error) {
	cli, err := locate()
	if err != nil {
		var nf *claudeNotFoundError
		if errors.As(err, &nf) {
			return "", &LuhmannSetupError{Reason: setupNoCLI, Looked: nf.looked, URL: url}
		}
		return "", err
	}
	out, err := authStatus(cli)
	if err != nil {
		return "", &LuhmannSetupError{Reason: setupSignedOut, Detail: err.Error(), URL: url}
	}
	if ok, detail := parseAuthStatus(out); !ok {
		return "", &LuhmannSetupError{Reason: setupSignedOut, Detail: detail, URL: url}
	}
	return cli, nil
}

// runAuthStatus runs `<cli> auth status`. The CLI exits 1 when signed out, so
// the exit code is ignored whenever there is output to read (R3958).
func runAuthStatus(cli string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), authStatusTimeout)
	defer cancel()
	out, err := hiddenCommandContext(ctx, cli, "auth", "status").Output()
	if len(out) == 0 && err != nil {
		return nil, err
	}
	return out, nil
}

// scanSigninOutput reads a sign-in's output so far: the fallback URL from its
// `visit:` line, whether the paste prompt has appeared, the CLI's reply to a
// pasted code, and the last non-empty line. The prompt ends with no newline, so
// the reply lands on the prompt's own line after its `>`, and this reads
// accumulated text rather than complete lines (R3970, R3977).
// CRC: crc-LuhmannSetup.md | R3970, R3972, R3977
func scanSigninOutput(out string) (url string, prompt bool, reply, last string) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if i := strings.Index(line, signinVisit); i >= 0 {
			if f := strings.Fields(line[i+len(signinVisit):]); len(f) > 0 {
				url = f[0]
			}
		}
		if i := strings.Index(line, signinPaste); i >= 0 {
			prompt = true
			if j := strings.Index(line[i:], signinPromptEnd); j >= 0 {
				reply = strings.TrimSpace(line[i+j+len(signinPromptEnd):])
			}
		}
		last = line
	}
	return url, prompt, reply, last
}

// setupState is the JSON `GET /luhmann/setup/state` answers (R3975).
type setupState struct {
	State  string   `json:"state"`
	Looked []string `json:"looked,omitempty"`
	URL    string   `json:"url,omitempty"`
	Prompt bool     `json:"prompt,omitempty"`
	Detail string   `json:"detail,omitempty"`
}

// signinProc is a running `claude auth login`: its stdin, and its end.
type signinProc interface {
	io.Writer
	Kill()
	Wait() error
}

// setupEnv is what LuhmannSetup asks of the server, as functions so tests fake
// every one of them.
type setupEnv struct {
	locate      func() (string, error)
	authStatus  func(cli string) ([]byte, error)
	override    func() bool   // [luhmann] command is set
	setupURL    func() string // the page on the UI port, or ""
	launch      func() (string, error)
	startSignin func(cli string) (signinProc, io.Reader, error)
}

// LuhmannSetup owns the sign-in the setup page drives, on its own actor, so the
// handlers and the sign-in's reader never share state unguarded.
// CRC: crc-LuhmannSetup.md | Seq: seq-luhmann-setup.md | R3969-R3976
type LuhmannSetup struct {
	env setupEnv
	svc *ChanSvc

	// actor state
	signin signinProc
	out    string // the running sign-in's output so far, capped
	detail string // the last failed sign-in's last line (R3972)
}

func newLuhmannSetup(env setupEnv) *LuhmannSetup {
	s := &LuhmannSetup{env: env, svc: newChanSvc(chanSvcSlots)}
	s.svc.start()
	return s
}

// check runs the readiness check with this setup's environment.
func (s *LuhmannSetup) check() (string, error) {
	return checkReady(s.env.locate, s.env.authStatus, s.env.setupURL())
}

// State is the page's view (R3975). The sign-in's state is read on the actor;
// the check, a process run, runs off it.
// CRC: crc-LuhmannSetup.md | Seq: seq-luhmann-setup.md#2.1 | R3975
func (s *LuhmannSetup) State() setupState {
	st, _ := svcSync(s.svc, func() (*setupState, error) {
		if s.signin == nil {
			return nil, nil
		}
		url, prompt, reply, _ := scanSigninOutput(s.out)
		return &setupState{State: setupStateSigningIn, URL: url, Prompt: prompt, Detail: reply}, nil // R3977
	})
	if st != nil {
		return *st
	}
	if s.env.override() {
		return setupState{State: setupStateReady}
	}
	return s.stateFromCheck()
}

func (s *LuhmannSetup) stateFromCheck() setupState {
	_, err := s.check()
	var se *LuhmannSetupError
	switch {
	case err == nil:
		return setupState{State: setupStateReady}
	case errors.As(err, &se) && se.Reason == setupNoCLI:
		return setupState{State: setupStateNoCLI, Looked: se.Looked}
	}
	detail := err.Error()
	if errors.As(err, &se) {
		detail = se.Detail
	}
	if d, _ := svcSync(s.svc, func() (string, error) { return s.detail, nil }); d != "" {
		detail = d
	}
	return setupState{State: setupStateSignedOut, Detail: detail}
}

// Login starts `<cli> auth login`, one at a time (R3969).
// CRC: crc-LuhmannSetup.md | Seq: seq-luhmann-setup.md#2.2 | R3969, R3973
func (s *LuhmannSetup) Login() error {
	return svcSyncVoid(s.svc, func() error {
		if s.signin != nil {
			return nil // R3969: the running one stands
		}
		cli, err := s.env.locate()
		if err != nil {
			return err
		}
		proc, out, err := s.env.startSignin(cli)
		if err != nil {
			return err
		}
		s.signin, s.out, s.detail = proc, "", ""
		go s.read(proc, out)
		return nil
	})
}

// read feeds the sign-in's output to the actor, then waits for its end, kills it
// at the timeout, and reads the state afresh off the actor (R3972, R3973).
// CRC: crc-LuhmannSetup.md | Seq: seq-luhmann-setup.md#2.2.3 | R3970, R3972, R3973
func (s *LuhmannSetup) read(proc signinProc, out io.Reader) {
	timer := time.AfterFunc(signinTimeout, proc.Kill)
	buf := make([]byte, 4096)
	for {
		n, err := out.Read(buf)
		if n > 0 {
			chunk := string(buf[:n])
			svc(s.svc, func() {
				s.out += chunk
				if len(s.out) > signinOutputCap {
					s.out = s.out[len(s.out)-signinOutputCap:]
				}
			})
		}
		if err != nil {
			break
		}
	}
	proc.Wait()
	timer.Stop()
	_, cerr := s.check()
	svc(s.svc, func() {
		_, _, _, last := scanSigninOutput(s.out)
		s.signin, s.out = nil, ""
		if cerr != nil {
			s.detail = last
		}
	})
}

// Close kills a running sign-in. The server's teardown calls it, because the
// process otherwise outlives the server, reparented, holding a pipe nobody
// reads, with the timeout that would have ended it gone too (measured
// 2026-11-16; R3978).
// CRC: crc-LuhmannSetup.md | R3978
func (s *LuhmannSetup) Close() {
	_ = svcSyncVoid(s.svc, func() error {
		if s.signin != nil {
			s.signin.Kill()
		}
		return nil
	})
}

// errNoSignin is a code sent with no sign-in running (R3971).
var errNoSignin = errors.New("no sign-in is running")

// Code writes a pasted code and a newline to the sign-in's stdin (R3971).
// CRC: crc-LuhmannSetup.md | Seq: seq-luhmann-setup.md#2.4 | R3971
func (s *LuhmannSetup) Code(code string) error {
	return svcSyncVoid(s.svc, func() error {
		if s.signin == nil {
			return errNoSignin
		}
		_, err := io.WriteString(s.signin, strings.TrimSpace(code)+"\n")
		return err
	})
}

// execSignin starts the real `<cli> auth login` with stdin and merged output
// piped. The output pipe closes when the process ends.
func execSignin(cli string) (signinProc, io.Reader, error) {
	cmd := hiddenCommand(cli, "auth", "login")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	p := &execSigninProc{cmd: cmd, stdin: stdin, done: make(chan error, 1)}
	go func() {
		err := cmd.Wait()
		pw.Close()
		p.done <- err
	}()
	return p, pr, nil
}

type execSigninProc struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	done  chan error
}

func (p *execSigninProc) Write(b []byte) (int, error) { return p.stdin.Write(b) }
func (p *execSigninProc) Kill()                       { _ = p.cmd.Process.Kill() }
func (p *execSigninProc) Wait() error                 { return <-p.done }

// --- HTTP, on the UI port ---------------------------------------------------

// loopbackOnly refuses a request from anywhere but this machine, since the
// setup endpoints run programs here (R3974).
// CRC: crc-LuhmannSetup.md | R3974
func loopbackOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackRequest(r) {
			http.Error(w, "the Luhmann setup endpoints answer only this machine", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

// routes are the setup endpoints, each loopback-only (R3974).
// CRC: crc-LuhmannSetup.md | R3974, R3975, R3969, R3971, R3976
func (s *LuhmannSetup) routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /luhmann/setup/state":   loopbackOnly(s.handleState),
		"POST /luhmann/setup/login":  loopbackOnly(s.handleLogin),
		"POST /luhmann/setup/code":   loopbackOnly(s.handleCode),
		"POST /luhmann/setup/launch": loopbackOnly(s.handleLaunch),
	}
}

func (s *LuhmannSetup) handleState(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.State())
}

func (s *LuhmannSetup) handleLogin(w http.ResponseWriter, _ *http.Request) {
	// A missing CLI is not a failure here: the state reports it.
	var nf *claudeNotFoundError
	if err := s.Login(); err != nil && !errors.As(err, &nf) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, s.State())
}

func (s *LuhmannSetup) handleCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Code) == "" {
		http.Error(w, "a code is required", http.StatusBadRequest)
		return
	}
	if err := s.Code(req.Code); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, s.State())
}

// handleLaunch runs the same launch as `POST /luhmann/launch`; a setup error
// answers with the state (R3976).
func (s *LuhmannSetup) handleLaunch(w http.ResponseWriter, _ *http.Request) {
	sid, err := s.env.launch()
	if err != nil {
		var se *LuhmannSetupError
		if errors.As(err, &se) {
			writeJSON(w, s.State())
			return
		}
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, map[string]string{"session": sid})
}

// luhmannSetupURL is the setup page on the UI port, or "" when the UI is not
// running (R3963).
// CRC: crc-Server.md | R3963
func (srv *Server) luhmannSetupURL() string {
	if srv.uiRuntime == nil || srv.uiPort == 0 {
		return ""
	}
	return fmt.Sprintf("http://%s:%d%s", uiHost, srv.uiPort, luhmannSetupPage)
}

// newServerLuhmannSetup wires a LuhmannSetup to the real server.
// CRC: crc-Server.md | R3956
func (srv *Server) newServerLuhmannSetup() *LuhmannSetup {
	return newLuhmannSetup(setupEnv{
		locate:     locateClaude,
		authStatus: runAuthStatus,
		override: func() bool {
			cmd, _ := Sync(srv.db, func(db *DB) ([]string, error) { return db.Config().Luhmann.Command, nil })
			return len(cmd) > 0
		},
		setupURL:    srv.luhmannSetupURL,
		launch:      func() (string, error) { return srv.ptyHost.Launch("", "") },
		startSignin: execSignin,
	})
}

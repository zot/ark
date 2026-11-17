package ark

// CRC: crc-LuhmannSetup.md | Test: test-LuhmannSetup.md | R3958, R3959, R3962, R3969-R3972, R3974

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

const testSetupURL = "http://127.0.0.1:4214/luhmann-setup.html"

func TestParseAuthStatus(t *testing.T) {
	if ok, _ := parseAuthStatus([]byte(`{"loggedIn": true, "email": "x"}`)); !ok {
		t.Error("loggedIn true read as signed out")
	}
	if ok, _ := parseAuthStatus([]byte(`{"loggedIn": false, "authMethod": "none"}`)); ok {
		t.Error("loggedIn false read as signed in")
	}
	if ok, detail := parseAuthStatus([]byte("not json")); ok || detail == "" {
		t.Errorf("unparseable: ok %v detail %q, want false with a detail", ok, detail)
	}
}

func authSays(out string) func(string) ([]byte, error) {
	return func(string) ([]byte, error) { return []byte(out), nil }
}

func found(string) func() (string, error) {
	return func() (string, error) { return "/bin/claude", nil }
}

func TestCheckReady(t *testing.T) {
	missing := func() (string, error) { return "", claudeNotFound([]string{"a", "b"}) }
	_, err := checkReady(missing, authSays(`{"loggedIn": true}`), testSetupURL)
	var se *LuhmannSetupError
	if !errors.As(err, &se) || se.Reason != setupNoCLI || strings.Join(se.Looked, ",") != "a,b" || se.URL != testSetupURL {
		t.Fatalf("no CLI: got %#v", err)
	}
	_, err = checkReady(found(""), authSays(`{"loggedIn": false}`), testSetupURL)
	if !errors.As(err, &se) || se.Reason != setupSignedOut || se.URL != testSetupURL {
		t.Fatalf("signed out: got %#v", err)
	}
	cli, err := checkReady(found(""), authSays(`{"loggedIn": true}`), testSetupURL)
	if err != nil || cli != "/bin/claude" {
		t.Fatalf("ready: got %q, %v", cli, err)
	}
}

func TestSetupErrorText(t *testing.T) {
	with := (&LuhmannSetupError{Reason: setupSignedOut, URL: testSetupURL}).Error()
	if !strings.Contains(with, testSetupURL) {
		t.Errorf("with a URL: %q does not name it", with)
	}
	without := (&LuhmannSetupError{Reason: setupSignedOut}).Error()
	if !strings.Contains(without, "claude auth login") || strings.Contains(without, "http") {
		t.Errorf("without a URL: %q", without)
	}
	noCLI := (&LuhmannSetupError{Reason: setupNoCLI, Looked: []string{"x"}}).Error()
	if !strings.Contains(noCLI, "- x") {
		t.Errorf("no CLI without a URL should be R3848's message: %q", noCLI)
	}
}

func TestScanSigninOutput(t *testing.T) {
	out := "Opening browser to sign in…\nIf the browser didn't open, visit: https://claude.com/x?y=1\nPaste code here if prompted > "
	url, prompt, reply, last := scanSigninOutput(out)
	if url != "https://claude.com/x?y=1" || !prompt || reply != "" || last != "Paste code here if prompted >" {
		t.Errorf("got url %q prompt %v reply %q last %q", url, prompt, reply, last)
	}
	// R3977: the CLI answers a bad code on the prompt's own line (measured).
	_, _, reply, _ = scanSigninOutput(out + "Invalid code. Please make sure the full code was copied.\n")
	if reply != "Invalid code. Please make sure the full code was copied." {
		t.Errorf("reply to a bad code: %q", reply)
	}
	if url, prompt, _, _ := scanSigninOutput("Opening browser"); url != "" || prompt {
		t.Errorf("no URL or prompt expected, got %q %v", url, prompt)
	}
}

// fakeSignin is a sign-in process whose output the test writes and ends.
type fakeSignin struct {
	mu     sync.Mutex
	stdin  strings.Builder
	killed bool
	out    *io.PipeWriter
	done   chan struct{}
}

func (f *fakeSignin) Write(b []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stdin.Write(b)
}
func (f *fakeSignin) Kill() {
	f.mu.Lock()
	f.killed = true
	f.mu.Unlock()
	f.out.Close()
}
func (f *fakeSignin) Wait() error { <-f.done; return nil }
func (f *fakeSignin) typed() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stdin.String()
}

func waitSetup(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestSigninLifecycle(t *testing.T) {
	var started int
	var proc *fakeSignin
	s := newLuhmannSetup(setupEnv{
		locate:     found(""),
		authStatus: authSays(`{"loggedIn": false}`),
		override:   func() bool { return false },
		setupURL:   func() string { return testSetupURL },
		startSignin: func(string) (signinProc, io.Reader, error) {
			started++
			pr, pw := io.Pipe()
			proc = &fakeSignin{out: pw, done: make(chan struct{})}
			return proc, pr, nil
		},
	})
	if err := s.Code("x"); !errors.Is(err, errNoSignin) {
		t.Fatalf("code with nothing running: %v", err)
	}
	if err := s.Login(); err != nil {
		t.Fatal(err)
	}
	if err := s.Login(); err != nil {
		t.Fatal(err)
	}
	if started != 1 {
		t.Fatalf("started %d sign-ins, want 1", started)
	}
	go proc.out.Write([]byte("visit: https://claude.com/u\nlast words\n"))
	waitSetup(t, "the URL", func() bool { return s.State().URL == "https://claude.com/u" })
	if st := s.State(); st.State != setupStateSigningIn {
		t.Fatalf("while running: %+v", st)
	}
	if err := s.Code(" abc "); err != nil {
		t.Fatal(err)
	}
	if got := proc.typed(); got != "abc\n" {
		t.Fatalf("stdin got %q", got)
	}
	proc.out.Close()
	close(proc.done)
	waitSetup(t, "the end", func() bool { return s.State().State != setupStateSigningIn })
	if st := s.State(); st.State != setupStateSignedOut || st.Detail != "last words" {
		t.Fatalf("after a failed sign-in: %+v", st)
	}
}

func TestSetupLoopbackOnly(t *testing.T) {
	s := newLuhmannSetup(setupEnv{
		locate:     found(""),
		authStatus: authSays(`{"loggedIn": true}`),
		override:   func() bool { return false },
		setupURL:   func() string { return "" },
	})
	h := s.routes()["GET /luhmann/setup/state"]
	for addr, want := range map[string]int{"10.0.0.5:1234": http.StatusForbidden, "127.0.0.1:1234": http.StatusOK} {
		r := httptest.NewRequest("GET", "/luhmann/setup/state", nil)
		r.RemoteAddr = addr
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != want {
			t.Errorf("%s: got %d, want %d", addr, w.Code, want)
		}
	}
}

func TestLaunchOutcomeCarriesSetup(t *testing.T) {
	got := string(launchOutcomeContent("", &LuhmannSetupError{Reason: setupSignedOut, URL: testSetupURL}))
	if !strings.Contains(got, "@"+tagLuhmannLaunchFailed+": ") || !strings.Contains(got, "@"+tagLuhmannSetup+": "+testSetupURL+"\n") {
		t.Errorf("setup error outcome: %q", got)
	}
	if got := string(launchOutcomeContent("", errors.New("boom"))); strings.Contains(got, tagLuhmannSetup) {
		t.Errorf("plain error outcome names the page: %q", got)
	}
}

// Test: test-LuhmannSetup.md — every launch without an override runs the check (R3956)
func TestLuhmannChildArgvRunsCheck(t *testing.T) {
	ran := false
	notReady := func() (string, error) {
		ran = true
		return "", &LuhmannSetupError{Reason: setupSignedOut}
	}
	var se *LuhmannSetupError
	if _, err := luhmannChildArgv(LuhmannConfig{}, "", notReady); !ran || !errors.As(err, &se) {
		t.Fatalf("no override: ran %v, err %v; want the check's setup error", ran, err)
	}
	ran = false
	argv, err := luhmannChildArgv(LuhmannConfig{Command: []string{"stand-in"}}, "", notReady)
	if ran || err != nil || len(argv) == 0 || argv[0] != "stand-in" {
		t.Fatalf("override: ran %v, argv %v, err %v; want the override, unchecked", ran, argv, err)
	}
	ready := func() (string, error) { return "/found/claude", nil }
	if argv, err := luhmannChildArgv(LuhmannConfig{}, "", ready); err != nil || argv[0] != "/found/claude" {
		t.Fatalf("ready: argv %v, err %v; want the checked CLI", argv, err)
	}
}

// Test: test-LuhmannSetup.md — teardown kills the sign-in (R3978)
func TestCloseKillsSignin(t *testing.T) {
	var proc *fakeSignin
	s := newLuhmannSetup(setupEnv{
		locate:     found(""),
		authStatus: authSays(`{"loggedIn": false}`),
		override:   func() bool { return false },
		setupURL:   func() string { return "" },
		startSignin: func(string) (signinProc, io.Reader, error) {
			pr, pw := io.Pipe()
			proc = &fakeSignin{out: pw, done: make(chan struct{})}
			return proc, pr, nil
		},
	})
	if err := s.Login(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	proc.mu.Lock()
	killed := proc.killed
	proc.mu.Unlock()
	close(proc.done)
	if !killed {
		t.Fatal("Close left the sign-in running")
	}
}

// TestSetupPageReadySaysNextStep reads the setup page's Ready view: a user back
// from the claude.ai sign-in tab must be told the tab can close and that Start
// Luhmann is the next step.
// CRC: crc-LuhmannSetup.md | Test: test-LuhmannSetup.md | R3991
func TestSetupPageReadySaysNextStep(t *testing.T) {
	page, err := os.ReadFile("install/html/luhmann-setup.html")
	if err != nil {
		t.Fatal(err)
	}
	src := string(page)
	start := strings.Index(src, `"ready": () => ({`)
	if start < 0 {
		t.Fatal("no ready view in the setup page")
	}
	view := src[start:]
	if end := strings.Index(view, "}),"); end > 0 {
		view = view[:end]
	}
	for _, want := range []string{"signed in", "sign-in tab", "Start Luhmann"} {
		if !strings.Contains(view, want) {
			t.Errorf("ready view does not mention %q:\n%s", want, view)
		}
	}
}

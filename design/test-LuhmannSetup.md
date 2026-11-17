# Test Design: LuhmannSetup
**Requirements:** R3956, R3958-3960, R3962, R3969-3972, R3974, R3977, R3978
**Source:** crc-LuhmannSetup.md

## Test: auth status parsing
**Purpose:** only `loggedIn` decides; unparseable is signed out (R3958)
**Input:** `{"loggedIn": true, "email": "x"}`, `{"loggedIn": false}`, `not json`
**Expected:** true; false; false with a parse-error detail
**Refs:** crc-LuhmannSetup.md
**Code:** luhmann_setup_test.go
**Alarm:** 1
**Fire alarm:** make parseAuthStatus treat any output that parses as signed in; red on `{"loggedIn": false}`
**Inject:** luhmann_setup.go:parseAuthStatus
@alarm-hash: 4e2809c7621079ad
**Pulled:** 2026-11-16 — 2026-11-16 — rang: TestParseAuthStatus read loggedIn false as signed in

## Test: the check
**Purpose:** a locator miss is no CLI with the places looked; a signed-out status is signed out; both carry the URL (R3957-R3959)
**Input:** fake locate returning `*claudeNotFoundError{[a, b]}`; fake locate ok with authStatus `{"loggedIn": false}`; both ok and true
**Expected:** `LuhmannSetupError{no CLI, Looked [a b], URL}`; `{signed out}`; the CLI path and nil
**Refs:** crc-LuhmannSetup.md, seq-luhmann-setup.md
**Code:** luhmann_setup_test.go
**Alarm:** 2
**Fire alarm:** skip the auth-status step in checkReady; red: signed out reads ready
**Inject:** luhmann_setup.go:checkReady
@alarm-hash: df72c71b1420cceb
**Pulled:** 2026-11-16 — 2026-11-16 — rang: TestCheckReady got nil for a signed-out CLI

## Test: setup error text
**Purpose:** with a URL the message points at the page; without one it says what to do in words (R3959)
**Input:** a signed-out error with URL `http://127.0.0.1:4214/luhmann-setup.html`; the same with none
**Expected:** the first contains the URL; the second contains `claude auth login` and no URL
**Refs:** crc-LuhmannSetup.md
**Code:** luhmann_setup_test.go

## Test: sign-in output scanning
**Purpose:** the fallback URL, the paste prompt, and the CLI's reply to a pasted code are picked out (R3970, R3977)
**Input:** the measured output, `Opening browser to sign in…`, then `If the browser didn't open, visit: https://claude.com/x?y=1`, then `Paste code here if prompted >` with no newline; and `Opening browser` alone
**Expected:** url `https://claude.com/x?y=1`, prompt true, last the prompt line; for the second, neither
**Refs:** crc-LuhmannSetup.md
**Code:** luhmann_setup_test.go
**Alarm:** 6
**Fire alarm:** stop scanSigninOutput reading the text after the prompt's `>`; red: the reply to a bad code is empty (R3977)
**Inject:** luhmann_setup.go:scanSigninOutput
@alarm-hash: a56031f01474afc9
**Pulled:** 2026-11-16 — 2026-11-16 — rang: TestScanSigninOutput read an empty reply to a bad code

## Test: sign-in lifecycle
**Purpose:** one sign-in at a time, a code reaches stdin, the end leaves the last line as detail when still signed out (R3969, R3971, R3972)
**Input:** a LuhmannSetup with a fake signinProc and an authStatus that stays signed out; Login twice, Code("abc"), the fake prints two lines and exits
**Expected:** one process started; stdin received `abc\n`; State while running is `signing-in` with the URL; after exit `signed-out` with the last line as detail; Code with nothing running errors
**Refs:** crc-LuhmannSetup.md, seq-luhmann-setup.md
**Code:** luhmann_setup_test.go
**Alarm:** 3
**Fire alarm:** let Login start a new process when one is running; red: two processes started
**Inject:** luhmann_setup.go:LuhmannSetup.Login
@alarm-hash: b0e6e63613ff0262
**Pulled:** 2026-11-16 — 2026-11-16 — rang: TestSigninLifecycle started 2 sign-ins, want 1

## Test: loopback only
**Purpose:** the setup endpoints refuse a non-loopback request (R3974)
**Input:** `GET /luhmann/setup/state` with RemoteAddr `10.0.0.5:1234`, then `127.0.0.1:1234`
**Expected:** 403, then 200
**Refs:** crc-LuhmannSetup.md
**Code:** luhmann_setup_test.go
**Alarm:** 4
**Fire alarm:** register the state handler without its loopbackOnly wrapper; red: 200 for 10.0.0.5
**Inject:** luhmann_setup.go:LuhmannSetup.routes
@alarm-hash: 891f7a7df1a3f0d5
**Pulled:** 2026-11-16 — 2026-11-16 — rang: TestSetupLoopbackOnly got 200 for 10.0.0.5

## Test: launch outcome carries the page
**Purpose:** a setup error's failure outcome adds `@luhmann-setup:` (R3962)
**Input:** launchOutcomeContent with a LuhmannSetupError carrying a URL; with a plain error
**Expected:** both tags for the first; only `@luhmann-launch-failed:` for the second
**Refs:** crc-Server.md
**Code:** luhmann_setup_test.go

## Test: the CLI opens the page
**Purpose:** a 409 with `setup` prints the URL, opens it, and fails (R3960)
**Input:** setupFromError on a proxyStatusError{409, `{"error":"x","setup":"http://h/p"}`}; on a 409 with a plain body
**Expected:** `http://h/p`; empty
**Refs:** crc-PtyAttach.md
**Code:** cmd/ark/luhmann_setup_cli_test.go

## Test: every launch runs the check
**Purpose:** without a `command` override the check runs first and its CLI is the one the argv names; with an override nothing is checked (R3956)
**Input:** luhmannChildArgv with a zero LuhmannConfig and a check that fails; with `Command: [stand-in]`; with a check returning `/found/claude`
**Expected:** the check's setup error; the override argv with the check never run; argv[0] `/found/claude`
**Refs:** crc-Server.md, seq-luhmann-setup.md
**Code:** luhmann_setup_test.go
**Alarm:** 5
**Fire alarm:** make luhmannChildArgv take the override branch always (skip the check); red: no setup error without an override. Found by the past-the-list probe after simplification, when the whole suite stayed green with the check disabled
**Inject:** pty_server.go:luhmannChildArgv
@alarm-hash: e07297f4f263d132
**Pulled:** 2026-11-16 — 2026-11-16 — rang: TestLuhmannChildArgvRunsCheck got no setup error with the check skipped

## Test: teardown kills the sign-in
**Purpose:** Close kills a running sign-in, so none outlives the server (R3978)
**Input:** a LuhmannSetup with a fake signinProc; Login, then Close
**Expected:** the fake was killed
**Refs:** crc-LuhmannSetup.md
**Code:** luhmann_setup_test.go
**Alarm:** 7
**Fire alarm:** make Close do nothing; red: the fake is never killed
**Inject:** luhmann_setup.go:LuhmannSetup.Close
@alarm-hash: f7700e024c69d50c
**Pulled:** 2026-11-16 — 2026-11-16 — rang: TestCloseKillsSignin, Close left the sign-in running

## Test: the Ready view says the next step
**Purpose:** the Ready state tells a user back from the sign-in tab that Claude Code is signed in, that the tab can close, and that Start Luhmann is next (R3991)
**Input:** the page source, `install/html/luhmann-setup.html`; its `ready` view
**Expected:** the view mentions "signed in", "sign-in tab" and "Start Luhmann"
**Refs:** crc-LuhmannSetup.md, ui-luhmann-setup-page.md
**Code:** luhmann_setup_test.go
**Alarm:** 8
**Fire alarm:** put back the old Ready view (text "Claude Code is ready.", empty body); red: the view does not mention "signed in" or "sign-in tab"
**Inject:** install/html/luhmann-setup.html:views
@alarm-hash: 53ff204fcb1074bd
**Pulled:** 2026-11-17 — 2026-11-17 — rang: TestSetupPageReadySaysNextStep, the old Ready view mentions neither "signed in" nor "sign-in tab"

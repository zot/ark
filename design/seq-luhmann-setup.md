# Sequence: Luhmann Setup
**Requirements:** R3956-R3962, R3969-R3973, R3976

## Flow: a launch runs the check

```
1. caller (CLI POST /luhmann/launch | sys.luhmannLaunch | POST /luhmann/setup/launch)
   1.1. PtyHost.LaunchReserved ──> env.LuhmannChildArgv(model)            (Server)
   1.2. Server: [luhmann] command set? → EffectiveChildArgv as before, no check
   1.3. checkReady(locateClaude, authStatus, setupURL)
        1.3.1. locate → *claudeNotFoundError → LuhmannSetupError{no CLI, looked, url}
        1.3.2. <cli> auth status → parseAuthStatus → !loggedIn → LuhmannSetupError{signed out, detail, url}
        1.3.3. ready → cli
   1.4. EffectiveChildArgv(model, func() { return cli }) → argv; fork as before
   1.5. on error: PublishLaunchOutcome("", err)
        1.5.1. @luhmann-launch-failed: <message>, plus @luhmann-setup: <url> for a LuhmannSetupError
   1.6. POST /luhmann/launch: LuhmannSetupError → 409 {"error", "setup"}
        1.6.1. CLI: proxyStatusError 409 with setup → print error + URL, OpenExternal(url), exit 1
```

## Flow: the page signs the CLI in

```
2. browser loads /luhmann-setup.html ──> GET /luhmann/setup/state
   2.1. LuhmannSetup.State: signing-in | ready (override) | checkReady → no-cli | signed-out | ready
   2.2. Sign in ──> POST /luhmann/setup/login
        2.2.1. actor: a sign-in already running → State
        2.2.2. locate cli; start `<cli> auth login`, stdin piped; clear detail; arm 10-minute kill
        2.2.3. reader goroutine: each output chunk → actor: scanSigninOutput (url, prompt), lastLine
   2.3. page polls state every 2 s: signing-in with url (link) and prompt
   2.4. Submit code ──> POST /luhmann/setup/code {"code"} → actor writes code + "\n" to stdin
   2.5. process exits ──> actor ended: drop sign-in; still signed out → detail = lastLine
   2.6. next state read: ready → Start Luhmann ──> POST /luhmann/setup/launch → open /luhmann-terminal.html
```

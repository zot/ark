# Test Design: HiddenCommand
**Requirements:** R3979-3981
**Source:** crc-Server.md

## Test: one door for subprocesses
**Purpose:** no non-test file in package `ark` starts a process except through hiddenCommand, bar the two exemptions and their reasons (R3980)
**Input:** every non-test `.go` file at the module root, scanned for `exec.Command(` and `exec.CommandContext(`
**Expected:** hits only in proc.go, `pty_backend_unix.go` and nano.go; any other hit fails naming its file and line
**Refs:** crc-Server.md
**Code:** proc_test.go
**Alarm:** 1
**Fire alarm:** put luhmann_setup.go's `auth status` back on `exec.CommandContext`; red names `luhmann_setup.go` and its line
**Inject:** luhmann_setup.go:runAuthStatus
@alarm-hash: 4cabca9510d5aa3f
**Pulled:** 2026-11-16 — 2026-11-16 — rang: TestOneDoorForSubprocesses named luhmann_setup.go:118

## Test: unchanged off Windows
**Purpose:** on other platforms the helper builds what `exec.Command` would (R3981)
**Input:** hiddenCommand("echo", "hi") on Linux
**Expected:** same Path and Args as `exec.Command("echo", "hi")`, SysProcAttr nil, and it runs
**Refs:** crc-Server.md
**Code:** proc_test.go

## Test: no window on Windows
**Purpose:** the Windows build sets `CREATE_NO_WINDOW` (R3979)
**Input:** hiddenCommand("cmd") built for Windows
**Expected:** SysProcAttr.CreationFlags has `CREATE_NO_WINDOW`
**Refs:** crc-Server.md
**Code:** proc_windows_test.go (runs only on Windows; compiled on Linux with `GOOS=windows go vet`)
**Alarm:** 2
**Fire alarm:** make hideConsole leave CreationFlags alone; red on Windows: `no CREATE_NO_WINDOW` (pulled on `windows-gpu` from a scheduled task via `winrun.sh`, the test binary cross-compiled)
**Inject:** proc_windows.go:hideConsole
@alarm-hash: 2f542b5c9a521834
**Pulled:** 2026-11-16 — 2026-11-16 — rang on windows-gpu: TestHiddenCommandNoWindow found CreationFlags 0

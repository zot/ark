# Test Design: `ark ui` opens the UI
**Source:** crc-UIOpener.md

The decision runs with injected effects: no server, no browser. The console
hide and the message box are Windows calls verified live at the desktop. The
property that hides when violated: a running server being started again, or
`ark ui` waiting a full minute on a server that is already up without its UI.

## Test: no server, ark ui starts one and waits the long wait
**Purpose:** Running false → Start once, WaitUI with 60 s, Open the reported port (R3982, R3983)
**Input:** Running false; Start, WaitUI and Open recording their calls; WaitUI answers 4214
**Expected:** Start called once, WaitUI limit 60 s, Open `http://127.0.0.1:4214`, opened true, the start announced on Out
**Refs:** crc-UIOpener.md, seq-ui-open.md#1.2.1, seq-ui-open.md#1.2.2
**Code:** cmd/ark/ui_open_test.go
**Alarm:** 1
**Fire alarm:** drop the Start call; the start count reads 0
**Inject:** cmd/ark/ui_open.go:Run
@alarm-hash: 24674c74f9ae0bb4
**Pulled:** 2026-11-16 — rang: Start called 0 times, want 1

## Test: a running server is not started again
**Purpose:** Running true → no Start, WaitUI with the short 5 s wait (R3983)
**Input:** Running true; recording effects; WaitUI answers 4215
**Expected:** Start never called, WaitUI limit 5 s, Open the 4215 URL, nothing announced
**Refs:** crc-UIOpener.md, seq-ui-open.md#1.2.2
**Code:** cmd/ark/ui_open_test.go
**Alarm:** 2
**Fire alarm:** use the 60 s wait for a running server too; the limit reads 60 s
**Inject:** cmd/ark/ui_open.go:Run
@alarm-hash: 24674c74f9ae0bb4
**Pulled:** 2026-11-16 — rang: WaitUI limit 1m0s, want 5s for a running server

## Test: failures are errors, a browser that will not open is not
**Purpose:** a failed Start and a WaitUI timeout return errors and open nothing; a failed Open returns opened false and no error (R3984)
**Input:** three rows: Start fails; WaitUI fails; Open fails
**Expected:** error and no Open; error and no Open; nil error, opened false, the URL returned
**Refs:** crc-UIOpener.md, seq-ui-open.md#1.2.3
**Code:** cmd/ark/ui_open_test.go
**Alarm:** 3
**Fire alarm:** return the Open error as Run's error; the open-fails row goes red
**Inject:** cmd/ark/ui_open.go:Run
@alarm-hash: 24674c74f9ae0bb4
**Pulled:** 2026-11-16 — rang: open fails: err = boom, want error false

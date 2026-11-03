# Test Design: Opener
**Source:** crc-Opener.md

`openerCommand` is pure, so each platform's choice is tested from Linux.
Launching the opener (`OpenExternal`) needs a desktop and is checked live
(graphic-user Item 3).

## Test: each platform's opener
**Purpose:** macOS gets `open`, Windows gets `rundll32
url.dll,FileProtocolHandler`, Linux and any other GOOS get `xdg-open`, and
the target is passed as one argument, unmodified (R3781).
**Input:** `openerCommand` for darwin, windows, linux and freebsd, with a URL
holding `&` and `?` (`http://127.0.0.1:1234/?a=1&b=2`).
**Expected:** the program and arguments above; the target is the last
argument, byte for byte.
**Refs:** crc-Opener.md
**Code:** opener_test.go
**Alarm:** 1
**Fire alarm:** delete the `windows` case, the defect that left `ark ui open`
unable to open a browser on Windows; the windows case goes red with
`rundll32` expected and `xdg-open` got.
**Inject:** opener.go:openerCommand
@alarm-hash: 86aabbe4d7cf2a7a
**Pulled:** 2026-11-03 — rang: `windows: got xdg-open [...], want rundll32 ["url.dll,FileProtocolHandler" ...]`; restore diff empty

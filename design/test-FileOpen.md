# Test Design: FileOpen
**Source:** crc-Server.md

## Test: the opener runs only for a local request and an indexed file
**Purpose:** R3939 — the opener runs on the server's machine, so a request from elsewhere must not reach it, and the endpoint must not open what `mcp.open` would refuse.
**Input:** a stubbed opener; POSTs from IPv4 and IPv6 loopback for an indexed file, from a remote address for it, from loopback for an unindexed file, and with no path.
**Expected:** 204, 204, 403, 403, 400; the stub saw the indexed file twice and nothing else.
**Refs:** crc-Server.md
**Code:** fileopen_test.go
**Alarm:** 1
**Fire alarm:** drop the loopback refusal; red is the remote request answering 204 and the stub seeing a third open.
**Inject:** server.go:Server.handleFileOpen
@alarm-hash: b8fe9a4cc7cc4885
**Pulled:** 2026-11-12 — rang: `remote, indexed → 204, want 403`, and the stub saw a third open.

## Test: the open button shows only where it can work
**Purpose:** R3940 — the button must not be offered to a remote viewer, for an unindexed file, or in an embedded preview.
**Input:** content renders of an indexed file from loopback and from a remote address, of an unindexed file from loopback, and of the indexed file with `toggle=false`.
**Expected:** `ShowOpen` true only for the first.
**Refs:** crc-Server.md
**Code:** fileopen_test.go
**Alarm:** 2
**Fire alarm:** drop the `isLoopbackRequest` term from `ShowOpen`; red is the remote render showing the button.
**Inject:** server.go:Server.newContentRender
@alarm-hash: 008005004e0e3d5d
**Pulled:** 2026-11-12 — rang: `remote request: open button shown, but it would open on the server's machine`.

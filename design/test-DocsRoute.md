# Test Design: DocsRoute
**Source:** crc-Server.md

## Test: the documentation route reaches the browser past ui-engine's /api/ catch-all
**Purpose:** R3934 — the Documentation link loads only if `GET /api/resource/` on the UI port reaches Frictionless's handler rather than ui-engine's POST-only `/api/` catch-all, and only that route may be mirrored.
**Input:** a mux carrying a stand-in for ui-engine's `/api/` catch-all (405), with `mountDocsRoute` given a register function that mounts a documentation handler and a `ui_run` handler.
**Expected:** `GET /api/resource/intro.md` and `GET /api/resource/` reach the documentation handler; `POST /api/ui_run` still gets the catch-all's 405.
**Refs:** crc-Server.md
**Code:** docsroute_test.go
**Alarm:** 1
**Fire alarm:** drop the `handle` call in `mountDocsRoute`, the state before R3934; red is `GET /api/resource/intro.md` answering 405.
**Inject:** server.go:mountDocsRoute
@alarm-hash: a9215210db313ac1
**Pulled:** 2026-11-12 — rang: `GET /api/resource/intro.md` and `GET /api/resource/` both answered 405 from the catch-all stand-in.

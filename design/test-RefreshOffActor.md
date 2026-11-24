# Test Design: RefreshOffActor
**Source:** crc-DB.md

Guards R4029 to R4031: with a server, plain `ark refresh` lists, removes and
dispatches on the DB actor, re-chunks each stale file off it with the strategy
it was indexed with, waits, and reports the files it could not refresh. The hold
seam is #276's `addHook`, whose scan stage reports every waited scan.

## Test: one stale file is re-chunked off the actor
**Purpose:** the old path's single-file case (prepared and stored inline on the actor) now runs off it, and the refresh waits (R4029, R4030)
**Input:** one indexed markdown file rewritten and moved forward in time; `addHook` blocking the scan stage; `RefreshOffActor` on a goroutine
**Expected:** the hook is reached; a `SyncVoid` probe answers within 5 s; the refresh has not returned; after release it returns nothing failed and the file is fresh
**Refs:** crc-DB.md, crc-FileScanActor.md, seq-add.md
**Code:** refresh_offactor_test.go
**Alarm:** 1
**Fire alarm:** restore the old path: `RefreshOffActor` runs `db.Refresh` inside `SyncVoid`; red with "refresh finished (err <nil>) without reaching its off-actor prepare: it chunked on the DB actor". A second injection, no waiting (skip `waitScanOutcomes`), is red with "refresh returned (err <nil>) while a file was still being re-chunked"
**Inject:** db.go:DB.RefreshOffActor
@alarm-hash: ecd2adecdd15796d
**Pulled:** 2026-11-24 — both rang, after the #278 simplification pass (it changed nothing): the old SyncVoid(db.Refresh) path gave `refresh finished (err <nil>) without reaching its off-actor prepare: it chunked on the DB actor`; no waiting gave `refresh returned (err <nil>) while a file was still being re-chunked`

## Test: several stale files are re-chunked off the actor
**Purpose:** the old path's worker pool, which the actor waited on, is gone: each file is its own scan (R4029)
**Input:** two indexed files, both made stale; the same hold
**Expected:** as above, with both files fresh
**Refs:** crc-DB.md, seq-add.md
**Code:** refresh_offactor_test.go
**Alarm:** 2
**Fire alarm:** restore the old path, as above; red with "refresh finished (err <nil>) without reaching its off-actor prepare"
**Inject:** db.go:DB.RefreshOffActor
@alarm-hash: ecd2adecdd15796d
**Pulled:** 2026-11-24 — rang, after the #278 simplification pass (it changed nothing): `refresh finished (err <nil>) without reaching its off-actor prepare: it chunked on the DB actor`

## Test: failures are reported, no chunks among them
**Purpose:** a failed store and a file that now yields no chunks both come back with their causes, and the other file is refreshed (R4031)
**Input:** a chat-jsonl source; `good.md`, `bad.md` (its store fails) and `chat.jsonl` (indexed with a message record, rewritten to only a summary record), all stale
**Expected:** exactly two failures, `bad.md` with the cause `injected store failure` and `chat.jsonl` naming no chunks; `good.md` fresh
**Refs:** crc-DB.md, seq-add.md
**Code:** refresh_offactor_test.go
**Alarm:** 3
**Fire alarm:** pass `false` for noChunksFails in `RefreshOffActor`; red with "refresh reported [{… bad.md …}]; want … chat.jsonl with no chunks"
**Inject:** db.go:DB.RefreshOffActor
@alarm-hash: ecd2adecdd15796d
**Pulled:** 2026-11-24 — rang, after the #278 simplification pass (it changed nothing): `refresh reported [{… bad.md Error:injected store failure}]; want … chat.jsonl with no chunks`

## Test: the stored strategy is kept
**Purpose:** a file indexed with an explicit strategy is re-chunked with it, not the source's default (R4029)
**Input:** a source defaulting to lines; `a.md` added as markdown, then made stale
**Expected:** after the refresh the file is fresh with strategy markdown
**Refs:** crc-DB.md
**Code:** refresh_offactor_test.go
**Alarm:** 4
**Fire alarm:** dispatch with `scanOpts{}` instead of the stored strategy; red with "after refresh: {… Strategy:lines}; want fresh under markdown"
**Inject:** db.go:DB.RefreshOffActor
@alarm-hash: ecd2adecdd15796d
**Pulled:** 2026-11-24 — rang, after the #278 simplification pass (it changed nothing): `after refresh: {… Status:fresh … Strategy:lines}; want fresh under markdown`

## Test: a vanished file is removed
**Purpose:** the refresh still removes a file gone from disk (R4029, R3803)
**Input:** `keep.md` and `gone.md` indexed; `gone.md` deleted
**Expected:** `gone.md` is no longer indexed; `keep.md` still is
**Refs:** crc-DB.md
**Code:** refresh_offactor_test.go
**Alarm:** 5
**Fire alarm:** drop the `RemoveFiles` loop in `RefreshOffActor`; red with "a file that vanished from disk is still indexed after the refresh"
**Inject:** db.go:DB.RefreshOffActor
@alarm-hash: ecd2adecdd15796d
**Pulled:** 2026-11-24 — rang, after the #278 simplification pass (it changed nothing): `a file that vanished from disk is still indexed after the refresh`

## Test: /refresh replies with the failures
**Purpose:** `POST /refresh` answers status ok, or status failed with `failed` (R4031)
**Input:** one stale file whose store fails; `handleRefresh`, then again with the hook removed and the file stale again
**Expected:** first `status: failed` naming the file; then `status: ok`, nothing failed
**Refs:** crc-Server.md
**Code:** refresh_offactor_test.go
**Alarm:** 6
**Fire alarm:** `handleRefresh` leaves the reply at status ok without `failed`; red with "failing refresh replied {Status:ok Failed:[]}"
**Inject:** server.go:Server.handleRefresh
@alarm-hash: 0d5ad773eb3ef9c8
**Pulled:** 2026-11-24 — rang, after the #278 simplification pass (it changed nothing): `failing refresh replied {Status:ok Failed:[]}`

## Test: ark refresh prints failures and exits non-zero
**Purpose:** through a server, the CLI prints `refresh complete`, then the add's failure list, and exits non-zero (R4031)
**Input:** a socket serving `/refresh` with one failed file; `ark refresh` in a child process
**Expected:** a non-zero exit; stdout holds `refresh complete`, a blank line, the heading and the bullet
**Refs:** crc-CLI.md
**Code:** cmd/ark/add_failures_test.go
**Alarm:** 7
**Fire alarm:** `cmdRefresh` ignores `resp.Failed`; red with "ark /refresh with a failed file exited <nil>; want a non-zero exit"
**Inject:** cmd/ark/main.go:cmdRefresh
@alarm-hash: 32729027e3365c69
**Pulled:** 2026-11-24 — rang, after the #278 simplification pass (it changed nothing): `ark /refresh with a failed file exited <nil>; want a non-zero exit`

# Test Design: ScanOffActor
**Source:** crc-DB.md

Guards R3358, R4024 to R4028: with a server, `ark scan` and the scan after a
schedule fires walk and chunk off the DB actor, wait for their files, record the
`unindexable` candidates R3358 needs, and report failures as an add does. Most of
these properties are invisible when violated: a scan on the actor gives the same
index, and a candidate that is never recorded looks exactly like a clean scan.
The hold seam is #276's `addHook` (`holdAdd`, `probeActor` in `add_scan_test.go`).

## Test: the walk leaves the actor free
**Purpose:** a scan's walk of every source runs off the DB actor (R4025)
**Input:** a real DB with one markdown source and one new file; `addHook` blocking the walk stage; `ScanOffActor` on a goroutine
**Expected:** the hook is reached; a `SyncVoid` probe answers within 5 s; the scan has not returned; after release it returns nil
**Refs:** crc-DB.md, seq-add.md
**Code:** scan_offactor_test.go
**Alarm:** 1
**Fire alarm:** restore the old path: `ScanOffActor` runs `db.Scan` inside `Sync`; red with "scan finished (err <nil>) without reaching its off-actor walk: it ran on the DB actor"
**Inject:** db.go:DB.ScanOffActor
@alarm-hash: 25a90158a6a92b26
**Pulled:** 2026-11-24 — rang, re-pulled after #278 changed the code around it: `scan finished (err <nil>) without reaching its off-actor walk: it ran on the DB actor` *Earlier —* 2026-11-24 — rang, after the simplification pass: `scan finished (err <nil>) without reaching its off-actor walk: it ran on the DB actor`

## Test: chunking leaves the actor free, and the scan waits
**Purpose:** each new file's chunking runs off the DB actor, and the scan returns only once it is stored (R4025, R4026)
**Input:** one new markdown file; `addHook` blocking the scan stage; `ScanOffActor` on a goroutine
**Expected:** the hook is reached; the probe answers; the scan has not returned; after release it returns with the file indexed, one new file, nothing failed
**Refs:** crc-DB.md, crc-FileScanActor.md, seq-add.md
**Code:** scan_offactor_test.go
**Alarm:** 2
**Fire alarm:** in `applyWalk`, index each new file with `db.indexer.AddFile` on the actor instead of `startAddScan`; red with "scan finished … without reaching its off-actor scan". A second injection, no waiting (`ScanOffActor` skips `waitScanOutcomes`), is red with "scan returned before its new file was indexed" (or, when the return wins the race to the hold, "scan returned (err <nil>) while its scan was still running")
**Inject:** db.go:DB.applyWalk, db.go:DB.ScanOffActor
@alarm-hash: 8519b659d71a7c58
**Pulled:** 2026-11-24 — both rang, re-pulled after #278 changed the code around it: `scan finished (err <nil>) without reaching its off-actor scan` and, for no waiting, `scan returned (err <nil>) while its scan was still running` *Earlier —* 2026-11-24 — both rang, after the simplification pass: AddFile on the actor gave `scan finished (err <nil>) without reaching its off-actor scan: it ran on the DB actor`; no waiting gave `scan returned before its new file was indexed`

## Test: no chunks is recorded as unindexable
**Purpose:** R3358 holds on the per-file path: a file with no chunks becomes an `unindexable` candidate counted in the reply, and a file that indexes loses an earlier candidate (R4026)
**Input:** a source admitting `*.jsonl` as chat-jsonl; `blank.jsonl` holding only a summary record (content, no chunks); `good.md`, with an `unindexable` record stored for it beforehand
**Expected:** after the scan, `blank.jsonl` has reason `unindexable` and is among `NewUnresolved`; `good.md` has no record
**Refs:** crc-DB.md, crc-Store.md, crc-FileScanActor.md, seq-add.md
**Code:** scan_offactor_test.go
**Alarm:** 3
**Fire alarm:** in `prepareFileScan`, map `ErrNoChunks` back to a nil outcome (the pre-#277 line); red with "a file with no chunks has unresolved reason \"\"". A second injection, `recordScanOutcomes` not calling `RemoveUnresolvedPaths`, is red with "a file that indexed kept its unindexable candidate"
**Inject:** db.go:DB.prepareFileScan, db.go:DB.recordScanOutcomes
@alarm-hash: f087df78fa512c84
**Pulled:** 2026-11-24 — both rang, re-pulled after #278 changed the code around it: `a file with no chunks has unresolved reason ""` and `a file that indexed kept its unindexable candidate` *Earlier —* 2026-11-24 — both rang, after the simplification pass: `a file with no chunks has unresolved reason ""; want "unindexable"` and `a file that indexed kept its unindexable candidate`

## Test: an add still does not fail on no chunks
**Purpose:** now that `ErrNoChunks` reaches an add's waiter, the add still does not count it as a failure (R4024, R4026)
**Input:** the chat-jsonl source; `AddScan` of `blank.jsonl`
**Expected:** no error and no failed paths
**Refs:** crc-DB.md
**Code:** scan_offactor_test.go
**Alarm:** 4
**Fire alarm:** `addFailures` stops skipping `ErrNoChunks`; red with "add of a file with no chunks: err <nil>, failed [{…}]"
**Inject:** db.go:addFailures
@alarm-hash: ba9216ca7d620395
**Pulled:** 2026-11-24 — rang, re-pulled after #278 changed the code around it (addFailures gained noChunksFails): `add of a file with no chunks: err <nil>, failed [{… chunker produced no chunks …}]` *Earlier —* 2026-11-24 — rang, after the simplification pass: `add of a file with no chunks: err <nil>, failed [{… Error:chunker produced no chunks: …}]; want neither`

## Test: a failed store is reported
**Purpose:** a file whose store fails comes back with its cause, and the scan's other new file is stored (R4027)
**Input:** `good.md` and `bad.md`; `storeFailHook` failing every store of `bad.md`, wrapped as `storeScan` wraps
**Expected:** exactly `bad.md` failed, with the cause `injected store failure`; `good.md` indexed
**Refs:** crc-DB.md, seq-add.md
**Code:** scan_offactor_test.go
**Alarm:** 5
**Fire alarm:** `ScanOffActor` returns nil in place of `failed`; red with "scan reported [] …"
**Inject:** db.go:DB.ScanOffActor
@alarm-hash: 25a90158a6a92b26
**Pulled:** 2026-11-24 — rang, re-pulled after #278 changed the code around it: `scan reported []; want exactly …/bad.md failing` *Earlier —* 2026-11-24 — rang, after the simplification pass: `scan reported []; want exactly …/bad.md failing with the cause "injected store failure"`

## Test: /scan replies with the failures
**Purpose:** `POST /scan` answers 200 with the counts, and `failed` only when a file failed (R4026, R4027)
**Input:** `bad.md` whose store fails; `handleScan` twice, the second time with the hook removed
**Expected:** first reply: one new file, `bad.md` failed; second: one new file, nothing failed
**Refs:** crc-Server.md
**Code:** scan_offactor_test.go
**Alarm:** 6
**Fire alarm:** `handleScan` drops `reply["failed"]`; red with "failing scan replied {NewFiles:1 NewUnresolved:0 Failed:[]}"
**Inject:** server.go:Server.handleScan
@alarm-hash: 910d207c73281ea6
**Pulled:** 2026-11-24 — rang, after the simplification pass: `failing scan replied {NewFiles:1 NewUnresolved:0 Failed:[]}`

## Test: the schedule scan leaves the actor free
**Purpose:** `processScheduleItems`' scan runs off the DB actor (R4028)
**Input:** a zero-value `EventScheduler` (nil config, so `EnsureUpcoming` does nothing); one schedule item; `addHook` blocking the walk stage
**Expected:** the walk is reached; the probe answers; `processScheduleItems` returns after release
**Refs:** crc-Server.md, seq-add.md
**Code:** scan_offactor_test.go
**Alarm:** 7
**Fire alarm:** restore `SyncVoid(srv.db, … db.Scan() …)` at the end of `processScheduleItems`; red with "scan finished (err <nil>) without reaching its off-actor walk"
**Inject:** server.go:Server.processScheduleItems
@alarm-hash: 06041a030b9c1ac9
**Pulled:** 2026-11-24 — rang, after the simplification pass: `scan finished (err <nil>) without reaching its off-actor walk: it ran on the DB actor`

## Test: ark scan prints failures and exits non-zero
**Purpose:** through a server, the CLI prints the counts line, then the add's failure list, and exits non-zero (R4027)
**Input:** a socket serving `/scan` with `newFiles: 2` and one failed file; `ark scan` in a child process
**Expected:** a non-zero exit; stdout holds the counts line, a blank line, `Failed to index 1 file:` and the bullet
**Refs:** crc-CLI.md
**Code:** cmd/ark/add_failures_test.go
**Alarm:** 8
**Fire alarm:** `cmdScan` ignores `result.Failed`; red with "ark /scan with a failed file exited <nil>; want a non-zero exit"
**Inject:** cmd/ark/main.go:cmdScan
@alarm-hash: 942ea3be2d6cc03b
**Pulled:** 2026-11-24 — rang, after the simplification pass: `ark /scan with a failed file exited <nil>; want a non-zero exit`

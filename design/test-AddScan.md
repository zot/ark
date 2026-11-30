# Test Design: ark add through a server
**Source:** crc-DB.md

The add path's guard properties are all invisible when violated: an add that
chunks on the DB actor builds the same index, it only makes every other request
wait. So the tests hold the add open at its off-actor stages (the `addHook` test
seam) and probe the actor while it is held.

## Test: the actor answers while an added file is chunked
**Purpose:** with a server, an added file's read, chunk and gram compute run off the DB actor, and the add waits for its store (R4020, R4022)
**Input:** a real DB with one markdown source; `addHook` blocking the scan stage; `AddScan` of one new file on a goroutine
**Expected:** the hook is reached; a `SyncVoid` probe answers within 5 s; `AddScan` has not returned; after release it returns nil and the file is indexed
**Refs:** crc-DB.md, crc-FileScanActor.md, seq-add.md
**Code:** add_scan_test.go
**Alarm:** 1
**Fire alarm:** restore the old path: `AddScan` runs `db.Add` inside `SyncVoid`; red with "add finished ... without passing through the off-actor scan: it chunked on the DB actor"
**Inject:** db.go:DB.AddScan
@alarm-hash: dcc85cf2ba04927d
**Pulled:** 2026-11-24 — rang, re-pulled after #278 changed the code around it: `add finished (err <nil>) without passing through the off-actor scan: it chunked on the DB actor` *Earlier —* 2026-11-24 — rang, re-pulled after #277 rewrote the site: `add finished (err <nil>) without passing through the off-actor scan: it chunked on the DB actor` *Earlier —* 2026-11-24 — rang (re-pulled after the outcome change): `add finished (err <nil>) without passing through the off-actor scan: it chunked on the DB actor` *Earlier —* 2026-11-24 — 2026-11-24 — rang 3 of 3: `add finished (err <nil>) without passing through the off-actor scan: it chunked on the DB actor` (AddScan restored to `SyncVoid(db.Add)`)

## Test: the actor answers while an added file is chunked, injection 2
**Purpose:** as above, against an add that dispatches the scans but does not wait for them (R4022)
**Input:** as above
**Expected:** as above
**Refs:** crc-DB.md, seq-add.md
**Code:** add_scan_test.go
**Alarm:** 2
**Fire alarm:** `waitScanOutcomes` (split out of `waitAddScans` by #277) returns at once with every outcome nil; red with "add returned (err <nil>) while its file's scan was still running"
**Inject:** db.go:DB.waitScanOutcomes
@alarm-hash: 761add6f6cd183bd
**Pulled:** 2026-11-24 — rang, re-pulled at waitScanOutcomes after #277: `add returned (err <nil>) while its file's scan was still running` *Earlier —* 2026-11-24 — rang 6 of 6 (re-pulled after the outcome change): five times `add returned (err <nil>) while its file's scan was still running`, once `add returned before its file was indexed`, the same defect caught one check later *Earlier —* 2026-11-24 — 2026-11-24 — rang 3 of 3: `add returned (err <nil>) while its file's scan was still running` (waitAddScans returning nil at once). The first pull named the wrong cause on one run (a select race between the add returning and the hook being reached); the test now waits a second for the hook before deciding which

## Test: adding a directory walks off the actor and indexes only that directory
**Purpose:** the directory form's walk of every source runs off the DB actor, and only new files under the added directory are indexed (R4021)
**Input:** a source with `sub/a.md`, `sub/deeper/b.md` and `elsewhere.md`; `addHook` blocking the walk stage; `AddScan` of `sub`
**Expected:** the walk hook is reached; a probe answers; after release both files under `sub` are indexed and `elsewhere.md` is not
**Refs:** crc-DB.md, seq-add.md
**Code:** add_scan_test.go
**Alarm:** 3
**Fire alarm:** restore the old path: `addDirectoryScan` runs `db.addDirectory` inside `SyncVoid` (the walk and the chunking back on the actor, and no walk hook); red with "directory add finished ... without its off-actor walk: it walked on the DB actor". Moving only the walk into the snapshot `Sync` would not ring: the hook fires before the walk, outside the actor, which is why the injection restores the historical path
**Inject:** db.go:DB.addDirectoryScan
@alarm-hash: 1793dca575a6d868
**Pulled:** 2026-11-24 — rang, re-pulled after #277 moved the walk into walkOffActor: `directory add finished (err <nil>) without its off-actor walk: it walked on the DB actor` *Earlier —* 2026-11-24 — rang (re-pulled): `directory add finished (err <nil>) without its off-actor walk: it walked on the DB actor` *Earlier —* 2026-11-24 — 2026-11-24 — rang: `directory add finished (err <nil>) without its off-actor walk: it walked on the DB actor` (addDirectoryScan restored to `SyncVoid(db.addDirectory)`)

## Test: the add path keeps Add's contract
**Purpose:** outside-source with no strategy is a client error and adds nothing (R2955); an explicit strategy is honoured outside every source (R4023); re-adding an indexed file leaves it untouched even when stale (R73, R4023); a missing path is skipped; a relative path resolves against the cwd (R3403)
**Input:** a stray file outside the source, added with no strategy then with `lines`; an in-source file added, then rewritten and added again; a missing path; a relative path after `t.Chdir`
**Expected:** `ErrFileOutsideSource` and not indexed, then indexed; the rewritten file keeps its file id and reads stale; nil for the missing path; the relative file indexed under its absolute name
**Refs:** crc-DB.md, crc-FileScanActor.md
**Code:** add_scan_test.go
**Alarm:** 4
**Fire alarm:** drop the `addOnly && known` retire in prepareFileScan, so a re-add reindexes; red with "re-add changed an indexed file"
**Inject:** db.go:DB.prepareFileScan
@alarm-hash: 533fde29699af935
**Pulled:** 2026-11-24 — rang, re-pulled after #278 changed the code around it: `re-add changed an indexed file` *Earlier —* 2026-11-24 — rang, re-pulled after #277 changed prepareFileScan's outcome mapping: `re-add changed an indexed file` *Earlier —* 2026-11-24 — rang (re-pulled): `re-add changed an indexed file: before {… Status:fresh FileID:2 …}` *Earlier —* 2026-11-24 — 2026-11-24 — rang: `re-add changed an indexed file: before {… Status:fresh FileID:2 …}, after {…}` (the `addOnly && known` retire disabled)

## Test: a path's waiters release when its latest scan retires
**Purpose:** an add waits for the path's latest scan, released by whichever scan retires the entry, and never waits on a path with no entry (R4022)
**Input:** a zero-value `*DB`: fileScanDone with no entry; stamp, wait, stamp again, retire the old stamp, then the new one
**Expected:** closed with no entry; still open after the superseded retire; closed after the current retire
**Refs:** crc-FileScanActor.md
**Code:** add_scan_test.go
**Alarm:** 5
**Fire alarm:** drop the `fs.add.deliver(outcome)` call in retireFileScanWith, so no waiter is ever released; red with "waiter not released when the path's latest scan retired: the add hangs"
**Inject:** db.go:DB.retireFileScanWith
@alarm-hash: ed6992d9df436ea2
**Pulled:** 2026-11-24 — rang (re-pulled at the new site, the deliver call in retireFileScanWith): `waiter not released when the path's latest scan retired: the add hangs` *Earlier —* 2026-11-24 — 2026-11-24 — rang: `waiter not released when the path's latest scan retired: the add hangs` (the waiter close loop removed)

## Test: a failing store reaches the add's caller, and is retried once
**Purpose:** a file whose store keeps failing is reported with its error after its one retry, the other file of the add is stored, and the retry's failure is final (R4024, R3425). Invisible when violated: the old path only logged the failure, and the re-emit loop only burned CPU
**Input:** two in-source files; `storeFailHook` failing every store of one, counting tries; `AddScan` of both
**Expected:** exactly the failing file reported, its error naming the injected failure; the other file indexed; exactly 2 tries, still 2 after 300 ms
**Refs:** crc-DB.md, crc-FileScanActor.md, seq-add.md
**Code:** add_scan_test.go
**Alarm:** 6
**Fire alarm:** restore the log-only path: retireFileScanWith delivers nil whatever the outcome; red with "add reported [] ...; want exactly ... failing"
**Inject:** db.go:DB.retireFileScanWith
@alarm-hash: ed6992d9df436ea2
**Pulled:** 2026-11-24 — rang: `add reported []; want exactly …/bad.md failing with "injected store failure"`, and the handler test `failing add: HTTP 200 {Status:ok Failed:[]}` (retireFileScanWith delivering nil, the log-only path)

## Test: a failing store reaches the add's caller, and is retried once, injection 2
**Purpose:** as above, against the unbounded re-emit (R3425)
**Input:** as above
**Expected:** as above
**Refs:** crc-FileScanActor.md
**Code:** add_scan_test.go
**Alarm:** 7
**Fire alarm:** storeResultAction re-emits on every error again (drop `&& !retried`); red with "store tried N times for the failing file; want 2"
**Inject:** db.go:storeResultAction
@alarm-hash: 1f092bbcd81d0fd5
**Pulled:** 2026-11-24 — rang: `store tried 3441 times for the failing file; want 2`, and `retry's store failure: got {retire:true reEmit:true …}` (the `&& !retried` bound dropped)

## Test: a store its retry fixes is not reported
**Purpose:** the add waits for the retry's outcome rather than the first failure's (R4024)
**Input:** one file; `storeFailHook` failing only the first store
**Expected:** no failures; the file indexed when the add returns
**Refs:** crc-FileScanActor.md, seq-add.md
**Code:** add_scan_test.go
**Alarm:** 8
**Fire alarm:** takeAddForRetry returns nil, so the first failure is delivered; red with "add reported [...] for a store its retry fixed"
**Inject:** db.go:DB.takeAddForRetry
@alarm-hash: 07514a2190be35d6
**Pulled:** 2026-11-24 — rang: `add reported [{Path:…/flaky.md Error:injected store failure}] for a store its retry fixed` (takeAddForRetry returning nil)

## Test: POST /add returns the failed files as data
**Purpose:** the handler answers 200 with `{"status":"failed","failed":[...]}` for a failed file and `{"status":"ok"}` for a clean add (R4024)
**Input:** a real DB and `&Server{db}`; one add whose store always fails, then one clean add
**Expected:** 200 "failed" naming the file; then 200 "ok" with nothing failed
**Refs:** crc-Server.md
**Code:** add_scan_test.go

## Test: ark add prints its failures as baby food and exits non-zero
**Purpose:** through a server, the CLI renders the failed files as a heading line and one bullet per file, with no JSON, and exits non-zero (R4024)
**Input:** a fake server on `arkDir/ark.sock` answering `/add` with one failure whose reason has a newline; the real `ark add` run in a child process
**Expected:** a non-zero exit; stdout contains "Failed to index 1 file:" and `` - `PATH`: store bad.md: disk full ``; no `{`
**Refs:** crc-CLI.md
**Code:** cmd/ark/add_failures_test.go
**Alarm:** 9
**Fire alarm:** drop the failed-files branch in the add proxy, so a failed add exits 0 and prints nothing; red with "ark add with a failed file exited <nil>; want a non-zero exit"
**Inject:** cmd/ark/main.go:cmdAdd
@alarm-hash: b60dde7a2ebde5d1
**Pulled:** 2026-11-24 — rang: `ark add with a failed file exited <nil>; want a non-zero exit` (the failed-files branch disabled)

## Test: an add failure's reason is its cause
**Purpose:** the reported reason drops the leading layers that only name an operation and the path, and keeps every layer that says anything else (R4024)
**Input:** the real error shapes: `read P:` around a genuine `os.ReadFile` permission error on a mode-000 file; `store P:`, `split file P:` and `reindex orphan cleanup P:` around leaf errors; the UTF-16 explanation; a failed chunker; `prepare append P: append resume: read file: open P: …`; an error naming no path; a path that is a prefix of the one in the error
**Expected:** `permission denied`; the leaf texts; the explanation and the chunker name kept; the trim stopping at `append resume`; the last two unchanged
**Refs:** crc-DB.md, seq-add.md
**Code:** add_scan_test.go
**Alarm:** 10
**Fire alarm:** make addFailureCause unwrap to the innermost error instead; red on the explanation and chunker cases ("cause of … = \"invalid UTF-8\", want \"the file is UTF-16 …\"")
**Inject:** db.go:addFailureCause
@alarm-hash: c0dc5c1216e832af
**Pulled:** 2026-11-24 — rang on four cases, re-pulled after #277 added the trailing-path trim: `an encoding explanation is kept`, `a chunker's name is kept`, `a non-path context stops the trim`, `a longer path is not this path` *Earlier —* 2026-11-24 — rang on three cases (innermost unwrap in place of the trim): the encoding explanation reduced to `invalid UTF-8`, the chunker case to `exit status 1`, and the append-resume case to the bare errno

## Test: an add failure's reason is its cause, injection 2
**Purpose:** the trim is applied where AddFailure is built, so the server's data carries the cause (R4024)
**Input:** TestAddScanReportsFailedStore: a store failing with `injected store failure`, wrapped by storeScan as `store P: …`
**Expected:** the reported error is exactly `injected store failure`
**Refs:** crc-DB.md
**Code:** add_scan_test.go
**Alarm:** 11
**Fire alarm:** restore `Error: err.Error()` in addFailures (split out of `waitAddScans` by #277); red with "add reported [{… Error:store …/bad.md: injected store failure}] …; want … the cause"
**Inject:** db.go:addFailures
@alarm-hash: ba9216ca7d620395
**Pulled:** 2026-11-24 — rang, re-pulled after #278 changed the code around it: `add reported [{… Error:store …/bad.md: injected store failure}]; want … the cause` *Earlier —* 2026-11-24 — rang, re-pulled at addFailures after #277: `add reported [{… Error:store …/bad.md: injected store failure}]; want … the cause` *Earlier —* 2026-11-24 — rang on the second pull: `add reported [{… Error:store …/bad.md: injected store failure}]; want … the cause`. The first pull was silent: the test hook returned the bare error, which has no layer to trim, so the hook now wraps it as storeScan does

## Test: an add failure's reason is its cause, injection 3
**Purpose:** microfts2 names the path again at the end of a chunk error (`… contains invalid UTF-8 in P`); the cause drops that trailing ` in P` too (R4024)
**Input:** TestAddFailureCause's case `microfts2's trailing path is dropped`: `fts add P: chunk "13-13" contains invalid UTF-8 in P`
**Expected:** `chunk "13-13" contains invalid UTF-8`
**Refs:** crc-DB.md
**Code:** add_scan_test.go
**Alarm:** 12
**Fire alarm:** restore the bare `return msg` in addFailureCause; red with "microfts2's trailing path is dropped: cause of … = \"chunk \\\"13-13\\\" contains invalid UTF-8 in …\""
**Inject:** db.go:addFailureCause
@alarm-hash: c0dc5c1216e832af
**Pulled:** 2026-11-24 — rang: `microfts2's trailing path is dropped: cause of "fts add P: chunk \"13-13\" contains invalid UTF-8 in P" = "chunk \"13-13\" contains invalid UTF-8 in P"`

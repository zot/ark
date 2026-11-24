# Test Design: One classification, off the actor
**Source:** crc-DB.md, crc-Server.md
**Refs:** specs/db-write-actor.md, specs/indexing.md, specs/main.md

Covers R4046, R4048 and R4049. Where classification runs is invisible in any
output, so two tests make it visible: an indexed file swapped for a named pipe
with a moved mtime traps whatever classifies it (stat, then a read that blocks
in open), and the test checks the DB actor still answers while the trap holds.
A non-blocking writer can open the pipe only while a reader is stuck, which
proves the trap has sprung before the actor is probed.

## Test: a reconcile classifies off the actor
**Purpose:** R4046. While the reconcile's classification is stuck reading a
file, the DB actor answers.
**Input:** a real opened DB with one indexed note, swapped for a trapped pipe; a
server with an fsnotify watcher; `doReconcile` posted to the actor.
**Expected:** once the trap holds a reader, a no-op `SyncVoid` returns within
2 s; after release the reconcile finishes.
**Refs:** crc-Server.md, crc-DB.md, seq-reconcile.md
**Code:** reconcile_classify_unix_test.go
**Alarm:** 1
**Fire alarm:** run the sweep's classification on the actor again: in
`doReconcile`, call `db.fts.StaleFiles()` before `startReconcileWalk`. The
actor is stuck in it and the probe fails. It rings because that read comes first; like the next test, this one sees
only the first reader of the trapped file.
**Inject:** server.go:doReconcile
@alarm-hash: fa15de44386875b7
**Pulled:** 2026-11-24 — 2026-11-24 — rang. StaleFiles on the actor in doReconcile before the walk: "the DB actor did not answer while the reconcile was reading an indexed file". Restore cmp-identical.

## Test: `ark refresh` classifies off the actor
**Purpose:** R4048. While `RefreshOffActor`'s classification is stuck reading a
file, the DB actor answers.
**Input:** a real opened DB with one indexed note, swapped for a trapped pipe;
`RefreshOffActor(nil)` on its own goroutine.
**Expected:** a no-op `SyncVoid` returns within 2 s while the trap holds; the
refresh returns after release.
**Refs:** crc-DB.md, seq-add.md
**Code:** reconcile_classify_unix_test.go
**Alarm:** 2
**Fire alarm:** move the `StaleFiles` call back inside the `Sync` closure (a
move: drop the off-actor call). The probe fails. Adding an on-actor call while
keeping the off-actor one does not ring, and that is the test's real limit: it
sees only the first reader of the trapped file, which is released before any
later one reads it.
**Inject:** db.go:RefreshOffActor
@alarm-hash: 8f1f79b682a7e6a8
**Pulled:** 2026-11-24 — 2026-11-24 — rang. StaleFiles moved back inside the Sync: "the DB actor did not answer while `ark refresh` was reading an indexed file". A first injection that added an on-actor call and kept the off-actor one did not ring (the test sees only the first reader); recorded in the alarm prose, not counted. Restore cmp-identical.

## Test: a swept file is not re-scanned
**Purpose:** R4046. The sweep and the refresh act on one classification, and a
path the sweep removes is left out of the refresh, so it is not scanned straight
back into the index.
**Input:** a source admitting `*.md`; a `.txt` file under it indexed directly,
then changed so it classifies stale; `applyReconcileStatuses` over a fresh
classification.
**Expected:** after the scans and writes settle, the file is not indexed.
**Refs:** crc-DB.md
**Code:** reconcile_classify_test.go
**Alarm:** 3
**Fire alarm:** in `applyReconcileStatuses`, hand the refresh all the statuses
instead of what the sweep left (`db.sweepFrom(statuses, cfg)` result ignored).
The stale `.txt` is re-scanned and is indexed again.
**Inject:** db.go:applyReconcileStatuses
@alarm-hash: 4874bddf39d2fe10
**Pulled:** 2026-11-24 — 2026-11-24 — rang. refreshFrom handed all statuses instead of what sweepFrom left: "a file the sweep removed was scanned back into the index". Restore cmp-identical.

## Test: a vanished file that is back is kept
**Purpose:** R4049. A batch re-checks its files on the write actor: one back on
disk stays indexed, one still gone is removed.
**Input:** two indexed notes; one deleted; both handed to `removeVanished`.
**Expected:** the present one is indexed, the deleted one is not.
**Refs:** crc-DB.md
**Code:** reconcile_classify_test.go
**Alarm:** 4
**Fire alarm:** drop the re-stat in `removeVanished` (remove the whole batch).
The present file is removed.
**Inject:** db.go:removeVanished
@alarm-hash: cd9e30d66d00787e
**Pulled:** 2026-11-24 — 2026-11-24 — rang. removeVanished without the re-stat: "a file back on disk before its removal ran was removed anyway". Past the list: dropping RefreshOffActor's wait on the removal channels rang TestRefreshOffActorRemovesVanished ("a file that vanished from disk is still indexed after the refresh"). Restores cmp-identical.

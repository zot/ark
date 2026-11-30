# Test Design: closing drains background work
**Source:** crc-DB.md, crc-Server.md, crc-Librarian.md, crc-CLI.md

Closing the database refuses new background workers, abandons queued writes,
and waits, bounded, for the workers already running. The teardown order
itself (the listener closing after the database, R3873) ends in `os.Exit`, so
it is checked by a live `ark stop` rather than here; the embedding pass's
call sites (R3872) need a loaded model, so the stop check is tested as a
function and its use is covered by gap.

## Test: Close waits for a running worker
**Purpose:** the actor is not stopped and the index not closed under a worker that is still running
**Input:** a real DB; a worker started through spawn that blocks until released; Close on another goroutine
**Expected:** Close has not returned 300 ms later; once the worker is released, Close returns without error
**Refs:** crc-DB.md, seq-db-close.md
**Code:** close_drain_test.go
**Alarm:** 1
**Fire alarm:** delete the `db.drain()` call from close(). Red: "Close returned while a worker was still running"
**Inject:** db.go:DB.close
@alarm-hash: 69c0286f1adb6022
**Pulled:** 2026-11-11 — rang: "Close returned while a worker was still running" with the drain call commented out of close

## Test: closing refuses new work
**Purpose:** nothing new starts once closing has begun, and queued writes are abandoned
**Input:** an actor-only DB with one write queued; on the actor, beginClose, then spawn, launchReconcileWalk and enqueueWrite
**Expected:** spawn refuses, no walk is marked running, the write queue is empty, and neither the worker nor the walk ever runs
**Refs:** crc-DB.md, seq-db-close.md
**Code:** close_drain_test.go
**Alarm:** 2
**Fire alarm:** remove the Closing() refusal at the top of spawn. Red: "spawn started a worker after closing began" (and the walk runs)
**Inject:** db.go:DB.spawn
@alarm-hash: 12e94c0ec7a7cd30
**Pulled:** 2026-11-11 — rang: spawn started a worker, a walk was marked running, and the spawned worker ran, with the Closing refusal removed from spawn *Earlier —* 2026-11-11 — rang: spawn started a worker, a walk was marked running, and the spawned worker ran, with the Closing refusal removed from spawn

## Test: the drain gives up at its limit and says why
**Purpose:** a stuck worker cannot hold the close forever, and the log names it
**Input:** an actor-only DB with drainLimit 100 ms and a worker that never ends during the test
**Expected:** drain returns well within 5 s, and the log contains "1 test worker"
**Refs:** crc-DB.md, seq-db-close.md
**Code:** close_drain_test.go
**Alarm:** 3
**Fire alarm:** in drain, wait on the done channel alone, without the timer. Red: "the drain did not give up at its limit"
**Inject:** db.go:DB.drain
@alarm-hash: 652f57079ee411ee
**Pulled:** 2026-11-11 — rang: "the drain did not give up at its limit" after the 5 s guard, with the timer case replaced by a channel that never fires

## Test: the embedding pass's stop check follows the close
**Purpose:** the check the embedding loops call turns true once closing has begun
**Input:** a Librarian over an actor-only DB; stopForClose before and after beginClose
**Expected:** false before, true after, with a log line saying the pass is stopping
**Refs:** crc-Librarian.md, seq-db-close.md
**Code:** close_drain_test.go
**Alarm:** 4
**Fire alarm:** make Closing() read a field that beginClose never sets (return false always). Red: "stopForClose stayed false after closing began"
**Inject:** db.go:DB.Closing
@alarm-hash: d44799e5349fbd7c
**Pulled:** 2026-11-11 — rang: "stopForClose stayed false after closing began" with Closing returning false always

## Test: the socket answers 503 during a shutdown
**Purpose:** no request starts work against a closing database while the socket stays open
**Input:** gateShutdown over a handler that answers 200; one request before and one after setting shuttingDown
**Expected:** 200, then 503
**Refs:** crc-Server.md, seq-db-close.md
**Code:** close_drain_test.go
**Alarm:** 5
**Fire alarm:** remove the shuttingDown check from gateShutdown. Red: "during shutdown: 200, want 503"
**Inject:** server.go:Server.gateShutdown
@alarm-hash: 38f7c208d48cf6b9
**Pulled:** 2026-11-11 — rang: "during shutdown: 200, want 503" with the shuttingDown check replaced by false

## Test: `ark stop` waits out the drain
**Purpose:** the CLI's graceful wait is at least the server's drain limit plus the sync margin
**Input:** the constants
**Expected:** stopGraceTimeout is at least CloseDrainLimit plus closeSyncMargin, and the margin is positive
**Refs:** crc-CLI.md
**Code:** cmd/ark/stop_drain_test.go
**Alarm:** 6
**Fire alarm:** set stopGraceTimeout back to 5 seconds. Red: "stopGraceTimeout 5s is shorter than the drain limit"
**Inject:** cmd/ark/main.go:stopGraceTimeout
@alarm-hash: a71c51fb02e4124c
**Pulled:** 2026-11-11 — rang: "stopGraceTimeout 5s is shorter than the drain limit 45s plus the margin 15s" with the grace set back to 5 s

## Test: a walk that ends during the close applies nothing
**Purpose:** the drain's tail starts no refresh and no watches from a walk that was already running
**Input:** an actor-only DB; a reconcile walk launched and held; beginClose; the walk released
**Expected:** the walk's worker ends, apply never runs, and reconcileWalking is cleared
**Refs:** crc-DB.md, seq-db-close.md
**Code:** close_drain_test.go
**Alarm:** 7
**Fire alarm:** call apply() unconditionally in launchReconcileWalk's tail, as before. Red: "a walk that ended after closing began applied its results"
**Inject:** db.go:DB.launchReconcileWalk
@alarm-hash: 54b6b2c9b8a9e696
**Pulled:** 2026-11-11 — rang: "a walk that ended after closing began applied its results" with the Closing check in the walk tail replaced by false

## Test: a scan waiting for a slot gives up on close
**Purpose:** the drain cannot be held by a scan waiting on a slot that will never be released
**Input:** an actor-only DB whose one scan slot is taken; a file-scan worker started through spawn, waiting for the slot; drain with a 3 s limit
**Expected:** the drain returns in well under 2 s and the scan never runs
**Refs:** crc-DB.md, seq-db-close.md
**Code:** close_drain_test.go
**Alarm:** 8
**Fire alarm:** remove the closeSignal case from runScanBounded's slot wait, the defect the second live stop found. Red: "the drain waited 3s on a scan blocked for a slot"
**Inject:** db.go:DB.runScanBounded
@alarm-hash: 07cc5fc051415cad
**Pulled:** 2026-11-11 — rang: "the drain waited 3.0s on a scan blocked for a slot" with the closeSignal case removed from the slot wait

## Test: a prepared scan releases its slot on close
**Purpose:** a scan whose store closing would drop does not keep its slot
**Input:** an actor-only DB; a stamped scan; beginClose; finishFileScan with a release that records being called
**Expected:** release was called and nothing was queued
**Refs:** crc-DB.md, seq-db-close.md
**Code:** close_drain_test.go
**Alarm:** 9
**Fire alarm:** remove the Closing() release in finishFileScan. Red: "a prepared scan kept its slot through the close"
**Inject:** db.go:DB.finishFileScan
@alarm-hash: 48e77f16255415a3
**Pulled:** 2026-11-11 — rang: "a prepared scan kept its slot through the close" with the Closing release in finishFileScan replaced by false

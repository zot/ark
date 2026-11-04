# Test Design: bbolt counters in status --db
**Source:** crc-DB.md

`ark status --db` shows the handle's bbolt counters, so a pinned-page pattern
(a long-lived reader holding back freed pages) can be seen from outside.

## Test: a held reader shows as an open transaction and pending pages
**Purpose:** StatusDB's Bolt section reports an open read transaction and pages a write freed but cannot reuse while that reader stays open (R3816)
**Input:** an index with a few hundred lines in one file; begin a read transaction on the bbolt handle; remove the file (a write that frees pages); StatusDB; then roll the reader back and StatusDB again
**Expected:** while held: open read transactions at least 1 and pending pages above 0; after the rollback: open read transactions 0
**Refs:** crc-DB.md, R3816
**Code:** status_db_bolt_test.go
**Alarm:** 1
**Fire alarm:** fill the open-read-transactions count from TxN (started) instead of OpenTxN; red is the count still above 0 after the rollback
**Inject:** db.go:DB.StatusDB
@alarm-hash: 7dc277bc95182246
**Pulled:** 2026-11-04 — rang: 12 open read transactions after the reader closed (TxN counts started ones). Probe past the list, PendingPages filled from FreePageN: red too, since with the reader held every freed page is pending and none free

## Test: the header says whose counters these are
**Purpose:** the printed section names the server's handle or this process's own (R3817)
**Input:** formatBoltStats with Served true, then false
**Expected:** the first header names the server, the second says this process opened the index itself
**Refs:** crc-CLI.md, R3817
**Code:** cmd/ark/status_bolt_test.go
**Alarm:** 2
**Fire alarm:** print the server header regardless of Served; red is the no-server case claiming the server's handle
**Inject:** cmd/ark/main.go:formatBoltStats
@alarm-hash: 988d1c83a536bf2b
**Pulled:** 2026-11-04 — rang: the no-server counters claimed the server's handle

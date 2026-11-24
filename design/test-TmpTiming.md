# Test Design: TmpTiming
**Source:** crc-DB.md

Guards R4036: every tmp:// write is timed by phase, and one that holds its
caller 5 ms or more logs a `tmp: slow write` line. Both properties are invisible
when violated: nothing else reports a slow tmp write, and a line on every write
would bury the ones that matter.

## Test: a slow write is logged
**Purpose:** a 200 KB tmp write (about 100 ms on the Deck) logs one line naming the operation, path and the four phases (R4036)
**Input:** a real DB; the standard logger captured; `AddTmpFile` of a 200 KB markdown document on the DB actor
**Expected:** the log holds `tmp: slow write add tmp://probe/big.md` with `(index ` and `publish `
**Refs:** crc-DB.md
**Code:** tmp_timing_test.go
**Alarm:** 1
**Fire alarm:** compare the total against the threshold the wrong way (`<`); red with "a 200 KB tmp write logged \"\"; want a slow-write line naming op, path and phases"
**Inject:** db.go:DB.reportTmpTiming
@alarm-hash: f09e7d54cb8734b9
**Pulled:** 2026-11-24 — rang, after the simplification pass: `a 200 KB tmp write logged ""; want a slow-write line naming op, path and phases`

## Test: a fast write is quiet
**Purpose:** a tiny tmp write logs nothing, and its timing still reaches the hook with the index phase counted (R4036)
**Input:** the logger captured; `tmpTimingHook` recording; `AddTmpFile` of a one-line document
**Expected:** no `tmp: slow write` in the log; one `add` timing whose index phase is positive and within the total
**Refs:** crc-DB.md
**Code:** tmp_timing_test.go
**Alarm:** 2
**Fire alarm:** log every write (drop the threshold test); red with "a tiny tmp write was logged as slow". A second injection, `AddTmpFile` no longer marking the index phase, is red with "hook got [...]; want one add timing with its index phase counted"
**Inject:** db.go:DB.reportTmpTiming, db.go:DB.AddTmpFile
@alarm-hash: 8aebf4b9d6193c5d
**Pulled:** 2026-11-24 — both rang, after the simplification pass: logging every write gave `a tiny tmp write was logged as slow: "… tmp: slow write add tmp://probe/small.md 16 bytes 113µs …"`; AddTmpFile not marking its index phase gave `hook got [{op:add … phase:[0 …]}]; want one add timing with its index phase counted`

# Test Design: Recurrence grammar
**Source:** crc-EventScheduler.md

Table tests over `ComputeNext` from a fixed `after` (2026-10-29 19:00
local), each row a spec and the occurrence it must yield. Tests in
`scheduler_test.go` (`TestComputeNextGrammar`).

## Test: month-qualified ordinal weekdays
**Purpose:** yearly holidays defined as an occurrence of a weekday in a month (R3703, R3704)
**Input:** `every 4th thursday of november`, `every 2nd monday of october`, `every last monday of may`, `every last friday of may`, `every last thursday`, `every first monday of jan`
**Expected:** 2026-11-26, 2027-10-11, 2027-05-31, 2027-05-28, 2026-11-26, 2027-01-04, all at 09:00
**Fire alarm:** make `last` take the month's final day without stepping back to the weekday; `last monday of may` stays green (May 31 2027 is a Monday) but `last friday of may` shows 2027-05-31
**Inject:** scheduler.go:nthWeekdayInMonth
**Pulled:** 2026-10-29 — rang: 2027-05-31 for `last friday of may`, 2026-10-31 for `last thursday`; before those rows the suite stayed green
**Refs:** crc-EventScheduler.md
**Code:** scheduler_test.go

## Test: day of a named month
**Purpose:** `every Nth of MONTH` is yearly (R3705)
**Input:** `every 15th of april at 5pm`, `every 31st of the month`, `every 30th of february`, `every 2nd monday of smarch`
**Expected:** 2027-04-15 17:00, 2026-10-31 09:00, zero (never rolls into March), zero (unknown month)
**Refs:** crc-EventScheduler.md
**Code:** scheduler_test.go
**Fire alarm:** treat any `of …` suffix as `of the month`; the row yields 2026-11-15
**Inject:** scheduler.go:ComputeNext
**Pulled:** 2026-10-29 — rang: five month-qualified rows fell to the next month (`15th of april` gave 2026-11-15 17:00)

## Test: of the month after a weekday
**Purpose:** the bookclub defect: `of the month` must not turn the ordinal into a day number (R3706)
**Input:** `every 2nd saturday of the month`
**Expected:** 2026-11-14 09:00 (not 2026-11-02, which is a Monday)
**Refs:** crc-EventScheduler.md
**Code:** scheduler_test.go
**Fire alarm:** restore the original order, checking `of the month` before the weekday; red shows 2026-11-02
**Inject:** scheduler.go:ComputeNext
**Pulled:** 2026-10-29 — rang: `2nd saturday of the month` gave 2026-11-02

## Test: missing fifth occurrence skips months
**Purpose:** a 5th weekday is found in the next month that has one (R3707)
**Input:** `every 5th wednesday`, `every 5th thursday of november`
**Expected:** 2026-12-30 09:00 (October and November 2026 have four Wednesdays), 2028-11-30 09:00 (2026 and 2027 have no 5th November Thursday)
**Refs:** crc-EventScheduler.md
**Code:** scheduler_test.go
**Fire alarm:** cap the month scan at 2 months as before; red shows the zero time
**Inject:** scheduler.go:nthWeekdayInMonth
**Pulled:** 2026-10-29 — rang: `5th wednesday` and every month-qualified row gave zero

## Test: at TIME forms
**Purpose:** am/pm, bare hour, trailing description, and refusal of a bad time (R3708)
**Input:** `every monday at 5pm`, `every sat at 9:30am`, `every monday at 12am`, `every monday at 12pm`, `every monday at 9`, `every monday at 17:15 standup`, `every monday at noonish`
**Expected:** Nov 2 17:00, Oct 31 09:30, Nov 2 00:00, Nov 2 12:00, Nov 2 09:00, Nov 2 17:15, zero
**Refs:** crc-EventScheduler.md
**Code:** scheduler_test.go
**Fire alarm:** drop the pm offset in parseAtTime; red shows 05:00 for the first row
**Inject:** scheduler.go:parseAtTime
**Pulled:** 2026-10-29 — rang: `monday at 5pm` gave 05:00, `12pm` gave 00:00

## Test: every day and unchanged forms
**Purpose:** `every day` is daily (R3709); the existing monthly forms still behave (R3703 `first`, `1st`)
**Input:** `every day at 08:00`, `every first monday`, `every 1st monday`, `every 4th thursday`, `every 15th of the month`
**Expected:** Oct 30 08:00, Nov 2 09:00, Nov 2 09:00, Nov 26 09:00, Nov 15 09:00
**Refs:** crc-EventScheduler.md
**Code:** scheduler_test.go

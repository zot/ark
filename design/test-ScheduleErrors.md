# Test Design: schedule parse errors and error files
**Source:** crc-ScheduleErrors.md

Pure and temp-dir tests: no server, no index. Error files are exercised as
parsed documents and through the store; the pass through reconcileErrorEntries
over a store; the actor state through a zero-value DB. Tests in
`schedule_errors_test.go`, `errorfiles_test.go`,
`cmd/ark/status_errors_test.go`, and `reschedule_test.go`.

## Test: what is a parse error
**Purpose:** ScheduleParseError judges one-shot and recurring values (R3716, R3717)
**Input:** `2026-12-25`, `every monday at 5pm`, `every monday until 2026-01-01` (finished), `2026-13-45`, `every 4th thursday of novembr`, `every monday at noonish`, `every 30th of february`
**Expected:** nil for the first three; an error with a reason for the rest
**Refs:** crc-ScheduleErrors.md
**Code:** schedule_errors_test.go
**Fire alarm:** judge a recurring value with its end bound; the finished rule reports an error
**Inject:** schedule_errors.go:ScheduleParseError
**Pulled:** 2026-10-30 — rang: the finished rule `every monday until 2026-01-01` reported an error

## Test: error value and key
**Purpose:** the entry format, `~` for home, and the date-free key (R3718)
**Input:** date `2026-10-30`, path `$HOME/notes/h.md`, tag `thanksgiving`, value `every 4th thursday of novembr`
**Expected:** `schedule-parsing 2026-10-30 ~/notes/h.md @thanksgiving: could not parse "every 4th thursday of novembr"`; the key is the same without the date
**Refs:** crc-ScheduleErrors.md
**Code:** schedule_errors_test.go

## Test: parsing an error file into entry nodes
**Purpose:** entries are stencilled nodes; everything else round-trips; misfits are reported (R3711, R3729)
**Input:** a file with the header paragraph, a person's note, two entries separated by blank lines, a line `@ark-error: oops` (no date), and an entry inside a code fence
**Expected:** two entries with subsystem, date and rest read from their fields; the `oops` line is in Unread; the fenced line is no entry; Render reproduces the input byte for byte
**Refs:** crc-ErrorFiles.md
**Code:** errorfiles_test.go

## Test: adding and removing entries in place
**Purpose:** edits touch only the entry; each is read back (R3710, R3713, R3729, R3730)
**Input:** the file above; Add a value; then Remove the first entry
**Expected:** after Add, the file is the input plus a blank line and the new line at the end; after Remove, the first entry's line is gone and the note, the misfit line and the fence are unchanged; the remaining entries are the second and the added one
**Refs:** crc-ErrorFiles.md
**Code:** errorfiles_test.go
**Fire alarm:** remove the entry node but not the newline after it; the file keeps an extra blank line where the entry was, and the render comparison fails
**Inject:** errorfiles.go:ErrorFile.Remove
**Pulled:** 2026-10-30 — rang: the render after Remove differed (an extra blank line where the entry was)

## Test: an emptied file collapses to its header
**Purpose:** removing every entry, in either order, leaves the header and one empty line (R3713, R3728)
**Input:** a file from the header with two entries added, removed first-to-last and last-to-first
**Expected:** each time the render is exactly the header followed by one empty line
**Refs:** crc-ErrorFiles.md
**Code:** errorfiles_test.go

## Test: the store fills files in order and deletes empty ones
**Purpose:** capacity, new files, empty-file deletion, Flush (R3728, R3731)
**Input:** a store over an empty temp dir with capacity 2; Add three values; Flush and apply; then Remove both entries of `errors-1.md`; Flush and apply
**Expected:** the first flush writes `errors-1.md` with two entries and `errors-2.md` with one, each starting with the header; the second flush deletes `errors-1.md`; LoadErrorStore over the dir then holds the one entry left
**Refs:** crc-ErrorFiles.md
**Code:** errorfiles_test.go
**Fire alarm:** ignore the capacity and always add to the first file; the first flush writes three entries to `errors-1.md` and no `errors-2.md`
**Inject:** errorfiles.go:ErrorStore.Add
**Pulled:** 2026-10-30 — rang: errors-1.md held all three entries and errors-2.md was empty

## Test: an emptied file keeps a person's text
**Purpose:** a file whose last entry goes is deleted only when nothing but the header is left (R3728)
**Input:** a store with one entry; the file reloaded with a hand-written note added; the entry removed; Flush
**Expected:** one write, not a delete, and its content still holds the note
**Refs:** crc-ErrorFiles.md
**Code:** errorfiles_test.go
**Fire alarm:** delete every file with no entries, as the first version did; the flush deletes the file and the note with it (seen live 2026-10-30)
**Inject:** errorfiles.go:ErrorStore.Flush
**Pulled:** 2026-10-30 — rang: the flush deleted the file and the note with it

## Test: the store recognizes its own writes
**Purpose:** a reload of what the store just wrote changes nothing; a different content is re-read (R3732)
**Input:** a store that flushed `errors-1.md`; Reload with the flushed content; then Reload with a hand-edited content lacking one entry
**Expected:** the first Reload reports no change; the second reports a change and the store no longer has that entry
**Refs:** crc-ErrorFiles.md
**Code:** errorfiles_test.go
**Fire alarm:** always re-parse on Reload; the first call reports a change
**Inject:** errorfiles.go:ErrorStore.Reload
**Pulled:** 2026-10-30 — rang: reloading the store's own write reported a change

## Test: the pass reconciles one path
**Purpose:** add missing, remove stale, leave matches with their dates, touch nothing else (R3712, R3713, R3721, R3723)
**Input:** a store holding, for `a.md`, a matching entry dated `2020-01-01` and a stale entry; an entry for `b.md`; an `other-subsystem` entry naming `a.md`; records `{a.md: [match, new]}` reconciled with today `2026-10-30`
**Expected:** the matching entry keeps `2020-01-01`; the stale one is gone; one new entry dated `2026-10-30`; the `b.md` entry and the other subsystem's entry remain
**Refs:** crc-ScheduleErrors.md, seq-schedule-errors.md
**Code:** schedule_errors_test.go
**Fire alarm:** compare values instead of keys, so the dated match counts as missing; a second entry for the match appears dated today
**Inject:** schedule_errors.go:reconcileErrorEntries
**Pulled:** 2026-10-30 — rang: the entries no longer matched the expected set (the dated match was treated as missing)

## Test: an empty record clears an error
**Purpose:** a fixed value removes its entry (R3719, R3721)
**Input:** a store with one entry for `a.md`; record `{a.md: whole, empty}`
**Expected:** the entry is removed
**Refs:** crc-ScheduleErrors.md
**Code:** schedule_errors_test.go

## Test: recording filters empty records through the store
**Purpose:** an empty record is kept only for a path with entries; any kept record sets pending (R3719, R3720, R3726)
**Input:** zero-value scheduleErrors with a store holding an entry for `a.md`; record `b.md: []`, then `a.md: []`, then `c.md: [f]`
**Expected:** `b.md` is not kept and pending stays false; `a.md` is kept (empty) and pending is true; `c.md` is kept
**Refs:** crc-ScheduleErrors.md
**Code:** schedule_errors_test.go
**Fire alarm:** drop every empty record without consulting the store; `a.md: []` is not kept, so a fixed value would never clear
**Inject:** schedule_errors.go:scheduleErrors.record
**Pulled:** 2026-10-30 — rang: the empty record for a path with entries was dropped

## Test: an append never clears
**Purpose:** an append sees only its new chunks, so it adds entries and removes none (R3727)
**Input:** a store with an entry for `a.md`; an empty partial record (dropped), then a partial record with a new failure, reconciled; then a whole record for `b.md` followed by a partial one
**Expected:** the existing entry survives and only the new failure's entry is added; the merged `b.md` record is whole and holds both failures
**Refs:** crc-ScheduleErrors.md
**Code:** schedule_errors_test.go
**Fire alarm:** let a partial record remove like a whole one; the existing entry is removed, which is the live defect of 2026-10-30
**Inject:** schedule_errors.go:reconcileErrorEntries
**Pulled:** 2026-10-30 — rang: the existing entry was removed, leaving only the new one

## Test: writeDateIndex marks an append partial
**Purpose:** the real indexing call reports an append as partial, so a fixed-looking append clears nothing (R3719, R3727)
**Input:** a live DB actor with a store holding one entry for `h.md`; writeDateIndex with a now-valid value, once as an append and once whole
**Expected:** the append leaves the entry; the whole store removes it
**Refs:** crc-ScheduleErrors.md, crc-Indexer.md
**Code:** schedule_errors_test.go
**Fire alarm:** invert the partial flag at the call (`whole` for `!whole`); the append removes the entry. Found as a past-the-list probe that left the suite green, 2026-10-30
**Inject:** indexer.go:Indexer.writeDateIndex
**Pulled:** 2026-10-30 — rang: the append left 0 entries (want 1) and the whole store left 1 (want 0)

## Test: the pass starts only when idle, once, and holds idle
**Purpose:** trigger and hold (R3720, R3722)
**Input:** zero-value DB; pending set; take with a queued write, then with an idle DB, then again while running
**Expected:** nothing starts while a write is queued; it starts once when idle (pending cleared); with running set, writeIdle is false and nothing else starts
**Refs:** crc-ScheduleErrors.md, crc-DB.md
**Code:** schedule_errors_test.go
**Fire alarm:** leave the running flag out of writeIdle; writeIdle reads true while the pass runs
**Inject:** db.go:writeIdle
**Pulled:** 2026-10-30 — rang: writeIdle read true while the pass ran

## Test: schedule change refuses a bad value
**Purpose:** R3724
**Input:** temp file `@dentist: 2026-04-15 09:00 cleaning`; rescheduleTag with new start `2026-13-45` as a dry run (the refusal comes before the file is read; a non-dry run with the refusal missing would reach the re-index, which a bare Server cannot do, and ring on a nil pointer instead of the assertion)
**Expected:** an error naming the parse problem; the file is unchanged
**Refs:** crc-Server.md
**Code:** reschedule_test.go
**Fire alarm:** skip the new-value check; the file is rewritten with the bad value
**Inject:** server.go:rescheduleTag
**Pulled:** 2026-10-30 — rang as a dry run: err = nil, want errScheduleBadValue (the first pull, without dry run, rang on a nil server field in the re-index and was not counted)

## Test: schedule parse and status report errors
**Purpose:** R3725, R3715
**Input:** scheduleParseResult for `every 4th thursday of novembr`; printErrorFiles over two values, then over none
**Expected:** parse reports an error with the reason (never "past end bound"); status prints `errors: 2` and one line per value; nothing for none
**Refs:** crc-CLI.md
**Code:** cmd/ark/status_errors_test.go

# ScheduleErrors
**Requirements:** R3712, R3713, R3716-3723, R3726, R3727, R3732

Records schedule parse failures as error entries owned by `schedule-parsing`.
Indexing records each stored file's failures on the DB actor; one error pass
runs when writes go idle and reconciles the entries against the records.
All state is DB-actor state (plain fields, no mutex), held in one struct on DB.

## Knows
- scheduleFailure: Tag, Value, Reason — one value that does not parse.
- failures: map[path]pathRecord — the latest record per stored path, emptied
  by each pass; pathRecord is the failures plus partial, set for an append,
  which sees only the appended chunks. (R3719, R3727)
- pending: bool — a record arrived since the last pass started. (R3720)
- running: bool — a pass is in flight; holds writeIdle false. (R3722)
- store: *ErrorStore — the error-file cache, loaded on first use. (R3723, R3726)

## Does
- ScheduleParseError(value, loc) error: nil when the value parses; a one-shot
  value ParseDateValue rejects, or a recurring value (IsRecurringSpec) whose
  ComputeNext from now with no end bound, bounds stripped by ExtractBounds, is
  zero. A bounded rule past its end is not an error. (R3716, R3717)
- scheduleErrorValue(date, path, f) string: `schedule-parsing DATE PATH @TAG:
  could not parse "VALUE"`, PATH `~`-abbreviated; scheduleErrorKey(path, f) is
  the same without the date, what matching compares. (R3718)
- recordScheduleFailures(path, fs, partial) [DB actor]: an empty whole record
  is kept only when the store has an entry naming path; a partial record (an
  append) is dropped when empty and otherwise merged into the waiting record,
  keeping its wholeness; a kept record sets pending. (R3719, R3720, R3726, R3727)
- errorFileChanged(path, content, exists) [DB actor]: indexing saw an error file
  change; store.Reload. (R3732)
- maybeStartErrorPass() [DB actor]: from checkWriteIdle and after a record —
  when writeIdle holds, pending is set and no pass runs, takes the records,
  reconciles the store against them (reconcileErrorEntries), and flushes; when
  there are writes, sets running and applies them off the actor, then one
  closure clears running and calls checkWriteIdle. (R3720, R3721, R3722)
- reconcileErrorEntries(store, records, today): for each recorded path, adds an
  entry dated today for each failure whose key no entry has, removes each owned
  entry naming that path whose key is no longer wanted (never on a partial
  record), leaves matches with their dates. Pure over the store. (R3713, R3721, R3723)

## Collaborators
- ErrorFiles: the store, its entries, ownership.
- EventScheduler: ParseDateValue, IsRecurringSpec, ExtractBounds, ComputeNext.
- DB: actor state, writeIdle.
- Indexer: writeDateIndex and RemoveFile post records.

## Sequences
- seq-schedule-errors.md

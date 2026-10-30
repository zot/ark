# Sequence: schedule parse errors
**Requirements:** R3719, R3720, R3721, R3722, R3723, R3726, R3732

Participants: WriteGoroutine (Indexer copy, during a store), DBActor (db.svc,
ScheduleErrors state and the ErrorStore), WriterGoroutine, ErrorDir
(`~/.ark/errors/`).

```
1. a file is stored or removed
  1.1. WriteGoroutine: writeDateIndex(path, tagValues, whole) judges each schedule tag value with ScheduleParseError
  1.2. WriteGoroutine: posts recordScheduleFailures(path, failures, partial) to DBActor (removal: empty; append: partial)
  1.3. WriteGoroutine: a path under ErrorDir reads the file and posts errorFileChanged(path, content, exists) instead
  1.4. DBActor: recordScheduleFailures keeps the record (empty only if the store has entries for path), sets pending
  1.5. WriteGoroutine: finishes its store; the completion closure reaches DBActor after the record (actor queue order)
2. writes go idle
  2.1. DBActor: checkWriteIdle → writeIdle true → maybeStartErrorPass
  2.2. DBActor: pending set and not running → clear pending, take records, reconcileErrorEntries edits the store
  2.3. DBActor: store.Flush renders the changed files; if any, set running (writeIdle now false)
3. the writes
  3.1. WriterGoroutine: applyErrorWrites — temp file and rename per file, or delete
  3.2. WriterGoroutine: posts the finish closure to DBActor
  3.3. DBActor: clear running, checkWriteIdle
  3.4. Watcher: indexes the written files; errorFileChanged finds each equal to what was written and leaves the store alone (1.3)
```

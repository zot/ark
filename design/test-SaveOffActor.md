# Test Design: SaveOffActor
**Source:** crc-Server.md

Guards R4032 to R4034: a save writes its file, re-indexes it off the DB actor
through a waited per-file scan, coalesces with the watcher's scan of the same
write, and answers 200 with an `indexWarning` carrying the cause when the re-index fails. The hold seam is
#276's `addHook`, whose scan stage reports every waited scan.

## Test: the re-index leaves the actor free
**Purpose:** a save's read and chunking run off the DB actor, and the save answers only once the file is stored (R4032)
**Input:** one indexed markdown file; `addHook` blocking the scan stage; `handleSave` with new content on a goroutine
**Expected:** the hook is reached; a `SyncVoid` probe answers within 5 s; the save has not answered; after release it answers 200 and the file is fresh
**Refs:** crc-Server.md, crc-DB.md, seq-editor-endpoints.md
**Code:** save_offactor_test.go
**Alarm:** 1
**Fire alarm:** restore the old tail: `handleSave` runs `db.indexer.RefreshFile` inside `SyncVoid`; red with "save answered 200 \"\" without reaching its off-actor re-index: it chunked on the DB actor". A second injection, `ReindexSaved` not waiting, is red with "save answered 200 while its file was still being re-indexed"
**Inject:** server.go:Server.handleSave, db.go:DB.ReindexSaved
@alarm-hash: 81d151bba2b4136a
**Pulled:** 2026-11-24 — both rang, re-pulled after #279's follow-up changed handleSave's failure branch: the old tail gave `save answered 200 "" without reaching its off-actor re-index: it chunked on the DB actor`; no waiting gave `save answered 200 while its file was still being re-indexed` *Earlier —* 2026-11-24 — both rang, after the #279 simplification pass (it changed nothing): the old tail (RefreshFile with the stored strategy in SyncVoid, result discarded) gave `save answered 200 "" without reaching its off-actor re-index: it chunked on the DB actor`; no waiting gave `save answered 200 while its file was still being re-indexed`

## Test: a failed re-index reaches the caller
**Purpose:** a re-index that fails reaches the caller: 200 with `{"indexWarning": "the file was saved, but the index still has its old content: CAUSE"}`, not a bare 200; a clean save stays a bare 200 (R4034)
**Input:** one indexed file; `storeFailHook` failing every store, wrapped as `storeScan` wraps; a save
**Expected:** 200 whose `indexWarning` is exactly the prefix and `injected store failure`; with the hook removed, a further save answers 200 with an empty body
**Refs:** crc-Server.md
**Code:** save_offactor_test.go
**Alarm:** 2
**Fire alarm:** `handleSave` ignores the failure and answers a bare 200, as the old handler did; red with "save with a failing re-index answered 200 \"\"; want 200 with indexWarning …". A second injection, the 500 answer #279 first shipped, is red with "save with a failing re-index answered 500 …; want 200 with indexWarning …"
**Inject:** server.go:Server.handleSave
@alarm-hash: 062907f75cb71171
**Pulled:** 2026-11-24 — both rang, after #279's follow-up moved the failure to 200 with indexWarning: a bare 200 gave `save with a failing re-index answered 200 ""; want 200 with indexWarning …`; the 500 first shipped gave `… answered 500 "the file was saved, but …"; want 200 with indexWarning …` *Earlier —* 2026-11-24 — rang, after the #279 simplification pass (it changed nothing): `save with a failing re-index answered 200 ""; want 500 "the file was written, but the index still has its old content: injected store failure"`

## Test: a save and the watcher store the file once
**Purpose:** the watcher's scan of the save's write supersedes the save's scan, so the file is stored once and the save hears the latest outcome (R4033)
**Input:** one indexed file; `storeFailHook` counting stores; the save held at its off-actor scan; a `startFileScan` of the path, as the watcher's event makes, while it is held
**Expected:** the save answers 200 from the watcher's scan; after releasing the save's own scan and draining writes, exactly one store
**Refs:** crc-DB.md, crc-FileScanActor.md, seq-editor-endpoints.md
**Code:** save_offactor_test.go
**Alarm:** 3
**Fire alarm:** restore the old tail (`RefreshFile` on the actor, beside the watcher's scan); red with "save answered 200 without reaching its off-actor re-index"
**Inject:** server.go:Server.handleSave
@alarm-hash: 062907f75cb71171
**Pulled:** 2026-11-24 — rang, re-pulled after #279's follow-up, with the old tail: `save answered 200 without reaching its off-actor re-index` *Earlier —* 2026-11-24 — rang, after the #279 simplification pass (it changed nothing), with the old tail: `save answered 200 without reaching its off-actor re-index`

## Test: content with no chunks is a failure
**Purpose:** a save whose new content yields no chunks answers with an `indexWarning`, since the old content stays indexed (R4034)
**Input:** a chat-jsonl source; `chat.jsonl` indexed with a message record, then saved as only a summary record
**Expected:** 200, the `indexWarning` beginning with the saved-but-not-indexed prefix and naming no chunks
**Refs:** crc-DB.md
**Code:** save_offactor_test.go
**Alarm:** 4
**Fire alarm:** `ReindexSaved` passes `false` for noChunksFails; red with "save of content with no chunks answered 200 \"\"; want 200 with an indexWarning naming no chunks"
**Inject:** db.go:DB.ReindexSaved
@alarm-hash: b10201b3f0ce2be9
**Pulled:** 2026-11-24 — rang, after the #279 simplification pass (it changed nothing): `save of content with no chunks answered 200 ""; want 500 naming no chunks`

## Test: the stored strategy is kept
**Purpose:** a save re-indexes with the strategy the file was indexed with, not its source's default (R4032). Added after a past-the-list probe (dispatching with no strategy) turned nothing red
**Input:** a source defaulting to lines; `a.md` added as markdown; a save
**Expected:** 200, and the file fresh under markdown
**Refs:** crc-DB.md
**Code:** save_offactor_test.go
**Alarm:** 5
**Fire alarm:** `ReindexSaved` dispatches with `scanOpts{}`; red with "after save: {… Strategy:lines}; want fresh under markdown"
**Inject:** db.go:DB.ReindexSaved
@alarm-hash: b10201b3f0ce2be9
**Pulled:** 2026-11-24 — rang, after the #279 simplification pass (it changed nothing): `after save: {… Status:fresh … Strategy:lines}; want fresh under markdown`

## The page's side (no harness)
The page (`install/html/content-markdown.html`) has no JS test harness, so R4035
was checked in a browser against a hermetic server on 2026-11-24 (#279's DONE
entry records the run): a warned Ctrl+S save showed the warning alone, cleared the
dirty state, and the eye button left Edit View without prompting; a real refusal
(a read-only file) still showed `Not saved: …`, prompted, and stayed in Edit View.
The page's fire alarm, the warning thrown as a refusal, was injected into the
served copy and the run showed `Not saved: the file was saved, but …`. This is a
record of one run, not a standing guard: a regression in the page is caught only
by repeating it.


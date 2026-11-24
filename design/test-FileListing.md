# Test Design: Listing indexed files without classifying them
**Source:** crc-DB.md, crc-RecallAgentBuilder.md
**Refs:** specs/db-write-actor.md, carves/actor-discipline.md

Covers R4037 and R4038. What these requirements forbid is cost, not output: a
classifying list and a plain one name the same paths. So the tests need an
observable for the cost. For R4037 it is a named pipe: an indexed file swapped
for a FIFO with a moved mtime is something `StaleFiles` stats, then blocks on
reading to hash, while a plain listing never opens it. For R4038 it is a busy
DB actor: a lookup that takes an actor turn waits behind it.

## Test: listing reads no indexed file
**Purpose:** R4037. `Files`, `AllChunkIDs`, `AllChunkIDsPartitioned`,
`FileChunkCounts` and `Remove` (with a pattern matching nothing) list the index without stat, read or hash of any file.
**Input:** three files indexed with the `line` chunker; the middle one replaced
by a FIFO whose mtime is an hour ahead.
**Expected:** each call returns within 5 s without error, and `Files` still
lists the swapped path. A call that blocks fails the test, which then opens the
pipe for writing so the stuck reader gets EOF.
**Refs:** crc-DB.md
**Code:** file_listing_test.go
**Alarm:** 1
**Fire alarm:** make `indexedFiles` list through `db.fts.StaleFiles()` again
(build its slice from each status's FileID and Path). Every one of the four
calls blocks on the FIFO and the test reports "blocked reading an indexed file"
four times (`Remove` too, five). Separately, make `Remove` list through
`StaleFiles` itself: only its call blocks. That second injection was first a
past-the-list probe, silent until `Remove` joined the test.
**Inject:** db.go:indexedFiles, db.go:Remove
@alarm-hash: db59ac1a8d52d06b
**Pulled:** 2026-11-24 — 2026-11-24 — rang. indexedFiles via StaleFiles: Files, AllChunkIDs, AllChunkIDsPartitioned, FileChunkCounts and Remove each "blocked reading an indexed file" (5 errors, 25 s). Remove alone via StaleFiles: only Remove blocked. Restores cmp-identical.

## Test: Files keeps StaleFiles' order, then the tmp:// documents
**Purpose:** R671, R4037. The switch must not reorder `ark files` output or
list a `tmp://` document twice (the overlay ids `FileIDPaths` merges in are the
same documents `TmpFiles` lists).
**Input:** twelve indexed files and two `tmp://` documents.
**Expected:** `Files` returns exactly the `StaleFiles` paths in their order,
followed by the two `tmp://` paths (in any order).
**Refs:** crc-DB.md
**Code:** file_listing_test.go
**Alarm:** 2
**Fire alarm:** two injections. Drop the `IsOverlayID` filter in `indexedFiles`:
the two `tmp://` paths appear twice and the length check fails. Separately,
drop the sort by file id: the twelve persistent paths come back in map order and
the order check fails.
**Inject:** db.go:indexedFiles
@alarm-hash: 9160e6f063a31044
**Pulled:** 2026-11-24 — 2026-11-24 — rang. Overlay filter dropped: "Files() has 16 paths, want 12 persistent + 2 tmp". Sort dropped: "persistent paths not in StaleFiles' order". Restores cmp-identical.

## Test: dispatch lookups take no actor turn
**Purpose:** R4038. Each pass of `ark connections recall next`'s loop finds its
work without waiting on the DB actor.
**Input:** a routing watcher's DB with result subscribers for session
`sess-A`; one curation doc, one directed-search task doc and one CLI-hunt doc
addressed to it. A goroutine holds the DB actor in a closure until the test
ends.
**Expected:** `lowestPendingCuration`, `lowestPendingBloodhound` and
`lowestPendingCLIHunt` each return within 5 s and each finds its doc.
**Refs:** crc-RecallAgentBuilder.md, seq-recall-agent.md
**Code:** recall_dispatch_actor_test.go
**Alarm:** 3
**Fire alarm:** put `lowestPendingBloodhound`'s listing back inside
`Sync(b.db, … db.Files())`. It waits behind the held actor and the test reports
"waited on the busy DB actor" for it.
**Inject:** recall_next.go:lowestPendingBloodhound
@alarm-hash: de4f474f6a2bd432
**Pulled:** 2026-11-24 — 2026-11-24 — rang. lowestPendingBloodhound back inside Sync(db.Files()): "lowestPendingBloodhound waited on the busy DB actor" after 5 s; the other two lookups returned. Restore cmp-identical.

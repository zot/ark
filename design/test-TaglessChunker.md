# Test Design: TaglessChunker
**Source:** crc-Indexer.md, crc-DB.md, crc-Store.md

Each test opens a fresh index under `t.TempDir()` with the real chunker
registry, so `chat-jsonl` is tagless exactly as in production. A chat
fixture is a small `.jsonl` transcript whose turns hold a tag use
(`@decision: fixture-x` at line start, no backticks, which heuristics 1
to 4 would count as a use), a tag definition (`@tag: fixture-tag ...`)
and an `@ext` routing. A markdown fixture holds the same lines, as the
control that tags still work elsewhere.

## Test: a chat yields no tags on add
**Purpose:** R3850, R3851, R3852, R3853 — no F, V, T, D, ED, X record from a chat; the markdown control yields them.
**Input:** add the chat fixture and the markdown fixture; call `fileLevelTags` on a raw chat line holding a lone escaped quote before `@decision: fixture-q`, with a control that the bytes yield the value ungated.
**Expected:** no `F` record names a chat chunk, `fixture-x` lists only the markdown file, no `D` record names the chat file, no `X` record has a chat chunk as source; the markdown file has all of them.
**Refs:** crc-Indexer.md, crc-DB.md
**Code:** tagless_test.go
**Alarm:** 1
**Fire alarm:** make `newChunkAccumulator` ignore the tagless check; the chat's `F` records and its `fixture-x` value appear. Separately, drop the tagless return from `fileLevelTags`; called directly on a raw JSONL line whose escaped quote makes the quote count before an `@` even, it yields `fixture-q` (a chat `D` record cannot appear this way: definitions need `@tag:` at line start, and a raw JSONL line starts with `{`).
**Inject:** indexer.go:Indexer.newChunkAccumulator, indexer.go:Indexer.fileLevelTags
@alarm-hash: 40a17c89ee5c9f9e
**Pulled:** 2026-11-11 — re-pulled after newChunkAccumulator became a free function (#225), delegated in a worktree at fbd9374: Indexer.newChunkAccumulator returning a bare accumulator and fileLevelTags testing only pdf, "chat chunks carry 2 F records, want 0" and the append test red too; restored clean *Earlier —* 2026-11-09 — rang, both injections: newChunkAccumulator with tagless forced false left 2 F records on the chat chunks and fixture-x on 2 chunks; fileLevelTags without the tagless return yielded fixture-q from the raw JSONL line. Restores byte-identical.

## Test: a chat yields no tags on append
**Purpose:** R3850, R3851 — the append path honors the declaration too.
**Input:** add the chat fixture with no tags, then append a turn holding `@decision: fixture-y` and refresh.
**Expected:** `fixture-y` has no chunks; no `F` record names a chat chunk.
**Refs:** crc-Indexer.md
**Code:** tagless_test.go
**Alarm:** 2
**Fire alarm:** build the append path's accumulator as a literal instead of through `newChunkAccumulator`; `fixture-y` appears.
**Inject:** indexer.go:Indexer.executeRefresh
@alarm-hash: fbd3ac3b058e512b
**Pulled:** 2026-11-11 — re-pulled, delegated in a worktree at fbd9374: the isAppend branch of executeRefresh building `chunkAccumulator{strategy: ...}` literally, "fixture-y on 1 chunks after an append, want 0"; restored clean. The Inject field named newChunkAccumulator, which the injection only calls; corrected to executeRefresh, the site it edits *Earlier —* 2026-11-09 — rang: the three append accumulators built as literals left fixture-y on 1 chunk and 1 F record after the append. Restore byte-identical.

## Test: an @ext into a chat still routes
**Purpose:** R3854 — a routing written in an ordinary file onto a chat chunk is unaffected.
**Input:** add the chat fixture, then a markdown file with an `@ext:` routing whose target is a line of the chat, routing `@topic: fixture-z`.
**Expected:** `fixture-z` lists the chat chunk.
**Refs:** crc-Indexer.md, crc-DB.md
**Code:** tagless_test.go
**Alarm:** 3
**Fire alarm:** make ExtMap skip a target chunk whose file's strategy is tagless when it applies a routing; `fixture-z` loses the chat chunk.
**Inject:** extmap.go:ExtMap.applyIndexExt
@alarm-hash: aeb92809134cc2d9
**Pulled:** 2026-11-09 — rang: applyIndexExt skipping targets in a tagless file left fixture-z routed onto no chunk. Restore byte-identical.

## Test: clearing removes a chat's planted tag records
**Purpose:** R3855, R3856, R3857 — the tag records of tagless files go; chunks, embeddings and other files' tags stay.
**Input:** plant a pre-rule chat: register a copy of the chat chunker with no `Tagless` method, index the chat under it from the mirror tree (only a mirror may author `@ext`, R3264) so the real extraction writes a value shared with the markdown file's `fixture-x`, a value of its own and an `@ext` routing onto the markdown file; plant a `D` record directly (definitions come only from the file-level pass over raw JSONL, where an `@tag:` always follows a quote or escaped newline and was already a mention); then swap the tagless `JSONLChunker` in under the same name and set `hcsweep` nonzero. Run ClearTaglessTags(false).
**Expected:** no `F` record names a chat chunk; `chat-only` is on no chunk; `fixture-x` is on the markdown chunk only; the routed `from-chat` is on no chunk; the chat's `D` is gone; the chat's chunks, the `EC` and `EF` counts and the markdown file's tag records are unchanged; `hcsweep` is 0; `Verify` (which recounts `T` from `F` and checks every routing) finds no issue.
**Refs:** crc-DB.md, crc-Indexer.md, crc-Store.md
**Code:** tagless_test.go
**Alarm:** 4
**Fire alarm:** drop the `deleteTagDefsInTxn` call; the chat's `D` survives and the read-back refuses the commit. Separately, drop the `hcsweep` reset; it stays nonzero.
**Inject:** tagless.go:DB.ClearTaglessTags
@alarm-hash: 56fb296880c57de8
**Pulled:** 2026-11-09 — rang, both injections: without deleteTagDefsInTxn the read-back refused the commit (a D record for file 2); without the hcsweep reset it stayed 7. Restores byte-identical.

## Test: a dry run changes nothing
**Purpose:** R3858, R3859 — the same work, rolled back, with the counts reported.
**Input:** the planted index above; run ClearTaglessTags(true), then read the index back through fresh transactions.
**Expected:** the result reports an `F` decrease; every record class count equals the count before the dry run, the planted `F` and `D` records are present, and `hcsweep` keeps its value.
**Refs:** crc-DB.md, crc-Store.md
**Code:** tagless_test.go
**Alarm:** 5
**Fire alarm:** return nil instead of the dry-run sentinel; the planted records are gone after the dry run.
**Inject:** tagless.go:DB.ClearTaglessTags
@alarm-hash: 56fb296880c57de8
**Pulled:** 2026-11-09 — rang: returning nil for the dry-run sentinel committed the clear, and the record counts changed (F 5 to 2, V 5 to 2, T 3 to 2, D 2 to 1). Restore byte-identical.

## Test: clearing twice removes nothing the second time
**Purpose:** R3855, R3858 — the operation is idempotent, and a clean index passes its read-back.
**Input:** the planted index; ClearTaglessTags(false) twice.
**Expected:** the second result's Before equals its After in every class except `S` stamps, if any.
**Refs:** crc-DB.md
**Code:** tagless_test.go

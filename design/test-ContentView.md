# Test Design: Content View rendering
**Source:** crc-Server.md, seq-content-fetching.md

Characterization tests for `handleContentView`'s render cases. Written to
pin the assembled HTML **before** the case-split refactor (#41 piece 4) so
the extraction is provably behavior-preserving, and kept afterwards as the
regression net the render path never had (design.md O63).

Harness is `setupContentView` (contentview_race_test.go): a live DB, a
source covering the test dir, and `{{.Content}}` stand-in templates, so a
test asserts exactly the HTML the render assembled with no shell noise.

Each test drives the real handler through `httptest` — the same door the
browser uses — rather than calling a renderer directly, so the dispatch
itself is under test.

**Not covered here** (needs fixtures disproportionate to the refactor,
tracked by design.md O63): PDF page aggregation (`renderPdfChunksByPage`)
and PDF single-chunk preview (`renderPdfPreview`) need a real PDF; the
chat-jsonl role-grouping loop needs chunks carrying `role` attrs, which
only the JSONL chunker produces.

## Test: markdown full-file renders one chunk div per chunk
**Purpose:** the AllChunks walk — the common `/content/` case. Each chunk
gets its own `<div class="ark-chunk">` carrying its range, its chunk ID,
and the file's ID, with goldmark-rendered content inside.
**Input:** an indexed multi-line `.md` file; `GET /content/<path>`.
**Expected:** one `ark-chunk` div per indexed chunk; every div carries a
non-empty `data-chunkid` and the same non-empty `data-fileid`; the markdown
is rendered (a heading emits `<h1>`, not literal `#`).
**Refs:** crc-Server.md, R1160-R1164, R2415, R2065

## Test: markdown single chunk honors ?range=
**Purpose:** the `isChunk` branch — an iframe preview of one chunk renders
that chunk alone, not the whole file.
**Input:** the same file; `GET /content/<path>?range=<first chunk range>`.
**Expected:** exactly one `ark-chunk` div, its `data-range` equal to the
requested range, and its `data-chunkid` matching the chunk at that
location; the body of a later chunk does not appear.
**Refs:** crc-Server.md, R1423, R1424, R2415

## Test: non-markdown chunked file escapes rather than renders
**Purpose:** the plain branch's chunk loop — the same div structure as
markdown but HTML-escaped, not passed through goldmark.
**Input:** an indexed `.txt` file whose text contains markdown syntax and
an HTML-special character; `GET /content/<path>`.
**Expected:** `ark-chunk` divs with chunk/file IDs as above; the markdown
syntax survives literally (no `<h1>`); the special character is escaped.
**Refs:** crc-Server.md, R1495-R1496, R1499

## Test: non-markdown single chunk is wrapped for the pin button
**Purpose:** the unchunked fallback with `?range=` — the curate-pin path
(R2417) still needs the wrapping div even when no chunk walk happens.
**Input:** the `.txt` file; `GET /content/<path>?range=<range>`.
**Expected:** one `ark-chunk` div wrapping the escaped chunk text, carrying
the requested range and the resolved chunk ID.
**Refs:** crc-Server.md, R2415, R2417

## Test: unindexed markdown falls back to a whole-file render
**Purpose:** the no-chunks fallback — a file readable in a source but not
in the index still renders, just without per-chunk structure.
**Input:** a `.md` file written into the source dir but never indexed;
`GET /content/<path>`.
**Expected:** the markdown is rendered (heading becomes `<h1>`) and no
`ark-chunk` div is emitted.
**Refs:** crc-Server.md, R1160-R1164

## Test: the pencil is offered only where save accepts the file
**Purpose:** R3665 — the view hides the editor for a file handleSave would refuse, by the same IsIndexed check, while an indexed file keeps it
**Input:** two markdown files under the source, one indexed and one not; `GET /content/<path>` through the real mux, template `hide={{.HideToggle}}`
**Expected:** `hide=false` for the indexed file, `hide=true` for the unindexed one
**Refs:** crc-Server.md, R3665
**Code:** contentview_test.go
**Alarm:** 1
**Fire alarm:** drop the IsIndexed term from newContentRender's writable check
**Inject:** server.go:newContentRender
@alarm-hash: 8e2f26cc6bce25f9
**Pulled:** 2026-11-12 — rang: `unindexed file: "hide=false …", want no pencil, since save refuses it` (re-pulled after #249 changed newContentRender). *Earlier —* 2026-10-27 (local) — rang: `unindexed file: "hide=false …", want no pencil, since save refuses it`

## Test: a refused save is logged
**Purpose:** R1087, R3668 — a save of an unindexed file is refused with 403, leaves the file untouched, and logs the refusal with its path
**Input:** an unindexed markdown file under the source; `POST /file/save` through the real mux, with the log captured
**Expected:** 403; the file's bytes unchanged; `save refused` and the path in the log
**Refs:** crc-Server.md, R1087, R3668
**Code:** contentview_test.go
**Alarm:** 2
**Fire alarm:** refuseSave answers 403 without logging
**Inject:** server.go:refuseSave
**Pulled:** 2026-10-27 (local) — rang: `log = "", want the refusal with its path`

Not tested here: the page's side (R3666, R3667), which is browser JavaScript in `install/html/content-markdown.html`, checked live in a browser.

## Test: a run is found by its two labels
**Purpose:** R3936, R3937 — `chunkRun` is the whole decision of which chunks a run shows and when it refuses: end before range is a 400, a label naming no chunk a 404.
**Input:** four chunk results; runs `3-3..7-7` and `5-5..5-5`; then end before range, a range that is no chunk, an end that is no chunk.
**Expected:** indexes 1..3 and 2..2; a 400, a 404 and a 404 refusal.
**Refs:** crc-Server.md
**Code:** contentview_test.go
**Alarm:** 3
**Fire alarm:** drop the `hi < lo` case, so end before range yields an empty slice bound instead of a refusal; red is the `5-5, 3-3` case reporting no 400.
**Inject:** server.go:chunkRun
@alarm-hash: d98c3f1ead602bbb
**Pulled:** 2026-11-12 — rang: `chunkRun(5-5, 3-3) = <nil>, want a 400 refusal`.

## Test: a run renders its chunks, read-only, and a bad label is refused
**Purpose:** R3935-R3938 — the route end to end: a run shows exactly its chunks, each with its own chunk ID though it starts mid-file, without the pencil; a range naming no chunk is a 404 rather than the old silent whole file; the order and pairing errors are 400s.
**Input:** a five-section markdown file; `?range=<2nd>&end=<4th>`; then `?range=999-999`, end before range, end alone, and an end that is no chunk.
**Expected:** three chunk divs, the middle one carrying its own range and chunk ID together, the first and fifth absent, `hide=true`; then 404, 400, 400, 404.
**Refs:** crc-Server.md, seq-content-fetching.md
**Code:** contentview_test.go
**Alarm:** 4
**Fire alarm:** restore the R1425 fallback by dropping the `notAChunk` refusal for a plain range; red is `?range=999-999` answering 200.
**Inject:** server.go:Server.newContentRender
@alarm-hash: 8e2f26cc6bce25f9
**Pulled:** 2026-11-12 — rang: `?range=999-999` answered 200 with the whole file, want 404.

## Test: a run keeps each chunk's own ID
**Purpose:** R3936 — invisible when violated: chunk IDs addressed by loop position put the wrong ID on every chunk of a mid-file run while the page looks right, and the pin button then pins the wrong chunk.
**Input:** the run test above.
**Expected:** the middle chunk's div carries its own range and its own chunk ID together.
**Refs:** crc-Server.md
**Code:** contentview_test.go
**Alarm:** 5
**Fire alarm:** in the markdown walk, address `chunkIDs` by loop position instead of `ch.Index`; red is the middle chunk not carrying its own ID.
**Inject:** server.go:contentRender.markdownBody
@alarm-hash: 052518d7831f561b
**Pulled:** 2026-11-12 — rang: with loop position in the markdown walk, the run's middle chunk did not carry its own ID.

# Test Design: One-pass mention scanning
**Source:** crc-Indexer.md
**Refs:** specs/tag-embeddings.md

Covers R4045 and, through it, R1317-R1325 and R2913. The scanner's whole
promise is that nothing changes except the cost, so the tests compare it with
the per-match recount it replaced, kept verbatim in the test file as an oracle,
and measure the cost on its own terms.

## Test: the scanner answers as the recount did
**Purpose:** R4045, R1317-R1325. Every tag gets the mention answer a count from
the top gives it, so `ExtractTagValues` (markdown and not) and `ExtractTags` are
identical to before.
**Input:** hand-written edge cases (backtick and tilde fences, indented and
tab-indented fences, an unclosed fence, mixed markers, a fence on the tag's own
line, quotes, indented code, embedded `@`, a tag on the first line, no trailing
newline, CRLF) and 3000 seeded random documents built from the same shapes.
**Expected:** identical mention answers, values and counts for every document.
**Refs:** crc-Indexer.md
**Code:** mention_scan_test.go
**Alarm:** 1
**Fire alarm:** stop the fence count at the line before the tag's own, so a
fence opening the tag's line no longer counts. The "fence on the tag line"
cases and random documents disagree with the oracle.
**Inject:** indexer.go:mentionScanner.isMention
@alarm-hash: ab99182a358e7302
**Pulled:** 2026-11-24 — 2026-11-24 — rang. Fence count stopped before the tag's own line: "tilde fence on tag line (markdown=true): mention answers [false false], want [true false]" and the strip test failing on the same case. Past the list: dropping TrimLeft (indented fences) also rang, on the indented and tab-indented fence cases and random documents. Restores cmp-identical.

## Test: strip removes what the recount would have
**Purpose:** R4045, R2913. `stripArkTags` decides from the same scanner, so it
removes exactly the spans the recount did.
**Input:** the same edge cases and 2000 seeded random documents, under both
strategies; the expected text is rebuilt from the oracle's answers.
**Expected:** byte-identical output.
**Refs:** crc-Indexer.md
**Code:** mention_scan_test.go
**Alarm:** 2
**Fire alarm:** make `stripArkTags`' scanner ignore the strategy (`markdown && false`;
plain `false` leaves `markdown` unused and the build fails, which proves nothing). Fenced tags are stripped, and the markdown cases differ.
**Inject:** indexer.go:stripArkTags
@alarm-hash: b1772f93dcecee1b
**Pulled:** 2026-11-24 — 2026-11-24 — rang. stripArkTags' scanner built with markdown && false: tab-indented fence, mixed fence markers and tilde-fence-on-tag-line cases differ. A first attempt with plain false failed to build (markdown unused) and was hidden by the output filter; it is not counted. Restore cmp-identical.

## Test: the markdown checks cost a constant factor
**Purpose:** R4045. On one 8000-line tag-dense document, extraction with the
markdown heuristics costs at most 3x extraction without them. Measured 1.0 to
1.05x after, 89x with the recount. A doubling ratio was rejected: the regex
and its allocations grow 14x for 8x the lines with or without the heuristics,
too close to the recount's 63x for a stable bound.
**Input:** `tagDenseMarkdown(8000)`; the fastest of seven runs for each side.
**Expected:** ratio at most 3.
**Refs:** crc-Indexer.md
**Code:** mention_scan_test.go
**Alarm:** 3
**Fire alarm:** restore the recount: reset the scanner's line cursor and fence
count to zero before heuristic 3's loop. The ratio jumps to about 89.
**Inject:** indexer.go:mentionScanner.isMention
@alarm-hash: ab99182a358e7302
**Pulled:** 2026-11-24 — 2026-11-24 — rang. Scanner cursor and count reset before the fence loop (the recount restored): "the markdown checks cost 74.5x extraction without them (601.9ms against 8.1ms)". Restore cmp-identical.

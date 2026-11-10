# Test Design: DisplayTags
**Source:** crc-Searcher.md
**Requirements:** R3861, R3862, R3864

## Test: a result set's tag summary reads each chunk by its own chunker
**Purpose:** ExtractResultTags applies markdown's fence rule only to markdown (or an unset chunker) and yields nothing for a tagless chunker (R3862, gaps O110 and O262)
**Input:** four filled results sharing a fenced `@fenced:` and a bare `@real:`, under markdown, line, chat-jsonl (a `@chat:` line) and no chunker; a tagless predicate naming chat-jsonl
**Expected:** `real` from the markdown, line and unset results; `fenced` only from the line result; nothing from the chat result
**Refs:** crc-Searcher.md
**Code:** display_tags_test.go
**Alarm:** 1
**Fire alarm:** restore the historical extraction, every chunk read as `"markdown"` with no tagless check; red on both the fenced and the chat assertions. Breaking only the tagless skip turns the chat assertion red by itself
**Inject:** search.go:ExtractResultTags
@alarm-hash: 07e28f5402ce6692
**Pulled:** 2026-11-10 — rang: with the historical all-markdown extraction restored, the fenced assertion failed (map[]) and the chat assertion failed (map[/c.jsonl:true]); with only the tagless skip disabled, the chat assertion failed alone

## Test: the chunker strategy reaches search results and ChunkInfo
**Purpose:** FillChunks records the file's chunker on each result (R3861) and ChunkInfo reports it (R3864)
**Input:** a fixture DB with one file indexed under the `line` strategy; ChunkInfo on its first chunk, and FillChunks on a result naming it
**Expected:** both report `line`, not empty and not the markdown fallback
**Refs:** crc-Searcher.md, crc-DB.md
**Code:** display_tags_test.go
**Alarm:** 2
**Fire alarm:** drop the `r.Chunker` assignment in FillChunksUsing, or the `Strategy` field in DB.ChunkInfo; each turns its own assertion red
**Inject:** search.go:FillChunksUsing, db.go:DB.ChunkInfo
@alarm-hash: e78d17b28839ee5e
**Pulled:** 2026-11-10 — rang: with the r.Chunker assignment dropped, 'result Chunker = "", want line'; with ChunkInfo's Strategy blanked, 'ChunkInfo.Strategy = "", want line' *Earlier —* 2026-11-10 — rang: with the r.Chunker assignment dropped, 'result Chunker = "", want line'; with ChunkInfo's Strategy blanked, 'ChunkInfo.Strategy = "", want line'

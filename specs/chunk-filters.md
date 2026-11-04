# Chunk-Level Filter Closures

Glue code for composing `WithChunkFilter` callbacks from stacked
filter row parameters. Runs during search candidate evaluation —
chunk-level narrowing that the existing file-level `resolveFilters`
cannot do.
Language: Go. Environment: ark server.

## Context

The search endpoint (`handleSearchGrouped`) accepts file-level
filters: path globs, tag names, FTS queries. These work by
prefiltering file IDs before search. But the stacked filter UI
(SEARCH-UI-IMPROVED.md) needs **chunk-level** filters: contains,
fuzzy, and tag filters that read chunk text and accept/reject
individual chunks during search.

microfts2 provides `WithChunkFilter(func(CRecord) bool)` for this.
The session chunk cache (`ChunkCache`) provides `ChunkText(path,
range)` to read chunk content. The glue code bridges them.

## resolveChunkLocation

A helper that resolves a `CRecord` to `(path string, range string)`
in one of its files, so the chunk cache can read its text. Steps, for
a given FileID of the chunk:

1. Look up the file path from a `fileIDPaths map[uint64]string`
   (pre-computed once per search from `FileIDPaths()`)
2. Get the FRecord via `CRecord.FileRecord(fileID)`
3. Find the FileChunkEntry where `ChunkID == CRecord.ChunkID`
4. Return `(path, entry.Location)`

**A filter reads a chunk's text through any of its files, not just the
first.** A chunk shared by several files lists them all in
`CRecord.FileIDs`, and some of them may no longer exist: missing files
are not auto-deleted (see [indexing.md](indexing.md)), so a file that
was moved or deleted keeps its claim on its chunks until someone
dismisses it. Reading only the first file made such a chunk unreadable
whenever the missing file came first, and the can't-verify rule below
then let it through a filter it does not match. Found 2026-11-04: a
`contains` row for a word found nowhere kept chunks of
`carves/done/trajectory-tool.md`, whose pre-move path was still indexed
as missing. So the text is read through each FileID in order, and the
first that resolves and reads supplies it. Only when none can is the
chunk unverifiable.

The `fileIDPaths` map is captured in the filter closure — computed
once at filter construction time, not per-chunk.

An overlay (`tmp://`) `CRecord` is never attached to a DB, so step 2 has
no `*microfts2.DB` to navigate: `CRecord.FileRecord` would dereference a
nil receiver and panic the search actor (crashing the server). Before
step 2, resolveChunkLocation guards on `CRecord.DB() == nil` and returns
*unresolved* for such a record. The caller's `chunkText` then returns
nil and the chunk filter keeps the chunk — the same "can't verify, don't
reject" degradation as a cache miss (R1401). This matters because any
`-fuzzy`/`-contains` chunk-filter search runs against the overlay, so
tmp:// documents reach the filter on every such query.

## Filter Closure Constructors

Functions that return `microfts2.ChunkFilter` (i.e.,
`func(CRecord) bool`). Each captures the session chunk cache
and the fileIDPaths map.

### ContainsChunkFilter(term string, cache, paths) → ChunkFilter
Reads chunk text, returns `strings.Contains(lower(text), lower(term))`.

### FuzzyChunkFilter(term string, cache, paths) → ChunkFilter
Reads chunk text, returns true if fuzzy score > 0 (typo-tolerant
substring match using the existing `fuzzyMatch` in librarian.go
or a simpler token overlap).

### TagChunkFilter(tag, value string, mode, cache, paths) → ChunkFilter
Reads chunk text, extracts tags with `ExtractTagValues`, returns
true if a matching tag/value pair is found. Mode: exact, regex,
or fuzzy.

### Polarity (with/without)

The `with` variants use the filter directly.
The `without` variants negate: `func(c CRecord) bool { return !filter(c) }`.

## Endpoint Integration

`handleSearchGrouped` gains a new request field:
```json
{
  "chunk_filters": [
    {"polarity": "with", "mode": "contains", "query": "design"},
    {"polarity": "without", "mode": "regex", "query": "tool_result"}
  ]
}
```

Each filter row becomes a `WithChunkFilter` option. Multiple
filters AND together (microfts2 semantics). The `fileIDPaths`
map is computed once per search before building the filters.

**Rows apply whether or not the request names a session.** A named
search session supplies its chunk cache; without one, the grouped
search makes a cache for that search alone, as `/search` and the CLI
do. The search panel sends no session, and before 2026-11-04 its
text rows were silently skipped for want of a cache.

Regex filters use the existing `WithRegexFilter`/`WithExceptRegex`
(more efficient than ChunkFilter for regex). Files filters use
the existing `resolveFilters` path (ID-level, not chunk-level).

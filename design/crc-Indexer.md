# Indexer
**Requirements:** R36-44, R117, R118, R121, R126, R360-368, R386, R502, R503, R505, R511, R517-522, R751, R752, R757, R795-797, R866, R868-870, R872, R873, R933-935, R953, R954, R956, R1009, R1018, R1019, R1021, R1022, R1037, R1038, R1103, R1106, R1113-1116, R1119-1126, R1128, R1317-1325, R1849-1854, R1869, R1890-1901, R1904-1908, R1923, R1926, R1983, R1984, R1996, R2000-2008, R2012, R2016, R2018, R2022, R2024, R2026, R2110-2112, R2365, R2374, R2427, R2696, R2729, R2864, R2913, R2915, R2977, R3008, R3050, R3061, R3074, R3090-3093, R3095-3100, R3104, R3106, R3107, R3244, R3264-3266, R3274, R3275, R3388, R3568, R3594, R3597, R3598, R3603, R3657-3660, R3719, R3726, R3727, R3732, R3801, R3802, R3850-3852, R3854, R3855, R4029, R4041, R4045, R4048

Coordinates adding, removing, and refreshing files. Drives microfts2
indexing, manages orphan-EC cleanup via callback, extracts tags from
file content, and updates the Store. Embeddings are written
asynchronously by Librarian.BatchEmbedChunks post-reconcile —
indexer doesn't write EC records itself. (R1923, R1926)

`ParseExtTarget(value) (target, tags, ok)` lives in `ext.go` next to the
chunkAccumulator. It splits an `@ext:` value into the TARGET substring
plus the chain of routed `TagValue` entries. The TARGET/tag boundary
scanner is **anchor-aware**: when scanning for the first `@tag:`
boundary, it skips over `"..."` and `/.../` spans so that an embedded
`@tag:` inside a target anchor is not mistaken for the start of the
tag list. Anchor openers are only consumed when they appear immediately
after a base's `:` (the only legal anchor start position); openers
elsewhere in the TARGET span are treated literally. ParseExtTarget
returns TARGET as authored text — base / modifier / narrower
decomposition happens in `DB.ResolveExtTarget` at resolve time so
the V record stores exactly what the user wrote. (R1983, R1984, R2365)
A reserved `insight: "..."` metadata field (no `@` sigil) may lead an
`@ext-candidate` value, before the TARGET; `ParseExtTarget` peels it via
`stripLeadingInsight`, skipping the quoted span so it may contain `@` or
`:`, and it is excluded from the routed-tag list. Leading-and-quoted
avoids ambiguity with an undelimited, possibly-spacey TARGET. (R3050)
A second reserved field, `@count: N` (signed int, `@` sigil), may trail an
`@ext-candidate` / `@ext-judgment` value; `ParseExtTarget` drops it from the
routed-tag list but — unlike a peel — **retains it in the returned value
text**, so the outer tag's V record mirrors the file line faithfully (the
index is a performance mirror of the source). The parsed count is handed to
the derivation to materialize the RC tally / signed RJ score. `@count` on a
committed `@ext` is excluded from routing and not materialized. (R3074)

The indexer threads the **source file's absolute directory** through
`runExtRouting` → `collectIndexExtPlans` / `collectReresolvePlans` so
After a mirror file's own publish, the indexer publishes its routings
(R3594): `ExtMap.RoutedByTarget(fileID)` groups the routed tag values of the
mirror's `@ext` tags by target file path, and each group goes to
`PubSub.PublishRouted`. The re-resolve path (a target re-indexed) publishes
nothing, since no association changed.
relative `PATH` bases can be absolutized at resolve time. Derived
once per file via `db.fileIDPath(sourceFileID)` and cached for the
loop. Re-resolution paths recover the source path from
`extSource[tvid_ext]` → `chunkFileID` → `fileIDPath`. (R2374)

`@ext` routing is delegated to ExtMap. During the indexed-chunk
callback, `collectIndexExtPlans` builds a per-class derivation plan for
each `TagValue` whose tag is `tagExt`, `extCandidateTag`, or
`extJudgmentTag` (previously `tagExt` only) and calls
`ExtMap.IndexExt(tvid, sourceChunkID, V, sourceFileid, class, txn, tt)`
with the tag's class, so ExtMap branches the write step (X+V+count vs
RC vs RJ). The candidate/judgment value carries the parsed `@count`
(R3074) through to the RC tally / signed RJ score. The source chunkID
threads in so ExtMap can compute `bothPersistent` per target. (R3061)
The reindex callback (microfts2 fires once per file with
`(fileid, orphanedChunkIDs, addedChunkIDs)`) calls
`ExtMap.ReresolveOnReindex(...)` for the canonical re-resolution
flow. The orphan callback path for source chunks calls
`ExtMap.CleanupSource(sourceChunkID, tvid_ext, txn, tt)` for each
tvid_ext held in `F[source][ext]`. (R1996, R2000-R2007, R2008,
R2012, R2016, R2018, R2022, R2024, R2026)

Overlay (`tmp://`) sources route through `runOverlayExtRouting`
(invoked from `DB.AddTmpFile`), which opens a **read-only**
`db.View` and threads that txn into `applyIndexExt`. An overlay
source can route to a *persistent* target whose fileid must be read
(`chunkFileID` → `fts.ReadCRecord`, for the self-reference check and
`fileidToTvids`), and that read needs a live txn even though the
overlay source writes no index records — `bothPersistent` is always
false, so the read-only txn suffices and the `TvidTxn` stays nil. The
cleanup counterpart (`CleanupSource` for an overlay source) keeps its
nil txn because it branches on `bothPersistent` before any index
access. (R2915)

## Knows
- fts: *microfts2.DB — trigram engine
- store: *Store — tag storage and EC/EF records (R1923)
- pubsub: *PubSub — notified after tag extraction (nil if no server)
- config: configRef — vends from the ConfigVendor; a withFTS view (each scan's store, each removal batch) holds a snapshot, so per-file work reads its scan's Config, never a vend (R4039, R4041)
- recallWatcher: *RecallWatcher — optional post-append hook;
  always present when the server is running (the watcher gates
  itself by reading `[recall].enabled` on each call). The
  indexer's `executeRefresh` isAppend branch calls
  `recallWatcher.OnAppend(path, strategy, newBytes, added)`
  after the chunk commits and the tag-value writes complete
  (R2696, R2729).

## Does
- newChunkAccumulator(strategy): the one way to build a chunkAccumulator;
  it records whether the strategy is tagless (DB.strategyTagless), and a
  tagless accumulator's indexedCallback records each chunk with no values
  (R3850). The check comes before ExtractTagValues and its heuristics,
  so they never run for a tagless chunk (R3852). Every indexing path
  (add, full refresh, append, prepared store, tmp://) constructs through
  it, so no path can forget the check. The check keys on the strategy of
  the file being indexed, the routing's source, never on a target: an
  `@ext` in an ordinary file still routes onto a chat chunk (R3854).
- fileLevelTags returns no values and no definitions for a tagless
  strategy, beside the pdf skip (R3851).
- clearChunkTagsInTxn(txn, tt, chunkID): the tag half of
  cleanupOrphanChunk, in its order: read the `@ext`-family tvids, remove
  the chunk's F/V/T (Store.RemoveTagValuesInTxn), then
  ExtMap.CleanupSource for each family tvid. cleanupOrphanChunk is
  DeleteChunkEmbeddingInTxn plus this; DB.ClearTaglessTags calls it alone,
  since its chunks stay (R3855, R3856).
- textForStore(fileid, path, data): the post-store hooks (afterAddStore, afterReindexStore) decode a UTF-16 file before fileLevelTags, since its chunk offsets index the decoded text (R3657), and keep the fileid's N record in step: written for a non-UTF-8 file, deleted for UTF-8; afterReindexStore drops the old id's record and the remove callback drops it in-txn beside the EF centroid (R3660). Both append preparers (prepareRefresh, prepareScan) and AppendFile decline a file that is not UTF-8, because append resumes from a UTF-8 locator in the raw bytes (R3658). A split failure on a UTF-16 file names the encoding (explainEncoding, R3659).
- RefreshStale sums the bytes its refreshes chunked and calls releaseMemory at
  the end when the sum reaches `releaseAfterScanBytes` (R3603).
- reresolvePlansFor(candidates) / reresolveMovedPremises(changed) (R3388):
  **one** plan builder and **one** updater for both things that can invalidate
  a routing — a file changing, and a link moving under an @ext premise.
  `collectReresolvePlans` is now the file-driven caller of the shared builder.
  `reresolveMovedPremises` runs `applyReresolve` **once per file the routing
  touches**, because that function is file-scoped (`filterByFileWithIDs` keeps
  only chunks whose fileid matches) while a moved premise spans two files: the
  one being left and the one being arrived at. A file change never needs both,
  since each file's own event supplies its scope — a *link* moving changes
  neither file, which is the hole the single-hop tier exists to plug and the
  reason this is the only caller passing both. Order-independent by
  construction (each call re-reads `oldAll`), and both share one transaction so
  a routing is never half-moved. Driven from `DB.SyncLinkPath`, on the actor.
  Not fully proven — see gap O210.
- AddFile(path, strategy): add to microfts2 via AddFileWithContent with
  WithIndexedChunkCallback (R1904). indexedCallback re-extracts per-chunk
  tags from each new chunk's original content (R2913) for chunkid-keyed
  F/V/T writes (R1904). File-level tags + defs for pubsub/
  schedule and D-record writes are re-extracted from the returned content
  via fileLevelTags (R1926, R2913). Embeddings for
  newly-indexed chunks are written later by Librarian.BatchEmbedChunks.
  Eliminates splitChunks call (R1123).
- RemoveFile(path): resolve path to fileid via microfts2, use
  RemoveFileWithCallback to atomically delete orphaned EC records
  via Store.DeleteChunkEmbeddingInTxn and delete the EF centroid
  via Store.DeleteFileCentroidInTxn. The same callback deletes the
  file's tag definitions and page contents, so the whole removal is
  one transaction (R3801). (R1850, R1852, R1853)
- RemoveByID(fileid): same callback pattern as RemoveFile. (R1851)
- RemoveFiles(paths): a batch through microfts2's RemoveFiles, one
  transaction; its callback runs cleanupOrphans once for the batch's
  orphans, deletes each removed file's encoding, centroid and page
  contents, and drops all their tag definitions in one scan
  (Store.deleteTagDefsInTxn with the set). A path not indexed is
  skipped. noteScheduleRemoval runs for each path after. (R3802)
- RefreshFile(path): check for append-only change first. If append:
  use AppendChunks path. Otherwise full re-add to microfts2 via
  ReindexWithCallback to atomically delete orphaned EC records and
  track new chunkIDs (R1849, R1852, R1854). Per-chunk tags arrive via
  WithIndexedChunkCallback (re-extracted from each chunk's original content, R2913);
  file-level tags + defs are re-extracted from prep.data in
  executeFullRefresh (R1126, R2913). Eliminates splitChunks call (R1124).
- RefreshStale(patterns): get stale files from microfts2, optionally filter
  by patterns, refresh each one in parallel. A file microfts2 judged stale is
  never unchanged-skipped (R2864): a byte-identical stale file is stale by
  chunker version and must be re-chunked (R3597). It is the no-server path;
  with a server, DB.RefreshOffActor dispatches each stale file instead (R4048).
- staleMatching(statuses, patterns, matcher): the stale files among statuses,
  in their disk spelling (R3631), kept when any pattern matches (all when none
  is given). Shared by RefreshStale and DB.RefreshOffActor. (R4048)
- executeRefresh append branch: any AppendChunks error, including
  `ErrChunkerVersionStale`, falls through to executeFullRefresh (R3598).
- prepareScan / storeScan with force (R3568): a forced scan never takes the
  append branch and never skips an unchanged file at store time, so the whole
  file is re-chunked and stored through ReindexPrepared. Worker pool (NumCPU goroutines)
  reads files and detects appends. Per-chunk tags arrive via the indexed
  callback (re-extracted from each chunk's original content, R2913); file-level tags + defs are
  re-extracted in executeRefresh from prep.data (full) or prep.newBytes
  (append) (R1126, R2913). ChanSvc actor serializes all index writes.
  Errors skip the file and log a warning.
- DetectAppend(path, fileid): get FileInfo from microfts2, check
  FileLength > 0, stat file for growth, hash first FileLength bytes,
  compare to stored ContentHash. Returns true if append-only.
  (Future: back-seek from last chunk for unclean boundary detection.)
- Unchanged-skip (R2864): when a change is not an append, prepareRefresh
  compares the already-read `data` to the stored FileInfo — if
  `len(data) == FileLength` and `sha256(data) == ContentHash` it sets
  `prep.unchanged`, and executeRefresh returns without re-chunking.
  Skips the expensive no-op full refresh on redundant / no-growth events
  for large append-only files (chat JSONLs); an in-place edit fails the
  hash and still full-refreshes.
- AppendFile(path, fileid, strategy): read new bytes from FileLength
  to EOF, parse last ChunkRange for base line, call AppendChunks
  with WithBaseLine/WithContentHash/WithModTime/WithFileLength and
  WithIndexedChunkCallback (R1894). Embedding refresh is handled by
  Librarian on the next BatchEmbedChunks pass. Per-chunk tags arrive via
  the indexed callback (re-extracted from each chunk's original content, R2913); file-level tags +
  defs are re-extracted from the appended bytes (fileLevelTags).
  Store.AppendTagValues writes chunkid-keyed F/V/T records for
  newly-inserted chunks. (R1894, R1923, R2913)
- ExtractTags(content []byte): scan content with regex `@[a-zA-Z][\w.-]*:`,
  return map[string]uint32 of tagname → count. Tag name is the part
  between @ and : (lowercase). Matches anywhere in content (inline tags
  are valid).
- ExtractTagValues(content []byte, strategy string): scan content for
  `@tag:` patterns and return one `(Tag, Value)` per match — the *outer*
  tag of each line, with `Value` capturing from after `@tag:` to end of
  line. Compound semantics (the embedded `@x: y` segments inside that
  value) are NOT peeled here; each outer-tag owner — `ParseExtTarget`
  for `@ext`, future handlers for other tags — interprets its own
  embedded structure. Skips mentions per R1317-R1325. (R1317-R1325,
  R2110, R2111, R2112)
- (substrate v3, R2913) **Full-text trigram; tag-strip at embed only.** The
  trigram index is full-text — microfts2 indexes chunk content verbatim (no
  ContentTransform; the hook was rolled back), so an FTS query for a literal
  tag (`@note: bubba`) finds the chunk carrying it. ark strips ark-tag spans
  (`stripArkTags` — a full-line tag also drops its trailing newline, an inline
  tag keeps the rest of its line) only on the **meaning axis**, in
  `Librarian.BatchEmbedChunks`, so the EC embedding is tag-free while the
  trigram index and retrieval keep the original content. A chunk that is all
  `@tag:` lines strips to empty and is skipped at embed (the tag axis carries
  it). Per-chunk tags reach the indexer by re-extracting (`ExtractTagValues`)
  from each new chunk's **original** content in `indexedCallback`, written as
  chunkid-keyed F/V records; a content-dedup'd chunk shares the chunkid and
  its F/V records, so the single fire that lands suffices. File-level tags +
  defs are re-extracted directly from the source bytes (`fileLevelTags`).
  ark's F/V records are the canonical per-chunk tag store — no tags are
  duplicated into microfts2 Attrs. Tag *recognition*
  (ExtractTagValues/ExtractTagDefs, R1317-R1325) is unchanged. Forces a
  one-time re-index + re-embed (operator-run). Within-file duplicate *defs*
  still collapse (deferred — ARK-STATE.md #14).
- mentionScanner (newMentionScanner(content, markdown)): checks one
  document's tag matches for mentions (not real tags), asked in ascending
  offset. isMention(atPos) applies four heuristics in order: (1) no
  preceding whitespace and not at line start → mention. (2) Odd quote
  count (backtick + double-quote) before `@` on the same line → mention.
  (3) markdown only: an odd number of lines opening with a fence
  delimiter, from the top through the tag's own line → mention. (4)
  markdown only: line starts with 4+ spaces or tab → mention.
  (R1317-R1325) The fence count of (3) is carried in the scanner (a line
  cursor and a count) and resumes where the last check stopped, so a
  document costs one pass; ExtractTags, ExtractTagValues and stripArkTags
  each make one scanner per document (R4045).
- ExtractTagDefs(content []byte): scan content for `@tag: <name> <description>`
  lines. First word after `@tag:` is the tag name, rest is description.
  Returns map[string]string (tagname → description).
- WriteDateIndex(path string, tagValues []TagValue): for each tag value
  (Also judges each schedule value with ScheduleParseError and posts the
  file's failures, possibly none, to the DB actor's recordScheduleFailures (an
  append's record is partial: it adds and never clears, R3727); a
  path under `~/.ark/errors/` reads the file and posts errorFileChanged instead.
  RemoveFile and RemoveByID post the empty list, or errorFileChanged with the
  file gone.
  See crc-ScheduleErrors.md. R3719, R3726)
  matching a schedule tag in config, check Config.MatchesScheduleFilter(path)
  first — skip if file is outside schedule scope. Then call EnsureUpcoming
  on the scheduler. Called from AddFile, RefreshFile, AppendFile after tag
  extraction. (R866, R868, R869, R870, R872, R953, R954, R956)

## Collaborators
- microfts2.DB: file identity, trigram indexing, staleness detection
- Store: tag record storage (T/F/V prefix keys), EC/EF record cleanup via callback
- Config: schedule tag declarations for date indexing
- PubSub: notified after tag extraction (Publish call)
- Librarian: writes EC/EF records post-reconcile (BatchEmbedChunks); not invoked synchronously from the Indexer (R1923)
- ExtMap: orchestrates @ext routing during the indexed-chunk
  callback, the reindex callback, and the source-side orphan
  callback
- RecallWatcher: post-append hook for `chat-jsonl` sources;
  the indexer calls `OnAppend(path, strategy, newBytes, added)`
  with the freshly-appended bytes and the chunkIDs the chunker
  emitted, letting the watcher run its turn-boundary state
  machine (R2696, R2729)

## Sequences
- seq-add.md
- seq-server-startup.md
- seq-pubsub.md
- seq-ext-routing.md
- seq-recall-watcher.md

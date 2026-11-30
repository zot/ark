# Test Design: Searcher
**Source:** crc-Searcher.md

## Test: merge combines scores
**Purpose:** Results from both engines merged by (fileid, chunknum)
**Input:** fts=[{id:1,chunk:0,score:0.8}], vec=[{id:1,chunk:0,score:0.6}]
**Expected:** merged result {id:1,chunk:0,score:combined(0.8,0.6)}
**Refs:** crc-Searcher.md, R49

## Test: merge handles disjoint results
**Purpose:** Files appearing in only one engine still appear in combined
**Input:** fts=[{id:1,chunk:0}], vec=[{id:2,chunk:0}]
**Expected:** both results appear (with zero score from missing engine)
**Refs:** crc-Searcher.md, R49

## Test: results sorted by combined score
**Purpose:** Output is sorted descending by combined score
**Input:** multiple results with various scores
**Expected:** highest combined score first
**Refs:** crc-Searcher.md, R50

## Test: intersect keeps only common results
**Purpose:** Split search with both flags intersects results
**Input:** fts=[{id:1},{id:2}], vec=[{id:2},{id:3}]
**Expected:** only {id:2} in output
**Refs:** crc-Searcher.md, R57

## Test: single flag returns single engine results
**Purpose:** --about alone returns EC (Librarian.SearchChunks) results without intersection
**Input:** about="concept", no contains/regex
**Expected:** EC vector results passed through directly
**Refs:** crc-Searcher.md, R56

## Test: contains and regex compose
**Purpose:** --contains drives FTS, --regex post-filters results
**Input:** contains="foo", regex="bar"
**Expected:** FTS results filtered by regex pattern
**Refs:** crc-Searcher.md, R55

## Test: k limit applied
**Purpose:** -k flag limits result count
**Input:** 50 results, k=10
**Expected:** only top 10 returned
**Refs:** crc-Searcher.md, R58

## Test: after filter
**Purpose:** --after filters by file timestamp
**Input:** results with various timestamps, after=yesterday
**Expected:** only results newer than yesterday
**Refs:** crc-Searcher.md, R60

## Test: post-filter funnel applies to a tag primary (Sleeping Sentry)
**Purpose:** R2951 — an index-lookup primary (-tag/-file-tag) routes its
candidate set through the same post-filter stack and default search_exclude
scope as a content-scan primary. Guards against the F2 bypass where
SearchTagChunks returned the tag set directly.
**Input:** three @guard chunks (keep.md/other.md/excluded.md); config
search_exclude=`**/excluded.md`; SearchTagChunks invoked with (a) `-files
'**/keep.md'`, (b) `-contains needle`, (c) no explicit filter.
**Expected:** (a) {keep.md}; (b) {keep.md}; (c) {keep.md, other.md}.
**Refs:** crc-Searcher.md, seq-search.md, R2951
**Code:** search_tag_funnel_test.go

## Test: resolveChunkLocation guards a DB-less (overlay) record
**Purpose:** A `tmp://` overlay `CRecord` is never attached to a DB, so its
`db` is nil. resolveChunkLocation must treat it as unresolved rather than call
`FileRecord` on it — a `-fuzzy`/`-contains` chunk filter over the overlay
otherwise dereferences a nil `*microfts2.DB` and panics the search actor,
crashing the server. Sleeping Sentry against the overlay nil-DB crash.
**Input:** `microfts2.CRecord{ChunkID:1, FileIDs:[{FileID:42}]}` with `db`
nil (unattached, as overlay records are), and `paths{42: "/tmp/overlay-doc.md"}`
so the fileid resolves to a path — leaving the nil-DB guard as the only thing
between the call and a nil-receiver deref.
**Expected:** returns `("", "", false)` (unresolved), no panic. Before the
guard the call panicked at `microfts2.(*DB).readFRecord` on a nil receiver.
**Refs:** crc-Searcher.md, R2959, R1401
**Code:** search_nildb_test.go

## Test: the fence holds against every file filter
**Purpose:** no `-files` row and no structural filter lifts the fence (R3584)
**Input:** system_exclude=`**/fenced/**`, candidates in `fenced/` and `open/`; SearchTagChunks with (a) no filters, (b) a positive `-files '**/fenced/**'` row, (c) structural `FilterFiles`, (d) structural `ExcludeFiles` of something else
**Expected:** no case returns a `fenced/` chunk; (b) and (c) still disable the noise filter (R940 unchanged)
**Refs:** crc-Searcher.md, seq-search.md
**Code:** search_tag_funnel_test.go
**Alarm:** 1
**Fire alarm:** let a positive `-files` row disable the fence as it disables the noise filter (return nil fence from the same early exit); red on (b). Case (d) also guards the append: assigning `opts.ExcludeFiles = fence` instead of appending loses the explicit exclude, and `other/` comes back
**Inject:** search.go:Searcher.defaultExcludes, search.go:Searcher.SearchTagChunks
**Pulled:** 2026-10-25 — rang

## Test: -system lifts only the fence
**Purpose:** the one way past the fence leaves the noise filter alone (R3590)
**Input:** as above plus search_exclude=`**/noise/**`; SearchTagChunks with `opts.System`
**Expected:** `fenced/` chunks return; `noise/` chunks stay hidden
**Refs:** crc-Searcher.md
**Code:** search_tag_funnel_test.go
**Alarm:** 2
**Fire alarm:** clear the noise list too when `opts.System` is set; red on the noise chunk
**Inject:** search.go:Searcher.defaultExcludes
**Pulled:** 2026-10-25 — rang

## Test: a routed tag passes the noise filter in a tag primary
**Purpose:** ext-routed values are exempt from search_exclude, not from the fence (R3587)
**Input:** search_exclude=`**/noise/**`, system_exclude=`**/fenced/**`; candidates: an inline-tagged chunk in `noise/`, a routed one in `noise/`, a routed one in `fenced/`; `routed` holds the two routed IDs
**Expected:** only the routed `noise/` chunk returns
**Refs:** crc-Searcher.md
**Code:** search_tag_funnel_test.go
**Alarm:** 3
**Fire alarm:** apply the noise list to every candidate, ignoring `routed`; red on the routed noise chunk
**Inject:** search.go:Searcher.SearchTagChunks
**Pulled:** 2026-10-25 — rang

## Test: routedPrimaryChunks picks only matching routed values
**Purpose:** the exempt set is routed values that satisfy the predicate, not any routed value (R3587)
**Input:** a fake ExtMap view with chunk A routed `@status: done`, chunk B routed `@owner: bill`, chunk C with only inline `@status: done`; predicate `status:done`
**Expected:** {A}
**Refs:** crc-Searcher.md
**Code:** search_tag_funnel_test.go
**Alarm:** 4
**Fire alarm:** skip the value check (`p.MatchValue`); red when a `status:open` predicate still returns A
**Inject:** search.go:routedPrimaryChunks
**Pulled:** 2026-10-25 — rang

## Test: a filter reads a shared chunk through a file that still exists
**Purpose:** a chunk shared with a missing file must be verifiable through its other file, so a row it does not match rejects it (R3799). Found 2026-11-04: moved carves kept their pre-move paths as missing files, and chunks listing those first passed a `contains` row for a word found nowhere.
**Input:** two files with identical content (one shared chunk), the first indexed then deleted from disk without a rescan, as a moved or deleted file stays until dismissed. Precondition asserted: the chunk's `FileIDs[0]` maps to the deleted path, or the test proves nothing.
**Expected:** `chunkText` returns the chunk's text; a `ContainsTermsChunkFilter` for a word in the chunk keeps it and one for a word not in it rejects it. The same holds when the first file does not resolve at all (its ID absent from the path map) rather than failing to read.
**Refs:** crc-Searcher.md, R3799, R1401
**Code:** chunkfilter_files_test.go
**Alarm:** 5
**Fire alarm:** read only `crec.FileIDs[0]` again (the old `resolveChunkLocation`); `chunkText` returns nil and the absent-word filter keeps the chunk. Second injection, found past the list: return nil instead of trying the next file when one does not resolve; red on the unresolved-path case only
**Inject:** search.go:chunkText
@alarm-hash: 97e73fc09ec8834f
**Pulled:** 2026-11-04 — rang — first-file-only read: all three assertions red (nil text, absent-word row kept the chunk, unresolved case nil); return-nil-on-unresolved: red on the unresolved case only *Earlier —* 2026-11-04 — rang — chunkText returned nil for the shared chunk and the absent-word row kept it

## Test: rows apply to a grouped search with no session
**Purpose:** the search panel sends no session; its rows must still narrow the results (R3800)
**Input:** `TestSearchGroupedReadsFieldLikeAShell`'s cases, with no `session` in any body (as the panel sends them), plus a row for a word found nowhere
**Expected:** the row cases narrow as before; the absent-word row returns no groups
**Refs:** crc-Searcher.md, crc-Server.md, R3800
**Code:** shellterms_test.go
**Alarm:** 6
**Fire alarm:** build the non-about rows only when `opts.Cache != nil` again; the absent-word case returns every `said` file
**Inject:** search.go:Searcher.SearchGrouped
@alarm-hash: 665eecc79854f091
**Pulled:** 2026-11-04 — rang — the absent-word row returned all three said files, and Item 12's "a row is read the same way" lost its narrowing too

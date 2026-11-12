# Librarian
**Requirements:** R1277-1279, R1292, R1293, R1295, R1296, R1306-1308, R1529, R1530, R1587, R1593, R1594, R1596, R1597, R1604, R1608-1617, R1621, R1622, R1830, R1831, R1846-1848, R1854, R1862-1864, R1913-1916, R1922, R1927-1931, R2158, R2163-2173, R2194-2225, R2228, R2230, R2232-2257, R2313-2321, R2324, R2326-2343, R2409, R2567-2599, R2603, R2609, R2617, R2618, R2620-2626, R2629, R2634, R2639-2641, R2643, R2644, R2647, R2655-2660, R2662, R2667, R2668, R2670-2674, R2676, R2677, R2681, R2684-2686, R2742, R2743, R2905-2913, R2961-2965, R2973, R2991, R2992, R3004, R3067, R3070, R3075, R3079-3082, R3163-3165, R3185-3187, R3192, R3195, R3414, R3415, R3570, R3573, R3575, R3577, R3579, R3580, R3585, R3587, R3588, R3591, R3592, R3604, R3611, R3752, R3753, R3758-3760, R3872, R3882-3894, R3897, R3899, R3922

Owns ark's local embedding work: the nomic model, tag and chunk
embeddings, the related-tags lookup, and the recall and
find-connections substrates. It never looks for a Claude Code CLI;
nothing it does needs one (R3899). The model loads on first embedding
query and stays warm until TTL expiry.

## Knows
- mu: sync.Mutex — protects all mutable state
- db: *DB — for V record queries, Store access, search
- model: *llama.Model — warm embedding model (nil when unloaded)
- modelCtx: *llama.Context — default embedding context (2048/8, for tags/queries)
- tierCtxs: []*llama.Context — per-tier contexts for chunk embedding (R1594)
- tiers: []EmbedTier — sorted by byte limit ascending (from Config)
- modelPath: string — path to GGUF file from config
- modelTimer: *time.Timer — TTL for model unloading
- (removed: lastEmbedded — superseded by chunkID-based dedup, R1847)
- pendingConnections: []ConnectionsRequest — lotto tube queue (find-connections, R2321)
- connectionsWaiters: []chan struct{} — signaled when a connections request is queued (R2321)
- connectionsResults: map[string]*ConnectionsRecord — requestID → in-flight record (chunkIDs, deadline, status, timer) (R2319, R2331)
- connectionsLastWait: time.Time — last observed `ark connections --wait` consumer (R2320)
- connectionsAvailWindow: time.Duration — availability window (config or constant) (R2320)
- (substrate) `Librarian.modelCtx` is reused to embed bare-text inputs ad-hoc (R2572); no separate context.

## Does
- The EC scans (SearchChunksMulti, chunksForDefs, computeTagTopK) skip a stored vector by its dimension through chunkVecDim, not by its byte length, and score it through cosineFromBytes, which handles float32 and int8 alike (R3752, R3753).
- chatSubchunks (recall.go): markdown sub-chunks of a chat turn, each carrying its voice: an open `<thinking>`/`<narration>` span is closed at a sub-chunk's end and reopened at the next one's start (R3611).
- After each embed tier's `ctx.close()`, releaseMemory when the tier embedded at
  least `releaseAfterEmbedChunks` chunks (R3604).
### Find-Connections Substrate (substrateOp)
- substrateOp: the operation object (Monadic Wrapper) for one normal-mode
  find-connections computation. Holds a DB read view bound to a private
  fts.Copy() (l.db.withFTS) as its sole fts door, so the pass's cache
  reads (FileIDPaths, FileInfoByID, SearchFuzzy) never race the write
  actor's InvalidateCaches. runSubstrate builds it (newSubstrateOp) and
  calls compute → forInput ×N. Embedding and the bbolt-only vector
  search (SearchChunks) stay on the live Librarian. (R2579, R2580, R2581, R3163)

### Tag-value paths
- resolveTagValuePaths(tag, value): the files whose chunks carry a
  (tag, value), for a related-tags entry. Drops fenced paths always
  (R3585) and noise paths only for chunk IDs that are not in
  `ExtTagValueChunks(tag, value)`, so a routed value keeps its path
  (R3587). Both lists come from the Config accessors.

### Embeddings
- EmbedQuery(text string) ([]float32, error): embed a query string
  using the warm model. Loads model on first call. Resets TTL.
- EmbedBatch(texts []string) ([][]float32, error): embed multiple texts
  in one GPU dispatch. Used by BatchEmbed for efficiency. (R1295)
- RelatedTagValues(query string, k int) ([]TagMatch, error): the related-tags
  lookup. Embeds the query, then scores it by cosine against every live EV
  vector and every live EW vector (R3889). Liveness and counts come from one
  TvidMap snapshot: an EV is live when the map holds its tvid, an EW when a
  current value of its tag yields the term under tagTerms (R3890). An entry is
  (tag, value or term, count, score, paths), count the number of current
  values of the tag carrying it (R3891); a term equal to a whole value of the
  same tag merges into one entry at the better score (R3892). Best first, cut
  to k. Errors when no model is configured (R3897).
  Values of the tag `tag` (definitions) are skipped on both sides, by
  liveTerms and by rankRelated's EV loop, so they yield no terms and no
  entries (R3922); `tagDefTag` names it.
- tagTerms(value string) []string: the terms one value contributes, a pure
  function — a list-shaped value's comma-separated parts (trimmed, trailing
  period dropped), any other value itself (R3882, R3883). isListShaped holds
  the rule: at least one comma, every part non-empty, at most 40 characters,
  and free of `.` `:` `;` `?` `!`, parentheses, backticks and quotes.
- termEmbedText(term string) string: the term with hyphens converted to
  spaces (R3884).
- enqueueStoreWrite(write func()): route a store mutation from the
  off-slot embed goroutine back onto the write actor —
  `SyncVoid(db, func(db){ db.enqueueWrite(func(_){ write() }) })`.
  The GPU compute stays off the slot; only the short store write
  holds it, and the slot is released between batches (R3415).
- BatchEmbed(): scan MissingTagNameEmbeddings + MissingTagValueEmbeddings
  + MissingTagDefEmbeddings, resolve tvids via ScanVRecordTvids, embed
  in batches of 50 using EmbedBatch (GPU dispatch off the write slot),
  then write each batch's T vectors, EV records, and ED records through
  enqueueStoreWrite — one write-actor closure per batch, GPU call outside
  it (R3415). Hyphens→spaces for tag names; "tag: value" format for
  compounds; raw description text alone for tag defs (no tag name in the
  embedded text — see specs/tag-def-embeddings.md "What Gets Embedded").
  Runs in the off-slot embed goroutine launched post-reconcile (R3414).
  (R1292, R1293, R1295, R2158, R3414, R3415)
  A fourth block embeds terms: MissingTermEmbeddings (Store) lists the
  (tag, term) pairs of live values, by tagTerms, that have no EW record;
  each is embedded as termEmbedText and written as an int8 EW record in the
  same batched, write-actor-closure shape (R3882-R3886).
- NewTokenizer() (*Tokenizer, error): load model, create minimal
  context (WithContext(64), no WithEmbeddings) for tokenization only.
  Returns a Tokenizer that wraps the context. Caller must Close().
  Uses modelPath from config. (R1529, R1530)
- BatchEmbedChunksFor(paths): the same pipeline limited to paths, for files
  stored since the last pass, instead of every indexed file (R3580).
- BatchEmbed and the chunk pipeline check DB.Closing() (stopForClose)
  between tag batches, between files and between chunk batches, and stop there, so a close need not wait out a pass
  (R3872). Seq: seq-db-close.md#4
- BatchEmbedChunks(): scan files in priority order, read each file's
  F-record chunk list, check EC[chunkID] for each entry, queue missing
  chunkIDs for embedding via tier buckets. Cross-pass dedup: chunkID
  EC existence check (R1846, R1847). In-batch dedup: local seen set
  skips chunkIDs already queued from another file reference (R1862,
  R1863). After all tiers flush, recompute EF centroid per file from
  its chunk list's EC records (R1848). Logs embedded, skipped,
  deduped, and tag-only counts (R1864). embedPriority classes each file:
  tag-bearing 0, a conversation log 2, anything else 1, where a conversation
  log is a `.jsonl` file whose indexed strategy (`DB.FileStrategy`) is
  `chat-jsonl`, the same test recall uses (R1611, R3577). Priority sort, tier bucket dispatch, EC
  writes by chunkID, EF centroids written once after all tiers flush
  (R1830). Strips ark tags (`stripArkTags`) from each chunk's content
  before embedding so the EC (meaning axis) is tag-free; an all-`@tag:`
  chunk strips to empty and is skipped — the trigram index and retrieval
  keep the original content (R2913). A chunk that cannot produce a vector
  (too large for every tier, or stripped to empty) gets a nil sentinel EC
  record so the Pass 1 check treats it as handled and it is not re-queued
  every reconcile (R3004). A missing chunk (design.md "Stale Chunks") is
  skipped and counted with no EC record at all, so it is re-queued until
  its file is re-chunked (R3575). Strips every text strategy including
  pdf (a pdf chunk's content is extracted text). Logs the path and id of
  any chunk containing a NUL byte so a malformed source file names itself
  (R2992) — the replacement itself happens at the tokenize chokepoint.
  The GPU embed (embedWithCtx per tier batch) runs off the write slot; each
  batch's EC writes (WriteChunkEmbeddingBatch + nil sentinels) go through
  enqueueStoreWrite, and every file's EF centroid recompute is enqueued
  after that file's EC writes so it reads them committed (R3415). Runs in
  the off-slot embed goroutine launched post-reconcile after BatchEmbed
  (R3414). (R1609-R1617, R1846-R1848, R1862-R1864, R3414, R3415)
- tokenize chokepoint: every embedding path (single embed, batch embed,
  token count) tokenizes through one ark-local helper that replaces NUL
  bytes (`\x00`) with spaces before calling yzma's Tokenize — a NUL ends
  the C string early and aborts the process, and yzma swallows the error;
  a space (not deletion) keeps adjacent tokens from fusing. The single
  chokepoint means no caller can pass a NUL through (R2991).
- SearchChunks(queryVec []float32, k int) ([]ChunkScore, error):
  thin wrapper over SearchChunksMulti with a single AboutTopK
  request. (R1915, R1922, R1931)
- SearchChunksMulti(reqs []AboutRequest) ([]AboutResult, error):
  one EC cursor walk, one txn. For each chunk, cosine vs every
  req.QueryVec; push onto that request's min-heap of size K. After
  the walk, every surviving chunk's FileID is resolved via
  fts.ReadCRecord inside one shared txn. Result slice is
  index-parallel to reqs. Skips EC records whose dimension does
  not match the query. A request's optional `Admit(txn, chunkID)`
  gates each chunk before it is scored, read through the walk's own
  txn (a second read txn mid-walk can deadlock against a remap), so
  the heap fills from admitted chunks only. (R1928, R1929, R1930, R3570)
  The walk is Store.ViewChunkEmbeddingBatches: per batch, the walking
  goroutine runs every request's Admit (txn reads stay on it), then
  splits the batch among scanWorkers() workers, each scoring its
  sub-range into its own per-request heaps, and waits for them before
  the next batch, so mmap bytes are never used after the txn. The
  workers' heaps merge into each request's top K afterwards; exact
  ties at the K-th score keep an unspecified member (R3758, R3759, R3760).
- SuggestTagNames(chunkID, k) ([]TagSuggestion, error):
  one View txn. Read EC[chunkID]; if absent or model not
  available, return (nil, nil). Walk the ED prefix once;
  cosine-similarity each ED vector vs the chunk vector,
  skipping dimension mismatches. Aggregate per tag with **max**
  — the tag's score is the best score across its definition
  files; all contributing files retained as MotivatingFiles
  ranked descending. Resolve fileid → path once via
  fts.FileIDPaths(); a fileid with no path entry leaves Path
  empty. Sort tags by aggregate score, return top k. Read-only;
  no model invocation. (R2164-R2173)
- ChunksForTag(tag, k) ([]ChunkSuggestion, error):
  the dual of SuggestTagNames — tag → chunk candidates. Walk
  ED collecting every record whose tag matches; one EC walk;
  per chunk, max cosine across the tag's ED records; min-heap
  of size k tracks survivors with their per-def scores
  (memory O(k × |defs|)). Skip EC dim mismatches. After the
  walk, resolve each survivor's primary FileID via
  fts.ReadCRecord in one shared txn (drop chunks with no
  CRecord or empty FileIDs). Resolve all referenced fileids
  via one fts.FileIDPaths(). Sort MotivatingDefs per chunk
  desc, sort chunks by aggregate score desc. Read-only.
  (R2194, R2196-R2202, R2205-R2215)
- ChunksForTagDef(tag, fileid, k) ([]ChunkSuggestion, error):
  restricts scoring to the single ED[tag, fileid] record —
  useful when reconciling divergent definitions. ReadTagDef
  Embedding; missing → (nil, nil). Same EC walk and
  resolution as ChunksForTag, single query vector. Each
  result chunk's MotivatingDefs has length 1, the requested
  (fileid, path, score). Read-only. (R2195, R2198-R2208,
  R2210-R2215)
- SweepHotCorrelations() (*SweepResult, error): incremental
  corpus-wide sweep producing the HC top-K cache per tag.
  Reads I:hcsweep, walks SED and SEC for changed records,
  runs phase-3 tag rebuilds (full EC walk per affected tag,
  ReplaceHotCorrelations per tag) and phase-4 chunk-displace
  passes (per-tag delete+write for each new chunk that
  exceeds a tag's current min). Per-tag write transactions
  for crash safety. Bookmark advances only on full success.
  Surfaces progress through tmp://sweep/hot-correlations.md
  with 250 ms throttle; terminal transitions flush
  immediately. (R2216, R2217, R2230, R2232-R2244)
- SweepHotCorrelationsAsync(): fire-and-forget variant of
  `SweepHotCorrelations`. Enqueues the same closure through
  `DB.enqueueWrite` and returns immediately; the result reaches
  callers through the `tmp://sweep/hot-correlations.md`
  progress doc. The inner `*HCSweepResult` from the run is
  logged on error and otherwise discarded. Used by the
  curation workshop's sweep-button retrofit (`mcp.sweepHot
  CorrelationsAsync`). Multiple invocations queue serially
  through the write actor. (R2409)
- TopKChunksForTag(tag, k) ([]ChunkSuggestion, error): read
  HC top-K from the cache. Performs alibi-stamp filtering
  per entry — drops if EC missing, EC current serial >
  HC stamp, or any tag-def's current serial > HC stamp.
  Result may be shorter than k. Returns (nil, nil) for
  empty HC, k <= 0, or embedding unavailable. (R2218,
  R2219, R2220, R2249-R2252)
- RelatedTags(tag, k) ([]TagSimilarity, error): live ED↔ED
  scan, max-pair aggregation per other tag. Returns top-k
  nearest tags with their best def-pair. (R2221, R2224)
- TagPairConflict(tagA, tagB) (TagSimilarity, error): live
  max-pair cosine across every (def_a, def_b). (R2222,
  R2224)
- TagDrift(tag) ([]DriftPair, error): live within-tag
  pairwise cosines, sorted descending. (R2223, R2225)
- SetCtxSize(n int): set embedding context window (bench only). (R1587)
- SetParallel(n int): set parallel sequences (bench only). (R1587)
- loadModel(): load GGUF model from modelPath, create default context
  and all tier contexts. Start TTL timer. (R1593, R1594, R1595)
- unloadModel(): close all tier contexts, default context, and model.
  Called on TTL expiry. (R1596)
- EmbeddingAvailable() bool: whether the [embedding] model is configured and
  the GGUF file exists

### Find Connections (Sidecar Pattern, 1G)
- FindConnections(chunkIDs []uint64, opts FindConnectionsOpts) (string, error):
  orchestrator entry point. Allocates a request ID, creates the
  tmp:// doc through the write actor with pending header tags,
  enqueues the request, schedules a deadline timer, returns the
  request ID immediately. Non-blocking on the sidecar. (R2319,
  R2326, R2327, R2331)
- ConnectionsAvailable() bool: reports true when `ark connections
  --wait` has been observed within `connectionsAvailWindow`.
  (R2320)
- QueueConnectionsRequest(req ConnectionsRequest): append to
  pendingConnections, signal connectionsWaiters. (R2321)
- DrainPendingConnections() []ConnectionsRequest: atomically drain
  the queue. Updates `connectionsLastWait` as a side effect (the
  drain itself is evidence of an active `--wait` consumer). (R2321)
- WaitForConnectionsRequest(timeout time.Duration) bool: block
  until requests are available; updates connectionsLastWait on
  entry. (R2321)
- finalizeConnectionsDoc(id, mutate func(*ConnectionsRecord), body...):
  the single door for all three terminal transitions. Stops the timeout
  timer and elapsed-ticker eagerly, then — INSIDE one write-actor closure —
  checks/sets Done, applies mutate (the transition's own fields), renders,
  and writes. Because the write actor serializes closures (R1067), the
  check-and-set of Done is atomic (first terminal write wins, later ones
  discard) and Done is observable only once the write is in flight (so a
  poller that sees Done can't tear the fts down before WaitWritesIdle drains
  the write — the observe-before-durable race). (R3164)
- SetConnectionsResult(id string, result *ConnectionsResult) error:
  validate non-empty Evidence on every theme and shared-tag entry;
  on protocol violation route to SetConnectionsError. On success,
  delegates to finalizeConnectionsDoc with the completed-status mutation
  and the rendered body (@connections-status: completed +
  @connections-completed:<RFC3339> + @connections-progress: done).
  Late call after terminal state: log and return nil. (R2317, R2329, R2330, R2333, R3164)
- SetConnectionsError(id string, message string): delegates to
  finalizeConnectionsDoc with the errored-status mutation
  (@connections-status: errored + @connections-error:<message> +
  @connections-completed + done). Idempotent on terminal state. (R2318,
  R2329, R2333, R3164)
- TickConnectionsElapsed(id string): the orchestrator's elapsed-
  tick goroutine. Every ~5 s, UpdateTmpFile with new
  @connections-elapsed value (and @connections-progress when
  caller advances it). Throttle policy: 5 s minimum between
  non-terminal updates; centralized publish dedups unchanged
  tag values. (R2328)
- BuildFetchPayload(id string) ([]ChunkFetchEntry, error): for a
  pending/working request, walk chunkIDs, resolve each chunk's
  primary FileID + path via fts.ReadCRecord, read the chunk
  content (DB.AllChunks or chunk-store accessor), return
  []{chunkID, fileID, path, content}. Reports unknown chunk IDs
  in the error chain; the caller (CLI `--fetch`) surfaces them
  as exit non-zero. (R2316, R2324)
- CleanConnectionsResults(): cap the connectionsResults map by
  age; long-completed entries fall off. Mirrors CleanResults.
  (R2321)

### Find Connections — Substrate (2A, no agent)
- FindConnections(inputs []ConnectionsInput, opts FindConnectionsOpts) (string, error):
  unified entry for both normal and turbo modes (R2567). Normalizes
  inputs (chunkID, path:range, text), validates at enqueue
  (R2569–R2573), allocates a request ID, writes the pending
  tmp:// doc with `@purpose: curate` and `@connections-mode:
  normal|turbo` headers (R2590, R2591), then dispatches: turbo
  → queue for sidecar (existing 1G path); normal → launch
  substrate goroutine. Returns request ID immediately.
- normalizeInputs(rawInputs []ConnectionsInput) ([]ConnectionsInput, error):
  expand each entry to its canonical form. ChunkID entries pass
  through after `ReadCRecord` (R2569). PathRange entries resolve
  the path, intersect chunks with the line range, expand into
  one ConnectionsInput per overlapping chunk (R2570, R2571).
  Text entries pass through (R2572). Empty input list →
  `chunkIDs/text/range empty` (R2573).
- runSubstrate(rec *ConnectionsRecord): in-process worker for
  normal mode. Opens one View txn (R2579), runs per-input
  passes, merges across substrates (R2580) then across inputs
  (R2581), sorts top-K (R2585), renders body, calls
  SetConnectionsResult to flip to completed.
- substrateForInput(input ConnectionsInput, txn *bbolt.Tx) PerInputResult:
  runs the four substrate passes for one normalized input
  (R2575–R2578). Returns per-tag scores keyed by substrate,
  with supporting-chunk and motivating-file evidence.
- mergePerInput(per []PerInputResult, k int) []TagNameCandidate:
  aggregate across inputs (R2581), preserve per-substrate
  per-input detail (R2582), cap supporting chunks at 10 per
  tag (R2583), sort by aggregate score desc, return top k
  (R2585).
- ListConnections() []*ConnectionsRecord: snapshot copy of
  in-flight records (those still in `connectionsResults`),
  for `ark connections list` (R2609).
- (existing) `SetConnectionsResult` is reused by the substrate
  worker. The turbo-only `validateEvidence` check is bypassed
  when the result was built in-process (substrate guarantees
  non-empty supporting chunks by construction).
- (existing) ConnectionsAvailable() — used by `FindConnections`
  only when `opts.Mode == "turbo"` (R2603); normal mode does
  not check.

### HTTP Handlers
- HandleRelated: POST /search/related — `{query, k}` (k defaults to 20) →
  RelatedTagValues entries; 503 when no model is configured (R3893, R3897)
- relatedFilesOp: POST /search/related/files — for each `{tag, value}`, the
  grouped search for chunks carrying that tag with a value containing it.
  The off-actor operation object: its init binds one private fts.Copy() read
  view for the whole loop (R3894, R3165)
- HandleConnectionsWait: GET /connections/wait — lotto tube for find-connections sidecar (R2315, R2321)
- HandleConnectionsFetch: GET /connections/fetch?id=... — returns BuildFetchPayload JSON (R2316)
- HandleConnectionsResult: POST /connections/result — SetConnectionsResult with stdin JSON body (R2317)
- HandleConnectionsError: POST /connections/error — SetConnectionsError (R2318)
- HandleConnectionsFind: POST /connections/find — accepts {inputs, opts}, invokes Librarian.FindConnections, returns {requestID, path} (R2567, R2604)
- HandleConnectionsList: GET /connections/list — JSON array of in-flight records, used by `ark connections list` (R2609)
- HandleRecall: POST /recall — parses {inputs, opts}, invokes Librarian.Recall, returns RecallResult JSON (R2629)

### Recall (Phase 2B)
- recallOp: the operation object (Monadic Wrapper) for one Recall computation, mirroring substrateOp. `newRecallOp` binds a DB read view to a private `fts.Copy()` (`l.db.withFTS`) as its sole fts door, so the pass's Go-side cache reads — `normalizeInputs`' `FileIDPaths`, the `FileInfoByID` behind `ChunkInfo`/`FileStrategy`/`resolveSearchEntryChunkID`, `SearchFuzzy`'s path resolution, and the `NewChunkCache` content reads (including the `chatFunnel` sub-chunk pass, an `op` method) — never race the write actor's `InvalidateCaches`. Embedding, the bbolt-only vector search (`SearchChunks`), and store (V/D/EC) reads stay on the live Librarian. `normalizeInputs` is a db-taking helper shared with `FindConnections`, which normalizes its enqueue-time inputs on a one-shot copy. (R995, R3163)
- Recall(inputs []ConnectionsInput, opts RecallOpts) (*RecallResult, error): retrieves top-K chunks ranked by similarity (R2617). Normalizes inputs (R2618), runs Vector-EC and Trigram-EC (R2620) — Vector-EC via `(cos+1)/2` (R2586), Trigram-EC via Jaccard over trigram sets with a query-coverage floor (R2643, R2644) — merges via max across substrates and inputs (R2622), excludes self-chunks for any input that normalizes to a chunkID (R2623), resolves metadata and tags (R2624), reads content from cache if configured (R2625; a candidate whose content is requested but unavailable is dropped, R3573), sorts descending and returns top-K (R2626). Handles missing model gracefully by skipping Vector-EC and setting a warning (R2634). Rejects empty inputs (R2639) and unknown chunks (R2640). Clamps K option (R2641). Constructor `NewLibrarian` never looks for a Claude Code CLI; Recall needs only the embedding model (R3899). **Substrate v3 supersedes the scoring/ranking tail:** the 2-component max-merge → single-pool top-K (R2620/R2622/R2626) is replaced by the 4-component score (R2906) + tag axis (R2905) + 2×2 allocation (R2907/R2908) + chat funnel (R2910); the cross-input per-component max and a final K cap survive. See the "Recall — substrate v3" section below.
- Recall with `opts.Propose=true` runs the **compute-for-display** derivation pass on the substrate's full scored chunk set — internally retaining tagless chunks for derivation (forcing `KeepTagless=true` for the derivation chunk set, R2668) while still applying the caller's effective `KeepTagless` to the surfaced result. **Compute-only (R3079):** the pass computes candidates and returns them transiently for this call; it authors no `@ext-candidate`, writes no RC/RF records, and runs no synchronous materialization. The **calling agent** is the sole author of durable candidates, via `ark ext candidate` (R3081); the pass surfaces proposals for it to author. The caller's surfacing is unaffected — `--propose` does not change which chunks appear in the result stencil.
- Recall folds in the live-conversation chunk set (R3082): an optional `RecallOpts` field carrying the source-seed chunk + recent-N turn chunk IDs (watcher-populated; empty for the bloodhound seed) is added to the compute set with A66 self-exclusion **bypassed** and `tag-only` set (R2869), so these chunks earn computed proposals (surfaced for the calling agent to author) yet are never surfaced back to the reader (R2872).
- runDerivationPass(scoresMap) (map[uint64]*chunkWork, error): the compute-only proposal pass. For each scored chunk, `selectCandidates` cosine-compares EC against ED (+EV, R2911), takes top-N (`derivationK` default 10) (R2670), applies the `min_propose_similarity` floor (R2742), filters already-attached (F-record probe) (R2671), filters ext-routed tagnames (bare-name via ExtMap) (R2672), and filters net-rejected `(chunk, tag)` via `ExtMap.rejectByChunk` (R3070). Returns the surviving candidates per chunk (similarity desc) **transiently** — no `@ext-candidate` authoring, no RC/RF write, no `syncOnePath` materialization (R3079, superseding the R3068 inversion and the R3076 sync-materialize). RF freshness is retired with the durable RC cache (R2669/R3072 retired): the pass always computes for the chunks it is asked about, so a repeat `--propose` recomputes rather than skipping.
- enrichProposedTags(chunks []RecalledChunk, computed map[uint64]*chunkWork): for each surfaced chunk, populate `RecalledChunk.ProposedTags`/`ProposedTagScores` from this call's transient `computed` proposals (similarity desc, as `selectCandidates` already ordered them) — **not** from `Store.DerivedProposals`/`candidateSourcesByChunk`, which are retained as the forge-facing reader (R3067, #37). R3080 supersedes R3067's recall-path read. The stencil renderer omits the line when `ProposedTags` is empty (R2684, R2685, R2686).
- Admission-time **path-scope** filter (R3185, R3186, R3192): when
  `RecallOpts.FilterFiles` / `.ExcludeFiles` are set, a `recallScope`
  resolved once up front holds the fileIDs whose canonical path passes
  the globs — built by walking `op.db.fts.FileIDPaths()` (the Go-side
  cache the operation object already binds) and testing each path with
  the shared `Matcher` (crc-Matcher.md, R3195) in its rootless form, so
  the scope means exactly what `ark search -files` means (R3192) — the
  hunt's globs arrive already anchored, so they carry the absolute form. Candidates are then gated at the
  substrate's per-chunk admission point: resolve chunkID → fileID and
  reject anything outside the set, memoizing the verdict per chunkID so
  a chunk hit by several substrate legs pays one lookup. Filtering
  **here** rather than on the ranked result is the whole point — K is
  applied after admission, so a post-filter would let a scoped hunt
  whose global top-K fell outside the scope return nothing while looking
  identical to a hunt that genuinely found nothing (R3186).
  Injected conversation chunks (`opts.ConversationChunks`, R3082) bypass
  the scope: they are the caller's own context, not search hits (R3187).
  **Each leg honors the scope before its own cut (R3570)**, since every
  leg caps its candidates at 50 before admission and a corpus-wide cap
  would rebuild the post-filter one level down: the meaning leg passes
  `AboutRequest.Admit` (the same verdict via `admitsIn`, reading through
  the walk's txn); the trigram leg passes `microfts2.WithOnly` over the
  scope's resolved file set (`recallScope.only`, the same set admission
  uses, so the globs are read once); the tag axis counts a value toward
  its 50 only when one of its chunks is admitted. The trigram leg is
  correct only as far as microfts2 applies `WithOnly` before its own
  top-k (O228).
  When positive globs were supplied and the resolved set is **empty**,
  `RecallResult.ScopeEmpty` reports it so the caller can distinguish a
  wrong glob from an empty corpus (R3188) — the substrate states the
  fact and leaves the phrasing to the caller.
  The fence rides the same path (R3591): `config.SystemExcludes()` is
  appended to the scope's exclusions, so an exclusion beats any positive
  match and no hunt scope lifts it (R3593). An otherwise unscoped recall
  gets a **fence-only** scope: a `denied` file set (the fenced files, usually
  one) instead of an allow set over every file, admission rejects denied
  files, and the leg that takes `WithOnly(scope.only)` takes
  `WithExcept(scope.denied)` instead. `search_exclude` is never consulted
  (R3592).
- Admission-time tag filter: the substrate's scoring map only
  admits candidate chunks that carry V records, unless
  `opts.KeepTagless` is true. `-all` is the CLI surface; the
  Lua bridge is `keepTagless`. The filter runs during admission
  so the substrate's top-K contract honors only tagged
  candidates by default. The tag lookup performed for the filter
  is cached on the per-chunk accumulator and reused during the
  result-enrichment phase. (R2647)
- Recall consults `opts.Discussed` (carries the exclusion-set
  union from `--session SID` and `--discussed @t...`) before the
  requireTags / KeepTagless decision (R2658). For each candidate
  chunk, strip any `(tag, value)` pair that matches the exclusion
  set, then drop the chunk only if its tag list becomes empty —
  permissive filter (R2656). Membership uses the matching rule:
  bare-name entries match any value, exact-pair entries match
  only the exact pair (R2657). When the caller passed `--session
  SID`, the substrate loads the session's unexpired RD records
  via `Store.ListDiscussed` before scoring and unions them into
  the exclusion set; explicit `--discussed` entries contribute
  alongside (R2655, R2659). `RecallOpts.Discussed
  []Discussed{Tag, Value}` is the wire shape; empty slice
  disables the filter (R2660). The substrate itself never writes
  RD records — the recall agent's `ark discussed add` is the
  only writer (R2662).

### Recall — substrate v3 (tag axis, 2×2 allocation, chat funnel)
The substrate gains a tag axis and a 2×2 allocation; it scores over
**tag-free** EC (stripped at embed) and **full-text** trigram (tags kept,
R2913) and ranks within a guaranteed budget per axis rather than one
global top-K.
- **Tag axis (retrieval, value→chunk, R2905):** score each tag-value
  against the input — vector cosine over EV records (the same EV scan
  `EmbedSimilarTagValues` walks) plus trigram-Jaccard computed on the fly
  from the short value string — take the top values and gather the chunks
  carrying them via V records (`ScanVRecordTvids` / the tvid→chunk
  edges), each chunk carrying the value's score as its tag-axis
  component. A chunk surfaces because its *tag* matches the input even
  when its prose does not. ~1162 short values → brute-force scan; no
  stored TV record.
- **Four-component score (R2906):** each candidate carries
  `<text-trigram, text-vector, tag-trigram, tag-vector>` — the text pair
  from the content substrates, the tag pair from the tag axis.
- **2×2 allocation (R2907):** allocate results across (main-corpus,
  conversation) × (meaning, tags), N per cell (default 3, `[recall]`
  config R2912). Within a cell: rank by that axis's score (`meaning` =
  max(text-tri, text-vec); `tags` = max(tag-tri, tag-vec)), cap ≤2 chunks
  per file, sort `<final score, size>` with the size tiebreak **larger
  when the winning substrate was vector, smaller when trigram** (vector
  size-robust; Jaccard size-sensitive). Per-axis budget means content and
  tags never compete in one score — the cross-axis merge dissolves.
- **Dedup + backfill (R2908):** a chunk matching in both a meaning and a
  tags cell keeps its higher-scoring cell; the other backfills. An
  underfilling cell (the sparse conversation×tags) redistributes across
  the four cells to the per-call target.
- **chat funnel (R2910):** the conversation pool re-chunks matched JSONL
  turns with the markdown chunker and ranks **sub-chunks** —
  trigram-filter → sub-chunk → trigram-sort → embed only survivors →
  vector-check against the input → sort `<final score, size>`. Surfaces
  the sub-chunk's `path:range`, not the whole turn. The pre-embed
  survivor count is a `[recall]` knob (R2912), logged.
- **Per-cell logging (R2909):** each surfaced result's originating cell +
  per-component scores ride the per-result recall records — the CLI
  stencil (`@chunk-cell` + the `@chunk-evidence-*` lines, RenderRecallChunks)
  and the watcher's curation-doc candidate block (`- cell:` / `- evidence:`,
  RecallCurationBuilder.Candidate). These durable per-fire docs are the
  tuning log; the aggregate `recall.jsonl` monitor stays per-fire and is
  unchanged.
- **Propose EV leg (R2911):** `selectCandidates` scores chunk-EC against
  tag-**EV** (existing values) in addition to tag-**ED** (definitions) —
  a chunk earns a tag for resembling an existing *value*, not only the
  *definition*. Same `min_propose_similarity` floor; extends the O(N·M)
  ED scan (O115) by the value set.

## Collaborators
- Server: owns the Librarian, routes HTTP, status flags
- Store: V record queries, T/EV/EC/EF/HC record reads and writes,
  tag-value-id allocation, ScanVRecordTvids for reverse lookup,
  S-substrate stamping/freshness queries
- DB: AllChunks for chunk content retrieval, enqueueWrite for actor
  writes, AddTmpFile/UpdateTmpFile for the sweep progress doc
- Searcher: grouped results for the related-tags files endpoint
- embed engine (embed.go): yzma `pkg/llama` model loading, context creation,
  and embedding computation via runtime `dlopen` — pure-Go, no CGO (R2961, R2962, R2963)
- LlamaLibs (llamalibs.go): provisions the llama.cpp shared libs the engine
  dlopens; `requireLlamaLibs` gates model load when libs are absent (R2970)
- Config: `[embedding]` model path, tiers, lib_dir, search_exclude patterns (R2964, R2965)

## Sequences
- seq-related-tags.md
- seq-tag-embed.md
- seq-chunk-embed.md
- seq-tag-embed.md
- seq-find-connections.md
- seq-find-connections-substrate.md
- seq-discussed.md
- seq-derived-tags.md

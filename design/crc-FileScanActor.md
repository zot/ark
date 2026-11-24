# FileScanActor
**Requirements:** R3419-3433, R3438, R3599, R3600, R3612, R4020, R4022-4024, R4026, R4030, R4048

The per-file scan machinery that moves index compute (chunk + trigram + token)
off the write slot. A registry of in-flight scans lives on the DB actor; each
changed file's expensive compute runs in a plain off-slot goroutine, and only
the short store step holds the write slot. Realized across `db.go` (registry +
orchestration on the actor) and `indexer.go` (the prepare/store split).

## Knows
- fileScans: map[string]*fileScan — the registry, keyed by path. DB-actor state,
  no mutex. (R3420)
- scanSem: chan struct{} — the per-file dispatch semaphore, cap `runtime.NumCPU()`.
  The DB actor spawns a goroutine per changed file, but each acquires scanSem
  before the heavy prepareScan, so a burst of thousands of stale files never runs
  more than NumCPU preparations at once. Enforces R519's worker-count bound under
  the per-file model without the actor ever blocking. (R3438)
- scanSeq: uint64 — process-global monotonic changeNum counter. Never reset per
  entry, so a stale compute from a retired-and-recreated entry cannot collide
  with a fresh one. (R3421)
- fileScan.changeNum: the stamp for the path's currently-authoritative scan. (R3421)
- fileScan.add (*addWait): what an `ark add` waits on for this path — its
  outcome channels, the add's scanOpts, and whether its one carried retry has
  been used. Each channel receives the outcome of the scan that retires the
  entry (whichever scan of the path that is: nil, or its read/chunk/store error)
  and is then closed, so the add learns how the path's latest scan ended.
  DB-actor state. (R4022, R4024)
- scanOpts: how a scan was asked for — force (R3568), and for an add, the
  strategy to use and addOnly. (R4023)
- addHook (test seam, nil in production): called off the actor before an add's
  directory walk and before each add scan's compute, so a test can hold the add
  open and show the actor still answers. (R4020)
- fileScan.reuse: map[[32]byte]*microfts2.PreparedChunk — the per-path chunk-hash
  → grams reuse map, keyed on microfts2's authoritative `SplitChunk.Hash`. Lives
  in the registry entry, survives across superseded scans of the path, DB-actor
  state (no mutex). Needs no runtime invalidation — the trigram config is fixed
  at microfts2 Create for the process lifetime. (R3429, R3432)
- scanPrep (on Indexer): the off-slot result — op kind (add/reindex/append/remove),
  the microfts2 `*PreparedFile` / `*PreparedAppend` handle, and ark's own
  content bytes + fullHash + fileSize for the length+hash escape. (R3426)

## Does
- startFileScan (on the DB actor): stamp the path's registry entry with the next
  scanSeq, then either handle a config file synchronously (scanConfigOnActor) or
  launch the off-slot content scan. The content-file dispatch goes through
  `runScanBounded`, which acquires `scanSem` before running `prepareFileScan` and
  hands it the slot's release: the spawn never blocks the actor, but the compute
  is bounded to NumCPU, and the slot is held until the scan's store finishes
  (R3612). Only the stamp and the registry touches the goroutine posts back run on
  the actor — the per-file os.Stat + CheckFile + classification moved off-slot.
  (R3421, R3433, R3438)
- runScanBounded (off the actor): acquire scanSem, run the prepare closure with a
  once-only release it must call when the scan is over (R3612): prepareFileScan
  releases on its early-retire paths, finishFileScan on a superseded drop, and
  the store closure in a defer, so a store that fails or panics still frees the
  slot. Extracted so the bound is testable without a live prepareFileScan — a
  fake closure tracking peak concurrency proves at most cap(scanSem) run at
  once. (R3438)
- scanConfigOnActor (on the DB actor): a config file (ark.toml) keeps its full
  on-actor path — os.Stat, CheckFile, deleted/dir/outside-source classification,
  and add/refresh/remove — because a dependent content write must see the chunker
  registered first (R1052). (R1052, R3433)
- startWaitedScan(idx, path, opts) (on the DB actor): startFileScanOpts with
  opts marked waited, then fileScanDone(path) for the caller to wait on, and the
  opts kept on the entry's addWait so a carried retry scans the same way. A
  waited scan is the only kind `addHook`'s scan stage reports. An `ark.toml`
  still goes through scanConfigOnActor. (R4022, R4048, R4030)
- startAddScan(idx, path, strategy) (on the DB actor): startWaitedScan with the
  add's strategy and addOnly. (R4020, R4022, R4023)
- fileScanDone(path) (on the DB actor): a channel that receives path's outcome
  when its registry entry retires; already closed (reading nil) when there is no
  entry (a config file's synchronous scan retires before it returns). (R4022)
- retireFileScanWith(path, my, outcome) (on the DB actor): retireFileScanIfCurrent
  with the scan's outcome, handed to the entry's add waiters as it deletes the
  entry; retireFileScanIfCurrent is retireFileScanWith(…, nil). A prepare error
  other than supersession or a vanished file is an outcome; so is a store
  error. No chunks is delivered as `ErrNoChunks`, which a scan records as
  `unindexable` and an add does not count as a failure. (R4024, R4026)
- On a failed store with add waiters not yet carried, finishFileScan takes the
  addWait off the entry before retiring it and reEmitFileChange re-dispatches
  the retry with the add's strategy and addOnly, re-attaching the addWait to the
  new entry, so the add reports the retry's outcome. A second failure is
  delivered: the carry is bounded to one. (R4024)
- fileScan.retried: set on the entry reEmitFileChange starts after a failed
  store, reset by every stamp; storeResultAction(err, retried) re-emits only when
  it is false, so a failed path is re-scanned once and a failure of that retry is
  final until the next real change. Before 2026-11-24 nothing bounded it: a
  store that kept failing was re-emitted about 11,000 times a second. (R3425)
- prepareFileScan (off-slot goroutine, no write txn): classify a content file off
  the actor — os.Stat, CheckFile on the private fts copy, and the
  deleted/dir/outside-source decision against the captured Config snapshot (an
  add scan skips the source check and uses its given strategy, and retires an
  already-indexed file untouched, R4023) — then
  run the compute (prepareScan) and post the registry touches (delete enqueue,
  retire, or finishFileScan's store) back on the actor. (R3419, R3426, R3433)
- prepareScan (off-slot goroutine, no write txn): read the file, compute
  fullHash/fileSize, detect append-vs-full. For a full add/reindex it runs the
  per-chunk compute — `SplitFile` once, then `buildEntries` (reuse map + chunk
  preemption), then `AssembleFile`; an append keeps the single `PrepareAppend`.
  Enqueues the store closure back through the write actor. (R3419, R3426, R3428)
  A file CheckFile reported stale whose bytes match its F record is stale only
  by chunker version, so the scan runs forced: no append, no store-time
  unchanged escape (R3600).
- buildEntries (pure, off-slot): the per-chunk loop over split chunks. For each,
  consult the reuse gate (preempt on supersession, reuse grams on a hash hit),
  else `PrepareChunk` and cache. Returns ordered `[]PreparedEntry` for
  `AssembleFile`, or `errScanSuperseded` when a newer scan won. (R3428, R3429, R3430)
- reuseLookup / reuseKeep (on the DB actor): consult and update a path's reuse
  map. reuseLookup reports supersession (changeNum bumped past this stamp) and
  returns cached grams or nil; reuseKeep deposits freshly computed grams — even
  for a superseded scan, so the newer scan reuses them. (R3429, R3430, R3431)
- finishFileScan (on the DB actor): changeNum redo-escape — drop a superseded
  scan; else enqueueWrite the store closure. (R3422)
- storeScan (write goroutine): the length+hash content-staleness escape (full
  only; appends exempt), then `StorePrepared` / `ReindexPrepared` /
  `AppendPrepared` + all post-store bookkeeping; orphan cleanup via
  `WithRemovedChunkCallback`. Posts retire (and, on failure, one bounded
  re-emit) back to the actor. (R3423, R3425, R3426) A store refused with
  `ErrChunkerVersionStale` re-emits a *forced* scan, which never appends, so
  the retry cannot meet the same refusal (R3599).
- retireFileScanIfCurrent (on the DB actor): remove the entry only if its
  changeNum still matches — closes the retire-vs-new-event race. (R3424)

## Collaborators
- Indexer: owns prepareScan/storeScan and the post-store bookkeeping.
- DB (write actor): owns the registry, enqueueWrite, and the monotonic counter.
- microfts2.DB: SplitFile + PrepareChunk + AssembleFile (per-chunk full compute),
  PrepareAppend (append compute), StorePrepared/ReindexPrepared/AppendPrepared
  (store), the ErrAppendTailMoved guard. (R3427, R3428)
- scanGate: the per-chunk reuse+preemption seam buildEntries calls; realized by a
  DB-actor-backed gate (reuseLookup/reuseKeep) in production, a fake in tests. (R3429, R3430)

## Sequences
- seq-file-scan-actor.md

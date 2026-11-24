# Sequence: Add Files
**Requirements:** R4020-4031

Covers `ark add <file-or-dir>` and `ark scan`. When given a directory,
walks per config and classifies files before indexing.

The two flows below are `DB.Add`, the path with no server (the CLI's local
fallback, and the tests). With a server, `POST /add` runs `DB.AddScan` (the
last diagram): the walk and every file's chunking run off the DB actor.

## Participants
- CLI
- DB
- Config
- Scanner
- Matcher
- Store
- Indexer
- microfts2
- Librarian (EC chunk embeddings)

## Flow: ark add <directory> (no server)

```
CLI ──> DB.Add(path)
         │
         ├──> Config.EffectivePatterns(source)
         │     └── returns includes, excludes for this source dir
         │
         ├──> Scanner.Scan(config)
         │     │
         │     ├── walk directory tree
         │     │    for each file:
         │     │    ├──> Matcher.Classify(includes, excludes, path)
         │     │    │     ├── included? ──> check if already indexed
         │     │    │     │                  microfts2.CheckFile(path)
         │     │    │     │                  if fresh → skip
         │     │    │     │                  if not indexed → newFiles list
         │     │    │     ├── excluded? ──> skip (if dir, don't descend)
         │     │    │     └── unresolved? ──> newUnresolved list
         │     │    └── (repeat for all files)
         │     │
         │     └── return ScanResults{newFiles, newUnresolved}
         │
         ├──> Store.AddUnresolved(path, dir)  [for each new unresolved]
         ├──> Store.CleanUnresolved()         [remove gone-from-disk entries]
         │
         └──> for each newFile:
               Indexer.AddFile(path, strategy)
               │
               ├──> microfts2.AddFile(path, strategy)
               │     └── returns fileid, (chunk offsets in FileInfo)
               │
               ├──> read chunk text from file using offsets
               │
               ├──> Librarian.BatchEmbedChunks → EC records, keyed by
               │     chunkid (R1913); embedding rides the chunkid-aware
               │     indexed callback, not this text read
               │
               ├──> Indexer.ExtractTags(content)
               │     └── regex scan for @[a-zA-Z][\w-]*:
               │         returns map[string]uint32 {tagname: count}
               │
               └──> Store.UpdateTags(fileid, tags)
                     ├── delete old F records for fileid
                     ├── write new F records
                     └── recompute T totals for affected tagnames
```

## Flow: ark add <file> (no server)

```
CLI ──> DB.Add(path, strategy)
         │
         ├──> if strategy == "":  [R2954, R2955]
         │     findSourceForPath(path)
         │     ├── in a source ──> Config.StrategyForFile(rel, src.Strategies)
         │     │                    (per-source over global, default "lines";
         │     │                     longest match via Matcher, source-scoped
         │     │                     context — R3202, R3198)
         │     └── outside all sources ──> return ErrFileOutsideSource
         │                                  (handleAdd → HTTP 400)
         │
         └──> Indexer.AddFile(path, strategy)
               │
               ├──> microfts2.AddFile(path, strategy)
               │     └── returns fileid
               │
               ├──> read chunk text from file using offsets
               │
               ├──> Librarian.BatchEmbedChunks → EC records, keyed by
               │     chunkid (R1913); embedding rides the chunkid-aware
               │     indexed callback, not this text read
               │
               ├──> Indexer.ExtractTags(content)
               │     └── returns map[string]uint32
               │
               └──> Store.UpdateTags(fileid, tags)
```

## Flow: ark add through a server (POST /add)

```
1. Server.handleAdd (handler goroutine, NOT on the DB actor) → DB.AddScan(paths, strategy)   (R4020)
1.1  for each path, off the actor: absolutize (R3403); os.Stat; missing → skip and log; dir → dirs; file → files
1.2  files: Sync on DBActor   (one actor turn for all the files)
       1.2.1  resolveAddStrategy(path, strategy); outside every source with no strategy → ErrFileOutsideSource → HTTP 400   (R2955)
       1.2.2  startAddScan(path, strategy) → stamp the entry, spawn the off-slot scan with scanOpts{strategy, addOnly}   (R4023)
       1.2.3  fileScanDone(path) → a done channel for the add to wait on   (R4022)
1.3  dirs: walkOffActor: Sync on DBActor → capture Config, Matcher, fts.Copy(), cloned empty-file set   (R4021)
       1.3.1  off the actor: addHook("walk"); throwaway Scanner{deferLinks}.Scan() on the snapshots   (R3433, R4021)
       1.3.2  Sync on DBActor → applyWalk(results, under dir):   (R4021)
              observe deferred links; recordScannedLinks; SyncUnresolved(in-dir unresolved); CleanUnresolved   (R3766)
              enqueueWrite(evictEmpty); ark.toml under dir → Indexer.AddFile on the actor   (R1052)
              each other new file under dir → startAddScan(path, f.Strategy) + fileScanDone   (R4022)
1.4  off the actor: wait for every path's outcome, or db.closeSignal; collect the failed paths as []AddFailure   (R4022, R4024)
       1.4.1  each failure: log the full error; AddFailure.Error = addFailureCause(path, err), leading `<op> <path>: ` layers dropped   (R4024)
1.5  OffSlotGoroutine per file (seq-file-scan-actor.md#1.3): addHook("scan"); os.Stat + CheckFile on a private copy
       1.5.1  already indexed (fresh or stale) → retire untouched   (R73, R4023)
       1.5.2  else compute with the given strategy, skipping the outside-source check, then store on the write slot   (R4023)
1.6  DBActor: retireFileScanWith(path, my, outcome) deletes the entry and hands the outcome to its add waiters → AddScan's wait ends   (R4022, R4024)
       1.6.1  prepare error (not superseded or vanished) → the outcome is that error; no chunks → ErrNoChunks, not a failure   (R4024, R4026)
       1.6.2  store error, add not yet carried → take the addWait off the entry, retire, re-emit with the add's strategy, re-attach to the new entry   (R4024)
       1.6.3  store error after the carried retry → the outcome is the error   (R4024)
1.7  Server.handleAdd → 200 {status:"ok"} or {status:"failed", failed:[{path, error}]}; the CLI prints a heading and one bullet per failed path, exits non-zero   (R4024)
```

## Flow: ark scan through a server (POST /scan)

The same pieces as an add of a directory, over every source, followed by the
R3358 bookkeeping the no-server `DB.Scan` does inline. The scan after a schedule
fires (`processScheduleItems`, already on its own goroutine) runs steps 2.1 to
2.5 and logs an error (R4028).

```
2. Server.handleScan (handler goroutine, NOT on the DB actor) → DB.ScanOffActor()   (R4025)
2.1  walkOffActor: Sync on DBActor → refuse config errors; capture Config, Matcher, fts.Copy(), cloned empty-file set
       2.1.1  off the actor: addHook("walk"); throwaway Scanner{deferLinks}.Scan() on the snapshots   (R3433, R4025)
2.2  Sync on DBActor → applyWalk(results, every path):   (R4025)
       observe deferred links; recordScannedLinks (R3383); SyncUnresolved(walk unresolved); CleanUnresolved   (R3766)
       enqueueWrite(evictEmpty) (R1648); new ark.toml → Indexer.AddFile on the actor   (R1052)
       each other new file → startAddScan(path, f.Strategy) + fileScanDone   (R4023)
2.3  off the actor: waitScanOutcomes: every path's outcome, or db.closeSignal → error, nothing recorded   (R4026)
2.4  Sync on DBActor → recordScanOutcomes:   (R3358, R4026)
       ErrNoChunks → unindexable UnresolvedRecord via SyncUnresolved, appended to results.NewUnresolved
       nil → RemoveUnresolvedPaths (one transaction)
2.5  off the actor: addFailures → []AddFailure for the failed paths, full errors logged   (R4027)
2.6  Server.handleScan → Sync: DrainSchedule → go processScheduleItems; 200 {newFiles, newUnresolved[, failed]}   (R4027)
2.7  CLI cmdScan → prints the counts line, then writeAddFailures and exit 1 when any failed   (R4027)
```

## Flow: plain ark refresh through a server (POST /refresh)

The same waited per-file scans, over the stale files instead of a walk's new
files. `--force` is unchanged (R3568). Without a server, `DB.Refresh` runs
`RefreshStale` (seq-parallel-refresh.md).

```
3. Server.handleRefresh (handler goroutine, NOT on the DB actor) → DB.RefreshOffActor(patterns)   (R4048)
3.1  Classify off the actor, then one Sync on DBActor:
       3.1.1  handler goroutine: fts.Copy().StaleFiles() (a private copy, off the actor); on the actor: staleMatching(patterns)   (R3631, R4048)
       3.1.2  on the actor: vanishedBatches → logHeldSources; removeVanished per batch through enqueueWrite (re-stat, remove the still-missing)   (R3804, R4049)
       3.1.3  on the actor: each stale file → startWaitedScan(path, {strategy: stored strategy}) + fileScanDone   (R4048)
3.2  OffSlotGoroutine per file (seq-file-scan-actor.md#1.3): addHook("scan"); prepareScan as stale, never unchanged-skipped   (R3600)
3.3  off the actor: waitScanOutcomes, or db.closeSignal → error   (R4030)
3.4  addFailures, no chunks counted as a failure   (R4031)
3.5  Server.handleRefresh → Sync: DrainSchedule → go processScheduleItems; 200 {status, queued:0[, failed]}   (R4030, R4031)
3.6  CLI cmdRefresh → prints `refresh complete`, then writeAddFailures and exit 1 when any failed   (R4031)
```

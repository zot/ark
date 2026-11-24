# Sequence: File Change (fsnotify)
**Requirements:** R348-363, R365-369, R387-395, R3008, R3625

Covers fsnotify events on source directories, throttled on-notify,
and append detection.

## Participants
- Server (watcher, throttle)
- Indexer
- Store
- microfts2.DB

## Throttled On-Notify

```
1. fsnotify event (CREATE | WRITE | REMOVE | RENAME)
  │
  ├── 1.1. if new directory created:
  │     └── 1.1.1. watchDirRecursive — descend/watch each subdir iff
  │               the watch loop's Config.IsWatchableDir (Classify isDir=true != Excluded):
  │               bypasses the file-indexability check but honors dir
  │               excludes. Watch coverage == scan coverage (R2952).
  │
  ├── 1.2. if ark.toml changed:
  │     ├── 1.2.1. DB.ReloadConfig on the DB actor (Sync, R3865) + Server.Reconcile()
  │     │   (full reconciliation, not per-file)
  │     └── 1.2.2. the install offers the new Config to the watch loop (3.1);
  │               the negative cache is cleared when the loop takes it (3.2.2)
  │
  ├── 1.3. classifyEvent(path) — index / link / ignore
  │     ├── 1.3.1. check ignoredPaths set (negative cache)
  │     ├── 1.3.2. if miss: the watch loop's Config.IsIndexable(path) (R3867)
  │     │     ├── 1.3.2.1. find source for path
  │     │     ├── 1.3.2.2. Config.EffectivePatterns(src)
  │     │     └── 1.3.2.3. Matcher.Classify(includes, excludes, relPath, false)
  │     ├── 1.3.3. if not indexable AND not a link candidate:
  │     │         add to ignoredPaths, skip event
  │     ├── 1.3.4. if indexable: continue to throttle
  │     └── 1.3.5. if not indexable but a link candidate — lstat says not a
  │               plain regular file, or the path is gone (R3390):
  │               ├── 1.3.5.1. never cached; a directory symlink matches no
  │               │           file pattern, so caching it would swallow every
  │               │           later event that repoints a tracked link
  │               └── 1.3.5.2. post DB.SyncLinkPath(path) to the DB actor and
  │                           skip the throttle — the table is actor-owned
  │                           and a link carries no content to coalesce
  │
  ├── 1.4. if source file changed (passes indexability check):
  │     │
  │     ├── 1.4.1. if in immediate mode (no active throttle):
  │     │     ├── 1.4.1.1. index/refresh the file immediately
  │     │     └── 1.4.1.2. start throttle window
  │     │
  │     ├── 1.4.2. if in throttle window:
  │     │     └── 1.4.2.1. ignore (filesystem has the truth)
  │     │
  │     └── 1.4.3. when throttle window expires:
  │           ├── 1.4.3.1. if events arrived during window:
  │           │     ├── 1.4.3.1.1. single re-index of current state
  │           │     └── 1.4.3.1.2. start new throttle window
  │           └── 1.4.3.2. if no events during window:
  │                 └── 1.4.3.2.1. return to immediate mode
  │
  └── 1.5. max wait ceiling: if throttle has been active for N seconds
        without a re-index, force one regardless of events

2. fsnotify error
  │
  ├── 2.1. log it
  └── 2.2. if ErrEventOverflow (the OS dropped events): Server.reconcile()
        — coalesced, so a run of overflows costs one scan (R3625)

3. a Config installed (DB.installConfig, on the DB actor: published to the ConfigVendor, R4039)
  │
  ├── 3.1. offer it to configHandoff: empty the one slot, then fill it —
  │         newest wins, never blocks, the actor being the only sender (R3866)
  └── 3.2. the watch loop takes it (Server.takeConfig):
        ├── 3.2.1. replace watchConfig, its own copy (R3866)
        └── 3.2.2. clearIgnoredPaths() — a new Config may change pattern rules (R3868)
```

## Append Detection (during refresh)

```
Indexer.RefreshFile(path, strategy)
  │
  ├──> Indexer.DetectAppend(path, fileid)
  │     │
  │     ├── FileInfoByID(fileid) → stored FileLength, ContentHash
  │     ├── stat file: if size <= FileLength → not append
  │     ├── read first FileLength bytes, SHA-256, compare
  │     │
  │     ├── hash differs → return false (not append, full reindex)
  │     │
  │     ├── hash matches → append confirmed
  │     │     (current strategies always have clean chunk boundaries;
  │     │      future: back-seek from last chunk to find match point,
  │     │      chunker provides boundary-check capability)
  │     │
  │     └── return true
  │
  ├── if append:
  │     └──> Indexer.AppendFile(path, fileid, strategy)
  │           ├── read file from FileLength to EOF (new bytes)
  │           ├── parse last ChunkRange for base line
  │           ├── microfts2.AppendChunks(fileid, newBytes, strategy,
  │           │     WithBaseLine, WithContentHash, WithModTime, WithFileLength)
  │           │     — WithFileLength and WithContentHash come from the SAME
  │           │       whole-file read snapshot: stored length = len(data), the
  │           │       exact span hashed, never a later os.Stat, so a concurrent
  │           │       append can't desync the (length, hash) pair (R3008)
  │           ├── EC embeddings re-computed for the file's chunks
  │           │     (Librarian.BatchEmbedChunks; chunkid-keyed, R1914)
  │           ├── ExtractTags(newBytes) → newTags
  │           └── Store.AppendTags(fileid, newTags)
  │
  └── if not append:
        ├── unchanged: size == FileLength && SHA-256(data) == ContentHash
        │     → skip entirely (R2864) — re-chunking byte-identical
        │       content is an expensive no-op; catches redundant /
        │       no-growth events on large append-only chat JSONLs
        └──> else (grew-but-not-append, in-place edit, truncation):
              full RefreshFile path (existing behavior)
```

## Search Consistency

```
Searcher.SearchWithConsistency(query, opts)
  │
  ├──> search(query, opts) → results
  ├──> CheckStale(results) → staleFiles
  │
  ├── if no stale files → return results
  │
  ├── retry (max 2):
  │     ├── Indexer.RefreshFile(path) for each stale file
  │     ├── search(query, opts) → results
  │     ├── CheckStale(results) → staleFiles
  │     └── if no stale files → return results
  │
  └── after 2 retries with stale files:
        ├── prune stale results
        └── return valid results
```

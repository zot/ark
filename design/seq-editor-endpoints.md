# Sequence: Editor HTTP Endpoints
**Requirements:** R1069-1098, R1216-1221, R4032-4034

HTTP endpoints serving the standalone markdown editor's HostAPI.

## Grouped Search (R1069-R1075)

```
Browser         Server              DB/Searcher
  |                |                     |
  |--POST /search/grouped-------------->|
  |  {query,mode,k,session,...}         |
  |                |--SearchGrouped---->|
  |                |  (mode dispatch,   |
  |                |   FillChunks,      |
  |                |   group by file)   |
  |                |<---[]GroupedResult--|
  |                |  (range,score,     |
  |                |   content,         |
  |                |   contentType,     |
  |                |   preview)         |
  |<--200 JSON array--------------------|
```

Session-scoped variant: if `session` field is set, wraps
SearchGrouped in Session.RunSearch for chunk caching.

## Tag Completion (R1076-R1080)

```
Browser         Server              DB/Store
  |                |                     |
  |--POST /tags/complete--------------->|
  |  {prefix:"sta"}                     |
  |                |                     |
  |  [prefix empty?]                    |
  |  yes: |--TagList()----------------->|
  |        |<---[]TagCount--------------|
  |        |--ListTagDefs([])---------->|
  |        |<---[]TagDefRecord----------|
  |        merge: name from T, desc from D
  |                |                     |
  |  no:  |--ListTagDefs([])----------->|
  |        |<---[]TagDefRecord----------|
  |        filter by prefix, dedup by name
  |                |                     |
  |<--200 [{name,description}]----------|
```

## Tag Value Completion (R1081-R1085)

```
Browser         Server              DB/Store          Disk
  |                |                     |               |
  |--POST /tags/values----------------->|               |
  |  {tag:"status",prefix:"in"}        |               |
  |                |--TagFiles([tag])--->|               |
  |                |<--[]TagFileInfo-----|               |
  |                |  (path, fileid)    |               |
  |                |                     |               |
  |                |  for each file:    |               |
  |                |--ReadFile(path)-----|-------------->|
  |                |<--content-----------|---------------|
  |                |  extract @tag: value               |
  |                |                     |               |
  |                |  aggregate values,  |               |
  |                |  filter by prefix,  |               |
  |                |  sort by count desc |               |
  |<--200 [{value,count}]---------------|               |
```

## File Save (R1086, R1087, R4032-R4034)

The handler goroutine never holds the DB actor for the re-index: the
actor only stamps the scan (DB.ReindexSaved), and the scan's read and
chunking run on the per-file path's own goroutine
(seq-file-scan-actor.md). The watcher's event for the same write stamps
the same path, and the newer stamp supersedes the older (R3422), so the
file is stored once and the save hears how the latest scan ended.

```
Browser         Server              DB actor           per-file scan       Watcher
  |                |                    |                   |                 |
  |--POST /save--->|                    |                   |                 |
  |  {path,content}|--IsIndexed(path)-->|                   |                 |
  |  [not indexed: 403]                 |                   |                 |
  |                |  NormalizeTagLines; EncodeForFile [not writable: 403]     |
  |                |--WriteFile(path,content)---->disk------------------------>| (event)
  |                |--ReindexSaved(path)                    |                 |
  |                |   stored strategy; startWaitedScan---->| off the actor   |
  |                |                    |<--startFileScan(path)---------------| supersedes
  |                |   waitScanOutcomes (off the actor)     |                 |
  |                |<--latest scan's outcome----------------|                 |
  |<--200 OK-------|  re-index failed: 200 {"indexWarning": "the file was saved, but the index still has its old content: CAUSE"}
```

## Set Tags (R1090-R1093)

```
Browser         Server              TagBlock        Disk
  |                |                     |             |
  |--POST /set-tags>|                    |             |
  |  {path,tags}   |                     |             |
  |                |--ReadFile(path)-----|------------>|
  |                |<--content-----------|-------------|
  |                |--ParseTagBlock----->|             |
  |                |  for each tag:      |             |
  |                |--Set(name,value)--->|             |
  |                |  [status? auto-set status-date]   |
  |                |--Render()---------->|             |
  |                |<--bytes-------------|             |
  |                |--WriteFile----------|------------>|
  |<--200 OK-------|                     |             |
```

Watcher picks up the file change and triggers re-indexing.

## Show in Folder (R1216-R1221)

```
Browser         Server              OS
  |                |                 |
  |--POST /file/show--------------->|
  |  {path}        |                 |
  |                |--IsInSource---->|
  |                |<--bool----------|
  |  [not in source: 403]           |
  |                |                 |
  |                |  [Linux:]       |
  |                |--gdbus call --->|
  |                |  FileManager1.  |
  |                |  ShowItems      |
  |                |                 |
  |                |  [macOS:]       |
  |                |--open -R path-->|
  |                |                 |
  |                |  [Windows:]     |
  |                |--explorer.exe-->|
  |                |  /select,path   |
  |                |                 |
  |<--200 OK-------|                 |
```

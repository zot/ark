# Scanner
**Requirements:** R8, R9, R14, R15, R35, R75, R106, R206-208, R1644-1651, R3352, R3353, R3373, R3433, R3437, R3672, R4041

Walks configured source directories and classifies files using the
pattern matcher. Identifies new files to index and new unresolved
files.

## Knows
- config: configRef — vends from the ConfigVendor; a Scan reads one snapshot (R4039, R4041)
- matcher: *Matcher — pattern evaluation
- fts: *microfts2.DB — to check if files are already indexed
- emptyFiles: *EmptyFiles — in-memory map of size-zero paths → mtime. Access is confined to the DB actor goroutine (R1644, R1651)

## Does
- **Scan = parallel walk + serial merge (R3437).** `walkSources` enumerates the
  source directories concurrently with a bounded pool (`walkWorkers`, default
  `runtime.NumCPU()`): each directory is one `os.ReadDir`, each leaf one `lstat`
  (`DirEntry.Info`) for type/size/mtime, `Matcher.Classify` per entry (pure,
  read-only), no file contents read. It returns leaf records, directory-symlink
  candidates, and the directories it descended (each once, only those whose
  `ReadDir` succeeded), which Scan hands on as `ScanResults.Dirs`: by R2952 the
  tree the watcher should hold (R3672). `Scan` then runs the **serial merge** in deterministic walk order —
  the empty-file set, the already-indexed `CheckFile`, and symlink `Observe` — so
  the actor-confined `emptyFiles`, the shared `fts`, and the `LinkTable` are
  touched by one goroutine, and a symlink's classification and reverse-index
  position never depend on which worker reached it first
- Scan(config): walk all source directories, classify each file
  - For each file: Matcher.Classify(includes, excludes, absPath, src.Dir, isDir) — passing `src.Dir` selects the **source-scoped** anchoring context, and passing both path forms lets the matcher pick filesystem-absolute or root-relative per pattern (R3196, R3198)
  - included + size == 0 + already in empty-set with current mtime → skip (R1645, R1646)
  - included + size == 0 + not in empty-set (or mtime changed) → record in set, add to EmptyFiles result (R1647)
  - included + size > 0 + not already indexed → add to NewFiles list (R1649)
  - unresolved + not already tracked → add to NewUnresolved list
  - excluded → skip (don't walk into excluded directories)
- **Directory symlink: record it as an entity and stop** (R3352, R3373).
  `lstat` says the entry is a symlink to a directory → hand the path to
  `LinkTable.Observe` and **do not descend**. The files beneath it are still
  indexed exactly once, by whichever source walk reaches them through real
  directories, so the alias lives on the *link* rather than on each file
  below it — one record per link against many thousands of reachable files
  - tracked → the link is an indexed entity and becomes a legal address
    prefix (R3364, R3380)
  - proposed → add to NewUnresolved with reason `symlink`, naming the link
    that proposed it, since the record is keyed on the target and cannot
    otherwise explain itself (R3355, R3357)
  - Recording rather than *following* is what keeps one file from becoming
    several index entries governed by different include/exclude rules.
    Recording rather than *skipping* is what makes the link something ark
    can talk about at all: today a directory symlink is classified as a
    non-directory, matched against file patterns, and silently dropped when
    its name fails them, so its contents are unreachable with no error and
    no log line
- **A scan meeting a cycle terminates** (R3353). The walk itself cannot
  enter one, because it never descends through a link; the exposure is in
  chain-following, which is `LinkTable.Observe`'s guard. A link may point at
  a directory containing links back to it and ark's own layout has one, so
  termination is a property of the walk rather than of the data
- **A change to a link does not come back through here.** Once a link
  exists, repointing, deleting or replacing it arrives through the
  **per-path refresh** (crc-DB.md `SyncLinkPath`, crc-Server.md
  `classifyEvent`, R3390), never through a full scan — which is why the
  single-hop tier is defined on that event (crc-ExtMap.md, R3384). What the
  Scanner owns is the *first* sighting and the rule the refresh copies:
  dispatch on what the path **is** before following it anywhere
- **deferLinks (off-actor reconcile walk):** the reconcile now runs Scan() in a
  throwaway Scanner off the DB actor, bound to a private fts.Copy, a captured
  Config/Matcher snapshot, and a cloned EmptyFiles. With deferLinks set the walk
  does **not** Observe symlinks (the LinkTable is actor-owned) — it collects their
  paths in walk order into ScanResults.PendingLinks, and the actor runs
  linksToRegularFile + Observe on them afterward (DB.observeScannedLink). Every
  synchronous caller keeps deferLinks zero (inline Observe). (R3433)
- EmptyFiles.Clone(): deep-copy the empty-set so the off-actor walk mutates a
  private clone the actor swaps back in — no on-actor scan can race it. (R3433)
- ScanResults: struct with NewFiles []FileEntry, NewUnresolved []UnresolvedRecord, EmptyFiles []string, PendingLinks []string
- FileEntry: struct with path, strategy (from Config.StrategyForFile with source's strategies merged over global — matched through Matcher in the same source-scoped context, R3202)

## Collaborators
- Config: provides directories and effective patterns
- Matcher: classifies each file path
- Store: persists new unresolved files, cleans stale unresolved
- EmptyFiles: map[path]mtime — consulted during walk; serialized through the DB actor
- LinkTable: classifies each directory symlink the walk meets — tracked or
  proposed — and follows its chain with the cycle guard (crc-LinkTable.md)

## Sequences
- seq-add.md
- seq-server-startup.md
- seq-empty-file-skip.md

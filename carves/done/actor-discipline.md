# Actor discipline

Ark's rule (specs/architecture.md; R3419, R3433): chunking and gram computation
run off the DB actor, and only the database changes run on it (Bill,
2026-10-23: "chunking can work off-actor, it's the DB changes that need to be in
the write actor"). The file watcher, the reconcile's content files, rebuild's
scan and `ark refresh --force` already follow it, through `startFileScan`:
compute off-slot, store on-slot. The paths below do not. While one runs, every
other DB request waits behind it, `ark status` included.

Opened by Bill, 2026-10-23, from an inventory the same day (a delegated read of
the code, not a measurement; each part re-checks its own path before changing
it).

## Status

**FINISHED (Bill, 2026-11-24).** Every item landed or closed: chunking moved off the DB actor for `ark add`, `ark scan`, plain refresh and UI saves (#276-#279); tmp writes measured and kept on the actor (#281); path-only listings and the secretary poll off the staleness check (#285); the config vended by a leaf actor (#188); markdown tag extraction made linear (#282); the scheduler log left as is (#283); one classification per reconcile, off the actor (#286). Follow-ups live outside the carve: the microfts2 re-hash loop (#287, O298), O293, O294, O296, O297.

- [x] ~~**Item 1 — `ark add`.**~~ **LANDED (2026-11-24 — `#276`.)** `/mini-spec`. See Item 1.
- [x] ~~**Item 2 — `ark scan` and the scan after a schedule fires.**~~ **LANDED (2026-11-24 — `#277`.)** `/mini-spec`. See Item 2.
- [x] ~~**Item 3 — plain `ark refresh`.**~~ **LANDED (2026-11-24 — `#278`.)** `/mini-spec`. See
      Item 3.
- [x] ~~**Item 4 — saving a file from the UI.**~~ **LANDED (2026-11-24 — `#279`.)**
      `/mini-spec`. See Item 4.
- [x] ~~**Item 5 — `tmp://` writes.**~~ **LANDED (2026-11-24 — `#281`.)** Small documents; may
      be fine as they are. See Item 5.
- [x] ~~**Item 6 — callers that only want paths run the staleness check.**~~ **LANDED (2026-11-24 — `#285`.)**
      Not chunking, but stat and hashing. Split 2026-11-24: the classifying
      callers are Item 13. See Item 6.
- [x] ~~**Item 7 — measure startup.**~~ **LANDED (2026-11-02 — `#199`.)** Per-phase timing. See
      Item 7.
- [x] ~~**Item 8 — the config reload runs off the actor.**~~ **LANDED (2026-11-24 — `#188`.)**
      The other direction: state written outside the actor that belongs on it.
      Found 2026-10-28 during windows-support 8.5 (#181). DECIDED: a leaf
      vending actor publishes the Config. `/mini-spec`. See Item 8.
- [x] ~~**Item 9 — the unresolved records, one transaction per file.**~~ **LANDED (2026-11-02 — `#198`.)** Found 2026-11-02; explains most of Item 7's 14 s.
      `/mini-spec`. See Item 9.
- [x] ~~**Item 10 — the same loop in `Scan`, `ScanAsync` and adding a directory.**~~ **LANDED (2026-11-02 — `#200`.)**
      **OPEN (not queued.)** Found by the 2026-11-02 transaction audit. See Item 10.
- [x] ~~**Item 11 — markdown tag extraction is quadratic.**~~ **LANDED (2026-11-24 — `#282`.)**
      Re-scoped 2026-11-24 after measuring (it was "the tmp publish re-parses
      tags"). `/mini-spec`. See Item 11.
- [x] ~~**Item 12 — the scheduler rewrites its whole log on every write.**~~ **LANDED (2026-11-24 — `#283`.)**
      Closed with no code change: no live tag uses `lifecycle = "tmp"`. See Item 12.
- [x] ~~**Item 13 — the refresh and sweep classify every file on the actor.**~~ **LANDED (2026-11-24 — `#286`.)**
      Split from Item 6 (2026-11-24). Measure first. `/mini-spec`. See Item 13.

<a id="1"></a>

## Item 1

`ark add` (`POST /add`) wraps `db.Add` in `SyncVoid`; `Add` calls
`indexer.AddFile` for a file, or per file for a directory, so every file added
is chunked on the DB actor. Move it to the scan path.

Re-checked 2026-11-24 against the code: still so (`handleAdd` → `SyncVoid` →
`DB.Add` → `Indexer.AddFile` → microfts2 `AddFileWithContent`, read, chunk and
store fused). The directory form is worse than the line above says:
`addDirectory` first runs `db.scanner.Scan()`, a walk of **every** configured
source, on the actor, then keeps only the new files under the added directory
and chunks each one there. So `ark add some/dir` holds the actor for a full
source walk as well as the chunking. The walk is Item 2's problem arriving
through another door; this item should take it off the actor too, or scan only
the added directory.

**Repaired 2026-11-24 (#276).** With a server, `/add` runs `DB.AddScan` on the
handler goroutine: each file goes through the per-file scan path, a directory's
walk runs off the actor on snapshots exactly as the reconcile walk does, and the
request waits off the actor until its scans retire (DECIDED, Bill, 2026-11-24:
the add still returns once its files are stored). `DB.Add` stays as the
no-server path. The rule lives in `specs/main.md` and R4020 to R4023.
Item 2 can reuse the same walk-off, apply-on shape (`addDirectoryScan`), and
nothing here changed Item 6's hashing.
DECIDED (Bill, 2026-11-24): a file that fails to index is reported to the `ark add`
caller as baby food with a non-zero exit (R4024), not only logged. The same pass
bounded a failed store's re-emit to once (R3425), which had been unbounded.

<a id="2"></a>

## Item 2

`ark scan` (`POST /scan`) and the post-schedule scan (`processScheduleItems`)
both run `db.Scan` inside `Sync`/`SyncVoid`, and `Scan` calls `AddFile` for each
new file. The startup reconcile already does the same job off-actor
(`startReconcileWalk`); these should share it.

**Repaired 2026-11-24 (#277).** With a server, `/scan` and `processScheduleItems`
run `DB.ScanOffActor` off the actor: the walk of every source runs on snapshots
(`walkOffActor`, now shared with an add's directory walk), one actor turn applies
it (`applyWalk`, the add's apply step with no directory filter), each new file is
an add scan, and the request waits off the actor. R3358 moved with it: a scan's
no-chunks outcome now reaches its waiters, and a last actor turn records the
`unindexable` candidates and clears those of files that indexed, one transaction
each. DECIDED (Bill, 2026-11-24): `ark scan` waits for its files and reports
failures as `ark add` does (R4027). The rule lives in `specs/main.md` and R4025 to
R4028. `DB.Scan` stays as the no-server path.

`ScanAsync` was left as it is: its only caller is `ark rebuild`, whose read-only
server waits behind the walk on an emptied index. Taking that walk off too is the
same `walkOffActor` plus `applyReconcileScan`, but it rewrites R1651, R3419 and
R3766 and `specs/db-write-actor.md`, which all name `ScanAsync`, and how long the
rebuild walk holds the actor has not been measured. Worth its own part if a
rebuild's `ark status` stall is ever seen. Nothing here touched Item 6's hashing.

<a id="3"></a>

## Item 3

`ark refresh` wraps `RefreshStale` in `SyncVoid`. `RefreshStale` prepares files
on worker goroutines, but the actor waits for all of them
(`workerWg.Wait()`, `writeWg.Wait()`), and a single stale file is refreshed
inline, so the actor is held for the whole job. `RefreshAsync`, used by the
reconcile, already dispatches each stale file as its own scan; plain refresh can
do the same, as `--force` now does.

**Repaired 2026-11-24 (#278).** With a server, plain `/refresh` runs
`DB.RefreshOffActor` on the handler goroutine: one actor turn lists the stale
files, removes the vanished ones (unchanged, `logHeldSources` included) and
dispatches each stale file as a waited per-file scan with the strategy it was
indexed with; the request waits off the actor and reports failures as `add` and
`scan` do (R4029 to R4031), a file that now yields no chunks among them, since
its old content stays indexed. `DB.Refresh`, `RefreshStale`'s parallel path and
`releaseAfterRefresh` (R3603) stay as the no-server path, which the CLI and five
test files call. `StaleFiles()` still runs on the actor at the top: Item 6.

<a id="4"></a>

## Item 4

`handleSave` (the UI editor's save) calls `indexer.RefreshFile` inside
`SyncVoid`. One file, but chunked on the actor while the person waits.

**Repaired 2026-11-24 (#279).** `handleSave` keeps everything up to the write and
then calls `DB.ReindexSaved` on the handler goroutine: one actor turn looks up the
stored strategy and stamps a waited per-file scan, and the save waits off the
actor. The watcher's event for the same write stamps the same path, so the
supersede (R3422) leaves one store where the old path stored twice; an event
arriving after the save's scan retired still re-splits the file, its store
skipped by R3423. A failed re-index first answered 500, which the page showed as
`Not saved: …` with the text left dirty, false for a file already written; DECIDED
(Bill, 2026-11-24: "Yes, fix in #279") to fix that in this item. A failed re-index
now answers 200 with `{"indexWarning": "the file was saved, but the index still
has its old content: CAUSE"}`, and the page marks the save done and shows the
warning (R4032 to R4035). `RefreshFile` stays: `scanConfigOnActor` and tests call
it.

Re-checked 2026-11-24 against the code: still so (`handleSave` → `SyncVoid` →
`Indexer.RefreshFile` → `prepareRefresh`, `executeRefresh`). Two more things the
line above does not say. The handler discards `SyncVoid`'s result and answers
200, so a save whose re-index fails reports success while the index keeps the
old content. And the watcher sees the same write and scans the file again off
the actor, so every save chunks it twice. Dispatching through `startFileScan`
and waiting off the actor, as `add` and `scan` now do, fixes both: the per-file
path coalesces the save's scan with the watcher's. How the editor shows a
failure is a Frictionless question for a separate `/ui-*` pass.

<a id="5"></a>

## Item 5

`tmp://` writes (`AddTmpFile`, `UpdateTmpFile`, `AppendTmpFile`) chunk on the DB
actor from HTTP handlers, Lua, the scheduler log, the watchdog document, and
about fifteen recall, routing and pty call sites; a few go through the write
actor. These are small generated documents, so the cost per write is low. Worth
measuring before moving, since moving them changes when a just-written document
becomes searchable.

**Measured 2026-11-24 (#281), nothing moved.** Hermetically, writes cost in
proportion to the bytes they handle: a 3 KB recall doc about 0.4 ms, an append
under 0.1 ms however long the doc, a 20 KB whole-file scheduler-log rewrite about
5 ms, a 200 KB rewrite about 100 ms, of which nearly half is the pubsub publish
re-parsing tags the chunker already extracted. Moving writes as a class would risk
three orderings callers rely on (publish after index, read-modify-write on one
path, a path handed on at once) for little gain, so the recommendation is to
reuse the extracted tags in the publish first, and to move only the callers the
live slow-write log (R4036) shows costing something. One write runs on no actor
at all: `pruneWatchdogDoc`, from the watcher goroutine (Item 8's direction).

<a id="6"></a>

## Item 6

`db.Files()` calls `fts.StaleFiles()`, which stats every indexed file and reads
and hashes any whose modification time changed. `lowestPendingBloodhound` calls
`db.Files()` through `Sync` on every secretary `next` poll, so each poll may hash
every chat transcript written since its last index, on the actor. The reconcile's
`RefreshAsync` also calls `StaleFiles()` on the actor (about 10 s of the
2026-10-23 17:00 startup). `fts.FileIDPaths()` lists indexed files without
classifying them, which is all `lowestPendingBloodhound` needs.

**Re-checked 2026-11-24, and split (Bill: "Two items, as proposed").** The
secretary poll is worse than above: each pass of `next`'s loop (at least every
30 s per secretary, and on every curate event and subscription change) calls
`db.Files()` three times inside `Sync`, in `lowestPendingBloodhound`,
`lowestPendingCLIHunt` and `lowestPendingCuration`. Each is a full
`StaleFiles()`: a stat of every indexed file (about 12.7k) and a read and hash
of every file whose mtime moved, which the chat transcripts do constantly. All
three filter for `tmp://` prefixes and never use a disk file, so `db.TmpFiles()`
(under `tmpMu`, no actor turn) is all they need. Second, `db.Files()` (R671)
itself builds a path list from `StaleFiles()` and drops the status;
`FileIDPaths()` gives the same set with no stat. The same waste is in
`server.go`'s `/files` handlers, `AllChunkIDs`, `AllChunkIDsPartitioned`,
`FileChunkCounts` and `Remove`, and possibly `ChunkStats` and `chats.go`: each
needs a read for whether it uses `Status` before switching. This item is those
two steps. The callers that genuinely classify are Item 13.

**Landed 2026-11-24 (#285).** Now in `specs/db-write-actor.md` ("Listing
indexed files without classifying them"), R4037 and R4038, and
`design/test-FileListing.md`. Two things the paragraph above did not know:
`FileIDPaths` reads an actor-protected cache and `Files()` has callers off the
actor, so the listing goes through a private `fts.Copy()`; and `ChunkStats`
does not qualify after all, since it groups by `Strategy` (as `ChatSessions`
does), so both stay on `StaleFiles()`.

<a id="7"></a>

## Item 7

On 2026-10-23 the socket-to-reconcile-complete time was 27 s and 35 s on two
startups against 16-20 s before, and an `ark status` during startup took 59 s.
Of the 35 s, about 14 s was applying the scan and 10 s the staleness pass, both
on the actor. Whether #158's slower chat decode contributes is not established.
Log each phase's duration, then decide.


**Measured 2026-11-02**, after the per-phase log lines landed (R3765): on the
17:18 restart the sweep held the actor 0.62 s, the apply step 0.62 s and the
refresh 0.79 s, about 2 s in all, against Item 9's 24-34 s apply step before
its fix. The gap between `sweeping...` and `scanning...` (5 s on the restart
before) is mostly the off-actor walk, which blocks nothing; reading that gap
as an actor stall was wrong, which is what the log lines were added to
prevent. An `ark status` taking 5.4 s at that restart was most likely waiting
for the socket (process start 17:03:55, socket 17:04:01). The same day `ark
status` itself went from about 0.7 s idle to 57 ms, by summing its totals from
microfts2's `FileSummaries` instead of decoding every file record.

<a id="8"></a>

## Item 8

Unlike Items 1-7, this is not work that should leave the actor; it is a write
that never entered it. `ReloadConfig` runs on the watcher's goroutine (the
settled-`ark.toml` branch of `watchLoop`) and on an HTTP goroutine
(`handleScheduleSuppress`). It publishes a new `Config` to every holder (the DB,
scanner, searcher, indexer, link table), rebuilds the link table, writes U and E
records, and applies config changes, all while the actor and the off-actor
readers are using the same holders.

Since 2026-10-28 (#181) the `Config` itself is copy-on-write (R3673-R3675): a
reload builds its new config completely and publishes it in one `installConfig`
call, and no published config is ever written. That makes a held config safe to
read, but the publication is still a set of plain pointer writes made off the
actor, which is a data race in Go however brief. The rest of the reload's work
has the same problem: the link-table rebuild and the record writes, which every
other path runs on the actor or through the write actor.

Measured 2026-10-28, before deciding: `ReloadConfig` re-enters no actor, and its
record writes are direct `bolt.Update`s, the same as the reconcile's apply step
on the actor, so wrapping it is deadlock-safe. The watcher's reload branch goes
on to `ScanScheduleLogs`, which reaches the actor through `WriteTmpLog`, so only
the `ReloadConfig` call itself can be wrapped. The reads are the larger surface.
The operation discipline already covers them in principle: `withFTS` (DB and
Searcher) captures `config` into the view it binds, and copy-on-write makes that
snapshot immutable. But several binds run off the actor (`handleContentView`,
`handleExtPending`, `expandSearchOp.init`, and the Librarian's `newRecallOp`,
`newSubstrateOp`, `BuildFetchPayload` and `FindConnections`, not each traced),
and each reads the `db.config` field that `installConfig` writes. `withFTS`
cannot hop to the DB actor itself, because some callers are already on it and a
synchronous call into one's own actor deadlocks. An AST scan of every actor
closure body found none that reaches `srv.db` or calls `Sync` directly (positive
control: both planted violations found), so the discipline holds where a body
scan can see; a helper called from a closure is beyond it.

DECIDED (Bill, 2026-10-28): **a vending actor.** A small separate actor holds the
published `Config`. `installConfig`, on the DB actor, hands it each new one
synchronously; `withFTS` asks it for the current one, from anywhere. A
synchronous call from inside the DB actor into a different actor is safe so long
as that actor never calls back, so the vending actor is a **leaf**: its closures
only read or replace the value, and it calls no other actor synchronously. That
rule is written where it is defined and checked. Semantically it is an atomic
pointer (a Java `synchronized` getter and setter, as Bill put it), built from the
codebase's one concurrency idiom instead of a mutex or an atomic.

The shape:

1. The vending actor holds the published `Config`; `installConfig` publishes to it.
2. `withFTS` reads the config from it. Whether `DB.Config()` itself becomes the
   vending call (every read safe by construction) waits on measuring how often
   it is called: 22 uses inside actor closures and 9 off the actor, some possibly
   in per-file loops, each would become a channel round trip.
3. `ReloadConfig`'s other work (the link-table rebuild, the U and E record writes,
   `ApplyConfigChanges`) moves onto the DB actor in a `SyncVoid` at both callers,
   with `ScanScheduleLogs` outside it.

**Re-checked 2026-11-24: step 3 landed, steps 1 and 2 have not.** #228
(`217b770`, R3865, R3866) runs `ReloadConfig` on the actor at both callers (the
watcher's settled-`ark.toml` branch through `Sync`, `handleScheduleSuppress`
through `SyncVoid`) and gives the watch loop its own Config through a one-slot
handoff (`offerConfig`). What remains is the vending actor: `installConfig`
still assigns `db.config` (and the scanner, searcher and indexer fields) on the
actor while 46 `Config()` calls in 16 files (21 in `server.go`, mostly HTTP
handlers) and 15 `withFTS` binds read it, several off the actor. One more
off-actor write sits in the same watcher branch, found by Item 5's call-site
count (#281): `PubSub.PruneWatchdog` runs on the watcher goroutine after the
reload and, through `pruneWatchdogDoc`, calls `UpdateTmpFile` on no actor. It
folds into this item: run it on the actor as the reload is.

**Measured 2026-11-24, then DECIDED.** Of the 46 `Config()` calls, 17 run off
the DB actor and race `installConfig` today, 16 run on it, and the rest run at
startup, in the CLI with no server, or through a bound view. Of the 15
`withFTS` binds, 7 run off the actor and 5 more on the write actor, which is a
separate goroutine (`SweepAsync`, `RefreshAsync`, `scanConfigOnActor`,
`prepareFileScan`, and `finishFileScan` once per stored file); the inventory
above had missed those five. Beyond both, 105 reads of a `config` field never
go through `Config()` at all. A round trip to an idle closure actor measured
1.6 µs on the dev box, against 0.6 ns for a field read.

DECIDED (Bill, 2026-11-24): **one home, per-op snapshot.** The vending actor is
the published Config's only home; the `config` fields on the DB, scanner,
searcher and indexer go away. An operation vends once when it starts and reads
that snapshot for its whole run, which copy-on-write makes as safe as a fresh
read and consistent besides; this is the discipline `withFTS` already follows,
and `withFTS` vends once at bind. `Config()` becomes the vending call for
callers with no operation snapshot to hand. No per-file or per-chunk loop
vends; it reads the snapshot its loop's owner took. A reader never keeps a
config past its operation, except a holder notified on every install (the
watch loop's one-slot handoff, R3866). This supersedes step 2 above, which left
`Config()`'s role open.

**Landed 2026-11-24 (#188).** Now in `specs/db-concurrency.md` ("The config
vendor: one home, read once per operation", "The watchdog prune runs on the DB
actor"), R4039-R4044 (R3673 retired by R4039), `design/crc-ConfigVendor.md` and
`design/test-ConfigVendor.md`. One holder remains: the matcher's dotfiles flag,
read off the actor by the add walk (gap O297).

<a id="9"></a>

## Item 9

Found 2026-11-02 while asking why `ark status` hangs while the log says
`reconcile: scanning...`. That line is printed when the off-actor walk returns,
at the start of the apply step on the actor, which held the actor for 24 s and
34 s on two restarts. In it, `applyReconcileScan` wrote every unresolved file
the walk reported (about 12,200, all of them, every reconcile, changed or not)
through `AddUnresolvedRecord`, one bbolt write transaction each, and
`CleanUnresolved` deleted dead records one transaction each. Measured on the
Deck's `/home`: a small bbolt write transaction costs 0.77 ms, 1,000 puts in
one transaction 5 ms in all; on the live 1.1 GB index each commit also
rewrites a freelist of about 50 pages, so the real cost per transaction is
higher. The spec already called these "batched metadata writes"
(`specs/db-write-actor.md`); the code did not batch. This is very likely most
of Item 7's 14 s of applying the scan, and a candidate for Windows' slow
startup, where a disk sync costs more (not measured there).

The fix keeps the writes where R3433 puts them and makes them one transaction:
write only the records that are new or changed, and delete dead ones together.
The ~12,000 liveness stats in `CleanUnresolved` stay on the actor for now;
the window is measured after the fix to decide whether they matter.

**Landed 2026-11-02 and measured live** on the next restart: the actor window
from `reconcile: scanning...` to `reconcile: refreshing...` went from 24 and 34
seconds to 1 second, and process start to reconcile complete took 13 seconds
(99 s that morning with compaction, ~31 s on the restart before this fix). An
`ark status` during startup still waited 5.4 s, through the 5-second
`sweeping` phase, which also runs on the actor: the next thing to measure.

<a id="10"></a>

## Item 10

The transaction audit run after Item 9 (2026-11-02) found the same
one-transaction-per-record loop on the other paths that store a walk's
unresolved files: `DB.Scan`, which runs after any write that yields schedule
items (`processScheduleItems`), `ScanAsync` (rebuild), and `addDirectory`
(`ark add` of a directory). All three now go through `SyncUnresolved` (R3766).

<a id="11"></a>

## Item 11

Found by Item 5's measurement (#281, 2026-11-24) as "the tmp publish re-parses
tags the chunker already extracted": every tmp:// write publishes its tag diff
on the actor, and `PublishTmpDiff` runs `ExtractTagValues` over the whole
content again; on a 200 KB rewrite the publish phase was 45 of 103 ms.

**Re-checked and re-scoped 2026-11-24 (Bill: "Yes, measure first", then "Yes,
re-scope it").** Two findings:

- **Reusing the callback's tags is not safe.** `indexedCallback` fires only for
  newly inserted chunk ids (`indexer.go`): a content-deduplicated chunk never
  fires, so `acc.chunkTags` can miss tags the content holds, and a whole-content
  diff fed from it would see them as removed and re-fire them later as new.
  Tagless strategies also extract nothing in the callback while the publish
  extracts today. So the original fix would change behaviour.
- **The cost is extraction, and it is quadratic.** Split hermetically
  (2026-11-24, on a fresh index with no subscribers): extraction
  is about 99% of the publish phase (200 KB: 47-68 ms extract, under 1 ms for
  diff, `Publish` and `Watchdog` together). Markdown extraction grows
  quadratically (100 KB 15.7 ms, 200 KB 46.4 ms; non-markdown 6.6 and 12.9 ms)
  because `isMention`'s fenced-code check (R1322) re-scans the content from byte
  0 for every tag match.

The fix is to make `ExtractTagValues` linear: carry the fence state forward in
one pass instead of recounting per match, with identical output. It runs on
every markdown file indexed (`fileLevelTags`, the per-chunk `indexedCallback`,
`stripArkTags` through the same check), so the gain reaches persistent indexing
of large tag-heavy markdown, not just tmp writes, and changes no ordering. The
remaining linear regex cost (13 ms at 200 KB) is a separate question.

**Landed 2026-11-24 (#282).** Now in `specs/tag-embeddings.md` (heuristic 3:
the count carried forward, and the tag's own line counted, as the code always
did), R4045 and `design/test-MentionScan.md`. Markdown extraction at 200 KB went
from 46 ms to 13 ms, level with non-markdown; the 200 KB publish phase from
about 48 to 14 ms.

<a id="12"></a>

## Item 12

Found by Item 5's measurement (#281, 2026-11-24). The scheduler's tmp log is
rewritten whole on each `WriteTmpLog` (`EnsureUpcoming` reads it, changes it,
writes it back), so its cost grows with the log: 69 µs at 93 B, 5.4 ms at 20 KB,
hermetically. An append costs the same however long the document is (Item 5:
a 400 B append to a 120 KB doc stays near 60 µs). Make the log append-only, or
otherwise stop rewriting what has not changed, so its cost stays flat. This is a
format question for the scheduler (what a reader needs from the log, and whether
superseded entries may stay), so settle that with Bill before coding.

**Closed with no code change (Bill, 2026-11-24: "Yes, close it").** Re-checked
after #282: (1) no live tag writes a tmp schedule log: a tmp log exists only for
`lifecycle = "tmp"`, and the live `ark.toml` has none (the chimes are `"none"`,
`deadline` and `reminder` default to disk logs, which never touch the actor);
(2) #281's rig modelled one 300-line doc, but a real tmp log is one doc per
(tag, source) (R2824) holding one chunk, rewritten by `EnsureUpcoming` only on a
new chunk or spec change and by a fire to add one `@ark-event-fired:` stamp,
with growth capped by `log_cap` (default 1000 entries, about 50 KB at an
estimated 50 bytes each; not measured); (3) after #282 the rig's 20 KB rewrite
costs 4.3 ms (was 5.4 ms), median 1.1 ms. An append-only format would also need
a compaction story, since the cap trim and spec-change markers rewrite earlier
content. If a busy tag ever moves to `lifecycle = "tmp"`, the R4036 slow-write
log will show it.

<a id="13"></a>

## Item 13

Split from Item 6 (2026-11-24). Some callers need `StaleFiles()`'s
classification, not just paths: `RefreshOffActor` (marked in the code "still on
the actor: carve Item 6"), `RefreshAsync` (about 10 s of the 2026-10-23 startup),
the sweep (`SweepAsync`, `sweepWith`) and `Indexer.RefreshStale`. Classifying
stats every indexed file and hashes the ones whose mtime moved, and it runs on
the actor. Move the classification off the actor over a snapshot (`fts.Copy()`)
and keep only the acting on its result on the actor, the walk-off/apply-on shape
of Items 1 to 3. Measure first, as Item 5 was: time `StaleFiles()` on an index
the size of the live one (hermetic or with the server stopped, never a copy of
the live file while it runs), with and without changed mtimes, before moving.

**Landed 2026-11-24 (#286).** Measured first: 38 ms hermetically for 12,600
fresh files, against 3.0-4.5 s (sweep) plus 1.7 s (refresh) of live actor time
per reconcile, nearly all of it reading and hashing files whose mtime moved
(why that much moves is #287). Now in `specs/db-write-actor.md` (one
classification per reconcile, off the actor), `specs/main.md`,
`specs/indexing.md` (vanished files re-checked before removal), R4046-R4049
(R3765, R4029 and R3803 retired) and `design/test-ReconcileClassify.md`. The
chunker-map race that classifying on a copy exposed was fixed in microfts2
(the chunker registry is copy-on-write, so the maps a `Copy` shares are never written; microfts2 R800).

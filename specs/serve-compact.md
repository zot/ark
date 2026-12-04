# `ark serve -compact`

The index file grows monotonically: free pages from deletions and
overwrites are reused for new writes, but the file itself never
shrinks. After months of indexing, reindexing, and removal the
on-disk size drifts well above what the live data needs.

Compaction gives that space back. It **packs** the file and then
**truncates** it: bbolt is copy-on-write and its array freelist hands
each write the lowest free pages, so rewriting every record a batch at
a time moves the live data toward the front of the file, leaving the
tail free; the tail is then cut off. On today's index (measured
2026-11-04, storage carve Item 2) that took about 8 seconds and
reclaimed 207 MB of 1.34 GB, against a minute and about 215 MB for
bbolt's `Compact`, which copies every live record into a fresh file.
Packing cannot refill pages, though, so compaction copies the file
instead when a bucket's pages are mostly empty (step 4): on the
2026-11-05 index, microfts2's pages were 27% full after its format-6
conversion, and a copy took 2.4 seconds to halve the file. The copy is
also the fallback when packing cannot be trusted.

`ark serve -compact` runs that compaction as a startup step before
the server begins handling requests. When the flag is absent,
startup is unchanged.

## Behavior

When `-compact` is passed (or `auto_compact` is set, below):

1. Acquire the file lock on `~/.ark/` (the same one that prevents
   two `ark serve` instances from running simultaneously). If
   another process holds it, fail with the usual error.
2. **Purge dead postings.** Removing a chunk leaves its id in the
   trigram postings, marked dead, until something rewrites them
   (microfts2's `storage.md`, the dead set). Open the index through
   microfts2, call `Purge` (it writes nothing when the dead set is
   empty), log what it dropped if it dropped anything, and close it. This runs before the estimate, because the
   pages it frees are part of what compaction can reclaim, and it runs
   even when the savings check then skips compaction.
3. Open the existing database read-only and read its freelist: the
   bytes in free pages, which bbolt reports without walking the
   file. The **estimated saving** is those free bytes as a share of
   the file's size.
4. **The fill check.** Read bbolt's statistics for each top-level
   bucket: its leaf pages' bytes in use against bytes allocated. When
   any bucket is under 60% full, skip to the copy (step 11) whatever the
   estimate says: packing moves pages but cannot refill them, and a
   change that shrinks values in place (microfts2's format-6 conversion
   left its C records' pages 6.6% full) leaves pages nearly empty with
   no free pages to show for it. Log the bucket and its fill. A bucket
   of fewer than 256 leaf pages (1 MB) does not count: a tree of a few
   pages cannot be full, and a fresh index's buckets read 38% full.
   The statistics walk every page: about 85 ms on a warm 800 MB index,
   but 16 s cold, which the first start after a reboot would pay. So the
   server records them at shutdown, when the file is warm: an `I` record
   `compact_fill` holding each bucket's fill and the id of the
   transaction that wrote it. The check uses that record when its
   transaction is still the file's latest, so nothing has been written
   since, and walks the pages otherwise (after a crash, or when the record
   is missing).
5. **The savings check.** When the estimated saving is under 5%,
   skip compaction, log why, and proceed with normal startup. The
   threshold was 15% while compaction meant a minute-long copy; pack
   and truncate costs seconds, so it pays at a smaller saving.
6. **The guard.** Packing and truncating writes bbolt's meta page by
   hand, which depends on bbolt's internal layout. It runs only when the
   binary was built with the bbolt version it was last checked against
   (v1.5.0; written against v1.4.3, whose meta layout, freelist rebuild and
   allocation order v1.5.0 keeps) and the meta page carries the expected magic, version and
   page size. Otherwise compaction makes the full copy instead (step 11).
7. **Mark the index dirty** (see [index-durability.md](index-durability.md)), so a crash at
   any later step leads the next start to check the index and rebuild
   it if damaged.
8. **Pack.** Rewrite every key of every top-level bucket with its own
   value, in write transactions of 2,000 keys with no per-commit sync.
   Repeat while a pass lowers the highest live page by at least 1% of
   the file's pages, at most three passes (one pass can move it up:
   a transaction cannot reuse the pages it freed until it commits).
   Then sync.
9. **Lower the high-water mark.** With the database closed, on the
   current meta page (the valid one with the larger transaction id),
   set the freelist to bbolt's "not persisted" value and the page count
   to the highest live page plus one, recompute the meta checksum, and
   sync. bbolt rebuilds a freelist that is not persisted at its next
   open, by scanning the reachable pages, so the freelist needs no
   editing.
10. **Commit, then truncate.** Open the database read-write and commit
   one empty transaction: bbolt rebuilds and saves the freelist and
   writes the other meta slot, so both slots now describe the shorter
   file. Only then truncate the file to the page count, sync, and mark
   the index clean. Truncation comes last so that a crash anywhere
   before it leaves a file whose metas still fit it.
11. **The copy** (when the fill check calls for it, or the guard refuses): copy every key and
   value into a sibling file, every destination bucket filled to 90%
   (bbolt's `Compact` fills pages completely, and a completely full page
   splits on the next write into it; measured 2026-11-05, a copy at 90%
   came out 418 MB against 378 MB at 100%, but regrew 86 MB under the
   same writes against 113 MB), committing in
   transactions of at most 64 MB (a single transaction would hold the
   whole copy's dirty pages in memory until it commits), and rename it
   over the live file atomically when it is smaller.
12. On failure at any step: leave what is in place, remove a partial
    copy, log the error, and continue startup. Compaction is
    best-effort — a failure here must not block service. A failure
    after step 7 leaves the index marked dirty, so the next start
    checks it.
13. Open the database and proceed with normal startup.

The compaction window is single-process: server is not yet
listening, no clients are connected. No write transactions can be
in flight. Read-only is sufficient for the source database.

The index is one bbolt file, `~/.ark/index.db`, holding both
microfts2's and ark's records, so there is one database to compact.

The estimate is close to what packing and truncating reclaims, a
little above it: the free pages left inside the packed region stay in
the file (8,461 pages, about 33 MB, on the 2026-11-04 probe). A copy
also repacks leaves that writes have split to half full, so it can
reclaim slightly more. Logging the estimate beside the result is how
it is checked.

## Why startup, not on-demand

Compaction rewrites every live record. Doing it mid-session would
require quiescing writes, and any open read transaction would pin
the pages packing frees, so it would pack nothing. Startup is the
natural moment: the user has already chosen to restart, nothing
else has the file open, and the savings check keeps the cost to the
startups where it buys something.

## Reporting

Log lines, before the normal `serving on …` line. A skipped copy
names the numbers that decided it:

```
compact: 48.0 MB free of 1.3 GB (3.6%), under the 5% threshold; skipping
```

A compaction that ran reports the estimate, the packing, and the
result:

```
compact: 214.6 MB free of 1.3 GB (16.0%); packing
compact: 2 passes, highest live page 311321 → 277688
compacting ark: 1.3 GB → 1.1 GB (estimated 16.0%, actual 15.4%)
```

A copy names its reason before its result line, either a bucket's fill
or the guard:

```
compact: bucket fts 27.4% full, under the 60% threshold; copying at 90% fill
compact: bbolt v1.5.1, not v1.5.0: copying instead of packing
```

## `auto_compact` in ark.toml

`ark.toml` accepts a top-level `auto_compact = true|false` boolean.
When set, it determines whether `ark serve` runs the compaction step
on startup, *unless* the CLI flag is supplied.

Resolution:

1. If the user supplied `-compact` or `-compact=false` on the
   command line, the flag value wins.
2. Otherwise, use `auto_compact` from ark.toml.
3. If `auto_compact` is not set in the toml, the default is
   `false` — preserves today's opt-in semantics.

The CLI `-compact` flag remains a bool so users can still type the
short form. Distinguishing "user supplied the flag" from "default
zero value" uses `fs.Visit` after `fs.Parse` to enumerate the flags
that were actually set.

`ark.toml` example:

```toml
auto_compact = true
```

**Placement matters.** TOML attaches every key after a `[table]`
header to that table until the next header. `auto_compact` is a
top-level field, so it must appear *before* any `[strategies]`,
`[[source]]`, `[schedule]`, etc. — otherwise the parser silently
reads it as `schedule.auto_compact` (or whatever the most recent
table was) and the value is ignored.

## Out of scope

- Scheduled compaction (cron-style). The toml setting is binary.
- Compaction of any non-index storage (the file tree itself, blob
  files, etc.).
- Online compaction during a running session.

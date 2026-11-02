# `ark serve -compact`

The index file grows monotonically: free pages from deletions and
overwrites are reused for new writes, but the file itself never
shrinks. After months of indexing, reindexing, and removal the
on-disk size drifts well above what the live data needs.

bbolt's `Compact` writes a fresh copy of the database containing
only live data. The result is a defragmented database equivalent
to the original from the caller's perspective.

`ark serve -compact` runs that compaction as a startup step before
the server begins handling requests. When the flag is absent,
startup is unchanged.

## Behavior

When `-compact` is passed (or `auto_compact` is set, below):

1. Acquire the file lock on `~/.ark/` (the same one that prevents
   two `ark serve` instances from running simultaneously). If
   another process holds it, fail with the usual error.
2. Open the existing database read-only and read its freelist: the
   bytes in free pages, which bbolt reports without walking the
   file. The **estimated saving** is those free bytes as a share of
   the file's size.
3. **The savings check.** When the estimated saving is under 15%,
   skip the copy, log why, and proceed with normal startup. Copying
   the whole database costs about a minute on a 1.6 GB index
   (measured 2026-11-02), so the copy is made only when it is
   expected to pay.
4. Otherwise copy every key and value into a sibling file with
   bbolt's `Compact`, committing in transactions of at most 64 MB.
   A single transaction would hold the whole copy's dirty pages in
   memory until it commits, so the peak would track the database's
   size.
5. On success, when the copy is smaller than the original, rename
   it over the live file atomically. The copy has already been paid
   for, so any saving is kept.
6. On failure: leave the original in place, remove the partial
   copy, log the error, and continue startup with the
   uncompacted DB. Compaction is best-effort — a failure here
   must not block service.
7. Open the database and proceed with normal startup.

The compaction window is single-process: server is not yet
listening, no clients are connected. No write transactions can be
in flight. Read-only is sufficient for the source database.

The index is one bbolt file, `~/.ark/index.db`, holding both
microfts2's and ark's records, so there is one database to compact.

The estimate is a lower bound. It counts free pages only, while a
copy also repacks leaves that writes have split to half full, so
the real saving can exceed it. Logging both numbers whenever a copy
runs is how the estimate is checked against what it predicts.

## Why startup, not on-demand

Compaction is non-trivial — it copies every live page. Doing it
mid-session would require quiescing writes and is not worth the
complexity. Startup is the natural moment: the user has already
chosen to restart, and the savings check keeps the cost to the
startups where it buys something.

## Reporting

Log lines, before the normal `serving on …` line. A skipped copy
names the numbers that decided it:

```
compact: 98.0 MB free of 1.6 GB (6.1%), under the 15% threshold; skipping
```

A copy that ran reports the estimate beside the result:

```
compact: 412.0 MB free of 1.9 GB (21.2%); compacting
compacting ark: 1.9 GB → 1.5 GB (estimated 21.2%, actual 23.4%)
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

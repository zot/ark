# Error files

Go layer. Language: Go. Environment: ark server process, `~/.ark`.

Some problems ark finds belong to a person: a value in their notes that ark
cannot read, for instance. Logging them helps nobody, since nobody reads the
server log. An error file is how such a problem reaches a person: a line they
can read, search for, and see disappear once the problem is fixed.

The index is disposable, so the record is a file, not a DB row (Bill,
2026-10-30). `E:` records stay for conditions about the index or the config
(record-formats.md); error files are for problems in a person's own files.

## The files

Errors live in a few shared files in `~/.ark/errors/`: `errors-1.md`,
`errors-2.md`, and so on (Bill, 2026-10-30). The total is expected to be small,
so usually there is one. Each file is plain markdown: a short paragraph at the
top saying what the file is, then one entry per line, entries separated by blank
lines so the markdown chunker makes each its own small chunk rather than one
chunk that grows with the list.

An entry is one `@ark-error:` tag whose value carries all of its context: the
owning subsystem's name, the date the problem was first seen, and the rest.

```
@ark-error: schedule-parsing 2026-10-30 ~/notes/holidays.md @thanksgiving: could not parse "every 4th thursday of novembr"
```

Since an entry is self-contained, which file holds it does not matter. A new
entry goes into the lowest-numbered file holding fewer than a fixed number of
entries, and a new file is started when every file is full. A file left with no
entries is deleted when nothing but its header remains; one that still holds
text a person wrote is kept (Bill, 2026-10-30). The header is a short plain
sentence and should stay one: an older file whose header no longer matches the
current wording outlives its last entry, which is harmless.

## Editing in place

Ark adds and removes entries in place with simple-dom, so every other byte of a
file stays as it was: a note a person writes in an error file survives. Each
entry is a node whose fields are the subsystem, the date and the rest, cut from
the line by a stencil. A line that looks like an entry but does not fit is left
alone and reported rather than dropped. Every write is read back: after an edit
the file is parsed again and the edit must be there as intended.

## Ownership

The first word of the value names the subsystem that owns the entry. A
subsystem adds and removes only entries carrying its own name, so several can
share the files without touching each other's.

Each subsystem keeps its entries **re-derived, never dismissed**, the same rule
as `E:` conditions (config-tracking.md): it keeps an entry while the problem
exists and removes it once it does not. A person never needs to delete one, and
one deleted by hand comes back while the problem persists. A problem that
persists keeps its entry and its first-seen date; matching ignores the date.

Owners today: `schedule-parsing` (scheduling.md, "Schedule parse errors").

## The cache

The server reads every error file once, on first use, and keeps them parsed for
its lifetime (Bill, 2026-10-30). Edits go to the cache and are written through
to disk. The DB actor owns the cache; only the disk writes run off it.

A file can also change on disk without the server: a person edits it, or a
checkout restores it. When indexing sees an error file change, the server
re-reads it, unless its content is exactly what the server last wrote there, in
which case the event is the server's own write and the cache already holds it.

## Indexing and search

`errors/**/*.md` is part of the `~/.ark` source's default include list, and
error files are not excluded from search: finding them is the point. An
existing `ark.toml` that lists its own `~/.ark` source include patterns must
add the pattern by hand.

## Status

`ark status` lists the entries, one line per entry with its value, under a
count. It reads `~/.ark/errors/` directly rather than the index or a server, so
it reports errors with or without a server and with a cold or rebuilt index.
An empty or missing directory prints nothing.

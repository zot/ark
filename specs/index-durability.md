# Index durability

ark's index is derived data. The files on disk are the record, and the index
can always be rebuilt from them (the Heirloom Database principle). This spec
trades the index's per-commit disk syncs for speed, and adds what that trade
needs: a clean shutdown that leaves the index on disk, and an automatic
recovery when a crash leaves it damaged.

## Why the index does not sync each commit

A bbolt write transaction syncs the file to disk when it commits. Measured
2026-11-02, one small write transaction cost 0.77 ms on the Steam Deck and
17.5 ms on the Windows test VM, against about 0.005 ms per write inside a
shared transaction. On Windows, indexing a single file took several such
commits, and a first index of a few thousand files crawled at about half a
file a second. So the index is opened with bbolt's `NoSync`: commits reach
the operating system's file cache and are written to disk when it chooses.

This does not risk the index on a commanded shutdown. bbolt writes a
transaction's data pages before its meta page, and an orderly shutdown,
Windows' included, writes the file cache to disk. Whenever ark stops, even
killed mid-commit, the disk then holds the last committed state or the one
before it, never a mix. What `NoSync` does risk is a power cut or a crash of
the operating system, when unwritten pages can reach the disk out of order and
leave the index damaged.

## Shutting down

Closing the database syncs the index to disk before closing it, so a clean
stop leaves nothing waiting in the cache. A server stops this way on
`ark stop`, on Ctrl+C, and on the operating system's shutdown, logoff or
window-close events, which Go delivers as SIGTERM on every platform.

The index is closed first. A graceful shutdown answers every new request on
the socket with 503 while it drains, syncs and closes the index and marks it
clean, and releases the socket only then, so the socket going away means the
index has been released. After that it gives the UI engine its bounded time
to stop. `ark stop` polls for that release, and its wait is the drain limit
below plus a margin for syncing and closing, so a graceful stop is not killed
mid-drain on Linux. When the UI's own shutdown came first, it could use up
`ark stop`'s then five-second wait and the server was killed before the index
was closed, leaving the state `dirty` after a stop that looked clean (found
2026-11-02, the first live `ark stop` after this spec landed). Until
2026-11-11 the socket was released first, so `ark stop` reported a server
stopped while it was still closing the index. The shutdown logs each step and
how long it took, and the result of closing the index.

A shutdown does not wait for indexing to finish (Bill, 2026-11-02: a program
that holds up a machine's shutdown is a nuisance when you are in a hurry to
leave). Writes still queued are abandoned, a write already running finishes
its transaction, and the index is synced and closed; whatever was not
indexed is indexed at the next start. A write that finishes after the close
reports into the stopped actor and is dropped. Until 2026-11-02 it crashed
the process instead, mid-shutdown, whenever indexing was busy, because the
close cleared the actor's handle.

### Draining background work

Closing does wait for work that is **already running**, and starts none
(DECIDED, Bill, 2026-11-11). Several kinds of work run off the DB actor
against the index: the write goroutine, each file scan's preparation, the
reconcile walk, the schedule error pass, and the embedding pass. Closing the
index under one of them is a data race, and the race detector caught the
embedding pass reaching the index after the close had begun (2026-11-09).

So every such worker is started on the actor through one spawn point, which
counts it by kind and refuses it once closing has begun; each worker reports
its end back to the actor. Closing first marks the database closing, which
abandons the writes still queued (as above) and refuses new workers, then
waits on the actor for the count to reach zero, and only then stops the
actor and syncs the index. A reconcile walk that ends during the drain
applies nothing, since its results would only start more work (found
2026-11-11, the first live stop: the apply re-watched some 3,500
directories after the watcher had closed, logging each). A file scan never
waits on a slot through a close either: slots are released after each scan's
store, and closing drops the stores, so a scan still waiting gives up and a
prepared one releases its slot itself (found on the second live stop the same
day, when 31 waiting scans ran the drain out to its limit). The embedding
pass can run for minutes, so it
checks between batches and between files whether closing has begun, and
stops there.

A write refused because closing has begun is reported to whoever asked for
it, so a caller waiting on its own write returns an error ("the database is
closing") instead of waiting for good. Until 2026-11-11 a dropped write left
such a caller, the find-connections document writer among them, blocked for
the life of the process.

The wait is bounded at 45 seconds. If work is still running then, closing
goes ahead anyway and logs each kind of worker it left running and how many,
so an overrun names its cause.

## The state file

A small file beside the index, `index-state`, records whether the index was
left in a known-good state. It always exists once written, and only its
contents change: `dirty` or `clean`. Changing a file's contents needs only that
file synced, while creating or deleting a file changes its directory, which
needs a separate sync that Windows does not offer an ordinary program.

- **Before the index is opened for writing**, `dirty` is written and synced, so
  it is on disk before any unsynced index write can be.
- **After a clean close**, once the index has been synced, `clean` is written.
  It needs no sync: if a crash loses it, the next start sees `dirty` and runs a
  check it did not need, which costs time and is never wrong.
- **No state file** means clean: a fresh install, or an index written before
  this spec, when every commit was synced.

## Checking and recovering

When the state is `dirty`, the last session did not close cleanly, and before
the index is used, and before startup compaction reads it, ark checks it.

The check runs in a child process, `ark _check-index PATH`, because bbolt
reports some damage by panicking in a goroutine of its own, which the caller
cannot recover; run in-process, a damaged index would crash ark at every start.
Measured 2026-11-02 on a 1.2 GB index: about 340 ms with the file in the page
cache, and a smashed page header was caught. The check verifies the index's
structure, not every value in it.

The child reports one of three outcomes:

- **Sound** (exit 0): the state becomes `clean` and startup continues.
- **Busy** (exit 3): another process holds the index. A running server keeps
  the state `dirty` for as long as it runs, so a dirty state with the index
  locked is normal and says nothing about damage. Nothing is changed, and the
  open proceeds, waiting for or failing on the lock as before. A check that
  cannot be started at all is treated the same way: it is evidence of nothing.
- **Damaged** (any other exit, a panic included): the index file is moved aside
  to `index.db.corrupt`, replacing any earlier one, the event is logged, and a
  new empty index is created from the existing `ark.toml`. Startup then indexes
  every file again, and embeddings regenerate, as after `ark rebuild`. No
  question is asked (Bill, 2026-11-02): the index is derived, so rebuilding it
  loses nothing but time.

## An index in another format

An index written by an ark that uses a different index format cannot be read
(microfts2 refuses it rather than mis-read it). Opening one fails with a
message that names the index file, both formats, and what to do:

- **Older** (the usual case, after an upgrade): the files are untouched, and
  `ark rebuild` builds a new index from them. The message does not mention
  stopping a server: the format is read only after bbolt's file lock is taken,
  so no server can be holding that index when it appears (and `ark rebuild`
  refuses on its own if one answers).
- **Newer** (after a downgrade): `ark update` brings the program forward.
  Rebuilding would throw away a newer index to suit an older program.

**Nothing is rebuilt automatically** (Bill, 2026-11-03), unlike a damaged
index. A rebuild re-reads every file and can take a long time on a large
corpus, so starting one because an upgrade landed would surprise the user. A
damaged index is different: it cannot be used at all, while an older-format
one only needs the user to choose when to spend the time.

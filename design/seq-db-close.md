# Sequence: closing the database drains background work
**Requirements:** R3869, R3870, R3871, R3872, R3873, R3875, R3876, R3877

Closing waits for work already running against the index and starts none
([specs/index-durability.md](../specs/index-durability.md), "Draining background work"). Workers are
counted at one spawn point on the DB actor; the close waits, bounded, for the
count to reach zero while the actor still runs, so a worker can post its
results back.

```
1. DB.Close (once, R3779)
  │
  ├── 1.1. drain: Sync on the DB actor → beginClose
  │     ├── 1.1.1. close closeSignal (Closing() true from any goroutine);
  │     │         abandon the writes still queued
  │     └── 1.1.2. no worker running → drain done at once;
  │               else register a drain waiter
  ├── 1.2. wait for the waiter, or the drain limit (45 s, R3871)
  │     └── 1.2.1. limit reached: read outstandingWork on the actor and log
  │               each kind still running and how many; go on regardless
  └── 1.3. stop the actor (keep the handle, R3780), record fill, sync,
            close the index, mark it clean

2. DB.spawn(kind, fn) — on the DB actor (R3870)
  │
  ├── 2.1. closing → refuse: fn never runs, the caller is told
  ├── 2.2. workers[kind]++, then run fn on its own goroutine
  └── 2.3. fn returns → post workerDone(kind) to the actor
        └── 2.3.1. workers[kind]--; closing and none left → release
                  the drain waiters (1.1.2)

3. Server.gracefulShutdown (R3873, R3875)
  │
  ├── 3.1. latch shuttingDown: every new request on the socket gets 503
  ├── 3.2. stop the scheduler, close the watcher
  ├── 3.3. DB.Close (1) — the socket still accepts, answering 503
  ├── 3.4. close the listener: the socket's release now means the
  │         index is released, which `ark stop` polls for (R3874)
  └── 3.5. shut down the UI engine, exit 0

4. the embedding pass, between tag batches, files and chunk batches (R3872)
  │
  └── 4.1. DB.Closing() → stop the pass where it stands

5. a reconcile walk ends (launchReconcileWalk, on the DB actor) (R3876)
  │
  └── 5.1. DB.Closing() → discard the walk: no apply, no refresh

6. a file scan under close (runScanBounded, finishFileScan) (R3877)
  │
  ├── 6.1. still waiting for a slot → give up, run nothing
  └── 6.2. prepared, store not yet queued → release the slot, queue nothing
```

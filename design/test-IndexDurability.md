# Test Design: IndexDurability
**Source:** crc-DB.md

## Test: open marks dirty without syncs, close syncs and marks clean
**Purpose:** the index is opened with NoSync, `index-state` reads `dirty` while it is open, and `clean` after Close.
**Input:** an initialized database; Open, then Close.
**Expected:** NoSync on after Open; state `dirty` while open; `clean` after Close.
**Refs:** crc-DB.md
**Code:** indexstate_test.go
**Alarm:** 1
**Fire alarm:** drop the NoSync line from OpenWithTimeout, the state a first draft of this change was actually in (the line landed after another open in db.go); the test goes red with "index opened without NoSync".
**Inject:** db.go:OpenWithTimeout
@alarm-hash: 44eea3531966cb97
**Pulled:** 2026-11-11 — re-pulled after OpenWithTimeout gained closeSignal (#229), delegated in a worktree at fbd9374: the NoSync line removed, "index opened without NoSync"; restored clean *Earlier —* 2026-11-03 — rang — NoSync line removed from OpenWithTimeout: "index opened without NoSync"; restored clean. Re-pulled after #205 changed the open-failure line in the same function *Earlier —* 2026-11-02 — rang — NoSync line removed from OpenWithTimeout: "index opened without NoSync"; restored clean

## Test: close records clean
**Purpose:** a clean close is recorded, or every later start would pay for a check.
**Input:** the lifecycle test's Close.
**Expected:** state `clean`.
**Refs:** crc-DB.md
**Code:** indexstate_test.go
**Alarm:** 2
**Fire alarm:** return from close without writing `clean`; the state after close stays `dirty` and the test goes red.
**Inject:** db.go:close
@alarm-hash: 69c0286f1adb6022
**Pulled:** 2026-11-11 — re-pulled after close gained the drain (#229), delegated in a worktree at fbd9374: close returning nil instead of markIndexClean, "state after close = dirty, want clean" and TestCloseWithWriteInFlight red too; restored clean *Earlier —* 2026-11-05 — 2026-11-05 — rang — re-pulled (left stale by #220): close returns before markIndexClean, TestIndexStateLifecycle red, `state after close = "dirty", want "clean"`, and TestCloseWithWriteInFlight red; restored clean *Earlier —* 2026-11-02 — rang (re-pulled at the new site, close, after Close became a once-only wrapper) — close returns without writing clean: `state after close = "dirty", want "clean"`; restored clean *Earlier —* 2026-11-02 — rang — Close returns without writing clean: `state after close = "dirty", want "clean"`; restored clean

## Test: a busy check touches nothing
**Purpose:** a dirty state with the index locked is a running server's normal state, so a busy check must never move the index aside.
**Input:** a dirty state, the check stubbed to exit 3.
**Expected:** state still `dirty`, no `index.db.corrupt`, the index file unchanged.
**Refs:** crc-DB.md
**Code:** indexstate_test.go
**Alarm:** 3
**Fire alarm:** drop the busy case so exit 3 falls through to the damaged path; the index is moved aside and the test goes red with "index was moved aside".
**Inject:** indexstate.go:EnsureIndexSound
@alarm-hash: e02f13a08d09164a
**Pulled:** 2026-11-02 — rang — busy case dropped, exit 3 falls to the damaged path and the index is rebuilt: `busy changes nothing: state = "clean", want "dirty"`; restored clean

## Test: a check that cannot start touches nothing
**Purpose:** failing to run the check is evidence of nothing, so it must not quarantine the index either.
**Input:** a dirty state, the check stubbed as not started.
**Expected:** as the busy test.
**Refs:** crc-DB.md
**Code:** indexstate_test.go
**Alarm:** 4
**Fire alarm:** drop the not-started case; the stub's exit 0 is then read as sound and the state becomes `clean`, and the test goes red on the state.
**Inject:** indexstate.go:EnsureIndexSound
@alarm-hash: e02f13a08d09164a
**Pulled:** 2026-11-02 — rang — not-started case disabled (`case false && !started`), the stub exit 0 read as sound: `unstarted changes nothing: state = "clean", want "dirty"`; restored clean

## Test: no state file means no check
**Purpose:** fresh installs and indexes from before this change, whose commits were all synced, are not checked.
**Input:** an initialized database with `index-state` removed; the check stubbed to report damage.
**Expected:** the check is never called.
**Refs:** crc-DB.md
**Code:** indexstate_test.go
**Alarm:** 5
**Fire alarm:** read a missing state file as dirty; the check runs (and the stub's damage verdict rebuilds the index), and the test goes red with "checked 1 times with no state file".
**Inject:** indexstate.go:readIndexState
@alarm-hash: aa5be7ddc4aca15e
**Pulled:** 2026-11-02 — rang — a missing state file read as dirty: "checked 1 times with no state file, want 0"; restored clean

## Test: a damaged index is moved aside and rebuilt
**Purpose:** a failed check keeps the damaged file as `index.db.corrupt` and leaves a new, openable, empty index and a clean state.
**Input:** a dirty state, the check stubbed to exit 1.
**Expected:** `index.db.corrupt` exists, state `clean`, Open succeeds.
**Refs:** crc-DB.md
**Code:** indexstate_test.go
**Alarm:** 6
**Fire alarm:** skip the Init after the rename; Open then creates a bare index with no stored config, and the test goes red when the reopen fails or the state is wrong.
**Inject:** indexstate.go:EnsureIndexSound
@alarm-hash: e02f13a08d09164a
**Pulled:** 2026-11-02 — rang — Init skipped after the quarantine: "rebuilt index does not open: open microfts2: …"; restored clean

## Test: the checker tells sound, busy and damaged apart
**Purpose:** `CheckIndexFile` exits 0 on a sound index, 3 on one another process holds, and 1 on a file that is not a valid index.
**Input:** an initialized index; the same index held by a second bbolt open; 8 KB of zeros.
**Expected:** 0, 3, 1.
**Refs:** crc-DB.md
**Code:** indexstate_test.go
**Alarm:** 7
**Fire alarm:** drop the lock-timeout branch, so a held index reports damage; the held case comes back 1 and the test goes red with "want 3".
**Inject:** indexstate.go:CheckIndexFile
@alarm-hash: 8cba455841a790da
**Pulled:** 2026-11-02 — rang — lock-timeout branch disabled: "index held by another open: exit 1, want 3"; restored clean

## Test: closing with a write still running
**Purpose:** a write that finishes after Close reports into the stopped actor and is dropped, without crashing, and the close still records `clean`; Close called twice returns the same result.
**Input:** an opened database with a 100 ms drain limit, so the held write outlives the drain (R3871); a write job started and held open; Close twice; then the write released.
**Expected:** both Closes return nil, no panic when the write finishes, state `clean`.
**Refs:** crc-DB.md
**Code:** indexstate_test.go
**Alarm:** 8
**Fire alarm:** clear `db.svc` after stopping it in close, the 2026-11-02 bug; the late write's completion post dereferences nil and the test binary dies with "write actor: panic: … nil pointer dereference … SIGSEGV", the same crash a rebuild hit on SIGTERM.
**Inject:** db.go:close
@alarm-hash: 69c0286f1adb6022
**Pulled:** 2026-11-11 — re-pulled after close gained the drain (#229), delegated in a worktree at fbd9374: db.svc = nil after stop, past a 100 ms drain limit the late write post died with "write actor: panic ... nil pointer dereference" in ChanSvc.post and SIGSEGV, the designed red; restored clean *Earlier —* 2026-11-05 — 2026-11-05 — rang — re-pulled (left stale by #220): `db.svc = nil` after stop in close, the test binary died with `write actor: panic: runtime error: invalid memory address or nil pointer dereference` and SIGSEGV in ChanSvc.post, the designed red; restored clean *Earlier —* 2026-11-02 — rang — `db.svc = nil` restored after stop: the test binary died with "write actor: panic: runtime error: invalid memory address or nil pointer dereference … SIGSEGV", the crash a SIGTERMed rebuild hit; restored clean

## Test: an index in another format says what to do
**Purpose:** R3784, R3785: microfts2's format refusal becomes a message naming the index file, both formats and the remedy (`ark rebuild` for an older index, with no mention of `ark stop`, `ark update` for a newer one, rebuild for a format that is not a number), the refusal stays reachable with `errors.As`, and any other open failure is wrapped as before
**Input:** `openIndexError` with a `*microfts2.FormatVersionError` storing "2", "4" and "x" against "3", and with a plain error
**Expected:** each message holds the path, the formats and its own remedy and not the other's; the plain error reads `open microfts2: timeout`
**Refs:** crc-DB.md, R3784, R3785
**Code:** index_format_test.go
Both open sites (`OpenWithTimeout`, `ReadStoredConfig`) call `openIndexError`; the message was first seen live on `windows-gpu` 2026-11-03, before the fix, as the raw microfts2 text.
**Alarm:** 9
**Fire alarm:** make `openIndexError` wrap every error as `open microfts2: %w`, the code before this change; red names the older and newer cases as lacking their remedy
**Inject:** db.go:openIndexError
@alarm-hash: 4af2d07899c5a703
**Pulled:** 2026-11-03 — rang: `older: message lacks "C:\Users\zot\.ark\index.db"`, `"older ark"`, `"index format 2"`; restore diff empty. Re-pulled after the `ark stop` clause was dropped; restoring that clause also goes red, `older: message should not say "ark stop"` *Earlier —* 2026-11-03 — rang: `older: message lacks "C:\Users\zot\.ark\index.db"`, `"older ark"`, `"index format 2"`; restore diff empty

# Test Design: DB.Add paths
**Source:** crc-DB.md

Covers the two path rules `DB.Add` owns: a relative argument is indexed under
its absolute path (R3403), and adding a file that is already indexed succeeds
without change (R73).

## Test: a relative path is indexed under its absolute path
**Purpose:** the local-dispatch case frictionless reported on 2026-11-19. With
no server running, `ark add requests/foo.md` found the file but keyed the index
by the relative string, so a fetch by absolute path said "not indexed".
**Input:** a real index whose one source is a temp dir; write `probe.md` there;
`t.Chdir` into the dir; `db.Add([]string{"probe.md"}, "")`.
**Expected:** no error, and `IsIndexed(<dir>/probe.md)` is true.
**Refs:** crc-DB.md
**Code:** add_relative_test.go
**Alarm:** 1
**Fire alarm:** delete the absolutizing block at the top of the `DB.Add` loop
(the pre-fix code). The file is then indexed under `probe.md` and the test
fails with "relative add did not index the file under its absolute path".
**Inject:** db.go:DB.Add
@alarm-hash: 58218ceb1aab1634
**Pulled:** 2026-11-19 — 2026-11-19 — rang: "relative add did not index the file under its absolute path"; the re-add test stayed green.

## Test: re-adding an indexed file is a no-op
**Purpose:** before the fix the single-file branch returned microfts2's
ErrAlreadyIndexed, which the server reported as a 500, while the directory
walk already skipped indexed files.
**Input:** a real index as above; write `twice.md` in the source;
`db.Add` it twice by absolute path.
**Expected:** both calls return nil, and the file is indexed.
**Refs:** crc-DB.md
**Code:** add_relative_test.go
**Alarm:** 2
**Fire alarm:** drop the `!errors.Is(err, microfts2.ErrAlreadyIndexed)` clause
from the single-file `AddFile` check in `DB.Add`. The second add then fails
with "add #2: fts add …: file already indexed".
**Inject:** db.go:DB.Add
@alarm-hash: 58218ceb1aab1634
**Pulled:** 2026-11-19 — 2026-11-19 — rang: "add #2: fts add …: file already indexed"; the relative-path test stayed green.

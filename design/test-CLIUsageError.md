# Test Design: CLI usage errors
**Source:** crc-CLITree.md

Covers R2926 and R2927 for usage errors: a bad flag on any urfave-routed
command prints `error: <msg>` and exits 1. urfave v3 hands a flag-parse
failure to `ExitErrHandler` only through a command's `OnUsageError`, so
`installUsageErrors` gives every node one.

## Test: a bad flag exits 1 with the ark error shape, at every depth
**Purpose:** the defect found 2026-11-20. With no `OnUsageError`, urfave
printed "Incorrect Usage:" plus help and returned the error past
`ExitErrHandler`; `main` discarded it and the process exited 0. The ark
app's Add Source form failed silently that way.
**Input:** run `main()` in a child copy of the test binary (it exits), with
`--dir` set to a temp dir, for four argument lists: a bad flag on the root,
on `config`, on `config add-source` (`--strategy`, the app's real call), and
on `message inbox`.
**Expected:** each exits 1, prints `error: flag provided but not defined`,
and prints no "Incorrect Usage".
**Refs:** crc-CLITree.md
**Code:** cmd/ark/usage_error_test.go
**Alarm:** 1
**Fire alarm:** restore the defect: delete the `installUsageErrors(root)`
call and go back to discarding `root.Run`'s result. Every case then exits 0
with urfave's "Incorrect Usage" and the test fails on the exit code. The
`main` fallback alone (the walk deleted, the fallback kept) would still fail
the test on the leaked "Incorrect Usage"; the fallback guards a path no input
reaches today, so no alarm proves it.
**Inject:** cmd/ark/main.go:main
@alarm-hash: 0c163f76133af7de
**Pulled:** 2026-11-20 — 2026-11-20 — rang: all four cases exit <nil> (0), want 1. Walk deleted with the main fallback kept: all four fail on "urfave's default rendering leaked".

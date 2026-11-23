# Test Design: DirLink
**Source:** crc-DirLink.md

Pure filesystem logic over a temp dir — no server, no DB. The refusal is the
property that is invisible when violated: a helper that deletes a real
directory reports success and destroys data.

## Test: refuse to remove a real directory
**Purpose:** RemoveDirLink deletes only a link, never a real directory at the destination (R3454)
**Input:** a temp dir with a real (non-link) subdirectory `dst/` holding a file
**Expected:** RemoveDirLink("dst") returns an error, and both `dst/` and its file still exist
**Refs:** crc-DirLink.md
**Code:** dirlink_test.go
**Alarm:** 1
**Fire alarm:** drop the is-a-real-directory guard so RemoveDirLink calls os.RemoveAll unconditionally; the test goes red because the real dir and its file vanish (and, before the guard, the assertion that the file survives fails)
**Inject:** dirlink.go:RemoveDirLink

## Test: recognize an already-owned link (idempotent)
**Purpose:** IsOurLink / MakeDirLink treat a re-link to the same target as a no-op, not an error (R3455)
**Input:** MakeDirLink(link, target) once, then again with the same target
**Expected:** the second call succeeds, the link still resolves to target, and it was not recreated (no error, target unchanged)
**Refs:** crc-DirLink.md
**Code:** dirlink_test.go
**Alarm:** 2
**Fire alarm:** make IsOurLink always return false so MakeDirLink re-creates over an existing link; the test goes red when the second call errors on an existing path (or churns the link)
**Inject:** dirlink.go:IsOurLink
@alarm-hash: d8b3a4ef33a871a6
**Pulled:** 2026-11-23 — rang on the direct assertion only: with IsOurLink returning false, TestMakeDirLinkIdempotent went red at `IsOurLink should recognize the link it created`. The second MakeDirLink did not error and the readlink comparison did not object: on Unix it removed and re-made the link with the same target, so the churn half of this alarm cannot see the defect. Restored, green

## Test: make and read a directory link
**Purpose:** happy path — MakeDirLink creates a link readable through to the target (R3453)
**Input:** a target dir with a marker file; MakeDirLink(link, target)
**Expected:** reading `link/marker` returns the target's content; os.Readlink(link) reports the target
**Refs:** crc-DirLink.md
**Code:** dirlink_test.go

## Test: recognize a relative link by its own directory
**Purpose:** IsOurLink reads a relative target against the link's directory, not the working directory, so an applink activation link (`lua/demo` → `../apps/demo`) counts as ours and uninstall removes it (R4002)
**Input:** `apps/demo/` and `lua/demo` → `../apps/demo` (a relative symlink) under a temp dir, with the process working directory elsewhere; a second relative link to a different directory
**Expected:** IsOurLink(`lua/demo`, `apps/demo`) is true; IsOurLink against the other directory is false
**Refs:** crc-DirLink.md, crc-Uninstaller.md
**Code:** dirlink_test.go
**Alarm:** 3
**Fire alarm:** restore the old resolution, `filepath.Abs(dest)` (relative to the working directory); red: `IsOurLink does not recognize a relative activation link`. The uninstall plan test goes red with it (`our link …/lua/demo is not planned`), since its fixture now activates through applink
**Inject:** dirlink.go:IsOurLink
@alarm-hash: d8b3a4ef33a871a6
**Pulled:** 2026-11-23 — rang: removing the join to the link directory turned TestIsOurLinkRelativeTarget red (`IsOurLink does not recognize a relative activation link`), and with it TestUninstallPlanKeepsWhatTheUserMade (`our link …/lua/demo is not planned`), TestUninstallRunLeavesTheData (`…/lua/demo survived the uninstall`) and TestRefreshActivatesOnlyNewApps; restored, green

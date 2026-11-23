# Test Design: Checkpoint
**Source:** crc-Checkpoint.md

The checkpoint behavior itself is Frictionless's and is tested in its
`checkpoint` package against the real fossil binary. These tests cover only
ark's wiring: that `ark ui checkpoint` reaches the package with ark's apps
directory and its refresh hook, and that the hook's request is the one
app-console listens for. They run the real package and real fossil in a
`t.TempDir()` ark home (skip when `checkpoint.Find` finds no fossil), with a
stub HTTP server on the home's `ark.sock` standing in for `ark serve`.

## Test: a verb runs on the app under the ark home's apps directory
**Purpose:** R3997 — uiCheckpoint hands the package `<arkDir>/apps`.
**Input:** ark home with `apps/demo/file.txt`; run `save demo first`.
**Expected:** no error; `apps/demo/checkpoint.fossil` exists; output says
`Created checkpoint: first`.
**Refs:** crc-Checkpoint.md
**Code:** cmd/ark/checkpoint_test.go
**Alarm:** 1
**Fire alarm:** pass `arkDir` itself as the apps directory (drop the `apps`
segment). Red: `app not found: demo`.
**Inject:** cmd/ark/checkpoint.go:uiCheckpoint
@alarm-hash: ae89a5d3173a892c
**Pulled:** 2026-11-23 — rang: `save: app not found: demo` (apps dir passed as `filepath.Join(arkDir)`)

## Test: a changing verb fires the refresh hook, a reading verb does not
**Purpose:** R3998 — uiCheckpoint passes notifyCheckpointChange as onChange.
**Input:** the home above with the stub server; run `save demo first`,
then `count demo`.
**Expected:** exactly one request reaches the stub, after the save; the
count adds none.
**Refs:** crc-Checkpoint.md
**Code:** cmd/ark/checkpoint_test.go
**Alarm:** 2
**Fire alarm:** pass `nil` for onChange. Red: `save sent 0 refresh
requests, want 1`.
**Inject:** cmd/ark/checkpoint.go:uiCheckpoint
@alarm-hash: ae89a5d3173a892c
**Pulled:** 2026-11-23 — rang: `save sent 0 refresh requests, want 1` (onChange passed as nil)

## Test: the refresh request is the one app-console listens for
**Purpose:** R3998 — the hook posts the reset Lua to `/api/ui_run`.
**Input:** the stub server; call notifyCheckpointChange.
**Expected:** one `POST /api/ui_run` whose JSON `code` is
`if appConsole then appConsole._checkpointsTime = 0 end`.
**Refs:** crc-Checkpoint.md
**Code:** cmd/ark/checkpoint_test.go
**Alarm:** 3
**Fire alarm:** post to `/api/ui_status` instead. Red: the recorded request
names the wrong path.
**Inject:** cmd/ark/checkpoint.go:notifyCheckpointChange
@alarm-hash: c872a3e8befa9a26
**Pulled:** 2026-11-23 — rang: recorded path `/api/ui_status`, want `/api/ui_run`

## Test: no server, no error
**Purpose:** R3998 — the hook is best effort and never fails a verb.
**Input:** ark home with no `ark.sock`; run `save demo first`.
**Expected:** no error, the checkpoint is saved.
**Refs:** crc-Checkpoint.md
**Code:** cmd/ark/checkpoint_test.go

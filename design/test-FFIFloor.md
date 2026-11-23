# Test Design: the libffi binding keeps its argument types alive
**Source:** crc-LlamaLibs.md

The bug lives in a dependency, so the test drives the dependency directly:
it prepares call descriptors the way yzma's library load does, while another
goroutine keeps the collector marking. `gccheckmark` is read at process start,
so the test re-runs itself as a child with it set. A test of the version string
would pass a fork or a regression the version does not show; this one fails on
the behavior.

## Test: preparing calls during a collection loses nothing
**Purpose:** a libffi call descriptor prepared while the collector marks keeps its argument-type array
**Input:** a child process with `GODEBUG=gccheckmark=1` and `GOGC=5`; 20000 `Lib.Prep` calls for libc's `memcpy` (four arguments), the newest 5000 held, while a goroutine allocates 4 KB buffers
**Expected:** the child exits 0 with no `fatal error`
**Refs:** crc-LlamaLibs.md, R3881
**Code:** ffi_floor_test.go
**Alarm:** 1
**Fire alarm:** force ffi v0.6.0 with a `replace github.com/jupiterrider/ffi => github.com/jupiterrider/ffi v0.6.0` line in go.mod (with its go.sum lines). Lowering the `require` no longer reaches the property: yzma v1.29.0 and later require v0.8.0 themselves, so minimal version selection lifts any lower requirement back to it. Red: "lost an argument-type array ... fatal error: checkmark found unmarked object"
**Inject:** go.mod
**Pulled:** 2026-11-23 — rang 3 of 3 with the `replace` to v0.6.0 (`go list -m` showed `v0.8.0 => v0.6.0`): `lost an argument-type array ... fatal error: checkmark found unmarked object`. Measured the same day: lowering the `require` to v0.6.0 instead resolves to v0.8.0 and the test stays green, so that injection no longer reaches the property *Earlier —* 2026-11-11 — rang 3 of 3: with go.mod requiring ffi v0.6.0, "lost an argument-type array ... exit status 2: fatal error: checkmark found unmarked object" in 0.02-0.03s; green again after restoring v0.8.0

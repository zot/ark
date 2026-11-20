# ArkOp
**Requirements:** R3992, R3993, R3994, R3995, R3996

The ark app's door to the server. A host operation, `ui.arkOp`, that serves
one request through the server's own route table in-process, so the app
reaches every server operation without spawning the ark binary or opening a
socket. The handlers are the ones the CLI's proxy reaches, so the semantics
are the CLI's.

## Knows
- arkOpName: "arkOp", the `ui` field the operation is installed as
- the server's mux (`Server.uiMux`), the same one the CLI's socket and the
  event pump's in-process `/wait` call reach

## Does
- registerArkOp: called from `registerLuaFunctions`, so once per UI runtime
  (startup, and after a reload builds a new runtime). Registers a flib
  `OnSessionSetup` hook whose body calls `rig.DefineHostOp(arkOpName, 0, ...)`,
  so every session the runtime creates has the operation (R3992). Deadline 0:
  a route runs to completion, as for a CLI call (R3996). Order matters:
  `Serve` creates the mux and assigns `uiMux` before `startUIEngine`, which
  runs `registerLuaFunctions`; routes are added afterwards. Found 2026-11-20
  live, when the mux was still created after the engine and `registerArkOp`
  returned on a nil `uiMux` without a word. It now logs if that recurs.
- arkOp (the HostOp): on the executor, reads `method` and `path` (strings, or
  the call fails) and the optional `body` table, converted with `cli.LuaToGo`
  and encoded as JSON, then returns the work that serves the request (R3993).
- serveInProcess: builds the request with the work's context, serves it
  through the handler into an `inProcessRecorder`, and maps the reply: a 2xx
  JSON body decoded into plain values (maps, slices, strings, numbers,
  booleans) and nil for an empty body (R3994); any other status an error
  naming the method, path and status with the reply's text (R3995). Decoding
  into plain values matters because ui-engine's `GoToLua` turns a Go struct
  into its `%v` string.

## Collaborators
- Server: owns `uiMux` and `uiRuntime`; `registerLuaFunctions` calls
  registerArkOp
- flib.Runtime: `OnSessionSetup` runs the hook on each session's executor
- ui-engine LuaRig / HostOp: `DefineHostOp` installs `ui.arkOp`; the result
  goes to Lua through `GoToLua`
- inProcessRecorder (LuhmannEvents): the minimal ResponseWriter shared with
  the event pump's in-process `/wait` call

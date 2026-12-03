# Frictionless coherency

On 2026-11-18 and 19, Frictionless and ui-engine lifted out several pieces that
ark either shares or can now drop, and sent two messages asking ark to take them
up: `ark-coherency-checkpoint` (a shared checkpoint package, and an async form for
`arkCmd`) and `ark-execasync` (`ui.exec` is deprecated, and ark's app is its last
caller). Both were acknowledged the same day. This carve holds the work they
asked for.

Nothing here is released yet. As of 2026-11-19, ui-engine is 5 commits past
v0.23.1 and Frictionless 4 past v0.32.1 (their count), both unpushed. ark's
`go.work` build already compiles against them, and its `go.mod` does not.

Opened by Bill, 2026-11-19.

## Status

- [x] <a id="1"></a> ~~**Item 1 — take the released Frictionless and ui-engine.**~~ **DISCHARGED (7905fa4, 2026-11-20.)** frictionless v0.33.0, ui-engine v0.24.0 and microfts2 v0.8.0 in go.mod; `GOWORK=off` builds.
      Waits on their releases. Gates ark's own release, not the work below. See Item 1.
- [x] <a id="2"></a> ~~**Item 2 — use the shared checkpoint package and delete ark's copy.**~~ **LANDED (2026-11-23 — `#265`.)**
      `/mini-spec`. Buildable now through `go.work`; releasable after Item 1. See Item 2.
- [x] <a id="3"></a> ~~**Item 3 — decide how the `arkCmd` sites leave `ui.exec`.**~~ **DECIDED (Bill, 2026-11-20.)**
      `ui.execAsync` now, host ops later. See Item 3's decisions.
- **Item 4 — move the `arkCmd` sites.** **SPLIT (Bill, 2026-11-20.)** No checkbox: the
      subparts carry the state.
  - [x] ~~**4.1 — move every `ui.exec` call to `ui.execAsync`.**~~ **CONFIRMED (Bill, 2026-11-20.)** **COMMITTED (78b3dc5.)**
        All 24 calls in `apps/ark/app.lua` now go through one door, `arkExec` (`arkCmd`, `arkJSON`,
        `arkSeq` sit on it), with sequences chained; no `ui.exec(` is left under `apps/ark/`. Checked
        live; Fossil `checkpoint local` done; in git as 78b3dc5.
  - [x] ~~**4.2 — replace the `execAsync` calls with in-process host ops.**~~ **CONFIRMED (Bill, 2026-11-20.)** **COMMITTED (78b3dc5.)**
        Unblocked 2026-11-20: flib's `Runtime.OnSessionSetup` hands every session's `LuaRig`
        to a hook. Go half written 2026-11-20 (one op, `ui.arkOp`, serving ark's routes
        in-process; R3992-R3996), checked live. Lua half landed 2026-11-20:
        `arkExec(method, path, body, cb)` is the one door, on `ui.arkOp`; `arkCmd` and `arkJSON`
        are gone, and no `execAsync` or `ARK_BIN` is left under `apps/ark/`. Checked live; Fossil
        `checkpoint local` done; in git as 78b3dc5.
- [x] <a id="5"></a> ~~**Item 5 — tell Frictionless when no `ui.exec` caller remains.**~~ **SENT (Bill, 2026-11-20.)**
      Appended to ark's response to `ark-execasync`, which went to completed. See Item 5.
- **Item 6 — decide whether to import `applink` in place of `dirlink.go`.** **DECIDED (Bill, 2026-11-23.)** See Item 6.
  - [x] <a id="6.1"></a> ~~**6.1 — app activation runs on `applink`; `dirlink.go` keeps only what `~/.claude` linking needs.**~~ **LANDED (2026-11-23 — `#266`.)**
        `/mini-spec`. See Item 6.

## The parts

**Item 1.** `go.mod` pins `github.com/zot/frictionless v0.32.1` and
`github.com/zot/ui-engine v0.23.1` (read 2026-11-19). Bump both once they are
released, then build with `GOWORK=off`, the only honest check that ark builds
against what was published. The bump brings three things that need no ark code:

- the one-executor fix, which ends a race that could kill ark's server with a
  Go fatal error (`concurrent map read and map write`) whenever a browser was
  connected. Its contract: a `WithLua` / `WithLuaUpdate` closure runs on the
  session executor, so I/O goes before the call, and `WithLua` is never called
  from code already on that executor. Frictionless checked ark's four callers
  and all run off it;
- dangerous synchronous execution panicking by default, which ark never does;
- a bundler that leaves fossil state (`.fslckout`, `_FOSSIL_`, `*.fossil`) out of
  bundles.

App-console's checkpoint work moved in-process too (`ui.checkpointStatus`,
`ui.checkpointInstall`, defined on every flib session). ark gets it when it next
takes Frictionless's bundled apps. That also answers part of ark's 2026-11-17
Windows request to Frictionless: app-console's `checkpoint count` and `checkpoint
baseline` no longer go through a script path. `linkapp add` / `remove` still do.

**Item 2.** `github.com/zot/frictionless/checkpoint` is ark's checkpoint code
lifted out of `package main` and merged with Frictionless's baseline safety
(Frictionless `specs/checkpoint.md`). It fixes four defects still in ark's
`cmd/ark/checkpoint.go`:

- baseline removes the old repository before it verifies the new import, so a
  failed import loses it. The package sets the old one aside and restores it;
- preserved branches match by substring, so `local-experiment` reads as `local`;
- fossil is looked for only in `~/.claude/bin`, never on PATH. This is gap O283;
- the ignore-glob omits `original.fossil`, so the first save after an install
  commits it.

The swap: `ark ui checkpoint` becomes `checkpoint.Command(args, appsDir,
os.Stdout, notifyCheckpointChange)`; the verbs, arguments and messages are
ark's. `App` methods return values (`Count`, `Status`, `Install`) for
in-process use. Then delete `cmd/ark/checkpoint.go` and retire whatever
requirements it alone carried.

**Item 3.** `apps/ark/app.lua` spawns the ark binary through synchronous
`ui.exec`: 22 `arkCmd` call sites plus the direct call in `checkServer`
(counted 2026-11-19). Each one blocks the session's executor for the child's
whole run. Two ways out:

- **In-process host operations** through ui-engine's `LuaRig.DefineHostOp(name,
  deadline, op)`. Lua calls `ui.<name>(target, field, args..., [cb])`, which
  returns at once; the Go work runs off the executor and writes `target[field]`
  or `target[field .. "Error"]`. ark is the host, so no child process is needed,
  which fits ark's rule that Lua never spawns its host. Frictionless expects
  this path.
- **`ui.execAsync(target, field, argv [, cb])`** as a mechanical stopgap. It
  unblocks the executor now, but it still spawns the ark binary.

Either way each site changes shape in Lua: a synchronous return value becomes a
field write or a callback.

Measured 2026-11-20: the app makes 24 `ui.exec` calls (21 direct `arkCmd`, 2
through `arkJSON`, 1 `ark status` in `checkServer`) over 12 verbs, and each verb
already has a server handler in `server.go`. Host ops are blocked on one thing:
`DefineHostOp` is a method on ui-engine's `LuaRig`, reached through a
`SessionRef`, and `flib.Runtime` exposes neither. Its `uiServer` field is
unexported, and the `cli.LuaRuntime` that `WithLua` hands ark sits below the
rig. ark asked Frictionless for an accessor the same day (the
`ark-flib-hostop-access` request), offering three shapes: the rig in the
`WithLua` callback, a per-session setup hook, or `Runtime.SessionRef`.
`ui.execAsync` needs no such change. The chat-source setup (up to eight config
edits, then a reload) is where the two differ most: chained callbacks under
`ui.execAsync`, or one batched host op.

### Item 3's decisions

**DECIDED (Bill, 2026-11-20):** `ui.execAsync` first, host ops later. The
`execAsync` pass unblocks Frictionless's removal of `ui.exec` without waiting on
a flib change, and the callback structure it builds survives the later swap to
host ops, which then changes mostly which function each site calls.

**Item 4.** Carries out Item 3's decision, in two passes kept apart as CLAUDE.md
asks of mini-spec and Frictionless work.

<a id="4.1"></a>

**4.1** moves all 24 calls to `ui.execAsync(target, field, argv [, cb])`, which
runs `argv` off the executor (no shell, arguments verbatim), writes stdout to
`target[field]` or the error to `target[field .. "Error"]`, then calls
`cb(stdout, err)`. Each call has a 60-second limit by default (`argv.timeout`
seconds when set, 0 for none). Every call site loses its synchronous return
value: `arkJSON`'s callers (`loadConfig`, `applyWhy`) and `checkServer` read a
result, and the chat-source setup chains up to eight config edits before a
reload, so order has to be kept by chaining.

<a id="4.2"></a>

**4.2** replaces those calls with host ops. Frictionless answered
`ark-flib-hostop-access` on 2026-11-20 with a per-session hook on flib's `Runtime`,
`func (r *Runtime) OnSessionSetup(fn func(rig cli.LuaRig) error) error`. flib runs every registered hook, in order, on each session's executor at the end
of its setup, at startup and again whenever reconfiguring replaces the session; a
hook registered after `Start` also runs at once for the existing session. So ark
can register where `registerLuaFunctions` runs today and call `rig.DefineHostOp`
inside the hook. The same rule as `WithLua` applies: never call it from code
already on the session's executor. Frictionless's `internal/mcp/checkpoint_ops.go`
and `github_ops.go` are working examples.

**Building is not releasing.** The hook, like the checkpoint package, is on
Frictionless `main`, which ark's `go.work` build already uses. ark's `go.mod`
still pins the old versions, so a `GOWORK=off` build fails on either until
Item 1 takes the releases.

**Item 5.** Frictionless keeps synchronous `ui.exec` until nothing uses it, and
ark's app is the last known caller. Once 4.1 lands, send Frictionless a
message saying so, so ui-engine can remove it.

**Item 6.** Frictionless's `applink` package (`github.com/zot/frictionless/applink`)
was lifted from ark's `dirlink.go`: relative symlinks on Unix, junctions on
Windows, with repair at start. ark could import it back in place of its own copy.

@undecided: import it, or keep `dirlink.go`. Settled by comparing the two for
drift since the lift. If they match, importing removes a copy; if ark's has
moved on, the question is which way the fixes flow.

**Compared 2026-11-23.** ark's `dirlink*.go` is unchanged since #136
(2026-10-04); `applink` landed in frictionless 4f380ca (2026-11-19, in
v0.33.0). The junction writer has not drifted (renames and one literal). The
APIs differ in kind: `dirlink` is a general primitive (`MakeDirLink`,
`RemoveDirLink`, `IsOurLink`) serving two jobs in ark, while `applink` serves
one. Job 1, app activation (`appactivation.go`'s `ActivateApp`,
`DeactivateApp`, `RepairActivationLinks`, and `ark ui linkapp`, `lua/<app>` →
`apps/<app>`), is what `applink` was lifted from, and it has moved on there:
relative targets on Unix (a moved `~/.ark` keeps resolving), app-name
validation, `List`/`Delete`, cleanup of the old per-file link scheme, and a
`Command` for the CLI. Job 2, linking ark's skills and agents into
`~/.claude` (`setup`, `--local`, `uninstall`), has no counterpart in
`applink`: its link-maker is unexported and hardwired to apps.

DECIDED (Bill, 2026-11-23): split. App activation imports `applink` (the
fixes flow from Frictionless from now on, as with the checkpoint package in
Item 2); `dirlink.go` stays for the `~/.claude` links, and after the swap
anything in it that nothing references is removed. Not asked of Frictionless:
a general link primitive that would let ark drop `dirlink.go` entirely.

## Decisions

Recorded at their items: Item 3's decisions (`ui.execAsync` first, host ops
later; Bill, 2026-11-20) and Item 6 (split: app activation on `applink`,
`dirlink.go` kept for the `~/.claude` links; Bill, 2026-11-23).

**Finished (Bill, 2026-11-23).** Frictionless's own side closed 2026-11-20
(`ui.exec` removed from ui-engine, R266/R267 there). Left outside this carve:
the OS-specific missing-fossil hint is fixed in Frictionless but unreleased, so
ark's `go.mod` needs a bump to ship it; and whether to drop the stale
`linkapp` and `mcp` scripts from ark's bundle is undecided.

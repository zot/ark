# Test Design: App Activation
**Source:** crc-AppActivation.md, crc-CLI.md, crc-Updater.md

App activation itself (the link's form, refusals, repair) is Frictionless's
`applink` and is tested there; these tests pin ark's wiring to it and what ark
still owns. The two activation tests that lived here went with ark's own
activation code (#266, 2026-11-23).

## Test: ark ui linkapp adds, lists and removes through applink in ~/.ark
**Purpose:** `ark ui linkapp` is `applink.Command` with `~/.ark` as the base: `add` makes `lua/<app>` (relative `../apps/<app>` on Unix), `list` names it, `remove` deletes it and leaves the app (R4000, R3999)
**Input:** arkDir with `apps/demo/`; cmdUILinkapp `add demo`, `list`, `remove demo`
**Expected:** after add, `lua/demo` reads `../apps/demo` and resolves; list prints `Active apps:` and `  demo`; after remove, no `lua/demo` and `apps/demo` remains
**Refs:** crc-CLI.md, crc-AppActivation.md
**Code:** cmd/ark/linkapp_test.go

## Test: a clean bundle source passes
**Purpose:** distinct viewdefs across apps and no symlinks pass the check (R3518, R3519)
**Input:** apps `a` and `b` shipping different viewdefs
**Expected:** no error
**Refs:** crc-CLI.md
**Code:** cmd/ark/bundlecheck_test.go

## Test: a symlink in the bundle source is refused, named
**Purpose:** the bundle ships no symlinks (R3518)
**Input:** the clean source plus `lua/a` → `../apps/a`
**Expected:** an error naming `lua/a`
**Refs:** crc-CLI.md
**Code:** cmd/ark/bundlecheck_test.go
**Alarm:** 3
**Fire alarm:** skip the symlink test. Red: the source passes.
**Inject:** cmd/ark/bundlecheck.go:checkBundleSource
**Pulled:** 2026-10-07 — rang: `symlink not refused by name: <nil>`

## Test: two built-in apps shipping one viewdef name are refused, named
**Purpose:** the built-in app set is collision-free by construction (R3519)
**Input:** apps `a` and `b` both shipping `T.DEFAULT.html`
**Expected:** an error naming `T.DEFAULT.html` and `a, b`
**Refs:** crc-CLI.md
**Code:** cmd/ark/bundlecheck_test.go
**Alarm:** 4
**Fire alarm:** require three owners for a collision. Red: the source passes.
**Inject:** cmd/ark/bundlecheck.go:checkBundleSource
**Pulled:** 2026-10-07 — rang: `collision not refused with names: <nil>`

## Test: a refresh activates only apps it extracts for the first time
**Purpose:** update activates new built-ins and never re-activates an app the user deactivated (R3517)
**Input:** `apps/old/` installed with no `lua/old`; a bundle shipping `apps/old` and `apps/new`
**Expected:** `lua/new` → `apps/new`; no `lua/old`
**Refs:** crc-Updater.md
**Code:** cmd/ark/update_test.go
**Alarm:** 5
**Fire alarm:** treat every bundled app as new. Red: `refresh re-activated an app the user had deactivated`.
**Inject:** cmd/ark/update.go:appsNotYetInstalled
**Pulled:** 2026-10-07 — rang: `refresh re-activated an app the user had deactivated`

## Test: conflicts computed from disk name the viewdef, winner and loser
**Purpose:** `ViewdefConflicts` runs the ui-engine resolver over `~/.ark` (R3525)
**Input:** arkDir with active apps `aa` and `zz`, both shipping `viewdefs/T.DEFAULT.html`
**Expected:** one conflict: `T.DEFAULT`, `aa` over `zz`
**Refs:** crc-AppActivation.md
**Code:** appactivation_test.go
**Alarm:** 6
**Fire alarm:** return no conflicts from ViewdefConflicts. Red: `ViewdefConflicts = [], want T.DEFAULT, aa over zz`.
**Inject:** appactivation.go:ViewdefConflicts
**Pulled:** 2026-10-13 — rang: `ViewdefConflicts = [], want T.DEFAULT, aa over zz`

## Test: the server answers /ui/conflicts from disk when its UI is not running
**Purpose:** with no ui-engine, the route still gives the same list (R3524)
**Input:** a test DB whose directory holds the `aa`/`zz` collision; `Server{db}` with no uiRuntime
**Expected:** the JSON array names `aa` over `zz`
**Refs:** crc-Server.md
**Code:** appactivation_test.go
**Alarm:** 7
**Fire alarm:** answer an empty list when uiRuntime is nil. Red: `GET /ui/conflicts = [], want T.DEFAULT, aa over zz`.
**Inject:** server.go:handleUIConflicts
**Pulled:** 2026-10-13 — rang: `GET /ui/conflicts = [], want T.DEFAULT, aa over zz`

## Test: conflicts print one entry per losing copy, or a none line
**Purpose:** the CLI output shape (R3523)
**Input:** an empty list; one `T.DEFAULT` conflict
**Expected:** `no viewdef conflicts`; `T.DEFAULT: aa wins over zz` then the two files indented
**Refs:** crc-CLI.md
**Code:** cmd/ark/conflicts_test.go
**Alarm:** 8
**Fire alarm:** print the loser before the winner. Red: `printed "T.DEFAULT: zz wins over aa…"`.
**Inject:** cmd/ark/main.go:printViewdefConflicts
**Pulled:** 2026-10-13 — rang: `printed "T.DEFAULT: zz wins over aa…"`

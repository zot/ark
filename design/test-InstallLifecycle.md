# Test Design: Install lifecycle (registration, winget, uninstall)
**Source:** crc-Registration.md, crc-WingetInstall.md, crc-Uninstaller.md, crc-CLI.md

The install's three states (fresh, installed, data without program) and the
verbs that move between them, against a temp `~/.ark` and `~/.claude`. The
registry and the Windows self-delete are verified live on the VM; here they are
pure functions or injected effects. The properties that hide when violated:
uninstall deleting an edited file or a real directory while reporting a clean
removal, a reinstall overwriting the files uninstall kept, and the winget verb
downgrading an install.

## Test: install state is marker plus executable
**Purpose:** marker and exe → installed; marker alone → reinstall; no marker → fresh (R3683, R3684)
**Input:** temp ~/.ark with each combination of marker and `ark`/`ark.exe`
**Expected:** installState reports installed, reinstall, fresh, fresh (exe without marker is the README install)
**Refs:** crc-CLI.md, seq-install.md#1.1, seq-install.md#1.14
**Code:** cmd/ark/install_lifecycle_test.go
**Alarm:** 1
**Fire alarm:** drop the executable check, so marker alone reads as installed; the reinstall row goes red
**Inject:** cmd/ark/install_lifecycle.go:installState

## Test: an installed setup only registers
**Purpose:** with marker and exe present, global setup changes nothing but calls the registration once (R3683, R3680)
**Input:** seedInstall with marker and exe; a counting registration stub; a ~/.claude sentinel
**Expected:** sentinel untouched, registration called once
**Refs:** crc-CLI.md, seq-install.md#1.1, seq-install.md#1.13
**Code:** cmd/ark/setup_test.go
**Alarm:** 2
**Fire alarm:** return before the registration on the installed branch; the call count reads 0
**Inject:** cmd/ark/main.go:runGlobalSetup

## Test: reinstall keeps edited files and restores the rest
**Purpose:** reinstalling over kept data writes missing bundle files, keeps an edited one, activates every bundled app (R3684)
**Input:** temp ~/.ark with no manifest, an edited `skills/ark/SKILL.md`; fakeAssets holding that file, a missing one, and `apps/demo/app.lua`
**Expected:** edited content kept, missing file written, `lua/demo` a link to `apps/demo`
**Refs:** crc-CLI.md, seq-install.md#1.14
**Code:** cmd/ark/install_lifecycle_test.go
**Alarm:** 3
**Fire alarm:** write every bundle file unconditionally instead of through RefreshAssets; the edited file is overwritten
**Inject:** cmd/ark/install_lifecycle.go:reinstallOverData

## Test: the Path entry is added once, whatever its spelling
**Purpose:** pathWithEntry adds the dir only when no entry names it, case-insensitively, expanded, trailing separator ignored (R3680)
**Input:** paths holding the dir in another case, as `%USERPROFILE%\.ark`, with a trailing `\`, and not at all
**Expected:** unchanged for the first three, appended once for the last; other entries kept in order
**Refs:** crc-Registration.md
**Code:** cmd/ark/registration_test.go
**Alarm:** 4
**Fire alarm:** compare entries case-sensitively; the other-case row appends a duplicate
**Inject:** cmd/ark/registration.go:sameDirEntry

## Test: unregistering removes every spelling and nothing else
**Purpose:** pathWithoutEntry drops each entry naming the dir and keeps the rest (R3695)
**Input:** a path with the dir twice in two spellings between other entries
**Expected:** both gone, the others in order, changed reported
**Refs:** crc-Registration.md
**Code:** cmd/ark/registration_test.go

## Test: the installed-apps entry names the uninstall command
**Purpose:** arpValues quotes the exe and gives the quiet form `--yes` (R3681)
**Input:** arkDir with a space in it, version 1.2.3
**Expected:** `UninstallString` = `"<dir>\ark.exe" uninstall`, `QuietUninstallString` adds `--yes`, `DisplayVersion` 1.2.3, `NoModify`/`NoRepair` 1
**Refs:** crc-Registration.md
**Code:** cmd/ark/registration_test.go

## Test: the shortcut runs `ark.exe ui` minimized, quoting every path
**Purpose:** shortcutScript targets the exe with arguments `ui`, works in arkDir, takes the exe's icon, window style 7, and survives a `'` in a path (R3986)
**Input:** a Start Menu path and an arkDir whose user name holds a space and an apostrophe (`O'Brien`)
**Expected:** each path single-quoted with the `'` doubled; `.Arguments = 'ui'`; `.WindowStyle = 7`; `.IconLocation` the exe; ends with `.Save()`
**Refs:** crc-Registration.md, seq-install.md#1.13.1
**Code:** cmd/ark/registration_test.go
**Alarm:** 12
**Fire alarm:** stop doubling the `'`; the apostrophe row splits the quoted path
**Inject:** cmd/ark/registration.go:psQuote
@alarm-hash: 8d7e0c2f26d1f4a5
**Pulled:** 2026-11-16 — rang: script lacks the doubled quote in every quoted path

## Test: the winget verb never downgrades
**Purpose:** each branch of WingetInstall.Run with injected effects (R3687–R3689, R3793)
**Input:** off Windows; symlinked exe; fresh; installed older; unreadable version; installed `dev`; same; installed newer
**Expected:** refuse; refuse; Setup only; Stop+Swap+Refresh+Register (three rows); Register only; Register only
**Refs:** crc-WingetInstall.md, seq-install.md#7
**Code:** cmd/ark/install_lifecycle_test.go
**Alarm:** 5
**Fire alarm:** reverse the version comparison; the installed-newer row swaps (a downgrade). And drop the release-version check; the `dev` row only registers
**Inject:** cmd/ark/winget_install.go:Run
@alarm-hash: 3e9c18137ba89312
**Pulled:** 2026-11-03 — 2026-11-03 — rang both: comparison reversed, "newer installed: steps = [stop swap refresh register], want [register]"; release check dropped, "dev build installed: steps = [register]"

## Test: only a fresh, non-silent install lands
**Purpose:** WingetInstall.Run calls Land after a successful fresh setup, and never when silent, when setup failed, on an upgrade, or on a registration-only run (R3794, R3988)
**Input:** fresh; fresh with Silent; fresh with a failing Setup; installed older; installed same
**Expected:** Land once, after Setup; then no Land in every other row
**Refs:** crc-WingetInstall.md, seq-install.md#7.2.1
**Code:** cmd/ark/winget_land_test.go
**Alarm:** 6
**Fire alarm:** drop the Silent check; the silent row lands (a `winget install -h` that pops a dialog)
**Inject:** cmd/ark/winget_install.go:Run
@alarm-hash: 3e9c18137ba89312
**Pulled:** 2026-11-03 — 2026-11-03 — rang: "fresh, silent: steps = [setup land], want [setup]"

## Test: the landing asks only where someone can answer
**Purpose:** Landing.Run asks only on a visible desktop, starts a server only on Yes and only when none runs, opens the port the server reports, and every failure prints a by-hand line instead of failing (R3793, R3795, R3988)
**Input:** no visible desktop; No; Yes with no server; Yes with a server running; Yes with Start failing; Yes with WaitUI timing out; Yes with Open failing
**Expected:** no Ask and the start-later line; no Start and the start-later line; Start, WaitUI, Open `http://127.0.0.1:<port>`; no Start, then Open; no WaitUI, a by-hand line; no Open, a by-hand line; the URL printed to visit by hand
**Refs:** crc-WingetInstall.md, seq-install.md#7.2.2
**Code:** cmd/ark/winget_land_test.go
**Alarm:** 7
**Fire alarm:** drop the Desktop check; the no-desktop row calls Ask (a modal box under ssh or a scheduled task, which hangs the install). And drop the Running check; the running row starts a second server
**Inject:** cmd/ark/winget_land.go:Run
@alarm-hash: f66daa9137a6ba68
**Pulled:** 2026-11-03 — 2026-11-03 — rang both: Desktop dropped, "no desktop: effects = [ask], want []"; Running dropped, "yes, server running" gained a start

## Test: only dotted numbers are release versions
**Purpose:** isReleaseVersion accepts `0.5.1` and `v1.2`, refuses `dev`, `0.5.1-rc1` and the empty string (R3688)
**Input:** those strings
**Expected:** as stated
**Refs:** crc-WingetInstall.md
**Code:** cmd/ark/install_lifecycle_test.go

## Test: the uninstall plan keeps what the user made
**Purpose:** Plan removes unchanged manifest files and our links; keeps edited files, the database, ark.toml, storage, a linked model, someone else's link, a real directory at a link path, and a lib dir outside ~/.ark (R3692–R3694, R3697)
**Input:** a seeded install with each of those, its app activated through applink as setup does (a relative link on Unix, R4002)
**Expected:** each in Remove or Kept as stated
**Refs:** crc-Uninstaller.md, seq-install.md#8.2
**Code:** cmd/ark/install_lifecycle_test.go
**Alarm:** 8
**Fire alarm:** treat every manifest file as unchanged; the edited file lands in Remove
**Inject:** install_manifest.go:Unchanged

## Test: uninstall runs the plan and leaves the data
**Purpose:** after Run, the planned entries are gone and the kept ones are byte-identical (R3692, R3693, R3695, R3696, R3697)
**Input:** the same seeded install (Unix exe removal)
**Expected:** unchanged files (patterns and README.md among them), emptied directories, our links, bookkeeping, the server's logs and pid file, and the exe gone; database, ark.toml, storage, tags.md, chimes.md, searching/, edited file, the real directory and the foreign link intact
**Refs:** crc-Uninstaller.md, seq-install.md#8.5, seq-install.md#8.6, seq-install.md#8.8, seq-install.md#8.9
**Code:** cmd/ark/install_lifecycle_test.go
**Alarm:** 9
**Fire alarm:** skip the IsOurLink check when planning links; the foreign link is removed. And skip the runtime-file removal; logs/ survives
**Inject:** cmd/ark/uninstall.go:planLinks, cmd/ark/uninstall.go:Run

## Test: the manifest records every bundled file
**Purpose:** setup's seed records each root the bundle ships, patterns, resources, README.md, mcp and linkapp included (R3698)
**Input:** fakeAssets with one file under each root; SeedManifest
**Expected:** every name has a manifest entry
**Refs:** crc-Updater.md
**Code:** cmd/ark/install_lifecycle_test.go
**Alarm:** 10
**Fire alarm:** drop `patterns` from refreshableAssetRoots; the test names patterns/lists.md as unrecorded
**Inject:** cmd/ark/update.go:refreshableAssetRoots

## Test: uninstall changes nothing without a yes
**Purpose:** confirmation proceeds only on `y`/`yes`; `n` or EOF leaves everything (R3690)
**Input:** answers "n\n", "" (EOF), "yes\n"
**Expected:** first two: nothing removed; third: the plan runs
**Refs:** crc-Uninstaller.md, seq-install.md#8.3
**Code:** cmd/ark/install_lifecycle_test.go
**Alarm:** 11
**Fire alarm:** treat EOF as yes; the EOF row removes files
**Inject:** cmd/ark/uninstall.go:confirmed

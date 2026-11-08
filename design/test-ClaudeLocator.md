# Test Design: ClaudeLocator
**Source:** crc-ClaudeLocator.md

Every test builds a throwaway tree under `t.TempDir()` for `home` and
`localAppData` and fakes `lookPath`, so the search runs on any host with no real
Claude install.

## Test: desktop copy wins over PATH and native
**Purpose:** R3846 — the desktop app's copy is first on Windows.
**Input:** goos windows; a verified desktop copy, a PATH hit, and a native copy all present.
**Expected:** the desktop copy's `claude.exe`.
**Refs:** crc-ClaudeLocator.md
**Code:** claude_locate_test.go
**Alarm:** 1
**Fire alarm:** move the PATH lookup ahead of the desktop search in `find`; the result becomes the PATH hit.
**Inject:** claude_locate.go:claudeSearch.find
@alarm-hash: 6c44ab6e54d2c718
**Pulled:** 2026-11-07 — 2026-11-07 — rang: PATH lookup moved ahead of the desktop search in find; TestClaudeLocatorDesktopFirst got the PATH hit instead of the desktop copy. Restore byte-identical.

## Test: highest verified version, numerically
**Purpose:** R3847 — numeric comparison, `.verified` required, non-version folders skipped.
**Input:** versions `2.1.9` (verified), `2.1.10` (verified), `2.1.11` (no `.verified`), `latest` (verified), across both data roots.
**Expected:** `2.1.10`.
**Refs:** crc-ClaudeLocator.md
**Code:** claude_locate_test.go
**Alarm:** 2
**Fire alarm:** compare version strings lexically instead of by component; `2.1.9` wins. Separately, drop the `.verified` check; `2.1.11` wins.
**Inject:** claude_locate.go:versionLess, claude_locate.go:claudeSearch.verifiedExe
@alarm-hash: 773eab1c3fa6d6da
**Pulled:** 2026-11-07 — 2026-11-07 — rang, both injections: versionLess as a string compare made TestClaudeLocatorHighestVerified pick 2.1.9 and TestVersionLess fail both 2.1.9/2.1.10 cases; dropping the .verified check in verifiedExe made it pick the unverified 2.1.11. Restores byte-identical.

## Test: PATH, then native, off Windows
**Purpose:** R3846 — no desktop search off Windows; PATH beats native; native found when off the PATH.
**Input:** goos linux with a desktop tree present; first with a PATH hit and a native copy, then with only the native copy.
**Expected:** the PATH hit, then `~/.local/bin/claude`.
**Refs:** crc-ClaudeLocator.md
**Code:** claude_locate_test.go
**Alarm:** 5
**Fire alarm:** search the desktop copy on every platform; the desktop copy wins over the PATH hit. The desktop tree must hold a `claude` as well as `claude.exe`, or a desktop search off Windows misses it by file name and the alarm is silent (found 2026-11-07, when it was).
**Inject:** claude_locate.go:claudeSearch.find
@alarm-hash: 6c44ab6e54d2c718
**Pulled:** 2026-11-07 — 2026-11-07 — rang, after a fixture fix: the first past-the-list pull (desktop searched on every platform) left the suite green because the fixture held only claude.exe; with a claude beside it, TestClaudeLocatorOffWindows got the desktop copy instead of the PATH hit and the native copy. Restore byte-identical.

## Test: nothing found names every place
**Purpose:** R3848 — the error lists each place searched and the override.
**Input:** goos windows, empty trees, PATH miss.
**Expected:** an error naming both desktop roots, the PATH, the native path, and `[luhmann] command`.
**Refs:** crc-ClaudeLocator.md
**Code:** claude_locate_test.go
**Alarm:** 3
**Fire alarm:** drop the native path from the looked-in list; the test reports it missing.
**Inject:** claude_locate.go:claudeSearch.find
@alarm-hash: 6c44ab6e54d2c718
**Pulled:** 2026-11-07 — 2026-11-07 — rang: dropping the native path from the looked-in list made TestClaudeLocatorNotFound report the native path missing from the error. Restore byte-identical.

## Test: the override is never searched
**Purpose:** R3330, R3845 — a `command` override skips the locator; without one its result becomes argv[0] and its error fails the resolution.
**Input:** `LuhmannConfig.EffectiveChildArgv` with a locator that counts calls, with and without `Command`, and with a failing locator.
**Expected:** zero calls with an override; with none, `[<located>, --model, opus]`; a locator error is returned.
**Refs:** crc-Config.md
**Code:** config_test.go
**Alarm:** 4
**Fire alarm:** call the locator before the override check; the zero-calls assertion goes red.
**Inject:** config.go:LuhmannConfig.EffectiveChildArgv
@alarm-hash: 91266a043eb91101
**Pulled:** 2026-11-07 — 2026-11-07 — rang: calling locate before the override check made TestLuhmannChildArgvLocates report 1 locator call with an override and 2 calls per resolution. Restore byte-identical.

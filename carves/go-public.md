# Going public

Some work is finished as far as ark's own users are concerned and waits only on
ark itself becoming public: a distribution channel that needs a public release
to point at, and edges that matter once people other than us run ark in setups
we have tried only once. This carve collects that work, so the day ark goes
public has a list rather than a search.

Opened by Bill, 2026-10-30, from the two open threads left when
[windows-support](done/windows-support.md) closed: its Item 10 (the winget
package) and Item 11 (Claude Code in WSL2 with ark on Windows). The history and
the measurements stay in that carve; this one carries what is left.

## Status

- [ ] **Item 1 — submit the winget package.** **DEFERRED (until ark goes
      public; Bill, 2026-10-29.)** See Item 1.
- [x] ~~**Item 2 — the WSL2 bridge's unmeasured edges.**~~ **LANDED (2026-11-23 — `#268`.)**
      Gaps O221, O222, O246. See Item 2.

<a id="1"></a>

## Item 1

The package exists and works through a local manifest: an `exe` installer that
runs `ark.exe _winget-install`, registered as `Zot.Ark`, with `ark uninstall`
behind it (windows-support Item 10, commit `e13951f`, R3680-R3699, spec in
[specs/main.md](../specs/main.md) under Setup and Install). Install, upgrade, uninstall and
reinstall were verified on `windows-gpu` as a standard user on 2026-10-29.

**DECIDED (Bill, 2026-10-29):** no public submission until ark goes public.

What publishing takes, from winget's documentation as checked 2026-10-29: a pull
request to `microsoft/winget-pkgs` on GitHub, validated and reviewed, one per
package version, each carrying the release asset's URL and SHA256.
`wingetcreate update` automates it. The installer URL has to be fetchable by
anyone, which is what ties this part to going public.

Already settled, so not to be reopened when this is picked up:

- **The identifier is `Zot.Ark`**, key and display name. A first run matched
  the public `KDE.Ark` package (an archive manager) instead of ours.
- **No package dependency.** The MSVC runtime ships app-local (windows-support
  6.2), so declaring `Microsoft.VCRedist.2015+.x64` would add an admin prompt
  for nothing.

Not examined: the review process itself, and whether reviewers accept an `exe`
installer whose work is done by an internal verb of the program it installs.

<a id="2"></a>

## Item 2

The bridge landed on 2026-10-05 (windows-support Item 11, R3494-R3514,
[specs/wsl.md](../specs/wsl.md)): `ark.exe`, called through interop from WSL2, detects its
`wsl.exe` parent and translates paths both ways, and `wsl-init` builds the
Linux side. It was verified live once, on `windows-gpu`. What that run did not
exercise:

- **Ctrl-C and `luhmann attach` through interop.** How Ctrl-C reaches an
  interop-launched `ark.exe` and its child, and whether passing stdin through
  keeps attach's console usable. Recorded inside O221, which is mainly about
  something else: the Windows-only wiring (`parentExeName`, `wslPrepare`, the
  re-exec) has no automated test.
- **A working directory on the Linux filesystem** (O222). WSL hands `ark.exe` a
  `\\wsl.localhost\<distro>\…` cwd, and relative path arguments then name files
  under that UNC path. Refuse or warn; the cwd's shape needs confirming on the VM
  first. **Landed 2026-11-23** (in the #269 pass): the shape was measured
  (`/tmp` arrives as `\\wsl.localhost\Ubuntu\tmp`), and **DECIDED (Bill,
  2026-11-23): refuse.** In WSL mode `ark.exe` exits 1 from such a cwd,
  `wsl-init` excepted (R4004, [specs/wsl.md](../specs/wsl.md) "Working directory", which also
  records the interop launch failing outright from a cwd the default WSL user
  cannot read).
- **A non-default automount root** (O246). Designed and unit-tested: the shim
  reads `/proc/mounts` and hands `ark.exe` the drive map (R3498), and
  [specs/wsl.md](../specs/wsl.md) gives the map by hand for the first `wsl-init`. Never run live;
  the one live run used the `/mnt/<letter>` default.
  The 2026-11-23 assessment found why it could not have worked: the shim passed
  its variables with the `WSLENV` `/u` flag, which carries them the wrong way,
  so no map ever reached `ark.exe`. Fixed by #269 (`/w`), then simulated live
  without touching wsl.conf (`/mnt/c` bind-mounted at `/c` and unmounted): the
  shim's map, the hand-map `wsl-init` and `add`/`files`/`fetch` all worked.
  **Landed 2026-11-23:** the real run, with `root = /` in `/etc/wsl.conf` on
  `windows-gpu` (approved by Bill; restored byte-for-byte afterwards), passed
  through the shim end to end, and both refusals named `/c`. It also showed
  that a direct `ark.exe` call under a moved root has no map and mistranslates,
  so [specs/wsl.md](../specs/wsl.md) now says to call ark through the shim. O246 is resolved;
  what is left of this part is O221's desktop sitting.
  **Desktop sitting 2026-11-23** (Bill at `:8006`, Windows Terminal Ubuntu tab):
  Ctrl-C, typing, resize and `luhmann stop` all worked through the shim. Detach
  did not: Claude Code turns on the kitty keyboard protocol, which makes the
  terminal send Ctrl-] as a CSI-u sequence (gap O287, #270). The part finishes
  once that lands and detach is re-checked.

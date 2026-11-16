# WingetInstall
**Requirements:** R3686-3689, R3793-3795, R3797, R3988

`ark _winget-install`, the installer the winget package runs. winget downloads
`ark.exe` to a temporary folder and runs it with this verb, on install and on
upgrade alike, so the verb decides from what it finds. Internal (the leading
underscore), Windows only, never prompts on the console; its one question is
the landing dialog after a fresh install.

## Knows
- arkDir, and the installed exe `arkDir\ark.exe`
- runningVersion: build-time `ark.Version`
- installedVersion: `VersionOf(installed exe)`, via `binaryVersion` (the same
  `<exe> version` read the staged update uses); an error, or a version that is
  not a release version (`dev` from a plain `go build`), means "older"

## Does
- Run(): the decision (R3687–R3689, R3793).
  - Refuse when not on Windows, and on a symlinked `~/.ark/ark` (R3793).
  - No install present (R3683): run global setup, which installs fresh or
    reinstalls over the kept data and registers (R3687); when it succeeds and
    Silent is false, Land (R3794). Silent prints nothing and starts nothing
    (R3988).
  - Installed version older than the running one, unreadable, or not a release
    version: stop a
    running server (R3481), swap the running binary's own bytes over the
    installed exe with SwapExe (R3473), then Updater.RefreshInstalled, which
    refreshes from this binary's bundle and provisions the model, then Register
    with this binary's version (R3688). RefreshInstalled does not register here
    itself, because the running exe is winget's temporary download, not the
    installed one.
  - Otherwise: Register alone, never a downgrade (R3689).
  - Every error is returned, so the command exits non-zero and winget reports
    the failure; a failed swap leaves the old exe (R3476).
- Each effect is a field (Setup, Stop, Swap, Refresh, Register, VersionOf,
  Land), so the decision is tested without a registry, a server or a second
  binary. Silent is the `--silent` flag, which only the manifest's `Silent`
  switch passes (R3797).

## Landing (the fresh-install dialog)
Its own small type, the same effects-as-fields shape, because the decision
(ask or not, start or not, what to print) is the part worth testing and every
effect it drives is a Windows call.
- Knows: Desktop (the process's window station is visible: user32
  `GetProcessWindowStation` + `GetUserObjectInformationW(UOI_FLAGS)`,
  `WSF_VISIBLE`; false under ssh and scheduled tasks), Ask (a `MessageBoxW`
  Yes/No, topmost and foreground), Running (`serverClient(arkDir)` non-nil),
  Start (startServerDetached on the installed `~\.ark\ark.exe`, not this
  binary, which is winget's temporary download), WaitUI (polls the server's
  `/status` until UIRunning with a port, bounded), Open (`ark.OpenExternal`),
  Out.
- Run(): no visible desktop, or No → print how to start later (Ark in the
  Start Menu, or `ark ui`, which starts the server itself) and start nothing
  (R3988). Yes → Start unless Running, WaitUI,
  Open `http://127.0.0.1:<port>` (R3795). A failed start, a UI that never
  reports, or a failed open prints what to do by hand; Run returns nothing, so
  nothing here fails the install (R3793).


## Collaborators
- CLI: cmdWingetInstall builds it with the real effects
- Updater: SwapExe, RefreshInstalled
- Registration: Register
- StagedUpdate: binaryVersion
- CLI: startServerDetached (R3798), serverClient
- Opener: OpenExternal (R3781)

## Sequences
- seq-install.md#7

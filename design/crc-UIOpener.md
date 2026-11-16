# UIOpener
**Requirements:** R273, R3982, R3983, R3984, R3985

What `ark ui` (and `ark ui open`) does: bring the UI up if it is not, then
open it in the browser. It is the way in for someone who does not live in a
terminal, which on Windows means the Start Menu shortcut, so it starts the
server rather than telling them to.

## Knows
- uiStartWait: 60 s, the wait for a server it started (R3982)
- uiRunningWait: 5 s, the wait for one already running, which may still be
  starting (R3983)
- uiURLFormat: `http://127.0.0.1:%d`, shared with the winget landing
- Running, Start, WaitUI(limit), Open, Out: the effects as fields, so the
  decision is tested without a server or a browser. The real ones are
  `serverClient(arkDir)`, startServerDetached on this executable,
  waitForUI (the server's own `GET /status`, never the `ui-port` file), and
  `ark.OpenExternal`.

## Does
- Run() → (url, opened, err): no server → say it is starting one, Start, and
  wait uiStartWait; a server → wait uiRunningWait (R3982, R3983). A failed
  start or a UI not reported in time is the error (R3984). Otherwise Open the
  URL; an open that fails is not an error, it returns opened false so the
  caller names the URL instead (R3782, R3984). Starting the server starts only
  `ark serve`, never a Claude session (R3982).
- hideOwnConsole() → bool: on Windows, when this is the only process attached
  to its console (`GetConsoleProcessList` reports one: the Start Menu shortcut
  or Explorer gave it a console of its own), hide the window (`ShowWindow`
  `SW_HIDE` on `GetConsoleWindow`) and detach from it (`FreeConsole`), and
  report true. From a terminal it shares the terminal's console and does
  nothing. Off Windows always false (R3985).
- alert(text): on Windows a `MessageBoxW` (OK, information icon, foreground),
  used for every report once the console is hidden; off Windows nothing,
  since the console is never hidden there (R3985).

## Collaborators
- CLI: cmdUIOpen wires the real effects, hides the console, runs, and
  reports to stderr or, with the console hidden, through alert
- Opener: OpenExternal opens the URL
- WingetInstall: shares waitForUI and uiURLFormat

## Sequences
- seq-ui-open.md

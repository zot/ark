# Sequence: `ark ui` opens the UI, starting the server if needed

**Requirements:** R273, R3982, R3983, R3984, R3985

**Refs:** crc-UIOpener.md, crc-Opener.md

## Participants
- CLI: cmdUIOpen (`ark ui`, `ark ui open`)
- UIOpener: the decision, effects as fields
- Server: `ark serve`, started detached when absent
- Opener: OpenExternal

## Diagram 1: `ark ui`

```
1. CLI.cmdUIOpen
   1.1. hidden = hideOwnConsole(): Windows, sole process on its console → SW_HIDE + FreeConsole (R3985)
   1.2. UIOpener.Run()
        1.2.1. Running()? no → "starting the ark server"; Start() = startServerDetached(own exe, arkDir) (R3982)
               a failed start → error (R3984)
        1.2.2. WaitUI(limit): limit 60 s after a start, 5 s for a running server; polls GET /status until
               uiRunning with uiPort, never the ui-port file (R3982, R3983); timeout → error (R3984)
        1.2.3. Open(http://127.0.0.1:<port>); a failed open → opened false, not an error (R3984)
   1.3. report: error → stderr, exit 1; opened → "opened <url>"; not opened → "visit <url>" (R3782)
        every report also through alert when hidden, since no one sees the console (R3985)
```

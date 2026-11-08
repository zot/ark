# ClaudeLocator
**Requirements:** R3845, R3846, R3847, R3848

Finds the `claude` executable the managed pty forks, at every launch. Holds no
state between launches: the Claude CLI updates itself and an update can move it,
so a remembered path is a path that goes stale (R3845).

## Knows
- goos: the platform rules to apply (the desktop app's copy is searched on Windows only, R3846)
- home: the user's home directory, where the native installer writes `.local/bin/claude`
- localAppData: `%LOCALAPPDATA%`, the root of both desktop-app data layouts (R3847)
- lookPath: the PATH lookup, a field so a test can stand in for the real PATH

## Does
- find(): the first candidate that exists, in R3846 order — the desktop app's copy, `claude` on the PATH, the native `~/.local/bin/claude` — or a not-found error (R3848) naming every place it looked and the `[luhmann] command` override.
- desktopCopy(): globs both data roots (`Claude-Data/claude_*`, `Packages/Claude_*/LocalCache/Roaming/Claude`), reads `claude-code/<version>/<hash>/`, keeps only hash folders holding `.verified` and `claude.exe`, and returns the highest version compared numerically by dotted component; a version folder that is not all digits and dots is skipped rather than guessed at (R3847).
- locateClaude(): the production entry point — a search over the real environment.

## Collaborators
- LuhmannConfig: calls the locator only when no `command` override is set (R3330), so the override never pays for a search and is never second-guessed by one.
- Librarian: runs the search once at construction to decide whether spectral search is available (R1248, R1250); it reports presence only and never runs the CLI.

## Sequences
- seq-pty-launch.md

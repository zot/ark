# Opener
**Requirements:** R3781, R411

Ark's one way to hand a URL or a file to the desktop's own handler. The
platform choice lives here and nowhere else, because two call sites that
each listed the platforms drifted apart: one learned macOS, neither
learned Windows.

## Knows
- the opener per platform: `open` (darwin), `rundll32
  url.dll,FileProtocolHandler` (windows), `xdg-open` (every other GOOS)

## Does
- openerCommand(goos, target): the program and arguments for that
  platform. Pure, so every platform is testable from any one.
- OpenExternal(target): start the opener for the running platform and
  return without waiting for it (R411); the child is reaped in the
  background so the long-running server leaves no zombie.

## Collaborators
- UIOpener (`ark ui`): opens the browser on the UI URL
- Server (mcp:open): opens an indexed file

## Sequences
- seq-search.md (Flow: Click to Open)

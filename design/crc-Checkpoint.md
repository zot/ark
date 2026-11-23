# Checkpoint
**Requirements:** R287, R3997, R3998

`ark ui checkpoint` (save/list/rollback/diff/clear/baseline/count/update/local)
as a thin delegation to Frictionless's `github.com/zot/frictionless/checkpoint`
package. ark holds no fossil machinery: verb semantics, output, the fossil
lookup and the safety contract are the package's, specified by Frictionless's
`specs/checkpoint.md`. ark supplies the apps directory, the output stream, and
the app-console refresh hook.

## Knows
- apps directory: `<arkDir>/apps` (`appSourceDir`)

## Does
- cmdUICheckpoint(args): run uiCheckpoint with stdout; a returned error
  goes to stderr and the process exits 1 (R287, R3997)
- uiCheckpoint(args, out) error: `checkpoint.Command(args, <arkDir>/apps,
  out, notifyCheckpointChange)`, the one call that wires ark to the
  package (R3997, R3998)
- notifyCheckpointChange(): best-effort `POST /api/ui_run` on the server
  socket running `if appConsole then appConsole._checkpointsTime = 0 end`;
  no server, no request, no error (R3998)

## Collaborators
- CLI: the `ui checkpoint` command-tree node dispatches each verb to
  cmdUICheckpoint (crc-CLI.md, R287)
- frictionless/checkpoint: `Command` runs the verb and calls the hook
  after a verb that changed checkpoints
- ark server: `/api/ui_run` executes the refresh Lua in the UI session

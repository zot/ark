# UI App Checkpoints

Go. Linux, macOS, Windows.

`ark ui checkpoint CMD APP [ARG]` keeps per-app fossil checkpoints for the
apps under ark's home, so an agent building an app can save, compare and roll
back as it works. The verbs are `save`, `list`, `rollback`, `diff`, `clear`,
`baseline`, `count`, `update` and `local`.

## ark delegates; Frictionless owns the machinery

ark has no checkpoint machinery of its own. `ark ui checkpoint` runs
`checkpoint.Command` from the `github.com/zot/frictionless/checkpoint` package,
the same code the frictionless binary runs (DECIDED, Bill, 2026-11-20). The
package's spec, Frictionless's `specs/checkpoint.md`, owns everything about what
a verb does:

- each verb's behavior, arguments and output;
- finding fossil: `~/.claude/bin` first, then `PATH`, as `fossil.exe` on
  Windows. Keeping `~/.claude/bin` first is deliberate: it lets us control which
  fossil Claude uses;
- the safety contract: the checkout bound to the app's own repository and
  verified before acting, opens that never extract over the working tree,
  branch switches that never touch it, every fossil step checked, commits that
  hash content, and a baseline that replaces the old repository only after
  every preserved branch has been restored into the new one.

That spec wins on any question about checkpoint behavior. This one says only
what ark supplies.

## What ark supplies

- **The apps directory**: `<ark home>/apps`, so `APP` names a directory there.
- **Output**: what the command prints goes to stdout. An error the package
  returns is printed on stderr, and the command exits 1.
- **The UI refresh**: after a command that changed checkpoints, ark tells
  app-console to refresh its checkpoint display, by running
  `if appConsole then appConsole._checkpointsTime = 0 end` in the UI session
  through the server's `/api/ui_run`. This is best effort: with no server
  running it does nothing, and it never changes the exit status. Which commands
  count as changing checkpoints is the package's call.

## History

Until 2026-11, ark carried its own Go port of the checkpoint machinery. The
2026-07-23 incidents (fossil walking up into an enclosing checkout, branch
saves extracting trunk over the working tree, fossil failures swallowed) were
fixed there first, and Frictionless's package adopted those fixes. Adopting the
package in turn fixed four defects ark's port still had: a baseline that deleted
the old repository before restoring the preserved branches, so a failed restore
lost them (gap O225); preserved branches matched by substring, so
`local-experiment` read as `local`; fossil looked for only in `~/.claude/bin`
(gap O283); and an ignore-glob that let `original.fossil` into the first save
after an install.

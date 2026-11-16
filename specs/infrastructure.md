# Infrastructure — Cluster 3

Operational improvements: reload stability, event visibility,
project bootstrap, and status enrichment.

Language: Go (server), Lua (UI). Environment: Linux (primary), macOS.

## ark ui reload — port persistence

`ark ui reload` restarts the ui-engine without changing the HTTP
port, so the browser page reconnects on its own through ui-engine's
WebSocket reconnect logic.

Reload:
- Stops the current ui-engine instance
- Starts a new one on the same port, passed to `flib` as its
  preferred port
- If that port is taken, follows the `[ui] port_fallback` rule in
  [embedded-ui.md](embedded-ui.md), "The UI port"

Second browser tab: if a second WebSocket connection arrives while
one is already active, the UI should show a message: "there is
already a connection — use the other tab instead." This prevents
confused state from two tabs driving the same session.

## MCP event pulse indicator

The 9-dot app grid button in the Frictionless status bar should
pulse while the MCP shell is waiting for Claude to respond to a
tool call. This replaces raw event count text that currently
overlaps content.

- Pulse animation on the grid button (CSS class toggle)
- Tooltip shows pending event count
- No permanent screen real estate consumed
- Pulse stops when event resolves (Claude responds or timeout)

This is a Lua + CSS change in the ark app and/or Frictionless
status bar. The event state already exists in the MCP shell —
this just visualizes it.

## ark install — project bootstrap

`ark install` (alias for `ark ui install`) is the single command
to connect a project to ark. Run in any project directory:

1. **Bootstrap server.** Run `ark init --if-needed` internally.
   If `~/.ark/` doesn't exist, set up everything. If it does,
   no-op. Start server if not running.

2. **Symlink skills.** Create symlinks in the project's
   `.claude/skills/` pointing to `~/.ark/skills/`. Includes
   the ark skill (search/recall) and the UI skills (ui, ui-fast,
   etc.). Symlinks, not copies — upstream updates flow through.

3. **Symlink agents.** For each agent file in `~/.ark/agents/*.md`,
   create a symlink in the project's `.claude/agents/` pointing to it.
   Globbed rather than a hardcoded `ark.md`, so install never drifts
   from the bundled agent set (the ark agent is split into
   `ark-franklin.md` / `ark-messenger.md` / `ark-searcher.md`). Warn
   once naming the agents dir if none are found.

4. **Crank-handle output.** Print a prompt instructing Claude to
   add `load /ark first` to the project's CLAUDE.md. The binary
   cannot edit CLAUDE.md intelligently; the crank-handle prompt
   is designed for any model tier to follow.

The README-driven install flow: user tells Claude "install ark",
Claude checks for `~/.ark/ark`, downloads if missing, runs
`~/.ark/ark install`. One chain, self-resolving.

## UI status endpoint — connected browsers

`ark ui status` and `GET /status` should report browser connection
state:

- Number of connected browsers (WebSocket connections)
- Replace the current session count (always 1 for embedded) with
  browser count

Server-side: `mcp:status()` in Lua already returns status info.
Ark wraps it via `WithLua` to add ark-specific fields, or queries
the ui-engine directly for connection count.

The `ark ui status` CLI command should output:
```
ui: running (port 8080)
browsers: 1
indexing: false
```

When no UI is running:
```
ui: not available
```

The port lines follow the `[ui]` rule in [embedded-ui.md](embedded-ui.md),
"The UI port". On a fallback port, the taken port is named:
```
ui: running (port 38211; port 4214 was taken)
```

When the UI did not start because its port was taken and
`port_fallback` is false, that is said instead of `ui: not available`:
```
ui: not running (port 4214 was taken and [ui] port_fallback is false)
```

`ark status` prints the same `ui:` line.

## Tilde expansion in paths

`~` and `~user` are expanded wherever ark accepts path patterns:
ark.toml fields (include, exclude, system_exclude, search_exclude, source dirs),
CLI filter-stack `-files` rows, and any other glob or path argument.
Tilde expansion happens on every surface; the *anchoring* of an
unanchored pattern is what differs by surface (see
[main.md](main.md#glob-patterns)).

`~` expands to the current user's home directory.

`~user` expands to another user's home directory. First tries
the OS user database (`os/user.Lookup`). If that fails (user not
in passwd, Windows without domain, etc.), falls back to
`~/../user` — the sibling directory heuristic that works across
platforms when home directories share a common parent.

Expansion happens once at the boundary — config load and CLI
flag parsing — before paths reach the matcher or search engine.
After expansion, all paths are absolute. The `~` form is a
convenience for humans writing config; internal code always sees
expanded paths.

# Embedded UI Engine

Ark bundles Frictionless as a Go library (via the `flib` package),
which in turn bundles the ui-engine. One binary, one process, serves
everything: the ark API (including Frictionless endpoints) and the
browser UI.

Language: Go. Environment: Linux (primary), macOS.

## One binary

The ark binary imports `github.com/zot/frictionless/flib` which
provides the full Frictionless stack (ui-engine, MCP tools, Lua
session, themes, apps). No separate binary is needed. The user
downloads one thing, runs one command, gets everything.

## Unified home directory

`~/.ark/` is the home for everything — database, config, and UI
assets side by side:

```
~/.ark/
├── index.db                # the index
├── ark.toml                # ark config
├── ark.sock                # ark API socket
├── logs/                   # server logs
├── tags.md                 # tag vocabulary
├── html/                   # ui-engine static assets
├── lua/                    # main.lua + one activation link per app
├── apps/                   # frictionless apps
│   └── ark/                # the ark management app
└── ui-port                 # ui-engine HTTP port
```

The ui-engine's `Server.Dir` points to `~/.ark/`. How the runtime
finds, loads and hot-reloads apps under it is specified by the
ui-engine and Frictionless repos (app discovery, and the `mcp` app
loader); ark passes the names of the apps its bundle ships as
`flib.Config.BuiltinApps`, so those rank first when viewdef names
collide. The ui-engine
creates and manages `ui-port` and the standard Frictionless directory
structure. Ark's own files (index.db, ark.toml, ark.sock, logs/)
coexist without collision.

## Two listeners

`ark serve` starts two listeners in one process:

1. **Unix socket** (`ark.sock`) — the ark API plus Frictionless
   `/api/*` routes (mounted via `flib.RegisterAPI`). Search, index,
   tags, config, and all UI operations share this single transport.
   Every session uses it via the `ark` CLI.

2. **HTTP port** (written to `ui-port`) — the ui-engine browser
   server. Serves HTML, handles WebSocket connections for live UI
   updates. The user's browser connects here.

   Frictionless's documentation, `GET /api/resource/` (the files under
   `~/.ark/resources/`), is served here as well, since the browser's
   Documentation link can reach nothing on the unix socket. It is the one
   Frictionless `/api/*` route mirrored on this port; the rest stay on the
   socket. The route is more specific than ui-engine's own `/api/` catch-all,
   which answers anything else under `/api/` (measured 2026-11-12: before the
   mirror, `GET /api/resource/` on this port got that catch-all's 405).

The embedded ui-engine also opens its own backend control socket
(the legacy packet-protocol transport). In embedded mode nothing
dials it — the browser uses the HTTP port, the CLI uses `ark.sock`,
and `ark ui` runs Lua in-process — so it is vestigial, but it is
still created. `flib` sites it per-instance at `$DIR/ui.sock` (rather
than the ui-engine's shared `/tmp/ui.sock` default), so `--dir`
isolates the **whole** socket layer: a disposable or second `ark`
can run alongside the live one without the two colliding. The
publisher port (`25283`, the bookmarklet channel) stays global by
design.

## Server lifecycle

The ark API server starts first (bind socket, open DB, begin
reconciliation). Then `flib.Start()` launches the ui-engine browser
server, and `flib.RegisterAPI(mux)` mounts Frictionless endpoints
on ark's unix socket mux.

On shutdown (SIGTERM/SIGINT), both servers shut down gracefully.
`flib.Shutdown()` runs first, then the ark API server closes the
database.

If the ui-engine fails to start (port conflict, missing assets),
the ark API server continues running. The UI is optional — ark
works without it. Log the error and carry on.

## The UI port

The UI's HTTP port is set in `ark.toml` by the `[ui]` table:

```toml
[ui]
port = 4214            # 0 means a random port at every start
port_fallback = true   # if the port is taken, take a random one
```

**`port` defaults to 4214.** A fixed port gives the UI a stable address.
The browser keys local storage, cookies and site permissions by origin,
and the port is part of the origin, so a random port makes every restart
a new site and turns every bookmark into a dead link. 4214 is "4Я|<"
(A as 4, a mirrored R as 2, K as `|<`), and it sits below both
ephemeral port ranges (Linux 32768 to 60999, Windows 49152 and up), so
the OS will not hand it to some other program's outgoing connection.

**`port_fallback` defaults to true.** Before the UI starts, ark checks
that the port is free by binding it and letting it go. If the port is
taken and `port_fallback` is true, the UI starts on a random port
instead, the log says so, and `ark status` and `ark ui status` show the
port that was taken beside the one in use. A desktop user is better
served by a running ark on another port than by one with no UI. If
`port_fallback` is false, the UI does not start: the log names the taken
port, the ark API server keeps running as it does for any other UI
failure, and both status commands say the UI is not running and why.

The check and the ui-engine's own bind are separate steps, so another
program could take the port in between. That case is an ordinary UI
start failure, logged, with no fallback.

`ark ui reload` keeps the port the UI already has and follows the same
rule when that port is taken. A reload after a fallback therefore stays
on the fallback port; restarting the server is what brings the UI back
to the configured one. The `[ui]` keys are read when the UI starts, so a
change to them takes effect at the next server start.

On Windows an immediate re-bind of the same port succeeds after a clean
`ark stop`, with browser connections held open, and across `ark ui
reload` (measured 2026-11-16 on Windows 11 build 26200). So the fallback
guards against a port some other program holds, not against ark's own
restart.

## ark ui command

`ark ui` with no subcommand (and `ark ui open`, the same command) opens
the browser to the UI, starting the server first when none is running
(DECIDED, Bill, 2026-11-16). It is the one way in for someone who does not
live in a terminal, so it does not ask them to run `ark serve` first.

- **No server running.** `ark ui` starts `ark serve` in the background from
  its own executable, the way `ark ui install` does (no console window on
  Windows, its own process group, out of the caller's job), says it is
  starting the server, and waits up to 60 seconds for the server's own status
  (`GET /status`) to report its UI running on a port. Starting the server
  starts only what `ark serve` starts; it never starts a Claude session.
- **A server already running.** `ark ui` waits at most 5 seconds for that
  same report, which covers a server that is still starting.
- **The port** comes from the server's status, not from the `ui-port` file,
  so a file left behind by a server that died is never opened.
- **Failure.** A server that cannot be started, or a UI the status does not
  report in time, is an error: `ark ui` says which and exits 1. A browser that
  cannot be opened is not; it prints the URL to visit instead.

**On Windows, from the Start Menu.** The Start Menu shortcut (setup step 8,
[main.md](main.md)) runs `ark.exe ui`, and `ark.exe` is a console program, so
Windows gives it a console window of its own. When `ark ui` finds it is the
only process attached to its console (started from the shortcut or Explorer,
not from a terminal), it hides that window at once, and reports any failure,
or the URL of a browser it could not open, in a message box instead, since no
one would see the console. The shortcut also starts it minimized, so at most a
taskbar button flickers before the hide. Run from a terminal, `ark ui` shares
that terminal's console and hides nothing.

`ark ui` also serves as the gateway for all UI operations,
replacing the `.ui/mcp` shell script:

- `ark ui run '<lua>'` — execute Lua code in the UI session
- `ark ui display <app>` — display an app in the browser
- `ark ui event` — wait for next UI event (long-poll, 120s timeout).
  Errors while a Luhmann orchestrator owns event routing, which reroutes
  these same events onto its own tube; see the `events` verb in
  [luhmann.md](luhmann.md). Unaffected when no orchestrator has asked.
- `ark ui checkpoint <cmd> <app> [msg]` — manage app checkpoints
  (fossil-backed; delegated to Frictionless's `checkpoint` package, see
  [ui-checkpoints.md](ui-checkpoints.md))
- `ark ui audit <app>` — run code quality audit
- `ark ui status` — ui-engine server status
- `ark ui open` — open browser to current session

All subcommands communicate via the unix socket (`ark.sock`), same
transport as every other ark command. Skills and agents use
`~/.ark/ark ui run '...'` — the same binary they already have
approved, no separate script.

### Opening a browser or a file

Ark has one way to hand a URL or a file to the desktop: the system's
own opener, `open` on macOS, `rundll32 url.dll,FileProtocolHandler` on
Windows, and `xdg-open` everywhere else. `ark ui open` uses it for the
browser, and `mcp:open` uses it for an indexed file
([app-search.md](app-search.md)). Each call site once listed the
platforms itself, and neither listed Windows, so on Windows `ark ui open`
could never open a browser. When the opener cannot be started, `ark ui
open` prints the URL so the user can visit it by hand.

## ark install populates UI assets

`ark install` sets up `~/.ark/` with the UI assets: html/, the ark
app in apps/ark/, and the linkapp/mcp scripts. The standard
Frictionless directory structure is created. This is part of the
existing `ark install` bootstrap — the UI assets are one more thing
it sets up.

The ark app (apps/ark/) and all Frictionless assets ship embedded in
the binary via zip-graft (see specs/bundle-assets.md). Setup extracts
them to `~/.ark/` and activates each bundled app with one directory link
`lua/<app>` (see `ark setup` in main.md).

## App activation links

An app is active when `~/.ark/lua/APP` links to `~/.ark/apps/APP`. Making,
removing, listing and repairing those links is Frictionless's `applink`
package (`github.com/zot/frictionless/applink`), run with `~/.ark` as its base
directory; ark keeps no activation code of its own, so fixes flow from
Frictionless. `applink` owns the link's form and every rule about it (its
`specs/applink.md`): a relative symlink `../apps/APP` on Unix, so a moved
`~/.ark` keeps resolving, and a junction on Windows; an app whose directory
is missing is refused, as is an app name holding a path separator or `..`;
a real directory at `lua/APP` is never replaced or removed; and links from
the old per-file scheme (`lua/APP.lua`, `viewdefs/` links into the app) are
removed on add and remove.

`ark ui linkapp add|remove|list [APP]` is `applink`'s own command run against
`~/.ark`: `add` activates, `remove` deactivates, `list` names the active apps,
and each prints what `applink` prints. An error is printed and exits 1.

Before starting the ui-engine, `ark serve` runs `applink`'s repair over
`~/.ark`, logging to the server log: a link that no longer resolves is made
again when its app directory exists and reported and left when it does not. A
junction stores an absolute target, so this is what lets a moved `~/.ark` heal
on Windows. The repair never creates a link that was not there: deactivating
an app survives a restart. Updates to the ark binary bring new UI assets —
`ark init` refreshes them.

## Viewdef conflicts

When two active apps ship a viewdef of the same name, the ui-engine
registers only one of them. Built-in apps (the ones ark's bundle ships) rank
first, then user apps alphabetically, and the first source wins. The
ui-engine logs each conflict. `ark ui conflicts` lists the conflicts that
exist now, one per losing copy, naming the viewdef, the winning app and its
file, and the losing app and its file. When there are none it says so.

The list comes from the ui-engine's own resolver, whichever way it is
reached, so the CLI, the log, and Lua's `ui.viewdefCollisions()` always
agree. With a server running, the CLI asks the server, and the server
answers from its running ui-engine (or computes it from disk when its UI is
not running). With no server, the CLI computes it from `~/.ark` with ark's
built-in app list and needs no server.

## The app reaches the server in-process

The ark app (`apps/ark/`) runs inside the ark server, so it reaches the server's
operations in-process rather than by spawning the ark binary. ark gives every UI
session one host operation (ui-engine `specs/host-ops.md`):

```lua
ui.arkOp(target, field, method, path, body)       -- result in target[field]
ui.arkOp(target, field, method, path, body, cb)   -- then cb(result, err)
```

- `method` and `path` name one of the server's routes exactly as the CLI's proxy
  calls it, such as `"POST", "/config/add-source"` or `"GET", "/status"`. `body`
  is a Lua table encoded as the route's JSON request body, or nil for none; an
  empty table encodes as a JSON object (`{}`), never an array.
- The call returns at once. The request is served through the server's own
  route table, in-process: no socket and no child process, and the same
  handler the CLI reaches, so the semantics are the CLI's.
- A 2xx reply's JSON becomes the result as plain Lua values (tables, strings,
  numbers, booleans); an empty reply is nil. Any other status is the
  operation's error, naming the method, path and status, with the reply's text.
- It has no deadline: a route runs to completion, as it does for a CLI call.
- Every session has it, including sessions the UI creates later: ark registers
  it through flib's per-session setup hook once per UI runtime, at startup and
  again after a UI reload, which builds a new runtime.

## No MCP server for ark

Ark is accessed via the CLI. Ark itself does not register as an MCP
server. See VISION.md for the rationale.

Agents drive the UI via `ark ui` subcommands — no separate shell
script, no MCP registration. `~/.ark/ark ui run '...'` works from
any agent depth, any session.

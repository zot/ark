# Sequence: Server Startup
**Requirements:** R3947, R3949-3952

Covers `ark serve` startup including highlander check and
reconciliation sequence.

## Participants
- CLI
- Server
- DB
- Scanner
- Indexer
- Store
- ui-engine (cli.Server)

## Flow

```
CLI ──> Server.Serve(dbPath, opts)
         │
         ├──> Server.BindSocket(socketPath)
         │     ├── attempt net.Listen("unix", socketPath)
         │     ├── if error (address in use) → "another server is running", exit 1
         │     └── if stale socket file exists but bind succeeds → ok (OS cleaned it)
         │
         ├──> Server.WritePID(pidPath)
         │     └── write os.Getpid() to file outside db dir
         │
         ├──> DB.Open(dbPath)
         │     ├── microfts2.Open (creates the index database)
         │     └── Store.Open (receives *bbolt.DB) — Store + Librarian share it;
         │          EC chunk embeddings live in the ark bucket (R1910)
         │
         ├──> Server.EnsureArkSource()
         │     └── ensure ~/.ark is a source (hardcoded, not in ark.toml)
         │
         ├──> if !noScan:
         │     ├──> Server.StartWatching(source dirs + ark.toml)
         │     │     └── fsnotify watches before reconciliation
         │     │         so nothing changes unseen during scan
         │     │
         │     └──> Server.Reconcile()
         │           └── see seq-reconcile.md
         │
         ├──> Server.StartUIEngine(dbPath)
         │     ├── ui := [ui] table, read on the DB actor
         │     ├── choice := chooseUIPort(ui.EffectivePort(), ui.EffectivePortFallback())
         │     │     ├── port 0 → 0, no check
         │     │     ├── listen 127.0.0.1:port, close → free: port
         │     │     └── taken → fallback ? 0 (taken=port, logged) : refused
         │     ├── if refused → uiPortTaken = port, log, continue without UI
         │     ├── rt := flib.New(Config{Dir, Host, Port: choice.port})
         │     ├── go rt.Start()
         │     ├── if error → log warning, continue without UI
         │     └── ui-engine writes ui-port, mcp-port to dbPath
         │
         └──> http.Serve(listener, router)
               └── blocks, serving requests until shutdown
```

## Flow: UI Reload (keep port)

```
CLI ──> POST /api/reload (via unix socket)
         │
Server ──> ReloadUIEngine()
            │
            ├──> savedPort = uiPort (from initial start)
            │
            ├──> uiRuntime.Shutdown(ctx)
            │     └── ui-engine cleans up sessions, closes port
            │
            ├──> choice := chooseUIPort(savedPort, [ui] port_fallback)
            │     ├── taken + fallback → port 0, uiPortTaken = savedPort, logged
            │     └── taken + no fallback → uiPortTaken = savedPort, return error, UI down
            │
            ├──> uiRuntime = flib.New(Config{Dir, Host, Port: choice.port})
            │     └── Port field tells ui-engine to bind same port
            │
            ├──> uiRuntime.Configure()
            ├──> uiRuntime.Start()
            │
            ├──> RegisterLuaFunctions()
            │     └── re-register mcp:indexing() on new Lua session
            │
            ├──> uiRuntime.RunLua(`mcp:display("ark")`)
            │
            └──> browser reconnects via WebSocket auto-reconnect
```

The port check and ui-engine's bind are separate steps; a port taken
between them is an ordinary start failure, with no fallback (R3949).
ui-engine opens its backend socket before the TCP bind, so ark checks
the port first rather than retrying a failed Start.

## Shutdown

```
Signal (SIGTERM/SIGINT)
  │
  ├──> if watcher != nil: watcher.Close()
  │     └── stop filesystem watches
  │
  ├──> if uiServer != nil: uiServer.Shutdown(ctx)
  │     └── ui-engine cleans up sessions, closes ports
  │
  ├──> listener.Close()
  │     └── stops accepting new ark API requests
  │
  └──> db.Close()
        ├── Store.Close (ark bucket — EC records included)
        └── microfts2.Close (closes the index database)
```

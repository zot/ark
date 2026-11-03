# Graphic User

A Windows user runs ark from the desktop and expects a window. Ark's window is
the browser UI, and nobody has opened it on Windows yet. Windows support so far
has proven the command line, setup, update and the winget package; the UI was
never part of it. This carve covers what it takes for a desktop user to install
ark and land in the UI, and to get back to it afterward.

Opened by Bill, 2026-11-03.

## Status

- [x] ~~**Item 1 — a browser opener that works on Windows.**~~ **LANDED (2026-11-03 — `#202`.)**
      `/mini-spec`. See Item 1.
- [x] ~~**Item 2 — UI first light, driven from Linux.**~~ **LANDED (2026-11-03 — `#204`.)**
      Needs Item 1 only for `ark ui` itself. See Item 2.
- [x] ~~**Item 3 — the desktop check.**~~ **LANDED (2026-11-03 — `#207`.)** Bill, as a
      standard user at the VM's viewer. Needs Item 1. See Item 3.
- [ ] **Item 4 — land in the UI after install.** **OPEN (not queued.)**
      `/mini-spec`. See Item 4.
- [ ] **Item 5 — a Start Menu entry.** **OPEN (not queued.)** `/mini-spec`.
      See Item 5.
- [ ] **Item 6 — an `initial_ui` setting, or not.** **OPEN (not queued.)** An
      open fork; see Item 6.
- [ ] **Item 7 — Luhmann on the main page.** **OPEN (not queued.)**
      `/ui-fast`. See Item 7.
- [ ] **Item 8 — the Luhmann view updates on launch and stop.** **OPEN (not
      queued.)** `/ui-fast`. A bug. See Item 8.
- [ ] **Item 9 — a `bloodhound` search choice while Luhmann runs.** **OPEN
      (not queued.)** `/ui-fast`. See Item 9.
- [x] ~~**Item 10 — ship ark's defaults, not a home directory.**~~ **LANDED (2026-11-03 — `#203`.)** `/mini-spec`. See Item 10.
- [ ] **Item 11 — bring the first-run tutorial up to date.** **OPEN (not
      queued.)** `/ui-fast`. See Item 11.
- [ ] **Item 12 — remove the claude-panel app.** **OPEN (not queued.)** See
      Item 12.
- [ ] **Item 13 — documentation links use the UI port.** **OPEN (not
      queued.)** See Item 13.
- [ ] **Item 14 — `compressPath` handles Windows paths.** **OPEN (not
      queued.)** `/ui-fast`. Traced; the repair is left. See Item 14.
- [ ] **Item 15 — Luhmann's setup page: find or install the CLI, then sign in.**
      **OPEN (not queued.)** `/mini-spec`. See Item 15.
- [ ] **Item 16 — reuse the Claude desktop app's copy of the CLI.** **OPEN (not
      queued.)** `/mini-spec`. Windows first. See Item 16.
- [ ] **Item 17 — send Frictionless its Windows fixes.** **OPEN (not queued.)**
      A `requests/` message to the frictionless project. See Item 17.
- [ ] **Item 18 — trace the view-list error on every page load.** **OPEN (not
      queued.)** See Item 18.
- [ ] **Item 19 — clicking a file in the source view opens it.** **OPEN (not
      queued.)** `/ui-fast`. See Item 19.

## What prompted it

Bill asked about an ark.toml option so the browser pops open on Windows, on a
suspicion that the UI had never been tried there. Reading the code confirmed
it: **`ark ui` cannot open a browser on Windows.** `cmdUIOpen`
(`cmd/ark/main.go`, near line 4578) tries `xdg-open` and then `open`, and
neither exists on Windows, so it always prints "could not open browser". The
Lua file-open in `server.go` (near line 6479) has the same gap: `open` on
darwin, `xdg-open` everywhere else.

The opener is only the first thing found. Page load, the asset paths, the
websocket, and the managed-pty browser transport are all unmeasured on Windows.

## Items

- **Item 1.** One opener function for URLs and files, used by both call sites,
  with a Windows branch. `rundll32 url.dll,FileProtocolHandler <target>` is the
  usual choice; `cmd /c start "" <target>` also works but has quoting traps.
  Two call sites that each spell out the platform list is how one of them got
  darwin and the other did not, so they should share one function.

  Found while doing it: Frictionless has a third opener of its own
  (`internal/mcp/tools.go`, the browser-open tool) whose Windows branch is
  `cmd /c start <url>`. cmd reads an unquoted `&` as a command separator, and
  that tool appends `&conserve=true` to a URL that already has a query, so the
  URL is cut short there (read from the code and cmd's parsing rules, not
  measured on Windows). Not fixed here (it is Frictionless's code); it wants
  the same `rundll32` form, sent upstream.

- **Item 2.** Start `ark serve` on the test VM as a scheduled task (the harness
  for anything a Windows desktop would run), forward its UI port to Linux with
  `ssh -L`, and drive the UI with Playwright. This covers page load, assets,
  the websocket and the pty transport without anyone at the viewer. It cannot
  show anything the desktop does, such as how Windows hands off a browser
  launch; that is Item 3.

  **First run, 2026-11-03** (`windows-gpu`, HEAD after #202, fresh install in
  `C:\gu` as `zot`, server as a scheduled task, UI through `ssh -L`). Works:
  the page loads, the websocket session connects, viewdefs load from all six
  apps, ark search returns results with Windows paths and renders previews.
  Found, none fixed yet:

  1. **The template `install/ark.toml` ships Bill's home directory**:
     `search_exclude = ["/home/deck/.claude/projects/**",
     "/home/deck/.ark/schedule/**"]`, since `f453288` (2026-06-24), so every
     install on every platform has it, and on anyone else's machine neither
     path matches. `search_exclude` already expands `~`
     (`expandTildeList`), so `~/.claude/projects/**` is the likely fix;
     whether the glob then matches backslash paths on Windows is unmeasured.
  2. **First-run tutorial can lock the page.** Its backdrop covered the whole
     page while its card stayed parked at (−9999, −9999), so the "Check for
     Updates?" dialog showed but could not be clicked. The console had the
     cold-load race the tutorial viewdef already documents
     (`window._tutReposition is not a function`), and the reload kick did
     not recover it. **Not yet known to be real for a user:** the tunnel adds
     latency to a timing race, so the harness may be what lost it. Item 3
     (a browser on the VM itself, no tunnel) settles that.
  3. **The App Console lists no apps.** It finds them with
     `io.popen('ls -1d "<dir>"/*/ 2>/dev/null')`; on Windows `io.popen` runs
     cmd.exe, which has neither `ls` nor `/dev/null`. The Frictionless apps
     (app-console, claude-panel, prefs, mcp) make 31 such shell calls between
     them; ark's own app makes none, and ark's copy of mcp none that run
     (the one hit is tutorial prose). Frictionless's code, so upstream.
  4. **The Documentation link is `http://localhost:0/api/resource/`**, port 0.
     Not yet compared with Linux.
  5. **A source label mixes forms**: `~/…C:\gu\.claude\project…` beside a
     correct `~\.ark`. Not yet traced.

  Also seen and not Windows-specific: `Error synchronizing view list: Attempt
  to index Lua table that is not an array` on every page load (13,224 times
  in the Linux server's log). Not tested yet: the managed-pty browser
  transport, and anything Luhmann.

- **Item 3.** As the honest default user (standard account, no extra rights),
  at the desktop: run `ark ui` and confirm a browser opens on the UI, then open
  a file from the UI and confirm it opens. Only a real desktop session can show
  this, since ssh sessions differ from the desktop in ways that have already
  produced false answers once (junction traversal).

  **First run, 2026-11-03** (Bill, as `zot` at the `windows-gpu` desktop, HEAD
  after #202 installed by `_winget-install`, index rebuilt from format 2):
  `ark ui` opened the browser on the UI, so `OpenExternal`'s Windows branch
  works live. The tutorial started, its card showed, and skipping it worked;
  the update dialog took the click. A click on a search result opened
  `~\.ark\apps\ark\TESTING.md` in its default app, so `mcp:open` works live
  too. Then the two paths `rundll32 url.dll,FileProtocolHandler` was most
  likely to get wrong, since it receives the rest of its command line raw and
  Go quotes an argument that holds a space: `storage\notes test\a b.md` and
  `storage\notes test\é.md` (both holding `mluba`), clicked from search results,
  both opened. Not yet run: the same checks as `arkfresh` (whose install is still 0.5.4,
  before #202). Opening from the source view is Item 19.

- **Item 4.** When `_winget-install` finishes a fresh setup, start the server
  and open the UI once, so the user lands somewhere instead of at a closed
  installer. Only on a fresh install; an upgrade should not pop a tab.

- **Item 5.** A Start Menu shortcut, "Ark", that runs `ark ui`: start the
  server if it is not running, then open the browser. This is how desktop users
  launch an app, and because it is an explicit action it never surprises
  anyone. Whether `ark ui` should start a server it finds down is part of this
  item.

- **Item 6.** The original question. The risk in an ark.toml key that opens the
  browser on every `serve` start is the restart: `ark stop` plus restart, an
  update swap, and a task-launched server would each open a new tab. With
  Items 4 and 5 in place the key may not be needed. If it is, it should fire
  only when a person starts the server directly, never on a restart. The
  answer depends on a question not yet settled: **does ark on Windows start at
  login, or only when the user launches it?** If it starts at login, Item 5's
  shortcut becomes "open the UI", and a separate auto-open setting starts to
  make sense.

Items 7 to 9 are Bill's notes from 2026-11-03 on the UI itself, so that a
desktop user, who has no terminal habit to fall back on, can run Luhmann and use
it without leaving the page.

- **Item 7.** Luhmann's status, plus launch and stop controls, on the main ark
  page, to the left of the search bar. Launching stays an explicit user action
  (ark never starts a paid Claude session on its own), and a button is exactly
  that.

- **Item 8.** Keep the launch button in the Luhmann view as well. That view's
  body does not update when Luhmann launches or stops: the change shows only
  after clicking away and back. Fix it here, since Item 7 adds a second place
  that changes the same state, and both views must follow it.

- **Item 9.** When Luhmann is running, put a `bloodhound` choice at the top of
  the search selector. When the user starts Luhmann from the UI, select it.
  When Luhmann stops, the choice goes away; what the selector falls back to is
  left open for now.

Items 10 to 14 came out of Item 2's first run; Bill's calls on each,
2026-11-03.

- **Item 10.** First-run finding 1. The template `install/ark.toml` sets
  `search_exclude` to two paths under `/home/deck`, and a set list replaces
  the built-in default (R3583), so the default never applies on a fresh
  install. Remove the template's line so the default governs, and decide
  whether `~/.ark/schedule/**` joins `defaultSearchExclude`, which is a single
  string today with two users (`config.go` and `config_test.go`). The
  schedule directory is already in `system_exclude`'s default (R3581), which
  fences it in every search mode (R3584).

- **Item 11.** First-run finding 2. The tutorial must show the first time ark
  starts, and it is out of date. Update its steps, and make sure it cannot lock
  the page: on the first run its backdrop covered everything while its card
  stayed off screen, so the update dialog under it could not be clicked. At
  Bill's desktop the same day, with no tunnel, the card showed and the dialog
  worked, so the lockup was most likely the harness's latency losing the
  cold-load race (one run each way). The content update stands either way.

- **Item 12.** First-run finding 3, in part. claude-panel is outdated and
  should go. Its absence from the App Console on Windows is the shell-call
  problem, which stays with Frictionless.

- **Item 13.** First-run finding 4. The Documentation link points at
  `http://localhost:0/api/resource/`. Those links should use the UI port.

- **Item 14.** First-run finding 5, renamed 2026-11-03 once traced (it was
  "trace the mixed source label"). The first source shows as
  `~/…C:\gu\.claude\project…` beside a correct `~\.ark`. Find where the
  label is built and why one path takes a different route.

  **Traced (2026-11-03).** The label is `compressPath` (`apps/ark/app.lua`),
  and every rule in it assumes `/`. The Claude-projects rule compares against
  `HOME .. "/.claude/projects/"`, which a Windows path never matches, so the
  source falls through to the long-home-path rule, `"~/…" ..
  fullPath:match("([^/]+)$")`. With no `/` in the path, that "last component"
  is the whole path, giving `~/…C:\gu\.claude\projects…`. `~\.ark` came out
  right only because it is under the 30-character threshold, where the one
  step that is separator-blind (swapping `HOME` for `~`) is all that runs.
  The source is Luhmann's chat directory, `C:\gu\.claude\projects\C--gu--ark-luhmann`
  (added automatically, and still missing because Luhmann never ran there);
  on Linux the same rule labels it `Project: luhmann`. The repair is to
  make `compressPath` treat `\` as a separator too, and to have it join with
  the separator the path already uses. `/ui-fast`.

- **Item 15.** Only Luhmann needs the Claude Code CLI. When it is missing or
  signed out, `ark luhmann launch` and the UI's Luhmann start button both go to
  one page that ark serves: it confirms, finds or installs the CLI, and signs it
  in (Bill, 2026-11-03). DECIDED (Bill, 2026-11-03): the page is a plain HTTP
  path on the UI server, like `/content` and `/luhmann/pty`, not part of the
  Frictionless machinery, so the UI's start button only needs to link to it. The terminal command prints the page's URL and opens it
  with `OpenExternal` (#202). The two conditions are checked separately, so a
  user with a signed-in CLI never sees the page: is there a CLI (Item 16's
  order), and does `claude auth status` (JSON, `"loggedIn"`) say signed in. An
  install runs Anthropic's own installer after the user confirms, then is called
  by its full path, since the installer's PATH change does not reach a running
  server. Sign-in runs `claude auth login` from the server; the CLI opens the
  browser itself, the page shows the URL it prints as a fallback, and polls
  `claude auth status` until it reads signed in.

  **Closing test, moved here from Item 2 (Bill, 2026-11-03).** Item 2 could not
  reach the managed-pty browser transport or anything Luhmann, because both
  need a hosted Claude session and the test VM had no signed-in CLI. Once this
  page signs one in: launch Luhmann on Windows from the UI, attach the pty view
  in the browser, and check that it renders, takes input, resizes and repaints,
  then that stop works. That is Item 2's remaining scope, and this item is not
  finished until it has run.

  Why there is no shortcut, measured 2026-11-03 on `windows-gpu`: the desktop
  app keeps its sign-in to itself. Its own copy of the CLI, run outside the app,
  reports `"loggedIn": false`, and no documented command or API lets an outside
  program start a desktop-authenticated session. The desktop app's
  remote-control feature registers the machine with Anthropic's servers for
  sessions requested from claude.ai; it is not a local door.

- **Item 16.** DECIDED (Bill, 2026-11-03): reuse the desktop app's copy of the
  CLI. It lives at `claude-code\<version>\<hash>\claude.exe` under the app's data,
  which for the Store install is redirected to
  `%LOCALAPPDATA%\Packages\Claude_<publisher>\LocalCache\Roaming\Claude\`. No
  config property names it; the layout is a rule of thumb. Record the last known
  CLI path in ark.toml. At startup, look for a newer
  `claude-code\<version>\<hash>\claude.exe` and switch to it; otherwise use the
  recorded path. Only a folder carrying the app's `.verified` marker counts (the
  app writes it once a download completes, and waits on it itself), and
  versions compare numerically. Measured the same day: the Store install
  disables the CLI's own updating (`[CCD-autoupdate] Disabled: MSIX install` in
  the app's `main.log`), so the copy moves only when the desktop app updates, and
  it still needs Item 15's sign-in. Open: where this sits relative to a `claude`
  on the PATH, and the macOS layout.

- **Item 17.** Two Windows defects in Frictionless's own code, found by Item 2's
  first run and Item 1; both go upstream as one `requests/` message (Bill,
  2026-11-03). First, the Frictionless apps (app-console, claude-panel, prefs,
  mcp) shell out to POSIX tools 31 times through `io.popen` and
  `os.execute`, so on Windows, where those run cmd.exe, the App Console's
  `ls -1d "<dir>"/*/ 2>/dev/null` finds nothing and the app list is empty.
  Second, Frictionless's browser-open tool (`internal/mcp/tools.go`) runs
  `cmd /c start <url>` on Windows, which cuts a URL at its first unquoted `&`
  (read from the code, not measured); ark's `OpenExternal` form,
  `rundll32 url.dll,FileProtocolHandler`, is the suggested repair. ark's own
  apps make no such calls.

- **Item 18.** `Error synchronizing view list: Attempt to index Lua table that
  is not an array` is logged on every page load, on every platform: 13,224
  times in the Linux server's log on 2026-11-03, and on each load on Windows.
  The message is ui-engine's (`internal/lua/viewlist.go`, from the array check
  in `internal/lua/runtime.go`); which app hands a view list a non-array table
  is not known yet. Trace that first; the fix goes wherever it leads.

- **Item 19.** Bill, 2026-11-03, while running Item 3's file-open check:
  clicking a file in the source view should open it. `mcp:open` already does the
  opening (indexed files only, through `OpenExternal`, #202), so this is the
  view's click calling it. Item 3's "open a file from the UI" check can use it
  once it lands.

  Confirmed the same day at the `windows-gpu` desktop: in the source view's tree
  for `~\.ark`, a click on `chimes.md`, an indexed file (✓), opened nothing,
  while a click on a search result opened its file. So the opener works and the
  tree never asks for it: its rows are `Node`s (`Ark.Node.list-item.html`), a
  click on the name calls `Node:toggle()` (expand or collapse, nothing for a
  file) and a click on the status mark calls `Node:cycleState()`, and no row
  action calls `mcp:open`. The viewdef is the same on every platform, so this is
  not Windows-only. The repair: a file row's name click opens the file when it
  is indexed (a directory keeps `toggle()`).

## Related

- `make release` already builds the bundled Windows exe that the winget package
  installs (winget runs it as `ark.exe _winget-install`). The winget manifest is
  not generated; it was written by hand for local testing, and a generated one
  belongs with the public submission in [go-public](go-public.md).
- [setup-and-update](setup-and-update.md) owns install and update; Item 4 here
  adds one step to the end of a fresh install.

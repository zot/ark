# Graphic User

A Windows user runs ark from the desktop and expects a window. Ark's window is
the browser UI, and nobody has opened it on Windows yet. Windows support so far
has proven the command line, setup, update and the winget package; the UI was
never part of it. This carve covers what it takes for a desktop user to install
ark and land in the UI, and to get back to it afterward.

Opened by Bill, 2026-11-03.

## Status

- [x] <a id="1"></a> ~~**Item 1 — a browser opener that works on Windows.**~~ **LANDED (2026-11-03 — `#202`.)**
      `/mini-spec`. See Item 1.
- [x] <a id="2"></a> ~~**Item 2 — UI first light, driven from Linux.**~~ **LANDED (2026-11-03 — `#204`.)**
      Needs Item 1 only for `ark ui` itself. See Item 2.
- [x] <a id="3"></a> ~~**Item 3 — the desktop check.**~~ **LANDED (2026-11-03 — `#207`.)** Bill, as a
      standard user at the VM's viewer. Needs Item 1. See Item 3.
- [x] <a id="4"></a> ~~**Item 4 — land in the UI after install.**~~ **LANDED (2026-11-03 — `#208`.)**
      `/mini-spec`. See Item 4.
- [x] <a id="5"></a> ~~**Item 5 — a Start Menu entry.**~~ **LANDED (2026-11-16 — `#257`.)** `/mini-spec`.
      See Item 5.
- [x] <a id="6"></a> ~~**Item 6 — an `initial_ui` setting, or not.**~~ **DROPPED (Bill, 2026-11-16.)**
      Not needed: Item 5's Start Menu entry opens the UI. See Item 6.
- [x] <a id="7"></a> ~~**Item 7 — Luhmann on the main page.**~~ **LANDED (2026-11-12 — `#238`.)**
      `/ui-fast`. See Item 7.
- [x] <a id="8"></a> ~~**Item 8 — the Luhmann view updates on launch and stop, and gets a stop
      control.**~~ **LANDED (2026-11-12 — `#237`.)** `/ui-fast`. A bug. See Item 8.
- **Item 9 — a `bloodhound` search choice while Luhmann runs.** #233 added the
      mode; what is left splits in two (Bill, 2026-11-12). See Item 9.
  - [x] <a id="9.1"></a> ~~**9.1 — the element: a live bloodhound mode.**~~ **LANDED (2026-11-12 — `#243`.)**
        `/mini-spec`.
  - [x] <a id="9.2"></a> ~~**9.2 — the app drives it from Luhmann's state.**~~ **LANDED (2026-11-16 — `#246`.)**
        `/ui-thorough`. Needs 9.1 and Item 7.
- [x] <a id="10"></a> ~~**Item 10 — ship ark's defaults, not a home directory.**~~ **LANDED (2026-11-03 — `#203`.)** `/mini-spec`. See Item 10.
- [x] <a id="11"></a> ~~**Item 11 — bring the first-run tutorial up to date.**~~ **LANDED (2026-11-17 — `#263`.)** `/ui-thorough`. See Item 11.
- **Item 12 — remove the claude-panel app.** See Item 12.
  - [x] <a id="12.1"></a> ~~**12.1 — remove it from Bill's install.**~~ **LANDED (2026-11-12.)** Bill, by hand.
  - [x] <a id="12.2"></a> ~~**12.2 — drop it from the bundle.**~~ **LANDED (2026-11-12.)** A Makefile
        line after the extract and a step in `specs/bundle-assets.md`; no full
        mini-spec pass needed (Bill).
- [x] <a id="13"></a> ~~**Item 13 — documentation links use the UI port.**~~ **LANDED (2026-11-16 — `#248`.)** See Item 13.
- [x] <a id="14"></a> ~~**Item 14 — `compressPath` handles Windows paths.**~~ **LANDED (2026-11-12 — `#240`.)** `/ui-fast`. Traced; the repair is left. See Item 14.
- **Item 15 — Luhmann's setup page: find the CLI, then sign in.** See Item 15.
  - [x] <a id="15.1"></a> ~~**15.1 — the page, the checks, sign-in and launch routing.**~~ **LANDED (2026-11-16 — `#254`.)**
        `/mini-spec`; testable on Linux.
  - [x] <a id="15.2"></a> ~~**15.2 — the app's Luhmann start button goes to the page.**~~ **LANDED (2026-11-16 — `#255`.)**
        `/ui-fast`; waits on 15.1.
  - [x] <a id="15.3"></a> ~~**15.3 — Item 2's closing test on `windows-gpu`.**~~ **LANDED (2026-11-16, live check by Bill.)**
        All of Item 2's remaining scope passed; it found 15.5 and 15.6. See Item 15.
  - [x] <a id="15.4"></a> ~~**15.4 — a repeated launch outcome is announced again.**~~ **LANDED (2026-11-16 — `#258`.)**
        `/mini-spec`; a bug found testing 15.2.
  - [x] <a id="15.5"></a> ~~**15.5 — pubsub callbacks push their changes to the browser.**~~ **LANDED (2026-11-16 — `#259`.)**
        `/mini-spec` in ark plus a flib method in frictionless; found by 15.3.
  - [x] <a id="15.6"></a> ~~**15.6 — the setup page says what to do after sign-in.**~~ **LANDED (2026-11-17 — `#260`.)**
        Found by 15.3; needs one fact checked first (see Item 15).
- [x] <a id="16"></a> ~~**Item 16 — reuse the Claude desktop app's copy of the CLI.**~~ **LANDED
      (2026-11-08.)** ark finds the CLI at every launch, desktop copy first; the
      librarian uses the same search. macOS desktop layout open (O257). See Item 16.
- [x] <a id="17"></a> ~~**Item 17 — send Frictionless its Windows fixes.**~~ **SENT (Daneel, 2026-11-17.)**
      `requests/windows-defects-frictionless.md`, both defects in one message. See Item 17.
- [x] <a id="18"></a> ~~**Item 18 — trace the view-list error on every page load.**~~ **LANDED (2026-11-12 — `#247`.)** `/mini-spec` (Bill, 2026-11-12). See Item 18.
- [x] <a id="19"></a> ~~**Item 19 — clicking a file in the source view opens it.**~~ **LANDED (2026-11-12 — `#239`.)** `/ui-fast`. See Item 19.
- [x] <a id="20"></a> ~~**Item 20 — one Go rule for `/content` links: Lua facade, HTTP endpoint,
      and `file://` rewriting.**~~ **LANDED (2026-11-12 — `#242`.)** `/mini-spec`. See Item 20.
- [x] <a id="21"></a> ~~**Item 21 — the `<ark-link>` component.**~~ **LANDED (2026-11-13 — `#250`.)**
      `/mini-spec`. Needs Item 20. See Item 21.
- [x] <a id="22"></a> ~~**Item 22 — Lua uses the facade; `contentURLPath` goes.**~~ **LANDED (2026-11-16 — `#245`.)** `/ui-thorough`. Needs Item 20. See Item 22.
- [x] <a id="23"></a> ~~**Item 23 — `/content` shows a run of chunks: `range=` … `&end=`.**~~ **LANDED (2026-11-12 — `#249`.)**
      `/mini-spec`. See Item 23.
- [x] <a id="24"></a> ~~**Item 24 — a regression test for ui-engine's Shutdown double-cancel.**~~ **LANDED (2026-11-04 — `#210`.)**
      In ui-engine. See Item 24.
- **Item 25 — console windows flicker when a console-less ark starts subprocesses.** See Item 25.
  - [x] <a id="25.1"></a> ~~**25.1 — the library's subprocesses get `CREATE_NO_WINDOW`.**~~ **LANDED (2026-11-16 — `#256`.)**
        `/mini-spec`. Defensive: the measured desktop start does not flash.
  - [x] <a id="25.2"></a> ~~**25.2 — what flickered on 2026-11-04.**~~ **ASSESSED (Bill, 2026-11-17.)**
        Not reproduced; no change. See Item 25.
- [x] <a id="26"></a> ~~**Item 26 — a standard UI port, set in ark.toml.**~~ **LANDED (2026-11-16 — `#253`.)**
      `/mini-spec`. DECIDED 2026-11-16 (`[ui] port = 4214`, `port_fallback = true`). See Item 26.
- [x] <a id="27"></a> ~~**Item 27 — the search view catches up with `<ark-search>`.**~~ **LANDED (2026-11-12 — `#233`.)**
      `/ui-fast`. Gap O273. See Item 27.
- [x] <a id="28"></a> ~~**Item 28 — ink-mde editors are light-on-light in dark themes.**~~ **LANDED (2026-11-12 — `#236`.)**
      `/mini-spec`. Gap O277. See Item 28.
- **Item 29 — `sys.luhmannStatus()` and `sys.luhmannStop()` in Go.** The app's
      Luhmann controls (Items 7, 8) run on Lua stand-ins until it lands. See Item 29.
  - [x] <a id="29.1"></a> ~~**29.1 — the Go methods.**~~ **LANDED (2026-11-12 — `#241`.)** `/mini-spec`.
  - [x] <a id="29.2"></a> ~~**29.2 — the app drops its stand-ins.**~~ **LANDED (2026-11-16 — `#244`.)** `/ui-thorough`.
        Needs 29.1.
- [x] <a id="30"></a> ~~**Item 30 — an open button on `/content` pages.**~~ **LANDED (2026-11-13 — `#251`.)**
      `/mini-spec`. See Item 30.
- [x] <a id="31"></a> ~~**Item 31 — the shell opens at full width.**~~ **LANDED (2026-11-17 — `#261`.)** `/ui-thorough`.
      See Item 31.
- [x] <a id="32"></a> ~~**Item 32 — the ark search panel shows first.**~~ **LANDED (2026-11-17 — `#262`.)** `/ui-thorough`.
      See Item 32.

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

  DECIDED (Bill, 2026-11-03), the shape: a real Windows dialog, not a console
  line. On a fresh interactive install, `_winget-install` shows a Yes/No
  message box ("Ark is installed. Start ark and open it in your browser?").
  Yes starts `ark serve` detached, so it outlives the installer (winget waits
  for the installer, not its children), waits until the server says its UI is
  up (its log or the `ui-port` file; `ark status` succeeding proves no server
  exists), then opens the browser with `OpenExternal` (#202). No says how to
  start it later (Item 5). `MessageBoxW` from `user32.dll` through
  `golang.org/x/sys/windows`, so the binary stays CGO-free. Reuse an existing
  start-the-server-in-the-background path if ark has one, rather than a second.

  **Silent is silent** (Bill): a silent install starts no server and shows no
  UI. *Superseded in part (Bill, 2026-11-03, below):* the recorded line had both
  the `Silent` and `SilentWithProgress` switches pass the skip flag.

  DECIDED (Bill, 2026-11-03), which modes ask: a plain `winget install` runs in
  `SilentWithProgress` (winget's docs: `-i` and `-h` are the overrides, and "the
  default experience shows installer progress"), so skipping the dialog there
  would hide it from nearly everyone. Only `Silent` (`winget install -h`) passes
  `--silent`; `SilentWithProgress` and `Interactive` both show the dialog. The dialog also appears only in an
  interactive desktop session: a scheduled task (our `winrun.sh` harness) or an
  ssh session has no visible desktop, and a modal box there would hang the
  install, so it prints a line instead and carries on. An upgrade never asks.

- **Item 5.** A Start Menu shortcut, "Ark", that runs `ark ui`: start the
  server if it is not running, then open the browser. This is how desktop users
  launch an app, and because it is an explicit action it never surprises
  anyone. Whether `ark ui` should start a server it finds down is part of this
  item.

  DECIDED (Bill, 2026-11-16): **`ark ui` starts the server when it finds none
  running**, then opens the browser. Starting ark is the explicit action the
  shortcut stands for, so this surprises no one; it never starts a Claude
  session, which stays a separate, explicit act.

- **Item 6.** The original question. The risk in an ark.toml key that opens the
  browser on every `serve` start is the restart: `ark stop` plus restart, an
  update swap, and a task-launched server would each open a new tab. With
  Items 4 and 5 in place the key may not be needed. If it is, it should fire
  only when a person starts the server directly, never on a restart. The
  answer depends on a question not yet settled: **does ark on Windows start at
  login, or only when the user launches it?** If it starts at login, Item 5's
  shortcut becomes "open the UI", and a separate auto-open setting starts to
  make sense.

  DROPPED (Bill, 2026-11-16): **no setting.** Item 5 landed (#257) with a Start
  Menu entry that runs `ark ui`, which starts the server when none runs and
  opens the browser. Choosing Ark is the explicit act that opens the UI, so no
  `serve` start ever opens a tab on its own, and the restart risk above never
  arises. ark does not start at login.

Items 7 to 9 are Bill's notes from 2026-11-03 on the UI itself, so that a
desktop user, who has no terminal habit to fall back on, can run Luhmann and use
it without leaving the page.

- **Item 7.** Luhmann's status, plus launch and stop controls, on the main ark
  page, to the left of the search bar. Launching stays an explicit user action
  (ark never starts a paid Claude session on its own), and a button is exactly
  that.

- **Item 8.** Keep the launch button in the Luhmann view as well, and give it
  a stop control beside it (Bill, 2026-11-07): today the view has neither stop
  nor end, and points the user at `ark luhmann stop`. That view's body does not
  update when Luhmann launches or stops: the change shows only after clicking
  away and back. Fix it here, since Item 7 adds a second place that changes the
  same state, and both views must follow it. Seen again on `windows-gpu`
  2026-11-07: after a launch, the header text with the session id stayed stale
  until Bill clicked away and returned.

- **Item 9.** When Luhmann is running, put a `bloodhound` choice at the top of
  the search selector. When the user starts Luhmann from the UI, select it.
  When Luhmann stops, the choice goes away; what the selector falls back to is
  left open for now.
  
  @note: we should think about results from the bloodhound. Seems like bloodhound should allow file filtering but that's it. The results should be a chat from luhmann where it puts in file links as something like `/content/home/deck/Sync/roam/20230226155614-object_oriented_concepts.org` -- rooted URLs off the same host & port.

  Worked out the same day as Items 20 to 22: Luhmann writes the results into a
  `tmp://` document with ordinary `file://` links, and `/content` rewrites
  them, so Luhmann never builds a `/content` URL itself.

  **Partly overtaken by #233 (2026-11-12).** The search view's `<ark-search>` now
  offers a `bloodhound` mode whenever its API has `hunt`, which is always: with
  Luhmann asleep a hunt answers with the no-Luhmann message, and with Luhmann
  awake it shows findings with notes. What remains of this item: list the choice
  only while Luhmann runs, at the top, and select it on a UI launch. The mode list
  is built inside the element (`ark-search/src/ark-search-element.ts`), so that
  part is `/mini-spec` work, not Frictionless. The results-as-a-chat idea still
  waits on Items 20 and 21.

  Split 2026-11-12 (Bill) by who knows what:

  - **9.1, the element (`/mini-spec`).** `<ark-search>` reads `api.hunt` once at
    init and lists bloodhound last. It needs a live "hunt available" property it
    re-reads, so the mode can come and go; the bloodhound choice first in the
    list; a way for the host to select a mode; and a fallback when bloodhound
    disappears while selected. DECIDED (Bill, 2026-11-12): the fallback is
    the mode the user had before bloodhound was selected.
  - **9.2, the app (`/ui-thorough`).** Only the app knows Luhmann's state. It sets
    the element's availability property as Luhmann starts and stops, and selects
    bloodhound when the launch came from the UI. It rides on the reactive Luhmann
    state that Items 8 and 7 (#237, #238) build, and on 9.1.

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

  Split 2026-11-12. It is not local-only: ark's bundle gets it from
  `frictionless extract` in the Makefile's cache step (`cache/apps/claude-panel`),
  so every fresh install has it. 12.1, Bill's own install, he removed by hand
  (the files show MISSING in `~/.ark`'s fossil until its next checkpoint runs
  `fossil rm`). 12.2 drops it from the bundle. DECIDED (Bill, 2026-11-12): ark
  removes it from the extract before re-bundling (Frictionless ships it from its
  `install/apps/`, not `apps/`, so it stays upstream): an `rm -rf
  $(CACHE_DIR)/apps/claude-panel` after `frictionless extract`, a line in
  `specs/bundle-assets.md`, and a decision on whether `ark update` removes it
  from existing installs (today an update never deletes an app). Nothing in
  ark's apps, specs or design refers to it.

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
  one page that ark serves: it confirms, finds ~~or installs~~ the CLI, and signs it
  in (Bill, 2026-11-03; install struck 2026-11-16, below). DECIDED (Bill, 2026-11-03): the page is a plain HTTP
  path on the UI server, like `/content` and `/luhmann/pty`, not part of the
  Frictionless machinery, so the UI's start button only needs to link to it. The terminal command prints the page's URL and opens it
  with `OpenExternal` (#202). The two conditions are checked separately, so a
  user with a signed-in CLI never sees the page: is there a CLI (Item 16's
  order), and does `claude auth status` (JSON, `"loggedIn"`) say signed in. ~~An
  install runs Anthropic's own installer after the user confirms, then is called
  by its full path, since the installer's PATH change does not reach a running
  server.~~ **Superseded 2026-11-16 (below): ark never runs an installer.** Sign-in runs `claude auth login` from the server; the CLI opens the
  browser itself, the page shows the URL it prints as a fallback, and polls
  `claude auth status` until it reads signed in.

  DECIDED (Bill, 2026-11-16): **no install.** When the locator (Item 16) finds no
  CLI, the page shows where ark looked (R3848's list) and tells the user to
  install the Claude desktop app or Claude Code themselves, with a button that
  checks again. ark never runs an installer; the desktop app's copy is what the
  locator searches first, so that is the route the page names first. And the
  item splits in three (status block): 15.1 the Go side, testable on Linux;
  15.2 the app's start button, a `/ui-fast` pass; 15.3 the Windows closing test
  below.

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

  **15.4, found testing 15.2 (2026-11-16).** Two launches that fail the same
  way (signed out twice) wrote the same `@luhmann-launch-failed:` and
  `@luhmann-setup:` pair to `tmp://luhmann/launch.md`, and the tmp:// publish
  path sends only pairs that differ from the path's last write, so the second
  launch announced nothing and the app's Luhmann control said "launching…"
  indefinitely. Measured on Linux with the server's `CLAUDE_CONFIG_DIR` pointed
  at an empty directory; recorded in `apps/ark/TESTING.md` under the setup
  dialog. The repair is in Go: the launch publisher forgets the document's last
  tag set before each write, so every outcome fires, with no extra tag for the
  app to see.

  **15.3, the closing test (2026-11-16, Bill at the `windows-gpu` desktop).**
  zot's CLI (the desktop app's copy, 2.1.321) was signed out first so the page
  had to do the sign-in. Launch from the search page's Luhmann control, Set up
  Luhmann opened the page in a new tab, Sign in ran the OAuth flow, and a second
  Launch started Luhmann. In the pty view: it rendered, took typed input and
  answered, reflowed on a window resize, came back intact after a reload and a
  screen switch, and Stop ended the session (`ark luhmann status`: asleep). That
  discharges Item 2's remaining scope. Two defects came out of it:

  **15.5.** The setup dialog did not appear on the search page until Bill
  switched screens, and the control said "launching…" until another switch
  showed it awake. The Lua was right; the browser was not told. ark's onpublish
  listen loop (`Server.runListenLoop`) calls the Lua callback through
  `flib.Runtime.WithLua`, which is the passive path by design: it runs on the
  Lua executor and skips `afterBatch`, so nothing is pushed until the browser
  next sends something. `ACCESSING-FRICTIONLESS.md` foresaw a `WithLuaUpdate`
  for this and called it not yet needed. DECIDED (Bill, 2026-11-16): add
  `WithLuaUpdate(fn)` to flib, calling `r.uiServer.ExecuteInSession` (which
  wraps the WebSocket endpoint's execute, so `afterBatch` runs when a browser is
  connected) instead of `luaSession.ExecuteInSession`; the listen loop uses it.
  ark's other three `WithLua` callers only register functions and stay passive.
  The few-second lag noted live in 15.2 on Linux is likely the same defect,
  cleared there by some unrelated cycle. Not Windows-specific.

  **15.6.** After the OAuth step neither tab closed, and Bill could not tell what
  to do next. The OAuth tab is Anthropic's, and our page was opened by a link,
  not a script, so it cannot count on closing itself; the page has to say the
  next step ("signed in; go back to ark and press Launch"). Not yet checked:
  whether the page switched to signed in on its own after the OAuth step. If it
  did not, its `auth status` polling is a second defect here.

  A harness note from the install for this run: `ark uninstall --yes && ark
  setup` chained in one command does nothing on Windows. Uninstall leaves its own
  running exe to a detached PowerShell helper (R3696) that deletes it after
  uninstall exits; `setup` started inside that window, saw `ark.exe` still
  present, called the install complete, and then the helper removed the exe.
  Running `setup` on its own afterward reinstalled correctly. A user scripting
  the two would hit it too; not filed.

- **Item 16.** DECIDED (Bill, 2026-11-03): reuse the desktop app's copy of the
  CLI. It lives at `claude-code\<version>\<hash>\claude.exe` under the app's data,
  which for the Store install is redirected to
  `%LOCALAPPDATA%\Packages\Claude_<publisher>\LocalCache\Roaming\Claude\`. No
  config property names it; the layout is a rule of thumb. ~~Record the last known
  CLI path in ark.toml. At startup, look for a newer
  `claude-code\<version>\<hash>\claude.exe` and switch to it; otherwise use the
  recorded path.~~ **Superseded 2026-11-07 (below): search at every launch,
  record nothing.** Only a folder carrying the app's `.verified` marker counts (the
  app writes it once a download completes, and waits on it itself), and
  versions compare numerically. Measured the same day: the Store install
  disables the CLI's own updating (`[CCD-autoupdate] Disabled: MSIX install` in
  the app's `main.log`), so the copy moves only when the desktop app updates, and
  it still needs Item 15's sign-in. Open on 11-03: where this sits relative to a `claude`
  on the PATH (settled 11-07, below), and the macOS layout (still open, O257).

  DECIDED (Bill, 2026-11-07): this is part of the Windows release. ark finds
  the desktop app's CLI by itself; a user never looks up or types its path.
  Until it lands, the `[luhmann] command` override (R3330) is the stopgap, and
  `windows-gpu` was set up with it the same day for the first Luhmann run: the 2.1.308 copy,
  signed in with its own `auth login`, since it still reported signed out
  (`"loggedIn": false`) beside a signed-in desktop app.

  DECIDED (Bill, 2026-11-07): search for the CLI at **every** launch; never
  record the discovered path in ark.toml. This replaces the 11-03 "record the
  last known path" rule. With no `[luhmann] command` in ark.toml, Luhmann must
  work plug-and-play; the override stays, for people who know what they're
  doing, and when set it wins.

  Why, measured on `windows-gpu` the same day: the 11-03 layout did not survive
  one update. During a managed Luhmann session Claude Code showed "Update
  installed", and at 12:03 VM time the package folder's
  `Roaming\Claude\` was emptied down to a marker file,
  `.user-data-left.claude_pzs8sxrjxfjjc`, taking the 2.1.308 copy (and the
  override's target) with it, while the native install at
  `~\.local\bin\claude.exe` was rewritten to 2.1.319
  (`~\.local\share\claude\versions\2.1.319`; it predates this, at 2.1.281
  on 2026-09-24). Its timestamp read 4:03 PM against a 12:09 PM clock, so it is
  taken to be the same minute shown in UTC; that is inferred, not checked. The real `%APPDATA%\Claude` does not exist, and no
  `claude.exe` remained under the package or `%APPDATA%`. Not settled: whether
  the in-session update or Bill's Cowork run right after it moved the data, and
  where the desktop app now keeps its CLI (Cowork worked after the update). So
  the 11-03 "MSIX install disables the CLI's own updating" finding no longer
  describes this machine, and discovery must try several places (the native
  `~\.local\bin`, the desktop app's copy wherever it now lives, the PATH)
  rather than one rule of thumb. Locating the desktop app's current copy was
  the first step of this item (found the same day, next paragraph).

  Found the same day: the app moved its whole data folder, not just the CLI,
  to `%LOCALAPPDATA%\Claude-Data\claude_pzs8sxrjxfjjc\`, with the layout
  inside unchanged (`claude-code\2.1.308\c17a819afb40\` holding `claude.exe`
  and `.verified`). The marker names the move.

  DECIDED (Bill, 2026-11-07): the desktop app's copy is searched **first**, then
  `claude` on the PATH, then the native `~/.local/bin/claude`. This settles the
  "where this sits relative to a `claude` on the PATH" question above. Specified
  in `specs/managed-pty.md` (The child command) as R3845 to R3848; the macOS
  desktop layout stays open, and macOS searches only the PATH and the native
  copy until it is known.

  LANDED 2026-11-08: the locator (`claude_locate.go`), proven on `windows-gpu`
  with no override, where the launch ran the desktop app's 2.1.308 from
  `Claude-Data`. DECIDED (Bill, 2026-11-08): gap O256 folds in, so the rest of
  ark agrees with Luhmann about whether a CLI exists. The librarian's spectral
  availability check now runs the same search instead of `exec.LookPath`
  (R1248, R1250; still slated for O140's teardown, so nothing more was invested
  in it), and `ark embed text` and `ark embed bench` stop checking for claude at
  all, since embedding needs only the model (R3849; they had refused to run
  without `claude` on the PATH, against R2642).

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

- **Items 20 to 22.** From Item 9's note on bloodhound results (Bill,
  2026-11-03): Luhmann writes its results into a `tmp://` document with ordinary
  `file://` links, and ark turns those into `/content` links, so nothing
  upstream of the server knows ark's URL scheme. Generalized the same day:
  `/content` rewrites every `file://` link in what it renders.

  DECIDED (Bill, 2026-11-03), the shape:

  - **Item 20.** One Go function maps a path or a `file://` URL to its
    `/content` URL. A Windows path keeps its drive behind one slash
    (`/content/C:/…`, R3654, R3655), and `file:///C:/…`, `file://localhost/…`
    and percent-encoding are understood. Everything else calls it: the
    renderer, rewriting `file://` link targets while rendering (the source file
    is untouched); a Lua facade on `mcp`; and an HTTP endpoint that converts a
    JSON array of paths or `file://` URLs into `/content` links, answering
    each entry in order, a failed entry failing alone, and able to say whether
    the file is indexed. Today the rule is written twice (Go, and Lua's
    `contentURLPath` in `apps/ark/curation.lua`); this leaves one. Go already
    has a `ContentURLPath` (`server.go`), which is the natural home. ~~Open: a
    line-range convention (`#L10-20` to the content route's range), and
    whether org's `[[file:…]]` links are rewritten in `.org` content too.~~
    DECIDED (Bill, 2026-11-12): a fragment such as `#L10-20` passes through
    unchanged, with no range mapping until Item 23's span exists; org
    `[[file:…]]` links are not rewritten, since `.org` renders as plain text
    today. Landed as R3925 to R3928 (`specs/content-fetching.md`, "One rule for
    a content link"); the facade is `mcp.contentURL` (ark's `mcp` methods are
    dot-called) and the endpoint `POST /content-links`.

    Measured 2026-11-03 on the running server: `/content`'s `?range=` takes
    **one chunk's exact range** only. `range=1379-1379` on a chat transcript
    rendered that chunk (26,862 bytes); `range=1379-1380`, a span, silently
    rendered the whole file (629,588 bytes, R1425), as did Bill's `1-3`. So a
    range spanning several chunks, which a bloodhound answer in a chat would
    need (one assistant turn can be several JSONL lines), cannot be shown
    today. The span is Item 23.
  - **Item 21.** `<ark-link src="file:///…">` renders a link through Item 20,
    never computing the URL itself. It hands its `src` to a shared JS function
    that queues links into one array and resolves them together (Bill: not one
    request per link, the Duck Flap shape): the first link queued schedules a
    flush in a microtask, so every link a render produces goes in one POST,
    links connected after a flush start the next batch, and identical paths
    are sent once. It replaces the `<a>` rather than wrapping one. ~~Candidate
    behaviour beyond the click, to choose: open in the desktop app
    (`mcp:open`), a missing state for a file ark cannot serve, a hover preview
    of a linked range.~~ DECIDED (Bill, 2026-11-12): all three: a missing
    state, an open-in-the-desktop-app action, and a hover preview. Then the
    same day: Ctrl/Cmd-click is the desktop open (no extra element); the
    preview shows the file from the top, with no range mapping yet; and the
    element ships in the ark-search bundle, which content pages and the
    search view already load.
  - **Item 22.** The Lua callers switch to Item 20's facade and
    `contentURLPath` is deleted.

  Item 9's bloodhound results depend on Items 20 and 21.

- **Item 23.** DECIDED (Bill, 2026-11-03): `/content/<path>?range=6-6&end=50-50`
  renders the chunks from the one at `range` through the one at `end`,
  inclusive. Both ends are exact chunk ranges, the form `?range=` already
  resolves (Bill confirmed `range=6-6` on a chat transcript), so no line-span
  notion is added. This is what lets a bloodhound answer that spans several
  JSONL lines of Luhmann's transcript be shown as a slice of the chat
  (Item 9). ~~Proposed, to confirm: `end` before `range` is an error, and an
  end that is not a chunk of the file says so instead of the silent
  whole-file fallback (R1425). Open: whether plain `range=` should stop
  falling back silently too.~~ DECIDED (Bill, 2026-11-12): all three. `end`
  before `range` is an error; an `end` that is not a chunk of the file says
  so; and a plain `range=` that is not a chunk says so too, retiring R1425's
  silent whole-file fallback.

  DECIDED (Bill, 2026-11-03): with `range` required before its `end`, several
  pairs stack in one URL, for disparate results in one view. Each `end` closes
  the nearest `range` before it; a `range` with no `end` is one chunk; an `end`
  with no open `range` before it is the error case. So
  `?range=6-6&end=10-10&range=40-40&range=72-72&end=80-80` is three runs: 6 to
  10, chunk 40, and 72 to 80. The handler must read the raw query string in
  order: `r.URL.Query()` returns a map of each key to its values, which loses
  how the two keys interleave (`range=a&range=b&end=c` would pair `c` with
  `a`). Proposed, to confirm: runs show in URL order, each marked off from the
  next, and overlapping runs are shown as asked rather than merged.

- **Item 24.** Found 2026-11-04 in ark's server log: one `close of closed
  channel` panic at shutdown, 2026-10-21 23:40, in ui-engine's
  `LuaSession.Shutdown` → `cancelTimer`. Shutdown cancels every registered
  timer handle, and an interval Lua had already cleared was stopped a second
  time. The fix is ui-engine `a67d888` (R102: cancelling a cleared timer again
  is a no-op), committed four hours before the panic, which came from a server
  still running an older binary. It is tagged in v0.23.0 and v0.23.1, and ark
  and frictionless both pin v0.23.1, so the release carries it. What is not
  known is whether a test fails without the guard. The part: find that test,
  or write it, and pull its alarm by removing the `entry.cancelled` check.
  DECIDED (Bill, 2026-11-04): ui-engine issues are fixed before ark releases,
  so this lives here.

  LANDED (2026-11-04, #210): the test already existed,
  `TestClearedIntervalSurvivesShutdown` in ui-engine, written with the fix.
  Re-pulled that day: without the guard it fails on the panic text, and it
  passes restored. Nothing to change.

- **Item 25.** Seen 2026-11-04 by Bill at the `windows-gpu` desktop, during the
  emptied-source MessageBox check (symlinks Item 10): in a first pass where he
  relaunched `ark serve` soon after closing the previous run's console, "a bunch
  of windows rapidly flickered in and out"; a second pass, with pauses between
  runs, showed none. Hypothesis, not verified: a console program started by a
  process that has no console gets a console window of its own, so a server
  outliving its console (or started with none) flashes a window for every
  console subprocess it starts. That is how the real desktop flow starts it:
  `startDetached` (`cmd/ark/detach_windows.go`) gives `ark serve`
  `CREATE_NO_WINDOW`, so a user might see this on every start. Candidates for
  the flashing children, from the code: `llamalibs.go`'s GPU probes
  (`nvidia-smi` and the tool check near line 409) and `indexstate.go`'s
  `ark _check-index` after an unclean stop. Nothing server-side sets
  `CREATE_NO_WINDOW` on its children today. First step: reproduce by starting
  `serve` detached as #208 does and watching the desktop; then give the server's
  Windows subprocesses `CREATE_NO_WINDOW`.

  **Measured 2026-11-16 (#256): the hypothesis fails for ark's own start.** On
  `windows-gpu`, Bill at the desktop ran a script that started a fresh `ark
  install` (which starts `serve` through `startServerDetached`), then made the
  server run the desktop app's `claude.exe auth status` five times through the
  setup page's state endpoint. A build without the fix (54002ee) and one with it
  both showed no flash; each call ran the CLI (the answers were parsed
  `loggedIn: false`, the scratch home's empty profile). The likely reason, from
  the documentation and not measured: `CREATE_NO_WINDOW` gives the server a
  console with no window, which its children share. So 25.1 landed as a
  defensive rule (DECIDED, Bill, 2026-11-16: keep it, fix the spec), and 25.2
  keeps the real question: what flickered when `serve` was relaunched right after
  its console was closed. A next step would reproduce that sequence exactly:
  `ark serve` in a console, close the console, relaunch at once.

  **25.2 assessed (Bill, 2026-11-17).** Bill ran that sequence at the
  `windows-gpu` desktop: `ark serve` in a console, close it, start `serve` again
  at once. Nothing flashed. He ran it from a PowerShell window; which shell the
  2026-11-04 pass used is not recorded, so a cmd.exe console is the one variable
  left untried. Seen once, not since, with 25.1's defensive rule in place; no
  change made.
- **Item 26.** Proposed by Bill, 2026-11-11: `ark.toml` names a standard port
  for the UI's HTTP server, and ark listens on it. A second setting says what
  happens when the port is taken: true falls back to a random port (logged),
  false refuses to start. A fixed port gives the UI a stable address for
  bookmarks, the Start Menu entry (Item 5) and the browser opener. How it
  stands today, read from the code on 2026-11-11 and not run: the UI port is
  random at every start (flib's `Port` 0). A UI reload re-binds the port it
  had (`savedPort` in server.go's reload), and ui-engine's `net.Listen`
  returns an error when the port is taken; the reload's comment says the port
  "may differ if saved port was unavailable", but nothing there falls back.
  Why the fallback setting matters on Windows: Bill has seen kubo fail to
  restart there until stopped and started by hand, with sockets lingering
  after the old process. A fixed port inherits that risk on every restart and
  reload, so measure on `windows-gpu` whether an immediate re-bind of the same
  port after a clean `ark stop` succeeds before choosing the default. Open:
  key names and table, both defaults (Bill's call), and how this meets
  Item 6. The keys go in `specs/config.md`.

  **Measured 2026-11-16 (#252): an immediate re-bind succeeds on Windows.** On
  `windows-gpu` (Windows 11, build 26200), a probe build of ark fixed the UI
  port at 47252 and ran from a scheduled task in a fresh home. Four trials, all
  bound the same port at once:
  - **A.** `ark stop` with no clients, then `ark serve` about one second
    after the old process exited.
  - **B.** The same with three keep-alive client connections held open. After
    the exit, netstat still listed the server's three sockets in `FIN_WAIT_2`,
    credited to the dead pid, with the clients in `CLOSE_WAIT`. That is the
    "lingering sockets" picture, and the new listener bound beside them.
  - **C.** `ark ui reload` with three clients held: "reloaded (port 47252)".
  - **D.** A restart after clients had hung up on connections the server
    closed. No `TIME_WAIT` ever appeared (Windows retired those loopback
    connections without it, even with a graceful client close), so a re-bind
    against `TIME_WAIT` is the one state not seen.

  Not measured: a child process that inherits the listening socket and outlives
  ark, which would hold the port in `LISTENING` under another pid. Go creates
  sockets non-inheritable on Windows, so this is unlikely from ark's own code,
  and the Luhmann pty child was not running. What did kubo in remains unknown;
  it was not the orphaned connections. So the fallback setting has no measured
  failure to guard against on a clean stop. It still guards against a port
  some other program holds, which is the case a fixed default invites.

  DECIDED (Bill, 2026-11-16), all four open questions:
  - **The keys:** a new `[ui]` table with `port` (int) and `port_fallback`
    (bool). Item 6's setting, if it ever exists, joins the same table.
  - **`port` defaults to 4214** ("4Я|<": A as 4, a mirrored R as 2, K as
    `|<`). 0 still means a random port. A fixed default because the browser
    keys local storage, cookies and site permissions by origin, port included,
    so a random port makes every restart a new site, and a bookmark goes dead.
    4214 sits below both ephemeral ranges (Linux 32768 to 60999, Windows 49152
    and up); the classic `4|2|<` spelling, 41214, sits inside Linux's.
  - **`port_fallback` defaults to true:** if the port is taken, take a random
    one, log it, and show it in `ark status`. A desktop user is better served by
    a running ark on another port than by one that refuses to start. `ark ui
    reload` follows the same rule instead of failing.
  - **Item 6 stays separate:** nothing here depends on it. No `ark serve
    --ui-port` flag until something needs one.
- **Item 27.** Opened 2026-11-12 from #26 (`b622c57`), gap O273. `<ark-search>`
  now shows a related-tags row with candidate results beneath it, and offers a
  `bloodhound` mode that runs a hunt when the user presses Enter, but only when
  its host supplies three optional methods: `relatedTags(query, k)`,
  `tagFiles(tags)` and `hunt(clue)` (`specs/ark-search.md`, "Related Tags and
  the Bloodhound"). The content pages supply them; the Frictionless search
  view, `apps/ark/viewdefs/Ark.Searching.DEFAULT.html`, builds its own `api`
  object (`wireArkSearch`) and does not yet, so the main search screen has
  neither. The Go side is done: `POST /search/related`, `POST
  /search/related/files`, `POST /bloodhound/search` and `GET
  /bloodhound/result` are all reachable on the UI port. The work is adding the
  three methods to that `api` object, modelled on the content pages' versions
  (`install/html/content-markdown.html`, search `relatedTags:`), in the view's
  ES5 style, and deciding whether the sidebar's file filters should scope the
  related lookup (the content pages pass none). Whether the bloodhound mode
  offers itself depends on `hunt` being present when the element initializes,
  which it is if `api` carries it before `el.api` is set.

  Widened the same day (Bill): bring the search view fully up to date with the
  element, not only the three new methods. Measured 2026-11-12 against
  `ark-search/src/search-api.ts`: the element's SearchAPI has nine methods, and
  the view supplies five (`search`, `searchFiltered`, `tagComplete`,
  `tagValueComplete`, `navigate`). Missing are `relatedTags`, `tagFiles`, `hunt`
  and `showInFolder`, which the content pages have (`POST /file/show`, also on
  the UI port). The element's other surface, the `query`, `hideBar`, `tag` and
  `value` properties and its `close` event, is unused by the view, and whether
  any of it belongs there is part of the item. So is the stylesheet: the view
  loads `/ark-search-element.css`, which gained the related-row, hunt-status and
  finding-note styles in #26, so check those render in the view's theme.

- **Item 28.** Opened 2026-11-12 from Bill's report while #233 was verified, gap
  O277. A blockquote in a chunk preview was readable only when selected.
  `createInkArkEditor` (`markdown-editor/src/ink-spike.ts`) passes
  `appearance: "auto"`, and inside the chunk iframes `prefers-color-scheme`
  reports light even when the browser prefers dark, because the iframe takes its
  color scheme from the embedding page, which declares none. Measured live: ink's
  `--ink-internal-block-background-color` was `#f5f5f5` while the text inherited
  ark's `rgb(224,224,232)`. The proposed repair derives the appearance from the
  host element's computed text color (light text means `"dark"`), which covers
  the content pages and the Curation pin editor in every theme without
  per-page `color-scheme` declarations. A new requirement, so `/mini-spec`, kept
  out of the Frictionless stream (Bill).

- **Item 29.** Opened 2026-11-12 during Items 8 and 7 (#237, #238), Bill's design.
  Lua can start a launch (`sys.luhmannLaunch`) and hears a launch's outcome on
  `tmp://luhmann/launch.md`, but it cannot ask whether a session is hosted, and
  nothing is published when Luhmann stops from the CLI or exits by itself. Add
  `sys.luhmannStatus()`, returning `hosted, sessionID` from `PtyHost.Status()`
  (`hosted` is false when there is no pty host). It is cheap, so a view binds a
  method that calls it and every event-loop cycle re-reads it, with no polling.
  Also add `sys.luhmannStop()`: `PtyHost.Stop()` is synchronous (SIGTERM, then
  the transcript flush), so `sys.luhmannStop()` runs it in a goroutine and
  returns at once (Lua is attached directly to Go, so nothing more is needed;
  Bill), instead of the app blocking its Lua executor on `ark luhmann stop`.
  The next `sys.luhmannStatus()` read shows the teardown. Until this lands, `apps/ark/init.lua` defines a stand-in
  `sys.luhmannStatus` that returns `sys._fakeLuhmannStatus` and
  `sys._fakeLuhmannSession`, which a test sets by hand; delete the stand-in when
  the Go method exists. `specs/lua-api.md` gains both rows.

- **Item 30.** Bill, 2026-11-12, after #239 changed the source tree's file links
  from a native open (`mcp.open`, `OpenExternal`) to the file's `/content` page.
  The native open is still wanted, from the content page: an **open** button
  beside the pencil (`#toggle-btn` in `install/html/content-markdown.html`,
  and `content-plain.html` if it shows one) that opens the file in the system's
  viewer, as the source tree did before. Needs a UI-port endpoint, e.g.
  `POST /file/open` beside `/file/save` and `/file/show` (`server.go`), that
  serves indexed files only and calls `OpenExternal` (R3781), the same rule as
  `mcp.open`. ~~Open: whether the button shows on every content page or only where
  the opener is meaningful (a remote browser opens the file on the server's
  machine, not the viewer's), and its icon.~~ DECIDED (Bill, 2026-11-12): only
  when the page was requested from the local machine, and the icon is
  `box-arrow-up-right`.

- **Item 31.** Bill, 2026-11-16, at the `windows-gpu` desktop after #257's
  Start Menu check: the first thing he did on the opened page was widen it to
  full width, which is normal, so it should be the default. The shell's
  maximize state is `mcp.shellMaximized` in `apps/mcp/app.lua` (near line 314),
  initialized `false`; the ↔ toggle (`mcp:toggleMaximize`) flips it. The
  default becomes true, and the toggle still restores the margins.

- **Item 32.** Bill, 2026-11-16, same check: the page opened with no app
  showing. A session that starts with nothing displayed shows the `ark` app,
  the search panel. Open: where the choice lives (the mcp shell's
  initialization in `apps/mcp/app.lua`, or ark's own startup in
  `apps/ark/`) and that it never replaces an app the user already has
  showing. Not Item 6, which is about opening the browser on `serve`; this is
  about what the page shows once it is open.

## Related

- `make release` already builds the bundled Windows exe that the winget package
  installs (winget runs it as `ark.exe _winget-install`). The winget manifest is
  not generated; it was written by hand for local testing, and a generated one
  belongs with the public submission in [go-public](../go-public.md).
- [setup-and-update](../setup-and-update.md) owns install and update; Item 4 here
  adds one step to the end of a fresh install.

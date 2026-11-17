# Luhmann Setup

Language: Go (server, CLI), HTML/JS (the page). Environment: Linux, macOS,
Windows.

Only Luhmann needs the Claude Code CLI, and it needs one that is signed in.
When either is missing, every way of launching Luhmann leads to one page that
ark serves on the UI port, which says what is wrong and fixes what it can. A
user whose CLI is found and signed in never sees it.

## The readiness check

Every launch runs the check after it has resolved the child's argv
([managed-pty.md](managed-pty.md), "The child command") and before it forks:

1. **Is there a CLI?** The locator's search (desktop app's copy, then `claude`
   on the PATH, then the native install). A miss is the R3848 error, with the
   list of places looked.
2. **Is it signed in?** ark runs `<cli> auth status`, which prints JSON, and
   reads only its `loggedIn` field. It ignores the exit code (the CLI exits 1
   when signed out) and never keeps or passes on anything else the JSON
   carries, which includes the account's email and organization. Output that
   does not parse counts as signed out, with the parse error shown.

The check costs one short process run (about 0.4 s measured on Linux,
2026-11-16), paid once per launch.

**`[luhmann] command` skips it.** That override is for people who know what
they are doing, including throwaway stand-ins that are not Claude Code at all,
so ark checks nothing and the launch runs as before. The page reads such a
setup as Ready.

When the check fails, the launch fails with a **setup error**: the reason
(`no CLI` or `signed out`), the detail (the places looked, or the parse
error), and the page's URL when the UI is running. Without a UI there is no
page, so the error says what to do in words instead: install the desktop app
or Claude Code, or run `claude auth login`.

## Where the setup error goes

- **`ark luhmann launch`** prints the error and, when it carries a URL, prints
  the URL and opens it with the platform opener, then exits 1.
- **`POST /luhmann/launch`** answers 409 with JSON `{"error": "...", "setup":
  "<url>"}`, `setup` absent when there is no page.
- **A Lua launch** (`sys.luhmannLaunch`) reports through the launch outcome
  document `tmp://luhmann/launch.md` as any failure does, and adds a
  `@luhmann-setup:` tag carrying the URL, so the app can offer the page.
- **`sys.luhmannSetupURL()`** returns the page's URL, or nil when the UI is not
  running, for an app that wants to link to the page directly.

## The page

`install/html/luhmann-setup.html`, served at `/luhmann-setup.html` on the UI
port like the terminal page. It is plain HTML and JavaScript driven by the
JSON endpoints below, not part of the Frictionless machinery. It shows one of
four states, read from `GET /luhmann/setup/state` when it loads and after every
action:

- **No CLI.** The places ark looked, and that Luhmann needs the Claude desktop
  app (whose copy of the CLI ark finds by itself) or Claude Code, installed by
  the user. ark never runs an installer (Bill, 2026-11-16). A **Check again**
  button re-reads the state.
- **Signed out.** A **Sign in** button starts the sign-in.
- **Signing in.** The CLI opens the browser itself; the page also shows the
  sign-in URL the CLI prints, as a link, in case no browser opened. Without a
  browser the CLI's sign-in ends on a page that shows a code and waits for it
  to be pasted (measured 2026-11-16: it prints `Paste code here if prompted >`
  and waits). So the page has a code box whose **Submit** sends the code to the
  sign-in. The page re-reads the state every two seconds while signing in.
- **Ready.** The CLI is found and signed in. A **Start Luhmann** button
  launches it and, once launched, opens the terminal page. Nothing starts
  until the user presses it. The page says what to do next, since a user arriving
  from the claude.ai sign-in tab is otherwise left with two open tabs and no
  instruction (graphic-user 15.3, 2026-11-16): that Claude Code is signed in,
  that the sign-in tab can be closed, and that **Start Luhmann** is the next
  step.

## Sign-in

`POST /luhmann/setup/login` starts `<cli> auth login` from the server, with
its stdin a pipe ark holds and its output read as it arrives. One sign-in runs
at a time; a second request while one runs is answered with the current state.
ark picks out the line carrying `visit: <url>` as the fallback URL, and notes
the paste prompt when it appears. The CLI reads a pasted code from the pipe and
answers on the prompt's own line, since the prompt ends with no newline; a bad
code gets `Invalid code. Please make sure the full code was copied.` and the
CLI waits for another (measured 2026-11-16). That reply is the state's detail
while signing in, so the page shows it under the code box.

`POST /luhmann/setup/code` with JSON `{"code": "..."}` writes the code and a
newline to the sign-in's stdin. With no sign-in running it is a 409.

The sign-in ends when its process exits. The state is then read afresh by the
check, which decides between Signed out (with the CLI's last output line as
the reason) and Ready. A sign-in still running after 10 minutes is killed, and
so is one running when the server stops: otherwise it outlives the server,
reparented, waiting on a pipe nobody reads (measured 2026-11-16).

## The endpoints

All on the UI port, all refused (403) unless the request comes from a loopback
address, since they run programs on the server's machine (the rule
`POST /file/open` follows):

| Endpoint                        | Does                                                         |
|---------------------------------|--------------------------------------------------------------|
| `GET /luhmann/setup/state`      | JSON `{state, looked, url, prompt, detail}`; runs the check unless a sign-in is running |
| `POST /luhmann/setup/login`     | Starts the sign-in; answers with the state                    |
| `POST /luhmann/setup/code`      | Sends a pasted code to the running sign-in                    |
| `POST /luhmann/setup/launch`    | Launches Luhmann (the same launch as `POST /luhmann/launch`); a setup error answers with the state |

`state` is one of `no-cli`, `signed-out`, `signing-in`, `ready`. `looked` is
the list of places searched (No CLI only). `url` is the sign-in's fallback URL
(Signing in only). `prompt` is true once the paste prompt has appeared.
`detail` is the reason a check failed or a sign-in ended without success, or,
while signing in, the CLI's reply to a pasted code.

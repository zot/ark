# LuhmannSetup
**Requirements:** R3956-3959, R3961-3978, R3991

Getting Luhmann's CLI ready: the readiness check every launch runs, and the
sign-in the setup page drives. The check is pure apart from the two programs it
asks (the locator and `auth status`), which come in as functions, so every
branch tests with fakes. The sign-in is one external process at a time, owned
by a Closure Actor (a ChanSvc) so the HTTP handlers and the process's reader
never share state unguarded.

## Knows
- svc: the ChanSvc that owns the sign-in state below
- signin: the running sign-in, a `signinProc` (stdin writer, kill, exit wait) or nil
- url: the sign-in's fallback URL, from its `visit:` line (R3970)
- prompt: whether the paste prompt has appeared (R3970)
- lastLine: the sign-in's last output line, kept as the detail when it ends signed out (R3972)
- detail: the last failed sign-in's reason, cleared when the next one starts (R3972)
- env: the server-side collaborators as functions: `locate`, `authStatus(cli)`, `override()` (is `[luhmann] command` set), `setupURL()`, `launch()`, `startSignin(cli)`

## Does
- checkReady(locate, authStatus, setupURL) → (cli, error): the check (R3957, R3958). A locator miss is a `*LuhmannSetupError{Reason: no CLI, Looked}`; `auth status` output read by parseAuthStatus, signed out or unparseable is `{Reason: signed out, Detail}`. Each error carries setupURL (R3959).
- parseAuthStatus(out) → (loggedIn, detail): reads only the `loggedIn` field of the JSON; exit code ignored by the caller; unparseable is false with the parse error (R3958).
- LuhmannSetupError.Error(): the reason, the detail, then "Set it up at URL" or, without a URL, the words: install the desktop app or Claude Code, or run `claude auth login` (R3959).
- scanSigninOutput(out) → (url, prompt, last): `visit: <url>` gives the URL, `Paste code` the prompt, and the last non-empty line; it reads the accumulated output, not complete lines, because the prompt ends with no newline (R3970). Pure.
- State() (actor): a running sign-in reports `signing-in` with url, prompt, and as detail the CLI's reply to a pasted code (R3977); otherwise override → `ready`, else checkReady decides `no-cli` (with looked), `signed-out` (with detail) or `ready` (R3975).
- Login() (actor): with a sign-in running, answer State; else locate the CLI, start `<cli> auth login` with a held stdin pipe, clear detail, arm the 10-minute kill (R3969, R3973), and start the output reader, which posts each chunk to the actor (read later by scanSigninOutput) and, after the exit, the check's result (ended).
- Close() (actor): kill a running sign-in; the server's graceful teardown calls it, since the process would otherwise outlive the server (R3978).
- Code(code) (actor): write `code` and a newline to the sign-in's stdin; no sign-in is an error the handler answers 409 (R3971).
- ended (actor): drop the sign-in; if the check still reads signed out, keep lastLine as detail (R3972).
- Launch: the server's launch; a setup error answers with State (R3976).
- the page (ui-luhmann-setup-page.md): `install/html/luhmann-setup.html`, served by the UI's static root, renders State's four states and calls the endpoints below; it holds no logic the endpoints do not (R3964-R3968).
- handlers on the UI mux: `GET /luhmann/setup/state`, `POST /luhmann/setup/login`, `/code`, `/launch`, each refusing a non-loopback request with 403 (R3974).

## Collaborators
- Server: LuhmannChildArgv hands luhmannChildArgv the real check (R3956); supplies env (the locator, the `auth status` runner, the override flag, the UI port for setupURL, the launch) and registers the handlers with the content routes.
- ClaudeLocator: the search; its `*claudeNotFoundError` carries the places looked.
- ChanSvc: the actor owning the sign-in.

## Sequences
- seq-luhmann-setup.md

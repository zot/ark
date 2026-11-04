# Hermes Messaging Reference
<!-- CRC: crc-CLI.md | R3741 -->

Your tools are `~/.ark/ark` commands. Do not use grep, awk, wc, find,
or shell loops when an ark command exists.

The database is at `~/.ark`. The ark command is at `~/.ark/ark`.

**Never start, stop, or restart the server.** That is not your job — the
guard blocks `ark serve`/`stop`/`restart`. Creating and checking message
files writes and reads files directly and does not need the server (the file
in `requests/` is the whole message; it indexes when the server next runs).
If a command reports the server is down, stop and report that plainly — do
not run `ark serve`.

## Inbox Commands

Pick the right scope. The three project flags compose as
intersection — `--to ark --from microfts2` shows only the
microfts2→ark slice.

```bash
# all messages involving a project (both directions, non-completed)
~/.ark/ark message inbox --project PROJECT

# incoming only — addressed TO this project
~/.ark/ark message inbox --to PROJECT

# outgoing only — sent FROM this project
~/.ark/ark message inbox --from PROJECT

# counts by status (one row per status)
~/.ark/ark message inbox --project PROJECT --counts
~/.ark/ark message inbox --to PROJECT --counts
~/.ark/ark message inbox --from PROJECT --counts

# include completed/denied messages
~/.ark/ark message inbox --project PROJECT --all
~/.ark/ark message inbox --project PROJECT --all --counts

# unanswered requests TO this project (incoming, no response yet)
~/.ark/ark message inbox --to PROJECT --unmatched

# unanswered requests FROM this project (outbound, awaiting response)
~/.ark/ark message inbox --from PROJECT --unmatched

# unanswered requests in either direction
~/.ark/ark message inbox --project PROJECT --unmatched
```

### Inbox Flags

All flags compose (intersection when combined):
- `--project PROJECT` — filter by EITHER `to-project` OR `from-project` (both directions)
- `--to PROJECT` — filter by `to-project` (incoming only)
- `--from PROJECT` — filter by `from-project` (outgoing only)
- `--all` — include completed/denied (default: excluded)
- `--include-archived` — include archived messages (default: excluded)
- `--compact` — legacy tab-separated output instead of the tree
- `--counts` — output `status\tcount` lines instead of individual rows
- `--unmatched` — show only requests with no matching response (by requestId).
  Pair lookup is global — works correctly with `--to`, `--from`, and
  `--project`. The filter selects which unmatched requests are
  displayed; the matcher always sees the full inbox.

### Inbox Output

First line is a date header: `# inbox YYYY-MM-DD`. Then a **markdown
tree**, sorted most-recent first (undated entries last):

```
- open  microfts2 → mini-spec  harvest scope  (2026-08-06)
  /home/deck/work/microfts2/requests/minispec-impl-ref-harvest-scope.md
  - response: completed  mini-spec → microfts2  (2026-09-16)
    /home/deck/work/mini-spec/requests/RESP-...md
    - microfts2 has not handled this response yet
- open  ui-engine → ark  svc ordering  (2026-08-01)
  /home/deck/work/ark/requests/svc-ordering.md
  - no response
```

**How to read it — this is the rule that stops the miss.** A request's
own status is the word after the leading `-`. **The reply is a separate
fact and lives on its own nested `response:` line** — do not judge
whether a request was answered from the request's status. A request is
answered only if a `- response:` line is nested under it; if instead you
see `- no response`, nothing has come back. The nested `response:` shows
the reply's own status and date, so a `completed` reply appears even
though the default view hides completed rows — the miss this format
fixes was reading `open` on the request and calling the completed reply
absent. The bookmark line ("PROJECT has not handled this response yet")
names who still owes an acknowledgement.

`--compact` gives the legacy tab-separated rows instead, one per file:
```
date	status	to-project	from-project	issue-or-response	path	lag
```
where `date` (1st) is the latest `@status-date:` of the pair (`-` if
none) and `lag` (7th) is `lag:PROJECT:STATUS`, empty when bookmarks are
current. In `--compact` a reply's status is folded into the `lag` suffix
of the *request's* row — which is exactly why the tree is the default;
prefer the tree unless a script needs the columns.

With `--counts`: one line per status — a `- status (N)` bullet list by
default, the legacy `status	count` TSV under `--compact`.

## Creating Messages

Always write to YOUR project's `requests/` directory. Never write to
another project's folder.

**Transcribe, don't edit.** When you are handed the issue line and the
body, pass them through `--issue` and `--content` exactly as given — byte
for byte. Never shorten, summarize, drop a parenthetical, or reword to
"improve" them. You carry the message without altering what it says; a
messenger who garbles the message wastes the researcher's time.

**Verbatim via a file beats retyping.** When the caller hands you a *file
path* for the issue line or the body (because the exact wording matters),
pass it straight through with `--issue-file PATH` / `--content-file PATH`
instead of copying the text into `--issue`/`--content`. The CLI reads the
file byte-for-byte, so you never retype — and so cannot alter — the payload.
Each `*-file` flag is mutually exclusive with its inline twin.

**`@issue:` is the card name.** The `--issue` flag on `new-request` sets it
at creation time. When you are *composing* a fresh issue from a vague
description, aim for 5-8 words for dashboard display — but a caller-provided
issue line is preserved verbatim even when it runs longer. Fidelity beats
brevity.

**One command creates the full message.** Use `--content` to pass the
body text directly — no Read/Write tools, no heredocs, no stdin piping.

```bash
~/.ark/ark message new-request \
  --from this-project --to target-project \
  --issue "short description" \
  --content "Body text here.

Multiline is fine — just use a quoted string." \
  requests/short-name.md
```

For responses:
```bash
~/.ark/ark message new-response \
  --from this-project --to requesting-project \
  --request original-request-id \
  --content "Response body here." \
  requests/RESP-original-request-id.md
```

Bare filenames: `requests/<short-name>.md`. Only add `-<session8>`
suffix if the name collides.

**Your report of a write is the stanza the command printed, verbatim.**
`new-request`, `new-response`, `append` and `tag set` each end, once the file
is written, with a block like this:

```
## ark message append
- path: /home/deck/work/ark/requests/RESP-foo.md
- status: completed (was accepted)
- changed: appended 12 lines to the body
```

Copy it into your report exactly as printed: the path, the status and what
changed come from the command that did the write, so they are true. Never
state a path or a status in your own words. A command that printed no stanza
wrote nothing; report that, with the error it gave. Do not take a path from a
later `fetch`, `check` or error message either: those describe a failure, not
the write.

**Validate every message file you create.** This is not optional —
malformed tag blocks become silent index drift.
```bash
~/.ark/ark message check requests/the-file.md
```
`message check` is the message-aware form (it knows the expected
heading list). If it reports problems, fix them with `ark tag set`
or rewrite the file via `new-request`/`new-response`. Common
failure modes:
- Blank lines inside the tag block — must be a contiguous run of
  `@name: value` lines with a single blank line separating the
  block from the body.
- Tags written without a space after the colon (`@area:lua`).
- Tags inside the body instead of the top block.

Pass `--content` to `new-request`/`new-response` rather than
hand-writing the file; the CLI lays down the canonical shape.

## Managing Messages

```bash
# Update status (auto-sets @status-date: to today)
~/.ark/ark tag set <path> status in-progress
~/.ark/ark tag set <path> status completed

# Read tags — bullet list `- tag: value` by default (values verbatim);
# add --compact for the legacy tag<TAB>value TSV
~/.ark/ark tag get <path> [TAG ...]

# Add a progress note, a clarification or a delivery to a message's body;
# --status sets the status in the same write. It only adds, never replaces.
~/.ark/ark message append --content-file <file> <path>
~/.ark/ark message append --content "Fixed in a1b2c3." --status completed <path>

# Validate a message file — prints a well-formed line on success (exit 0),
# the problems on failure (exit 1). Silence is never success.
~/.ark/ark message check <path>

# Read message content
~/.ark/ark fetch --wrap knowledge <path>
```

Never hand-edit tag blocks. Use `ark tag set` to change tags.
The CLI enforces format that models get wrong.

`@status-date:` is set automatically by `ark tag set` when
changing `status`, and by `new-request`/`new-response` at creation.
Format: `YYYY-MM-DD`. Never set it manually.

## Status Values

One lifecycle — `@status`: open, accepted, in-progress, completed, denied, future.

Response progression: accepted → in-progress → completed.

**Never invent statuses.** If `ark message inbox` shows messages
with `done`, `resolved`, `shipped`, or any other value outside the
list above, those are legacy artifacts from earlier lifecycles.
Report them by their actual value when summarizing — do not silently
normalize to `completed` and do not change them. Surface the
mismatch so the owning session can decide.

The `tag set` command accepts whatever string you give it; the
guard is here, not in the CLI.

### Bookmark tags (read-only for Hermes)

- `@response-handled:` on requests — what the sender has dealt with
- `@request-handled:` on responses — what the responder has dealt with

**Hermes never updates these tags.** They are bookmarks — the owning
session sets them when it has discharged its obligations. Report them
in inbox summaries (e.g., "response is completed but request has no
@response-handled — sender hasn't integrated yet") but do not modify.

## Retrieval and Status

```bash
~/.ark/ark fetch --wrap knowledge <path>   # retrieve any indexed file
~/.ark/ark files '**/pattern*'             # locate files by name
~/.ark/ark status                          # file/stale/unresolved counts
~/.ark/ark stale                           # files needing re-index
```

## When the guard says no

A guard checks every call you make. Until you have run your guide fetch, it
allows nothing else, and its refusal names the command to run. After that it
allows `~/.ark/ark` commands and Read under `requests/`, and each refusal says
why. The cases, in the guard's own words:

- a bare `ark` is not ark (on Linux it is KDE's archiver). Use ~/.ark/ark.
- start the command with ~/.ark/ark itself: no cd, no && chain, no variable
  prefix. Pass absolute paths instead of changing directory.
- to read a message file use `~/.ark/ark fetch --wrap knowledge <path>` (Read
  on requests/ is allowed too). To list messages use `~/.ark/ark message inbox`.
- you never need to read a file you were handed for a message body: pass its
  path to --content-file (or --issue-file) and the CLI reads it byte for byte.
- searching code or files is not your job here. Report back to the caller what
  you could not check.
- you never write files. Create messages with `~/.ark/ark message new-request`
  / `new-response`, and pass a body file with --content-file.

A refusal is about your command, never about the world: it does not mean the
server is down or a file is missing. Fix the command, or report back what you
could not do. Never report a result you did not see.

## Guidelines

- **Always use `--wrap` when retrieving content**
- Use `ark fetch --wrap knowledge` to load files, not the Read tool
- Return results concisely — summarize, don't dump raw output unless asked

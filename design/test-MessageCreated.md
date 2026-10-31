# Test Design: message @created tag
**Source:** specs/messaging.md

Cheap, pure tests over R3439 — the immutable `@created:` date. Creation stamps it
(a pure tag-block helper), and a set-tags update never rewrites it (a pure update
helper). Both properties are invisible when violated: a missing stamp, or a
re-stamped `@created`, looks fine until someone needs the original authoring date
of a response in a thread.

## Test: creation stamps an immutable @created
**Purpose:** `new-request` and `new-response` stamp `@created` = the creation
date, equal to `@status-date` at that moment. (R3439)
**Input:** `newRequestTags` / `newResponseTags` with a fixed `now`.
**Expected:** `@created` == the date, and `@created` == `@status-date` at creation.
**Refs:** crc-CLITree.md
**Code:** cmd/ark/message_cli_test.go
**Alarm:** 1
**Fire alarm:** drop the `tb.Set("created", date)` line in `newRequestTags` (or
`newResponseTags`) — then `@created` is absent and every successive response
records no authoring date, silently. Red: `@created` = "" (ok=false), want
2026-09-18.
**Inject:** cmd/ark/message_cli.go:newRequestTags, cmd/ark/message_cli.go:newResponseTags
@alarm-hash: 9e96bc2100573409
**Pulled:** 2026-10-31 — 2026-10-31 — rang again: @created = "" (ok=false), want 2026-09-18, with the stamp dropped from newRequestTags *Earlier —* 2026-09-18 — rang (request: @created = "" when the stamp is dropped)
## Test: a tag update never rewrites @created (write-once)
**Purpose:** `applyTagUpdates` (the set-tags core) restamps `@status-date` on a
status change but leaves `@created` untouched, so a message's creation date
survives every later status/bookmark change. (R3439)
**Input:** a tag block carrying `@created: 2026-09-18`; `applyTagUpdates` with
`{status: completed, response-handled: completed}` and a later `now`.
**Expected:** `@created` still 2026-09-18; `@status-date` moved to the later date.
**Refs:** crc-Server.md
**Code:** tagblock_test.go
**Alarm:** 2
**Fire alarm:** add `tb.Set("created", now.Format("2006-01-02"))` to
`applyTagUpdates` (the "keep created fresh" mistake) — then a status change
silently overwrites the creation date. Red: `@created` = 2026-10-01, want
2026-09-18. This is the invisible-when-violated property `@created` exists for.
**Inject:** server.go:applyTagUpdates
@alarm-hash: 7a8789682c29fdce
**Pulled:** 2026-10-31 — 2026-10-31 — rang again: "@created rewritten by a later update: got 2026-10-01, want 2026-09-18", with applyTagUpdates re-stamping it *Earlier —* 2026-09-18 — rang (@created = 2026-10-01 when applyTagUpdates re-stamps it)
## Test: append adds to the body and never replaces it
**Purpose:** R3738. A message is a half-thread that grows; the verb that grows
it must keep every byte already there, tag block included.
**Input:** a response file with a tag block and a two-line body; `appendMessage`
with a two-line text and no status.
**Expected:** the file is the original content, then a blank line, then the
text; the tag block is unchanged; the stanza says `appended 2 lines to the
body` and `status: accepted` with no `(was …)`.
**Refs:** crc-CLI.md
**Code:** cmd/ark/message_cli_test.go
**Alarm:** 3
**Fire alarm:** make append write the text in place of the old body; red is
"original body lost".
**Inject:** cmd/ark/message_cli.go:appendMessage
@alarm-hash: 099546577d86467a
**Pulled:** 2026-10-31 — 2026-10-31 — rang: "original body lost" and "text not appended after a blank line", with append writing the text alone

## Test: append refuses a file that is not a message
**Purpose:** R3738, R3740. The verb must never append to an arbitrary file, and
a refusal must leave no stanza for a messenger to quote.
**Input:** `appendMessage` on a markdown file with no `@ark-request` or
`@ark-response` tag, and on a path that does not exist.
**Expected:** both return an error and an empty stanza; the markdown file is
unchanged.
**Refs:** crc-CLI.md
**Code:** cmd/ark/message_cli_test.go
**Alarm:** 4
**Fire alarm:** drop the message-tag check; red is "appended to a file that is
not a message".
**Inject:** cmd/ark/message_cli.go:appendMessage
@alarm-hash: 099546577d86467a
**Pulled:** 2026-10-31 — 2026-10-31 — rang: "appended to a file that is not a message" and the refused file changed, with the message-tag check disabled (a first injection that deleted the check broke the build and was not counted)

## Test: append --status sets status in the same write
**Purpose:** R3739, R3740. "Move this response to completed with this text" is
one command, and the stanza must say what the status was, since that is the
claim a messenger reports.
**Input:** an `accepted` response; `appendMessage` with status `completed`.
**Expected:** `@status: completed` and today's `@status-date` in the file, the
text appended; the stanza says `status: completed (was accepted)`.
**Refs:** crc-CLI.md
**Code:** cmd/ark/message_cli_test.go
**Alarm:** 5
**Fire alarm:** leave the `(was …)` out of the stanza; red is "stanza does not
name the previous status".
**Inject:** cmd/ark/message_cli.go:confirmationStanza
@alarm-hash: 5f3b930997f6cb32
**Pulled:** 2026-10-31 — 2026-10-31 — rang: "stanza does not name the previous status", with the was clause disabled

## Test: new-request, new-response and tag set print the stanza
**Purpose:** R3740, R3742. Before this, `new-response` printed nothing at all,
so a messenger had no words from the command to report.
**Input:** `new-request` and `new-response` run through the real command tree
into a temp dir; `cmdTagSet` setting `status completed` on the response.
**Expected:** each prints its stanza on stdout: `## ark message new-request`
with `status: open` and `changed: created request …`; `## ark message
new-response` with `status: accepted`; `## ark tag set` with `status:
completed (was accepted)` and the tag in `changed`.
**Refs:** crc-CLI.md
**Code:** cmd/ark/message_cli_test.go
**Alarm:** 6
**Fire alarm:** remove the stanza print from `new-response`; red is
"new-response printed no stanza". A second injection removing it from
`cmdTagSet` is red as "tag set printed no stanza".
**Inject:** cmd/ark/message_cli.go:messageNewResponseAction, cmd/ark/main.go:cmdTagSet
@alarm-hash: 22892c2fa8172b25
**Pulled:** 2026-10-31 — 2026-10-31 — rang on both injections, one at a time: "new-response printed no stanza", and "tag set printed no stanza"

## Test: append keeps a UTF-16 message in UTF-16
**Purpose:** R3739. ark reads and writes UTF-16 text files (PowerShell 5 makes
them by default), so an append must write the file back in the encoding it was
read in. A past-the-list probe found this unguarded (2026-10-31): writing plain
UTF-8 left every other test green.
**Input:** a response file saved as UTF-16LE with a BOM; `appendMessage`.
**Expected:** the file is still UTF-16LE and decodes to the original content,
a blank line, and the note.
**Refs:** crc-CLI.md
**Code:** cmd/ark/message_cli_test.go
**Alarm:** 7
**Fire alarm:** write the appended file without re-encoding it; red is "append
rewrote a UTF-16 message in another encoding".
**Inject:** cmd/ark/message_cli.go:appendMessage
@alarm-hash: 099546577d86467a
**Pulled:** 2026-10-31 — 2026-10-31 — rang: "append rewrote a UTF-16 message in another encoding", with the re-encoding removed


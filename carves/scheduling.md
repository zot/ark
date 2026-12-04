# Scheduling

Ark can schedule: tags declared in `ark.toml` carry dates and recurrences, an
in-memory queue fires them through pubsub, chimes tick on fixed cadences, and
`ark schedule` has eight subcommands. It has gone through several iterations
since March 2026. **Nobody has used it.** Its author has never put a real
appointment in it or tested it personally, and the only schedule source on the
dev box is a test fixture.

So this carve does two things. It establishes what actually exists and clears
away the specs and requirements left over from earlier iterations. And it
finds out what it would take for Bill to use it.

Opened by Bill, 2026-10-21.

## Status

- [ ] <a id="1"></a> **Item 1 — what exists.** **MEASURED (2026-10-21), see [What exists](#exists).**
      Re-check before relying on any line of it.
- [ ] <a id="2"></a> **Item 2 — clear the old iterations out of the docs.** **OPEN (not
      queued.)** Superseded specs and design files, contradictions, stale and
      never-built requirements. `/mini-spec`. See Item 2.
- [ ] <a id="3"></a> **Item 3 — defects found in the survey.** **OPEN (not queued), NOT
      VERIFIED beyond a spot check.** See Item 3.
- [ ] <a id="4"></a> **Item 4 — chimes nobody hears.** **OPEN (not queued.)** See Item 4.
- [ ] <a id="5"></a> **Item 5 — what it takes for Bill to use it.** **OPEN (not queued.)** The
      point of the carve. See Item 5.
- [ ] <a id="6"></a> **Item 6 — who scheduling is for.** **OPEN (not queued.)** See Item 6.
- [x] <a id="7"></a> ~~**Item 7 — recurrence grammar.**~~ **LANDED (2026-10-30 — `#191`.)** Holidays and the
      grammar defects. See Item 7.
- [x] <a id="8"></a> ~~**Item 8 — parse errors as `@ark-error` files.**~~ **LANDED (2026-10-30 — `#192`.)**
      O118's defect, designed 2026-10-30. `/mini-spec`. See Item 8.
- [ ] <a id="9"></a> **Item 9 — schedule editing widgets in content views.** **OPEN (not
      queued.)** See Item 9.
- [ ] <a id="10"></a> **Item 10 — a scheduling UI.** **OPEN (not queued.)** Events and global
      todo/checklist items in one place. See Item 10.

<a id="exists"></a>
## What exists

Measured 2026-10-21 by reading the code and running the CLI against the live
server. A survey, not an audit: each line is a claim to re-check before it is
built on.

**The engine.** `EventScheduler` (`scheduler.go`) keeps a heap of
`ScheduledEvent`s and one `time.AfterFunc`. The indexer finds tags declared
under `[schedule.tag.X]`, and `server.processScheduleItems` hands them to
`EnsureUpcoming`, which arms the next occurrence only. When an event fires,
`fire()` publishes the tag through pubsub and, unless the tag's lifecycle is
`none`, appends `@ark-event-fired:` to an audit log (`fireLogMutate`), trimmed
to `log_cap`, plus `@check-gap:` when the tag has a `default_duration`. **Publishing
is the only effect of a fire.** No message, notification, launch or UI change
follows unless something has subscribed. Fires missed while the server was down
are not backfilled. At startup `ScanCheckGaps(7)` writes unresolved gaps to
`tmp://watchdog/missed-events`.

**State.** The queue is memory only. Audit logs are on disk at
`~/.ark/schedule/<hash>.md` (lifecycle `disk`) or at `tmp://schedule/…`
(lifecycle `tmp`). The index holds only the `schedule` and `schedule_config`
I-fields ([record-formats.md](../specs/record-formats.md)).

**Chimes.** Six `@chime-Nm:` cadences (1, 5, 15, 30, 45, 60 minutes) in
`~/.ark/chimes.md`, auto-declared with lifecycle `none`. A fire carries an
RFC 3339 timestamp. Consumed with `ark subscribe --tag chime-Nm` and `ark listen`;
there is no chime CLI.

**CLI.** `ark schedule search | change | tags | parse | upcoming | logs |
suppress | unsuppress` ([cli-commands.md](../specs/cli-commands.md)).

**Lua.** `mcp.scheduled` and `mcp.reschedule` exist
([lua-api.md](../specs/lua-api.md)); no app calls them. **No UI** shows
schedules or chimes.

**Specs.** [scheduling.md](../specs/scheduling.md) (data model),
[schedule-lifecycle.md](../specs/schedule-lifecycle.md),
[chimes.md](../specs/chimes.md),
[006-schedule-record-only.md](../specs/migrations/complete/006-schedule-record-only.md)
(the current model: logs are audit only, the queue is the authority),
[pubsub.md](../specs/pubsub.md), and the `[schedule]` keys in
[config.md](../specs/config.md). [features.md](../specs/features.md) has no
scheduling row; chimes appear only under Luhmann.

**Tests.** `scheduler_test.go` (8 tests, parsing and bounds) and
`reschedule_test.go` (1). Nothing tests `fire`, `EnsureUpcoming`, log scanning,
chimes or lifecycles; `design.md` records these as gaps (O29, O33, O38, O39).

**Live on the dev box.** Declared: the six chimes, `@deadline` (all day),
`@reminder` (30m), `@standup` (15m). The only real source is a test fixture.
One audit log, last written 2026-10-19: 19 reminder fires, 15 standup fires, 16
unresolved `@check-gap:` lines. Nothing subscribes to chimes, so they publish to
no one. The server log has no record of fires.

**Where it came from.** Private planning notes (March 2026) framed scheduling as
the "nervous system" for Franklin, the planned personal-assistant agent: a sense
of "today", stale inboxes noticed, missed appointments raised the next morning
("damage control, not replay"). Also planned and never built: a calendar view in
the ark app (month/week/agenda), date-picker and ack widgets in the editor,
an agent that dispatches schedule events to other agents, holidays (R813), and
`@ended:` to stop a recurrence (R825).

## Parts

**Item 2.** Clear the earlier iterations out of the docs, so a reader meets
only the current model.

- **Superseded, by the survey:** [design/seq-scheduling.md](../design/seq-scheduling.md) (the forward window,
  `@ark-event-upcoming:`, `IsScheduledFire`); [specs/scheduling.md](../specs/scheduling.md) §Log file
  naming and §Lifecycle; `schedule-lifecycle.md` §Log Writing on Event Fire;
  `pubsub.md` §Scheduling as a Subscription Property (`--scheduled` and
  `--recurring` were retired); the `AddChime()` step in `seq-pubsub.md`.
- **Mixed:** `seq-chimes.md` (steps 1.5 and 2.5), `crc-EventScheduler.md`
  (`monthBuckets`, `IsScheduledFire`). **Unchecked:** `crc-PubSub.md`.
- **Contradictions with the code:** log names are documented as reversible
  path encodings in three places, while the code hashes; `chimes.md` still cites
  the retired `[schedule].tags` key; `cli-commands.md` says `change` updates the
  retired `@ark-event-upcoming:` marker.
- **Requirements:** about 19 with no code anchor. Some describe the retired
  upcoming-marker model (R877, R964, R966, R1006, R1008), some were never built
  (R825, R813, R878, R892, R912, R913, R980), some have the wrong path (R1013
  against R2824). Fourteen were already set aside in June for a retire, reword or
  gap decision that is Bill's.
- **Grammar leftovers:** `pubsub.md` lists the PERIOD scopes `of the week`
  and `of the year`, which `ComputeNext` never implemented (gap O241). Likely an
  earlier iteration's; give them a meaning or drop them.
- **features.md** gets a scheduling row once Item 5 says what scheduling is for.

**Item 3.** Defects the survey found. The first two were spot-checked.

- **A `tmp` lifecycle drops its fire audits.** `processScheduleItems` installs
  `WriteTmpLog` and `ReadTmpLog` and sets them back to nil when it returns
  (`server.go` 1089-1109; again around 428-446). A later fire of a tmp-lifecycle
  tag finds them nil and writes nothing. Assigning those fields outside any
  actor is also a likely data race, against
  [architecture.md](../specs/architecture.md).
- **`fire()` only publishes** (confirmed). Not a defect in itself, but it is why
  a fire is invisible to a person.
- `ark schedule --help` says "(requires server)", but `search`, `tags` and
  `parse` run without one.
- Comments still say chimes default to lifecycle `disk` (`fire()`, `isChimeTag`);
  the code says `none`.
- Malformed schedule values are skipped silently (O118). Every error here
  should be baby food. Item 8 is the design.
- **`ark schedule change` cannot change a recurring tag** (found 2026-10-30,
  reading `rescheduleTag`). It parses the *old* value with `ParseDateValue`,
  which rejects every recurrence rule, so the tag reads as not found. It also
  rewrites the line with `strings.Replace` over the file's lines, which is
  simple-dom's job (CLAUDE.local.md, "simple-dom for editing tag lines").

**Item 4.** Chimes publish every minute to nobody. They were built to keep a
Luhmann session's prompt cache warm, and the keepalive in `luhmann next`
replaced that use in July 2026. Decide: keep them as a clock other features can
subscribe to, make them lazy (arm a cadence only while it has a subscriber), or
retire them. Chime ticks also flooded `ark schedule search` (about 24 entries in
a 15-minute window), the one usability complaint on record.

**Item 5.** What it takes for Bill to use it. The survey suggests the main
reason it has gone unused: **a fire reaches no person.** It publishes, and
nothing a person looks at is subscribed. Before building anything, find out
from Bill:

- What he would schedule first, and where he would write it (a daily note, a
  project file, a dedicated file).
- How a fire should reach him: a desktop notification, a line in the ark UI, a
  Franklin morning briefing, Emacs, the terminal of a running Claude session.
- What the "damage control" view looks like: missed and unacknowledged events,
  next morning.
- What stays out: the Franklin design's anti-nag rule ("not today" is not
  "overdue") pulls against reminder-style scheduling.

Then the smallest end-to-end path he will actually use, tried on his real notes
before anything is generalised. [observability.md](observability.md)'s generated
paths fit here: the queue and the missed events are natural inspectors.

**Item 6.** Who scheduling is for. Franklin's persona (March 2026) says "not a
calendar"; the scheduling design two weeks later makes scheduling Franklin's
nervous system. The agent files never mention schedules. Item 5's answers
probably settle this; record the decision either way.

**Item 7.** The recurrence grammar, written so Bill can put US holidays in his
notes (2026-10-29). `every 4th Thursday of November`, `every 2nd Monday of
October`, `every last Monday of May`, `every 15th of April`; `first` and `last`
as ordinals; `every day`; months lacking an occurrence (a 5th Thursday, a 31st)
are skipped. Two defects of the Item 3 kind went with it: `at 5pm` and
`at 9:30am` fired at 09:00, and `every 2nd Saturday of the month` (the spec's
own example) fired on the 2nd of every month. The grammar is in
[pubsub.md](../specs/pubsub.md) §Time Value Format, R3703-R3709, tested by
[design/test-Recurrence.md](../design/test-Recurrence.md). Holiday rules stay generic, with no named holidays
(DECIDED Bill, 2026-10-29): names bring locale questions.

**Item 8.** Parse errors become files. A schedule value that does not parse is
skipped silently today (O118, and the same for recurrence rules); it should
leave a record a person finds. The design, worked out with Bill 2026-10-30; the
behaviour now lives in [error-files.md](../specs/error-files.md) and
[scheduling.md](../specs/scheduling.md) "Schedule parse errors" (R3710-R3732):

- **The record is a file, not a DB row** (DECIDED Bill), since the DB is
  disposable. `@ark-error` is a new tag; nothing used it before.
- **A few shared files, one line per entry** (DECIDED Bill):
  `~/.ark/errors/errors-N.md`, a short plain header, then entries separated by
  blank lines so each is its own small chunk. An entry is self-contained:
  `@ark-error: SUBSYSTEM DATE REST`, the date first-seen (DECIDED Bill), so
  which file holds it does not matter. New entries fill the lowest-numbered
  file with room; a file whose entries are all gone is deleted unless a person
  wrote something in it (DECIDED Bill). Keep the header short: rewording it
  makes old files outlive their last entry, which is harmless.
- **Edited in place with simple-dom** (DECIDED Bill): each entry is a node with
  stencil fields (subsystem, date, rest), the model being mini-spec's
  `PartLine`; every other byte survives; every write is read back. Plain lines,
  not bullets (Bill): the reader cuts each entry line out of the base's text
  itself.
- **A write-through cache for the server's lifetime** (DECIDED Bill): parsed on
  first use, owned by the DB actor, edits written through off the actor (temp
  file and rename). A change on disk that is not the server's own write (its
  content differs from what was last written) is re-read.
- **Indexing records, a pass decides** (DECIDED Bill): each stored file records
  "its failures are now X" (possibly none) in a per-path map; one coalesced pass
  runs when `writeIdle()` holds and reconciles the cache, matching on everything
  but the date. While its writes run it holds `writeIdle()` open, so passes never
  overlap; the watcher indexes the files.
- **An append's record is partial** (found live): it sees only the appended
  chunks, so it can add entries but never clear one (R3727).
- **Known hole** (accepted, Bill): the record map is memory only (O243).

Superseded the same day, kept so the reasons survive: one file per error named
by its time (Bill preferred a couple of shared files segmented by number); the
pass asking for its files to be indexed (it raced the watcher to store each new
file, and nothing depended on it once the pass stopped reading the index); a
mirror of `@ark-error` tags fed by index callbacks, then one filled from the
directory with a dirty flag (both replaced by the cache); reading error files
with `ExtractTagValues` rather than simple-dom (right only while files were
written whole and never edited).

**Item 9.** Schedule editing widgets in the content views (Bill, 2026-10-30).
Changing a date, a time or a recurrence should not mean retyping the value: a
schedule tag in a content view gets a widget that edits it, writing back a
value the grammar reads. The CM6 editor already has the shape to build on:
`markdown-editor/src/tag-widget.ts` gives `@status` a dropdown of its fixed
values. A schedule widget is the same idea with a date and time picker, and
perhaps a recurrence builder. The write is an edit of a person's own file,
which is simple-dom territory (CLAUDE.local.md), and it should share its
rewrite with `ark schedule change` (Item 3) rather than grow a second one.

**Item 10.** A scheduling UI (Bill, 2026-10-30). There is still no place to see
scheduled things. It should show tagged events (what `ark schedule search`
returns, by day and week) and global todo/checklist items gathered from across
the corpus. **Todo items do not exist yet**: no tag or spec defines them (checked
2026-10-30), so they need a design of their own first. Whether a todo is a tag,
a markdown checkbox, or both is open. This is likely the "damage control" view
Item 5 asks about, and where a fire reaches Bill may end up being here; Item 6
(whether Franklin owns scheduling) bears on it too. A Frictionless view in the
ark app by default.

## Open questions

@undecided: whether chimes stay, go lazy, or retire; Item 4.
@undecided: how a fire reaches Bill; Item 5, Bill's answer.
@undecided: whether Franklin owns scheduling; Item 6.
@undecided: what a todo/checklist item is (a tag, a markdown checkbox, or both); Item 10.

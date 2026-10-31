# Test Design: Bloodhound watermark → pool fallback
**Source:** crc-RecallWatcher.md

Covers the three server-selection branches (R3280) and their observable
effects: the pool route (R3281), the not-served report (R3282), and the
recognition gate that no longer requires a session secretary (R3279).

## Test: poolCanServe truth table
**Purpose:** validates the pool pre-check that decides between the pool route
and the not-served report (R3280). Pure decision logic over the roster — the
cheap deterministic case, so it is tested with a fake hub and no DB.
**Input:** `newFixerWatcher(&fakeLuhmannHub{...})` with the pool roster varied:
nil hub; seated owner with an empty roster (room to grow); a free secretary; all
secretaries busy with room; all busy at `pool_max`.
**Expected:** false when no orchestrator is seated; true when a secretary is
free; true when none is free but the roster is below `pool_max`; false when
none is free and the roster is at `pool_max`.
**Refs:** crc-RecallWatcher.md

## Test: watermarkHuntID cannot collide with a CLI id
**Purpose:** the two origins share one request-doc namespace, so a collision
would cross-deliver one hunt's findings to the other's waiting reader — a
silent, hard-to-diagnose failure. Pins the `wm-` prefix that keeps watermark ids
out of the CLI's integer-nonce space (R3280).
**Input:** `watermarkHuntID("sess-A", 7)`, and a representative CLI id (a bare
decimal nonce).
**Expected:** the watermark id carries the `wm-` prefix, embeds session and bid,
and does not parse as a bare integer.
**Refs:** crc-RecallWatcher.md

## Test: enqueueWatermarkHunt writes a Fixer-shaped request doc
**Purpose:** the pool path reuses the CLI pipeline's readers verbatim, so the
doc it writes must be recoverable by `scopeOf` and `clueOf` and must mark the
hunt raw (R3281). A body the Fixer can't parse would route a curated hunt to
Luhmann and deliver a watermark's findings to nobody.
**Input:** a watcher over `setupRecall(t)`'s DB with a seated fake hub; a
`bloodhoundReq` carrying a clue plus one `filter-files` and one `exclude-files`
glob.
**Expected:** `tmp://BLOODHOUND-CLI/wm-<session>-<bid>` exists; its body carries
the `@ark-bloodhound-cli` head tag, a `curate: false` line, one
`filter-files:`/`exclude-files:` line per glob, and the clue; `scopeOf` recovers
both globs and `clueOf` recovers the clue with the metadata stripped; the pool
records `origin`/`bid`/`clue` and `raw == true` for the path.
**Refs:** crc-RecallWatcher.md, seq-recall-watcher.md#4

## Test: the Fixer's request trigger leaves a watermark hunt as recorded
**Purpose:** writing the watermark's request doc fires the Fixer's request
trigger like any CLI request (R3552). Every earlier test called the handlers by
hand with a hand-built `cliRequest`, so none could see the trigger re-record the
hunt: origin dropped (the return then wakes the CLI path, R3281) and the path
queued twice (one hunt routed to two secretaries, its doc stacked with two
addresses). Measured live 2026-10-22 and 2026-07-31.
**Input:** a watcher over a live test DB with a seated fake hub and an empty
pool, the Fixer subscribed with production's own `subscribeFixer`; enqueue one
watermark hunt, then drain the Fixer's events and dispatch each with
production's `dispatchFixerEvent`.
**Expected:** at least one request event was delivered (else the test proves
nothing); the pool's record for the path still carries the origin, bid and
clue; the path is pending exactly once; exactly one stand-up directive was
pushed to the hub.
**Refs:** crc-RecallWatcher.md, seq-recall-watcher.md#4
**Code:** bloodhound_watermark_pool_test.go
**Alarm:** 1
**Fire alarm:** disable the request trigger's `wm-` id guard, so it records the
watermark as a CLI hunt; the origin comes back empty, pending holds the path
twice, and two stand-ups are pushed.
**Inject:** recall_watcher_cli.go:onBloodhoundCLIRequest
**Pulled:** 2026-10-22 — rang: origin empty and bid 0, the path pending 2 times, 2 stand-ups (the live signature)

## Test: the Fixer's request trigger ignores a watermark it has not seen recorded
**Purpose:** in production the Fixer drains on its own goroutine, so its request
trigger can run before `enqueueWatermarkHunt` records the hunt (R3552). The guard
must hold then too. Found by a past-the-list injection 2026-10-22: a first
version of the fix relied on recording before the write, and moving the record
back after the write turned nothing red, because the event-path test only
delivers after enqueue returns.
**Input:** a watcher with a seated fake hub and an empty pool; dispatch a request
event for a `wm-` path through `dispatchFixerEvent` with nothing recorded.
**Expected:** no record, nothing pending, no directive pushed.
**Refs:** crc-RecallWatcher.md, seq-recall-watcher.md#4
**Code:** bloodhound_watermark_pool_test.go
**Alarm:** 2
**Fire alarm:** disable the `wm-` id guard; the trigger records the path as a CLI
hunt, queues it and pushes a stand-up.
**Inject:** recall_watcher_cli.go:onBloodhoundCLIRequest
**Pulled:** 2026-10-22 — rang: a CLI-shaped record (raw false, no origin) created for the unrecorded path

## Test: relayRawResult routes by origin
**Purpose:** the destination branch is the whole point of the fallback (R3281).
A watermark-origin hunt must be delivered to the emitting session's finding
channel in a doc indistinguishable from one its own secretary would write, and a
CLI-origin hunt must be unaffected by the new field.
**Input:** a request doc carrying a `## Raw findings` body; relayed twice — once
with `cliRequest{origin: "sess-A", bid: 3, clue: …}` and once with a zero
`origin` — with an `ark-bloodhound-result=sess-A` subscriber present.
**Expected:** origin set → `bloodhoundFindingPath("sess-A", 3)` exists, headed
`@ark-bloodhound-result: sess-A` and `## Finding: <clue>`, carrying the raw
findings; no CLI result doc written. Origin empty → the CLI result doc at
`bloodhoundCLIResultPath(id)` tagged `@ark-bloodhound-cli-result: <id>`,
unchanged from before. The CLI branch drops the request doc; the watermark
branch keeps it for the caller (R3736, next tests).
**Refs:** crc-RecallWatcher.md

## Test: relayRawResult with no subscriber writes nothing but still cleans up
**Purpose:** R2808 parity — a consumer that dropped mid-hunt must not leave an
orphaned request doc, and must not get a doc written to a dead channel.
**Input:** a watermark-origin relay with no `ark-bloodhound-result` subscriber.
**Expected:** no finding doc; the request doc is removed.
**Refs:** crc-RecallWatcher.md

## Test: proposesTags is origin-dependent
**Purpose:** pins the R3283 decision table in one place: session-delegated hunts
propose, CLI-delegated ones never do, and a watermark's own `notags` overrides.
Pure predicate — no DB.
**Input:** `cliRequest` values covering nil, CLI origin (empty), watermark
origin, and watermark origin with `notags` set.
**Expected:** true only for a watermark origin without `notags`.
**Refs:** crc-RecallWatcher.md

## Test: a request-doc recommend survives close
**Purpose:** the regression that made proposals unusable on this path (R3283).
`RecommendItem` on a request-doc cookie must accumulate where `closeCLIHunt`
flushes; routed to the session-result stream it fails with `unknown fire …
(curation doc not in flight)` and the proposal is lost. **Verified to fail
without the fix** (branch reverted, test went red), so it is a live sentry
rather than a test that passes for its own reasons.
**Input:** a live request doc; `FindingItem` then `RecommendItem` against its
bare id; `closeCLIHunt`.
**Expected:** the request doc's findings section carries both the finding and
the `## Recommend:` item. Guards against a silent regression, which is the
failure mode this path had before.
**Refs:** crc-RecallAgentBuilder.md

## Test: emitNotServed reports rather than dropping
**Purpose:** the negative case is the defect this item exists to fix (R3282).
Silence is indistinguishable from "still running" or "found nothing", so the
assertion is that a doc *appears* and names the failed condition.
**Input:** a watcher whose session has no secretary, with (a) no orchestrator
seated and (b) a seated orchestrator whose pool is full.
**Expected:** a finding doc at `bloodhoundFindingPath(session, bid)` tagged
`@ark-bloodhound-result: <session>`, whose body contains "Not served", echoes
the clue in its `## Finding:` header, names the distinguishing reason
(orchestrator unavailable vs pool full), and points at
`ark bloodhound search --raw`.
**Refs:** crc-RecallWatcher.md, seq-recall-watcher.md#4

## Test: the reap deadline depends on who is still waiting
**Purpose:** R3041, R3293 — a CLI request's client hit `--timeout` and exited, so
it gets the generous configured TTL; a watermark's emitter is blocked on
`listen`, so it learns sooner. Also pins the two ordering invariants the choice
rests on: the strand deadline must exceed the re-issue threshold (or the sweep
reaps before the stand-up it just pushed could land, turning a slow orchestrator
into an absent one), and a configured TTL shorter than the strand deadline wins
(a watermark must never outlive a CLI request submitted at the same moment).
**Input:** `reapDeadline` over a zero-value `cliRequest` (CLI) and one carrying
`origin`, at a 900s and a 30s configured TTL.
**Expected:** CLI → the configured TTL; watermark → `bloodhoundStrandTTL`, unless
the configured TTL is shorter, in which case that. Constants ordered as above.
**Refs:** crc-RecallWatcher.md

## Test: a reaped watermark reports rather than vanishing
**Purpose:** R3293 — the #84 defect. R3282 covered only the dispatch-time
refusal, so a hunt accepted into the pool and never served still disappeared
quietly; the silence had moved from the gate to the reaper, where it is harder to
spot because the hunt appeared to be accepted. Asserts the reason names the
*strand* and not a dispatch-time condition, since all of those held when the hunt
was accepted and naming one would misdescribe what happened.
**Input:** a watermark-origin `cliRequest` submitted `2 × bloodhoundStrandTTL`
ago, with an orchestrator seated; `sweepRequests`.
**Expected:** the request is reaped, and a `## Finding:` doc appears on
`@ark-bloodhound-result=<S>` carrying the clue, "Not served", "no secretary ever
became available", and the `--raw` fallback — and containing neither
"no orchestrator seated" nor "full with no room to grow".
**Refs:** crc-RecallWatcher.md

## Test: a reaped CLI request reports to nobody
**Purpose:** R3293's other half. The discriminator is who is still waiting, so
the CLI path must stay silent — writing a finding for every abandoned hunt would
leave unread tmp docs behind. Guards against "fix the silence" being
over-applied to the case where silence is correct.
**Input:** a CLI-origin `cliRequest` (empty `origin`) older than the configured
TTL; `sweepRequests`.
**Expected:** reaped, and no finding doc written.
**Refs:** crc-RecallWatcher.md

## Test: both capability gates ignore the session secretary
**Purpose:** R3279, R3294 — the assertion **O133** was opened for and could not
be written until a pubsub harness existed. Pins the two gates together: neither
consults `secretaryPresent`, so each is on exactly while its own result tag is
subscribed, and a session with no secretary of its own still arms ambient
(borrowing the pool). Guards the revert direction specifically — restoring the
conjunct is a one-line change that would look harmless.
**Input:** `newPoolWatcher` (live PubSub — the nil-pubsub short-circuit returns
true in both helpers, so a nil one would make this pass vacuously), no secretary
ever registered, across the four subscription combinations.
**Expected:** `bloodhoundEnabled` tracks the bloodhound-result sub alone;
`ambientEnabled` tracks the recall-result sub alone. Verified red by restoring
the conjunct: the `recall only` and `both` cases fail.
**Refs:** crc-RecallWatcher.md

## Test: every watermark route is logged
**Purpose:** R3623. A lost hunt and a slow one are the same silence to a session
blocked on `listen`; one default-verbosity line per recognized watermark names
where it went.
**Input:** the real `dispatchBloodhound`, with a librarian-backed watcher and a
builder (HOME pointed at a temp dir), over four routes: own secretary (both
subs), pool (seated hub, no secretary), not served (no orchestrator), listener
gone (no bloodhound-result sub at dispatch).
**Expected:** exactly one `recall-watcher: watermark session=… B=7 clue="…"
route=…` line per case, naming that case's route.
**Refs:** crc-RecallWatcher.md
**Code:** bloodhound_watermark_pool_test.go
**Alarm:** 3
**Fire alarm:** drop the route line on the pool branch's success, the shape the
silence had before; the `pool` case fails naming the missing line
**Inject:** recall_watcher.go:dispatchBloodhound
**Pulled:** 2026-10-26 — rang: without the pool line, the `pool` case fails "want exactly one route line containing … route=Luhmann's pool" with an empty log

## Test: a watermark nobody hears is logged, not recognized
**Purpose:** R3624. The likeliest lost hunt is a `listen` never started or
already gone, and the gate used to return before anything looked.
**Input:** `OnAppend` on a qualifying chat path, a real empty PubSub (the nil
short-circuit would read as subscribed), first an assistant line with no
watermark, then one with a watermark.
**Expected:** nothing logged for the first; for the second, one line with the
session, the clue, and "no listener", no `B=`, and no hunt counter allocated.
**Refs:** crc-RecallWatcher.md, seq-recall-watcher.md
**Code:** bloodhound_watermark_pool_test.go
**Alarm:** 4
**Fire alarm:** restore the combined early return ahead of the log call, so a
session with neither sub returns before looking; red reports the watermark not
logged
**Inject:** recall_watcher.go:OnAppend
**Pulled:** 2026-10-26 — rang: the restored combined return fails "unheard watermark not logged with session and clue"

## Test: a close that wrote a finding keeps its task doc
**Purpose:** R3733. The seed lives only in the task doc, so a close that
delivers a finding must leave it for the caller, and a close that delivers
nothing must not leave an orphan.
**Input:** a builder over a live DB with a finding subscriber; hunt 1 opened,
given a `-loc` finding, closed; hunt 2 opened and closed with no finding; hunt 3,
for a session with no subscriber, given a finding and closed.
**Expected:** hunt 1's task doc still exists and is recorded behind its finding
doc; hunt 2's task doc is gone and nothing is recorded for it; hunt 3's task doc
is gone, since a finding nobody receives is never delivered.
**Refs:** crc-RecallAgentBuilder.md, seq-recall-agent.md
**Code:** bloodhound_watermark_pool_test.go
**Alarm:** 5
**Fire alarm:** restore the unconditional removal at close (remove the task doc
whether or not a finding was written); red is "task doc removed although a
finding was delivered".
**Inject:** recall_agent_builder.go:closeBloodhound
@alarm-hash: 9535c69ed89f24ca
**Pulled:** 2026-10-31 — 2026-10-31 — rang again after the ordering fix moved the keep: "task doc removed although a finding was delivered", with every close removing its doc *Earlier —* 2026-10-31 — 2026-10-31 — rang: "task doc removed although a finding was delivered", and keptBehind came back empty, with the keep branch disabled
## Test: a no-subscriber close keeps nothing
**Purpose:** R3733's other branch. A close whose finding has no subscriber writes
no finding doc, so no delivery will ever retire its task doc; keeping it would
leak one per dropped consumer. A past-the-list probe found this branch untested
(2026-10-31). Covered by the hunt-3 case of the test above.
**Input:** as above, hunt 3.
**Expected:** hunt 3's task doc is gone.
**Refs:** crc-RecallAgentBuilder.md
**Code:** bloodhound_watermark_pool_test.go
**Alarm:** 6
**Fire alarm:** remove the task doc only on a silent close, so a no-subscriber
close keeps it; red is "no-subscriber close left its task doc behind".
**Inject:** recall_agent_builder.go:closeBloodhound
@alarm-hash: 9535c69ed89f24ca
**Pulled:** 2026-10-31 — 2026-10-31 — rang again after the ordering fix: "no-subscriber close left its task doc behind", with removal only on a silent close *Earlier —* 2026-10-31 — 2026-10-31 — rang: "no-subscriber close left its task doc behind" with every non-silent close keeping its doc
## Test: listen's finding delivery swaps the kept doc
**Purpose:** R3734, R3735. The kept doc must be the one behind the finding just
read, at most one delivery's worth per session, and the caller must be told it
exists; an ambient recollection must not sweep it away.
**Input:** two hunts closed with findings for one session; `recallListenPrompt`
called with hunt 1's finding event, then hunt 2's, then an ambient-only event.
**Expected:** after the first delivery hunt 1's task doc exists and the prompt
names it with `~/.ark/ark fetch` and the `ark chunks` chase; after the second,
hunt 1's doc is gone, hunt 2's exists and is named; after the ambient delivery,
hunt 2's doc still exists and no pointer line is printed.
**Refs:** crc-RecallAgentBuilder.md, seq-recall-agent.md
**Code:** bloodhound_watermark_pool_test.go
**Alarm:** 7
**Fire alarm:** skip removing the previous delivery's docs in
`recallListenPrompt`; red is "hunt 1's task doc survived the next finding
delivery". A second injection, letting an ambient-only delivery retire too, is
red as "an ambient delivery removed the kept doc".
**Inject:** recall_next.go:recallListenPrompt
@alarm-hash: 7125554362d9c37a
**Pulled:** 2026-10-31 — 2026-10-31 — rang: "hunt 1's task doc survived the next finding delivery" with the retire skipped; the second injection (an ambient-only delivery retiring too) rang "an ambient delivery removed the kept doc"

## Test: a watermark relay keeps its request doc for the caller
**Purpose:** R3736. The pool path's equivalent of the task doc is the request
doc, and it must follow the same rule, while a CLI-origin request is untouched.
**Input:** a watermark-origin relay with a subscriber and a builder; the same
with no subscriber; a CLI-origin relay.
**Expected:** with a subscriber the request doc still exists and is recorded
behind the session's finding doc; with no subscriber, and for the CLI origin,
the request doc is gone.
**Refs:** crc-RecallWatcher.md, seq-bloodhound-cli.md
**Code:** bloodhound_watermark_pool_test.go
**Alarm:** 8
**Fire alarm:** drop the request doc unconditionally at the end of
`relayRawResult`; red is "watermark request doc dropped although a finding was
delivered".
**Inject:** recall_watcher_cli.go:relayRawResult
@alarm-hash: 0b183d3799ffdbf6
**Pulled:** 2026-10-31 — 2026-10-31 — rang again after the relay began reading the last findings heading: "watermark request doc dropped although a finding was delivered", and keptBehind came back empty, with keep forced false *Earlier —* 2026-10-31 — 2026-10-31 — rang again after the ordering fix: "watermark request doc dropped although a finding was delivered", and keptBehind came back empty, with keep forced false *Earlier —* 2026-10-31 — 2026-10-31 — rang: "watermark request doc dropped although a finding was delivered", and keptBehind came back empty, with the keep branch disabled
## Test: the kept doc is recorded before the finding publishes
**Purpose:** R3733, R3736. Writing the finding doc publishes the event `listen`
wakes on, so the kept doc must be recorded before that write, or the delivery
swap runs first and finds nothing behind the finding. Found live 2026-10-31: a
pool-served hunt's finding arrived with no pointer line while its request doc
was kept. The other tests here call `recallListenPrompt` after the close has
returned, so they cannot see order.
**Input:** a builder over a live DB with a finding subscriber; the DB actor
parked by a blocking closure, so the finding write cannot run; then a session
close of a hunt with a finding, and separately a watermark-origin pool relay.
**Expected:** while the actor is parked, the kept doc is already recorded behind
the finding doc's path, for both the close and the relay.
**Refs:** crc-RecallAgentBuilder.md, crc-RecallWatcher.md
**Code:** bloodhound_watermark_pool_test.go
**Alarm:** 9
**Fire alarm:** record the kept doc after the finding write instead of before it,
at each site in turn; red is "close recorded the kept doc only after publishing
the finding" and "relay recorded the kept doc only after publishing the finding".
**Inject:** recall_agent_builder.go:closeBloodhound, recall_watcher_cli.go:relayRawResult
@alarm-hash: 71919f34ccb932b2
**Pulled:** 2026-10-31 — 2026-10-31 — relay half re-pulled after the heading change, rang: "relay recorded the kept doc only after publishing the finding"; the close half rang earlier the same day ("close recorded the kept doc only after publishing the finding") against closeBloodhound, unchanged since *Earlier —* 2026-10-31 — 2026-10-31 — rang at both sites, one injection at a time: "close recorded the kept doc only after publishing the finding" and "relay recorded the kept doc only after publishing the finding", each after its one-second wait with the actor parked
## Test: a watermark close keeps its seed, and the relay still sends only findings
**Purpose:** R3737, R3736. The pool secretary's close rewrites the request doc,
and it cut the seed for every hunt, so a watermark's kept doc held no seed: the
feature delivered nothing on the pool path. Found in the first live test,
2026-10-31. Keeping the seed puts corpus text above the findings, so the relay
must take the findings from the last line-start heading, not the first.
**Input:** a `wm-` request doc whose Recall seed holds a `.jsonl` line and a line
quoting the `## Raw findings` heading; one finding; `closeCLIHunt`, then a
watermark-origin `relayRawResult` with a subscriber.
**Expected:** after the close the doc still has its Recall seed and ends with the
raw findings; the finding doc carries the finding and none of the seed text; the
request doc is kept.
**Refs:** crc-RecallAgentBuilder.md, crc-RecallWatcher.md, seq-bloodhound-cli.md
**Code:** bloodhound_watermark_pool_test.go
**Alarm:** 10
**Fire alarm:** cut the seed for every id, watermark or not; red is "watermark
close cut the seed". A second injection, finding the heading by its first
occurrence again, is red as "relay sent seed text as findings".
**Inject:** recall_agent_builder.go:closeCLIHunt, recall_watcher_cli.go:relayRawResult
@alarm-hash: 8367dad0e7a70eef
**Pulled:** 2026-10-31 — 2026-10-31 — rang on both injections, one at a time: "watermark close cut the seed" with the cut applied to every id, and "relay sent seed text as findings" with the first-occurrence heading search restored


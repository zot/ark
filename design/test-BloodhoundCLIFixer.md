# Test Design: Bloodhound CLI Fixer (S2)
**Requirements:** R3576

**Source:** crc-RecallWatcher.md

Covers the watcher-as-Fixer pool state machine and the S1↔S2 bridge. The pool
bookkeeping is exercised against a bare `RecallWatcher` with a **fake
`luhmannHub`** and `db == nil`, so no DB/pubsub/socket is needed — the scenarios
are chosen so `enhanceRequestDoc` (the only DB-touching path) is never reached
(a hunt routes only when a pending path *and* a free secretary coincide, which
each test avoids). R3017, R3018, R3020, R3023, R3024, R3033, R3038, R3039,
R3041, R3042. The seed clue-split helpers (`clueOf`, `seedInputs`, R3043–R3045)
are pure functions tested directly, no DB.

## Test: clueOf strips metadata wherever it sits, keeps the clue
**Purpose:** `clueOf` returns the searchable clue — every `scope`/`depth`/`want`/
`curate`/`filter-files`/`exclude-files` line stripped, before the clue or after it,
plus leading blank lines — while free-form prose with no metadata is returned whole
(R3044, R3576).
**Input:** a metadata-first payload `scope: all\ndepth: lookup\nwant: passages\n\n<clue
body>`; a `--raw` variant carrying a `curate: false` line; a free-form prose payload
with no metadata; an old-style `clue: x\nscope: all` payload; and a watermark-shaped
payload whose clue is followed by a `depth:`/`want:` paragraph.
**Expected:** the first two return only the clue body (no scope/depth/want/curate); the
free-form payload returns unchanged; the old-style payload returns `clue: x` (its
`scope:` line is stripped, `clue:` is not a metadata key); the watermark-shaped payload
returns the clue alone, with no `depth:`/`want:` text and no trailing blank lines.
**Alarm:** 1
**Fire alarm:** restore the leading-only scan (stop stripping at the first content
line); the watermark-shaped and old-style cases fail.
**Inject:** recall_watcher_cli.go:clueOf
**Pulled:** 2026-10-24 — rang (both cases in TestClueOf, and TestSeedInputs seeded the
`depth:` paragraph as a second input)

## Test: seedInputs splits per paragraph and scales K
**Purpose:** `seedInputs` splits the clue into paragraphs (one `ConnectionsInput` each)
and scales the seed budget `min(bloodhoundSeedK + 5·(paras−1), cap)`; a single-paragraph
clue is one input at the base K (R3043, R3045). Metadata never appears as an input (R3044).
**Input:** a one-paragraph clue; a three-paragraph clue; a metadata-first payload whose
clue is two paragraphs; a one-paragraph clue followed by a `depth:`/`want:` paragraph.
**Expected:** input counts 1, 3, 2, 1; K = base, base+10, base+5 (capped), base; no input
equals or contains a `scope:`/`depth:`/`want:` line (R3576: the emptied paragraph is not
seeded).

## Test: pool config defaults and overrides
**Purpose:** `EffectivePoolMax` / `EffectiveCooldownSeconds` /
`EffectiveRequestTTLSeconds` return 3 / 600 / 900 with no config and the
configured value when set (R3017, R3018, R3041).
**Input:** a `LuhmannConfig` with no `class` entry, then one with
`class.bloodhound.pool_max` / `cooldown_seconds` / `request_ttl_seconds` set.
**Expected:** defaults 3 / 600 / 900; overrides honored.
**Refs:** crc-Config.md

## Test: EnqueueLuhmann is non-blocking when full
**Purpose:** the nextQueue producer returns false instead of blocking when the
queue is full, so the Fixer can leave a hunt pending (R3011, R3024).
**Input:** a `Server` with a capacity-1 `nextQueue`; enqueue twice.
**Expected:** first returns true, second returns false.
**Refs:** crc-LuhmannCLI.md

## Test: request gated without a Luhmann owner
**Purpose:** with no orchestrator, a request is not routed and no work is queued
(R3020).
**Input:** fake hub with `owner == ""`; `onBloodhoundCLIRequest(path)`.
**Expected:** no queued work; pending stays empty.
**Refs:** crc-RecallWatcher.md, seq-bloodhound-cli.md#1.2.1

## Test: request with room stands a secretary up
**Purpose:** a request with a live owner but no free secretary and room in the
pool enqueues the hunt and pushes a stand-up directive (R3023).
**Input:** fake hub with `owner == "S"`, empty pool; `onBloodhoundCLIRequest`.
**Expected:** pending holds the path; one `stand-up` directive queued for the
`bloodhound` class.
**Refs:** crc-RecallWatcher.md, seq-bloodhound-cli.md#1.2.3

## Test: return frees the secretary and routes to curation
**Purpose:** on a return, the secretary is freed into cooldown *before* curation
and the request-doc path is pushed to Luhmann as a curation task (R3024, R3025).
**Input:** a busy secretary with `inflight[path]=nonce`, empty pending;
`onBloodhoundCLIReturn(path)`.
**Expected:** the secretary is not busy; one `curation` task with the path is
queued; `inflight` no longer holds the path.
**Refs:** crc-RecallWatcher.md, seq-bloodhound-cli.md#1.4

## Test: reserve-nonce --luhmann registers a pool secretary
**Purpose:** `RegisterPoolSecretary(nonce)` adds a free roster entry, idempotently
(R3033).
**Input:** `RegisterPoolSecretary(42)` twice on an empty pool.
**Expected:** one entry keyed by 42, not busy.
**Refs:** crc-RecallWatcher.md

## Test: prune retires only idle-past-cooldown secretaries
**Purpose:** `prune` (autoscale down, R3019) stops a not-busy secretary idle past
`cooldown_seconds`, but not a within-cooldown or a busy one; it pushes one stop
directive naming the nonce and drops it from the roster.
**Input:** three secretaries — one idle 700s (default cooldown 600s), one idle 0s,
one busy 700s; `prune()`.
**Expected:** the first is removed and a `stop`/`bloodhound`/nonce-1 directive is
queued; the other two remain.
**Refs:** crc-RecallWatcher.md, seq-bloodhound-cli.md

## Test: PoolBusy snapshot
**Purpose:** `PoolBusy` (the CLI's fail-fast-without-`--wait` gate, R3022) is true
only when no secretary is free *and* the pool is at pool_max.
**Input:** empty pool; then 3 busy (pool_max default 3); then free one.
**Expected:** not busy → busy → not busy.
**Refs:** crc-RecallWatcher.md

## Test: request doc head tag carries a colon (DB integration)
**Purpose:** guard the colon regression — `BloodhoundCLIOpen` must write
`@ark-bloodhound-cli: <id>`, since a colon-less tag is never extracted/published
and the watcher never wakes (R3021, R3028). Also that the result-tag subscription
lands before the doc.
**Input:** `setupConnections` DB; `BloodhoundCLIOpen(payload)`.
**Expected:** the doc's first line starts `@ark-bloodhound-cli: `; a subscriber to
`ark-bloodhound-cli-result=<id>` exists.
**Refs:** crc-RecallAgentBuilder.md, seq-bloodhound-cli.md#1.1

## Test: enhance re-tags in place (DB integration)
**Purpose:** guard the add-vs-update regression — the enhance must `UpdateTmpFile`
the existing request doc, not `AddTmpFile` it (which fails "file already indexed");
the baton flips the head tag to `@ark-secretary-work=<composite>` (R3031, R3032).
**Input:** `setupConnections` DB; `BloodhoundCLIOpen` then `enhanceRequestDoc(path, "L-9")`.
**Expected:** no error; the doc's first line is `@ark-secretary-work: L-9`.
**Refs:** crc-RecallWatcher.md, seq-bloodhound-cli.md#1.2.3

## Test: prune no-ops without a live Luhmann
**Purpose:** with no orchestrator to receive a stop, `prune` retires nothing and
queues nothing (R3019).
**Input:** fake hub with `owner == ""`, one idle-past-cooldown secretary; `prune()`.
**Expected:** the secretary remains; no work queued.
**Refs:** crc-RecallWatcher.md

## Test: CLI-hunt finding routes by namespace (DB integration)
**Purpose:** the pool secretary's `finding`/`close` cookie is the bare request
id (no `<session>-b<B>` kind-marker); `FindingItem` accepts it only when a live
`tmp://BLOODHOUND-CLI/<id>` request doc matches, else rejects (R3025).
**Input:** `setupConnections` DB; `BloodhoundCLIOpen` → the id; `FindingItem(id, …)`;
then `FindingItem("999", …)` with no matching doc.
**Expected:** the first succeeds; the second returns "not a bloodhound cookie".
**Refs:** crc-RecallAgentBuilder.md, seq-bloodhound-cli.md#1.3.2

## Test: CLI-hunt close re-tags the request doc (DB integration)
**Purpose:** `closeCLIHunt` appends the raw findings to the request doc and flips
its head tag to `@ark-bloodhound-cli-return: <id>` (WITH COLON — the S3 regression
guard) in one write; it writes no finding- doc and drops the secretary-facing seed
+ crank handle (R3025, R3031).
**Input:** `setupConnections` DB; `BloodhoundCLIOpen` → `enhanceRequestDoc` (so the
doc holds a `## Recall seed` + crank handle); one `FindingItem`; `CloseResult(id)`.
**Expected:** the doc's first line is `@ark-bloodhound-cli-return: <id>`; the body
contains `## Raw findings` and the finding loc; it no longer contains
`You are the bloodhound` (the crank handle) or `## Recall seed`.
**Refs:** crc-RecallAgentBuilder.md, seq-bloodhound-cli.md#1.3.2

## Test: bloodhound add stencil accumulates and the terminal flips the tag (DB integration)
**Purpose:** `BloodhoundCLIAdd` appends one JSON line per call to the result
accumulator; `BloodhoundCLIAddDone` writes `tmp://BLOODHOUND-CLI-RESULT/<id>`
tagged `@ark-bloodhound-cli-result: <id>` (WITH COLON), removes the request doc,
and drops the accumulator (R3027, R3028).
**Input:** `setupConnections` DB; two `BloodhoundCLIAdd(id, loc, note, chunk)`; then
`BloodhoundCLIAddDone(id)`.
**Expected:** the result doc's first line is `@ark-bloodhound-cli-result: <id>`; its
body is two JSONL lines each parsing to `{path,range,note}`; the request doc is gone.
**Refs:** crc-RecallAgentBuilder.md, seq-bloodhound-cli.md#1.5.2, #1.5.3

## Test: CLI result path strips the head tag end-to-end (DB integration)
**Purpose:** `BloodhoundCLIResult` returns pure JSONL — the
`@ark-bloodhound-cli-result` head tag is doc metadata, not output (R3029) — driven
through the real subscribe→publish path.
**Input:** `setupConnections` DB; `BloodhoundCLIOpen` (subscribes) → `BloodhoundCLIAdd`
→ `BloodhoundCLIAddDone`; then `BloodhoundCLIResult(ctx, id, timeout)`.
**Expected:** ok is true; the returned text is the JSONL with no leading `@`-tag line;
each line parses as a finding.
**Refs:** crc-RecallAgentBuilder.md, seq-bloodhound-cli.md#1.6

## Test: deregister a pool secretary on exit
**Purpose:** a terminal `exit-record` for the bloodhound class drops the secretary
from the roster (and any inflight entry), the symmetric counterpart to
`RegisterPoolSecretary`; a wrong class or a non-terminal kind is a no-op, and the
call is idempotent (R3034).
**Input:** a fake-hub `RecallWatcher` with two roster secretaries (one with an
inflight entry); `DeregisterPoolSecretary` with wrong class, then `spawn` kind,
then `exit`, then a repeat + a `crash` for the other.
**Expected:** wrong-class / spawn are no-ops; the `exit` removes the secretary and
its inflight entry, leaving the other; the `crash` removes the second; repeats
don't panic.
**Refs:** crc-RecallWatcher.md

## Test: empty hunt yields an empty result (DB integration)
**Purpose:** a `--done` with no prior `add` writes an empty-body result doc, so the
CLI prints no lines and exits 0 (R3029).
**Input:** `setupConnections` DB; `BloodhoundCLIOpen` → `BloodhoundCLIAddDone(id)` with
no adds; then `BloodhoundCLIResult`.
**Expected:** ok is true; the returned JSONL body is empty (no lines).
**Refs:** crc-RecallAgentBuilder.md, seq-bloodhound-cli.md#1.6.1

## Test: raw return skips curation
**Purpose:** a return whose recorded intent is `raw` frees the secretary but pushes
**no** curation task to Luhmann — the branch decides who curates, not occupancy
(R3039). db==nil, so `relayRawResult` no-ops and only the skip is asserted.
**Input:** fake-hub `RecallWatcher`, db==nil; a busy secretary `inflight[path]=nonce`;
`requests[path] = {raw: true}`; `onBloodhoundCLIReturn(path)`.
**Expected:** the secretary is freed (not busy, idleSince set); **no** `curation`
work is queued; `inflight` and `requests` no longer hold the path.
**Refs:** crc-RecallWatcher.md, seq-bloodhound-cli.md#1.4.3

## Test: request intent recorded from the payload (DB integration)
**Purpose:** `onBloodhoundCLIRequest` reads the request doc once and sets
`requests[path].raw` iff the payload carries `curate: false` (R3038); the submit
time is stamped for the reap clock.
**Input:** `setupConnections` DB, fake-hub owner "S", empty pool (room, so it queues
a stand-up and does not route); `BloodhoundCLIOpen` with a `curate: false` payload,
then `onBloodhoundCLIRequest(path)`; separately, a payload without the marker.
**Expected:** `requests[path].raw` is true for the first, false for the second; both
have a non-zero `submitted`.
**Refs:** crc-RecallWatcher.md, seq-bloodhound-cli.md#1.2

## Test: raw relay writes the result doc from raw findings (DB integration)
**Purpose:** for a raw request, `onBloodhoundCLIReturn` → `relayRawResult` writes
`tmp://BLOODHOUND-CLI-RESULT/<id>` from the request doc's `## Raw findings`, tags it
`@ark-bloodhound-cli-result: <id>` (WITH COLON), drops the request doc, and queues no
curation (R3039, R3040).
**Input:** `setupConnections` DB; `BloodhoundCLIOpen` → `enhanceRequestDoc` → one
`FindingItem` → `CloseResult(id)` (so the request doc holds `## Raw findings`);
`requests[path] = {raw: true}`; `onBloodhoundCLIReturn(path)`.
**Expected:** the result doc's first line is `@ark-bloodhound-cli-result: <id>`; its
body contains the finding loc from `## Raw findings`; the request doc is gone; no
`curation` work queued. Driven through `BloodhoundCLIResult`, the returned text is
the raw findings with the head tag stripped.
**Refs:** crc-RecallWatcher.md, seq-bloodhound-cli.md#1.4.3

## Test: reap drops a request past its TTL
**Purpose:** the sweep reaps a `requests` entry older than `request_ttl_seconds`,
dropping it from `requests` and `pending` (R3041); a fresh request is untouched.
**Input:** fake-hub `RecallWatcher`, db==nil; `requests[stale] = {submitted: now-1000s}`
with `pending=[stale]`, and `requests[fresh] = {submitted: now}` with `pending+=[fresh]`;
`sweepRequests()`.
**Expected:** `stale` is gone from `requests` and `pending`; `fresh` remains in both.
**Refs:** crc-RecallWatcher.md, seq-bloodhound-cli.md#2.1.2

## Test: re-issue re-pushes a stand-up for a stranded request
**Purpose:** the sweep re-pushes one `stand up another` for a request pending past the
re-issue threshold while the pool has room (R3042); it does not when the pool is full,
nor for a request under the threshold.
**Input:** fake-hub owner "S". (a) `requests[path]={submitted: now-100s}`, `pending=[path]`,
empty pool; `sweepRequests()`. (b) same but pool at `pool_max` (3 busy). (c) a request
`submitted: now` under the threshold, empty pool.
**Expected:** (a) exactly one `stand-up`/`bloodhound` directive queued; (b) none (no
room); (c) none (under threshold).
**Refs:** crc-RecallWatcher.md, seq-bloodhound-cli.md#2.1.3

## Test: prep returns the hunt doc and writes nothing (DB integration)
**Purpose:** `--prep` stops after enhance: the doc carries the search task, the scope directive and the Recall seed, but no routing tag and no crank handle, and nothing is stored (R4051-R4053).
**Input:** a real DB and librarian (`setupConnections`); `PrepHunt` on a payload with a clue and one `filter-files:` glob.
**Expected:** the doc starts with `## Search task`, holds the clue, the `-with -files` scope directive and `## Recall seed`; it holds no `@ark-secretary-work` and none of the crank handle; `db.TmpFiles()` is unchanged.
**Refs:** crc-RecallWatcher.md, crc-RecallAgentBuilder.md, seq-bloodhound-cli.md#3.2.1, seq-bloodhound-cli.md#3.2.2
**Code:** bloodhound_cli_test.go
**Alarm:** 2
**Fire alarm:** two injections, run separately. (a) make `buildPrepDoc` append `searchCrankHandle` as `buildSearchTask` does; red is the leak assertion naming the crank-handle text. (b) make `PrepHunt` drop the scope (build the request without its globs); red is the missing `-with -files` scope directive.
**Inject:** recall_agent_builder.go:buildPrepDoc, recall_watcher_cli.go:PrepHunt
@alarm-hash: e68c2410568d8d73
**Pulled:** 2026-12-01 — 2026-12-01 — rang, both injections: (a) leak assertion named "You are the bloodhound" and "recall close"; (b) "prep doc missing -with -files". Restores byte-identical.

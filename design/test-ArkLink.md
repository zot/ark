# Test Design: ArkLink
**Source:** crc-ArkLink.md

The pure rules, run with `node --test` (`make -C ark-search test`). The element's wiring was checked once in a headless browser on 2026-11-13 (bundle injected into a blank page, `fetch` and `window.open` stubbed): four links resolved in one POST with the repeated ref sent once; the live ones got `href`, a tab stop and the link role; the missing ones were struck through with their reasons as titles; a `target="_blank"` click opened a tab, a Ctrl-click posted `/file/open` with the path, a click on a missing link did nothing; the preview showed after the hover delay, hid on leave, and never showed for a missing link.

## Test: one render goes in one request, a repeated ref sent once
**Purpose:** R3942 — every link a render produces must share one POST, the reason for batching at all (Bill: not one request per link). Invisible when violated: the links still resolve, just with a request each.
**Input:** three refs queued before the scheduled flush runs, one of them twice.
**Expected:** one flush scheduled, one post of the two distinct refs, and all three callers answered.
**Refs:** crc-ArkLink.md
**Code:** ark-search/src/link-batch.test.ts
**Alarm:** 1
**Fire alarm:** make every ref start its own batch (drop the `if (!pending)` guard); red is more than one flush scheduled.
**Inject:** ark-search/src/link-batch.ts:createLinkBatcher
@alarm-hash: b9f5d441495b1c4d
**Pulled:** 2026-12-01 — re-pulled to fingerprint under minispec #145: with the `if (!pending)` guard forced true, test 1 red, `expected: 1 actual: 3` flushes (tests 3-5 also fail, since they all batch); restored clean *Earlier —* 2026-11-13 — rang: test 1, `expected: 1, actual: 3` flushes scheduled, once each ref started its own batch.

## Test: refs queued after a flush start the next batch
**Purpose:** R3942 — a link connected after a flush must not be lost or wait forever.
**Input:** one ref, its flush, then a second ref and its flush.
**Expected:** two posts, one ref each.
**Refs:** crc-ArkLink.md
**Code:** ark-search/src/link-batch.test.ts

## Test: a failed request fails every ref in its batch
**Purpose:** R3942 — each element must hear an answer even when the request fails, or it never leaves its unresolved state.
**Input:** a post that rejects with `HTTP 500`, two refs.
**Expected:** both answers empty, with the error.
**Refs:** crc-ArkLink.md
**Code:** ark-search/src/link-batch.test.ts

## Test: missing means refused or not indexed
**Purpose:** R3946.
**Input:** an indexed answer, an unindexed one, a refused one.
**Expected:** missing for the last two, with the refusal's text or `not indexed by ark` as the reason.
**Refs:** crc-ArkLink.md
**Code:** ark-search/src/link-batch.test.ts

## Test: the preview is the file from the top, controls hidden
**Purpose:** R3945 — the fragment maps to no chunk yet, so it is dropped rather than half-honoured.
**Input:** a `/content` URL with and without a `#L10-20` fragment.
**Expected:** both become the URL with `?toggle=false` and no fragment.
**Refs:** crc-ArkLink.md
**Code:** ark-search/src/link-batch.test.ts

# Test Design: config-change announcement
**Source:** crc-DB.md

Every config a server installs is announced on `tmp://ark/config.md` (R3700),
posted to the actor rather than written inline (R3701), and only where pub/sub
is wired (R3702). The rig is `setupTmpDB` (real DB actor, microfts2, PubSub)
with zero-value holders for the scanner, searcher, indexer and matcher, which
`installConfig` points at the new config.

## Test: each install announces a new count
**Purpose:** R3700, R3701: two MutateConfig calls made on the actor, as the server makes them, each fire one `@config-changed` event, 1 then 2, and the document holds only the latest line
**Input:** subscribe to `config-changed` filtered on `tmp://ark/config.md`; MutateConfig twice inside SyncVoid; flush the actor
**Expected:** events `1` then `2`; TmpContent is exactly `@config-changed: 2` and a newline
**Refs:** crc-DB.md, R3700, R3701
**Code:** config_announce_test.go
**Alarm:** 1
**Fire alarm:** installConfig stops posting announceConfig (the pre-#185 behavior)
**Inject:** db.go:DB.installConfig
@alarm-hash: c08364067e069985
**Pulled:** 2026-11-11 — re-pulled after installConfig gained the watch-loop offer (#228), delegated in a worktree at fbd9374: the announceConfig post removed, "want announcements [1 2], got []" and the off-actor test "want [1], got []"; restored clean *Earlier —* 2026-10-29 (local) — rang: `want announcements [1 2], got []`, and the off-actor test the same

## Test: each install announces a new count, injection 2
**Purpose:** a further injection against the test above, which it shares
**Refs:** crc-DB.md, R3700, R3701
**Code:** config_announce_test.go
**Alarm:** 2
**Fire alarm:** announceConfig appends instead of replacing, so the document accumulates every count
**Inject:** db.go:DB.announceConfig
**Pulled:** 2026-10-29 (local) — rang: `document = "@config-changed: 1\n@config-changed: 2\n"`

## Test: each install announces a new count, injection 3
**Purpose:** a further injection against the test above, which it shares
**Refs:** crc-DB.md, R3700, R3701
**Code:** config_announce_test.go
**Alarm:** 3
**Fire alarm:** announceConfig stops advancing the count, so a replace with the same value publishes nothing (PublishTmpDiff fires only on change)
**Inject:** db.go:DB.announceConfig
**Pulled:** 2026-10-29 (local) — rang: `want announcements [1 2], got [0]`

## Test: an install made off the actor is announced too
**Purpose:** R3701: ReloadConfig installs from off the actor; the posted announcement still lands
**Input:** call installConfig directly from the test goroutine, then flush the actor
**Expected:** one event, value `1`
**Refs:** crc-DB.md, R3701
**Code:** config_announce_test.go

## Test: no pub/sub, no announcement
**Purpose:** R3702: a CLI process with no server installs without announcing
**Input:** the same rig without SetPubSub; MutateConfig inside SyncVoid; flush
**Expected:** `tmp://ark/config.md` does not exist
**Refs:** crc-DB.md, R3702
**Code:** config_announce_test.go
**Alarm:** 4
**Fire alarm:** installConfig posts the announcement whether or not pub/sub is wired
**Inject:** db.go:DB.installConfig
@alarm-hash: c08364067e069985
**Pulled:** 2026-11-11 — re-pulled after installConfig gained the watch-loop offer (#228), delegated in a worktree at fbd9374: the post made unconditional, "tmp://ark/config.md written with no pub/sub"; restored clean *Earlier —* 2026-10-29 (local) — rang: `tmp://ark/config.md written with no pub/sub`

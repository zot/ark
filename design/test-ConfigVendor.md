# Test Design: The config vendor
**Source:** crc-ConfigVendor.md, crc-DB.md, crc-Server.md
**Refs:** specs/db-concurrency.md

Covers R4039 to R4041, R4043 and R4044. Most of what the vendor guarantees is
invisible when it fails: a stale holder still answers a valid Config, a vend
per file costs 1.6 µs and changes no output, and a vendor that could call back
deadlocks only on the day someone adds the callback. So each test names an
observable: the vendor's own source, a vend counter, a timeout, a held actor.

## Test: the vendor is a leaf
**Purpose:** R4040. Nothing in `config_vendor.go` calls an actor
synchronously, and its only post is to its own `v.svc`.
**Input:** the parsed source of `config_vendor.go`.
**Expected:** no call named `Sync`, `SyncVoid`, `svcSync`, `svcSyncVoid`,
`svc` or `Do`, and no `post` on anything but `v.svc`.
**Refs:** crc-ConfigVendor.md
**Code:** config_vendor_test.go
**Alarm:** 1
**Fire alarm:** in `publish`, replace the hand-written post and wait with
`svcSyncVoid(v.svc, …)`. The test names the call and its position.
**Inject:** config_vendor.go:publish
@alarm-hash: 28020a9998bc2982
**Pulled:** 2026-11-24 — 2026-11-24 — rang. publish through svcSyncVoid: "config_vendor.go:64:6: svcSyncVoid called in the config vendor". Restore cmp-identical.

## Test: an install is what every vend answers
**Purpose:** R4039, R4041. A `MutateConfig` run on the DB actor publishes
synchronously without deadlock; an off-actor vend then answers the new Config,
as do the live scanner, searcher and indexer; a `withFTS` view bound before the
install keeps its snapshot.
**Input:** a real opened DB (`newAddTestDB`); a view bound first; a source
appended through `MutateConfig` inside `SyncVoid`.
**Expected:** the mutate returns within 5 s; `db.Config()` has one more source;
the three live holders answer the same pointer; the view answers the old one.
**Refs:** crc-ConfigVendor.md, crc-DB.md
**Code:** config_vendor_test.go
**Alarm:** 2
**Fire alarm:** in `installConfig`, skip the publish when the DB has a vendor
(keep only the no-vendor branch). The off-actor vend answers the old Config.
**Inject:** db.go:installConfig
@alarm-hash: bc2b8626a2a842db
**Pulled:** 2026-11-24 — 2026-11-24 — rang. installConfig skipping the publish: "an off-actor vend after the install answered the old Config (1 sources, want 2)". Restore cmp-identical.

## Test: after close the vendor answers without blocking
**Purpose:** R4043. A late reader on a shutdown path gets the final Config.
**Input:** a vendor given one publish, then closed; three buffers' worth of
gets; a publish; a second close.
**Expected:** every get answers the last published Config, the publish
changes nothing, and nothing blocks past 5 s.
**Refs:** crc-ConfigVendor.md
**Code:** config_vendor_test.go
**Alarm:** 3
**Fire alarm:** drop the `closed` check at the top of `get`, so a get after
close posts to the stopped actor. Once the buffer fills, a get blocks and the
test reports "get after close did not return".
**Inject:** config_vendor.go:configVendor.get
@alarm-hash: e5f3295af18d914a
**Pulled:** 2026-11-24 — 2026-11-24 — rang. get without its closed check: "get after close did not return within 5s". Restore cmp-identical. *Earlier —* 2026-11-24 — 2026-11-24 — rang. get without its closed check: "get after close did not return within 5s". Restore cmp-identical.

## Test: a scan batch vends once
**Purpose:** R4041. A batch of per-file scans reads its dispatcher's snapshot.
**Input:** a real opened DB; an `AddScan` of 5 new files, then one of 25,
counting the vendor's answered gets around each.
**Expected:** the 25-file add vends fewer than 20 more times than the 5-file
add (measured: 2 and 2).
**Refs:** crc-DB.md, crc-Indexer.md
**Code:** config_vendor_test.go
**Alarm:** 4
**Fire alarm:** in `startFileScanOpts`, ignore `opts.cfg` and always vend
(`snap := db.cfg.snapshot()`). Each file then vends once, and the 25-file add
vends about 20 more times than the 5-file one.
**Inject:** db.go:startFileScanOpts
@alarm-hash: c51f7625003e292b
**Pulled:** 2026-11-24 — 2026-11-24 — rang. startFileScanOpts always vending: 5 files 7 vends, 25 files 27 (2 and 2 when correct). A past-the-list probe, finishFileScan binding with withFTS (a vend per store), rang the same test identically. Restore cmp-identical.

## Test: the watchdog prune waits for the DB actor
**Purpose:** R4044. The prune's read and rewrite of a watchdog document is one
DB-actor turn.
**Input:** an orphan-schedules watchdog doc with a `@meeting` line and an
`@other` line; a Config whose schedule tags include `meeting`; the DB actor
held while `pruneWatchdogOnActor` is started.
**Expected:** after 300 ms with the actor held the doc is unchanged; after
release the prune returns and only the `@other` line remains.
**Refs:** crc-Server.md
**Code:** config_vendor_test.go
**Alarm:** 5
**Fire alarm:** call `srv.pubsub.PruneWatchdog(cfg)` directly instead of
inside `SyncVoid`. The doc is rewritten while the actor is held.
**Inject:** watcher.go:pruneWatchdogOnActor
@alarm-hash: c334405f0fc1e1d4
**Pulled:** 2026-11-24 — 2026-11-24 — rang. PruneWatchdog called directly: "the watchdog doc was rewritten while the DB actor was held". Restore cmp-identical.

## Test: a withFTS bind vends once
**Purpose:** R4041. A DB view and its Searcher view share one snapshot.
**Input:** a real opened DB; one `db.withFTS(db.fts.Copy())`, counting the
vendor's answered gets around it.
**Expected:** exactly one vend, and the view's Searcher answers the view's
Config.
**Refs:** crc-DB.md, crc-Searcher.md
**Code:** config_vendor_test.go
**Alarm:** 6
**Fire alarm:** in `DB.withFTS`, bind the Searcher with `db.search.withFTS(fts)`
instead of `withFTSConfig(fts, cp.cfg)`: two vends. Found as a past-the-list
probe that nothing caught before this test.
**Inject:** db.go:withFTS
@alarm-hash: 690303c29c45ac50
**Pulled:** 2026-11-24 — 2026-11-24 — rang. DB.withFTS binding its Searcher with withFTS: "one withFTS bind vended 2 times, want 1". Before this test the same injection left the whole suite green. Restore cmp-identical.

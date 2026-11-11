# Test Design: the watch loop's own Config
**Source:** crc-Server.md, crc-DB.md

The watch loop classifies file events off the actor, so it keeps a `Config` of
its own. Each install on the actor offers the new one through a one-slot
handoff, and taking it clears the negative cache. R3865 (the reloads run on the
actor) has no test of its own here: it moves a call onto the actor, and what
would catch it going back is the race detector, not an assertion.

## Test: the handoff keeps the newest
**Purpose:** a second offer before the watch loop reads replaces the first and does not block
**Input:** a cap-1 channel; offer two Configs in a row; also offer to a nil sink
**Expected:** one receive yields the second Config and the channel is then empty; the nil offer is a no-op
**Refs:** crc-DB.md, seq-file-change.md
**Code:** watch_config_test.go
**Alarm:** 1
**Fire alarm:** make offerConfig a non-blocking send that keeps whatever is already waiting (`select { case sink <- cfg: default: }`). Red: "handoff kept an older Config"
**Inject:** db.go:offerConfig
@alarm-hash: 7b2ad3d05bb88275
**Pulled:** 2026-11-11 — rang: "handoff kept an older Config" with the keep-oldest send

## Test: an install offers the installed Config
**Purpose:** installConfig reaches a subscribed watch loop
**Input:** a real DB; set configSink on the actor; MutateConfig with a no-op change on the actor
**Expected:** the sink receives the very Config now in db.config
**Refs:** crc-DB.md, seq-file-change.md
**Code:** watch_config_test.go
**Alarm:** 2
**Fire alarm:** delete the offerConfig call from installConfig. Red: "an install offered nothing to the watch loop" after the timeout
**Inject:** db.go:DB.installConfig
@alarm-hash: c08364067e069985
**Pulled:** 2026-11-11 — rang: "an install offered nothing to the watch loop" after the 5s timeout with the offer commented out

## Test: classification reads the loop's copy
**Purpose:** the watch loop never asks the DB's Config
**Input:** a Server whose DB holds a Config with sources a and b while the watch loop's copy has only a; a markdown file under b
**Expected:** the file is ignored and lands in the negative cache
**Refs:** crc-Server.md, seq-file-change.md
**Code:** watch_config_test.go
**Alarm:** 3
**Fire alarm:** classifyEvent asks `srv.db.IsIndexable` instead of the loop's copy. Red: "it read the DB's Config"
**Inject:** watcher.go:Server.classifyEvent
@alarm-hash: fd01ccfeb9725b58
**Pulled:** 2026-11-11 — rang: "classifyEvent under the loop's old copy = 0, want eventIgnore: it read the DB's Config"

## Test: a new copy clears the negative cache
**Purpose:** the negative cache cannot outlive the Config it was built under
**Input:** the previous test's Server after the file was cached; takeConfig with the Config that has source b
**Expected:** the copy is replaced and the same file now classifies as index
**Refs:** crc-Server.md, seq-file-change.md
**Code:** watch_config_test.go
**Alarm:** 4
**Fire alarm:** takeConfig replaces the copy but keeps the negative cache. Red: "the negative cache outlived its Config"
**Inject:** watcher.go:Server.takeConfig
@alarm-hash: d00d944ae264726f
**Pulled:** 2026-11-11 — rang: "after takeConfig, classifyEvent = 2, want eventIndex: the negative cache outlived its Config"

## Test: watching starts subscribed
**Purpose:** startWatching hands the actor the watch loop's handoff and takes the first copy in the same turn
**Input:** a real DB; startWatching on a Server over it
**Expected:** on the actor, configSink is the server's configHandoff and db.config is the server's watchConfig
**Refs:** crc-Server.md, seq-file-change.md
**Code:** watch_config_test.go
**Alarm:** 5
**Fire alarm:** drop the `db.configSink = srv.configHandoff` assignment in startWatching. Red: "the watch loop is not subscribed to installs". Before this test existed the whole suite stayed green under that injection (2026-11-11)
**Inject:** watcher.go:Server.startWatching
@alarm-hash: 42d90b78961bb17d
**Pulled:** 2026-11-11 — rang: "the watch loop is not subscribed to installs" with the configSink assignment dropped; before the test the whole suite stayed green under the same injection

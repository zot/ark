# Test Design: File removal
**Source:** crc-Indexer.md

A removal deletes everything ark keeps for a file inside microfts2's write
transaction, one file or a batch. Records outside microfts2's (tag
definitions, page contents) are the ones that used to be committed apart.

## Test: removing a file takes its tag definitions and page contents with it
**Purpose:** RemoveFile deletes the file's D records and PC records inside its transaction (R3801)
**Input:** two indexed files, each with a tag definition and a page-content blob written through the store; RemoveFile on the first
**Expected:** the first file's D and PC records are gone; the second file's remain
**Refs:** crc-Indexer.md, crc-Store.md, R3801
**Code:** file_removal_test.go
**Alarm:** 1
**Fire alarm:** drop the tag-definition delete from removeCallback (the old trailing RemoveTagDefs being gone too); red is the first file's tag definition still listed
**Inject:** indexer.go:Indexer.removeCallback
@alarm-hash: 6c09950b251b0d4d
**Pulled:** 2026-11-04 — rang: removed file kept its tag definition (tag def true). Probe past the list, page delete dropped: red in both tests (page true)

## Test: a batch removes every file's records and skips an unindexed path
**Purpose:** Indexer.RemoveFiles removes each file's D and PC records and its chunks in one batch, skips a path not indexed, and leaves a file outside the batch alone (R3802)
**Input:** three indexed files with a tag definition and a page blob each; RemoveFiles on the first two plus a path never indexed
**Expected:** no error; the two files are unsearchable and their D and PC records gone; the third file's records and chunk remain
**Refs:** crc-Indexer.md, crc-Store.md, R3802
**Code:** file_removal_test.go
**Alarm:** 2
**Fire alarm:** delete tag definitions for only the first removed fileid (the set built from fileIDs[:1]); red is the second file's tag definition still listed
**Inject:** indexer.go:Indexer.RemoveFiles
@alarm-hash: 60e4f6db72c7d728
**Pulled:** 2026-11-04 — rang: the second removed file kept its tag definition (tag def true)

## Test: vanished files are batched by source, and an emptied source is held
**Purpose:** vanishedBatches holds a directory source all of whose indexed files are missing, batches the missing files of other sources and of no source, and bounds each batch (R3803, R3804)
**Input:** a config with sources `/s/held` and `/s/live`; statuses: two missing under held, one fresh and three missing under live, one missing under no source; batch size 2
**Expected:** held is returned as held and none of its files appears; the four other missing paths appear in batches of at most 2
**Refs:** crc-DB.md, R3803, R3804
**Code:** file_removal_test.go
**Alarm:** 3
**Fire alarm:** drop the held check (treat every source as live); red is held's files appearing in the batches
**Inject:** db.go:vanishedBatches
@alarm-hash: 7ae36d1ad5269882
**Pulled:** 2026-11-04 — rang: held came back empty and the held source's files were batched for removal. Probe past the list, batch bound removed: red, "batch of 4, want at most 2"

## Test: refresh removes a vanished file and holds an emptied source
**Purpose:** Refresh removes a file deleted from disk, and keeps the files of a source whose files are all gone (R3803, R3804)
**Input:** the recall fixture's source with two indexed files; delete one, Refresh; then delete the other, Refresh
**Expected:** after the first Refresh the deleted file is no longer indexed and the other is; after the second, the remaining file is still indexed (held)
**Refs:** crc-DB.md, R3803, R3804
**Code:** file_removal_test.go
**Alarm:** 4
**Fire alarm:** skip the removal in Refresh (compute the batches, remove nothing); red is the first deleted file still indexed
**Inject:** db.go:DB.Refresh
@alarm-hash: 4cc67a5378ff8518
**Pulled:** 2026-11-04 — rang: the deleted file was still indexed after Refresh

## Test: files --status marks a vanished file M from the walk
**Purpose:** StaleAndMissing reports a file gone from disk as missing, with no stored record (R3805)
**Input:** two indexed files; delete one; StaleAndMissing
**Expected:** the deleted file's path is in missing, the other in neither list
**Refs:** crc-DB.md, R3805
**Code:** file_removal_test.go
**Alarm:** 5
**Fire alarm:** return no missing paths from the walk; red is the deleted file absent from them
**Inject:** db.go:DB.StaleAndMissing
@alarm-hash: 0a077a8678453d08
**Pulled:** 2026-11-04 — rang: missing came back empty for the deleted file

## Test: the server's reconcile removes a vanished file through the write actor
**Purpose:** refreshFrom, the apply turn every startup and periodic reconcile takes (RefreshAsync until #286), removes a file deleted from disk by enqueueing the batch on the write actor (R3803)
**Input:** two indexed files under one source; delete one; refreshFrom on the actor (reconcileRefresh); poll until the write lands (5 s deadline)
**Expected:** the deleted file is no longer indexed; the other still is
**Refs:** crc-DB.md, seq-reconcile.md#2.3.3, R3803
**Code:** file_removal_test.go
**Alarm:** 6
**Fire alarm:** compute the batches in refreshFrom but enqueue nothing; red is the deleted file still indexed at the deadline
**Inject:** db.go:DB.refreshFrom
@alarm-hash: 8666aa2e8e765096
**Pulled:** 2026-11-30 — rang at the new site, refreshFrom (#286 removed RefreshAsync): with the removeVanished loop enqueueing nothing, `deleted file still indexed after the async refresh` at the 5 s deadline; restored clean *Earlier —* 2026-11-04 — rang: the deleted file was still indexed at the 5 s deadline

# Test Design: Compact
**Source:** crc-DB.md

## Test: the savings check decides from the estimate
**Purpose:** compaction runs only when the freelist's free bytes reach 5% of the file, and the estimate is reported as a share of the file size (R3818).
**Input:** compactDecision with (free, size) pairs: 0 of 100, 4 of 100, 5 of 100, 50 of 100, and a zero size.
**Expected:** run is false, false, true, true, false; the share is free/size, and 0 for a zero size.
**Refs:** crc-DB.md
**Code:** compact_test.go
**Alarm:** 1
**Fire alarm:** make the threshold comparison strict (`>` instead of `>=`) and the 5-of-100 case goes red, reporting run=false where true was expected.
**Inject:** compact.go:compactDecision
@alarm-hash: afc28c0f6fc8ab1b
**Pulled:** 2026-11-04 — rang — threshold made strict (`>`): TestCompactDecision red, `compactDecision(5, 100) = (0.05, false), want (0.05, true)`; restored clean *Earlier —* 2026-11-02 — rang — threshold made strict (`>`): TestCompactDecision red, `compactDecision(15, 100) = (0.15, false), want (0.15, true)`; restored clean

## Test: a database with little free space is not copied
**Purpose:** compaction is skipped on a database whose freelist is small, which is the common case R3818 exists for.
**Input:** a fresh bbolt index under a temp dir, filled with a few hundred keys and nothing deleted; then CompactDB.
**Expected:** CompactDB returns nil, the log carries the skip line naming the share and the 5% threshold and no `compacting ark` line, the live file keeps its modification time, and no compaction directory is left behind.
**Refs:** crc-DB.md
**Code:** compact_test.go
**Alarm:** 2
**Fire alarm:** make CompactDB ignore the decision and always compact; the log then carries a `compacting ark` line and the test goes red on it.
**Inject:** compact.go:CompactDB
@alarm-hash: 624ded71ca6e202a
**Pulled:** 2026-11-05 — rang — decision ignored (always compact), after the fill check was added: TestCompactSkipsWhenLittleFree red, "copy ran on a database with little free space"; restored clean *Earlier —* 2026-11-05 — rang — decision ignored (always compact), after the purge step was added at the top of CompactDB: TestCompactSkipsWhenLittleFree red, "copy ran on a database with little free space" and "no skip line naming the threshold"; restored clean *Earlier —* 2026-11-04 — rang — decision ignored (always compact): TestCompactSkipsWhenLittleFree red, "copy ran on a database with little free space" and "no skip line naming the threshold"; restored clean *Earlier —* 2026-11-02 — rang — decision ignored (always copy): TestCompactSkipsWhenLittleFree red, "copy ran on a database with little free space" and "no skip line naming the threshold"; restored clean

## Test: a database with much free space is compacted and shrinks
**Purpose:** when deletions leave the freelist large, CompactDB packs and truncates the file to a smaller one holding the same data (R3820-R3823).
**Input:** a bbolt index under a temp dir with many large values, most of them then deleted; then CompactDB.
**Expected:** CompactDB returns nil, the live file is smaller than before, every key and value is identical by per-bucket SHA-256 before and after, `tx.Check()` reports nothing, the log carries the packing and result lines, and no compaction directory (the copy's) was made.
**Refs:** crc-DB.md
**Code:** compact_test.go
**Alarm:** 3
**Fire alarm:** skip the truncation (leave the file at its old length after the commit); the file-size assertion goes red with the original size unchanged.
**Inject:** compact.go:packTruncate
@alarm-hash: 782de1c056e2a046
**Pulled:** 2026-11-04 — rang — truncation skipped in packTruncate: TestCompactShrinksWhenMuchFree red, "file did not shrink: 8388608 → 8388608"; restored clean *Earlier —* 2026-11-02 — rang — rename made unconditional-skip (`if true`): TestCompactShrinksWhenMuchFree red, "file did not shrink: 8388608 → 8388608"; restored clean

## Test: the estimate reads a freelist that a read-only open really loaded
**Purpose:** guards the two bbolt traps found while writing the check: a read-only open skips the freelist unless `PreLoadFreelist` is set, and `Stats().FreeAlloc` is only filled in by a write commit. Either makes the estimate read zero, so the copy would never run.
**Input:** the many-deletions database of the shrink test; then CompactDB.
**Expected:** as the shrink test: a result line with the estimate, and a smaller file.
**Refs:** crc-DB.md
**Code:** compact_test.go
**Alarm:** 4
**Fire alarm:** compute the free bytes from `Stats().FreeAlloc`, or drop `PreLoadFreelist` from the read-only open; the estimate reads 0%, compaction is skipped, and the shrink test goes red with no result line and the original size unchanged.
**Inject:** compact.go:freeBytes
@alarm-hash: e583afc76b8c24cd
**Pulled:** 2026-11-04 — rang — free bytes from `Stats().FreeAlloc`: TestCompactShrinksWhenMuchFree red, "no result line with the estimate" and "did not pack and truncate"; restored clean *Earlier —* 2026-11-02 — rang twice — free bytes from `Stats().FreeAlloc`, and separately `PreLoadFreelist` dropped: TestCompactShrinksWhenMuchFree red both times, "no result line with the estimate" and "file did not shrink: 8388608 → 8388608"; restored clean

## Test: the guard falls back to the copy
**Purpose:** when packTruncateSupported refuses, CompactDB makes the full copy instead and says why (R3837)
**Input:** the many-deletions database; packTruncateSupported forced false through its test seam; CompactDB
**Expected:** the file shrinks, every key and value is identical by hash, the log names the fallback and carries no packing line
**Refs:** crc-DB.md, R3837
**Code:** compact_test.go
**Alarm:** 5
**Fire alarm:** ignore the guard (always pack); red is the packing line in the log and no fallback line
**Inject:** compact.go:CompactDB
@alarm-hash: 624ded71ca6e202a
**Pulled:** 2026-11-05 — rang — guard ignored (always pack), after the copy moved to denseCopy: TestCompactFallsBackToCopy red, "no fallback line" and "packed despite the guard"; restored clean *Earlier —* 2026-11-05 — rang — guard ignored (always pack): TestCompactFallsBackToCopy red, "no fallback line" and "packed despite the guard"; restored clean *Earlier —* 2026-11-04 — rang — guard ignored (always pack): TestCompactFallsBackToCopy red, "no fallback line" and "packed despite the guard"; restored clean

## Test: the truncated file survives losing its newest meta
**Purpose:** truncation comes after the commit that rewrites the other meta slot, so if the newest meta is unreadable (a torn write) bbolt's fallback slot still describes the short file (R3821, R3822). bbolt opens with the newest valid meta, so the order matters only when that one is lost; the test loses it on purpose
**Input:** the many-deletions database; packTruncateStop set to end the run right after the truncation; then corrupt the checksum of the meta with the larger txid; reopen with bbolt
**Expected:** bbolt opens the file through the other slot, `tx.Check()` is clean, and every key and value is identical by hash
**Refs:** crc-DB.md, R3821, R3822
**Code:** compact_test.go
No alarm of its own: swapping truncation before the commit did not turn it red (pulled 2026-11-04), because on this small fixture the older meta's tree lies below the cut anyway. It checks that bbolt falls back to the other slot and the data survives; the order is guarded by the next test.

## Test: the commit comes before the truncation
**Purpose:** packTruncate's crash-relevant steps run in the order meta edit, commit, truncate, mark clean (R3822). A wrong order is invisible on a small file, so the order is checked directly through the packTruncateStep hook
**Input:** the many-deletions database; packTruncateStep recording each step; CompactDB
**Expected:** the steps are exactly "meta commit truncate clean"
**Refs:** crc-DB.md, R3822
**Code:** compact_test.go
**Alarm:** 6
**Fire alarm:** truncate before the commit (swap the two steps); red is the steps reading "meta truncate commit clean"
**Inject:** compact.go:packTruncate
@alarm-hash: 782de1c056e2a046
**Pulled:** 2026-11-04 — rang — truncation moved before the commit: TestPackTruncateOrder red, steps "meta truncate commit clean", want "meta commit truncate clean"; restored clean. The same injection left TestCompactSurvivesLosingNewestMeta green, which is why this test exists

## Test: packing passes stop when they stop paying
**Purpose:** morePasses continues while a pass lowered the highest live page by at least 1% of the pages and fewer than 3 passes ran (R3820)
**Input:** morePasses with (passes run, highest before, highest after, total pages): a first pass that moved the page up; a second that lowered it by 14%; one lowering it by 0.5%; any case after 3 passes
**Expected:** true after a first pass whatever it did (one pass can move the page up), true after a 14% drop, false after a 0.5% drop, false after 3 passes
**Refs:** crc-DB.md, R3820
**Code:** compact_test.go
**Alarm:** 7
**Fire alarm:** drop the cap of 3; red is the after-3-passes case answering true
**Inject:** compact.go:morePasses
@alarm-hash: a1c4277030167ec6
**Pulled:** 2026-11-04 — rang — cap of 3 dropped: TestMorePasses red, `morePasses(3, 1000, 500, 1000) = true, want false`; restored clean

## Test: compaction purges dead postings first
**Purpose:** startup compaction calls microfts2's Purge before the estimate, and does so even when the savings check then skips compaction (R3834)
**Input:** the little-free-space fixture (a microfts2 index with 5,000 small keys); through microfts2, add a one-line file and remove it, leaving one dead chunk; CompactDB
**Expected:** the log carries the purge line naming 1 dead chunk and the skip line; afterwards microfts2's dead set is empty
**Refs:** crc-DB.md, R3834
**Code:** compact_test.go
**Alarm:** 8
**Fire alarm:** purge only once compaction runs (move purgeDeadPostings from the top of CompactDB to after the savings check's skip return); red is no purge line and dead chunks left, since this fixture skips
**Inject:** compact.go:CompactDB
@alarm-hash: 624ded71ca6e202a
**Pulled:** 2026-11-05 — rang — purge moved after the savings check's skip return, after the fill check was added: TestCompactPurgesDeadPostings red, no purge line and the dead set still {Dead:1}; restored clean *Earlier —* 2026-11-05 — rang (second attempt; the first injection kept the purge on the skip path and stayed green) — purge moved after the savings check's skip return: TestCompactPurgesDeadPostings red, no purge line and the dead set still {Dead:1}; restored clean

## Test: sparse pages are copied, not packed
**Purpose:** values shrunk in place leave a bucket's pages nearly empty with no free pages to show for it; compaction reads the fill, copies at 90% instead of packing, and keeps every key and value (R3835, R3836)
**Input:** 5,000 keys of 600-byte values at 90% fill, then every value rewritten to one byte in place (the format-6 conversion's pattern); CompactDB
**Expected:** before, lowFillBucket names "fts"; the log carries the "copying at 90% fill" line and no packing line; the file shrinks; every key and value is unchanged; after, no bucket is under the threshold and the lowest fill is at least 80%
**Refs:** crc-DB.md, R3835, R3836
**Code:** compact_test.go
**Alarm:** 9
**Fire alarm:** copy with bbolt.Compact's own fill (FillPercent left at bbolt's default in denseCopy, so the copy refills pages only half); red is the lowest fill after the copy under 80%
**Inject:** compact.go:denseCopier.bucket
@alarm-hash: b00e49001a20742c
**Pulled:** 2026-11-05 — rang — no FillPercent on the top destination bucket in denseCopier.bucket: TestCompactCopiesWhenPagesAreSparse red, lowest fill after the copy 0.50, want near 90%; restored clean. Probing past the list, ignoring the fill check in CompactDB turned the same test red (no copy line, packed instead, fill 0.03), so the check is guarded too

## Test: the fill check trusts only a current record
**Purpose:** the fill check takes compact_fill's fills while the transaction that wrote it is the file's latest, and walks the pages once anything has been written since (R3839)
**Input:** 5,000 keys at 90% fill; a compact_fill record claiming fts at 10%, stamped with its own transaction's id; lowFillBucket; then one more write to the file; lowFillBucket again
**Expected:** first, "fts" at 0.10 from the record; after the write, no bucket under the threshold (the walked fills)
**Refs:** crc-DB.md, R3839
**Code:** compact_test.go
**Alarm:** 10
**Fire alarm:** trust the record whatever its transaction id (drop the txid comparison in lowFillBucket); red is the stale record's fts 0.10 still returned
**Inject:** compact.go:lowFillBucket
@alarm-hash: e483782de275a857
**Pulled:** 2026-11-05 — 2026-11-05 — rang — re-pulled after #221 moved lowFillBucket: the TxID check dropped, TestFillCheckTrustsOnlyACurrentRecord red, `stale record: got "fts" 0.10 <nil>, want the walked fills`; restored clean *Earlier —* 2026-11-05 — rang — txid comparison dropped in lowFillBucket: TestFillCheckTrustsOnlyACurrentRecord red, the stale record's fts 0.10 still returned; restored clean

## Test: closing the DB writes the fill record
**Purpose:** DB.Close records each counted bucket's fill with the id of the transaction that wrote it (R3838)
**Input:** a fresh index; Open; Close; read compact_fill
**Expected:** the record exists, its txid is the file's latest transaction, and a fresh index records no fills (its buckets are under 256 leaf pages)
**Refs:** crc-DB.md, R3838
**Code:** compact_test.go
**Alarm:** 11
**Fire alarm:** drop the writeFillRecord call from DB.close; red is no compact_fill record after Close
**Inject:** db.go:DB.close
@alarm-hash: 69c0286f1adb6022
**Pulled:** 2026-11-11 — re-pulled after close gained the drain (#229), delegated in a worktree at fbd9374: writeFillRecord removed from close, "no compact_fill record after Close"; restored clean *Earlier —* 2026-11-05 — rang — writeFillRecord call dropped from DB.close: TestCloseWritesFillRecord red, no compact_fill record after Close; restored clean

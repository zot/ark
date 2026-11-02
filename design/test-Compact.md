# Test Design: Compact
**Source:** crc-DB.md

## Test: the savings check decides from the estimate
**Purpose:** the copy runs only when the freelist's free bytes reach 15% of the file, and the estimate is reported as a share of the file size.
**Input:** compactDecision with (free, size) pairs: 0 of 100, 14 of 100, 15 of 100, 50 of 100, and a zero size.
**Expected:** run is false, false, true, true, false; the share is free/size, and 0 for a zero size.
**Refs:** crc-DB.md
**Code:** compact_test.go
**Alarm:** 1
**Fire alarm:** make the threshold comparison strict (`>` instead of `>=`) and the 15-of-100 case goes red, reporting run=false where true was expected.
**Inject:** compact.go:compactDecision
@alarm-hash: afc28c0f6fc8ab1b
**Pulled:** 2026-11-02 — rang — threshold made strict (`>`): TestCompactDecision red, `compactDecision(15, 100) = (0.15, false), want (0.15, true)`; restored clean

## Test: a database with little free space is not copied
**Purpose:** the expensive copy is skipped on a database whose freelist is small, which is the common case R3745 exists for.
**Input:** a fresh bbolt index under a temp dir, filled with a few hundred keys and nothing deleted; then CompactDB.
**Expected:** CompactDB returns nil, the log carries the skip line naming the share and the 15% threshold and no `compacting ark` line, the live file keeps its modification time, and no compaction directory is left behind.
**Refs:** crc-DB.md
**Code:** compact_test.go
**Alarm:** 2
**Fire alarm:** make CompactDB ignore the decision and always copy; the log then carries a `compacting ark` line and the test goes red on it.
**Inject:** compact.go:CompactDB
@alarm-hash: 16ce87cc5f329059
**Pulled:** 2026-11-02 — rang — decision ignored (always copy): TestCompactSkipsWhenLittleFree red, "copy ran on a database with little free space" and "no skip line naming the threshold"; restored clean

## Test: a database with much free space is compacted and shrinks
**Purpose:** when deletions leave the freelist large, CompactDB copies and replaces the file with a smaller one holding the same data.
**Input:** a bbolt index under a temp dir with many large values, most of them then deleted; then CompactDB.
**Expected:** CompactDB returns nil, the live file is smaller than before, and every surviving key reads back with its value.
**Refs:** crc-DB.md
**Code:** compact_test.go
**Alarm:** 3
**Fire alarm:** make the rename condition never true (keep the copy only when it is larger); the file-size assertion goes red with the original size unchanged.
**Inject:** compact.go:CompactDB
@alarm-hash: 16ce87cc5f329059
**Pulled:** 2026-11-02 — rang — rename made unconditional-skip (`if true`): TestCompactShrinksWhenMuchFree red, "file did not shrink: 8388608 → 8388608"; restored clean

## Test: the estimate reads a freelist that a read-only open really loaded
**Purpose:** guards the two bbolt traps found while writing the check: a read-only open skips the freelist unless `PreLoadFreelist` is set, and `Stats().FreeAlloc` is only filled in by a write commit. Either makes the estimate read zero, so the copy would never run.
**Input:** the many-deletions database of the shrink test; then CompactDB.
**Expected:** as the shrink test: a result line with the estimate, and a smaller file.
**Refs:** crc-DB.md
**Code:** compact_test.go
**Alarm:** 4
**Fire alarm:** compute the free bytes from `Stats().FreeAlloc`, or drop `PreLoadFreelist` from the read-only open; the estimate reads 0%, the copy is skipped, and the shrink test goes red with no result line and the original size unchanged.
**Inject:** compact.go:CompactDB
@alarm-hash: 16ce87cc5f329059
**Pulled:** 2026-11-02 — rang twice — free bytes from `Stats().FreeAlloc`, and separately `PreLoadFreelist` dropped: TestCompactShrinksWhenMuchFree red both times, "no result line with the estimate" and "file did not shrink: 8388608 → 8388608"; restored clean

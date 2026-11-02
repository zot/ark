# Test Design: UnresolvedBatch
**Source:** crc-Store.md

Every bbolt write commit advances the transaction id by one, so these tests
count write transactions directly instead of trusting the shape of the code.

## Test: a batch of unresolved records is one transaction
**Purpose:** SyncUnresolved writes a whole batch in one write transaction, the property whose absence held the DB actor for 24 to 34 seconds per reconcile.
**Input:** three new unresolved records synced into an empty store.
**Expected:** 3 written, the transaction id advanced by exactly 1.
**Refs:** crc-Store.md
**Code:** unresolved_batch_test.go
**Alarm:** 1
**Fire alarm:** write each changed record in its own `s.bolt.Update`, the shape AddUnresolvedRecord gave the reconcile loop; the id advances by 3 and the test goes red with "wrote 3 in 3 transactions, want 3 in 1".
**Inject:** store.go:SyncUnresolved
@alarm-hash: cd3b659dde9e710a
**Pulled:** 2026-11-02 — rang — each changed record written in its own s.bolt.Update: "first sync wrote 3 in 3 transactions, want 3 in 1"; restored clean

## Test: an unchanged batch writes nothing
**Purpose:** the normal restart, where every unresolved file is reported again and none has changed, opens no write transaction at all.
**Input:** the same three records synced a second time.
**Expected:** 0 written, the transaction id unchanged.
**Refs:** crc-Store.md
**Code:** unresolved_batch_test.go
**Alarm:** 2
**Fire alarm:** drop the skip for records whose reason, dir and symlink match the stored one; all three are rewritten and the test goes red with "unchanged sync wrote 3 in 1 transactions, want 0 in 0".
**Inject:** store.go:SyncUnresolved
@alarm-hash: cd3b659dde9e710a
**Pulled:** 2026-11-02 — rang — the unchanged-record skip removed: "unchanged sync wrote 3 in 1 transactions, want 0 in 0"; restored clean

## Test: a changed record keeps its first-seen time
**Purpose:** a rewritten record keeps the FirstSeen it was first stored with; the old per-record write reset it to the current time on every reconcile, so the field recorded last-seen.
**Input:** one record's reason changed and the batch synced again.
**Expected:** 1 written; every record's FirstSeen equals its original; the changed record has the new reason.
**Refs:** crc-Store.md
**Code:** unresolved_batch_test.go
**Alarm:** 3
**Fire alarm:** stop carrying the stored FirstSeen onto a changed record; its FirstSeen becomes the current time and the test goes red naming the path and both times.
**Inject:** store.go:SyncUnresolved
@alarm-hash: cd3b659dde9e710a
**Pulled:** 2026-11-02 — rang — stored FirstSeen not carried onto a changed record: "/src/b.bin: FirstSeen 1793631771215513856, want the original 1793631771215430424"; restored clean

## Test: dead records are deleted in one transaction
**Purpose:** CleanUnresolved deletes every dead record in one write transaction, and opens none when nothing is dead.
**Input:** one record for a file that exists and three for files that do not; CleanUnresolved twice.
**Expected:** the first call advances the transaction id by exactly 1 and leaves only the live record; the second advances it by 0.
**Refs:** crc-Store.md
**Code:** unresolved_batch_test.go
**Alarm:** 4
**Fire alarm:** delete each dead record through RemoveUnresolved, one transaction each, as before; the id advances by 3 and the test goes red with "used 3 write transactions, want 1".
**Inject:** store.go:CleanUnresolved
@alarm-hash: 97756c4b4262d857
**Pulled:** 2026-11-02 — rang — each dead record deleted in its own transaction: "CleanUnresolved used 3 write transactions, want 1"; restored clean

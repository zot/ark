# Test Design: Store
**Source:** crc-Store.md

## Test: add and list unresolved
**Purpose:** Unresolved file records round-trip
**Input:** AddUnresolved(path="/foo/mystery.dat", dir="/foo")
**Expected:** ListUnresolved returns record with path, firstSeen, dir
**Refs:** crc-Store.md, R105

## Test: clean unresolved removes gone files
**Purpose:** CleanUnresolved removes entries for files no longer on disk
**Input:** AddUnresolved for a file, delete the file, CleanUnresolved
**Expected:** ListUnresolved returns empty
**Refs:** crc-Store.md, R106

## Test: clean unresolved keeps existing files
**Purpose:** CleanUnresolved preserves entries for files still on disk
**Input:** AddUnresolved for an existing file, CleanUnresolved
**Expected:** ListUnresolved still contains the entry
**Refs:** crc-Store.md, R106

## Test: resolve by pattern
**Purpose:** ResolveByPattern removes matching unresolved records
**Input:** unresolved records for x.dat, y.dat, z.md; resolve "*.dat"
**Expected:** x.dat and y.dat removed, z.md remains
**Refs:** crc-Store.md, R87

## Test: settings round-trip
**Purpose:** per-field IGet/IPut preserve ark settings (replaces the
monolithic GetSettings/PutSettings blob)
**Input:** IPut dotfiles=true and a default_exclude I record
**Expected:** IGet returns matching values per field
**Refs:** crc-Store.md, R1571

## Test: AllTagsForFile unions and dedups across chunks
**Purpose:** AllTagsForFile collapses the per-chunk multiset to one
file-wide set — a (tag,value) in two chunks appears once, distinct
per-chunk pairs all appear, and ext-routed pairs surface
**Input:** fileID 1 owns chunks 100 and 101; inline `shared=s` on both,
`c100-only=a` on 100, `c101-only=b` on 101; an ext-routed `ext-tag=e`
onto 101
**Expected:** four pairs, each exactly once (shared deduped)
**Refs:** crc-Store.md, R3083

## Test: AllTagsForFile with no chunk resolver
**Purpose:** the Store-only path (SetChunkResolver never called) returns
nil rather than panicking
**Input:** a bare testStore, AllTagsForFile(1)
**Expected:** nil result, no error
**Refs:** crc-Store.md, R3083

## Test: a tag's records never reach a longer tag
**Purpose:** `D`, `ED` and `HC` keys separate the tagname from the id with `\x00`, so one tag's records are found by an exact prefix and a tagname that is another's prefix cannot collide with it, even when the id's one-byte varint is an ASCII letter (R3841)
**Input:** tag defs for tag `a` in fileid 98 (`b`) and tag `ab` in fileid 1; ED records and HC entries for the same pairs; read each back per tag, and parse every D key
**Expected:** tag `a` yields only fileid 98 and tag `ab` only fileid 1, for D, ED and HC alike; every D key parses to its own (tag, fileid)
**Refs:** crc-Store.md, R3841
**Code:** store_test.go
**Alarm:** 1
**Fire alarm:** drop the `\x00` from tagDefKey; red is the two D keys becoming identical (`Dab` + 1 byte) so one def overwrites the other, or tag `a` reading back `ab`'s record
**Inject:** store.go:tagDefKey
@alarm-hash: 19b5540fc7f22f5f
**Pulled:** 2026-11-05 — 2026-11-05 — rang — NUL dropped from tagDefKey: TestTagIDKeysNeverReachALongerTag red, `ListTagDefs("a") = [], want one def in file 98` (the reader finds no NUL, so the def goes unread; not the key collision the prose predicted); restored clean

## Test: ark id keys sort by id
**Purpose:** every chunkid and fileid in an ark key is an ordered varint, so a prefix walk visits ids in numeric order and each key parses back to its ids (R3840, R3842)
**Input:** EC records for chunkids 1-300 and EF, N and PC records for fileids 1-300, written in shuffled order; walk each prefix
**Expected:** each walk's decoded ids come out strictly increasing; PC's page part reads back unchanged
**Refs:** crc-Store.md, R3840, R3842
**Code:** store_test.go
**Alarm:** 2
**Fire alarm:** make chunkEmbedKey append the chunkid as LEB128 again; red is the EC walk out of order at chunkid 128
**Inject:** store.go:chunkEmbedKey
@alarm-hash: 9740a403f43bd21b
**Pulled:** 2026-11-05 — 2026-11-05 — rang — chunkEmbedKey appending LEB128: TestArkIDKeysSortByID red, `EC key 45438001 has 1 bytes after its id`; restored clean

## Test: ark writes fill appended pages to 90%
**Purpose:** every write to the `ark` bucket sets FillPercent 0.9, so leaves split by right-edge appends stay about 90% full (R3844)
**Input:** 3,000 EC records with ascending chunkids, one write transaction each, in a fresh store
**Expected:** the `ark` bucket's leaf fill is at least 0.8
**Refs:** crc-Store.md, R3844
**Code:** store_test.go
**Alarm:** 3
**Fire alarm:** remove the FillPercent assignment in arkBucket; red is a leaf fill near 0.5
**Inject:** store.go:arkBucket
@alarm-hash: c3b1da97efab3480
**Pulled:** 2026-11-05 — 2026-11-05 — rang — FillPercent assignment removed from arkBucket: TestArkWritesFillAppendedPages red, `ark leaf fill 0.48 over 186 pages, want >= 0.8`; restored clean

## Test: replacing a tag's correlations leaves a longer tag's alone
**Purpose:** `ReplaceHotCorrelations` deletes one tag's HC entries through the tag + `\x00` prefix, so a longer tag that begins the same way keeps its entries (R3841). Found by injecting past the alarm list: a prefix without the NUL left the suite green
**Input:** HC entries for tag `a` (chunk 98) and tag `ab` (chunk 1); ReplaceHotCorrelations("a", one entry)
**Expected:** tag `ab` still has its one entry
**Refs:** crc-Store.md, R3841
**Code:** store_test.go
**Alarm:** 4
**Fire alarm:** scan `HC` + tag without the NUL in ReplaceHotCorrelations; red is tag `ab` left with no entries
**Inject:** store.go:Store.ReplaceHotCorrelations
@alarm-hash: 9d83f909ff62e399
**Pulled:** 2026-11-05 — 2026-11-05 — rang — ReplaceHotCorrelations scanning HC + tag without the NUL: TestTagIDKeysNeverReachALongerTag red, tag ab left with no entries; restored clean. Before this case the same injection left the whole suite green

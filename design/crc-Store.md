# Store
**Requirements:** R6, R15, R103, R105, R106, R119, R121-126, R367, R503-505, R511, R866-868, R871-873, R883-889, R911-913, R927, R928, R932-936, R1099-1103, R1108-1110, R1142-1144, R1275, R1280-1295, R1309-1314, R1467, R1468, R1532-1538, R1543-1549, R1570-1572, R1599, R1602, R1603, R1605, R1606, R1618-1620, R1720-1725, R1833, R1835-1845, R1873-1889, R1902, R1946, R1947, R1952, R1956, R1958, R1959, R1962, R1963, R1970-1975, R1988-1991, R2010, R2019, R2094, R2095, R2097, R2100, R2114, R2120, R2151-2157, R2159-2161, R2174-2193, R2226, R2227, R2229, R2231, R2344-2351, R2479, R2481, R2648-2653, R2659, R2663-2666, R2669, R2673-2675, R2678-2682, R2765, R2766, R2874-2879, R2881-2887, R2975, R2979, R2980, R2983, R3058-3060, R3065-3067, R3069-3073, R3083, R3214, R3221, R3223, R3252-3254, R3263, R3266, R3276, R3355-3358, R3589, R3660, R3749-3757, R3761-3763, R3801, R3802, R3807, R3840-3844, R3857, R3859, R3885, R3887, R4026

Ark's own `ark` bucket inside microfts2's bbolt database. Manages missing
files, unresolved files, ark-level settings, and tag tracking.

## Knows
- bolt: *bbolt.DB — microfts2's shared bbolt handle (R2975)
- the `ark` bucket is obtained per txn via `arkBucket(txn)` — there is no
  persistent DBI handle (R2975); in a writable txn it sets the handle's
  FillPercent to 0.9 before returning it, so pages split by right-edge
  appends stay 90% full (R3844);
- key ids: every chunkid and fileid in a key is written with
  `microfts2.AppendKeyID` and read with `microfts2.KeyID` (the
  order-preserving varint, so new ids append at the tree's right edge);
  tvids, page numbers and every id in a value stay LEB128 (R3840). Keys
  that put a tagname before an id (`D`, `ED`, `HC`) take a `\x00` between
  them; readers split at the first `\x00` and a per-tag scan seeks
  prefix + tag + `\x00` (R3841); `scanPrefix` walks a prefix range delete-safe
  (collect-then-delete) so mutation callers stay correct under bbolt (R2980)

## Does
- deleteTagDefsInTxn(txn, fileIDs set): one walk of the D and ED prefixes deleting every record whose trailing fileid is in the set; UpdateTagDefs and RemoveTagDefs use it with one member, a batch removal with all of its files. removePageContentsInTxn(txn, fileID): the PC prefix delete inside a caller's transaction. (R3801, R3802)
- N records (WriteFileEncoding, ReadFileEncoding, DeleteFileEncoding, DeleteFileEncodingInTxn): `N` + fileid (ordered varint, R3842) → JSON {encoding, writable}, absent for UTF-8; DeleteFileEncoding reads first so a UTF-8 file costs no write (R3660).
- Open(db *bbolt.DB): store the handle and create the `ark` bucket if absent (R2975)
- AddUnresolved(path, dir): store unresolved file record (U prefix). Thin
  wrapper on AddUnresolvedRecord, kept for callers with nothing else to say
- AddUnresolvedRecord(rec): store a candidate with everything it carries — the
  reason it was not indexed (R3356) and, for a symlink-reason record, the link
  that proposed it (R3357). The two-argument form dropped both on the floor,
  which is why a proposal could neither explain itself nor be withdrawn: keyed
  on the *target*, with no proposing link it offers the user a directory they
  may not recognise and nothing can later tell whether the proposal is live.
  Stamps FirstSeen so callers never have to
- RemoveUnresolved(path): remove unresolved record
- RemoveUnresolvedPaths(paths): remove the records of every path that has one, in
  one write transaction, opening none when no path has a record (R4026)
- ListUnresolved(): all unresolved file records
- SyncUnresolved(recs) (written int, err): one write transaction for a batch of
  candidates; reads each stored record, writes only those absent or whose
  reason, dir or symlink differs, keeps an existing FirstSeen, and opens no
  write transaction when nothing differs (R3762)
- CleanUnresolved(): drop candidates that are no longer live, per
  unresolvedIsLive, deleting them all in one write transaction (R3763)
- unresolvedIsLive(rec) (R3357, R3355): for most records the obvious test —
  the path is gone, so the candidate is gone. A **symlink**-reason record
  needs the opposite question asked, and asking the obvious one is a bug
  rather than an approximation (O197): such a record is keyed on the target,
  a real directory outside every source, which is the one thing that has
  emphatically **not** disappeared. What disappears is the *proposal*. So
  liveness is the proposer's: the link must still exist and still resolve to
  the target it proposed. Tested on the target instead, a withdrawn proposal
  survives every scan, indistinguishable from a live one — which is exactly
  what it did. A record written before the field was persisted has no
  proposer to judge and falls back to the path test rather than being dropped
- ResolveByPattern(patterns): remove unresolved records matching patterns
- iGet(name): read a single I record string value. Returns "" if not found. (R1537, R1538)
- iPut(name, value): write a single I record string value. (R1537, R1538)
- iDel(name): delete a single I record. (R1537)
- iGetCounter(name): read a uint64 counter I record. Returns 0 if not found. (R1538)
- iSetCounter(name, value): write a uint64 counter I record. (R1538)
- WriteConfig(cfg *Config): write all Config fields to per-name I records.
  Scalars as strings, compounds as JSON. (R1532, R1534, R1535, R1539)
  The sources record is allSources(), so a disabled source survives
  `ark config recover` (R3807).
  `search_exclude` and `system_exclude` are written as their **effective**
  lists (the accessors), so a change of default is seen as a config change
  (R3589).
- ReadConfig(): read all known I record names, reconstruct a Config struct.
  Returns nil if no I records exist (fresh DB). (R1532, R1540)
- WriteERecord(name string, payload any): write E + name → JSON payload. (R1543)
- ReadERecords(): scan E prefix, return map[name]json.RawMessage. (R1544)
- DeleteERecord(name string): remove one E record. (R1545)
- ClearERecords(): delete all E prefix records. (R1542, R1545)
- UpdateTags(fileid, tags): replace all F records for fileid, recompute T totals.
  tags is map[string]uint32 (tagname → count in file).
  Within one transaction: delete old F records for fileid, write new F records,
  recompute T totals from all F records for affected tagnames.
- RemoveTags(fileid): delete all F records for fileid, decrement T totals
- ListTags(): scan T prefix, then union with ExtMap.VirtualTagNames
  and TmpTagStore.TagNames; counts are summed per tag across sources.
  Honors tag source parity. (R2344, R2345)
- TagCounts(tags []string): look up T records for specific tags,
  add ExtMap.VirtualTagCounts and TmpTagStore.TagCounts for the same
  tags. Honors tag source parity. (R2010, R2344, R2346)
- TagFiles(tags []string): scan F prefix for matching tags,
  return fileid + count per file. Unions ExtMap.ExtTagFiles and
  TmpTagStore.TagFiles. Caller resolves fileid to path/size.
  Honors tag source parity. (R2120, R2344)
- TagContext(tags []string): for each F record match, read file content
  and extract lines containing the tag — return tag-to-end-of-line text
- AppendTags(fileid, tags): add to existing F record counts and T totals
  without replacing — used by append-only indexing path
- UpdateTagDefs(fileid, defs): replace all D records for fileid, write new ones.
  defs is map[string]string (tagname → description).
  Within one transaction: delete old D records for fileid, delete the
  fileid's ED records (one per old D), delete the fileid's matching
  SED side-index entries, write new D records. ED records for new
  (tag, fileid) pairs are written lazily by the batch-embed pass.
  (R2154, R2186)
- RemoveTagDefs(fileid): delete all D records for fileid via
  UpdateTagDefs(fileid, nil); ED records drop in the same txn. (R2155)
- AppendTagDefs(fileid, defs): add D records without removing — append path.
  ED writes do not happen synchronously; new (tag, fileid) pairs become
  visible via MissingTagDefEmbeddings on the next batch-embed pass. (R2156)
- ListTagDefs(tags []string): scan D prefix, return definitions.
  If tags is empty, return all. Otherwise filter to requested tags.
  Returns (tagname, description, fileid) triples.
- ParseAcks(content []byte, tag string) []AckEntry: extract @ack:
  tags from the same chunk as the given tag, parse dates and ranges.
  Called at index time for files with schedule tags; ack status is
  merged at query time (EventScheduler.QueryRange), not stored.
  (R883, R884, R885, R886, R887, R888, R933)

(The TD/TF day-bucket Store methods — WriteDayBuckets, ClearDayBuckets,
QueryDayBuckets, WriteDayBucketsWithAcks — were removed: event management
is no longer in the DB. See schedule-record-only.md.)
- GetScheduleConfig() string: read stored schedule config from
  I record "schedule_config". (R927, R928, R1572)
- PutScheduleConfig(serialized string): write schedule config to
  I record "schedule_config". (R927, R932, R1572)
- RecordCounts(): scan all keys in ark bucket, count by prefix byte,
  return map[byte]int64. Single View transaction. (R2481)
- recordCountsInTxn(txn): RecordCounts' scan inside a caller's
  transaction, so DB.ClearTaglessTags can count before and after its
  work in the one transaction (R3859). RecordCounts wraps it in a View.
- resetHCSweepInTxn(txn): write the `hcsweep` counter as zero inside a
  caller's write transaction, so the next hot-correlation sweep starts
  from scratch (R3857).
- UpdateTagValues(chunkTags []ChunkTagValues): write the V records for
  the given chunks (idempotent — orphaned-chunk cleanup is a separate
  path, RemoveTagValues via microfts2's removed-chunk callback).
  partitionChunkTags splits the groups by chunkid
  high bit: persistent chunkids write to the index, overlay chunkids
  dispatch to TmpTagStore. For each persistent chunk, resolve the
  existing tvid for each (tag, value) by prefix scan
  V[tag]\x00[value]\x00 (or allocate a new tvid), then append the
  chunkid to V[tag]\x00[value]\x00[tvid] (multi-set, via
  addChunkIDToVRecord) and record the chunk's tvids in its F record.
  Idempotent — re-writing the same chunkid is safe. (R1873, R1874,
  R1875, R1876, R1883)
- AppendTagValues(chunkTags []ChunkTagValues): the append path. Same
  per-chunk persistent write as UpdateTagValues (chunkid-keyed records
  don't distinguish first-write from append); overlay chunks route to
  TmpTagStore.AppendTagValues so prior chunks for the fileid survive.
  Appends the chunkid varint to the value blob and the tvids to the
  F record. (R1884, R1947)
- RemoveTagValues(chunkID): drop all F/V/T contributions of one chunkid.
  Overlay chunkids route to TmpTagStore.RemoveChunk; persistent chunkids
  read F records for the chunkid to get its tvids, remove the chunkid
  from exactly those V records, and delete V keys whose blob becomes
  empty. Driven by microfts2's orphan-chunkid callback. (R1899, R1900,
  R1947)
- QueryTagValues(tag, prefix string) []TagValueCount: prefix scan
  V[tag]\x00[prefix] for inline values, then union with
  ExtMap.VirtualTagValues(tag) and TmpTagStore.TagValuesForTag(tag),
  prefix-filtered. Return {value, count} pairs. Honors tag source
  parity. (R1108, R1109, R2344, R2347)
- TagValueChunks(tag, value string) []uint64: prefix scan
  V[tag]\x00[value]\x00, decode varints from value blob of the one
  matching record, union with ExtMap.ExtTagValueChunks and
  TmpTagStore.TagValueChunks. Honors tag source parity. (R1110, R1309,
  R2120, R2344)
- FileTagValues(fileid uint64, tags []string) map[string]string:
  for each requested tag, return the first observed value: scan V
  records for inline matches against the file's chunks, then union
  with ExtMap-routed virtual values targeting those chunks, and (when
  fileid is overlay) TmpTagStore.FileTagValues. Honors tag source
  parity. (R1142, R1143, R2344, R2348)
- TagsForChunk(chunkID): strictly inline (T/F/V records for persistent
  chunks; TmpTagStore mirror for overlay chunks). Inline-only by name;
  see AllTagsForChunk for the canonical union. (R2080, R2344, R2351)
- AllTagsForChunk(chunkID): union of inline TagsForChunk plus
  ExtMap.ExtRoutingsForTargetChunk(chunkID, db). Canonical "all tags
  at this chunk" read for callers that want parity. Honors tag source
  parity. (R2344, R2351)
- AllTagsForFile(fileID): deduplicated union of AllTagsForChunk over the
  file's chunk ids (obtained through the chunksForFile resolver wired by
  SetChunkResolver). Collapses the per-chunk multiset to one file-wide set;
  returns nil when the resolver is unset (test paths) or the file has no
  chunks. Backs `ark tag chunk FILE -all` and `ark tag get FILE -all`. (R3083)
- MatchTagNames(tokens []string) []string: scan T records, then
  ExtMap.VirtualTagNames and TmpTagStore.TagNames, return all names
  where every token is a case-insensitive substring. Dedup across
  sources. Honors tag source parity. (R1467, R2344, R2349)
- MatchTagValues(tag string, tokens []string) []TagValueMatch: scan
  V records for inline matches, then union with ExtMap.VirtualTagValues
  and TmpTagStore.TagValuesForTag matches. Filter by token containment.
  Each match carries chunkIDs (inline from V blob, ExtMap from
  ExtTagValueChunks, tmp from TmpTagStore.TagValueChunks). Honors tag
  source parity. (R1468, R2344, R2350)
- AddDiscussed(session, tag, value string): write one RD record with
  NOW unix-nanos as the value. Overwrites the timestamp on re-add.
  (R2650)
- ListDiscussed(session string, since time.Duration, ttl time.Duration)
  []Discussed: range-scan `RD + session + \x00`, drop entries where
  `timestamp + ttl < NOW` and (if since > 0) `timestamp < NOW - since`,
  return surviving `(tag, value, timestamp)` triples. Malformed value
  bytes are treated as expired. (R2651, R2659, R2663)
- ClearDiscussed(session string) int: delete every RD record under the
  session, return deleted count. (R2652)
- PruneDiscussed(ttl time.Duration) int: full-scan RD prefix, delete
  expired entries across all sessions, return deleted count. (R2653,
  R2659)
- MarkSurfaced(session string, chunkID uint64): write/overwrite
  `RM[session + \x00 + chunkid]` with NOW unix-nanos (one write txn,
  mirroring AddDiscussed). Records that a chunk was surfaced to a
  session, for the secretary's surface-cooldown floor. (R2882, R2883)
- LastSurfaced(session string, chunkID uint64) (nanos int64, present
  bool, err error): read the RM timestamp. Absent → (0, false, nil).
  A value not exactly 8 bytes is treated as absent. (R2882, R2884)
- PruneSurfaceCooldown(ttl time.Duration) (int, error): full-scan RM
  prefix, delete entries whose timestamp is older than ttl across all
  sessions, return deleted count (mirrors PruneDiscussed). The cooldown
  read path treats an entry older than the window as expired. (R2885)
- ClearSurfaceCooldown(session string) (int, error): delete every RM
  record under one session (mirrors ClearDiscussed). (R2887)
- ClearAllSurfaceCooldown() (int, error): delete every RM record across
  all sessions (mirrors ClearAllDiscussed). Both are the clean-command
  mechanism for RM. (R2887)
- WriteDerivedProposal: **superseded.** RC is no longer written by a direct
  Store primitive keyed `chunkid + tagname`; it is derived by ExtMap's
  class-branched write step from the `@ext-candidate` file tag, keyed
  `source_tvid + target_chunkid`, with the tally materialized from `@count`.
  (R3058, R3062, R3068)
- WriteDerivedFreshness(txn *bbolt.Tx, chunkID, serial uint64) error:
  **dormant — RF retired by #36 (recall-proposals-for-display).** No caller
  after the compute-for-display pass (R3079) dropped RF writes; method
  retained pending a full RF teardown (banked O-gap). Historically wrote
  RF[chunkid] = varint(serial). (R2666, R2669, R2675 retired)
- ReadDerivedFreshness(txn *bbolt.Tx, chunkID uint64) (serial uint64,
  found bool, err error): **dormant — RF retired by #36.** No caller after
  the pass dropped the freshness skip (R3079); retained pending teardown.
  (R2666, R2669, R2682 retired)
- MaxEDSerial() (uint64, error): return `max RecordSerial(ED, *)`
  across the entire ED prefix via WalkRecordsSinceSerial(ED, 0,
  ...). Cheap with the existing S substrate. Formerly the recall
  freshness comparator (R2669 retired); dormant unless another caller
  uses it — confirm at implementation. (R2669 retired)
- AdjustJudgment: **superseded.** The signed judgment score is no longer
  adjusted by a direct bbolt RMW keyed `chunkid + tagname`; it is carried by
  the `@ext-judgment` line's signed `@count` (RMW on the file line, one
  closure-actor op) and materialized into `RJ[source_tvid + target_chunkid]`
  by the derivation. Reinforcement (positive) rides the same field.
  (R3059, R3062, R3069, R3075)
- ReadJudgment: **superseded.** The old (chunkid + tagname) signed-score
  read is gone; `ReadDerivedJudgment(txn, source_tvid, target_chunkid)`
  reads the re-keyed RJ record with the same v3 codec — absent →
  `(0, false, nil)`, and a value that does not decode as
  `signed-varint + 8 bytes` reads conservatively as rejected (negative
  score, `present = true`) so a corrupt edge never re-proposes.
  (R3059, R2874)
- HasDerivedRejection / the reject-filter read: **moves to the in-memory map.**
  "Is tag T net-rejected on chunk C" is answered by `ExtMap.rejectByChunk`
  (target_chunkid → tagname → signed score), not a direct `RJ[chunkid + tagname]`
  key lookup — RJ is now keyed by source_tvid, so the chunk→tagname question is
  not a direct key. The propose pass, the mention path, and the (retiring)
  read-side defense all consult the map. `reject_propose_ceiling` /
  `reject_mention_ceiling` read the map's signed magnitude. (R3066, R3070)
- PendingCandidates(filterChunks []uint64, limit int) ([]CandidateRow, error):
  the exposed pending-ledger reader — **one row per `@ext-candidate` source
  tvid**, since accept / reject / amend all act on the line, not on one of
  its target chunks. Empty `filterChunks` scans the RC prefix corpus-wide
  (`ScanAllDerivedCandidates`); a non-empty one narrows via
  `candidateSourcesByChunk`. Both shapes fold RC rows into a per-tvid
  accumulator, then `decodeCandidateRow` recovers everything but the tally
  from the source tvid. Ranks unattached-first, tally desc, date desc,
  tagname, tvid; truncates to `limit` **after** the ranking (`limit <= 0` =
  unlimited). (R3252, R3253)
- decodeCandidateRow(txn, srcTvid) (CandidateRow, bool): the shared
  candidate decode — `TvidMap.Resolve` → reject non-`@ext-candidate` tvids →
  peel date / disposition / replace / insight → `ParseExtTarget` →
  `extractCountField`. The single place that knows how to read a candidate
  line back; both `PendingCandidates` and `DerivedProposals` go through it.
  (R3252)
- DerivedProposals(chunkID uint64) ([]DerivedProposal, error): the per-chunk
  narrow projection of `PendingCandidates` — same read, filtered to one
  chunk and reduced to `(Tagname, Tally)`, minus tagnames net-rejected in
  `rejectByChunk` (defense-in-depth) and minus the unattached sentinel row
  (a candidate attached to nothing is not a proposal *on this chunk*).
  Sorted by tally descending. The recall-path caller (`enrichProposedTags`)
  was removed by #36 (R3080); this is the narrow shape kept for callers that
  want only the pair. (R3058, R3065, R3067)
- AcceptDerived(db *DB, chunkID uint64, tagname, value string) error:
  **re-homed to the mirror path.** Resolves the chunk's locator and delegates
  to `DB.AcceptExtTag` (`@ext-candidate` → `@ext`); on reindex the RC derivation
  drops and the X+V edge lands, so the accept loop closes by construction with no
  separate RC-delete-and-attach primitive. Kept (not retired) as the file-backed
  accept primitive the forge wiring (#12) will call. (R3071)
- RejectDerived(db *DB, chunkID uint64, tagname string) (magnitude uint64, err error):
  **inverts.** No longer a direct `RC` delete + `AdjustJudgment` write; it
  authors an `@ext-judgment` file tag via `DB.RejectExtTag` (create-or-decrement
  the signed `@count`). The indexer derives the RJ record; the returned
  magnitude reads back from `rejectByChunk` (0 until the reindex materializes it).
  Both accept and reject take `*DB` to reach the mirror-authoring path. (R3069, R3075)

### DayBucketEvent (R911, R912)
- Start: time.Time
- End: time.Time
- Summary: string — description text after date
- AllDay: bool
- Acked: bool — true if @ack: covers this date
- AckText: string — descriptive text from the @ack: entry

### DayBucketEntry (R866, R911)
- Date: string — YYYYMMDD
- Tag: string
- Path: string
- FileID: uint64
- Events: []DayBucketEvent — JSON array, multiple per day

### AckEntry
- Start: time.Time — open for ..DATE entries
- End: time.Time
- Text: string — descriptive text after date

### Tag Value ID Allocation (R1280-R1284)
- AllocTagValueID() uint64: atomically increment and return the
  next tag-value-id from I record "next_tvid" counter. (R1536, R1572)

### Embedding Records (R1289-R1294)
- WriteTagNameEmbedding(tag string, vec []float32): append embedding
  vector to T record value (count:4 + vector); same txn stamps
  ST<tag> via stampWrite. (R1289, R2179)
- WriteTagValueEmbedding(tvid uint64, vec []float32): write EV[tvid]
  record; same txn stamps SEV<tvid-varint> via stampWrite. (R2180)
- ReadTagNameEmbedding(tag string) ([]float32, error): read vector from
  T record (nil if len(value) == 4, i.e. count only)
- ReadTagValueEmbedding(tvid uint64) ([]float32, error): read EV record
- ScanTagNameEmbeddings() (map[string][]float32, error): scan T records
  with len(value) > 4, return tag → vector
- ScanTagValueEmbeddings() (map[uint64][]float32, error): scan EV records
- ScanVRecordTvids() (map[uint64]TagAlt, error): scan V prefix, parse tvid
  from each key's trailing bytes. Returns tvid → {tag, value} mapping. (R1310)
- MissingTagNameEmbeddings() []string: T records where len(value) == 4
- MissingTagValueEmbeddings() []uint64: scan V records for tvids, return
  those without corresponding EV records. (R1292)
- DropEmbeddings(): strip vectors from T records (keep count), delete all
  EV records, delete all ED records, delete all HC records, and delete
  every ST*/SEV*/SED*/SHC* side-index entry (for rebuild). T-name, EV,
  ED, and HC all derive from the `[embedding] model`, so a model swap drops them
  together. SEC* is preserved (EC is not part of DropEmbeddings).
  (R2160, R2187, R2231) It also deletes every EW record, which derives from
  the same model (R3887).

### Tag-Value Term Embedding Records (R3885)
- WriteTermEmbedding(tag, term string, vec []float32): write an EW record.
  Key `EW` + tag + `\x00` + term; value the vector quantized to int8 with
  the EC encoding. No S stamp: nothing reads EW freshness. (R3885)
- ScanTermEmbeddings() (map[TagTerm][]byte, error): every EW record as
  (tag, term) → stored vector bytes, scored by cosineFromBytes. Records no
  live value carries any longer are returned too; the Librarian skips them
  (R3887).

### Tag-Definition Embedding Records (R2151-R2161)
- WriteTagDefEmbedding(tag string, fileid uint64, vec []float32): write
  ED record. Key: `ED` + tag bytes + `\x00` + fileid as an ordered
  varint (R3841). Value: float32 vector. Same txn stamps `SED` + that
  key via stampWrite. (R2153, R2159, R3841, R3843)
- ReadTagDefEmbedding(tag string, fileid uint64) ([]float32, error):
  read one ED record. Returns (nil, nil) when absent. (R2159)
- MissingTagDefEmbeddings() []TagDefRef: scan D prefix, return (tag,
  fileid) pairs that have a D record but no corresponding ED record.
  Used by the post-reconcile batch-embed pass. (R2157)
- DeleteTagDefEmbeddingsForFileInTxn(txn *bbolt.Tx, fileid uint64): scan
  D prefix matching the fileid after each key's `\x00`, delete the parallel ED
  records and their matching SED side-index entries inside the same
  txn. Used by UpdateTagDefs/RemoveTagDefs before D records are
  deleted. (R2154, R2155, R2186)

### Hot-Correlation Records (R2226-R2231)
- WriteHotCorrelation(tag string, chunkID uint64, score float64) error:
  write HC record. Key: `HC` + tag bytes + `\x00` + chunkID as an
  ordered varint (R3841). Value: 8-byte big-endian float64 score. Same
  txn stamps `SHC` + that key via stampWrite — the substrate
  stamp is the entry's alibi. (R2227, R2229, R3841, R3843)
- ReadHotCorrelations(tag string) ([]HotCorrelation, error): scan
  HC prefix for one tag, return slice of {ChunkID, Score}. Order is
  undefined — caller sorts. (R2226)
- DeleteHotCorrelation(tag string, chunkID uint64) error: delete one
  HC record and its matching SHC side-index entry in the same txn.
  Used by the sweep's phase-4 displace path. (R2229)
- ReplaceHotCorrelations(tag string, entries []HotCorrelation) error:
  delete all HC entries for tag, write the supplied slice, all in
  one write transaction. Each new entry is stamped with the txn's
  serial. Used by the sweep's phase-3 tag rebuild. Single shared
  serial per call (per-tag txn). (R2229, R2238)
- DropHotCorrelations() error: delete every HC* record and every
  SHC* side-index entry. Called by DropEmbeddings. (R2231)

### Chunk Embedding Records (R1833-R1845)
- WriteChunkEmbedding(chunkID uint64, vec []float32): write EC[chunkID]
  record. Key: `EC` + varint(chunkID). Value: the int8 encoding
  (vec_int8.go, R3749, R3755). Same txn stamps SEC<chunkid-id> via
  stampWrite. (R1836, R2182)
- WriteChunkEmbeddingBatch(chunks []ChunkVec): batch write. ChunkVec is
  {ChunkID uint64, Vec []float32}. Single allocSerial at the top of
  the callback; every batch record's SEC<...> entry is stamped with
  that one serial via stampWriteWith. (R1837, R2183)
- ReadChunkEmbedding(chunkID uint64) ([]float32, error): read one EC
  record by chunkID, decoding either encoding (R1838, R3754).
- ReadChunkEmbeddings(chunkIDs []uint64) [][]float32: batch read EC
  records for centroid computation. One View transaction. (R1842)
- Vector codec (vec_int8.go): encodeChunkVec quantizes a float32 vector to
  the int8 layout (R3749, R3750); decodeChunkVec returns float32 from either
  encoding (R3754); chunkVecDim gives a stored value's dimension and whether
  it is a vector at all, by the length rule (R3751, R3752); cosineFromBytes
  scores either encoding against a query, int8 through the stored inverse
  norm (R3753).
- ConvertChunkEmbeddingsInt8(batch int) (converted int, before, after int64,
  err error): rewrites every float32 EC value as int8 in batches, one write
  transaction each, without touching the SEC stamps; values already int8 are
  skipped, so an interrupted run resumes (R3756).
- DeleteChunkEmbedding(chunkID uint64): delete one EC record and its
  matching SEC side-index entry in the same txn. (R1839, R2185)
- DeleteChunkEmbeddingInTxn(txn *bbolt.Tx, chunkID uint64): delete one
  EC record and its matching SEC side-index entry using an existing
  transaction. For microfts2 callbacks. (R1840, R2185)
- WriteFileCentroid(fileID uint64, sum []float32, count uint32): write
  EF[fileID] record. Unchanged key format. (R1835)
- ReadFileCentroid(fileID uint64) (sum []float32, count uint32, err error):
  read one EF record.
- DeleteFileCentroidInTxn(txn *bbolt.Tx, fileID uint64): delete one EF
  record using an existing transaction. For microfts2 callbacks. (R1841)
- ScanFileCentroids() (map[uint64][]float32, error): scan EF prefix, return
  fileID → centroid vector (sum / count).
- DropChunkEmbeddings(): delete all EC and EF prefix records, and
  delete every SEC* side-index entry alongside the EC sweep. EF
  has no side-index. (R1844, R2193)
- ViewChunkEmbeddingBatches(batch int, fn func(txn, ids []uint64, vals [][]byte) error): cursor-walks the EC prefix in one View txn, calling fn with up to batch records at a time and once more for the final partial batch, all inside the txn; the value slices point into the mmap and are valid only during fn (R3761).
- ScanChunkEmbeddingKeys() map[uint64]int: prefix scan EC keys (dimension by chunkVecDim, R3752), returns
  chunkID → vector dimension. Used by embed validate. (R1845)

### Vector Freshness Substrate (S records, R2174-R2193)
- allocSerial(txn *bbolt.Tx) (uint64, error): unexported. Read the
  `I:serial` counter, advance by 1, write back, return the new value.
  Sourced from an I-record (not bbolt.Tx.ID()) because compaction
  may reset the transaction id; the I-record sits in the active B-tree and is
  preserved by every compaction. Counter never resets over the
  database's lifetime. (R2176, R2177)
- stampWriteWith(txn *bbolt.Tx, prefix, key []byte, serial uint64) error:
  unexported. Write the side-index entry `S<prefix><key>` →
  varint(serial). Caller is responsible for the original record's
  txn.Put. Used by WriteChunkEmbeddingBatch to stamp every batch
  record with one shared serial. (R2174, R2175)
- stampWrite(txn *bbolt.Tx, prefix, key []byte) error: unexported
  convenience wrapper. Calls allocSerial, then stampWriteWith.
  Used by the four single-record Write*Embedding methods. (R2174-R2176)
- deleteStamp(txn *bbolt.Tx, prefix, key []byte) error: unexported.
  Delete `S<prefix><key>` from the side index. No-op if absent.
  Used by the embedding-record delete paths to keep the side index
  in sync. (R2185, R2186)
- RecordSerial(prefix, key []byte) (serial uint64, found bool, err error):
  return the stamped serial of the record at (prefix + key). found
  is false iff no S-entry exists for that key. (R2188)
- WalkRecordsSinceSerial(prefix []byte, since uint64,
  fn func(originalKey []byte, serial uint64) error) error: walk the
  `S<prefix>` side index in key order, varint-decode each entry's
  serial, call fn for each entry whose serial is strictly greater
  than `since`. fn receives the original record's full key (with
  the leading `S` stripped, so the original prefix bytes lead) and
  the decoded serial. A non-nil error from fn stops iteration and
  is returned by the call. (R2189, R2190)

### Recall Discussed-tag records (RD, R2648-R2649, R2659, R2663)
- Key: `"RD" + session-bytes + \x00 + tagname + \x00 + value`. session-bytes
  is variable-length, no `\x00`; tagname and value follow the no-`\x00`
  rule shared with V records. A bare `@name` entry encodes with an empty
  value segment (key ends `... + \x00 + tagname + \x00`). (R2648)
- Value: 8 bytes, unix nanoseconds as big-endian `uint64`. (R2648)
- `R` is reserved as the recall-feature namespace; RD is its first
  occupant. Future recall records (proposals, processed-stamps,
  emission log) take other two-letter `R*` prefixes. (R2649)
- TTL is applied lazily on read by ListDiscussed and the
  substrate exclusion-set load. The records survive until
  PruneDiscussed runs. (R2659)
- Value bytes not equal to 8 are treated as expired and skipped on
  read. Writers always emit 8 bytes; this path keeps readers robust.
  (R2663)

### Recall surface-cooldown records (RM, R2882-R2886)
- Key: `"RM" + session-bytes + \x00 + chunkid varint`. RD-family
  sibling keyed by chunk instead of tag-value; session-bytes is the
  Claude Code session UUID (variable-length, no `\x00`), `\x00`-
  separated from the trailing chunkid varint. (R2882)
- Value: 8 bytes, unix nanoseconds as big-endian `uint64` — the most
  recent time this chunk was surfaced to this session. (R2882)
- Surface-cooldown substrate: the secretary's deterministic floor
  suppresses re-surfacing a `(session, chunk)` within
  `[recall].surface_cooldown` (default `"24h"`), which doubles as the
  RM lazy-expiry TTL. (R2886)
- Value bytes not equal to 8 are treated as absent on read (R2884).
  Match-frequency (a leading `varint(match_count)` trailer) is a
  deferred extension — not in this seam.

### Discussed (R2650-R2653, R2659)
- Tag: string — tag name, no leading `@`
- Value: string — empty means bare-name entry
- Timestamp: time.Time — derived from the 8-byte RD value

### Derived Tag Records (RC/RJ/RF, R3058-R3059, R3072, R3074)
- RC key (re-keyed): `"RC" + source_tvid varint + target_chunkid varint` —
  source_tvid is the `@ext-candidate` tag's tvid. Value: varint tally,
  materialized from the line's `@count` field. Tagname/value are **not**
  stored — recovered via `TvidMap.Resolve(source_tvid)` + `ParseExtTarget`.
  One record per (candidate source, target chunk); distinct insights → distinct
  source_tvids → separate records at one chunk. Reverse lookup via
  `ExtMap.candidateSourcesByChunk`. Supersedes the `chunkid + tagname → 8-byte
  tally` shape. (R3058, R3060, R3074)
- RC target_chunkid **0 is the unattached sentinel** — never a real chunk
  (microfts2 allocates persistent chunkids from 1 and overlay chunkids down
  from `MaxUint64`). Every candidate source_tvid holds at least one RC
  record: when the derivation attaches it to no persistent chunk, it writes
  `RC[source_tvid][0]` and deletes that record once a real target attaches.
  This is what makes the RC prefix scan a complete enumeration of the
  pending set for `PendingCandidates`. Written and cleared by `ExtMap`, not
  by Store. (R3254)
- RJ key (re-keyed): `"RJ" + source_tvid varint + target_chunkid varint` —
  mirrors RC; source_tvid is the `@ext-judgment` tag's tvid. Value (v3):
  `signed-varint(score) + 8-byte BE unix nanos`; score materialized from the
  line's signed `@count`, nanos = derive time. `score < 0` net-rejected
  (magnitude `-score`), `> 0` reinforced, `== 0` ≡ absent (line removed).
  Applies to attached F/V hyperedges as well as RC proposals. The chunk→tagname
  reject question is answered by `ExtMap.rejectByChunk`, not a direct key.
  Supersedes the `chunkid + tagname` key shape. (R3059, R3060, R3066, R3074)
- RF key: `"RF" + chunkid varint`. **Dormant — RF retired by #36
  (recall-proposals-for-display).** The compute-for-display pass (R3079)
  keeps no freshness cache, so RF has no writer or reader; the record class
  and its lazy chunkid-orphan cleanup are retained pending a full teardown
  (banked O-gap). Historical value: varint `uint64` = `max RecordSerial(ED, *)`
  at the last pass. (R2666, R2669, R2682 retired)
- The `R` prefix carries the recall feature namespace; `RP`/`RPE`/`RR`
  letters are reserved for LLM-driven definition proposals (not in
  this slice — see ARK-STATE item 1).

### DerivedProposal (R2678)
- ChunkID: uint64
- Tagname: string
- Tally: uint64 — number of derivation passes that have proposed
  this (chunkid, tagname)

### CandidateRow (R3252)
One pending `@ext-candidate` line, as the review console sees it. Every
field but `Tally` and `Chunks` is recovered from the source tvid, so the
record set stores nothing new.
- SourceTvid: uint64 — the RC key's source half; the handle `amend`
  addresses and the row's stable identity
- Target: string — the TARGET spec text as authored
- Chunks: []uint64 — resolved target chunkids; **empty = attached to
  nothing** (the row backed only by the `RC[tvid][0]` sentinel)
- Tagname, Value: string — the proposed routing (`Value` empty for a
  name-only proposal)
- Insight: string — the author's rationale, empty when none
- Disposition: string — `internal` or `external`
- Replace: bool — whether an accept collapses the tag's existing values
- Tally: uint64 — the line's `@count`, read from the RC value
- Date: string — the line's first-seen date

### Page Content Records (R1720-R1725)
- WritePageContent(fileID uint64, page uint32, blob []byte): write
  PC[fileID][page] record. Key: `PC` + varint(fileID) + varint(page).
  Value: zstd-compressed concatenation of chunk texts on that page
  (null-byte separated). (R1720, R1721, R1722)
- ReadPageContent(fileID uint64, page uint32) ([]byte, error): read one PC
  record. Returns ErrNotFound semantics via (nil, nil) when the record
  is absent so callers can detect missing-blob and fall back.
- RemovePageContents(fileID uint64): prefix-scan PC + varint(fileID),
  delete all matching records. Called before re-indexing a file
  (R1724) and from the file-removal path (R1725).

### Bible Book Index Records (R3214, R3221)
- bookIndexKey(source, book, chapter): `B` + source + `\0` + book + `\0` +
  decimal chapter. NUL delimits the variable-length fields, since a literal
  `0` would collide with the digits in a chapter number or a path; the source
  leads the key so two scripture sources cannot collide on the same book and
  chapter, and so a whole source's records share one scannable prefix. (R3214)
- WriteBookIndex(source, book string, chapter int, path string): write one
  record. Called per chapter by BibleChunker.FlushBookIndex after the file
  commits. (R3214)
- ReadBookIndex(source, book string, chapter int) (string, error): exact-key
  read — chapters do not span files — returning "" when absent so a
  nonexistent book or chapter resolves to nothing rather than erroring (R3180).
- PruneBookIndex(keep func(source string) bool): scan the `B` range and delete
  every record whose source fails `keep`. The reconcile sweep at config-resolve
  (R3221); the source field is read back off the key, which is why it leads.

### Tmp tag overlay union (R1946, R1947, R1952, R2019)
- TagFiles, TagValueChunks, FileTagValues union persistent index
  results with `TmpTagStore` results before returning. Callers stay
  unaware of the tmp:// distinction.
- TagFiles and TagValueChunks add two ExtMap legs covering routed
  contributions: `ExtMap.ExtTagFiles` / `ExtMap.ExtTagValueChunks`
  walk `routedTagsByTvidExt` and `targetToChunk` in one pass to
  surface every persistent and overlay ext-routed target chunk that
  carries a requested tag. Without these, F records (which never
  land at the target chunk per R1991) leave routed targets invisible
  to tag queries. The four sources (persistent F, TmpTagStore
  overlay-direct, ExtMap persistent-routed, ExtMap overlay-routed)
  union without coordination — chunkids do not collide. (R2019,
  R2120, R2124)
- UpdateTagValues, AppendTagValues, RemoveTagValues dispatch each
  chunkid by its high bit (set when interpreted as int64): persistent
  chunkids go to the index, overlay-issued chunkids (counting down from
  `MaxUint64`) go to TmpTagStore (partitionChunkTags buckets the
  overlay groups by their fileid for the TmpTagStore dispatcher).
- FileTagValues is the call inbox uses to resolve message tags
  without re-reading file content; tmp:// messages flow through the
  same path.

### Tvid map and overlay (R1956, R1958, R1959, R1962, R1963)
- tvids: *TvidMap — owned by Store; loaded once during DB.Open via
  `tvids.LoadFromStore(s)` (V-prefix scan, OriginPersistent).
- Each `db.Update` block touching V records calls `tvids.Begin()`
  for a fresh `TvidTxn`, then `Commit` on success or `Abort` on
  error/panic. The write-actor invariant guarantees only one txn is
  ever live.
- `addChunkIDToVRecord` calls `tt.Add(tvid, tag, value, OriginPersistent)`
  on every newly-allocated tvid. `removeChunkIDInTxn` calls
  `tt.Remove(tvid)` whenever it deletes a V record entirely.
- `ScanVRecordTvids` becomes a thin wrapper over `tvids.Snapshot()`
  for diagnostics.
- `addChunkIDToVRecord` is a **multi-set append** — no dedup check.
  Each contribution (inline or ext-routed) writes its own varint
  entry. `removeVarint` removes the first occurrence so other
  contributors survive when one is cleaned up. (R1988)

### Ext provenance records (R1989-R1991, R2010)
- WriteExtRecord(txn *bbolt.Tx, tvid_ext, target_chunkid uint64,
  routed_tvids []uint64): write `X[tvid_ext][target_chunkid] →
  packed routed_tvid varints`. One X record per (tvid_ext,
  target_chunkid) pair. (R1989)
- ScanExtRecords(tvid_ext uint64) []ExtRouting: prefix-scan
  X[tvid_ext], decode each (target_chunkid, []routed_tvid) pair.
  Used by source-side cleanup and re-resolution. (R1989, R1990)
- DeleteExtRecord(txn *bbolt.Tx, tvid_ext, target_chunkid uint64):
  delete one X record. (R1989)
- ScanAllExtRecords() — used by ExtMap.Rebuild at startup to
  repopulate the six in-memory maps. (R1990, R1993)
- The X key shape is **chunkid-keyed, not fileid-keyed**: the
  durable bridge across an ark restart so the orphan callback can
  find routings to clean up after offline edits. (R1990)
- F records stay inline-only; routed-tag tvids are NOT added to any
  target chunk's F record. F[source][ext] holds the @ext tag's tvid
  the same way any other F record holds tag tvids. (R1991)
- TagCounts(tags []string): T-total query augmented with
  `ExtMap.VirtualTagCount(tag)`; returns `T[tag] +
  virtualTagCount[tag]`. (R2010)

## Collaborators
- Matcher: used by ResolveByPattern
- TmpTagStore: in-memory tag overlay for tmp:// fileids; consulted
  by the read union and the write dispatcher
- TvidMap: shared `tvid → (tag, value, origin)` resolver; loaded
  from V records at startup, maintained via TvidTxn during writes
- ExtMap: in-memory routing state for @ext; consulted by TagCounts
  for T-total augmentation and driven by Indexer for X-record
  CRUD and V-record multi-set ops

## Sequences
- seq-add.md
- seq-search.md
- seq-server-startup.md
- seq-tag-embed.md
- seq-chunk-embed.md
- seq-tvid-overlay.md
- seq-discussed.md
- seq-derived-tags.md

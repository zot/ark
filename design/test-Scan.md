# Test Design: Scan
**Source:** crc-Librarian.md

## Test: the parallel scan returns what a serial scan does
**Purpose:** for any batch size and worker count, the parallel scan keeps exactly the chunks and scores a one-record-at-a-time scan keeps, applies each request's admit check, and skips vectors of another dimension.
**Input:** 50 random 16-dimension int8 vectors and one 18-dimension vector; three requests (K 5, K 12, and K 5 admitting only even ids); batch and worker pairs (7, 3), (4, 8), (1000, 1), (1, 2).
**Expected:** every request's top K equals the serial reference exactly, rank by rank, and the admit-restricted request holds only even ids.
**Refs:** crc-Librarian.md
**Code:** scan_test.go
**Alarm:** 1
**Fire alarm:** merge only the first worker's heaps; with more than one worker the merged top K misses chunks the other workers scored, and the test goes red naming the batch, worker count, request and rank.
**Inject:** librarian.go:scanChunkVecs
@alarm-hash: b8b0c0dac849fbe7
**Pulled:** 2026-11-02 — rang — merge limited to workerHeaps[:1]: TestScanChunkVecsMatchesSerial red, "batch 7 workers 3 request 0 rank 0: {ChunkID:16 … 0.3618}, want {ChunkID:48 … 0.6296}"; restored clean

## Test: workers keep heaps of their own
**Purpose:** no two workers write the same heap; a shared heap is a data race, invisible in a passing result most of the time.
**Input:** the parallel-scan test, run under the race detector.
**Expected:** no race reported.
**Refs:** crc-Librarian.md
**Code:** scan_test.go
**Alarm:** 2
**Fire alarm:** hand every worker the first worker's heaps; the race detector reports a data race in pushTopK and the run fails.
**Inject:** librarian.go:scanChunkVecs
@alarm-hash: b8b0c0dac849fbe7
**Pulled:** 2026-11-02 — rang under -race — every worker handed workerHeaps[0]: 17 DATA RACE warnings and TestScanChunkVecsMatchesSerial red; restored clean

## Test: the admit check gates the scan
**Purpose:** a request's admit check still decides which chunks it may keep once scoring runs in parallel, the property R3570 introduced.
**Input:** the parallel-scan test's even-only request, whose query is chunk 1's own vector, so the unfiltered nearest neighbour is odd and only the admit check keeps it out.
**Expected:** only even ids, matching the serial reference.
**Refs:** crc-Librarian.md
**Code:** scan_test.go
**Alarm:** 3
**Fire alarm:** make the admit term always true; the even-only request keeps odd chunks and the test goes red on the first rank that differs from the reference.
**Inject:** librarian.go:scanChunkVecs
@alarm-hash: b8b0c0dac849fbe7
**Pulled:** 2026-11-02 — rang on the second pull — admit forced true. The first pull did NOT ring: the even-only request had a random query whose five nearest chunks were all even, so admitting odd ones changed nothing. The fixture now queries with chunk 1's own vector; red: "request 2 rank 0: {ChunkID:1 … 0.99999}, want {ChunkID:26 … 0.4399}"; restored clean

## Test: the batched walk delivers the last partial batch
**Purpose:** the store's batched walk hands every record to its caller once, inside the transaction, including a final batch smaller than the batch size.
**Input:** ten EC records walked in batches of 4.
**Expected:** batch sizes 4, 4, 2; ten distinct chunks, each seen once, none empty.
**Refs:** crc-Store.md
**Code:** scan_test.go
**Alarm:** 4
**Fire alarm:** return without calling fn for the final partial batch; the sizes come back [4 4] and only eight chunks are seen, and the test goes red.
**Inject:** store.go:ViewChunkEmbeddingBatches
@alarm-hash: 360eef0ddc736355
**Pulled:** 2026-11-05 — 2026-11-05 — rang — re-pulled after #221 moved ViewChunkEmbeddingBatches: the last partial batch dropped, TestViewChunkEmbeddingBatchesIncludesLast red, `batch sizes [4 4], want [4 4 2]`; restored clean *Earlier —* 2026-11-02 — rang — final partial batch never handed to fn: TestViewChunkEmbeddingBatchesIncludesLast red, and TestScanChunkVecsMatchesSerial red "batch 1000 workers 1 request 0: 0 results, want 5"; restored clean

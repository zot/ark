# Test Design: VecInt8
**Source:** crc-Store.md

## Test: int8 encoding round-trips within half a step
**Purpose:** a vector encodes to the 777-byte tagged layout and decodes to within half a quantization step of every original component; an all-zero vector decodes to zeros.
**Input:** a seeded random 768-dimension vector; a 4-dimension zero vector.
**Expected:** length 777, first byte the tag, every decoded component within half of max|x|/127 of the original, zero decodes to zero.
**Refs:** crc-Store.md
**Code:** vec_int8_test.go
**Alarm:** 1
**Fire alarm:** compute the scale as max|x|/200 instead of /127; the largest components clamp at 127 and decode short by far more than half a step, and the round-trip test goes red naming the component.
**Inject:** vec_int8.go:encodeChunkVec
@alarm-hash: 6dc0cbfedd596fe7
**Pulled:** 2026-11-02 — rang — scale max|x|/200: TestChunkVecRoundTrip red, "component 3 decoded 1.4803512, original 1.6000034: off by 0.1197, more than half a step 0.0092" (TestConvertChunkEmbeddingsInt8 red too); restored clean

## Test: dimension comes from the length rule
**Purpose:** float32 and int8 values report the same dimension, and the sentinel and an untagged odd length are not vectors.
**Input:** a 3,072-byte float32 value, a 777-byte int8 value, an empty value, 777 untagged zero bytes.
**Expected:** (768, true), (768, true), (0, false), (0, false).
**Refs:** crc-Store.md
**Code:** vec_int8_test.go
**Alarm:** 2
**Fire alarm:** derive an int8 value's dimension as length over 4, the old rule; the int8 case reports 194 and the test goes red.
**Inject:** vec_int8.go:chunkVecDim
@alarm-hash: ed372c508de133f7
**Pulled:** 2026-11-02 — rang — int8 dimension as length/4: TestChunkVecDim red, "int8: chunkVecDim = (194, true), want (768, true)"; restored clean

## Test: int8 scoring divides by the stored norm
**Purpose:** the property the measurement turned on: without the stored inverse norm, int8 dot products rank by each vector's quantization scale rather than its direction.
**Input:** a query along the first axis; a vector along it (cosine 1) and a vector spread evenly over 16 axes (cosine 1/4), both int8; then 20 seeded random pairs.
**Expected:** the aligned vector scores 1 and the spread one 1/4; every random pair's int8 cosine is within 0.01 of float cosine.
**Refs:** crc-Librarian.md
**Code:** vec_int8_test.go
**Alarm:** 3
**Fire alarm:** return the int8 dot product over the query norm without the inverse norm; both test vectors score 127 and the test goes red on the ordering.
**Inject:** vec_int8.go:cosineFromBytes
@alarm-hash: b54ad3ea756e8a6c
**Pulled:** 2026-11-02 — rang — inverse norm dropped (kept as `_ = invNorm` so it compiles; the first injection removed the use, failed to build, and was discarded): TestCosineInt8UsesStoredNorm red, "aligned scored 127, spread 127: the aligned vector must rank first"; restored clean

## Test: conversion converts float32 once and leaves the rest
**Purpose:** the open-time conversion rewrites float32 values in bounded batches, preserves their direction, keeps the sentinel, and does nothing on a second run, which is what makes an interrupted conversion resumable.
**Input:** a store with ten 32-dimension float32 EC values and one empty sentinel; convert in batches of 3, then convert again.
**Expected:** 10 converted, bytes 1,280 to 410, progress reported four times ending at 10, every vector's cosine with its original at least 0.999, dimensions 32 and 0, and 0 converted on the second run.
**Refs:** crc-Store.md
**Code:** vec_int8_test.go
**Alarm:** 4
**Fire alarm:** drop the length guard that skips values already int8; the second run decodes the int8 values as float32 and converts all ten again, and the test goes red on the second-run count.
**Inject:** store.go:ConvertChunkEmbeddingsInt8
@alarm-hash: a11e1bb81eafb258
**Pulled:** 2026-11-05 — 2026-11-05 — rang — re-pulled after #221 moved ConvertChunkEmbeddingsInt8: the not-float32 skip removed, TestConvertChunkEmbeddingsInt8 red, `converted 11, 1280 → 410 bytes; want 10`; restored clean *Earlier —* 2026-11-02 — rang — guard reduced to `len(v) == 0`: TestConvertChunkEmbeddingsInt8 red, "second run converted 10 (err <nil>), want 0"; restored clean

## Test: the vector scans see int8 values
**Purpose:** the scans that used to skip any value not exactly 4 bytes per dimension rank int8 vectors.
**Input:** three indexed chunks with int8 vectors at cosine 1, about 0.99 and 0 to the query; SearchChunks for the top 2.
**Expected:** the aligned chunk, then the near one.
**Refs:** crc-Librarian.md
**Code:** vec_int8_test.go
**Alarm:** 5
**Fire alarm:** restore the byte-length guard in SearchChunksMulti (skip unless the value is 4 bytes per query dimension); every int8 vector is skipped and SearchChunks returns nothing.
**Inject:** librarian.go:SearchChunksMulti
@alarm-hash: 3a83abede5f6622f
**Pulled:** 2026-11-02 — rang — SearchChunksMulti guard restored to `len(raw) != dim*4`: TestSearchChunksScansInt8 red, "SearchChunks over int8 vectors = [], want chunks 1 then 2"; restored clean

## Test: the tag-only sentinel stays empty
**Purpose:** a nil vector, the tag-only sentinel, still writes a zero-length value, so it reads back as an empty non-nil vector and the embedding queue skips it. Found by the existing suite while this migration was written: the first encoder wrote a 9-byte header for it.
**Input:** the existing TestS_NilSentinelReadsBackNonNil: write a nil vector, read it back.
**Expected:** non-nil, length 0.
**Refs:** crc-Store.md
**Code:** store_test.go
**Alarm:** 6
**Fire alarm:** remove the empty-vector early return in encodeChunkVec; the sentinel encodes as a 9-byte header, reads back as two garbage floats, and the test goes red with "got len 2".
**Inject:** vec_int8.go:encodeChunkVec
@alarm-hash: 6dc0cbfedd596fe7
**Pulled:** 2026-11-02 — rang — empty-vector early return removed: TestS_NilSentinelReadsBackNonNil red, "sentinel should be an empty vector, got len 2"; restored clean

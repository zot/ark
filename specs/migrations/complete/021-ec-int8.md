# Migration: int8 chunk vectors

## Problem (state A)

Each `EC` record (one per distinct chunk content) holds the chunk's embedding
as little-endian float32: 3,072 bytes for nomic-embed's 768 dimensions. On
2026-11-02 that was 152,777 vectors and about 447 MB, the largest record class
in the index. A 3 KB value fits a 4 KB page badly: two of them overflow a leaf,
so they occupy about 8 KB per 6 KB of data. And every vector scan computes each
stored vector's norm again, in the same loop as the dot product, though the
norm never changes.

## Goal (state B)

`EC` values are int8, with two numbers beside them:

- **scale**, a float32: the stored int8 values times scale reconstruct the
  original float32 vector to within rounding. Readers that need the vector
  itself (centroid sums, tag-to-chunk work) get it back at its original
  magnitude, so nothing downstream changes meaning.
- **inverse norm**, a float32: one over the Euclidean norm of the int8 values.
  A scan scores a stored vector as `dot(query, int8 values) × inverse norm`,
  which ranks exactly as cosine against the int8 vector does, with no norm
  computed per vector.

Quantization is per vector and symmetric: scale is the largest absolute
component over 127, and each component is rounded to the nearest integer of
component over scale.

Measured 2026-11-02 on a copy of the live index ([carves/done/storage.md](../../../carves/done/storage.md) Item 3):
ranking by cosine against these int8 vectors kept 99.4% of float32's top-10 on
average, 90% for the worst of 100 queries. Ranking by the plain int8 dot product
without the norm kept 18%, which is why the norm is stored.

### The value layout

```
byte 0       0xA8, the int8 tag
bytes 1-4    scale, float32 little-endian
bytes 5-8    inverse norm, float32 little-endian
bytes 9..    one int8 per dimension
```

That is 777 bytes for 768 dimensions. A float32 value's length is always a
multiple of 4, and an int8 value's length (dimensions + 9) is not, for any
even dimension count. So a reader tells the encodings apart by length: a
multiple of 4 is float32, otherwise the first byte must be the tag. A
zero-length value stays what it is today, the tag-only sentinel.

### What changes for readers

- **Dimension.** The dimension of a stored vector is its length over 4 for
  float32, and its length minus 9 for int8. Every place that derives a
  dimension from a value's length, or compares a value's length with an
  expected byte count, uses this rule. Today three vector scans skip any value
  that is not exactly 3,072 bytes long, and the dimension check that detects a
  model change reads length over 4; under int8 the first would skip every
  vector and the second would report a model change.
- **Scoring.** The scans score both encodings: float32 as today, int8 through
  the stored inverse norm.
- **Decoding.** Reading a vector as float32 decodes either encoding.

### Writing

New vectors are written as int8. Nothing writes float32 to `EC` after the
migration.

### Converting an existing index

When the database opens and its `ec_version` marker is below 3, every float32
`EC` value is converted to int8 in place, from the float32 already stored, so
nothing is re-embedded. The conversion runs in batches of bounded size, each
its own write transaction, so its memory stays bounded; it logs its progress
and the bytes before and after, and sets `ec_version` to 3 when it finishes.
An interrupted conversion resumes on the next open, since converted values are
recognised by their length. A fresh database starts at version 3.

The conversion frees the pages the float32 values held but does not shrink the
file; the startup savings check (`serve-compact.md`) then finds the free pages
and compacts on a later start.

### Out of scope

The smaller vector classes (`ED`, `EF`, `EV`, about 54 MB together) stay
float32. `EF` holds running sums, which want float precision.

# Storage

ark keeps its whole index in one bbolt file, `~/.ark/index.db`, holding both
microfts2's buckets and ark's. On 2026-11-02 that file was 1.9 GB, and the
vector records (`EC`, `ED`, `EF`, `EV`) were about 500 MB of its 1.1 GB of
key and value data, the largest group in it. This carve asks how to make that
storage smaller and cheaper to maintain without slowing queries much: by
measuring where the bytes go, by encoding the big buckets more tightly, and by
splitting the file, starting with the vectors.

It matters most on small machines. Bill's Steam Deck runs against its memory
limit, which is why he runs `auto_compact`; the index is mmap'd, so a smaller
file is a smaller working set for the page cache to hold.

Opened by Bill, 2026-11-02, from the observability carve's look at startup
time, as `db-split`; renamed `storage` the same day when the profiling pass
(Item 3) made splitting one tool among several.

## Status

- [x] <a id="1"></a> ~~**Item 1 — the vector store in its own file.**~~ **DROPPED (Bill, 2026-11-05.)**
      Unnecessary. See Item 1.
- [x] <a id="2"></a> ~~**Item 2 — incremental compaction.**~~ **LANDED (2026-11-04 — `#216`.)** Startup
      compaction packs and truncates in place; the full copy is the fallback.
      Behavior in `specs/serve-compact.md`. Regrowth after a copy stays open.
      See Item 2.
- [x] <a id="3"></a> ~~**Item 3 — the storage profile.**~~ **LANDED (2026-11-04 — `#215`.)** Measure where the
      bytes go per bucket and what each lever would save and cost, before
      choosing any. See Item 3.
- [x] <a id="4"></a> ~~**Item 4 — the storage engine.**~~ **DROPPED (Bill, 2026-11-05.)** bbolt
      stays; the index is in good shape after this carve's work. See Item 4.
- [x] <a id="5"></a> ~~**Item 5 — a lossless ark.toml writer.**~~ **LANDED (2026-11-04 — `#217`.)** Config saves
      keep every comment and every byte they do not change; the prerequisite
      for Item 17. See Item 5.
- [x] <a id="6"></a> ~~**Item 6 — the compaction savings check.**~~ **LANDED (2026-11-02 — `#194`.)** Copy
      only when the freelist promises 15%. See Item 6.
- [x] <a id="7"></a> ~~**Item 7 — int8 vectors.**~~ **LANDED (2026-11-02 — `#195`.)** Store chunk vectors as
      int8, a quarter of today's size, with ranking effectively unchanged. See
      Item 7.
- [x] <a id="8"></a> ~~**Item 8 — embedding-model bake-off.**~~ **LANDED (2026-11-02 — `#196`.)** Can a
      ternary BitNet embedder replace nomic on the Deck? See Item 8.
- [x] <a id="9"></a> ~~**Item 9 — vector scan speed.**~~ **LANDED (2026-11-02 — `#197`.)** A query's vector
      scan looked like ~160 ms of single-core arithmetic; measure ark's own,
      then parallelize and two-pass. See Item 9.
- [x] <a id="10"></a> ~~**Item 10 — index durability: no per-commit syncs.**~~ **LANDED (2026-11-02 — `#201`.)**
      `NoSync`, a synced shutdown, and automatic rebuild after a crash. See Item 10.
- [x] <a id="11"></a> ~~**Item 11 — an index in another format says what to do.**~~ **LANDED (2026-11-03 — `#205`.)** `/mini-spec`, with microfts2. See Item 11.
- [x] <a id="12"></a> ~~**Item 12 — each search argument is a required phrase.**~~ **LANDED (2026-11-03 — `#206`.)** `/mini-spec`. See Item 12.
- [x] <a id="13"></a> ~~**Item 13 — stacked rows from `/search/grouped` narrow the results.**~~ **LANDED (2026-11-04 — `#209`.)**
      `/mini-spec`. See Item 13.
- [x] <a id="14"></a> ~~**Item 14 — a file record has one name.**~~ **LANDED (2026-11-04 — `#213`.)**
      `/mini-spec`, in microfts2 then ark. See Item 14.
- [x] <a id="15"></a> ~~**Item 15 — drop the F record's token bag.**~~ **LANDED (2026-11-04 — `#218`.)**
      `/mini-spec`, in microfts2 then ark. Never read; 94.7% of F. See Item 15.
- [x] <a id="16"></a> ~~**Item 16 — postings carry the counts; chunks carry no lists.**~~ **LANDED (2026-11-05 — `#219`.)** `/mini-spec`, a microfts2 redesign. See Item 16.
- [x] <a id="17"></a> ~~**Item 17 — minified and generated files.**~~ **DROPPED (Bill, 2026-11-05.)**
      Re-measured after Item 16: they cost under 0.5% of the index. See
      Item 17.
- [x] <a id="18"></a> ~~**Item 18 — page fill.**~~ **LANDED (2026-11-05 — `#220`.)** microfts2's bucket is
      27% full: about 344 MB of empty page space, 43% of the file. See Item 18.
- [x] <a id="19"></a> ~~**Item 19 — ordered id keys.**~~ **LANDED (2026-11-05 — `#221`.)** Keys holding a
      chunkid or fileid use an order-preserving varint, so new records append
      instead of splitting pages. Split from Item 18. See Item 18's "ongoing
      cause" and "encoding" paragraphs.

<a id="problem"></a>
## The problem

Found 2026-11-02: with `auto_compact = true`, startup spent 62 s (process start
11:59:03, the compaction line 12:00:05) copying 1.5 GB through `bbolt.Compact`,
found the copy only 2.3% smaller, and discarded it under R2090's 5% rule. The
copy is all-or-nothing because the file is: every record is copied to learn
whether any space can be won. That was cheap under LMDB, where compaction was
fast and the index much smaller.

Compaction is opt-in (R2085, R2125), so a default install does not pay this.
The question the split raises is wider than startup, though.

<a id="model"></a>
## Why the vectors first

These are reasons, not measurements; nothing here has been timed.

- **They are already eventually consistent.** A vector is computed after its
  chunk is stored, by a later pass, and search tolerates a chunk with no vector
  yet. Nothing requires one transaction to commit a chunk and its vector
  together, so a separate file loses no guarantee ark relies on today. A vector
  orphaned by a deleted file is a sweep's job, as a missing one already is.
- **They churn.** Every re-embed pass rewrites them, which is what fragments a
  file, so separating them keeps the churn where it can be compacted or simply
  rebuilt.
- **bbolt allows one writer per file.** Today an embedding pass's write
  transaction and an indexing write exclude each other. Two files means two
  writers. Whether that contention matters is unmeasured; a goroutine dump
  during a busy embed would say.
- **Rebuilding vectors becomes deleting a file**, without touching the FTS index.

What it costs: `EC` is keyed by chunk id, which microfts2's `C` records own, so
references cross files; a second open, close and lock; the write actor
([architecture.md](../../specs/architecture.md)) owning two transactions; and
updates to [record-formats.md](../../specs/record-formats.md), `ark status -db`,
and `ark rebuild`.

## Parts

**Item 1.** Move the vector records into a file of their own. To settle in
design: which buckets move (the four `E*` vector classes for certain; whether
the recall and tag-total records follow), how the write actor serialises
writes to two files, how orphans are swept, how `ark rebuild` and
`ark status -db` see two files, and the migration of an existing index.

**Item 2.** Incremental compaction. bbolt has no API for it, and never
shrinks its file: it truncates only to grow (`db.go`, and `bolt_windows.go`
for the mmap size), and the meta page's high-water mark never decreases.
`bbolt.Compact`'s `txMaxSize` only splits the copy into several commits; it is
still a full copy.

A partial trick exists, read from bbolt v1.4.3's source on 2026-11-02 and not
tried. The default freelist (`FreelistArrayType`, `db.go:1356`) allocates the
*lowest* contiguous free run (`internal/freelist/array.go`, `Allocate`), and
bbolt is copy-on-write, so rewriting a key moves its leaf and branch path into
the lowest free pages. Rewriting the records that sit in high pages, a little
at a time in small transactions while serving, would therefore pack the live
data toward the front of the file. It cannot shrink the file, since nothing
lowers the high-water mark; that would mean editing the meta pages and freelist
by hand while the file is closed. The hashmap freelist does not allocate
lowest-first, so the trick depends on the array type.

**The trick, tried 2026-11-04 (#216's probe)** on a copy of
`~/.ark/index.db.pre213` (324,248 pages of 4 KB, 55,021 free), by a `measurer`
(`~/storage-probe-20261104/pack/`): every key of both buckets rewritten with
its own value, 2,000 keys a transaction, array freelist, twice.

| | before | after pass 1 | after pass 2 |
|---|---|---|---|
| highest live page | 311,321 | 313,299 | 277,688 |
| free pages in the top 10% | 25,939 of 32,424 | 29,892 | 32,424 (all) |
| free pages in all | 55,021 | 54,929 | 54,929 |
| file size | 1,344,901,120 | unchanged | unchanged |

Passes took 9.9 s and 5.9 s (992 transactions each). So the packing works
but needed a second pass: after it, the top 46,560 pages (about 182 MB, 14% of
the file) hold no live data. The first pass moved the highest live page *up*;
a likely reason, not measured, is that a transaction cannot reuse pages it
freed itself until it commits, so early batches had to extend into the tail.
It frees no space (the free total is unchanged, as rewriting only moves data)
and cannot shrink the file: getting the tail back means lowering bbolt's
high-water mark in the meta page and truncating while closed. A full
compaction copy would bring the file to about 1.10 GB, all 215 MB of free
pages, not just the tail. Method notes: `tx.Page` describes nothing on a
read-only open (the freelist is not loaded), so the page maps came from a
read-write open with nothing committed; overflow continuation pages were
classified by the probe from each page's overflow count; pass 1 skipped 1,762
empty-value keys in `ark`, which pass 2 rewrote.

**Is fragmentation what grows the file?** (measured the same day,
`~/storage-probe-20261104/pack/hist/`). bbolt's array freelist gives each
write a contiguous run, so if free pages lay in runs shorter than the values
being written, the file would grow despite 55,021 free pages; packing would
then delay growth (Bill's suggestion: pack early and often, and compaction is
seldom needed). The histograms do not support that for this index. Before
packing, 53,173 of the 55,021 free pages (97%) were in runs of 2 or more, and
the median overflow chain is 2 pages (30,436 of 42,196 chains); single free
pages, which no chain can use, were 1,848. Long chains are the only place runs
could be short: 1,012 chains of 17 to 445 pages (the long posting lists and
large `F` records), against 616 free runs of 17 or more pages already there
(38,622 pages, among them a 12,926-page run at the tail). Packing does
consolidate (5,095 runs become 398, the longest 46,559 pages), but nothing here
shows short runs were driving growth. That moves the weight to the other two
candidates, pinned pages (the `ark status --db` bbolt counters, R3816) and the
volume of rewrites (the growth sample).

**Packing then truncating: it works** (measured the same day,
`~/storage-probe-20261104/trunc/`, on a copy). bbolt rebuilds its freelist at
open, by scanning reachable pages, when the meta page's `freelist` is
`PgidNoFreelist` (`0xffffffffffffffff`; `db.go` `loadFreelist`), so shrinking
needs no freelist surgery: pack (two passes), set the current meta's `freelist`
to `PgidNoFreelist` and its `pgid` to the highest live page plus one,
recompute its checksum (FNV-64a over the meta's first 56 bytes), truncate,
then open read-write and commit once so bbolt persists a fresh freelist and
writes the other meta slot. Result: 1,344,901,120 bytes to 1,137,414,144
(207.5 MB, 15.4%); every one of 1,982,209 keys and values identical by
per-bucket SHA-256 after a read-write open and again after a read-only one;
`tx.Check()` 0 errors. Pack 7.2 s, meta edit 0.17 s, truncate 0.01 s, open
and commit 0.30 s: about 8 s, against 62 s for the full copy. A full copy
would reach about 1.10 GB, since the 8,461 free pages left inside the packed
region (about 33 MB) stay.

Before this touches a real index: the probe truncated before the commit that
rewrites the second meta slot, so a crash between the two leaves a slot
describing the old, longer file. The safe order is edit, open and commit (bbolt
accepts a file longer than its high-water mark), then truncate, so the
truncation comes last, with both slots agreeing. And it writes bbolt's meta
layout by hand, so it must refuse any bbolt version other than the one it was
written against (v1.4.3).

**Landed as #216 (2026-11-04).** `CompactDB` packs and truncates in place in
that safe order, behind a guard on the bbolt version, and falls back to the
copy otherwise; the threshold is 5% and the passes adaptive (DECIDED below).
The behavior now lives in `specs/serve-compact.md` (R3818-R3823). One finding
from its fire alarms: on a small test file, truncating before the commit and
then losing the newest meta still opened cleanly, because the older slot's tree
also lay below the cut. The hazard needs a tree with live pages above the cut
in the older slot, which a small fixture does not produce, so the order is
pinned by a trace of the steps rather than by a crash test.

**Why the file regrows after a copy-compaction** (found 2026-11-04 by #215's
samples). Every copy-compacted start that day regrew quickly: 14:53, 1.2 GB
compacted to 1.0 GB, then 1,361,100,800 bytes by 14:55; 16:25, 1.3 GB to 1.0
GB, then 1,146,019,840 by 16:31 and 1,186,631,680 by 17:00; after which the
size held flat (the 90-minute sample, 14:55 to 16:24, never moved). The
control: the 17:01 start skipped compaction (8.4% free, under 15%) and in four
minutes of 1 s samples through the same startup work the file did not grow at
all. The Nov 2 readings (+219 MB within 19 minutes of one compaction, about
+200 MB within 2 of another) are the same shape. And with `auto_compact` on,
each start finds the regrown file 17 to 20% free and copies again, a loop.

**A candidate cause, only partly supported.** `bbolt.Compact` sets
`b.FillPercent = 1.0` (bbolt v1.4.3 `compact.go:61`), writing leaves full,
while ordinary writes split a full leaf at `DefaultFillPercent` 0.5, so writes
after a copy split leaves and add pages. Tested the same day
(`~/storage-probe-20261104/regrow/`): the same 12,000 writes (10,000 rewrites
of existing keys, 2,000 inserts, 60 transactions, seed 20261104) on three
copies raised the high-water mark of the copy-compacted one by 2,573 pages
(10.5 MB) and of the packed-and-truncated and the untouched ones by none. The
direction fits; the size does not: the live regrowth was 61 MB in five minutes
(16:25) and 276 MB in seventy seconds (14:53, the start after the crashed one),
so either startup writes far more than the log shows or something else grows
the file too. Still open. That probe's page-type counts and leaf-fill figures
are not usable: it reports 50,343 leaves for the untouched file, which the
earlier page map counted at 156,112, and 148,018 after only 12,000 writes, so
its overflow classification went wrong; its file sizes and high-water marks
stand. What it does support for #216: pack-and-truncate's file did not grow
under the workload at all.

**The first live pack-and-truncate regrew too** (2026-11-04, 20:18, the start
after #218's migration). 22.8% free, three passes in 41 s, 1.2 GB to 974.9 MB;
two minutes later the file was 1,309,396,992 bytes, with 265.7 MB of it free
pages and 765 pending (`ark status --db`). So the regrowth is not the copy's
full leaves alone: pages freed during startup could not be reused while the
startup writes ran, and new ones were taken at the end instead. That fits the
pinned-pages candidate (a read transaction held across the startup writes) and
is the next thing to measure here.

What incremental compaction would buy is mostly disk space: free pages inside
the file are reused anyway. With the vectors in their own file, "compact" for
that file can simply be "rebuild", which may make this item unnecessary.

**Item 3.** A profiling pass over the index, measurement first. From
`ark status -db` on 2026-11-02 (values only, keys are small):

| bucket | values | lever to measure |
|---|---|---|
| `EC` chunk-embeds | 447 MB over 154,375 records, about 2.9 KB each | apparently float32 at 768 dims; int8 quantization is a quarter of that, and nomic-embed v1.5 is Matryoshka-trained, so truncation to 512 or 256 dims is possible. Cost: recall, to be measured on real queries. |
| `C` chunks | 326 MB | how well chunk values compress, and at what read cost |
| `T` trigrams | 158 MB | posting-list encoding |
| `F` files | 114 MB over 9,804 records, about 11.6 KB each | large for per-file metadata; first find out what it holds |

**Quantizing the vectors, and what to compare.** Two kinds of "ternary" turn
up when this is researched, and only one of them saves storage. Ternary
*weights* (BitNet-style models, and the ternary-weight embedding models built
on them) make the model smaller and faster to run, but still emit float
vectors, so `EC` would not shrink; their benefit would be cheaper embedding
passes, a separate question, and adopting one means re-embedding the corpus.
Ternary *vectors* quantize the output, and can be applied to the vectors ark
already has. The offline comparison, using stored chunk vectors as stand-in
queries so no model runs: top-20 agreement with float32 for int8 (768 bytes),
int8 at 512 dimensions (Matryoshka), ternary (2 bits a dimension, 192 bytes),
and binary (96 bytes). Bill raised ternary on 2026-11-02, from a Gemini
survey; the survey mixed weight and vector quantization, and its figures are
not evidence here.

**Measured 2026-11-02** on a copy of the index: 152,777 vectors (3,072-byte
`EC` values, little-endian float32, stored unnormalized with norms 12.6 to
24.1, harmless since ark scores by cosine; plus 1,654 empty values, the
tag-only sentinel), 100 stored vectors as queries with seed 20261102, each
scheme's top-K compared with float32 cosine's. Probe source:
`~/storage-probe-20261102/quant/`.

| scheme (cosine-corrected) | bytes | recall@10 mean / min | float top-1 in top-10 |
|---------------------------|-------|----------------------|-----------------------|
| int8                      | 768   | 0.994 / 0.90         | 100%                  |
| int8, first 512 dims      | 512   | 0.843 / 0.50         | 100%                  |
| ternary, float query      | 192   | 0.791 / 0.50         | 100%                  |
| ternary, both quantized   | 192   | 0.728 / 0.30         | 99%                   |
| binary, float query       | 96    | 0.692 / 0.30         | 97%                   |
| binary, both quantized    | 96    | 0.569 / 0.10         | 97%                   |

- **int8 is effectively lossless**, provided the score divides by the stored
  quantized vector's norm; a literal dot over int8 values ranks badly (0.18),
  since each vector's scale differs.
- **Ternary beats binary by about 10 points** with a float query and 16 with
  both sides quantized, for twice binary's bytes; 43% of its values were zero
  at the threshold used (0.7 × mean |x|), which was not tuned.
- **The 512-dimension row is a fair Matryoshka test after all.** It was first
  read as naive, since nomic's procedure applies layer norm before truncating.
  Measured the same day (below): the stored vectors already have near-zero
  mean (|mean|/rms 0.005 on average), so layer norm only rescales them and
  changes no ranking.
- **Caveat on all rows:** the queries are stored chunk vectors, not the short
  search-query embeddings ark's searches use, so real queries may behave
  differently.

**Matryoshka truncation and scan time, measured 2026-11-02** on a copy of the
int8 index (152,844 vectors, 100 queries, seed 20261102; probe in
`~/storage-probe-20261102/mrl/`). Recall@10 against today's ranking: 512 dims
0.85 (worst 0.60), 256 dims 0.74 (0.30), 128 dims 0.63 (0.20), identical with
or without layer norm. Published MTEB averages (61.04 at 256 against 62.28 at
768) do not carry over to exact top-10 agreement, so truncation is not worth
it for storage. A two-pass search, 256 dims for the top 100 rescored at 768,
kept 0.99 (worst 0.70).

One query's scan takes about 158 ms single-threaded through bbolt, 150 ms
from memory: it is bound by arithmetic, not by the database. A 256-dim scan
takes 74 ms. So the two-pass halves the scan at 0.99 recall, and can read the
first 256 values of the stored int8 vector given 4 more bytes for that
prefix's norm; spreading the scan across the Deck's 8 cores is the larger
lever, and the two compose. The probe's loop is not ark's
`SearchChunksMulti`; ark's own per-query cost is the next measurement.

The table is the starting point, not the result: each lever needs its own
measurement of bytes saved and of query time before and after. Each row is a
precise question, so the counting can be delegated (one `measurer` per
question); what the numbers mean is decided here.

**The first measurement: how fast the file grows after a compaction.** Two
readings on 2026-11-02 suggest it gives the space back quickly. The size
formatter uses binary units, so "1.5 GB" is at most 1.664 × 10⁹ bytes; the
12:00:05 compaction left the file about there, and at 12:19 it was
1,883,201,536 bytes, at least 219 MB more after 19 minutes of light use. After
the 12:47:51 compaction it was 1,670,377,472 bytes by 12:49:41.

The hour after that compaction was sampled (12:54 to 13:54, every 2 minutes,
`.scratch/storage-probe/growth-20261102.tsv`): one step of 23.5 MB in the first
interval, alongside 16 file events, then **no growth at all** for 58 minutes
and 20 more events, the free pages absorbing every write. So the file does not
creep under light load. That hour was nearly idle, though (32 chat-log events
in all), so it did not test the busy append cycle below. Both jumps seen so far
followed a startup or heavy work (reconcile, embedding passes, rebuilt
bundles): growth looks bursty, not steady. The next sample should cover a busy
working session, starting at a restart.

Bill named the likely driver (2026-11-02): a constant cycle in which Claude
appends lines to its JSONL chat logs, ark gets a file event, and ark updates
the index for that file. It runs all the time, about 12,900 `watch: file
changed` lines in the current log. Two unproven explanations for why it would
grow the file rather than reuse pages:

- **Pinned pages.** bbolt cannot reuse a page freed by a write while any read
  transaction older than that write is open. The operation snapshots
  ([architecture.md](../../specs/architecture.md)) are read transactions; a
  long-lived one makes every write in the meantime allocate at the end of the
  file. bbolt's `Stats().OpenTxN` and the freelist's pending count would say,
  and neither is exposed by ark today.
- **Large rewrites per append.** If a file's record grows with its chunk
  count, each append to a long chat log rewrites a large value. `F` averages
  11.6 KB per file, and chat logs are the longest files ark indexes.

The time series (file size and watcher events, sampled through an hour) and an
offline look at a copy of the file (free pages, the largest `F` values) come
first; the probe and its reasons are in `.scratch/storage-probe/`.

**Measured on a copy, 2026-11-02** (txid 11880, about seven minutes after the
12:47:51 compaction; probe sources in `~/storage-probe-20261102/`, outside the
repo):

- **Free pages: 25,692 of 407,807 (6.3%, 105 MB)** already. Free and pending
  could not be told apart from outside.
- **Page fill.** `ark` allocates 716 MB of pages for 545 MB in use (76%); `fts`
  841 MB for 704 MB (84%). Nearly half of all pages (184,612) are leaf
  overflow pages.
- **The vectors fit 4 KB pages badly.** The `E` prefixes hold 172,694 values
  averaging 3,043 bytes. None exceeds a page alone, but a leaf holding two of
  them spills into an overflow page, so they occupy about 8 KB per 6 KB of
  data. That is the 76%. A smaller vector encoding (Item 3's quantization)
  would pack several per page and win on both counts.
- **The largest `F` records are minified JavaScript, not chat logs.** 0 of the
  top 20 are `.jsonl`. They are ark's own build outputs, each indexed twice
  (`markdown-editor/dist/ark-markdown-editor.js` and its `cache/html/` copy,
  1.78 MB each; `pdf-chunk-element.worker.js` and its copy, 1.07 MB each),
  and eight saved web pages under `bill/GitHubListings/`, each carrying the
  same `main.js` (1.28 MB) and `vendor.js` (732 KB). A build rewrites the dist
  copies, and a rewrite of one of these rewrites a 1.8 MB `F` value plus its
  chunks.
- **Chat logs:** 2,958 of 9,806 `F` records, 39.5 MB together (about 13 KB
  each). Not measured: the `F` size of the few live session logs that are
  appended every few seconds.

Compaction's own memory use belongs with this item. Startup compaction copied
the database in one bbolt write transaction (`txMaxSize` 0), whose dirty pages
stay in the Go heap until commit; bbolt's own comment on `Compact` warns that
this runs out of memory on large datasets. Bounded to 64 MB per transaction on
2026-11-02. The peak before and after was not measured.

**Measured 2026-11-04 (#215)** on `~/.ark/index.db.pre213` (Bill's index
just before #213, whose `C`, `T` and `W` records are byte-identical to the
live ones), opened read-only by two `measurer` probes in
`~/storage-probe-20261104/` (outside the repo):

- **`T` and `W` postings are already sorted.** All 204,510 `T` lists and
  921,271 `W` lists are strictly ascending, with no duplicates, so delta
  coding needs no sort. `T`: 169.1 MB for 57,556,003 ids, 63.6 MB delta-coded
  as uvarint gaps (0.38). `W`: 32.7 MB for 11,127,434 ids, 16.3 MB (0.50). The
  bytes sit in long lists: `T` lists over 1,000 ids are 5,984 of 204,510 and
  hold 88% of its bytes, coding at 0.36.
- **`C` records** (220,210, all parsed): 348.3 MB, of which trigrams 230.6 MB,
  tokens 103.2 MB, the rest (hash, length, attrs, fileids) 14.5 MB. flate
  level 6: 225.4 MB per value (0.65), 210.2 MB in blocks of 64, 208.9 MB in
  blocks of 256 (0.60). Decompressing one value: median 17 µs, p99 93 µs
  (GOMAXPROCS 8).
- **Every posting is stored twice.** The `C` trigram entries number
  57,556,003 and the `C` token entries 11,127,434, exactly the `T` and `W` id
  counts: each (chunk, trigram) pair is held forward in `C` and inverted in
  `T`. Observed, not yet weighed: what the forward copy is read for, and
  whether its trigrams are sorted (delta-codable like the postings), are the
  next questions.
- **The common trigrams hold most of `T`.** Of 204,510 trigrams, the 128
  commonest hold 16.4% of all postings, the top 1,000 55.4%, the top 6,000
  88.4% (`~/storage-probe-20261104/top128/`). The commonest, `" th"`, is in
  160,791 chunks, 73% of all 220,210. Not measured, a lever to weigh: a list
  covering most chunks is cheaper as a bitmap over the chunk ids (220,210 bits,
  about 27 KB) or as the complement it is absent from, than as varints; and
  such a trigram barely narrows a search.
- **Trigrams by rank (Bill's idea, 2026-11-04).** Rank = position by posting
  count, commonest first, stored as a uvarint in place of the fixed 3 bytes.
  Over the 57,556,003 `C` trigram entries (`~/storage-probe-20261104/rank/`):
  the 3-byte fields are 172.7 MB today, 108.0 MB as plain ranks (9.4 M take 1
  byte, 45.7 M 2 bytes, 2.4 M 3 bytes, none more), and 62.9 MB with each
  chunk's entries sorted by rank and delta-coded (52.3 M one-byte gaps). The
  whole trigram section: 230.6 MB, 166.0 MB, 120.8 MB. Today's per-chunk order
  is not sorted (296 of 220,210 chunks happen to be), so the sorted form sorts
  at write time. What is left is the count varints, 57.6 MB and unchanged by
  either form; most counts are likely 1 (not measured). Every trigram in a `C`
  record has its `T` record. Bill's scheme for applying it: assign ranks right
  after a compaction, which copies every record anyway, mapping the old
  encoding to the new; the first assignment can use the existing trigram order
  and is never larger than today, since 204,510 trigrams fit a 3-byte uvarint.
  A microfts2 format change, with a stored trigram-to-rank table (about 1 MB).
- **Does a chunk need its trigram list at all? (Bill, 2026-11-04.)** Each
  trigram's `T` record already lists its chunks. Read from microfts2's code,
  the chunk's own list has three readers and two jobs. *Removal*
  (`dropChunk`): an orphaned chunk's id must come out of each `T` list it is
  in, and the chunk's list is how microfts2 knows which; the file may be gone,
  so the list cannot be regenerated. *Counts* (`collectCandidates`,
  `ScoreFile`): each candidate gets a trigram → count map for the score
  function. Only `scoreDensity` and `ScoreBM25` use counts; `scoreCoverage`
  (the default) and `fuzzyTermScore` need presence alone, which the `T`
  walk that finds the candidates already knows. So the list could go:
  presence from the postings, counts carried in the postings (a gap varint
  whose low bit says a count follows, so a count of 1 costs nothing), and
  removal by lazy deletion (a set of dead chunk ids filtered at query time,
  dropped from a list whenever it is rewritten anyway, as `applyPostings`
  already filters removed ids, or by one `T` scan per removal batch). It
  would also spare search decoding each candidate's whole `C` record. Saving:
  the 172.7 MB of 3-byte trigram fields, with the 57.6 MB of counts moving
  into `T`; the same question applies to `C`'s token list (103 MB) and `W`. A
  microfts2 format change of some size: lazy deletion, a posting encoding with
  counts, and a scoring path that reads no `C` trigrams.
  **Measured the same day** (`~/storage-probe-20261104/counts/`, chunks walked
  in ascending id so each posting's gap comes out exactly; its delta-only total
  matches the posting measurer's to the byte). A trigram's count in a chunk is
  1 for 69.7% of the 57,556,003 entries, 2 for 15.7%, 3 for 5.7%, 4 to 7 for
  6.1%, 8 or more for 2.7%; a token's count is 1 for 82.7%. `T` with counts:
  every count as a varint after its gap, 121.2 MB; a gap whose low bit says a
  count follows, the count only when above 1, 83.8 MB; gaps alone 63.6 MB;
  today 169.1 MB. So trigram storage as a whole would go from 399.7 MB today
  (`T` 169.1, `C` trigram lists 230.6) to 83.8 MB, against 184.4 MB for the
  rank encoding with delta postings.

  **The token side, measured the same day** (`~/storage-probe-20261104/tokens/`;
  its `W` delta-only total matches the posting measurer's to the byte). A
  chunk's token list has four readers and none needs the token as a string:
  removal hashes each token to find its `W` list (`dropChunk`); orphaning
  subtracts the counts from the corpus total BM25 uses (`cascadeOrphan`);
  appends keep the file's token bag current (`dropOccurrenceInline`,
  `appendPrepared`); and scoring takes `len(crec.Tokens)`, the distinct-token
  count, as the chunk's length. So each chunk could carry two numbers: 103.2
  MB of lists today (91.8 MB of it token strings) against 0.5 MB.
  `W` with counts in the postings (a has-count bit, the count only above 1):
  19.1 MB, against 32.7 MB today and 16.3 MB for gaps alone.

  **The F record's token bag is never read.** It is written when a file is
  indexed, kept current on every append, and built for the overlay, but its
  only readers are those writers; nothing ranks or filters by it, though
  microfts2's `storage.md` lists it for "File-level ranking, pre-filtering". It
  is 113.8 MB of F's 120.2 MB (94.7% of every record), so without it F is about
  6.3 MB, and every append to a chat log rewrites its file's bag. A second
  designed-and-never-used structure, like the name list #213 removed.

  **Together:** trigrams 399.7 MB today against 83.8 MB, tokens 249.7 MB
  against 19.6 MB, so 649.4 MB against 103.4 MB: about 546 MB of the index's
  roughly 1.1 GB of key and value data, more than the vectors (Item 1, about
  500 MB). The F bag can go on its own, a small format change; the rest is one
  microfts2 redesign (no per-chunk lists, counts in the postings, lazy
  deletion).
- **Memory, live server at one minute up** (2026-11-04 14:55, the
  post-#213 binary): 303 MB resident, 128 MB anonymous and 175 MB
  file-backed; `index.db` mapped at 2 GB with 112 MB resident, all clean (so
  reclaimable). One minute is too early to stand for the working set; a
  reading after a busy hour is still owed.
- **Seen on the way, unexplained:** the first start of that binary (14:35)
  died about 15 seconds in, right after its first reconcile, with no shutdown
  line in the log; its stderr went to `/dev/null`, so a panic would not have
  shown. The second start (14:54) is healthy, its stderr captured to
  `/tmp/ark-serve-stderr.log`. The first reconcile was the one that removed
  the 29 formerly missing files in a batch.

**The savings check landed 2026-11-02** (`specs/serve-compact.md`, R3744 to
R3748, retiring R2090's after-the-fact 5% rule). Startup compaction now reads
the freelist first and copies only when free pages are at least 15% of the
file, logging the estimate either way and the actual saving when it copies.
The estimate is a lower bound (it cannot see leaves that writes have split to
half full), and the logged pairs are how to learn by how much.

**Item 4.** The storage engine. Bill is not attached to bbolt (2026-11-02) and
raised SQLite as possibly better on RAM. Nothing is measured; these are the
considerations to test:

- **It has what bbolt lacks.** `auto_vacuum=INCREMENTAL` with
  `PRAGMA incremental_vacuum(N)` returns free pages in small steps while
  serving (Item 2 as a built-in), and `VACUUM INTO` is the full copy.
- **Memory is bounded by configuration, not file size.** SQLite reads through a
  page cache of a set size; bbolt maps the whole file. Mapped pages are clean
  and reclaimable, so how much of bbolt's footprint is real pressure is itself
  a measurement (anonymous against file-backed RSS on the Deck).
- **It does not cure a pinned-page pattern.** In WAL mode a long-lived reader
  stalls checkpointing and the WAL grows instead. If Item 3 finds the growth
  comes from how ark holds read transactions, that moves with us to any
  engine, so Item 3 comes first.
- **CGO-free stays possible** with `modernc.org/sqlite` (pure Go, slower than
  the cgo build), which keeps the single static binary and Windows builds.
- **The cost is large.** microfts2's trigram index is built directly on bbolt,
  and the LMDB to bbolt move only finished at v0.5.0. SQLite's FTS5 has a
  trigram tokenizer, which could take over part of microfts2's work rather
  than merely host it; that changes what microfts2 is, and is Bill's call.

**Item 5.** Minified and generated files. Trigrams over minified JavaScript
are useless (Bill, 2026-11-02): nobody searches a bundle, and each one costs a
large `F` record, many chunks and their postings. Bill's direction: detect
them, and add each to an exclude list in its source as it is found.

A candidate signal, measured 2026-11-02 over the 674 indexed `.js`, `.css` and
`.json` files: the share of a file's bytes that sit in lines longer than 500
characters (probe output in `~/storage-probe-20261102/longlines.tsv`).

| share | files | bytes |
|---|---|---|
| ≥ 0.9 | 197 | 36.0 MB |
| 0.5 to 0.9 | 18 | 6.6 MB |
| 0.1 to 0.5 | 13 | 12.4 MB |
| < 0.1 | 446 | 2.8 MB |

The top band is 153 `.js`, 34 `.css` and 10 `.json`: 152 are the saved
GitHub job pages' assets (`bill/GitHubListings/*_files/`), most of the rest are
copies of the same `html/` bundles in a dozen trees (`.ui`, `.ui-bak`, `cache`,
`install`, `TMP`, `site`, `demo`), plus single-line JSON data under
job-tracker storage and SBOMs inside a Python `.venv`. What the signal misses
matters as much: ark's own esbuild bundles (`ark-markdown-editor.js`,
`pdf-chunk-element.worker.js`, `luhmann-terminal-element.js`, each indexed
twice, in `dist/` and `cache/html/`) score only 0.12 to 0.24, because esbuild's
output is not minified. They are generated, not minified, and line length
cannot see that.

To settle in design: the threshold; whether single-line JSON data counts
(probably not, it is data a person may search); exempting `.jsonl`, whose long
lines are the chat-log format; whether a detected file is skipped with a `U`
record (reason `minified`, so it stays visible in `ark files --unresolved`)
or indexed and flagged; whether ark appends the exclude itself or proposes it
for a person to accept; and what catches generated-but-readable bundles
(build directories such as `dist/` and `cache/`, a `sourceMappingURL` trailer,
or a duplicate-content check, since every one of them appears twice).

**Proposals are comments in `ark.toml`** (decided below). ark writes each
proposed exclude as a commented-out line in the source it belongs to, and a
person accepts it by uncommenting. That needs one thing first: today ark cannot
write `ark.toml` without deleting its comments. `Config.SaveConfig`
(`config.go`) re-encodes the whole struct with `toml.NewEncoder` and replaces
the file, and every config write goes through it (five call sites, including
adding a source). So the first `ark config` change after a proposal would erase
it, and erase anything a person wrote there. The prerequisite is a lossless
`ark.toml` writer in the simple-dom style: model only what ark edits (top-level
keys, `[[source]]` tables and their keys) and re-emit every other byte as it
was, comments included.

**Landed as #217 (2026-11-04).** The writer is a merge into the file's text, and its behavior now lives in `specs/config-save.md` (R3824-R3833). Detection and the proposals are Item 17.

**Item 6.** The compaction savings check: startup compaction reads the
freelist first and copies only when free pages are at least 15% of the file,
logging the estimate either way and the actual saving when it copies. Grew out
of Item 3's finding that the copy cost a minute and usually won little. Its
behaviour lives in `specs/serve-compact.md`.

**Item 7.** int8 vectors. Item 3's measurement found int8 effectively lossless
(recall@10 0.994 against float32, worst query 0.90) at a quarter of the bytes:
768 a vector instead of 3,072, so the chunk vectors drop from about 447 MB to
about 115 MB and pack five to a 4 KB page instead of wasting a quarter of each.
Bill wants to see the saving (2026-11-02).

What the measurement fixed about the encoding: the score must divide by each
stored vector's own norm. A plain dot product over int8 values ranked badly
(recall 0.18), because each vector's scale differs. So a stored vector carries
its quantized values and enough to recover its norm.

**Landed and measured on the live index, 2026-11-02.** The first restart's
conversion turned 152,827 vectors from 447.7 MB into 113.2 MB in 13 seconds;
the savings check that start found 9.7% free and skipped the copy. The second
restart's check found 27.4% free and compacted: 1.6 GB to 1023 MB, an actual
saving of 38.3%, so the free-page estimate ran 11 points under, as a lower
bound should. The index went from 1.8 GB that morning to 1.0 GB. The format is
in `specs/record-formats.md`; the migration is
`specs/migrations/complete/021-ec-int8.md`.

The existing vectors can be converted in place, with no re-embedding: int8 is
computed from the float32 already stored. To settle in design: whether the
smaller vector classes (`ED`, `EF`, `EV`, about 54 MB together) convert too or
only `EC`; how the conversion runs on an existing index (a migration at
startup, or as records are next written); and how a reader tells the two
encodings apart while both exist.

**Item 8.** An embedding-model bake-off, started 2026-11-02 at Bill's request:
how possible is it to replace nomic-embed-text-v1.5 (137M parameters, Q8_0,
146 MB) with Microsoft's ternary BitNet embedders
(`microsoft/bitnet-embedding-270m` and `-0.6b`, 2026, MIT, 32K context,
ternary weights trained in, output vectors trained to survive 2-bit
quantization). Their published speedups compare each model with its own FP16
version, and even the 270m has twice nomic's parameters, so whether either
beats nomic on the Deck is unknown. The speedup needs Microsoft's `bitnet.cpp`
fork and its `I2_S` weights; ark runs mainline llama.cpp through yzma, so
adoption would mean shipping a second llama.cpp build. First question:
feasibility and throughput on the Deck, nomic and BitNet in the same binary.
Second: retrieval quality on ark's own queries. The rig and its reasons are in
`.scratch/embed-bakeoff/`.

**Measured on the Deck, 2026-11-02**, all three models in one build of
Microsoft's fork (`llama-bench --embeddings 1`, 8 threads, batch and
micro-batch 2,048, five runs, a quiet machine), tokens per second:

|                   | 128      | 512      | 2,048    | file    |
|-------------------|----------|----------|----------|---------|
| nomic Q8_0 (137M) | 453 ± 68 | 622 ± 55 | 445 ± 17 | 139 MiB |
| BitNet 270m       | 303 ± 40 | 328 ± 8  | 254 ± 22 | 350 MiB |
| BitNet 0.6b       | 180 ± 37 | 181 ± 7  | 119 ± 11 | 408 MiB |

nomic is about 1.8 times as fast as the 270m and about 3 times the 0.6b. The
ternary weights make BitNet faster than its own FP16 version, as published,
but it remains a model two to four times nomic's size, and nomic's Q8_0 is
already cheap. With larger files and 200 to 270 MB more RAM while loaded,
BitNet loses on speed, size and memory on this machine. What it keeps is output
trained to survive 2-bit storage, worth at most about 90 MB of vectors here.
The quality comparison (question 3) was not run, since it could only matter
if it overturned all of that.

**Item 9.** Vector scan speed. The Matryoshka probe (Item 3) timed one query's
scan over every chunk vector at about 158 ms single-threaded, nearly all of it
arithmetic (150 ms from memory, so bbolt traversal is about 8 ms), on one of
the Deck's 8 cores. That was the probe's loop, not ark's. First measure ark's
own `SearchChunksMulti` on the live server: wall time of `ark search -about`
queries, and a CPU profile (`ark status --cpu`) splitting query embedding from
the scan. Then the levers, in the order the numbers favour: spreading the
scan across cores, and a two-pass scan that reads the first 256 int8 values
for the top 100 and rescores those at 768 (0.99 recall@10 measured, half the
arithmetic, 4 more bytes a vector for the prefix's norm).

**Measured on the live server, 2026-11-02:** a warm `ark search -about` took
270 to 320 ms end to end. A 20-second CPU profile (`ark status --cpu`) over 56
such searches put about 155 ms of each in the `ViewChunkEmbeddings` walk, 142
ms of it in `cosineFromBytes` and about 11 ms in bbolt traversal; embedding the
query took about 13 ms; the remaining ~150 ms was outside the scan (the CLI
process, the proxy, resolving results, GC). The server used 13.35 s of CPU in
the 20 s, two-thirds of one core. So the scan is half of every vector search
and runs on one core of eight. Projected, not measured: across 8 cores it
would take roughly 25 to 30 ms, and the two-pass about half that again.

**The parallel scan landed and was measured live, 2026-11-02** (the same
20-second profile over a loop of `-about` searches). Searches completed in 18
seconds went from 56 to 109, and end-to-end time per search from about 321 ms
to about 165 ms; warm single searches took 158 to 232 ms, against 265 to 308.
But CPU in `cosineFromBytes` per search went from about 142 ms to about 282
ms, and the server used 193% of a core over the 20 seconds against 67%. The
Deck has 4 cores with 2 threads each (`lscpu`), so 8 workers put two on each
core, where each runs at about half speed: wall time fell while CPU time
doubled. Measured with the cap at 4 (the physical cores): about 189 ms per
search, 216 ms of scan CPU, 132% of a core over the 20 seconds; so 4 workers
got about 85% of the speedup for about half the extra CPU. Bill heard no fan
during either run or during startup, so the extra CPU of 8 workers costs
nothing he notices; the cap stays at 8 (Bill, 2026-11-02).

**Item 10.** Index durability. A bbolt commit syncs the file: 17.5 ms per
commit on the Windows test VM and 0.77 to 5.5 ms on the Deck, against 0.04 ms
under `NoSync` (measured 2026-11-02). Indexing one file took several commits,
so a first index on Windows crawled at about half a file a second. The index
is derived data, so it now runs under `NoSync`, syncs on a clean close, and
an `index-state` file lets a crash be detected and the index checked in a
child process and rebuilt if damaged (`specs/index-durability.md`). Still to
do: an actual Windows shutdown with ark running, to confirm the shutdown
signal reaches it (Microsoft documents that a console program that loads
`user32.dll` stops receiving logoff and shutdown events); and timing the
Windows first index again under `NoSync`.

The first live `ark stop` under this change left the state `dirty`. A
controlled run found the cause: the serve loop returned as soon as the
teardown closed the listener (R3446's "return nil"), and a Go program ends
when `main` returns, so `db.Close()` was cut off before it synced. The serve
loop now waits for the teardown's own exit (R3778, retiring R3446), and the
teardown closes the database before the UI and logs each step (R3776, R3777).
Live afterwards: `database synced and closed in 2.306s`, state `clean`. The
startup check took 7.3 s on a cold cache, against 0.45 s warm. Still open: a
file scan still running at shutdown logged "database not open"; draining or
cancelling in-flight scans before the close would tidy that.

**Windows shutdown verified, 2026-11-02**, on windows-gpu: `ark serve` started
from a desktop console (session 1), then Start → Power → Shut down. The log
reads `received terminated, shutting down`, then `database synced and closed in
38ms` and `done in 79ms`, and `index-state` read `clean` after the reboot. So
Go's mapping of Windows' shutdown and close console events to SIGTERM reaches
ark's teardown; the documented `user32.dll` caveat did not apply here. The
same run indexed the 5,664-file test corpus at about 28 files a second under
`NoSync`, against about half a file a second before (a rough reading, not a
clean benchmark). Still to do: a shutdown in the middle of a fresh index (a
large flush against Windows' shutdown time limit), and a clean first-index
timing. Seen in the log, unexplained: a burst of `store … failed: file already
indexed` near the end of the first index.

**Prompt shutdown under load, 2026-11-02.** A Windows shutdown in the middle
of a rebuild took a long time but ended `clean`; the same test on Linux (a
rebuild of the four trees in an isolated `HOME`, SIGTERM mid-flight) exited in
about 100 ms but `dirty`. Its stderr showed why: the close cleared the DB
actor's handle, and a write still finishing posted its completion through it,
a nil dereference that crashed the process mid-shutdown whenever indexing was
busy. The handle is now kept, as `ChanSvc.stop` was designed for (R3780);
`DB.Close` runs once for any number of callers, and a rebuild waits for a
running teardown (R3779). Bill's direction: a shutdown must be prompt and must
never hold up the machine, so queued writes are abandoned and indexed at the
next start. Rerun: exit 107 ms after SIGTERM with 2,006 scans in flight, state
`clean`, index sound.

**Item 11.** An index another ark format wrote. Opening one fails with
microfts2's raw `open microfts2: open db "fts": format version "2", want "3"`
(`microfts2/db.go`, the R721 check), which names no file and gives no remedy.
Measured 2026-11-03 on `windows-gpu`: `_winget-install` upgraded `zot`'s
install over a format-2 index, and the first `ark status` failed this way, so
every upgraded user's first sight of the new ark would be this error. microfts2
returns a typed error carrying both versions, and ark turns it into baby food
naming the index and the remedy, as proposed 2026-11-02 (in the session that
built Item 10, then lost: it was listed as an open thread and never filed):

```
open index C:\Users\zot\.ark\index.db: written by an older ark (format 2, this ark needs 3) — run `ark rebuild`
```

An index newer than the binary (a downgrade) gets "update ark" instead.

DECIDED (Bill, 2026-11-03): message only. A rebuild stays a separate step the
user runs, because it can take a long time and would surprise them; this is
unlike Item 10's damaged index, which cannot be used at all. The spec says so
in `specs/index-durability.md` (*An index in another format*), so the two
cases are not later made to match.

A latent hazard on the remedy's own path, found 2026-11-03 while checking that
`ark rebuild` is safe on a format-2 index (it is): `setupDatabase`
(`cmd/ark/main.go`) deletes the old index with `os.Remove` and ignores the
error, then `microfts2.Create` opens whatever is at the path with
`CreateBucketIfNotExists`. If the delete ever failed (a Windows file lock held
by a process that is not a server, say), Create would keep the old bucket,
reset the ID counters, and stamp format 3 over the old records: an index mixing
both, which no check would catch. Not seen to happen. The repair is to fail the
rebuild when the delete fails, and to have `Create` refuse a path that already
holds an index.

**Item 12.** Bill, 2026-11-03: `ark search -contains` joins its arguments into
one string, so `-contains "format version" 2` (two arguments once the shell
strips the quotes) searches `format version 2` run together. The phrase is
found only when the quotes reach ark inside an argument, as in
`-contains '"format version" 2'`.
Make each separate argument a required phrase, as if double-quoted. First read
the parser for what depends on today's joining.

*Superseded the same day by the decision below; kept because the measurement in
it still holds.* DECIDED (Bill, 2026-11-03), the shape: when the arguments are joined, quote
only the arguments that need it (those holding a space), and escape a literal
`"` inside an argument as `\"`. That needs the query parser to understand
`\"`, and today it does not. Measured 2026-11-03 on microfts2's
`parseQueryTerms` (`db.go`), the one term splitter all six of its search paths
call:

- `"format version" 2` gives `["format version", "2"]`, right.
- `say \"hi\" now` gives `["say", "\"hi\"", "now"]`: the backslashes stay in
  the term.
- `"say \"hi\" now"` gives `["say \", "hi\"", "now\""]`: the escaped quote ends
  the phrase.

DECIDED (Bill, 2026-11-03, superseding the above): do not join at all. Each
argument goes into the term list as it is. Joining and re-splitting does extra
work and loses information, which is the whole defect: an argument's own
boundaries are exactly what the shell already gave us. Today
`parseFilterStack` (`cmd/ark/main.go`) collects `-contains` arguments in a
`[]string`, then `strings.Join`s them into the filter entry's one string, which
microfts2 splits again with `parseQueryTerms`. The repair carries the slice
through: the filter entry holds terms, and microfts2 gains a search entry point
that takes terms rather than a query string. `parseQueryTerms` stays for the
paths that really do start from one string (the UI's search box, the server's
search API); whether those want the `\"` escape is a separate question, not
this item's.

DECIDED (Bill, 2026-11-03), two consequences, both confirmed before the
code: a `"` inside an argument is a character to match, so
`-contains '"format version" 2'` now searches for the quotes themselves
(the user must be able to ask to match quotes); and a stacked contains row
works as the primary does, a chunk holding all of the row's terms, where it
used to treat the joined string as one substring, so a phrase row is written
as one argument. Search is not storage; filed
here at Bill's direction, beside Item 11, which it turned up.

**Item 13.** Found 2026-11-03 while extending Item 12 to the UI, and measured
on a server restarted on that day's code (port 33139, the UI's own cookie sent).
A primary `contains` search for `daneel` returns 15 groups. Adding a stacked
`contains` row for a word that exists nowhere (`zzqqxxnotaword`):

- **without a `session` in the body**, which is what the search panel's host
  code (`apps/ark/viewdefs/Ark.Searching.DEFAULT.html`) sends: still 15. The
  row is ignored. The cause is read from the code: `SearchGrouped` builds the
  non-`about` row filters only `if opts.Cache != nil`, and only a named search
  session supplies a cache. The UI's Frictionless session and its cookie are a
  different thing and change nothing (also measured).
- **with `"session": "probe"`**: 4 groups. The row applies, yet four results
  survive that do not contain the word. They are not stale (`ark stale` does
  not list them; unchanged for weeks). The filter keeps a chunk whose text it
  cannot read (R1401), which is the obvious suspect, but why it would fail on
  these four is not known.

So two defects: rows need a cache whether or not a session was named, and
something lets non-matching chunks through when they apply.

LANDED (2026-11-04, #209). The four were chunks shared with a missing file:
moved carves (`carves/trajectory-tool.md`, `carves/traceability.md` in
mini-spec) and a leftover staging copy, still indexed as missing, as any
missing file is until dismissed. The chunk filter read text only through
the chunk's first file, the missing one, so R1401 kept it. Both defects are
now in [chunk-filters.md](../../specs/chunk-filters.md) (R3799, R3800). Item 12's handler
test, which sent a `session` for this reason, now sends none, the way the UI
does.

**Item 14.** Found 2026-11-04 while closing Item 13. microfts2's F record
holds `Names []string`, and the original storage spec (microfts2 `ca0f64d`,
2026-03-14) says why: "names (handles dup files)", identical files sharing one
record under several names. That was never built; deduplication landed at the
chunk instead (a copy gets its own F record, and the shared chunk lists both
file IDs), and the only writer of `Names` is the respelling path, which
replaces `Names[0]`. So every record has one name, and every reader takes
`Names[0]`, which reads as though a list were being ignored.
DECIDED (Bill, 2026-11-04): it becomes a string, `Name`. About 20 sites in
microfts2 and 19 in ark (measured 2026-11-04), plus tests.
~~Proposed: the Go type changes and the on-disk encoding does not, so no
format bump and no rebuild.~~ DECIDED (Bill, 2026-11-04, superseding that
proposal): **the count goes from the record too.** R717's
`[filecount] [name]...` becomes `[name]`. ark has no other users, and a
vestigial field kept for backward compatibility only confuses the next
reader. So microfts2's format version is bumped, and an index in the old
format refuses to open and says what to do (Item 11's machinery). Bill's own
index is converted by a one-off Go program rather than rebuilt, so it keeps its
embeddings: with the server stopped and `index.db` backed up, it rewrites every
F record from the old layout to the new and stamps the new version. It also
deletes every `M` (missing-file) record, whose class symlinks Item 10 retires
(Bill, 2026-11-04). The program is a throwaway in `.scratch/`, deleted once it
has run.

LANDED (2026-11-04, #213). microfts2's format is `"4"`: `FRecord.Name`, the
F record `[chunkerVersion] [name]` with no count, and `Open` refusing `"3"`
(its migration `complete/004-f-one-name.md`, R759-R764; R235, R245, R717,
R718, R721, R741, R744 retired). ark's readers use `Name`. Bill's index was
converted the same day by the throwaway program, after a dry run: 9,887 F
records rewritten and checked by the new decoder before the commit, and 29
`M` records deleted. The first start on the new binary reported `db format:
4` with all 9,887 files, and its reconcile removed the files that had been
on the missing list. The pre-migration copy is `~/.ark/index.db.pre213`.
**Item 15.** Found 2026-11-04 by #215 (Item 3's token measurements). The F
record ends in a file-level token bag, every token of the file with its count,
written when a file is indexed, kept current on every append (merged and
subtracted as chunks are added and dropped), and built for the overlay; but
nothing reads it except those writers, though microfts2's `storage.md` lists it
for "File-level ranking, pre-filtering" and `api.md` calls the F record
"Metadata, ordered chunks, file-level token bag". It is 113.8 MB of F's 120.2
MB, 94.7% of every record, and each append to a chat log rewrites it. Drop it:
the field, its encoding, the append and overlay bookkeeping, and the spec
claims, a microfts2 format bump like #213's (format "5"), with Bill's index
converted by a throwaway splice or a rebuild. Independent of Item 16, and small
next to it, so it can go first. Not measured: the time appends spend on the
bag.

**Landed as #218 (2026-11-04).** microfts2 format `"5"`; the layout and its history are in microfts2's `specs/storage.md` and its migration `complete/005-f-no-token-bag.md` (R765-R769). Bill's index went from 120.4 MB of F records to 6.4 MB.

**Item 16.** Found 2026-11-04 by #215, from Bill's question whether a chunk
needs its trigram list when every trigram already lists its chunks. Each `C`
record repeats, as a forward list, what the `T` and `W` postings hold inverted
(57,556,003 trigram entries and 11,127,434 token entries, exactly the posting
counts). The forward lists serve removal (which postings to edit) and the
counts that density and BM25 scoring read; coverage and fuzzy scoring, the
default, need presence only, which the posting walk that finds the candidates
already knows. The redesign: postings sorted and delta-coded (they are already
sorted), each posting carrying its count behind a has-count bit (69.7% of
trigram counts and 82.7% of token counts are 1); chunks keeping only their
distinct-token count and token total; removal by lazy deletion (a dead-chunk
set filtered at query time, purged when a list is next rewritten, as
`applyPostings` already filters removed ids, and by compaction or packing);
and scoring from the postings. Measured (Item 3): trigram storage 399.7 MB to
83.8 MB, tokens 249.7 MB to 19.6 MB once Item 15 has removed the bag; with
Item 15, 649.4 MB to 103.4 MB in all. Bill's rank encoding of trigrams (Item 3)
shrinks the `C` lists this removes, so it is moot if this lands, and worth
having only if this does not. To settle in design: whether search speed holds
(the walk must now carry each candidate's hits and counts, and no longer
decodes candidates' `C` records), the lazy-deletion set's lifetime, and the
migration (likely a rebuild, since every `C`, `T` and `W` record changes).

Read in the scorers on 2026-11-04: density and BM25 use only the chunk's
counts of the query's trigrams, plus one per-chunk length; coverage, overlap
and fuzzy use presence only. So counts in the T/W values give every scorer
what it reads. Two things found on the way, for the design: search today
copies a candidate's whole trigram list into a map (`chunkCounts`) to look up
a handful of query trigrams, so the new walk may be faster rather than slower;
and the length both scorers normalize by is the distinct-token count
(`len(crec.Tokens)`), not the token total that standard BM25 uses. A rebuild
would renumber chunks, which ark's records (embeddings among them) are keyed
by, so a converter that keeps chunk ids is the likelier migration.

**Measured by #219 (2026-11-04),** a prototype on a copy of the live index
(`~/storage-probe-20261104/posting-walk/`, outside the repo): T postings with
counts (delta-coded, a has-count bit; 30.2% of 58,079,035 postings have a count
above 1) and C records without lists. T values 170.6 MB to 84.5 MB, C values
351.3 MB to 15.1 MB. Over 300 seeded queries drawn from the index's own text,
results were identical to today's `DB.Search` for all 300, in default
(coverage) and density mode, 851,479 rows each. Latency, warm, one pass:

| path | median | p90 | p99 | max |
|---|---|---|---|---|
| today, default | 66.4 ms | 609.3 ms | 2.116 s | 5.084 s |
| prototype, default | 24.8 ms | 62.7 ms | 114.7 ms | 290.7 ms |
| today, density | 59.7 ms | 446.4 ms | 1.472 s | 4.213 s |
| prototype, density | 26.1 ms | 69.1 ms | 145.6 ms | 278.3 ms |

**The control run separated them** (the same day, three timed passes per
path). Today's layout compacted with `bbolt.Compact` (970.6 MB, packed like the
prototype's file) and today's pipeline with each posting decoded once per
query gave medians of 46 to 61 ms, p99 0.9 to 1.9 s: the same as the
uncompacted copy (50 to 83 ms, p99 0.9 to 4.0 s), within run-to-run spread.
The prototype held 24.9 to 25.6 ms median and 108 to 132 ms p99 on every pass.
So the speedup is the layout (no C-record list decode, counts only for the
query's trigrams), not page locality and not posting reuse. All 24
path/mode/pass cells matched today's results exactly. Still not exercised: the
write and removal paths, the overlay, loose search, and chunk and file filters.

**Landed as #219 (2026-11-05).** microfts2 format `"6"`: postings carry the
counts, C records carry no lists, W records (written, never read) are gone, and
a removal writes a dead-set record instead of editing postings; a rewrite drops
dead postings and `Purge`, which ark's startup compaction now calls first,
clears the rest. The layout and its reasons are in microfts2's
`specs/storage.md` and its migration `complete/006-postings-carry-counts.md`
(R770-R790); ark's purge step is R3834 in `specs/serve-compact.md`. Two things
the prototype had not covered turned up while writing it: loose search's term
scorer reads every trigram of a term, the filtered-out ones included, so loose
search counts those too; and `Purge` works in batches, which needed a test
of its own. Bill's index: 222,554 C and 204,684 T records converted in about
19 s, then packed from 1.4 GB to 705.7 MB at the next start. Bill's rank
encoding of trigrams (Item 3) is moot now that the C lists it would have
shrunk are gone.

**Item 17.** Split from Item 5 on 2026-11-04 (DECIDED below): the detection
of minified and generated files and the proposals written as comments, whose
measurements and open design questions are in Item 5's text. Item 5 became the
writer they need.

**Re-measured 2026-11-05, after Item 16** (format `"6"`; probe in
`~/storage-probe-20261105/minified/`, outside the repo), against a 796.6 MB
index. The 616 indexed `.js`, `.css` and `.json` files cost 1.9 MB of it in
all (0.24%), and the 195 in the top long-line band 0.24 MB: their chunks mostly
dedupe against identical copies, and Item 16 removed the C-record lists that
made long chunks expensive. The GitHub job-page assets cost about 0.9 MB and
ark's three esbuild bundles, indexed twice (`dist/` and `cache/html/`), about
3.3 MB, half of it the second copy. What does cost is the 2,997 `.jsonl` chat
logs, 90.4 MB (11.3%: 46 MB of postings, 32 MB of embeddings), which score as
minified because a chat log is one long line per message, and which ark
indexes on purpose. Dropped (DECIDED below).

**Item 18.** Found 2026-11-05 from Bill's question where space is left now
that microfts2's format is compact. Live data in the index is about 305 MB
(ark's bucket 187 MB, microfts2's 118 MB) in a 796.6 MB file. bbolt's own
bucket statistics, on a copy taken that morning (probe
`~/storage-probe-20261105/minified/src/bstats.go`, outside the repo): ark's
bucket 194.5 MB in use of 250.1 MB of leaf pages (78%); microfts2's 130.0 MB
in use of 473.8 MB (27%), 51,533 and 99,760 leaf pages, no free pages.

The likely cause is Item 16's conversion. It shrank every C record from about
1.6 KB to about 68 bytes in place, so a leaf page that held two fat records now
holds two thin ones. bbolt merges an underfull page only when a delete marks it
for rebalancing; a `Put` that shrinks a value never does. Pack-and-truncate
(Item 2) moves pages but cannot refill them, which is why the start after the
conversion stopped at 705.7 MB. Not yet verified: whether the C leaves are the
bulk of the sparse pages, or the T postings' overflow pages share in it.

The candidate fix is one dense copy: rewrite every key into a fresh file so
the leaves are refilled, and make that copy the last step of any migration
that shrinks values. `bbolt.Compact` fills pages 100%, the leading candidate
for the regrowth after copy-compacted starts (Item 2), so a copy at a lower fill
(70 to 80%) that leaves room for appends is the likelier choice. To measure
first, on a copy: the resulting size at a few fill levels, and whether it
regrows under the startup workload.

Also found the same day, smaller: ark's tag-value embeddings (`EV`, 40.6 MB)
and file centroids (`EF`, 15.5 MB) are still float32, while Item 7 moved only
chunk vectors (`EC`) to int8; the same move would save about 42 MB. And
microfts2's `H` keys are full 32-byte SHA-256 hashes, 7.3 MB of keys; half of
each would still be collision-safe at this scale, about 3.7 MB, not worth a
format change on its own.

**Measured by #220 (2026-11-05),** on the 09:35 copy (796.6 MB; probe
`~/storage-probe-20261105/pagefill/`, outside the repo). The empty space is the
C leaves: 222,570 records on 76,894 pages at 6.6% fill, 294 MB of the bucket's
344 MB not in use; T is 77% full, ark's bucket 78%. Dense copies of the whole
file (every key in order, the destination bucket's FillPercent set in every
transaction), each equal to the source by per-bucket SHA-256, `tx.Check` clean
and opened by microfts2:

| fill | file | copy | after the workload | growth |
|---|---|---|---|---|
| (none) | 796.6 MB | - | 838.7 MB | +42.1 MB |
| 1.0 | 377.8 MB | 2.8 s | 490.9 MB | +113.1 MB |
| 0.9 | 418.2 MB | 2.4 s | 504.4 MB | +86.2 MB |
| 0.75 | 488.3 MB | 2.2 s | 557.8 MB | +69.5 MB |
| 0.5 | 643.0 MB | 2.9 s | 731.7 MB | +88.7 MB |

The workload, identical for each and through microfts2's API, was 200 files
added, 200 appends, 50 edits reindexed and 50 removals, then `Purge`; 0 errors.
A fuller copy regrows more, as writes split its full pages (most of the 1.0
copy's growth is in C pages), but every copy ends far below the uncopied file,
and `Purge` frees pages without shrinking the file. The copy now takes seconds,
not the minute Item 2's decision was made against: that minute was the 1.9 GB
format-5 file.

**A copy of the live index is not evidence.** A fresh copy taken while the
server ran was torn (bbolt panicked on a page that named another page id),
which `NoSync` allows (Item 10). A probe needs a copy taken with the server
stopped, or read through the server's own handle; this one fell back to an
earlier consistent copy.

**The ongoing cause, and its remedy: sequential chunk-id keys** (part of this
item, DECIDED below). The 6.6% fill is one-off damage from the conversion, but
C pages stay half full anyway, which the workload showed (the 1.0 copy's C
pages fell from 99% to 54%). A C key is `'C'` + the chunkid as a uvarint, and a
uvarint puts the low 7 bits first, so consecutive chunkids sort far apart
(300, 301 and 428 land in three places): every new chunk is a random insert
into the middle of the tree, splitting a full page into two half-full ones at
bbolt's default fill. F and D keys (fileid, chunkid uvarints) do the same, and
so do ark's records keyed by a chunkid or fileid (`EC`, `SE`, `EF`). Keyed with
an order-preserving varint, so that byte order is numeric order, a new chunk
appends at the tree's right edge, the one insert pattern a B+tree packs
completely, so with microfts2 setting a high `FillPercent` on its bucket
(0.9 to 1.0) the C leaves stay nearly full as they grow and a copy is only
needed to repair one-off damage. Not helped by it: `H` keys are content hashes,
random by nature (5,173 pages at 55%), and `T` keys are rewritten in place,
already 77% full. A larger page size was considered and rejected: it changes no
fill, raises write amplification (copy-on-write rewrites whole pages) and
wastes more on overflow rounding, for a few headers and a tree level. This
needs a microfts2 format bump with the matching change to ark's chunk-keyed
records, both in one migration.

**The encoding.** A big-endian base-128 varint is not enough: with continuation
bits it still sorts wrong where the length changes (16,383 is `FF 7F`, 16,384
is `81 80 00`). The standard order-preserving form is SQLite4's varint, whose
first byte also gives the length: 0 to 240 in one byte, to 2,287 in two, to
67,823 in three, to 16.7 million in four, then five to nine bytes for the rest
of uint64, minimal encodings sorting as their values. Today's chunkids (about
362,000) take four bytes, one more than the uvarint; fileids two or three. The
split: **keys** holding an id, in both microfts2 and ark, use the
order-preserving varint; **values** (postings, chunk lists, counts) keep LEB128
uvarints, since values never sort and the postings' small deltas are as compact
in LEB128 as they get. Prior art: `github.com/mohae/uvarint` (MIT, no
dependencies) implements SQLite4's varint, but decoding a short or empty slice
panics and it has no append form, so microfts2 would carry its own of about 40
lines, bounds-checked and returning `n <= 0` on bad input as
`encoding/binary` does, tested against SQLite4's rules.

**The safety net for one-off damage** (DECIDED below): startup compaction
reads bbolt's per-bucket statistics, and when a bucket's leaf fill is below
about 60% it makes a dense copy at fill 0.9 (nearly as small as 1.0, regrowing
less); otherwise it packs and truncates as now. The alternatives were always
copying (seconds now, but twice the disk briefly) and one copy now (the next
migration that shrinks values would bring the damage back).

**The safety net landed as #220 (2026-11-05).** Startup compaction reads each
bucket's leaf fill and copies at 90% when one is under 60% (buckets under 256
leaf pages do not count); the copy replaced `bbolt.Compact` in the fallback
too. The walk costs 85 ms warm but 16 s cold, so `DB.Close` records the fills
in an `I` record, `compact_fill`, stamped with its transaction's id, and the
check trusts it only while nothing has been written since (Bill's idea). The
behavior is in `specs/serve-compact.md` (R3835-R3839). Its first live run, on
Bill's index: 1,770 dead chunks purged, fts 27.9% full, copied in 3 s from
790.2 MB to 398.8 MB; 439 MB ten minutes later. The ordered id keys, the
other half of this item's remedy, became Item 19 when this part landed.

**Item 19, measured by #221 (2026-11-05)** (probe
`~/storage-probe-20261105/keyorder/`, outside the repo). bbolt fills a split
page to the bucket's `FillPercent` (`node.go` `splitTwo`), one setting per
bucket, and a page left behind by right-edge appends keeps that fill forever,
so ordered keys need a high fill, while T postings, rewritten in place, want a
lower one. Four layouts built from the consistent 09:35 copy, then #220's
workload replayed as the exact record writes microfts2 made (a recording copy
of microfts2; the replay on today's layout reproduced #220's results byte for
byte), plus a 777-byte EC per new chunk (26,418):

| layout | before | after | growth |
|---|---|---|---|
| V0: today's keys, fill 0.9 | 418.2 MB | 526.8 MB | +108.6 MB |
| V1a: ordered keys, one bucket, 0.8 | 429.2 MB | 524.4 MB | +95.3 MB |
| V1b: ordered keys, one bucket, 0.9 | 418.6 MB | 513.3 MB | +94.7 MB |
| V2: ordered keys, a nested bucket per class | 426.3 MB | 521.9 MB | +95.7 MB |

Ordered keys keep appended pages at their fill (ark `EC` 78.4% against 72.8%
with today's keys; ark live pages +27 MB against +42 MB); nested buckets gain
nothing over one bucket at 0.9; all four end with about 70 MB of free pages
from the workload's copy-on-write, which later writes reuse; and with today's
scattered keys the fill used for writes makes no difference (+86.4 MB at 0.9
against #220's +86.2 MB at bbolt's default, without EC). The SQLite4 varint
checked on 10,974,628 values across every length boundary: byte order equals
numeric order, round trips exact. Keys converted in the probe: fts C, F, D;
ark EC, SEC (the EC stamp), EF, F chunk-tag, PC (its fileid), RM. Not converted:
keys with fixed 8-byte ids (HC, ED, N) and keys holding no id.

**Item 19 landed as #221 (2026-11-05).** Every chunkid and fileid in a key,
in both buckets, is SQLite4's order-preserving varint (microfts2's exported
`AppendKeyID` / `KeyID`), the tagname-first keys (`D`, `ED`, `HC`) take a NUL
before the id, and both buckets are written at fill 0.9. The behavior is in
microfts2's `specs/storage.md` and `specs/api.md` (format "7", R791-R798) and
ark's `specs/record-formats.md` (R3840-R3844); the migrations are microfts2's
`complete/007-ordered-id-keys.md` and ark's
[complete/022](../../specs/migrations/complete/022-ordered-id-keys.md). The
conversion on Bill's index took 53 s; the next start packed it from 611.7 MB
to 396.4 MB (500.4 MB before the conversion). The growth over a real day's
writes, which is what Item 19 is for, is not measured yet: the next
`compact_fill` records and file sizes will say.

## Decisions

- DECIDED (Bill, 2026-11-02): the split is its own carve, apart from
  observability, since it is storage, not visibility.
- DECIDED (Bill, 2026-11-02): the carve is `storage`, not `db-split`, and holds
  the profiling pass (Item 3) beside the split.
- DECIDED (Bill, 2026-11-02): the index runs under `NoSync` on every
  platform, and an index found damaged after an unclean stop is rebuilt
  automatically, without asking (Item 10).
- DECIDED (Bill, 2026-11-02): nomic-embed-text-v1.5 stays ark's embedder.
  BitNet was slower, larger and hungrier on the Deck (Item 8), and neither
  ternary output nor Matryoshka truncation kept enough of the top 10 (Item 3).
- DECIDED (Bill, 2026-11-02): detected minified and generated files are
  proposed, not excluded silently. Each proposal is recorded as a comment in
  `ark.toml`, in the source it belongs to, for a person to accept by
  uncommenting. This requires comment-preserving `ark.toml` writes first
  (Item 5).
  *Superseded 2026-11-05: Item 17, the detection these proposals were for, is
  dropped (see below). The lossless writer (Item 5, #217) stands on its own.*

- DECIDED (Bill, 2026-11-04): Items 3, 2 and 5 come before Items 1 and 4, in
  that order, so the vector split and the engine choice are made knowing what
  the measurements say. Item 3's open questions first, since they also say how
  much Item 2's packing could win (free pages it can reuse, against half-filled
  leaves it cannot touch); Item 5's lossless ark.toml writer shares nothing
  with the other two and may run beside them.

- DECIDED (Bill, 2026-11-04): pack-and-truncate replaces the full copy in
  startup compaction (Item 2, #216), with the copy kept only as the fallback
  when the bbolt-version guard refuses; the free-space threshold drops from
  15% to 5%, since the operation costs seconds, not a minute; packing passes
  are adaptive, repeating while a pass lowers the highest live page by at
  least 1% of the file, at most 3.

- DECIDED (Bill, 2026-11-05): ids are encoded uniformly in storage: the keys
  that hold a fixed 8-byte big-endian id today (`HC`, `ED`, `N`'s fileid:8)
  move to the same order-preserving varint as every other id key, so there is
  one id encoding in keys. Values keep LEB128 (the earlier decision).

- DECIDED (Bill, 2026-11-05): keys that put a tagname before an id (`D`,
  `ED`, `HC`, and their `S` stamps) take a NUL between the tagname and the
  order-preserving varint, since that varint reads only forward and its
  one-byte form overlaps ASCII; today's code reads the fixed 8-byte id from
  the key's end. As in `V`, `RD` and `RM`. A prefix scan on tagname + NUL is
  then exact.

- DECIDED (Bill, 2026-11-05): "every key holding a chunkid or fileid" is the
  whole set, wider than the probe's notes: microfts2 `C`, `F`, `D`; ark `EC`,
  `EF`, `F`, `PC` (fileid), `RC`, `RJ`, `RF`, `RM`, `X` (chunkid part), `D`,
  `ED`, `HC`, `N`, and every `S` stamp over one of them. tvid and page parts
  stay LEB128.

- DECIDED (Bill, 2026-11-05): Item 19 is V1b: ordered id keys (SQLite4's
  varint) in one bucket each, both buckets written at FillPercent 0.9, not a
  nested bucket per class. About 13% less growth over the same writes
  (+94.7 against +108.6 MB), which means less for compaction to copy.

- DECIDED (Bill, 2026-11-05): Item 18's safety net is a fill-triggered dense
  copy: when a bucket's leaf fill is below about 60%, startup compaction copies
  the index at fill 0.9 instead of packing and truncating it.

- DECIDED (Bill, 2026-11-05): ordered id keys are part of Item 18 (moved to
  Item 19 when the safety net landed as #220), the remedy for pages refilling
  only half full: every key holding a chunkid or fileid,
  in microfts2 and in ark, uses an order-preserving varint (SQLite4's), while
  values keep LEB128 uvarints. A larger page size is not.

- DECIDED (Bill, 2026-11-05): Item 17 is dropped. Re-measured after Item 16,
  minified and generated files cost under 0.5% of the index, so detecting them
  and proposing excludes saves nothing worth building. The chat logs, which
  look minified to a line-length test, are the real cost and are indexed on
  purpose.

- DECIDED (Bill, 2026-11-04): Item 16 is queued measure-first (#219): a
  prototype of the new T/W value walk on a copy of the index, timed and scored
  against today's C-record decode, before any spec.

- DECIDED (Bill, 2026-11-04): after #219's measurements, Item 16 goes on to
  design in #219. Removal is lazy, with an explicit dead set (a record per dead
  chunk id) that the posting walk and every DF count skip, so results stay
  exactly what eager removal gives. Dead ids leave a posting list whenever a
  write rewrites it, and through a microfts2 `Purge` that ark's startup
  compaction calls before packing. Chunk ids are never reused (a counter), so a
  dead id can never name a live chunk.

- DECIDED (Bill, 2026-11-04): Item 5 is the lossless ark.toml writer alone
  (#217, with gap O254's fix), and detection with its proposals is Item 17.
  The writer is a merge: `SaveConfig` keeps its signature, encodes the config
  it is given, and changes only the keys, tables and `[[source]]` entries
  (matched by `dir`) whose values differ, leaving every other byte alone, so
  no caller changes. Edit operations per caller were the alternative.

- DECIDED (Bill, 2026-11-05): Item 1 is dropped as unnecessary; the vectors
  stay in `index.db`.
- DECIDED (Bill, 2026-11-05): Item 4 is dropped; bbolt stays ark's engine. The
  carve is finished.

## Open questions

~~@undecided: which buckets beyond the four vector classes move with Item 1; settled in Item 1's design.~~ Moot 2026-11-05: Item 1 dropped.
~~@undecided: whether Item 2 is still worth doing once vectors can be rebuilt by deleting their file; settled after Item 1 lands.~~ Superseded 2026-11-04: Item 2 now comes before Item 1 (see Decisions).
~~@undecided: bbolt or SQLite (or another engine); settled after Item 3's measurements say whether the growth is the engine's or our usage's.~~ Settled 2026-11-05: Item 4 dropped, bbolt stays.

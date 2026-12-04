# Chunkers (summary spec)

Language: Go. Environment: CLI + server (part of the `ark` binary).

**This is a summary spec.** It indexes the chunkers ark registers and the
microfts2 chunker interfaces they implement, along one cross-cutting axis —
*which chunker implements which interface, and where its content comes
from*. It introduces no behavior of its own. The per-feature specs named
below own the contracts; when they disagree with this table, they win and
this table is updated to match.

## What a chunker is

A chunker turns a file (or supplied content) into a sequence of
`microfts2.Chunk{Range, Locator, Content, Attrs}`. microfts2 trigram-indexes
each chunk's `Content`; ark additionally embeds it (EC records) and extracts
ark tags from it. A chunker may implement several optional microfts2
interfaces; microfts2 type-asserts for them at index and retrieval time.

### microfts2 chunker interfaces

- **`Chunker`** — `Chunks(path, content, yield)`. The base: chunk supplied content.
- **`AppendAwareChunker`** — `AppendChunks(path, lastLocator, newBytes, yield)`.
  Incremental append for growing files (chat logs).
- **`RandomAccessChunker`** — `GetChunk(path, data, customData, chunk)`. Fast
  single-chunk retrieval; **re-derives `Content` from the file bytes**.
  `ChunkCache.ChunkText` prefers this path — see chunk-cache-threading.md.
- **`FileChunker`** — `FileChunks(path, oldHash, yield)`. Chunker reads the
  file itself (computes hash, may skip if unchanged).
- **`ChunkerMetadata`** — `IsWritable()`, `CommentSyntax()`. Editability +
  line-comment delimiter; absent ⇒ treated as writable, no comment syntax.
- **`VersionedChunker`** — `ChunkerVersion() uint32`. The version of the
  chunker's rules; absent ⇒ version 0. microfts2 stamps each file's record with
  the version it was chunked under and reports the file stale when the two
  differ, so a rule change re-chunks its files through the ordinary refresh.
  Bump it whenever what the chunker indexes changes (indexing.md, Refresh).

## Interface matrix

| Chunker         | reg. name    | Chunks | AppendChunks | GetChunk | FileChunks | IsWritable | Version | Tags       | owner spec                         |
|-----------------|--------------|:------:|:------------:|:--------:|:----------:|:----------:|:-------:|------------|------------------------------------|
| MarkdownChunker | `markdown`   | ✓      | ✓            | ✓        | ✓          | true       | 0       | yes        | chunker-strategies.md, indexing.md |
| LineChunker     | (full line)  | ✓      | ✓            | ✓        | ✓          | true       | 0       | yes        | chunker-strategies.md              |
| bracketChunker  | `bracket-*`  | ✓      | ✓            | ✓        | ✓          | true       | 0       | yes        | chunker-strategies.md              |
| indentChunker   | `indent-*`   | ✓      | ✓            | ✓        | ✓          | true       | 0       | yes        | chunker-strategies.md              |
| FuncChunker     | `lines`      | ✓      | ✗            | ✗        | ✗          | (def true) | 0       | yes        | chunker-strategies.md              |
| JSONLChunker    | `chat-jsonl` | ✓      | ✓            | ✗        | ✗          | (def true) | 2       | **none**   | chat-transcript.md                 |
| PDFChunker      | `pdf`        | ✓      | ✗            | ✓        | ✓          | **false**  | 0       | chunk text | pdf-chunker.md                     |
| bibleChunker    | `bible`      | ✓      | ✗            | ✗        | ✗          | **false**  | 0       | yes        | bible-chunker.md                   |

Notes:
- **Tags** says where a chunker's files yield tags. `yes`: chunk text and the
  raw file both (the file-level pass). `chunk text`: the extracted text only;
  the raw bytes are skipped. `none`: the chunker declares that its content yields
  no tags, so every `@name:` in it is a mention (tag-embeddings.md, heuristic 5).
  This is ark's own capability, not one of microfts2's interfaces.
- **Version** 0 means the chunker does not implement `VersionedChunker`. Only
  `chat-jsonl` declares one, at 2 since its voice tags (indexing.md).
- The four microfts2 *text* chunkers (Markdown, Line, bracket, indent) are
  **uniform** — identical full interface set.
- `FileChunks` does **not** distinguish text from binary — text chunkers
  implement it too. The only reliable PDF discriminator is
  `IsWritable() == false`.
- `lines` is registered via `AddStrategyFunc` ⇒ a `FuncChunker` (Chunks
  only), not the full `LineChunker`.
- `bible` implements `Chunks` only, plus the `ChunkerMetadata` pair. Its
  content source is the publisher's **XHTML** (`*.text.xhtml` from a study-bible
  epub), not markdown: it emits one chunk per prose paragraph or poetry stanza,
  with the block's **prose alone** as content (display apparatus stripped) and
  `chapter` / `verses` read from the publisher's `vBBCCCVVV` ids for
  CHAPTER.VERSE addressing.
  **Chunks-only is what makes a transforming chunker possible.** Because the
  fast/incremental paths are omitted, microfts2 retrieves by re-running the
  chunker and matching on `Range` (`retrieveStream`) rather than slicing the
  file at a `Locator`. So a chunk's content does **not** have to be a byte-range
  of the source — it can be transformed, as the bible chunker's extracted prose
  is, and is re-derived on retrieval rather than stored. A chunker that
  implements the `RandomAccessChunker` fast path takes on the opposite
  obligation: `GetChunk` must reconstruct the content from the region alone.
  Re-chunking also suits a fixed reference corpus that never grows.
  Like PDF it is **not writable**, so annotation routes to the external
  disposition — see bible-chunker.md.
- **Per-source activation (ark-side).** A chunker may implement one optional
  ark-side interface, `SourceChunker` (`ActivateForSource`). It is called at
  config-resolve — every startup and every reload — once for each source that
  maps the chunker through a **per-source** strategy entry, never for one
  reached only through the global map, since a global mapping has no particular
  source to set up for. The call receives the source and a handle for
  registering in-memory strategy entries, and an error from it fails that
  source's load. `bible` is the only implementer: it registers the
  `<source>/BIBLE/**` virtual namespace and refuses a source with a real
  `BIBLE` path. See [bible-chunker.md](bible-chunker.md).
- **Internal-tag wrapping (ark-side).** On `Open`, ark wraps the three writable
  *multi-line* text chunkers (markdown, bracket, indent) in an
  `internalTagChunker` that embeds the full microfts2 interface set (so every
  method above promotes) and adds two methods, `InsertTag` and `RemoveTag` —
  the `tagInserter` capability used by `ark ext accept` (internal disposition)
  to write a tag into the file's own body and by the internal-remove cell to
  delete one. `lines` / `chat-jsonl` / `pdf` / `bible` are **not** wrapped
  (single-line or read-only), so a `chunkerByName[strategy].(tagInserter)`
  assertion fails for them and internal disposition degrades to external. See
  [internal-disposition.md](internal-disposition.md).

Every text chunker reads a UTF-16 file as well as UTF-8: the chunk content it
yields is always UTF-8, decoded before the chunker sees the file. The PDF
chunker is binary, and the external-command strategies (`lines-overlap`,
`words-overlap`) open the file themselves and read UTF-8 only. How each is
covered: [file-encoding.md](file-encoding.md).

## Registration paths

- **`Init` → `fts.AddChunker`** (db.go) — used by CLI create and test code;
  creates the DB, closes it, returns. **No runtime indexing happens here.**
- **`db.Open` → `db.addChunker`** (db.go) — the live path for both CLI and
  `ark serve`. `db.addChunker` is a thin wrapper over `fts.AddChunker` that
  also mirrors the chunker into `chunkerByName` for metadata lookup. New
  per-chunker behavior (e.g. the tag-strip transform below) hooks in here.

## Tag-strip transform (pending — approach B)

Ark annotates content with inline `@tag: value` lines. Those tags are
indexed and embedded separately (V/EV/ED records), so ark wants them
**stripped from chunk content** before trigram-indexing and EC embedding —
consistently across *every* content-producing path (Chunks, AppendChunks,
FileChunks, GetChunk), so content-as-indexed equals content-as-retrieved.

Chosen approach: a **per-chunker content-transform hook on
`fts.AddChunker`** in microfts2 (signature `func(c *Chunk)` — strip
`Content`, append derived tag `Attrs`). Requested from microfts2 in
`requests/microfts2-content-transform-hook.md`. Ark's strip itself
(`stripArkTags`, indexer.go) is implemented and unit-tested, awaiting the
hook to register against.

- **Owner of the contract:** recall-substrate-v3 (migration, R2904).
- PDF gets no transform (its extracted text carries no ark tags).
- Rationale and the full interface analysis: `.scratch/CHUNKER.md`.

## Related specs

- chunker-strategies.md — config-driven bracket/indent registration.
- pdf-chunker.md — PDF → Block → Chunk mapping.
- bible-chunker.md — paragraph chunks + chapter/verse attrs for scripture.
- chunk-callback.md — the WithChunkCallback / WithIndexedChunkCallback path.
- chunk-cache-threading.md — `ChunkCache` retrieval (the GetChunk fast path).
- indexing.md — how chunks flow into the index.

# Tag Value Embeddings

Embed tag values with a local nomic model for sub-second spectral
hypergraph traversal. Given a query, find semantically similar tag
values without an LLM round-trip.

Language: Go. Environment: ark server, yzma (llama.cpp loaded at runtime).

## Context

Tag values are the "polarizer angle" in the spectral hypergraph
model (see HYPERGRAPH.md). The current fuzzy matching uses trigram
similarity and word containment — fast but purely lexical. Embeddings
add semantic similarity: "clean chats" finds "conversation cleanup"
even though the words don't overlap.

Embeddings answer the geometric question ("what's near this in meaning
space?") with no LLM in the loop. A name the corpus coined, whose meaning
lives in the prose around it rather than in the word (`lotto-tube`), is
out of their reach; the bloodhound ([bloodhound.md](bloodhound.md)) is
the deep ask for that. The Haiku expansion sidecar that once guessed
synonyms for the user is retired: its guesses were blind to the corpus,
while the embedding ranks only terms the corpus actually uses.

## Model

The embedding model is a GGUF file stored in `~/.ark/`. Config:

```toml
# ark.toml
[embedding]
model = "nomic-embed-text-v1.5.Q8_0.gguf"
```

The path is relative to the database directory (`~/.ark/`). If
empty or the file doesn't exist, embedding is disabled — trigram
fuzzy remains the only option.

The model is 768-dimensional, ~139MB. The README should document
where to download it. Auto-download is a future enhancement.

## Model Lifecycle

The model loads eagerly after reconcile to batch-embed any V/T
records missing embeddings (T records without inline vectors, V
records without EV records). This amortizes the load cost into
startup rather than penalizing the first query. After the batch
completes, the model stays warm — the TTL timer starts from the
end of the batch, so a query arriving shortly after startup hits
a warm model. If no queries arrive within the TTL, the model
unloads to free memory. Next query reloads it.

If deferred to first query, users who query infrequently would
always hit cold-start latency, driving them to query even less.

## Tag Value IDs and Storage

Each unique (tag, value) pair gets a sequential numeric ID called a
tvid. Tvids are stable: assigned on first index, reused if the same
(tag, value) persists across re-indexes. The tvid is the join key
between V records (the tag-value index) and EV records (the
tag-value compound embedding).

Tag name embeddings live inline on T records — appended to the
count — so no separate per-tag-embedding prefix is needed. Tag-value
compound embeddings are stored under the EV prefix, keyed by tvid.
F records carry a list of tvids in their value, enabling targeted
V-record cleanup on file removal (read F records for the fileid →
collect tvids → remove the fileid from exactly those V records;
replaces the older full-scan approach in `removeFileidFromAllV`).

The tvid counter is an I record (`next_tvid`).

Record key/value layouts: see [record-formats.md](record-formats.md)
(T, V, F, EV, I sections).

## What Gets Embedded

Both tag names and tag-value compounds are embedded. Hyphens in
tag names are converted to spaces in all embedding contexts — this
lets the model leverage individual word semantics instead of treating
hyphenated compounds as opaque tokens.

- **Tag names**: `design-decision` → embed "design decision".
  Enables tag-name similarity search ("show me tags like 'decision'").
- **Tag-value compounds**: `"tagname: value"` with colon preserved.
  `design-decision: use LMDB` → embed "design decision: use LMDB".
  The colon signals label-value structure to the model.
- **Tag-value terms**: each term of a value, embedded alone. A value is
  often a list (`@topic: theology, vele, cosmology, judaeo-christian`), and
  one vector for the whole list dilutes every term in it: measured
  2026-11-12, "religion" against whole values put the theology list first
  among unrelated values, while against terms it returned theology,
  judaeo-christian, sanctification, lived-theology and mythology. So a
  **list-shaped** value contributes one term per comma-separated part, and
  any other value contributes itself as a single term. A value is
  list-shaped when it has at least one comma and every part, trimmed and
  without a trailing period, is non-empty, at most 40 characters, and free
  of sentence punctuation (`.` `:` `;` `?` `!`, parentheses, backticks and
  quotes). That keeps prose values, whose commas join clauses rather than
  items, from splitting into fragments. A term is embedded as its own text
  with hyphens converted to spaces, and is keyed by (tag, term), so the same
  term in many values of one tag is embedded once.
  Values of `@tag:` contribute no terms. They are tag definitions
  (`@tag: issue -- An open issue…`), which say what a tag means rather than
  which values the corpus uses, and they have vectors of their own
  ([tag-def-embeddings.md](tag-def-embeddings.md)). As terms they crowded the
  related-tags lookup: measured 2026-11-12 on a test corpus, they took five
  of the eight slots for "religion" and all six for "concurrency without
  locks".

## Storage scale

~270 tags × 3082 bytes ≈ 810KB for inline T-record embeddings.
~3857 EV entries with raw float32 arrays at 3072 bytes each.
Term vectors are quantized to int8 like chunk vectors (777 bytes each), since
there are more terms than values.

## Embedding Lifecycle

**Batch embed after reconcile.** When reconciliation completes and
the model is configured, scan all V records that lack E records
and embed them in a batch. This runs in the write goroutine (same
pattern as indexing) to avoid blocking the main actor.

**Incremental.** When a new V record is created during indexing
(new tag+value pair), queue it for embedding. The next reconcile
batch picks it up.

**Terms.** The same batch embeds every term of a live value that has no
term vector yet. A term vector whose (tag, term) no live value carries any
longer stays behind, as an EV record does for a removed value; queries skip
it.

**Rebuild.** `ark rebuild` drops and regenerates all E records
alongside V records, term vectors included.

## Related Tags

Given a query, the related-tags lookup returns the tag values and terms
nearest to it in meaning, for a search panel to show beside literal
results:

```
query → embed with nomic (warm model, ~50ms)
      → cosine against every live value vector (EV) and every live term vector
      → one list, best first, top K
      → each entry: tag, value (the term, for a term vector), count, score
```

Values of `@tag:` take no part: neither their value vectors nor terms
(see "What Gets Embedded"). Live means the tag's current values carry it: a value vector whose tvid no
V record holds, or a term no current value of that tag contains, is skipped.
An entry's count is the number of current values of that tag carrying it (1
for a whole value). When a term is also a whole value of the same tag, the
two are one entry, at the better score.

Two HTTP endpoints serve it, both answering 503 when no embedding model is
configured:

- `POST /search/related` with `{query, k}` (k defaults to 20) returns the
  entries.
- `POST /search/related/files` with a list of `{tag, value}` returns, for
  each, the files whose chunks carry that tag with a value containing it,
  grouped as a search returns them.

The tag-name narrowing the first version used (scan tag-name vectors, then
only those tags' values) is gone: with terms the scan is over every live
vector, which the measurement showed to be what finds the synonyms.

## CLI

`ark tag related QUERY...` — the related-tags lookup at the command line,
so an agent searching through the CLI has the same vocabulary view the
search panel shows. One markdown bullet per entry, best first; `-k N`
caps it, `--json` gives the raw entries. It proxies to the server, which
holds the warm model.

`ark embed text TEXT...` — embed a text string, print the vector as JSON.
Verifies the model loads and produces output.

`ark embed bench tags` — embed all tag values, report timing.
Shows per-value and total time.

`ark embed bench chunks` — read chunks from random indexed files,
embed them, report timing. Benchmarks the model on realistic
content.

## Use vs Mention Filtering

Tags that are mentioned (discussed, quoted, exemplified) rather
than used (annotating content) should be skipped during extraction.
Mentioned tags produce no V, T, F, or EV records — they are prose
about tags, not tags.

Four heuristics, applied in order. If any matches, the tag is a
mention and is skipped.

### 1. No preceding space (all strategies)

A `@` that is not at the start of a line and not preceded by
whitespace is part of a larger token — an email address, a
compound identifier, etc. Not a tag. Since tag values capture
to end of line, tags inside punctuation like `(@tag: value)`
produce malformed values anyway.

- `user@domain:` → not a tag (no space before `@`)
- `foo@note: bar` → not a tag
- `(@note: value)` → not a tag (value would include `)`)
- `@note: bar` at line start → tag
- `see @note: bar` after space → tag

### 2. Odd quote count (all strategies)

Count backtick and double-quote characters before the `@` on
the same line. If the count is odd, the tag is inside a quote —
it's a mention.

- `@decision: use LMDB` → annotation (zero quotes before)
- `` `@decision: use LMDB` `` → mention (one backtick before)
- `"@decision: use LMDB"` → mention (one double-quote before)

### 3. Fenced code block (markdown strategy only)

Tags inside fenced code blocks (``` or ~~~) are examples or
documentation, not annotations. Track fence state across lines
within the chunk: count the lines that open with a fence delimiter
(after any leading spaces or tabs) from the top through the tag's own
line, odd = inside fence. (The tag's own line counts, so a tag written
after a fence on the same line is a mention.)

The fence state is carried forward, not recounted: a document's tags
are checked in order in one pass, each check resuming the count where
the previous one stopped, so extraction and stripping cost time in
proportion to the document's length. Recounting from the top for every
tag made both quadratic (200 KB of tag-dense markdown: 46 ms against
13 ms without the markdown checks, measured 2026-11-24). The answer for
every tag is the same either way.

### 4. Indented code block (markdown strategy only)

Lines starting with 4+ spaces or a tab (in markdown context)
are code blocks. Tags on these lines are mentions.

### 5. A chunker whose content yields no tags (all paths)

Some formats are conversation *about* the corpus rather than part of
it. Their chunker declares that its content yields no tags, and then
every `@name:` in that content is a mention, with no exception: the
`@ext` family and tag definitions included. Every place ark reads tags
honors it, and reads a chunk by its own chunker's rules: the per-chunk
extraction over each chunk's text and the file-level pass over the raw
file at indexing, and at display the tag summaries of search results
(`ark search --tags` and the server's tag JSON), which read each result
with its file's chunker rather than as markdown. The Lua
`mcp.extractTagValues(text, strategy)` honors the declaration of the
strategy it is given, and `mcp.chunkInfo` reports a chunk's strategy so
a caller holding a chunk can pass the right one. Today one chunker declares it,
`chat-jsonl` ([indexing.md](indexing.md), "Tags in chat transcripts").
A tag meant for a chat's chunk lives in an ordinary file, as an `@ext`
routing that points into the chat.

An index built before a chunker declared itself tagless still holds tag
records from that chunker's files, and nothing rewrites them on its own:
the files have not changed, so they are not re-indexed. ark can clear
them. One operation removes every tag record derived from a file indexed
under a tagless chunker (its chunks' tag values and their share of the
value index and tag totals, the `@ext`-family records sourced from its
chunks, and the file's tag definitions with their embeddings), and resets
the hot-correlation sweep so the next sweep recomputes from scratch. It
leaves the files' chunks and chunk embeddings alone, and every other
file's tags. An embedding for a tag value it removes stays behind, as it
does today for every removed value. It works in one write transaction and
reads back before committing, refusing if any of those records remain; a
dry run does the same work, reports what it would remove per record
class, and rolls back.

### Interaction with strategies

Heuristic 5 comes first: a tagless chunker's content yields nothing,
whatever the other four would say. For every other strategy,
heuristics 1 and 2 apply (markdown, lines, bracket, indent), and
heuristics 3 and 4 apply only to the markdown strategy, since
indentation and fences have no special meaning in code files.

## Build

Ark builds pure-Go (`CGO_ENABLED=0`) — the embedding engine (yzma) loads
llama.cpp's shared libraries at runtime via `dlopen` rather than linking them
at compile time. The libs are provisioned per host by `ark embed install`
(`[embedding] lib_dir` / `backend` / `llama_version`), so there is no C
cross-toolchain and no per-platform native build, and no SIGILL-from-`-march=native`
class of problem (the prebuilt libs target a safe instruction baseline).

GPU acceleration comes from the provisioned backend (`[embedding] backend`:
`auto`/`cpu`/`vulkan`/`cuda`/`metal`/`rocm`). Offloading embedding compute to the
GPU runs ~45 ms/chunk vs ~235 ms/chunk on CPU (≈5×). The ark binary stays small —
no SPIR-V shader blobs are baked in; the GPU shaders live in the provisioned
shared libs, and the only host requirement is the matching GPU runtime (e.g.
`libvulkan.so.1`, standard on GPU-capable systems).

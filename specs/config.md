# Config — `ark.toml`

Canonical reference for every TOML key ark reads from
`ark.toml`. This is a **summary spec**: it doesn't introduce
behavior, it indexes the configuration surface that the
per-feature specs define along a single cross-cutting axis.
Per-feature specs in `specs/*.md` own the contract; this
document lists every key, its type, default, one-line meaning,
and the owning spec.

Like [specs/cli-commands.md](cli-commands.md), [specs/record-formats.md](record-formats.md),
[specs/lua-api.md](lua-api.md), and [specs/features.md](features.md), this is a
**mirror** spec. Mini-spec's per-feature anchoring won't catch
config changes on its own — when a per-feature spec adds,
renames, or retires an ark.toml key, update this file
explicitly. When the two disagree, the per-feature spec wins
and this file gets corrected to match.

Language: Go (TOML decoding via BurntSushi/toml). Environment:
ark CLI binary at `~/.ark/ark`; the config file lives at
`<db>/ark.toml`.

## Top-level keys

| Key                       | Type       | Default              | Meaning                                                                                                              | Owner                                                                       |
|---------------------------|------------|----------------------|----------------------------------------------------------------------------------------------------------------------|-----------------------------------------------------------------------------|
| `dotfiles`                | bool       | `false`              | Index files whose names begin with `.`. Off by default.                                                              | [source-monitoring.md](source-monitoring.md)                                                      |
| `case_insensitive`        | bool       | `false`              | Treat path globs as case-insensitive.                                                                                | [source-monitoring.md](source-monitoring.md)                                                      |
| `embed_cmd`               | string     | `""`                 | External embedding command (legacy path). Empty falls back to the in-process embed pipeline.                         | [chunk-embeddings.md](chunk-embeddings.md)                                                       |
| `query_cmd`               | string     | `""`                 | External query-embedding command. Pairs with `embed_cmd`.                                                            | [chunk-embeddings.md](chunk-embeddings.md)                                                       |
| `default_include`         | []string   | (built-in)           | Glob patterns applied to every source unless overridden.                                                             | [source-monitoring.md](source-monitoring.md)                                                      |
| `default_exclude`         | []string   | (built-in)           | Glob patterns that exclude paths from every source unless overridden.                                                | [source-monitoring.md](source-monitoring.md)                                                      |
| `strategies`              | map<str,str> | `{}`               | Glob-pattern → chunker-name map applied across all sources.                                                          | [chunker-strategies.md](chunker-strategies.md)                                                     |
| `session_ttl`             | string     | `"30s"`              | Lifetime of named session caches before eviction. Go duration string.                                                | `session-status.md`                                                         |
| `system_exclude`          | []string   | (built-in)           | The fence: ark's system files, never served as evidence. A set list replaces the default.                            | [search-filtering.md](search-filtering.md)                                                       |
| `search_exclude`          | []string   | (built-in)           | The noise filter: hidden from interactive search, not from recall. A set list replaces the default.                  | [search-filtering.md](search-filtering.md)                                                       |
| `auto_compact`            | bool       | `false`              | Compact the index (pack, then truncate) on every server start when its free pages reach 5% of the file.             | [serve-compact.md](serve-compact.md)                                                          |
| `about_centroid_filter`   | bool       | `false`              | Enable the EF centroid prefilter on `-about` search queries.                                                         | [search.md](search.md)                                                                 |
| `about_centroid_threshold`| float64    | (mode-dep.)          | Cosine threshold for the EF centroid prefilter.                                                                      | [search.md](search.md)                                                                 |
| `about_filter_top_k`      | int        | (mode-dep.)          | Top-K cap applied after the EF centroid prefilter.                                                                   | [search.md](search.md)                                                                 |
| `pdf_preview_zoom`        | float64    | `1.0`                | Zoom factor applied to PDF page previews in the content view.                                                        | [chunked-content-view.md](chunked-content-view.md)                                                   |
| `patterns_dir`            | string     | `<db>/personal-patterns` | Directory holding the personal pattern collection. Set it to adopt an existing collection in place.               | [personal-patterns.md](personal-patterns.md)                                                      |

## `[[source]]` — repeated table

| Key          | Type          | Default | Meaning                                                                                                  | Owner                  |
|--------------|---------------|---------|----------------------------------------------------------------------------------------------------------|------------------------|
| `dir`        | string        | (req.)  | Source root directory. Identifies the source; its last segment is the source's **name**, accepted wherever a name is (`logs_for`, `--source`, `--for`) when unambiguous. Tilde-expanded at load. A `dir` that is **itself a symlink is rejected** (as written, and when a glob expands onto one) — a source root that is a link asks ark to follow one; put a real directory of links there instead. | [source-monitoring.md](source-monitoring.md), [symlinks.md](symlinks.md) |
| `strategies` | map<str,str>  | `{}`    | Per-source glob → chunker overrides (layered over the top-level `strategies` map).                       | [chunker-strategies.md](chunker-strategies.md)|
| `include`    | PatternSpec   | `{}`    | Include glob patterns. Either `include = [...]` to replace defaults, or `include.add = [...]` to extend. | [source-monitoring.md](source-monitoring.md) |
| `exclude`    | PatternSpec   | `{}`    | Exclude glob patterns. Same Replace/Add forms as `include`.                                              | [source-monitoring.md](source-monitoring.md) |
| `disabled`   | bool          | `false` | Keep this entry but switch the source off: not scanned, watched or searched, and its indexed files are swept. Re-enabling re-indexes it. Not allowed on a glob source or one a glob manages. | [source-monitoring.md](source-monitoring.md) |
| `from_glob`  | string        | `""`    | Marks this source as derived from a glob expansion; tracked for sources-check reconciliation.            | [source-monitoring.md](source-monitoring.md) |
| `ext_mirror` | string        | `""`    | Redirect this source's `@ext` mirror tree into `<source>/<ext_mirror>/` instead of `~/.ark/external/<slug>/`, so routings travel with the source. Empty = global default. | [curation-workshop-primitives.md](curation-workshop-primitives.md) |
| `logs_for`   | string        | `""`    | Names the source whose work this one records, pairing a chat source with the project it logs. Declared, never derived. Accepts a source's name (its `dir`'s last segment) or the full `dir`. Populate with `ark sources pair --auto`. | [chat-transcript.md](chat-transcript.md) |

## `[[chunker]]` — repeated table

| Key              | Type        | Default | Meaning                                                                                          | Owner                       |
|------------------|-------------|---------|--------------------------------------------------------------------------------------------------|-----------------------------|
| `name`           | string      | (req.)  | Chunker identifier (e.g. `python`, `go`).                                                        | [chunker-strategies.md](chunker-strategies.md)     |
| `type`           | string      | (req.)  | `bracket`, `bracket-full`, `indent`, or `indent-full`.                                           | [chunker-strategies.md](chunker-strategies.md)     |
| `tab_width`      | int         | `0`     | Logical tab width for indent chunkers.                                                           | [chunker-strategies.md](chunker-strategies.md)     |
| `line_comments`  | []string    | `[]`    | Line-comment prefixes the chunker should ignore when measuring structure.                        | [chunker-strategies.md](chunker-strategies.md)     |
| `block_comments` | [][]string  | `[]`    | Block-comment delimiter pairs (open, close).                                                     | [chunker-strategies.md](chunker-strategies.md)     |

## `[embedding]` — embedding engine + llama.cpp libs

In-process embedding via yzma (purego → llama.cpp loaded at runtime; see
`yzma-embedding.md`). Gathers the model, the adaptive tiers, and the
shared-lib provisioning keys. `model` and `tiers` were formerly the top-level
`tag_model` and `embed_tiers` keys.

llama.cpp's own stderr logging (backend device, GPU offload, per-tensor load)
is silenced by default to keep server output clean. Run at verbosity level 3 or
above (`ark serve -vvv`) to leave it on — useful for confirming GPU offload.
(R2973; gated on the global `-v` count, not an ark.toml key.)

| Key             | Type   | Default     | Meaning                                                                                                     | Owner                                          |
|-----------------|--------|-------------|-------------------------------------------------------------------------------------------------------------|------------------------------------------------|
| `model`         | string | `""`        | Filename of the GGUF embedding model under the ark dir — embeds chunks, tags, and queries. Empty disables vector-EC. | [chunk-embeddings.md](chunk-embeddings.md), [embed-subcommands.md](embed-subcommands.md)  |
| `model_url`     | string | `""`        | Download URL for `model` — `ark setup` / `ark update` fetch it when the file is absent. Keeps model download model-neutral.  | [main.md](main.md) (§Setup and Install)                 |
| `model_sha256`  | string | `""`        | Pinned SHA-256 the downloaded `model` is verified against before use.                                        | [main.md](main.md) (§Setup and Install)                 |
| `lib_dir`       | string | `<dir>/lib` | Directory of llama.cpp shared libs yzma `dlopen`s at runtime.                                                | [llama-libs.md](llama-libs.md)                                |
| `backend`       | string | `"auto"`    | llama.cpp backend to provision/load: `auto`, `cpu`, `vulkan`, `cuda`, `metal`, `rocm`. On Windows `auto` never picks `cuda` (Vulkan, else CPU). | [llama-libs.md](llama-libs.md)                                |
| `llama_version` | string | (pinned)    | llama.cpp release build to provision (e.g. `b12347`), within yzma's tested range.                           | [llama-libs.md](llama-libs.md)                                |

### `embedding.tiers` — array of inline tables

Tuned per-bucket context/parallel pairs for chunk embedding. See
[chunk-embeddings.md](chunk-embeddings.md) for the four-bucket adaptive design.

| Key        | Type | Default | Meaning                                                                                  | Owner                  |
|------------|------|---------|------------------------------------------------------------------------------------------|------------------------|
| `ctx`      | int  | (req.)  | llama.cpp `n_ctx` for this tier (yzma `NCtx`).                                            | [chunk-embeddings.md](chunk-embeddings.md)  |
| `parallel` | int  | (req.)  | sequences per batch (yzma `NSeqMax`); per-sequence ctx budget = `ctx / parallel`.        | [chunk-embeddings.md](chunk-embeddings.md)  |

## `[recall]` — recall feature

Recall is a per-corpus property; `[recall]` gates both the
recall substrate's discussed-tag dedup and the simple-recall
ambient watcher.

| Key                | Type     | Default | Meaning                                                                                                                                                              | Owner                  |
|--------------------|----------|---------|----------------------------------------------------------------------------------------------------------------------------------------------------------------------|------------------------|
| `discussed_ttl`    | string   | `"24h"` | TTL on RD records before lazy expiry. `"0"` disables expiry. Go duration string.                                                                                     | [discussed-tags.md](discussed-tags.md)    |
| `enabled`          | bool     | `false` | Master switch for the simple-recall watcher.                                                                                                                          | [simple-recall.md](simple-recall.md)     |
| `propose`          | bool     | `true`  | Pass `--propose` to the recall substrate so RC records accrue.                                                                                                       | [simple-recall.md](simple-recall.md)     |
| `min_similarity`   | float64  | `0.65`  | Per-section similarity gate. Sections whose top recalled chunk scores below this are dropped from the DM.                                                            | [simple-recall.md](simple-recall.md)     |
| `min_propose_similarity` | float64 | `0.70` | Chunk-EC ↔ tag cosine floor for the propose pass — over the tag's ED definitions *and* EV values (R2911). Tag candidates below this are dropped before the top-K cut and never written as RC records. | [derived-tags.md](derived-tags.md)      |
| `activation_delay` | int      | `15`    | Seconds the watcher waits after a `turn_duration` record before firing. A user record arriving inside this window cancels the firing entirely.                       | [simple-recall.md](simple-recall.md)     |
| `chunks_per_dm`    | int      | `5`     | Per-input top-K cap. Each section in the DM body lists at most this many recalled chunks.                                                                            | [simple-recall.md](simple-recall.md)     |
| `sources`          | []string | `[]`    | Optional whitelist of source root directories. Empty means every `chat-jsonl` source qualifies.                                                                      | [simple-recall.md](simple-recall.md)     |
| `reject_propose_ceiling` | int | `0`     | Once a `(chunk, tag)` edge's Recall Judgment rejection magnitude (`-score`) reaches this, the propose pass stops surfacing it. `0` (unset) = infinite, safe default.   | [simple-recall.md](simple-recall.md)     |
| `reject_mention_ceiling` | int | `0`     | Once a `(chunk, tag)` edge's rejection magnitude (`-score`) reaches this, the assistant stops mentioning the count to the user. `0` = infinite.                       | [simple-recall.md](simple-recall.md)     |
| `surface_cooldown`  | string   | `"24h"` | Surface-cooldown window — a previously-surfaced `(session, chunk)` is suppressed within it. Doubles as the RM record's lazy-expiry TTL. Go duration string.            | [simple-recall.md](simple-recall.md)     |
| `context_turns`     | int      | `3`     | How many trailing conversation turns `recall next` injects into the curation doc so the per-session secretary judges with the live conversation. `0` = none. | [simple-recall.md](simple-recall.md)     |
| `per_cell_count`    | int      | `3`     | Chunks per cell in the recall 2×2 (source × axis) grid; the per-call target is 4×this (R2907).                                                                        | [recall.md](recall.md)            |
| `chat_funnel_gate`  | int      | `8`     | Max conversation sub-chunks that survive the trigram pre-filter and get embedded per recall fire — the chat funnel's cost bound (R2910).                              | [recall.md](recall.md)            |

## `[luhmann]` — Luhmann orchestrator

| Key                              | Type     | Default       | Meaning                                                                                                                                              | Owner          |
|----------------------------------|----------|---------------|------------------------------------------------------------------------------------------------------------------------------------------------------|----------------|
| `model`                          | string   | `"opus"`      | Model the hosted orchestrator runs. The fallback for `ark luhmann launch --model`, which overrides it for one launch without writing config. Ignored when `command` is set.                | [managed-pty.md](managed-pty.md) |
| `command`                        | []string | *(unset)*     | Replaces the pty child's whole argv when set, bypassing both `model` and ark's own search for `claude` (which runs at every launch and never writes here). For people who know what they're doing: running a particular `claude`, or a throwaway stand-in that exercises the fan-out without spending (a stand-in never claims the seat, so the launch fails at the confirmation gate). Unset, Luhmann works with nothing configured. | [managed-pty.md](managed-pty.md) |
| `context_limit`                  | int      | `80000`       | Token ceiling passed to spawned subagents (used by the subagent's self-recycle check via `ark connections recall context`).                          | [luhmann.md](luhmann.md)   |
| `crash_pause_after`              | int      | `3`           | Consecutive crash count at which the supervisor pauses a class (storm pause `crash-storm`) instead of respawning.                                    | [luhmann.md](luhmann.md)   |
| `quit_early_pause_after`         | int      | `3`           | Consecutive quit-early count (independent counter) at which the supervisor pauses a class (storm pause `quit-early-storm`) instead of respawning.    | [luhmann.md](luhmann.md)   |
| `backoff_seconds`                | []int    | `[1, 5, 30]`  | Seconds to wait between successive crash respawns. Final value applies to attempts beyond the list length, up to `crash_pause_after`.                | [luhmann.md](luhmann.md)   |
| `class.<NAME>.enabled`           | bool     | `true`        | Whether the orchestrator should host this subagent class (e.g. `class.recall.enabled`).                                                              | [luhmann.md](luhmann.md)   |
| `class.<NAME>.pool_max`          | int      | `3`           | Max concurrent pool secretaries the orchestrator stands up for a pooled class (`class.bloodhound.pool_max`, `class.recall.pool_max`). Classes do not share slots.                | [secretary-pools.md](secretary-pools.md) |
| `class.<NAME>.cooldown_seconds`  | int      | `600`         | How long a returned-to-idle pool secretary stays warm before it is eligible for a stop-one directive (damps spawn/stop churn; warm enough that follow-up work in an interactive burst reuses it).      | [secretary-pools.md](secretary-pools.md) |
| `class.<NAME>.request_ttl_seconds` | int    | `900`         | Reap TTL for a stranded CLI-bloodhound request — the watcher drops a request older than this (a client that hit `--timeout` and exited). Generously longer than a typical `--timeout` so a live client is never reaped. | [bloodhound-cli.md](bloodhound-cli.md) |

## `[ui]` — the UI's HTTP server

| Key             | Type | Default | Meaning                                                                                                                       | Owner            |
|-----------------|------|---------|-------------------------------------------------------------------------------------------------------------------------------|------------------|
| `port`          | int  | `4214`  | The UI's HTTP port. `0` means a random port at every start. Read when the UI starts.                                           | [embedded-ui.md](embedded-ui.md) |
| `port_fallback` | bool | `true`  | When `port` is taken: true starts the UI on a random port (logged, shown by `ark status`); false leaves the UI down while the server runs. `ark ui reload` follows the same rule. | [embedded-ui.md](embedded-ui.md) |

## `[schedule]` — scheduling feature

| Key                           | Type     | Default  | Meaning                                                                                       | Owner                   |
|-------------------------------|----------|----------|-----------------------------------------------------------------------------------------------|-------------------------|
| `filter_files`                | []string | `[]`     | Restrict schedule scanning to matching files (tilde-expanded; narrow/carve like search).      | [scheduling.md](scheduling.md)         |
| `exclude_files`               | []string | `[]`     | Exclude files from schedule scanning; carves exceptions to `filter_files`.                     | [scheduling.md](scheduling.md)         |
| `[schedule.tag.<NAME>]`       | table    | —        | Block presence declares `<NAME>` as a schedule tag; the knobs below are optional.             | [scheduling.md](scheduling.md)         |
| `tag.<NAME>.lifecycle`        | string   | `"disk"` | Audit destination: `"disk"`, `"tmp"` (ephemeral, restart-evicted), or `"none"` (fire-only).   | [schedule-lifecycle.md](schedule-lifecycle.md) |
| `tag.<NAME>.log_cap`          | int      | `1000`   | Fired-entry lines kept per chunk before the older half is trimmed.                            | [schedule-lifecycle.md](schedule-lifecycle.md) |
| `tag.<NAME>.default_duration` | string   | `""`     | Span for an untimed value (Go duration or `"all-day"`); unset leaves it point-in-time/all-day. | [scheduling.md](scheduling.md)         |
| `tag.<NAME>.filter_files`     | []string | `[]`     | Per-tag override of top-level `filter_files`.                                                 | [scheduling.md](scheduling.md)         |
| `tag.<NAME>.exclude_files`    | []string | `[]`     | Per-tag override of top-level `exclude_files`.                                                | [scheduling.md](scheduling.md)         |
| `tag.<NAME>.suppress`         | bool     | `false`  | Declare the tag but don't arm it; existing audit history is preserved.                        | [schedule-lifecycle.md](schedule-lifecycle.md) |

## Notes

- **Glob anchoring.** Every path glob here runs through one matcher
  (`ark.Matcher`, doublestar); the keys differ only in what an
  *unanchored* pattern is measured against. **Source-scoped** keys —
  `default_include`, `default_exclude`, `[[source]].include`,
  `[[source]].exclude`, `strategies`, `[[source]].strategies` — take the
  source's own directory as the root, so bare `X` means `SOURCE/**/X`.
  **Rootless** keys — `system_exclude`, `search_exclude`, `[schedule] filter_files` /
  `exclude_files`, and the `[schedule.tag.<NAME>]` overrides — have no
  root, so bare `X` means `**/X` (any depth, any source), and `./X` has
  nothing to anchor to and falls back to the absolute path. `[[source]].dir`
  is neither: it is filesystem *expansion* rather than filtering, and
  rejects `**`. Canonical rules: [main.md](main.md#glob-patterns).
- All durations follow Go's `time.ParseDuration` grammar (`"24h"`,
  `"30m"`, `"30s"`, `"500ms"`). `"0"` is allowed where the
  per-feature spec assigns it special semantics.
- Tables documented as "repeated" use the TOML `[[...]]`
  array-of-tables syntax.
- "Owner" names the per-feature spec that defines the
  behavior. When a knob's contract changes, edit the owner
  spec first, then mirror to this index.
- Saving: when ark writes `ark.toml` (an `ark config` change, a source
  added or removed), it changes only the keys and tables that changed and
  keeps every comment and byte it does not touch. The built-in sources (the
  ark home, the Luhmann project directory) are never written. Owner:
  [config-save.md](config-save.md).
- Live reload: `ark serve` re-reads `ark.toml` on the existing
  config-reload path. A subset of changes are classified
  "deferred" (require restart) and produce an E record; the
  rest take effect on the next operation that consults them.
  See [config-tracking.md](config-tracking.md) for the classification.

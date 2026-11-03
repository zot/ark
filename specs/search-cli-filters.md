# Search CLI Filter Stack

The ark-search UI element has a composable filter stack: a primary
search plus stacked filter rows, each with polarity (with/without)
and mode (contains, fuzzy, regex, tag, files). The CLI cannot
express this. This spec adds a unified filter syntax to `ark search`
that matches the UI's capabilities.

## Filter syntax

The search command accepts mode flags that define the primary search
and any number of additional filters:

```
ark search TERM...
    [-contains TERM]...
    [-fuzzy TERM]...
    [-regex PATTERN]...
    [-tag TAG]...
    [-file-tag TAG]...
    [-about QUERY]...
    [-files GLOB]...
    [-with]
    [-without]
```

### Modes

- `-contains TERM`: substring match on chunk text. Each argument is one term,
  taken exactly as the shell delivered it: a space is part of the term and a
  `"` is a character to match, so `-contains '"x"'` finds the quotes. A
  contains entry with several terms matches a chunk holding every one of them,
  whether the entry is the primary search or a filter row.
- `-fuzzy TERM`: typo-tolerant match on chunk text.
- `-regex PATTERN`: regular expression match on chunk text.
- `-tag TAG`: match chunks whose own text carries a tag accepted by
  the predicate. TAG uses the shared sigil syntax
  `[~|:]NAME [(=|:|~) VALUE]` — see
  [file-tag-filter.md](file-tag-filter.md) for the full table.
  Bare NAME or `:NAME` / `~NAME` with no separator matches any value.
- `-file-tag TAG`: match every chunk on a file that has a matching
  tag somewhere. Same sigil syntax. A file is considered to "have"
  a tag when at least one of its chunks carries that (name, value)
  in its extracted tag set.
- `-about QUERY`: vector similarity match on chunk content.
- `-files GLOB`: match files whose path matches the glob pattern.
  **Path resolution is cwd-relative, done CLI-side.** A glob that is
  *relative* — not starting with `/`, `~`, or `tmp://` — is joined with the
  current working directory by the CLI before dispatch
  (`filepath.Join(cwd, glob)`), so it matches paths under the directory you
  ran `ark` from, the way UNIX tools behave. `/abs/...` matches absolutely,
  `~/...` expands to home, and `tmp://...` (virtual overlay docs) is left
  untouched; to reach outside the cwd use an absolute path or `../`.
  On Windows a glob starting with a drive (`C:\notes\**`, `C:/notes/**`)
  or with `\` is absolute too, and passes through untouched.
  Resolution happens in the CLI because only the CLI knows the cwd — the
  server and the cold-start path both receive already-absolute globs.
  Consequence: a bare `*.jsonl` matches only the cwd's top level; write
  `**/*.jsonl` to exclude jsonls at any depth (UNIX globstar). Same rule for
  `-exclude-files`. (R2958)
  An explicit `-files` filter also changes the default scope: a
  **positive** `-files GLOB` *replaces* the default `search_exclude`
  scope rather than adding to it — so a positive `-files` pointed at a
  path `search_exclude` would normally hide includes it. A
  `-without -files GLOB` subtracts the glob *without* disabling the
  default scope. With no positive `-files` (and no structural
  `filter_files`/`exclude_files`), `search_exclude` applies as the
  default exclude. The fence, `system_exclude`, never yields to `-files`:
  only `--system` lifts it, for that search. Both configs are owned by
  [search-filtering.md](search-filtering.md) §"Default excludes: the fence and
  the noise filter".

### Polarity

`-with` and `-without` are state toggles. Default polarity is
`with`. Everything after `-without` gets `without` polarity until
the next `-with` resets it. `with` means the filter intersects
(chunk must match). `without` means the filter subtracts (chunk
must not match).

### Bare terms

Bare terms (no leading `-`) are shorthand for `-contains`.
Consecutive bare terms, and bare terms following a `-contains`, join that
contains entry as further terms, each kept separate. A mode flag or polarity
toggle closes the current group.

The terms are never joined into one string and split again (Bill,
2026-11-03): that does extra work and loses exactly the boundaries the shell
already drew. So `-contains "format version" 2` is the phrase `format version`
and the term `2`, and the shell's own quoting is how to make a phrase. The
terms reach the search as a list, through a running server too.

### Primary search vs filters

The first filter entry becomes the primary search — it drives the
initial trigram index lookup that produces the candidate result set.
All subsequent entries become chunk-level post-filters that narrow
the results.

**Post-filtering is primary-mode-independent.** The choice of mode for
the primary entry determines *only* the initial candidate set. Every
subsequent filter row — and the default `system_exclude` and `search_exclude` scopes (see
[search-filtering.md](search-filtering.md)) — applies identically to
that candidate set regardless of whether the primary is `-contains`,
`-fuzzy`, `-regex`, `-tag`, `-file-tag`, or `-about`. There is no
primary mode for which post-filters are skipped. In particular the
three index-lookup primaries (`-tag` / `-file-tag` resolve via the tag
index; `-about` ranks via embeddings) do not return their hits
directly: their candidate set passes through the same post-filter
stack and default exclude that the content-scan primaries
(`-contains` / `-fuzzy` / `-regex`) go through.

### The `-parse` flag

`-parse` prints the fully disambiguated command and exits without
searching. Each entry is shown with its explicit mode flag; a contains entry
lists its terms, each quoted (a `"` inside written `\"`) when it holds a space
or a quote or starts with `-`, and other modes show their value the same way.
Polarity toggles are shown at each boundary.

### The `-system` flag

`-system` lifts the `system_exclude` fence for this one search, so ark's own
bookkeeping files (the scheduler's logs) can be looked at:
`ark search -system -files '~/.ark/schedule/*' ark-event-fired`. It is a
conventional flag rather than a filter row, and it is the only way past the
fence: a `-files` row never lifts it, however it is written. It does not touch
the `search_exclude` noise filter, which yields to a positive `-files` as
above. See [search-filtering.md](search-filtering.md).

## Examples

Simple search (unchanged from today):
```
ark search fred
```

Bare terms join one contains entry:
```
ark search fred ethel
# Parsed as: -contains fred ethel   (two terms, both required)
```

Mixed modes:
```
ark search fred -without -tag "status:done" -with -files '*.md'
# Primary: contains "fred"
# Filters: without tag "status:done", with files "*.md"
```

Terms gather again after mode flags:
```
ark search fred ethel -without -tag "status:done" -with -files '*.md' lucy ricky
# Primary: contains fred ethel
# Filters: without tag "status:done",
#          with files "*.md",
#          with contains lucy ricky
```

Escaping flag-like terms:
```
ark search -contains "-bubba" fred
# Parsed as: -contains "-bubba" fred
```

Everything together:
```
ark search fred ethel -without -tag "status:done" -with -fuzzy desi -files '*.md' lucy ricky
# Primary: contains fred ethel
# Filters: without tag "status:done",
#          with fuzzy "desi",
#          with files "*.md",
#          with contains lucy ricky
```

Parse output:
```
$ ark search -parse fred ethel -without -tag "status:done" -with -files '*.md' lucy ricky
ark search -contains fred ethel -without -tag "status:done" -with -files '*.md' -contains lucy ricky
```

## Removed flags

The old file-level filter flags (`--filter`, `--except`,
`--filter-files`, `--exclude-files`, `--filter-file-tags`,
`--exclude-file-tags`, `--except-regex`) are removed from
`ark search`. The filter stack subsumes them:

- `--filter TERM` → `-contains TERM`
- `--except TERM` → `-without -contains TERM`
- `--filter-files GLOB` → `-files GLOB`
- `--exclude-files GLOB` → `-without -files GLOB`
- `--filter-file-tags TAG` → `-tag TAG`
- `--exclude-file-tags TAG` → `-without -tag TAG`
- `--except-regex PAT` → `-without -regex PAT`

These fields remain in `SearchOpts` and the server JSON API
because the Lua UI uses `filter_files`/`exclude_files` for
sidebar source filtering (a structural concern separate from the
user-facing filter stack).

Non-filter flags (`-k`, `--scores`, `--session`, `--chunks`,
`--file-content`, `--tags`, `--wrap`, `--no-tmp`, `--after`,
`--before`, profiling flags) are orthogonal and compose with the
filter stack.

## Help text

The `ark search --help` output groups options by purpose:

1. Filter stack syntax and examples (top)
2. Output format flags
3. Scoring and analysis flags
4. Profiling flags

## Server endpoint

The existing `/search` endpoint (`handleSearch`) accepts a new
`chunk_filters` field in its request body. The server wires it
through `BuildChunkFilters` the same way `handleSearchGrouped`
already does. The flat `[]SearchResultEntry` response format is
unchanged.

## Language and environment

Go. The arg walker is in `cmd/ark/main.go`. The `ChunkFilterRow`
type and `BuildChunkFilters` function are in `search.go`. The
server endpoint is in `server.go`.

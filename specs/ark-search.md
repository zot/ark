# Ark Search Component

Standalone `<ark-search>` web component for tag search and result
display. Extracted from the markdown editor's tag-widget search
panel code.
Language: TypeScript. Environment: browser (custom element).

## What It Is

A custom element (`<ark-search>`) that renders a search interface:
query bar with tag/value fields, result area, and resize handle.
The same element is used by the CM6 markdown editor (inline tag
search panel), the Frictionless search view, and any future host.

## SearchAPI

The component communicates with the server through a `SearchAPI`
interface — the search-relevant subset of HostAPI:

- `search(query, mode?)` — run search, return grouped results
- `tagComplete(prefix)` — tag name completions
- `tagValueComplete(tag, prefix)` — value completions
- `navigate(path)` — open a file
- `showInFolder?(path)` — show in file manager

HostAPI extends SearchAPI with CM6-specific methods (`save`,
`setTags`). The search component depends only on SearchAPI.

### Related Tags and the Bloodhound

Optional methods on SearchAPI add two kinds of search beyond the literal
one. Each is used only when the host supplies it; without them the element
is literal search alone.

- `relatedTags?(query, k?)` — the tag values and terms nearest the query in
  meaning, returns `TagMatch[]` (tag, value, count, score). Served by the
  related-tags lookup ([tag-embeddings.md](tag-embeddings.md), "Related
  Tags").
- `tagFiles?(tags)` — the files carrying each of a list of tag/value pairs,
  returns `SearchResultGroup[]`.
- `hunt?(clue)` — a bloodhound hunt ([bloodhound.md](bloodhound.md)) for the
  clue. Resolves to the hunt's findings, each a path, a line range and the
  hunt's note on it, or to a failure the element can show: no Luhmann
  session is running, the bloodhound pool is busy, or the hunt timed out.

**Related tags.** When `relatedTags` is supplied, each literal search
(contains, fuzzy or regex mode) also asks it for the query's related tags,
in parallel with the literal search. They appear as a single row above the
results, `related: theology · judaeo-christian · lived-theology …`, each
shown as `@tag: value` on hover, best first and at most eight. Clicking one
replaces the base query with a search for that tag and value (the same
search a tag click opens). The row is absent when there are no related tags,
and a newer query replaces it.

**Candidates.** When `tagFiles` is supplied too, the files carrying the top
related tags (at most five) join the results as candidates: shown muted with
a border, among the literal results rather than in a separate section. A
candidate whose path a literal result already shows is dropped; the literal
result takes precedence.

**The bloodhound.** When `hunt` is supplied and the host has not marked
hunting unavailable (see "The hunt can come and go" below), the base query's
mode menu gains `bloodhound`, first in the list. A hunt takes a minute or two and spends a secretary's
work, so in this mode nothing fires as the user types: Enter submits the
query as the hunt's clue. While it runs the results area says it is hunting,
with the seconds elapsed. Its findings replace the results, one group per
file, each finding a chunk at its range, shown as any result chunk is, with
the hunt's note as a caption above it.
A failure replaces the results with a one-line message saying what happened
and, for a missing Luhmann session, that the bloodhound needs one. A new
submission, a change of mode, or an edit of the query abandons the pending
hunt's display; the hunt itself runs to completion on the server. Filter
rows and the related-tags row do not apply in this mode.

**The hunt can come and go.** Only the host knows whether a Luhmann session is
running, so the host says whether hunting is available, and the element
re-reads it whenever it changes: the `bloodhound` choice appears when it becomes
available and goes away when it stops. A host that never says leaves it
available, which is how an element behaved before the setting existed. When it
goes away while `bloodhound` is the selected mode, the element abandons any
pending hunt's display and returns to **the mode the user had before**
`bloodhound` was selected (Bill, 2026-11-12), or to its starting mode when
`bloodhound` was the first mode it had.

**The host can select a mode**, which is how the ark app selects `bloodhound`
when the user starts Luhmann from the UI. Selecting a mode the menu does not
offer (`bloodhound` while hunting is unavailable, or a name that is not a mode)
changes nothing.

Client-side merge: the literal results, related tags and candidates each
arrive separately, and the element merges them as they come.

## Custom Element

`<ark-search>` is a standard HTMLElement (not shadow DOM — it
inherits the host's theme CSS). It accepts configuration through
properties set by the host after creation:

- `api: SearchAPI` — required, the server interface
- `tag: string` — initial tag name (optional)
- `value: string` — initial value filter (optional)
- `huntAvailable: boolean` — whether the `bloodhound` mode is offered, when
  `api` has `hunt`; true unless the host says otherwise. Also the `hunt`
  attribute: `off` makes it false, anything else or no attribute makes it true,
  so a Frictionless binding (`ui-attr-hunt`) can drive it.
- `searchMode: string` — the selected mode; setting it selects that mode if
  the menu offers it. Also the `mode` attribute, applied each time it changes.

The host creates the element, sets properties, and appends it.
The element initializes on `connectedCallback` if `api` is set,
or defers until `api` is assigned.

## What Moves

From `markdown-editor/src/tag-widget.ts`:
- `TagSearchPanelWidget` class → becomes the internal rendering
  of the `<ark-search>` element
- `renderTagSearchResults` function → becomes the element's result
  renderer
- `PanelState` interface → internal element state

What stays in `tag-widget.ts`:
- `TagSearchWidget` (the ▶/▼ button on each tag)
- `createOpenSearchPanels` (CM6 StateField managing panel open/close)
- `buildTagDecorations`, `needsRedecoration` (CM6 decoration logic)
- `StatusWidget` (status dropdown)
- `toggleSearchPanel` effect

The toggle mechanism stays CM6-side. When a tag panel opens,
tag-widget creates an `<ark-search>` element and inserts it as
the block widget content.

From `markdown-editor/src/search-result-view.ts`:
- Stays in markdown-editor — it creates CM6 EditorView instances
  for markdown chunk rendering, which is a CM6-specific concern.
  The `<ark-search>` element uses its own HTML-based result
  rendering (the existing `renderTagSearchResults` approach).

`ark-search-block.ts` stays in markdown-editor — it is a CM6
ViewPlugin extension. It may adopt `<ark-search>` later when the
improved search UI lands, but that is future work.

## Package Structure

`ark-search/` is a sibling directory to `markdown-editor/`:
- `ark-search/src/search-api.ts` — SearchAPI interface + shared types
- `ark-search/src/ark-search-element.ts` — the custom element
- `ark-search/src/index.ts` — exports
- `ark-search/src/ark-search-element.css` — the element's stylesheet,
  hand-written source
- `ark-search/package.json` — no runtime deps (pure DOM)
- `ark-search/tsconfig.json` — same settings as markdown-editor

`markdown-editor/` imports SearchAPI types and the element from
`ark-search/` via relative path import (`../ark-search/src/...`), so
the editor bundle compiles the element in. HostAPI extends SearchAPI.
ark-search also builds a bundle of its own, `dist/ark-search-element.js`,
which the Searching view and the content pages load from the html root.

The ark-search build copies the stylesheet from `src/` into `dist/` beside
that bundle, and the bundle pipeline layers `dist/` into the html root, so
pages load it as `/ark-search-element.css`. The stylesheet lives in `src/`
because `dist/` is build output: ignored by git and fossil alike, and emptied
by `make -C ark-search clean`. Until 2026-11-23 the stylesheet existed only in
`dist/` (gap O271).

## Stacked Filter Rows

Below the base query bar, the element renders stackable filter
rows. Each row narrows or excludes results from the base query.

### Base Query Bar

```
[contains ▾] [search query________________________] [x erase]
  [+ add filter]
```

The mode dropdown selects: `bloodhound` first when the host supplies `hunt`
and hunting is available (see "The bloodhound" above), then contains, fuzzy,
regex, and tag. The base query
drives scoring and ranking.

When opened from a tag click (tag/value properties set), the
base query is pre-filled as `@tag: value` in regex mode. The
tag-specific `@[name]: [value]` bar is sugar for this — it
constructs the regex query and sets the mode to regex.

### Filter Rows

Each row: `[with/without ▾] [mode ▾] [query input] [x remove]`

Modes: contains, fuzzy, regex, tag, files.

- **contains/fuzzy/regex**: free text input
- **tag**: structured `@[name]: [value]` with match mode toggle
  (exact / `.*` regex / `~` fuzzy). Empty value = tag present.
- **files**: comma-separated glob patterns

Filter rows are sent to the server as `chunk_filters` for
contains/fuzzy/tag modes (chunk-level filtering via
ChunkFilter). Regex uses WithRegexFilter/WithExceptRegex.
Files uses the existing path-level resolveFilters.

### Source-Type Bar

The source-type bar (data/project/memory/chats) is a permanent
filter row with specialized presentation — icon toggles instead
of text input. It feeds `filter_files`/`exclude_files` with
path patterns for each source type.

### Precedence Rule

If the user adds any `[files]` filter rows, they entirely
replace the source-type bar's file filters. The source bar
grays out (or shows "overridden"). Remove all `[files]` rows
and the source bar comes back.

## Query Expansion and OR Groups

Any filter row can have an expand button. Clicking it runs a
mode-appropriate expansion and replaces the single row with an
OR group of concrete exact-match rows.

### Expand Mechanism

- **tag/fuzzy mode**: calls `relatedTags` with the filter term,
  gets back `TagMatch[]`, creates one exact-match row per result
- **regex mode**: no expansion (already precise)
- **contains mode**: no expansion
- **files mode**: no expansion

The expand button appears when `relatedTags` is available on the
API. Otherwise hidden.

### OR Group Model

A filter group replaces a single filter row:

```
┌─ OR ─────────────────────────────────────────────┐
│ [with ▾] [tag ▾] @[decision]: [LMDB________] [x] │
│ [with ▾] [tag ▾] @[direction]: [LMDB________] [x] │
└──────────────────────────────────────────────────┘
```

- The group inherits the original row's polarity
- Individual rows can be removed; removing all collapses the group
- The group border and "OR" label distinguish it from regular rows

### Serialization

OR groups serialize as a single regex `chunk_filter` that ORs
the alternatives. For tag groups: `@(decision|direction):\s*LMDB`.
For contains groups: `(term1|term2|term3)`. This maps to the
existing `WithRegexFilter` / `WithExceptRegex` path without Go
changes.

## Filter Persistence

Filters persist across searches within a session (element state).
Named filter stacks can be saved and loaded via a chip bar.

### Chip Bar

```
[+ save] | [ark project x] [no jsonl x] [...]
```

- `[+ save]` prompts for a name and saves the current filter
  groups to localStorage under key `ark-search-filters`
- Each chip loads the saved filter configuration on click
- `x` removes the chip
- `[...]` is a dropdown for overflow when there are many chips
- Chips are JSON arrays of serialized FilterGroup objects

### Storage

`localStorage` key: `ark-search-filters` — JSON object mapping
chip name to serialized filter groups. Works in both standalone
and Frictionless contexts.

## Result Rendering

The element renders each file group as plain HTML:
- File path as clickable link (calls `api.navigate`)
- Show-in-folder button when `api.showInFolder` exists
- One iframe per chunk, of the content view for that chunk alone:
  `/content/PATH?range=RANGE&edit=true&toggle=false&tag-overview=collapsed`
  plus the `highlight=` params below
  ([content-iframe.md](content-iframe.md)). The iframe loads lazily
  when scrolled into view and fades in when the page reports ready.
  So a row shows a chunk exactly as the content view does (a
  markdown chunk in a read-only CM6 editor, a chat chunk by voice),
  and the element itself carries no renderer and no CodeMirror; it
  does not use the `preview` HTML in SearchChunk.

The `preview` field is for the other clients of grouped search: the
markdown editor's search-result view (search-result-view.ts, for
ark-search code blocks) shows it for non-markdown chunks, and Lua
callers receive it.

## Match Highlighting

Iframe chunk previews receive `highlight=<regex>` URL params —
one per regex — that the in-iframe `highlight-extension`
compiles and applies as `Decoration.mark` ranges. The first
render scrolls to the earliest match; later edits to the query
push updated patterns over `postMessage` so the iframe
re-decorates without reloading.

### Non-overlapping highlights

Each highlight regex in the URL param list claims a distinct
range. When the user's query repeats a token (e.g. `patterns OR
... patterns`), `<ark-search>` emits one regex per token, and
the highlighter assigns each one its own occurrence rather than
piling multiple regexes onto the first match.

For tag-anchored regexes of the form
`(?:(?<=\s)|^)@NAME:[^\n]*?(TOKEN)`, the lazy `[^\n]*?` plus a
single `@NAME:` anchor on a line means re-executing the regex
finds the same first match — there is no second `@NAME:` to
anchor at. When a regex's claimed range overlaps a range
already taken by an earlier regex in the list, the highlighter
falls back to a literal search for the captured group's text
past the taken range, bounded to the same line as the original
match. This produces the intuitive behavior — N copies of the
same regex highlight the first N occurrences of the token in
the matched line — without changing the regex contract.

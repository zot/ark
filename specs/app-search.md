# App Search Support

Go-side support for the Frictionless ark app's search UI. These
features are exposed as Lua functions on the `mcp` table — the app
is in-process, so no HTTP round-trip is needed. The app itself is
pure Lua.

## Grouped search — `mcp:search_grouped(query, opts)`

Returns search results grouped by file as a Lua table of tables.
Each element is `{path, strategy, chunks}` where chunks is an array
of `{range, score, preview}` tables. Files sorted by best chunk
score (descending), chunks sorted by score within each file.

### Query and opts

`query` is the search string. `opts` is an optional Lua table:

- `mode` — "contains", "about", "fuzzy", or "combined" (default "combined")
- `k` — max results (default 20)
- `filter_files` — glob pattern to restrict paths
- `exclude_files` — glob pattern to exclude paths

Lua/MCP opts are a **rootless** glob context: the server has no current
directory to anchor against, so a bare pattern means any depth in any
source (`*.md` is every markdown file), exactly as in `ark.toml`. See
[main.md](main.md#glob-patterns).
- `filter_file_tags` — tag name to restrict by
- `exclude_file_tags` — tag name to exclude by

### Chunk object

Each chunk in the grouped response includes:

- `range` — chunk line range (e.g. "5-12")
- `score` — combined score
- `preview` — pre-rendered HTML of the chunk text

Preview rendering uses goldmark for markdown files, JSON pretty-print
for JSON files (when output is under a length threshold), and plain
text with HTML escaping for everything else. Query tokens are
highlighted with `<mark>` tags in all preview formats.

The strategy that indexed the file determines which renderer to use.

## Click to open — `mcp:open(path)`

Opens an indexed file with the system viewer, through ark's one platform
opener ([embedded-ui.md](embedded-ui.md#opening-a-browser-or-a-file)).
Returns immediately — the viewer opens
asynchronously. Errors if the path is not an indexed file.

## Indexing state — `mcp:indexing()`

Returns a Lua array of source directory paths currently being indexed
(scan or refresh in progress). Empty table when idle.

The app polls this at 250ms intervals to show/hide spinners on
sources in the UI.

## Message inbox — `mcp:inbox(show_all)`

Returns cross-project messages as a Lua table of tables. Each element
is `{status, to, from, summary, path, requestId, kind, responseHandled,
requestHandled, statusDate}`. Messages come from files in `requests/`
directories that have an `@status:` tag.

`show_all` is an optional boolean (default false). When false,
completed/done/denied messages are excluded. Archived messages are
always excluded.

Results are sorted: open messages first, then alphabetically by path.

The summary comes from the `@issue:` tag. For responses without an
issue tag, the `@ark-response:` ID is used instead.

## JSON parsing — `mcp:parseJson(str)`

Parses a JSON string and returns the corresponding Lua value. Objects
become tables with string keys, arrays become tables with integer
keys, strings/numbers/booleans map directly, null becomes nil.

Returns nil + error string on parse failure.

## JSON file reading — `mcp:readJsonFile(path)`

Reads a file from disk and parses its JSON content into a Lua table.
Same conversion rules as `parseJson`. Combines `io.open` + `parseJson`
in a single Go call — no temp variables in Lua.

Returns nil + error string on read or parse failure.

## Bulk tag write — `mcp.setTags(path, tags)`

Sets multiple tags on a file in one call. `path` is the file path.
`tags` is a Lua table of `{name = value}` pairs.

Reads the file, parses the tag block, sets each tag via
`TagBlock.Set`, then writes the file back. If the tag name is
"status", also auto-sets "status-date" to today (YYYY-MM-DD),
matching the CLI `ark tag set` behavior.

Returns true on success, nil + error string on failure.

Uses dot syntax (no self parameter).

## Read message — `mcp.readMessage(path)`

Reads a message file and returns its structured content as a Lua
table. The file is parsed via `TagBlock.Parse`. The result table
contains:

- `tags` — a Lua table of tag name/value pairs from the tag block
  only (not body content)
- `html` — the body (everything after the tag block) rendered as
  HTML via goldmark

Returns nil + error string on read or parse failure.

Uses dot syntax (no self parameter).

## HTTP endpoint removal

The HTTP endpoints `POST /search/grouped`, `POST /open`, and
`GET /indexing` are removed. All three operations are available
only as Lua functions on the mcp table. The app is in-process
and does not need HTTP for these operations.

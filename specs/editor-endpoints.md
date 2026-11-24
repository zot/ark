# Editor HTTP Endpoints

Go HTTP endpoints that serve the standalone markdown editor's HostAPI.
Language: Go. Environment: ark server (HTTP mux on unix socket + HTTP port).

## Context

The markdown editor component communicates through a HostAPI interface.
When embedded in Frictionless, the host wraps in-process Lua calls.
When standalone, the host wraps HTTP calls to these endpoints.

The Lua equivalents already exist: `mcp:search_grouped`, `mcp.setTags`.
These endpoints expose the same operations over HTTP for the standalone
editor, plus new ones (tag completion, value completion, file save)
that the Lua side doesn't need yet.

## Grouped Search — `POST /search/grouped`

Restore the grouped search HTTP endpoint that was removed when the app
went in-process (see specs/app-search.md "HTTP endpoint removal").

Request body:

```json
{
  "query": "string",
  "mode": "combined|contains|about|fuzzy",
  "k": 20,
  "session": "optional-session-name",
  "filter_files": ["glob"],
  "exclude_files": ["glob"],
  "filter_file_tags": ["tag"],
  "exclude_file_tags": ["tag"],
  "filter": ["fts-query"],
  "except": ["fts-query"]
}
```

**Contains text is read like a shell command line** (Bill, 2026-11-03). The
search field is typed text, so a `contains` string, the primary's in
`contains` mode and each `contains` row's in `chunk_filters`, is split into
terms by the shell's rules for double quotes, and the terms then search as
`ark search`'s do ([search-cli-filters.md](search-cli-filters.md)): a chunk
must hold every one, each as written. So the UI and the CLI read the same words
the same way.

- Unquoted spaces separate terms.
- A double-quoted run keeps its spaces, and joins the unquoted text touching it
  into one term: `foo"bar baz"` is `foobar baz`.
- Outside quotes, `\` makes the next character literal: `\"` is a quote, `\ ` a
  space.
- Inside quotes, `\"` is a quote and `\\` a backslash; any other backslash is
  itself. So `"\"hello\""` is the term `"hello"`, quotes included.
- An unterminated quote runs to the end; a trailing lone backslash is itself.

Single quotes are ordinary characters. The tokenizer lives in ark, at this
endpoint and the Lua `mcp.search_grouped` bridge, not in microfts2's query
syntax, because ark builds query strings of its own (the librarian's
`@tag: value` searches) whose values can hold Windows paths.

Response: array of grouped results. Each chunk includes the fields the
editor needs:

```json
[{
  "path": "string",
  "strategy": "string",
  "chunks": [{
    "range": "5-12",
    "score": 0.85,
    "content": "raw chunk text",
    "contentType": "markdown|text|json|code",
    "preview": "<rendered HTML>"
  }]
}]
```

The `content` field is the raw chunk text (already available from
FillChunks). The `contentType` is derived from the strategy that
indexed the file: "markdown" for markdown strategy, "json" for
chat-jsonl, "code" for bracket/indent chunkers, "text" for
everything else. The `preview` field is the existing pre-rendered HTML.

Uses `SearchGrouped` which already handles mode dispatch, session
scoping, and multi-strategy search. The enhancement is adding
`content` and `contentType` to `GroupedChunk`.

## Tag Completion — `POST /tags/complete`

Return tag names matching a prefix, sourced from D (definition)
records in the index.

Request:

```json
{
  "prefix": "sta"
}
```

Response:

```json
[{
  "name": "status",
  "description": "Lifecycle state of a work item"
}]
```

D records are tag definitions extracted from `@tag: name description`
lines in indexed files. The existing `Store.ListTagDefs` scans all
D records. This endpoint filters by prefix and deduplicates by tag
name (multiple files can define the same tag — use the first
description found).

If prefix is empty, return all known tag names (from T records via
`TagList`) with descriptions filled from D records where available.

## Tag Value Completion — `POST /tags/values`

Return known values for a specific tag, optionally filtered by prefix.

Request:

```json
{
  "tag": "status",
  "prefix": "in"
}
```

Response:

```json
[{
  "value": "in-progress",
  "count": 12
}]
```

Values come from scanning F (per-file tag count) records and reading
the actual tag values from indexed files. Since the index stores tag counts
but not tag values directly, this requires reading F records for the
tag to get file IDs, then extracting values from those files.

An alternative: during indexing, also store tag values in the index. This
would make value completion fast. But for now, scan files — tag
completion is interactive and the result set is small enough.

## File Save — `POST /save`

Write file content and trigger re-indexing.

Request:

```json
{
  "path": "/absolute/path/to/file.md",
  "content": "new file content"
}
```

Response: 200 OK once the file is written and re-indexed.

The path must be an indexed file; a save is refused with 403
otherwise, and the server logs each refused save with its path and
reason, so a refusal is visible in `ark.log` as well as to the page.

After writing the content, the save re-indexes the file the way the
watcher does: the reading and chunking run off the database actor,
with the strategy the file was indexed with, and the response waits
until the file is stored, so a search right after the save finds the
new text. The watcher sees the same write and asks for the same file;
the two requests coalesce into one re-index rather than running twice.

If the re-index fails (the file cannot be read or chunked, the store
fails, or the new content yields no chunks at all), the file is still
saved but the index keeps its old content. The save succeeded, so it
answers 200, with a JSON body carrying the warning:
`{"indexWarning": "the file was saved, but the index still has its old
content: CAUSE"}`, where the cause is the error without the layers that
only name an operation and the path (as `ark add` reports one); the
server logs the full error. A clean save answers 200 with an empty
body. A client that only checks for success treats a warned save as
saved, which it is; the page also shows the warning. A refused save
keeps its non-2xx status.

## Set Tags — `POST /set-tags`

Atomically update tags in a file's tag block.

Request:

```json
{
  "path": "/absolute/path/to/file.md",
  "tags": {
    "status": "completed",
    "priority": "high"
  }
}
```

Response: 200 OK on success.

Reads the file, parses the tag block, sets each tag (including
auto-setting `status-date` when `status` changes), writes the file
back. Same logic as the Lua `mcp.setTags` function. The watcher
picks up the change for re-indexing.

## CORS

All editor endpoints must set CORS headers when the HTTP port serves
the browser UI. The browser loads from `localhost:PORT` and calls the
same origin, so this may not need explicit CORS — but if the editor
is loaded from a different origin (e.g. file://), the endpoints
should allow it. Use the same CORS policy as the existing HTTP port.

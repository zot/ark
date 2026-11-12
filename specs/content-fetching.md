# Content Fetching

Serve indexed files through the UI server for browser consumption.
Language: Go. Environment: ark UI server (HTTP port, browser-facing).

## Context

Ark's API server (unix socket) already has `POST /fetch` for JSON
content retrieval. These new routes live on the **UI server** (HTTP
port) registered via `Runtime.UIHandleFunc`, making indexed content
directly accessible to the browser.

Three routes serve the same content at different levels of
richness. Together they let the browser show any indexed file —
markdown files get the full CodeMirror 6 editor experience,
everything else gets a reasonable presentation.

### PATH in a URL

PATH is the file's absolute path in slash form behind a single `/`, so a Unix
path reads as itself (`/content/home/me/x.md`) and a Windows path keeps its
drive (`/content/C:/Users/me/x.md`), the convention `file:///C:/` URLs use. The
routes drop the `/` in front of a drive. Every place that builds one of these
URLs builds it this way: the server's link and image rewrites, `@link`
rendering and `/raw` URLs, the search element's result links and previews, the
tag overview's source links, the content pages themselves, and the ark app.
Gluing the prefix straight onto a Windows path gives `/contentC:/…`, which no
route matches. A content page reads its own file path back from its URL with
the inverse rule, since saving and tagging need the file's path, not its URL
form.

### One rule for a content link

ark keeps the PATH rule above in one Go function, and everything that turns a
file into a `/content` link asks it rather than spelling the rule again: the
markdown renderer, the ark app's Lua (through `mcp.contentURL`), and browser
code (through `POST /content-links`). A writer of a document, Luhmann
included, therefore never needs to know ark's URL scheme: it writes an
ordinary `file://` link, and ark turns it into a `/content` link where it is
shown.

The function takes either an absolute path or a `file:` URL:

- **A path** must be absolute: starting with `/`, or with a drive on Windows.
  A relative path is an error, since nothing says what it is relative to.
- **A `file:` URL** may name no host or `localhost` (`file:///home/me/x.md`,
  `file://localhost/home/me/x.md`); any other host is an error, because ark
  serves only its own machine's files. Percent-encoding is decoded, and a
  Windows URL's `/` in front of the drive (`file:///C:/Users/me/x.md`) is
  dropped to give the path. Any other scheme is an error.

The answer is `/content` and the PATH form above, percent-encoded so a name
holding a space, `#` or `?` survives the trip. A **fragment passes through
unchanged** (`file:///home/me/x.md#L10-20` keeps `#L10-20`). There is no
line-range convention yet: `?range=` resolves only one chunk's exact range,
and a span needs `/content`'s start-and-end form, so the mapping waits for that
(Bill, 2026-11-12).

**`mcp.contentURL(ref)`** returns the link, or `nil, err` for a ref the rule
refuses.

**`POST /content-links`**, on the UI port, converts many at once, so a page
holding many file links asks once rather than once per link. The body is a JSON
array of strings, each a path or a `file:` URL, and the answer is an array in
the same order, one object per entry: `url` (the `/content` link, empty when the
entry failed), `indexed` (whether ark has the file indexed), `path` (the file's
path, which `<ark-link>` needs to open the file in the desktop's viewer; empty
when the entry failed), and `error` (why the entry failed, absent when it did
not). A failed entry fails alone; the rest
are answered. Only a body that is not a JSON array of strings fails the
request as a whole.

## `/fetch/PATH` — JSON content retrieval

Returns file content as JSON, same as the existing `POST /fetch`
on the API mux but as a GET with the path in the URL. This is the
programmatic access point — the markdown editor's HostAPI or any
JavaScript code can fetch content without form-encoding a POST body.

Request: `GET /fetch/absolute/path/to/file.md`

Response:

```json
{
  "path": "/absolute/path/to/file.md",
  "content": "raw file content",
  "contentType": "markdown"
}
```

The `contentType` is derived from the file's indexing strategy,
same mapping as the editor endpoints (markdown, text, json, code).
The path must be within an indexed source — 404 if not found, 403
if not indexed.

## `/content/PATH` — rich presentation

Returns an HTML page that presents the file based on its content
type. This is what you'd link to or open in a browser tab.

- **Markdown**: an HTML shell that loads the CodeMirror 6 markdown
  editor bundle (`ark-markdown-editor.js`). The shell fetches
  content from `/fetch/PATH` and creates an `ArkEditor` instance
  with a HostAPI wired to the editor HTTP endpoints (`/search/grouped`,
  `/tags/complete`, `/tags/values`, `/save`, `/set-tags`). The editor
  handles rendering, tag widgets, completion, and save.

- **Other types**: a minimal HTML page with the raw content in a
  `<pre>` block. Future enhancement: syntax highlighting for code,
  rendered HTML for `.html` files, image display for images.

Request: `GET /content/absolute/path/to/file.md`

Response: HTML page (Content-Type: text/html).

## `/raw/PATH` — raw content

Returns the file content verbatim with an appropriate Content-Type
header (text/markdown, text/plain, application/json, etc.). No
wrapping, no JSON, no HTML shell. This is for downloading,
curl, or embedding in an iframe.

Request: `GET /raw/absolute/path/to/file.md`

Response: raw file bytes with mime-type Content-Type header.

## Route Registration

Routes are registered via `srv.uiRuntime.UIHandleFunc()` after the
UI engine starts. They share the UI server's HTTP port (the same
port the browser loads the Frictionless app from). The handlers
need access to the DB actor for `IsIndexed` checks and file reads.

## Path Validation

All three routes validate that the requested path is within an
indexed source directory — not that the file itself is indexed.
This is broader than `handleSave`'s check because content routes
need to serve non-indexed assets (images, CSS, etc.) that live
alongside indexed files. For example, a markdown file may embed
`![diagram](./arch.png)` where the image isn't indexed but lives
in a source directory.

Paths are cleaned via `filepath.Clean` and must be absolute. The
check walks configured sources to see if the path falls under any
of them.

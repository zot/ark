# Content Iframe Previews

Query parameters on the `/content/` endpoint that enable search
result chunks to be rendered as iframes with the full CM6 editor.
Language: Go (server), HTML/JS (template). Environment: ark server,
browser.

## Query Parameters

`GET /content/PATH?range=RANGE&edit=true&toggle=false`

- **range=RANGE** — serve only the chunk's content identified by
  the range label (same opaque string from `SearchChunk.range`).
  The server resolves this using microfts2's chunk cache. A range
  that is not one of the file's chunks is an error (404) that names
  the range and the file. It used to fall back to the whole file
  silently, which hid the mistake: a span such as `1379-1380` on a
  chat transcript rendered all 629,588 bytes as though that had been
  asked for (measured 2026-11-03). A chunk the index holds but the
  file's chunker no longer produces is not an error; it shows the
  stale-chunk placeholder.

- **end=END** — with `range`, serve a **run of chunks**: the chunk
  at `range` through the chunk at `end`, inclusive, in file order.
  Both are exact chunk ranges, the form `range` already takes, so no
  line-span notion is added. This is what shows a bloodhound answer
  that spans several JSONL lines of a chat transcript as one slice.
  `end` naming a chunk before `range`'s is an error (400), as is
  `end` without `range`; an `end` that is not one of the file's
  chunks is an error (404) like a bad `range`. `end` equal to
  `range` is the single-chunk view. A run is read-only: the pencil
  is hidden and `edit=true` is ignored, since the editor edits one
  chunk or the whole file. The run renders each chunk the way the
  whole-file view does, stale chunks as placeholders.

  (`/fetch/PATH?range=` still falls back to the whole file. The page
  asks `/fetch` only for the view it was served, so a range `/content`
  refused never reaches it.)

- **edit=true** — load the CM6 editor immediately in read mode
  (interactive tag widgets, ark-search blocks). Skips the static
  goldmark HTML view. The editor content is the chunk text (or
  full file if no range).

- **toggle=false** — hide the pencil/eye toggle button. The page
  is an embedded preview, not a standalone editor.

## Template Changes

`contentShellData` gains boolean fields: `HideToggle`, `AutoEdit`,
`IsChunk`. The template:
- Hides `#toggle-btn` when `HideToggle` is true
- When `AutoEdit` is true: hides `#content`, shows `#editor`,
  auto-loads the CM6 editor on page load (no click needed)
- When `IsChunk` is true: the `api.save` and `api.navigate`
  behaviors adjust for chunk context (save disabled, navigate
  posts to parent)

## Auto-Height for Iframes

When loaded inside an iframe (`window !== window.parent`), the
content page posts its body height to the parent via
`postMessage({type: 'ark-content-height', height: N})` on load
and resize. The parent `<ark-search>` element listens and resizes
the iframe.

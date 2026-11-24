# Content View/Edit Toggle

Upgrade `/content/` for markdown files from edit-only (CodeMirror 6)
to a read-first experience with on-demand editing.
Language: Go (server-side rendering), TypeScript (client-side toggle).
Environment: ark UI server.

## Context

Currently `/content/PATH` for markdown files loads an HTML shell that
immediately creates a CM6 editor. This is heavy for just reading a
file. The new behavior renders markdown server-side via goldmark
(already a dependency) and provides a toggle button to switch into
an ink-mde editor when editing is needed.

## Read View (default)

`/content/PATH` for markdown files returns an HTML page with the
markdown rendered to HTML by goldmark on the server. The rendered
HTML appears in a scrollable content area.

Links and images in the rendered HTML are rewritten so they work
through ark's content routes:

- Relative image `src` → `/raw/BASEDIR/src` (serves the image
  through the raw endpoint)
- Relative link `href` ending in `.md` → `/content/BASEDIR/href`
  (navigates to another rendered markdown page)
- A `file:` link `href` → its `/content` link, and a `file:` image `src`
  → its `/raw` URL, by the one rule in
  [content-fetching.md](content-fetching.md) ("One rule for a content
  link"). The file on disk is untouched; only the rendered page changes. A
  `file:` URL the rule refuses (another host, say) is not rewritten, and the
  renderer, which does not trust the `file:` scheme, renders it as an empty
  link. Before this rule every `file:` link rendered that way.
- Other absolute paths and external URLs are left unchanged

Org's `[[file:…]]` links are not rewritten: an `.org` file renders as plain
text, and its links become live when it gets a renderer of its own (Bill,
2026-11-12).

BASEDIR is the directory portion of the requested file's path.

A pencil icon button sits at the upper right of the page. Clicking
it switches to Edit View.

The pencil is offered only for a file a save would accept: one in the
index, which is the check save itself makes, and one that is writable
(not a read-only strategy, and surviving re-encoding). The content
view opens any file under a source, indexed or not, so without this a
file outside every source pattern, such as ark's bundled
`~/.ark/resources/intro.md`, would open in the editor and refuse every
save.

**An open button** (the `box-arrow-up-right` icon) sits beside the
pencil, on markdown and plain pages alike, and opens the file in the
desktop's own viewer through ark's one platform opener, as the source
tree's file links did before they went to `/content`. It shows only when
the page was requested from the server's own machine (a loopback
address), since the opener runs on the server and would open a window in
front of nobody for a browser elsewhere; only for an indexed file, the
rule `mcp.open` follows; and not on an embedded preview (`toggle=false`).
The button calls `POST /file/open` on the UI port with the file's path,
which enforces the same two rules itself: a request from another machine
is refused (403), and so is a file that is not indexed (403). (Bill,
2026-11-12.)

## Edit View

Clicking the pencil button:

1. Fetches the raw markdown from `/fetch/PATH`
2. Creates an ink-mde editor instance with ark extensions (tag
   parser, tag widgets, tag completion, search blocks — same
   extensions as the CM6 editor but composed via ink-mde plugins)
3. Replaces the rendered content area with the editor
4. The pencil button becomes an eye icon

The ink-mde spike (`markdown-editor/src/ink-spike.ts`) already
demonstrates composing ark extensions with ink-mde. This needs to
be integrated into the main bundle alongside the existing CM6 editor.

The editor wires to the same HostAPI endpoints as the current CM6
shell: `/search/grouped`, `/tags/complete`, `/tags/values`,
`/file/save`, `/tags/set`.

Ctrl+S saves via the HostAPI.

A refused save says so. When the server rejects a save, the page shows
the server's reason and the text stays unsaved: the document is still
dirty, so returning to read view prompts again rather than discarding
the edit. A save is never taken as done until the server has accepted
it.

A save the server accepted but could not re-index is saved, and the page
treats it as saved: the text is no longer dirty, and returning to read view
leaves Edit View as after any save. The page then shows the server's warning
(that the index still has the file's old content, and why), so the person
knows a search will not find the new text yet. This holds for every way of
saving: the eye button, Ctrl+S, and the editor's own Mod-S.

## Returning to Read View

Clicking the eye button:

1. If the document has been modified since last save, prompts
   "Save changes?" with Save / Discard options
2. If Save: saves via HostAPI, then reloads the page (gets fresh
   goldmark rendering from server). If the save is refused, the page
   reports it and stays in Edit View, with the edits intact
3. If Discard: reloads the page without saving
4. If not dirty: reloads the page

Reloading is the simplest correct approach — it guarantees the
goldmark rendering reflects the saved state.

## Bundle Changes

The `ark-markdown-editor.js` bundle needs to export both:

- `createArkEditor` (existing CM6 editor, used by Frictionless app)
- `createInkArkEditor` (ink-mde editor with ark extensions)

The `/content/` HTML shell loads the bundle and calls
`createInkArkEditor` when the user clicks the pencil button.

**The editor's light or dark appearance follows the page it sits in**, not
the browser's preference. `createInkArkEditor` reads the text color its host
element inherits when the editor is created: light text means ark is showing
a dark theme, so the editor takes ink-mde's dark appearance, and dark text
means the light one. A color it cannot read leaves ink-mde's own choice
(`auto`). The browser's preference cannot be used: inside a chunk preview's
iframe, `prefers-color-scheme` reports light even when the browser prefers
dark, because an iframe takes its color scheme from the embedding page, and
ark's pages declare none. Measured 2026-11-12: a blockquote in a chunk preview
got ink-mde's `#f5f5f5` background under ark's `rgb(224,224,232)` text, and
was readable only when selected. Reading the host's color covers the content
pages, the chunk previews and the Curation pin editor in every theme, with no
`color-scheme` declaration on each page. The appearance is read once, at
creation; an editor open across a theme change keeps the one it started with.

## Tag Line Rendering

Tag lines (`@name: value`) must end with two trailing spaces so
markdown renderers produce line breaks. This applies everywhere:
GitHub, goldmark, any viewer.

- `TagBlock.Render()` appends two spaces before the newline.
- `ParseTagBlock` trims trailing spaces from values on parse to
  prevent accumulation across parse→render round-trips.
- `NormalizeTagLines(data)` normalizes any tag line in arbitrary
  content to end with exactly two trailing spaces.
- Three call sites: `handleSave` (on write to disk),
  `renderMarkdownForContent` (before goldmark, safety net for
  hand-edited files), and the editor JS (before loading into
  ink-mde — marks dirty if content changed).

## Template Externalization

The content HTML shells (`content-markdown.html`,
`content-plain.html`) live in `~/.ark/html/` as Go
`html/template` files. They are read from disk on each request so
CSS changes take effect immediately on reload — no binary rebuild.

Templates include the full theme stack (base + all theme CSS
files) and set the active theme class from localStorage, matching
the main ark app.

## Non-markdown files

No change — non-markdown files still get the `<pre>` presentation.

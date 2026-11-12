# The `<ark-link>` element

A link to a file that a page writes without knowing ark's URL scheme.
Language: TypeScript (browser), in the ark-search bundle. Environment: ark's
content pages and the ark app's views, which load that bundle.

## Why

Luhmann writes a bloodhound's results as an ordinary document with `file:`
links, and the markdown renderer rewrites those (see
[content-view-edit.md](content-view-edit.md)). HTML that ark does not render
through goldmark, such as an app view's own markup, needs the same rule
without restating it. `<ark-link src="file:///home/me/x.md">notes</ark-link>`
asks the server for the link instead of computing it, so the one rule in
[content-fetching.md](content-fetching.md) ("One rule for a content link")
stays the only one.

## Resolving

The element hands its `src` (a path or a `file:` URL) to one shared resolver
for the page. The resolver queues refs and sends them together: the first ref
queued schedules a flush in a microtask, so every link a render produces goes
in a single `POST /content-links`; links connected after a flush start the next
batch; and a ref queued twice in one batch is sent once, both elements getting
its answer. Each answer carries the `/content` link, whether the file is
indexed, the file's path, and an error when the ref was refused. A failed
request answers every ref in its batch as failed.

The element **is** the link: it does not wrap or create an `<a>`. It is
focusable, has the link role, and carries the resolved URL. Its text is
whatever the page put inside it.

## Behaviour

- **Click** (or Enter) goes to the file's `/content` page, in the same tab
  unless the element has `target="_blank"`, which opens a new one.
- **Ctrl-click** (Cmd-click on macOS) opens the file in the desktop's own
  viewer through `POST /file/open`, which works only for a request from the
  server's own machine and an indexed file (R3939); a refusal is logged to the
  console and nothing else happens.
- **Hovering** for half a second shows a preview: the file's `/content` page,
  from the top, in a small frame beside the link, with the editor controls
  hidden (`toggle=false`). There is one preview frame per page, reused by every
  link, and it goes when the pointer leaves the link. A `file:` URL's fragment
  is not mapped to a chunk, so the preview does not scroll to it.
- **Missing.** A link ark cannot serve (the ref was refused, or the file is not
  indexed) is marked missing: drawn struck through and muted, its title saying
  why, and neither clickable nor previewed.

(Bill, 2026-11-12: all three extras, Ctrl/Cmd-click for the desktop, the
preview from the top, and the ark-search bundle.)

# ArkLink
**Requirements:** R3942, R3943, R3944, R3945, R3946

`<ark-link src="…">`: a link to a file resolved by the server's one rule (R3925), shipped in the ark-search bundle. `ark-link.ts` is the element; `link-batch.ts` holds its pure rules.

## Knows
- answer: the resolved `{url, indexed, path, error}` for the current `src`, or null while it resolves.
- (page-wide) the resolver, one per page; the preview frame, one per page; one injected `<style>`.

## Does
- resolve: hand `src` to the page's resolver (`createLinkBatcher`), which batches refs into `POST /content-links`: the first ref queued schedules a microtask flush, a repeated ref in a batch is sent once, refs after a flush start the next batch, and a failed request fails its whole batch (R3942). An answer arriving for a superseded `src` is dropped.
- apply: a live answer makes the element the link itself (link role, tab stop, `href` attribute, the path as its title); a missing one (refused or not indexed, `isMissing`) strikes it through, removes the tab stop, and titles it with the reason (R3943, R3946).
- follow: click or Enter goes to the `/content` URL, same tab unless `target="_blank"` (R3943).
- openInDesktop: Ctrl- or Cmd-click posts the answer's path to `POST /file/open`; a refusal is logged (R3944).
- preview: after half a second of hover, the shared frame shows `previewURL(url)`, the file from the top with `toggle=false`; leaving hides it; a missing link never previews (R3945).

## Collaborators
- Server: `POST /content-links` (R3928, R3941) and `POST /file/open` (R3939).
- ArkSearchElement: its bundle entry imports and so registers the element.

# ContentHost
**Requirements:** R3917-3920

The SearchAPI implementation inlined in the standalone content pages
(`content-markdown.html`, `content-plain.html`): the object each page hands
the `<ark-search>` elements it hosts, wrapping ark's HTTP endpoints. Not a
class; a page-level object literal, one per page.

## Knows
- nothing beyond the page's origin; every call is a fetch

## Does
- search / searchFiltered / tagComplete / tagValueComplete / navigate: the
  literal-search methods, over `/search/grouped`, `/tags/complete`,
  `/tags/values`
- relatedTags(query, k): `POST /search/related`; an error answer resolves to
  no entries, so the related row stays empty (R3917)
- tagFiles(tags): `POST /search/related/files`, flattening the per-pair
  groups into one list (R3917)
- hunt(clue): `POST /bloodhound/search {payload: clue}` (the clue alone: no
  scope, depth, want or globs, so the hunt runs with the defaults; R3920), then `GET
  /bloodhound/result?id=…`; 503 → failure no-luhmann, 429 → busy,
  `X-Bloodhound-Timeout` → timeout; each JSONL line already carries the
  finding's `path`, `range` and `note` (R3918)
- page CSS: `overflow: auto` on `html` only, in `content-markdown.html`
  (R3919)

## Collaborators
- ArkSearchElement: consumes this object as its SearchAPI
- Server: the endpoints it wraps

## Sequences
- seq-related-tags.md
- seq-search-hunt.md

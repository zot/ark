# ArkSearchElement
**Requirements:** R1356-1364, R1366, R1367, R1372, R1377, R1386, R1390-1393, R1406-1422, R1435-1455, R1457-1459, R1464-1466, R1472-1475, R1682-1690, R1746, R1748, R1750-1754, R1937, R2442-2455, R2472, R3622, R3655, R3903-3906, R3908-3916, R3929-3932, R4016, R4017, R4050

Custom element (`<ark-search>`) that renders a tag search panel
with query bar, results area, and resize handle. Pure DOM — no
CM6 dependency.

## Knows
- its packaging: its own esbuild bundle `dist/ark-search-element.js`, served at the html root for the Searching view and the content pages, and compiled into the editor bundle from source as well (R4016); its stylesheet is tracked source `src/ark-search-element.css`, which the ark-search build copies into `dist/` (R4017)
- the SearchAPI implementation (set by host)
- initial tag name and value (set by host)
- current search mode (tag, contains, fuzzy, regex, and bloodhound when the host supplies `hunt`) and its base-query state
- base tag state: name, value, value match mode, name match mode (contains/exact)
- per-row filter state, including per-row tag name match mode
- search results by source: literal (phase 1), candidates (phase 2), or a hunt's findings
- the related tags of the current query, for the related row
- the pending hunt: its generation and start time, for the elapsed counter and for abandoning (R3909, R3912)
- which phases are available (checks for optional SearchAPI methods)
- tag boundary heuristic `(^|\s)@NAME:` and tag name char class `[\w.-]`
- per-path result cache (`resultEls`): group element, chunk signature, highlight signature, current phase
- `docCache: Map<src, Promise<PDFDocumentProxy>>` — shared document cache for descendant `<pdf-chunk>` elements (R1682)
- `pageCache: Map<string, Promise<{url, w, h}>>` keyed by `src|page|scaleBand` — shared page-image cache (R1682)
- `blobUrls: string[]` — every `createObjectURL` value, used for cleanup (R1682)
- `textContentCache: Map<string, Promise<TextContentResult>>` keyed by `src|page` — shared PDF.js text-content cache so chunks sharing a page share the scan (R1748). Carries `{items, joined, offsets, tagRects}` — tag detection runs once and is cached with the scan (R1741)
- `themeColors` — cached `{name, value, punctuation, fontFamily, bg}` descriptor sampled from a hidden representative `<ark-tag>` element (R1750)

## Does
- contentURLPath(p): result links and preview iframes build `/content` + the path's URL form, never the prefix glued to the path (R3655).
- renders query bar: mode dropdown, swappable inputs (structured tag fields or free text input), clear, close
- in tag mode, renders `@ [~/=] name : [Aa/.*/~] value` — name match toggle between `@` and the name input
- renders scrollable results area with grouped results; each chunk is a lazily loaded iframe of `/content/PATH?range=…&edit=true&toggle=false&tag-overview=collapsed` plus `highlight=` params, so a row shows the chunk as the content view does and the element has no chunk renderer (it ignores SearchChunk `preview`) (R3622)
- renders drag-to-resize handle
- debounced search on input (300ms), immediate on Enter
- in tag mode, sends the primary tag predicate as `primaryTagQuery` (sigil form `[~|:]NAME[(=|:|~)VALUE]`); the server's shared TagMatcher resolves chunkIDs via V/F records and bypasses FTS (R2442, R2453)
- filter rows of mode `tag` and `file-tag` serialize to `chunk_filters` entries carrying the same sigil query — one mode covers exact/contains/regex on each side (R2442, R2452, R2453)
- computes a list of highlight regexes (one for the tag name prefix, one per value token) and appends them to iframe preview URLs as repeated `highlight=` query params
- play-button path (`set tag()`) forces name match to exact — exploring "that one tag"
- for a literal search (contains, fuzzy, regex), fires `search` and, when supplied, `relatedTags` in parallel (R3903)
- renders the related row above the results: `related:` then at most eight entries best first, each titled `@tag: value`; absent when empty, replaced by a newer query (R3904)
- a related entry's click sets tag mode with that tag and value and runs it, the path a tag click takes (R3905)
- with `tagFiles` too, asks it for the top five related entries and merges the groups as candidates (R3906)
- merges results client-side, deduplicating candidate paths that overlap literal results (R1390, R1391)
- the mode menu (`mode-menu.ts`, pure): offers `bloodhound` first when `hunt` exists and the host says hunting is available (R3929). The host says so through `huntAvailable` or the `hunt` attribute (`off` hides it; absent leaves it on, so a host that never says keeps today's behaviour), and every change rebuilds the menu (R3930). When `bloodhound` goes away while selected, the pending hunt's display is abandoned and the mode before `bloodhound` returns, remembered as each change into it happens, or the starting mode when it was first (R3931). The host selects a mode with `searchMode` or the `mode` attribute; an unoffered mode changes nothing, and one set before init is applied at init (R3932).
- in bloodhound mode (offered per R3929): typing fires nothing, Enter calls `hunt(query)` (R3908); the results area shows "Hunting… Ns", ticking each second (R3909); findings replace the results as one group per path, each finding a chunk iframe at its range under a caption holding its note (R3910); a failure becomes a one-line message, naming the need for Luhmann on `no-luhmann` (R3911); a newer submission, a mode change or a query edit bumps the generation so the pending result is dropped on arrival (R3912); filter rows and the related row are hidden (R3913)
- diffs results by path on every render (R1464): reuses cached group elements and iframes when chunks match; updates phase class in place when only the phase changes; reorders siblings with `insertBefore` so iframes stay attached and never reload
- pushes highlight updates live via postMessage (R1466): when only the highlight signature changes for a cached entry, calls `updateGroupHighlights` which posts `ark-set-highlights` to each loaded iframe and rewrites `dataset.src` on still-lazy iframes
- builds new iframes at `opacity: 0` and fades them in on the `ark-content-ready` postMessage from `/content/` (R1465) — never exposes a gray loading state
- renders phase 1 results with normal styling
- renders candidate results with muted color and a candidate border (R1393)
- the filter-row expand button calls `relatedTags` and makes an OR group of exact rows; shown only when `relatedTags` exists; contains mode has none (R3914, R3915, R3916)
- dispatches 'close' event when close button clicked
- getDocument(src): returns cached `PDFDocumentProxy` on hit, otherwise calls `pdfjs.getDocument(src)` and caches the promise (R1683)
- getPageImage(src, page, scaleBand): returns cached `{url, w, h}` on hit, otherwise renders the page to an offscreen canvas at the band's scale, samples the page bg color, collects segment-based tag descriptors from every `<pdf-chunk>` on the page, runs the recolor pass (R1751–R1754) so the canvas ink for tag text shifts to theme colors, converts with `canvas.toBlob()` + `URL.createObjectURL()`, pushes the URL to `blobUrls`, and caches the result. `scaleBand` buckets the render scale to ±10% so small resizes stay within a band (R1684, R1685, R1746)
- getPageTextContent(src, page): returns cached text-content scan — items + flat string + offset table + tag rects — on hit, otherwise calls PDF.js `getTextContent()` on the page, builds the structure, runs tag detection against the flat string (R1741), and caches everything together. Scale-independent; one cache entry per `(src, page)` (R1748). Used by the recolor fallback path (R1763) and for highlight rect computation (R1749).
- getThemeColors(): returns cached `themeColors` descriptor on hit, otherwise mounts a hidden `<ark-tag>` probe in the document, reads computed colors from `<name>`, `<value>`, `::before`/`::after`, and `--term-bg`, stores the result, and removes the probe. Invoked once on first page render (R1750)
- samplePageBg(ctx, canvas, fallback): reads pixels from several corner points of the rendered canvas, picks the most common non-transparent color as the page bg, falls back to theme bg on failure (R1751)
- recolorTagsInCanvas(ctx, canvas, tagDescriptors, theme, bandScale, pageH, pageBg): two-phase in-place ink recolor. Phase 1 computes per-tag region + runBoxes + pristine ImageData snapshot for every descriptor (R1754). Phase 2 iterates bottom-up: builds a bg-colored text-shape tile (blurred on composite), a sharp recolored text tile, draws both into a combined offscreen, then drawImages onto main clipped to the runBox union (R1751–R1769)
- disconnectedCallback(): walks `blobUrls` revoking each URL, destroys every cached document, clears `docCache`, `pageCache`, `textContentCache`, and `blobUrls`. No refcounting, no grace window — both slice halves read from the still-live `pageCache` during slice-and-insert, so nothing churns (R1687, R1688)
- a page-level `beforeunload` handler walks every `<ark-search>` in the document and runs the same cleanup as a safety net for tab close and navigation (R1689)

## Collaborators
- SearchAPI: all search and navigation calls
- TagWidget (in markdown-editor): creates this element for inline tag panels
- HighlightExtension (in markdown-editor): consumes the `highlight` URL params this element emits
- PdfChunkElement: descendant `<pdf-chunk>` elements resolve their nearest ancestor `<ark-search>` and call `getDocument` / `getPageImage` against it (R1681). Cross-panel deduplication is not attempted in v1; same-tag drill-down will motivate a later ID-keyed registry on a higher shared owner (R1690).
- PDF.js (`pdfjs-dist`): loaded by descendant `<pdf-chunk>` elements; document and page rendering driven through the host's cache methods

## Sequences
- seq-tag-click.md (the element IS the panel that appears)
- seq-pdf-chunk-render.md (host role in rendering descendant `<pdf-chunk>` elements)
- seq-pdf-slice.md (host role in blob-URL cleanup)

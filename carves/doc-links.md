# Carve: doc links

**Opened** 2026-12-02, from mini-spec's `ark-carve-anchors` request of the same day.

mini-spec is turning cross-references in markdown into links a reader can click,
and checking every link's fragment. Its first two parts (mini-spec `#153` and
`#154`) are in the `minispec` installed on 2026-12-02, and with them ark's
`minispec validate trajectory` fails. This carve is ark's side of that work:
first getting validation passing again, then taking up the rest of mini-spec's
carve as it lands.

## Status

- [x] ~~**Item 1 — anchor every carve part and fix the dangling link.**~~ **LANDED (2026-12-03 — `#288`.)**
- [ ] **Item 2 — adopt the rest of mini-spec's doc links as they land.** **OPEN (not queued.)**
      Waits on mini-spec.

<a id="1"></a>

## Item 1

Two failures, both with mechanical repairs, as mini-spec's request names them
(confirmed against ark's tree on 2026-12-02: `validate trajectory` fails).

- **Carve parts without their anchor.** Every carve part now needs one
  `<a id="KEY"></a>`, written only by `minispec update anchor-parts`, run from
  ark's root. It covers `carves/`, `.carves/` and both `done/` directories, and
  writes every file or none. mini-spec measured it on a scratch copy of ark's 42
  carve files: 294 anchors written, the diff anchors and nothing else, a second
  run writing nothing. This carve and the priorities carve gain theirs in the
  same run.
- **One dangling link.** `specs/scheduling.md:539` links
  `cli-commands.md#path-filters`, but the heading at `specs/cli-commands.md:276`,
  ``### Path filters (`-files`)``, slugs to `path-filters--files`. Fix the
  fragment. The alternative, a named `<a id="path-filters">` above the heading,
  would keep the link through a reworded heading, but `cli-commands.md` has no
  named anchors and one would stand alone.

Done when `minispec validate trajectory` passes. Then acknowledge mini-spec's
request. The anchor run touches public carves (git) and private ones (fossil
only), so the commit and the checkpoint both carry it, and new `.carves/` files
need an explicit `fossil add`.

<a id="2"></a>

## Item 2

mini-spec's carve has three parts still to come: renumbering rewrites link
fragments, pointers in markdown become links, and its skill teaches links. Its
answer to ark's 2026-09-22 doc-anchor-convention request comes when that carve
finishes. Each part may ask something of ark's documents. Kept as one part
until one of them lands and shows what it asks; split then.

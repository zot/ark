# Test Design: ContentLinks
**Source:** crc-Server.md

## Test: one rule maps a path or file: URL
**Purpose:** R3925 — every builder asks one function, so its accepted forms and its refusals are the contract.
**Input:** an absolute path; a path holding a space, `#` and `?`; a path with `..`; `file:///`, `FILE:///` and `file://localhost/` URLs; a percent-encoded URL; a URL with a `#L10-20` fragment; `file:///C:/Users/me/x.md`. Refusals: empty, a relative path, an `http:` URL, `file://other/…`, `file:rel.md`.
**Expected:** each accepted ref gives `/content` plus the cleaned, percent-encoded PATH form, the fragment unchanged and the drive kept behind one slash; each refusal is an error.
**Refs:** crc-Server.md
**Code:** contentlinks_test.go
**Alarm:** 1
**Fire alarm:** append the raw path instead of its escaped form; red is the `a b#c?.md` case reporting an unescaped link.
**Inject:** server.go:fileRouteURL
@alarm-hash: 88891fcf8aa16faf
**Pulled:** 2026-11-12 — rang: `ContentURL("/home/me/a b#c?.md")` came back unescaped, and the percent-encoded URL case lost its `%20`.

## Test: the renderer rewrites file: links
**Purpose:** R3926 — a writer links a file with an ordinary `file:` URL and the rendered page carries a working `/content` link; an image gets its `/raw` URL.
**Input:** markdown holding a `file:` link, a `file:` image, a `file:` link to another host, and a relative `.md` link, rendered for a file in `/base`.
**Expected:** the link points at `/content/home/me/x.md`, the image at `/raw/home/me/p.png`, the other-host link is not rewritten (goldmark renders it empty), and the relative link still gets `/content/base/rel.md`.
**Refs:** crc-Server.md, seq-content-fetching.md
**Code:** contentlinks_test.go
**Alarm:** 2
**Fire alarm:** drop the link case's `file:` branch, the state before R3926; red is the `href="/content/home/me/x.md"` assertion, since the relative rewrite then claims the URL as `/content/base/file:///…`.
**Inject:** server.go:contentLinkRewriter.Transform
@alarm-hash: 90ed23ffdc8c29e1
**Pulled:** 2026-11-12 — rang: render lacks `href="/content/home/me/x.md"`; with the branch gone the relative rewrite claimed the `file:` URL.

## Test: the batch answers in order and a failed entry fails alone
**Purpose:** R3928 — a page with many links asks once, so one bad entry must not cost the others their answers, and the indexed flag must belong to its own entry.
**Input:** an indexed file's path, a relative path, and a `file:` URL for an unindexed file, posted as one array; then a body that is a JSON object.
**Expected:** three answers in order: the first with its link and indexed, the second with only an error, the third with its link and not indexed; the object body is a 400.
**Refs:** crc-Server.md
**Code:** contentlinks_test.go
**Alarm:** 3
**Fire alarm:** fail the whole request on the first entry the rule refuses; red is a 400 where 200 with three answers was expected.
**Inject:** contentlinks.go:contentLinksOp.run
@alarm-hash: 01237b54ebb3bbd7
**Pulled:** 2026-11-12 — rang: `POST /content-links` answered 400 for the whole batch on the relative entry, where 200 with three answers was expected.

# Ark in the development process

Ark exists so that what one session learned reaches the next one. In Bill's own
development work it mostly does not, and the cost shows up as work done twice,
or done the older way, by a session that never saw the better way.

The instance that opened this carve: mini-spec's simple-dom readers come in two
styles. The carve's part line (`PartLine`) is a typed node whose fields are live
sdom nodes cut by a stencil. The gaps reader, written four days later in the
same repository, keys its entries with a regex over rendered lines and edits
them as byte spans. Bill's intent was that gaps be stencilled like part lines.
Ark indexes both repositories and their session transcripts, so the knowledge
was there to be found; the session writing the gaps reader never looked, and
nothing brought it to that session. The fundamental reason, in Bill's words: ark
is not as deeply integrated into his process as it should be (2026-10-30).

Opened by Bill, 2026-10-30.

## Status

- [ ] <a id="1"></a> **Item 1 — the instance.** **MEASURED (2026-10-30), see Item 1.**
- [ ] <a id="2"></a> **Item 2 — where ark sits in the process today.** **OPEN (not queued.)**
      See Item 2.
- [ ] <a id="3"></a> **Item 3 — gaps as stencilled nodes in mini-spec.** **OPEN (not queued.)**
      Sent to mini-spec as a request 2026-10-30; the work is theirs. See Item 3.

## Parts

**Item 1.** Measured 2026-10-30 from git history and `ark.toml`:

- `partline.go` was first committed 2026-09-03 and `gaps.go` 2026-09-07, both in
  `mini-spec-tool` (they moved to `mini-spec`'s `tool/internal/minispecsdom` on
  2026-09-14).
- `gaps.go` holds a gap's checkbox as two plain bools filled from a regex
  submatch and resolves a gap with a `strings.Replace` over the line; it uses
  neither `schema.Checkbox` nor `sdom.NewStencilBuilder`. `PartLine` uses the
  base's `*schema.Checkbox` node and cuts its head with a stencil.
- ark's `ark.toml` has sources for `~/work/mini-spec`, `~/work/mini-spec-tool`,
  and both projects' Claude transcript directories. A search for `PartLine` or
  "stencil" on 2026-09-07 could have found the part-line work.

It surfaced only because ark, building its first sdom reader for
`~/.ark/errors/` ([scheduling.md](scheduling.md) Item 8), read both readers to
copy one, and the two disagreed.

**Item 2.** Find out where ark actually sits in Bill's development sessions
before proposing anything. Questions to answer by measurement, not memory:

- In which projects do sessions run ambient recall or the bloodhound, and how
  often does either surface something that gets used?
- Does a project's skill or `CLAUDE.md` tell a session to search ark before
  designing? mini-spec's skill, for instance, starts every pass at the design
  docs and never mentions the corpus.
- What did the session that wrote the gaps reader have in front of it? Its
  transcript is indexed.

**Item 3.** The specific fix, sent to mini-spec as a request on 2026-10-30: a
gap entry as a node in the `PartLine` style, with the checkbox the base's
`schema.Checkbox` and the key and text as stencil fields, so `Resolve` sets the
checkbox rather than replacing a string. The request asks mini-spec to say so if
the span style was chosen on purpose. This part closes when mini-spec answers.

## Open questions

@undecided: what "integrated" should mean in practice: ambient recall in every coding session, a search step before any design, a hook in the mini-spec phases, or something else; Item 2 decides.

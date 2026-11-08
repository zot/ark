# Cleanup: retired features that are still wired in

Ark keeps things after it has decided to stop needing them. A feature is
superseded, the spec gets a banner saying so, and the code, the agent, the skill,
and the global links that advertise it all stay in place. Each leftover costs
something small: a skill description loaded into every Claude session, an
endpoint nobody calls, a spec a reader has to be warned off. Together they make
the system look larger and less settled than it is.

This carve collects those leftovers so they can be retired deliberately, rather
than rediscovered one at a time by someone who takes them for live features. It
is expected to grow: an item lands here when a supersession is decided but the
removal is not done.

## Status

- [ ] **Item 1 — retire the dead sidecars' LLM steps.** **OPEN (#26.)** A
      migration, not a teardown (Bill, 2026-11-08): spectral's role becomes a
      Go-only related-tags lookup plus bloodhound hunts, and Find Connections
      turbo becomes pool work or is dropped. Turbo waits on a generic pool
      (each class names its secretaries' skill). Item 2 folded in 2026-11-08.
- [x] ~~**Item 2 — the `ark-connections` sidecar.**~~ **FOLDED into Item 1 (Bill,
      2026-11-08.)** See Item 2.
- [ ] **Item 3 — trajectory validation debt.** **OPEN (not queued.)**
      `minispec validate trajectory` fails on problems that predate
      2026-09-24.
- [ ] **Item 4 — a hunt's clue can never plant a tag.** **OPEN (not queued.)**
      `/mini-spec`. ark writes the clue into the task doc as a mention, so a
      bare `@name:` in it makes no records. See Item 4.
- [ ] **Item 5 — chat transcripts yield no tags.** **OPEN (not queued.)**
      `/mini-spec`. Every tag in a chat is a mention, `@ext` included; a chunker
      can declare that its content yields no tags; a migration clears the
      records old chats already made. See Item 5.

Not a defect, recorded so nobody repairs it: ark's vendored `mini-spec` and
`minimap` skills are deliberate copies. See [below](#vendored).

<a id="1"></a>
## Item 1

`specs/spectral-search.md` opens with a SUPERSEDED banner: the feature is slated
for removal in favor of the bloodhound ([bloodhound.md](../specs/bloodhound.md)).
The original `claude --print` co-process was retired 2026-07-03. What remains is
the Gen-2 sidecar, and its spectral-toggle UI (R1255–R1265) was never built, so
no consumer ever called it. The pieces still in place (2026-09-24):

- The Librarian's expansion queue (`librarian.go`, `ExpandRequest`), created in
  `server.go` (R1248, R1379).
- The `/search/expand` and `/search/curate` endpoints (R1383).
- The `ark-expansion` agent, which drains the queue.
- The `search-expansion` skill in `.claude/skills/`, unchanged since it was
  created (`c9c521f`, 2026-04-08). It is not in the Makefile's bundled skill
  list, so installed users never got it. The dev box's global links to it were
  removed 2026-09-24; the repo copy goes with this item.
- The CLI command family that fronts the queue, in `cmd/ark/main.go`.
- `specs/spectral-search.md` itself, which retires with the sidecar.

This is O140 in `design/design.md`, which also lists the requirements that
retire to the bloodhound. **It is not a pure deletion.** O140 was DEFERRED by
Bill on 2026-07-03 as its own slice because the bloodhound does not yet replace
the tag-search panel's expansion role in code. That gap closes first, or the
removal takes a working (if unused) path away with nothing in its place.

DECIDED (Bill, 2026-11-08): **a migration onto the Luhmann secretary pool, not a
teardown.** Both sidecars are LLM work in a loop, which is what the pool exists
to host. The sidecars' own queues, CLI verbs and agents go; their entry points
stay and are re-pointed at the pool.

- **Spectral expansion's role splits in two** (Bill, 2026-11-08, after
  measuring). The tag-search panel gets a fast **Go-only related-tags lookup**:
  the vocabulary match over tag values (`FuzzyMatchTags`) plus `Recall`, the
  same four-substrate search the bloodhound's seed runs, with no LLM. The deep
  ask becomes a hunt on the existing `bloodhound` class, which can also deposit
  the tag the corpus lacks. Only spectral's two Haiku steps retire.

  Why, measured 2026-11-08 (one run each, warm server, wall-clock including CLI
  startup, and spectral's Haiku steps emulated by hand rather than run): on a
  coined name, an agent pulling one work item, `Recall` found `lotto-tube` in
  1.6 s, the vocabulary match fed corpus-blind synonyms found nothing relevant,
  and a hunt found `personal-patterns/lotto-tube.md` in 124 s. On an ordinary
  synonym, religion, the vocabulary match found all four theology `@topic:`
  values in under a second, `Recall` one in 0.7 s, and a hunt three values
  from that same one in 82 s. Each Go stage covers the other's miss, both at
  panel speed; a hunt answers the question behind the query (it said no chunk
  carries `@pattern: lotto-tube`), which in a corpus this sparse in tags (40
  `@pattern:` values, 28 `@topic:`) is the answer that matters, but at a
  hundred times the latency.
- **Find Connections turbo is different work** (themes and shared tags over
  pinned chunks, a doc shape no class has), so it becomes its own class, or is
  dropped if normal mode plus recall already covers what the curation view
  needs. Count whether turbo is used before choosing. Normal mode, the local
  substrate, is untouched either way.
- **Availability changes meaning.** The Go-only lookup needs no LLM, so it is
  always available. Pool work needs the Luhmann seat held, and ark never starts
  Luhmann on its own, so a hunt's "available" becomes "the seat is held", not
  "a `claude` exists". The `locateClaude()` check graphic-user
  Item 16 gave the librarian goes with the rest; ClaudeLocator stays.

The rule this follows is `specs/secretary-pools.md`'s: a second kind of work
does not become a customer of an existing pool, it becomes a class, with its own
roster, limits and autoscale.

DECIDED (Bill, 2026-11-08): **the pool goes generic.** At some point ark starts
a secretary and tells it which skill to read to do its work, and secretaries
are grouped by task type, so a warm one is reused for the same kind of work
without one secretary carrying too many different skills. The class is that
grouping already; what is new is a class naming its skill. Today both classes
spawn the same `ark-recall-agent` template with the same one-line prompt and
differ only in what the watcher routes to their tubes (the `/luhmann` skill's
stand-up directive says so), so a turbo class could not be stood up without
this. How a class names its skill, and who hands it to the secretary, stays
blurry until that class is built.

<a id="2"></a>
## Item 2

The `ark-connections` sidecar (the Find Connections agent for the curation view)
is obsolete, replaced by the luhmann secretary pool. #26 as written does not
cover it. On pickup, decide whether it widens #26 into a single dead-sidecars
item or gets a sibling. Like `ark-expansion`, its agent is not in the Makefile's
bundled agent list.

DECIDED (Bill, 2026-11-08): it widens #26 and O140 into one dead-sidecars item,
Item 1. What goes is turbo mode only: the Librarian's connections queue, the
`ark connections sidecar-*` verbs and their endpoints, the `mcp.findConnections`
bridge, and the agent with its guard (O140 lists each, with the requirements
that retire). Normal mode, the local substrate behind recall and the
bloodhound, shares the `FindConnections` entry point and stays. Came up while
asking what the Librarian is for: the Go type is mostly local machinery
(embedding, the recall substrate, fuzzy tag matching) that nothing replaces;
only its two agent queues are what Luhmann supersedes.

<a id="vendored"></a>
## Vendored mini-spec

**DECIDED (Bill, 2026-09-24): ark keeps project-local copies of the `mini-spec`
and `minimap` skills.** The canonical copies live in the mini-spec repository,
and the global `~/.claude/skills/` links point there. The project copies are
kept on purpose, because mini-spec is critical to how a project is built: a
repository developed with mini-spec carries a record of the version that built
it. In ark sessions the project copy takes precedence over the global one, which
is the point.

So a difference between the two is expected, and not drift to repair. Refreshing
the vendored copy is a deliberate act, done when the project should adopt the
newer mini-spec. As of 2026-09-24 ark's copy is one commit behind: mini-spec
`b89dd42` (2026-09-16) moved trajectory entries flush left, and ark's
`trajectory-format.md` predates it.

<a id="3"></a>
## Item 3

`minispec validate trajectory` fails, measured 2026-09-24, on four kinds of
leftover, none of them from recent work:

- **The two queue readers disagree.** Four pending and 24 done item IDs are
  seen by the line scan but not by the document reader, and one the other way.
  The tool names an unclosed backtick span or fence above them as the usual
  cause, so the first step is finding that opener.
- **Status-block bullets without a checkbox**, read as unkeyed parts, in
  `actor-delivery.md` (two gap bullets) and `symlinks.md` (one accepted
  residue). Like this carve's own vendored-skills note, they want to be prose
  outside the part list.
- **Two orphans.** `chat-browser.md` part 1 and `forge-review-console.md` part 1
  are marked landed against queue items with no done entry.
- **Old done headers** with no identifier slot, which the tool asks to migrate
  to the `- **YYYY-MM-DD — <ids>: <title>.**` shape.

<a id="4"></a>
## Item 4

Found 2026-11-08 while comparing spectral search with the bloodhound: a hunt's
text leaks into the tag vocabulary. ark indexes the bloodhound's `tmp://` task
doc, and the mention rule (R1317 to R1321) treats a bare `@name:` after a space
as a real tag, so two clues that said "Which @pattern: tag values…" and
"Which @topic: tag values…" each planted a phantom value. The rule is right; the
clues should have backquoted the tags. Those two lived in `tmp://` and were gone
when their task docs were.

DECIDED (Bill, 2026-11-08): both fixes. **Teaching** landed the same day: the
bloodhound, ark-search and luhmann skills and the `ark-recall-agent` definition
now say to backquote a mentioned tag. **This item** is the other half, so a clue
writer has nothing to remember: when ark writes the clue into the task doc, it
writes it as a mention, a fenced block or an equivalent. Check first that the
secretary still reads the clue cleanly, and that the seed's per-paragraph split
still sees each paragraph (it reads the clue itself, not the rendered doc, as
far as the spec says; confirm in code).

Not covered here, and settled as Item 5: the third phantom from that session
came from neither a clue nor a task doc. It was Luhmann's own
reasoning ("grep the files for literal @pattern: values, maybe lotto-tube or
sublooper…"), in a chat transcript that ark indexes, so it persists across
restarts. Teaching reaches prose, but model reasoning only weakly, so the
dependable fix would be in how the chat-transcript strategy yields tags.

<a id="5"></a>
## Item 5

DECIDED (Bill, 2026-11-08): **no tag in a chat transcript is real.** Every
`@name:` in a `chat-jsonl` file is a mention, `@ext` and its family included. A
chat is conversation about the corpus, not part of it. An `@ext` that routes a
tag onto a chat chunk lives in an ordinary external file, not chat-chunked, and
points into the chat, which is the shape `@ext` routing already has. Tag
definitions follow the same rule.

Why, measured 2026-11-08 (`ark tag files` for each of the 285 tag names, lines
counted by whether the path ends in `.jsonl`): chats held 1,637 of 27,577
listed lines, but 193 of the tag names appear in chats and 113 appear only
there. The chat-heavy tags are mostly skill text replayed into transcripts:
`@decision: use LMDB for index…` 190 times, `@pattern: closure-actor` 190,
`@connection: recall agent context isolation…` 191 (all three the ark skill's
examples, which sit in fenced blocks in the skill but are copied into every
session that loads it), and a scheduling example (`name = standup, duration =
"15m"`) 158 times, source not traced. Those are the most common values of the
very tags recall's tag axis and the forge read. The 113 chat-only names were not
inspected one by one.

DECIDED (Bill, 2026-11-08): **a chunker can declare that its content yields no
tags**, and `chat-jsonl`'s does. Whether a format's text holds real tags is a
fact about the format, so it belongs on the chunker rather than in a
strategy-name check in the extractor. One optional capability, set by the
chunker; a per-strategy override in ark.toml waits until someone wants one.

Both extraction paths must honor it. Tags come from two places: the per-chunk
indexed callback, which reads each chunk's content (the chunker's output), and
the file-level pass (`fileLevelTags`), which reads the raw file bytes outside
the chunker, for occurrences in content-deduplicated chunks and for tag
definitions. pdf is not a second instance: its extracted chunk text carries
real tags and only its raw bytes are skipped, at the file-level pass alone,
which stays as it is.

DECIDED (Bill, 2026-11-08): **a one-time index migration** re-derives tag
records for every `chat-jsonl` file at the next start, so the records old chats
already made (the phantoms above among them) disappear without a full rebuild.
Chats are append-only, so without it the rule would reach only new text.

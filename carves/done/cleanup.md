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
removal is not done. It also holds danglers, small defects found along the way
that belong to no other carve, so they are not lost before someone takes them up.

## Status

**FINISHED (Bill, 2026-11-23).** Every item landed; the last three (#271, #272, #273) and the two gaps they turned up (O290 as #274, O291 as #275) on 2026-11-23. New leftovers and danglers go to a new carve.

- [x] ~~**Item 1 — retire the dead sidecars' LLM steps.**~~ **LANDED (2026-11-12 — `#26`.)**
      `/mini-spec`. Spectral is gone; `<ark-search>` gained a related-tags
      row over per-term nomic vectors and a `bloodhound` mode. Find
      Connections turbo moved to [forge-turbo](../forge-turbo.md). See Item 1.
- [x] ~~**Item 2 — the `ark-connections` sidecar.**~~ **FOLDED into Item 1 (Bill,
      2026-11-08.)** See Item 2.
- [x] ~~**Item 3 — trajectory validation debt.**~~ **LANDED (2026-11-23 — `#273`.)**
      `minispec validate trajectory` fails on problems that predate
      2026-09-24.
- [x] ~~**Item 4 — a hunt's clue can never plant a tag.**~~ **LANDED (2026-11-11 — `#230`.)**
      `/mini-spec`. ark writes the clue into the task doc as a mention, so a
      bare `@name:` in it makes no records. See Item 4.
- [x] ~~**Item 5 — chat transcripts yield no tags.**~~ **LANDED (2026-11-09 — `#223`.)**
      `/mini-spec`. Every tag in a chat is a mention, `@ext` included; a chunker
      can declare that its content yields no tags; a migration clears the
      records old chats already made. See Item 5.
- [x] ~~**Item 6 — crash output reaches ark.log.**~~ **LANDED (2026-11-10 — `#224`.)**
      `/mini-spec`. A runtime fatal error goes to stderr only (gap O258). See
      Item 6.
- [x] ~~**Item 7 — the 2026-11-09 heap-corruption crash.**~~ **LANDED (2026-11-11 — `#231`.)** `/mini-spec`. ffi v0.6.0 let the GC free libffi argument types; ark requires v0.8.0. Gap O259. See Item 7.
- [x] ~~**Item 8 — the config swap races the watcher.**~~ **LANDED (2026-11-11 — `#228`.)**
      `/mini-spec`. Gap O260. See Item 8.
- [x] ~~**Item 9 — DB.Close races the embedding pass.**~~ **LANDED (2026-11-11 — `#229`.)**
      `/mini-spec`. Gap O261. See Item 9.
- [x] ~~**Item 10 — display-time tag extraction ignores tagless chunkers.**~~ **LANDED (2026-11-10 — `#226`.)**
      **OPEN (not queued.)** `/mini-spec`. Gap O262, with O110. See Item 10.
- [x] ~~**Item 11 — tmp:// documents extract tags with no strategy.**~~ **LANDED (2026-11-10 — `#225`.)** `/mini-spec`. Gap O263. See Item 11.
- [x] ~~**Item 12 — the component stylesheet lives only in build output.**~~ **LANDED (2026-11-23 — `#272`.)**
      Gap O271. See Item 12.
- [x] ~~**Item 13 — the Makefile bundles the previous build's web components.**~~ **LANDED (2026-11-23 — `#271`.)**
      Gap O272. See Item 13.

Not a defect, recorded so nobody repairs it: ark's vendored `mini-spec` and
`minimap` skills are deliberate copies. See [below](#vendored).

<a id="1"></a>
## Item 1

`specs/spectral-search.md` opens with a SUPERSEDED banner: the feature is slated
for removal in favor of the bloodhound ([bloodhound.md](../../specs/bloodhound.md)).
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

DECIDED (Bill, 2026-11-12): **turbo is deferred to its own carve,
[forge-turbo](../forge-turbo.md).** The Tag Forge has never been used in earnest,
so whether turbo becomes a forge-side hunt, its own class, or nothing is a call
to make after using it. This item now retires spectral's LLM steps only, and the
generic pool above is turbo's concern, not this item's.

**Landed 2026-11-12 (#26), and not as planned above.** The Go-only lookup is
not `FuzzyMatchTags` plus `Recall`: given only the user's words, the vocabulary
match found nothing for "religion" (the 11-08 run had fed it Haiku-style
synonyms by hand). Per-term nomic vectors did find the synonyms, so the lookup
is those (the `EW` record), shown as a row in `<ark-search>` and by `ark tag
related`; the deep ask is the component's `bloodhound` mode. The decisions now
live in `specs/tag-embeddings.md` ("Related Tags"), `specs/ark-search.md`
("Related Tags and the Bloodhound") and gap O140; follow-ons are gaps O270 to
O273.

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

**Repaired 2026-11-23 (#273).** Measured that day the list had grown to six kinds
and 80-odd failures, mostly old: wrapped done headers (the reader takes a header
only when its bold closes on its first line), `PENDING #N CLOSED:` prefixes,
unbolded PENDING titles, wrong-depth and private links in public docs, and
status-block gap bullets. All fixed, with Bill's decisions on the judgment calls:

- DECIDED (Bill, 2026-11-23): done entries before 2026-07-01, and the 07-12
  entry whose `#38` another item now holds, get the slot label
  `Before stable IDs:`; their old queue numbers were positions, not IDs.
- DECIDED (Bill, 2026-11-23): a public doc's link into `.scratch/` becomes the
  name in backticks, unlinked.
- DECIDED (Bill, 2026-11-23): Bill's own notes at the foot of the pending file
  moved, verbatim, to a private note.

Accepted residue, so validation still fails on exactly two lines:
`#33` names no entry anywhere and is not recoverable from the files; and the
vendored mini-spec skill's link to the mini-spec repository's own carve stays,
since the vendored copy is kept byte-for-byte (see [Vendored](#vendored)). The
25 May-era done entries with no bold header are read as notes, not failures,
and carry no IDs; they were left as written.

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

DECIDED (Bill, 2026-11-08): **a one-time migration** clears the tag records old
chats already made (the phantoms above among them) without a full rebuild.
Chats are append-only, so without it the rule would reach only new text. Of the
two ways to do it, a chunker-version bump (re-chunk every chat) was rejected
because it would re-embed every chat chunk; the choice was a tag-only clear that
leaves chunks and embeddings alone. It is a public operation
(tag-embeddings.md, heuristic 5; R3855 to R3859) driven once, offline, by a
private program. Ran 2026-11-09 on Bill's index: 3,012 chat files and 112,292
chunks; it removed 1,439 `F` records, 526 `V` and 112 `T`, and found no `D`,
`ED`, `X`, `RC` or `RJ` to remove. Chats never made tag definitions (the
file-level pass needs `@tag:` at line start, and a raw JSONL line starts with
`{`), and only a mirror tree may author `@ext`. A second run found nothing.

Left over, filed as Item 10: search-result tag summaries and the curation
workshop extract tags from chunk text at display time without asking the
chunker, so a chat chunk there still shows its mentions as tags.

<a id="6"></a>
## Item 6

Gap O258. Found 2026-11-09: the server died of a Go runtime fatal error, and
the trace reached only Bill's shell redirect, not `~/.ark/logs/ark.log`. The
runtime writes a fatal error (heap corruption, concurrent map writes, a crash
in a goroutine with no recover) straight to file descriptor 2, past the `log`
package, so a server started without a redirect dies with no record of why.
`debug.SetCrashOutput` (Go 1.23+) on the log file at server start copies that
output there too. Queued as #224, before Item 7, since every later crash needs
it to be diagnosable.

<a id="7"></a>
## Item 7

Gap O259. On 2026-11-09, about four seconds after a start, the server died with
`fatal error: found pointer to free object`: the garbage collector met a
pointer into memory it had already freed. Running at that moment: the
embedding model loading through yzma (llama.cpp over purego and libffi) and two
parallel file scans, one parsing a PDF. Bill had not seen it before. It came on
the first binary carrying #223, but #223's code was in no running goroutine and
its migration ran in a separate process that had exited.

Ruled out the same day, each by measurement: llama.cpp build 9592's model and
context parameter structs are exactly the sizes yzma v1.16.1 mirrors (72 and
160 bytes), so the C side does not write past them; purego keeps an `ffi.Call`'s
arguments alive for the call; and a `-race` build, which also turns on
`checkptr`, ran three start/stop cycles that loaded the model and embedded
chunks with no `checkptr` report and no crash. The races it did find (Items 8
and 9, and one in ui-engine's Lua tracker, which is ui-engine's to fix) are all
single-pointer and cannot tear a value.

Next: run the production binary under `GODEBUG=clobberfree=1`, which overwrites
freed objects so a later use fails at the code that touches them rather than in
the sweeper. Item 6 first, so the trace lands in the log.

Running since 2026-11-10 09:21: the server was restarted on a binary carrying
#224 with `GODEBUG=clobberfree=1` in its environment. No `fatal error` through
its clean stop at 23:00 that night. Restarted the same way 2026-11-11 12:45 on
a binary carrying #225 to #229. Watch `ark.log` for a
`fatal error`; a run that never crashes is evidence too, if a weak one.

**Found 2026-11-11, by a rig rather than by waiting.** The rig starts and stops
a throwaway server on a copy of the PDFs that were being scanned at the crash,
touching them first so each start rescans them while the model loads, with
`GOGC=10` and `GODEBUG=clobberfree=1,gccheckmark=1`. `gccheckmark` re-marks
with the world stopped and throws on any reachable object the concurrent mark
missed, so it catches the lost pointer in the cycle it is lost rather than one
cycle later in the sweeper. The first start died. The holder was a 32-byte
libffi call descriptor (`ffi.Cif`) and the missed object its argument-type
array. jupiterrider/ffi v0.6.0's `Lib.Prep` allocates the `Cif` with `new` and
hands it and the Go-allocated argument array to libffi's C `ffi_prep_cif`,
which stores the array into the `Cif` with no write barrier. An object allocated
during a mark is born marked and never scanned in that cycle, so the array goes
unseen and is freed once `Prep` returns. The next cycle finds the `Cif` pointing
at a free slot: the 11-09 `found pointer to free object`, and two of the four
rig crashes were in 64-byte spans like that one (seven- and eight-argument
llama.cpp functions). yzma prepares every llama.cpp function at library load,
which is why the crash lands at the model load, and only when a collection is
marking then, which the startup PDF scans make likely. Upstream fixed it in
ffi v0.8.0 (JupiterRider/ffi#19); yzma v1.16.1 still asks for v0.6.0.
*Superseded 2026-11-23 (#232):* ark is now on yzma v1.33.0, which requires
ffi v0.8.0 itself; the floor's reasoning lives in `specs/llama-libs.md`.

Measured: a v0.6.0 server died in 4 of 31 rig starts, every time on a `Cif`;
a v0.8.0 server ran 80 starts clean (at the v0.6.0 rate, about 1 chance in 60,000).
A small program preparing descriptors under a busy collector died on every run
on v0.6.0 and never on v0.8.0, and is now `ffi_floor_test.go`. The rig and its
reasons are `.scratch/crash-20261109/heap-cycles.sh`.

<a id="8"></a>
## Item 8

Gap O260. `installConfig` replaces `db.config` on the reconcile path while the
watcher's `IsIndexable` reads `db.config.Sources` off the actor. The race
detector reported it on every start, 2026-11-09. One pointer, so nothing tears,
but the read is unsynchronised. Repair it through the actor discipline
(`specs/architecture.md`), not with a mutex.

<a id="9"></a>
## Item 9

Gap O261. On shutdown `DB.Close` closes the index while background work still
reads it: the race detector caught the embedding pass reaching microfts2's
`CheckFile` (through the chunk cache and the PDF chunker) after the close had
begun, 2026-11-09. Close should stop or wait for the embedding pass and file
scans before it closes the store.

<a id="10"></a>
## Item 10

Gaps O262 and O110. Found 2026-11-09, in #223's gaps pass: indexing honors a
tagless chunker (Item 5), but two display paths extract tags from chunk text on
their own. `ExtractResultTags` builds the tag summaries for search results
(every `--tags` output and the server's tag JSON), and Lua's
`mcp.extractTagValues` serves the curation workshop. Neither asks the chunk's
chunker, so a chat chunk in a result still shows its mentions as tags, though
the index holds no record of them. `ExtractResultTags` also reads every chunk
as markdown (O110). Both want the same thing, the chunk's own strategy: a
result's `Strategy` field names the scoring strategy, not the chunker, so the
repair looks up the file's chunker and asks it.

Landed 2026-11-10 as #226 for search results, with the Go side of the workshop
(`mcp.chunkInfo` reports `strategy`, `mcp.extractTagValues` honors tagless). The
Lua call that still passes `"markdown"` is gap O264, a `/ui-fast` item.

<a id="11"></a>
## Item 11

Gap O263. Found 2026-11-09 while wiring #223's tagless flag into the tmp://
paths: `AddTmpFile`, `UpdateTmpFile` and `AppendTmpFile` in `db.go` build their
chunk accumulator with no strategy, so a tmp:// document's tags are read
without the markdown-only mention rules (fences, indentation) even when it is
chunked as markdown. It predates #223. The repair is to pass the strategy those
functions already receive.

<a id="12"></a>
## Item 12

Gap O271. Found 2026-11-12 in #26, adding the related-row and hunt styles.
`ark-search/dist/ark-search-element.css` is hand-written and ships in the bundle
(the Makefile's cache step copies `ark-search/dist/*`), but `ark-search/dist/` is
gitignored and fossil does not track it either. The only copy of the component's
stylesheet is therefore an untracked build-output directory that
`make -C ark-search clean` deletes. The repair is to move it to a tracked source
path that the build copies into `dist/`.

**Repaired 2026-11-23 (#272).** The stylesheet is tracked source at
`ark-search/src/ark-search-element.css` and the ark-search build copies it into
`dist/`; `specs/ark-search.md` (R4016, R4017) owns the layout.

<a id="13"></a>
## Item 13

Gap O272. Found 2026-11-12 in #26. The Makefile's `all` runs `cache` before
`markdown-editor`, `ark-search`, `pdf-chunk`, `tag-overview` and
`luhmann-terminal`, so `cache/html` (and the bundled binary, and every
`~/.ark/html` it seeds) carries the web components from the previous build. One
part is measured but not diagnosed: after a second `make` the bundle still lacked
the new code, with `cache/.cached` stamped later than `dist/`, which the ordering
alone does not explain; a separate `make cache` copied it. On 2026-11-12 Bill's
two `make` runs did produce a correct bundle, so the second-run failure does not
reproduce every time.

**Diagnosed and repaired 2026-11-23 (#271).** The unexplained half was the
`build` recipe deleting and re-creating `cache/.cached` around `ark bundle`,
which stamped the cache newer than the `dist/` files the same run had just
built, so the next run skipped the cache. In a fresh checkout the effect was
total: three `make` runs shipped none of the five components' scripts. The
components now build first and the stamp is set aside and restored by `mv`;
the rule lives in `specs/bundle-assets.md` (R4014, R4015), and gap O290 says
why no automated test guards it.

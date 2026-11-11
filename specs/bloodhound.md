# Bloodhound — directed search via the warm secretary

Language: Go (recall service additions) + the sealed Haiku secretary's
persona/guard. Environment: built-in subsystem of `ark serve`, on top of
Simple Recall ([simple-recall.md](simple-recall.md)).

Ambient recall is **push** — the corpus surfaces related material unasked.
The bloodhound is the **pull** counterpart: the assistant *directs* a search
down a chosen trail and a curated digest comes back. Both ride the **same warm
secretary and the same tube**; the bloodhound is not a second agent or a second
subscription. Design rationale, the assistant-side craft, and the search crank
handle live in [.scratch/SHERLOCK.md](../.scratch/SHERLOCK.md) and the
`ark-search` skill; this spec owns the recall-service behavior.

The whole delegation interface is **one watermark** the assistant emits in its
normal output:

```
<BLOODHOUND>did we ever discuss BM25 for recall? check the chat history — yes/no with the turn</BLOODHOUND>
```

No spawn, no tool call — the watcher already scans the conversation. The payload
is natural prose carrying four fields (clue · scope · depth · want) plus an
optional stop condition; the canonical `want`-words (answer / passages /
pointers / inventory / verdict) are the reliable anchor. The watermark
**displays to the user by design** — they follow the hunt.

## Precondition: the bloodhound's own subscription

The bloodhound is the warm path, and warmth comes from *a* secretary already
standing — the session's own, or one of Luhmann's pool. It has its **own
opt-in**, independent of ambient recall: the assistant subscribes to
**`@ark-bloodhound-result=<S>`** (via `/bloodhound`'s `listen`).

**That subscription alone gates recognition.** The watcher recognizes a
watermark exactly when someone is opted in to receive findings. This is
**decoupled** from ambient recall (which gates on `@ark-recall-result=<S>`,
its own subscription): a session can run the bloodhound (level 3) with no
ambient firehose (level 4). With no bloodhound-result subscriber, no watermark
is recognized at all. No config knob: the bloodhound is active exactly when its
subscription is.

**Who serves a recognized watermark is a separate question** from whether it is
recognized, and has two answers ("Serving a watermark — session secretary or
pool" below): the session's own secretary (`@ark-secretary-work=<S>`,
established by its `next` loop) when one is standing, else a free secretary
from Luhmann's pool. Conflating the two — gating *recognition* on the
session-local secretary — is what made an awake Luhmann with a staffed pool
worth nothing to a watermark, and made an unservable watermark indistinguishable
from a hunt that found nothing.

## Recognition (watcher)

The watcher's per-append line scan
([seq-recall-watcher.md](../design/seq-recall-watcher.md) flow 1) gains a third
branch, independent of the turn-boundary arm/fire machinery:

- For each `type:"assistant"` line in `newBytes`, extract the text content
  blocks and match `<BLOODHOUND …>(.*?)</BLOODHOUND>` (non-greedy, DOTALL so a
  multi-line payload is captured whole). Each match's captured group is one
  **bloodhound payload**; the opening tag's attribute run is parsed separately
  (below).
- The opening tag admits an **attribute run** — `notags` and the repeatable
  `filter-files=` / `exclude-files=` globs ("Scoping a hunt"). An attribute run
  must be introduced by whitespace, so `<BLOODHOUNDER>` is not a watermark.
  Attributes are parsed positionally-independently; an unrecognized attribute is
  ignored rather than failing the match, so the watermark stays forward
  compatible with attributes a future assistant emits.
- Recognition is deterministic — a regex, no language model. It is once-only by
  construction: `newBytes` is the newly-appended slice, so a given assistant
  line is scanned exactly once. Two identical watermarks are two requests.
- The branch does **not** arm, cancel, or interact with `pendingTimer` /
  `armReady` / `pendingChunks`. A watermark dispatches a search task on its own
  schedule; it neither triggers nor suppresses an ambient fire.
- The heavy step (writing the task doc) is posted to the watcher's jobs channel
  so `OnAppend` stays a fast line-scan on the indexer goroutine.

### The log records every watermark's route

A lost hunt and a slow one look the same from the session that asked: it is
blocked on `listen` and hears nothing. So the server log carries one line for
every watermark the watcher sees, at default verbosity, naming the session, the
hunt id, and where the hunt went: the session's own secretary, Luhmann's pool,
not served (with the reason), or dropped because the session's listener left
between recognition and dispatch (Bill, 2026-10-26). Watermarks are rare, so the
lines cost nothing a log reader would notice.

A watermark that arrives while the session holds no bloodhound-result
subscription is not recognized (above), and still gets a line saying it was seen
with nobody listening. That is the likeliest way a hunt goes missing: a `listen`
never started, or one that has exited. Logging it is not recognition. No hunt id
is issued and nothing is dispatched.

The log cannot show a watermark the scan never matched, malformed or written
where the scan does not read, because there the evidence is an absence. The
hunt-path view of [carves/observability.md](../carves/observability.md) (Item 5)
is the instrument for that case.

## The bloodhound task doc (on the tube)

For each recognized payload the watcher allocates a **bloodhound id** `<B>`
(a per-session monotonic counter, same family as the fire counter but its own
sequence) and writes a task doc onto the **curate tube** so the secretary's
`next` dispatches it:

- Path: `tmp://ARK-BLOODHOUND/task-<S>-<B>` — the bloodhound's **own tmp://
  namespace**, separate from recall's `ARK-RECALL/`. tmp:// path segments are
  namespaces; giving the bloodhound its own is what keeps its docs from ever
  colliding with recall's, with no naming tricks and recall's paths untouched.
- Header `@ark-secretary-work: <S>` — the same *tag* the secretary already
  subscribes to, so the doc rides the existing tube. The namespace files the
  doc; the **tag** drives delivery — the two are orthogonal, so no new
  subscription is needed.
- Body, in order: the `## Search task <cookie>` first line with the payload
  pasted as a mention (below); a **`## Recall seed`** block (below); then the **search crank
  handle** (SHERLOCK.md "Build-step 2"). The crank handle is self-contained — it
  carries the CLI craft (scope→targets, match-the-matcher, the chat two-pass, the
  tune loop, the `want` emit-branches) so the weak agent executes without
  planning; its first step reads the seed.
- `next` distinguishes the two doc kinds by **namespace** (it scans both and
  prioritizes `ARK-BLOODHOUND/`); the `## Search task` first line tells the
  *agent* it's running a search rather than curating. Nothing about the tube
  (the tag) changes.

The activation-gate backstop applies as it does for curation: if the consumer
dropped, the task is not written — and the seed search is not run.

### A clue plants no tag

ark indexes its own `tmp://` documents, and the mention rule treats a bare
`@name:` at a line's start or after a space as a real tag. A clue that asks
"Which @pattern: tag values…" would plant a phantom `pattern` value wherever ark
writes it down (found 2026-11-08: two clues did exactly that). So wherever ark
writes a hunt's clue into a document it indexes (the request doc a hunt travels
in, the task doc, a finding's `## Finding:` header), each `@` that would start a
tag is written backslash-escaped, `\@pattern:`. An `@` with something other than
whitespace before it is never a tag, and markdown renders `\@` as a plain `@`, so
a reader sees the clue as written. A fenced block would not do: the fence rule
toggles on any line starting with three backticks or tildes, so a clue carrying
its own code fences would undo it, and a heading cannot hold one.

The request doc is how a hunt reaches the watcher, so reading it back undoes the
escape exactly: the seed and the task start from the clue as the caller wrote
it. Teaching the clue writers to backquote a tag still matters for everything
else they write; this makes the clue itself safe without anyone remembering.

### The Recall seed (hypergraph-aware start)

Before writing the task doc, the watcher runs the corpus's **deluxe combined
search** on the payload — `Librarian.Recall({Text: payload})`, the same
four-substrate combination (`VectorEC`, `TrigramEC`, `TagVector`, `TagTrigram`)
ambient recall's fire uses — and renders the top candidates into a `## Recall
seed` block placed between the `## Search task` payload and the crank handle.
Each candidate is one compact locator line — `<path>:<range> (<size>) <score>
[tags]` with a short excerpt — carrying the same `<path>:<range>` the crank
handle feeds to `ark chunks --wrap recall` (wrapped so the weak secretary
reads clean text, not JSON), and no chunkid on the wire.

**Per-idea seeding (multi-paragraph clue).** The seed splits the **clue** into
paragraphs — blank-line-separated, via the same markdown chunker the fire path
uses — and passes one `Recall` input per paragraph. `Recall` searches each and
**unions** their hits into one ranked set (its per-chunk score accumulator
already merges multiple inputs), so each distinct idea in a complex clue
contributes its own strong matches. A single-paragraph clue is one input —
identical to before, no regression. This matters because a single `Recall` over
a multi-idea clue builds one query embedding at the *centroid* of the ideas,
matching chunks near none of them; the vector substrate — the tag-axis reach
that is the seed's whole point — is diluted exactly when the clue is richest.
The seed budget scales with the idea count so each paragraph earns
representation rather than starving a fixed pool.

Only the **clue** is embedded as seed input; the `scope`/`depth`/`want` fields
shape the hunt (they drive the crank handle) but are directives, not search
ideas, so they are never folded into the seed search. That holds wherever they
sit. A watermark is prose, so a `depth:` or `want:` line can follow the clue as
easily as lead it, and a hunt-metadata line is dropped from the seed input in
either position; a paragraph left with nothing else in it is not seeded at all.
Seeded, such a paragraph matches the documents *about* hunting (the bloodhound
skill, the crank handle's own text) and spends its share of the seed on them.
The secretary still reads every field in the task doc.

This is the point of the bloodhound-over-recall design. The subagent's own
tools reach only content search (FTS + Vector-EC via `ark search`); the
value→chunk **tag axis** (R2905/R2906) is reachable only through `Recall`.
Seeding the task doc gives every hunt a hypergraph-aware starting set it could
not assemble itself — a chunk can seed the hunt because its *tags* match the
clue even when its prose doesn't. The crank handle's first step reads the seed;
the agent runs its own searches only to widen the trail or when the seed is thin.

The seed search is **clue-only and session-agnostic**: the input is the clue
(split per paragraph), nothing else — not the `scope`/`depth`/`want` fields, and
not the conversation. The bloodhound is *pull* — the assistant has already
distilled its need into the clue, so the conversation is not folded back into the
search input. Folding it would pull the hunt off the trail; ambient
recall folds conversation only because its input *is* the conversation. The seed
runs with no discussed-tag exclusion and no derivation side-effects
(`RecallOpts.Session` and `.Propose` left off) — a directed hunt should see
every match, and the seed only reads. If the seed search finds nothing, the doc
carries an empty-seed note and the agent starts from its own searches.

## Dispatch — search ahead of recall (`next`)

`ark connections recall next <N>` dispatches a session's pending docs, resolving
the tube server-side; the bloodhound adds one ordering rule:

- **Pending bloodhound docs dispatch before pending curation docs** for the
  session — interactive search is served ahead of ambient recall; recall
  backfills the idle time between searches. Within each kind, lowest id first.
- A dispatched bloodhound doc is returned like any doc: the body (the search
  crank handle) plus the close directive. Because the crank handle is in the
  body, `next` needs only to recognize the kind and frame the close verb with
  `<B>`; it does not re-author the instructions.
- Keepalive, context-gate, server-bounce redial, and the foreground window are
  unchanged — a bloodhound doc is just another dispatchable item on the tube.

## Serving a watermark — session secretary or pool

Recognition says a watermark *should* be served; this says *who* serves it. The
watcher picks in a fixed order, deterministically, with no language model in the
choice:

1. **The session's own secretary**, when `@ark-secretary-work=<S>` has a
   subscriber. Unchanged from the original path: the task doc goes on that tube,
   the secretary hunts, and its close verbs emit the `## Finding:` doc tagged
   `@ark-bloodhound-result=<S>`. Preferred because it is dedicated to this
   session and already warm.
2. **A secretary from Luhmann's pool**, when the session has none. The watcher
   is already the Fixer that schedules the pool for CLI hunts
   ([bloodhound-cli.md](bloodhound-cli.md), "The watcher as scheduler + hub +
   router"); a watermark fallback reuses that machinery unchanged — enhance the
   doc with the Recall seed and crank handle, route to a free pool secretary, or
   push a *stand up another secretary* directive onto Luhmann's `next` if the
   pool has room.

**A watermark is one hunt, however it reaches the pool.** The watcher writes a
pool-bound watermark's request doc in the CLI request format, so the Fixer's
request trigger fires for it like any CLI request. The trigger recognizes the
watermark by its request id and leaves it alone: the watermark path has already
recorded it, with the session it came from. Treated as a CLI hunt, it loses the
session, so the finding goes to the CLI result tag and the session's `listen`
hears nothing; and it is queued twice, so it is routed to two secretaries and
each route stacks another address and crank handle onto the same doc. Both
happened on 2026-10-22, and on 2026-07-31 before it.

**The pool path is always raw — never Luhmann-curated.** The return routes
straight back to the emitting session's `@ark-bloodhound-result=<S>`, skipping
the Luhmann `next` curation push exactly as `--raw` does. This is not a
shortcut: it is the same argument the curation-ownership axis makes
([bloodhound-cli.md](bloodhound-cli.md), "Curation ownership"). A watermark is
by construction emitted by an assistant with the live context that provoked it,
so it *is* the "curate in your own context" case, and Luhmann's separate-context
discernment would be both the wrong judge and a serial step on the path most
sensitive to latency. Pool occupancy is freed at the return hop as usual, so a
watermark hunt never holds a slot through curation it does not perform.

**A pool-served watermark still curates.** It carries the full
"Recommend — the directed hunt also curates" behavior: the secretary proposes
connecting tags and they ride the finding stream to the emitting session, exactly
as an in-session hunt's do. The **origin**, not the pool, decides this — a
session-delegated hunt proposes; a CLI-delegated one stays findings-only
([bloodhound-cli.md](bloodhound-cli.md), "Tag proposals are origin-dependent"),
because a script has no assistant to winnow proposals and Luhmann's curation
consumes findings rather than tag candidates. So borrowing the pool costs a
watermark nothing but the recommends' delivery latency, and `<BLOODHOUND notags>`
opts out on either server.

**Consequence for `/bloodhound`:** spawning a per-session secretary becomes an
optimization rather than a precondition. A session that only wants directed
search can subscribe and go, and it borrows the pool; a session doing heavy
iterative search still benefits from its own dedicated secretary.

### Unservable — report, never drop

A watermark that is recognized but cannot be served — no session secretary, no
free pool secretary, and no room to grow one — emits a `## Finding:` doc on
`@ark-bloodhound-result=<S>` whose body says the hunt was not served, names
which condition failed, and points at `ark bloodhound search --raw` as the
caller-driven fallback.

Silence is the one unacceptable outcome. An assistant blocked on `listen`
cannot distinguish a dropped watermark from a hunt still running or a hunt that
found nothing, so it waits forever on a request nobody holds. Reporting the
miss is the same discipline as a glob that matches no indexed file saying so
("Scoping a hunt") rather than returning an empty hunt: a failure that reads as
a failure, not as an answer.

#### Accepted, then stranded

The rule above covers a hunt refused **at dispatch**. A hunt can also be
*accepted* and still never run, and that path has to report too or the silence
simply moves further out.

It happens because the pool is allowed to accept on **room to grow** rather than
on a secretary being free — deliberately, since pool growth is operator-driven
and requiring a free secretary would refuse hunts a responsive orchestrator would
have served. So a watermark is queued, a stand-up is pushed, and if nothing ever
stands up the request sits pending until the sweep reaps it. Reaping is right;
reaping *quietly* is not.

The distinction the report turns on is **who is still waiting**. A reaped CLI
request has nobody to tell: the client hit `--timeout` and exited long ago. A
reaped **watermark** request has a live session still blocked on `listen`. So a
watermark-origin reap emits the same not-served finding, with a reason naming the
strand — queued but no secretary ever became available — rather than the
dispatch-time conditions, which were all satisfied when it was accepted.

For the same reason a stranded watermark is reaped **sooner** than a stranded CLI
request. The CLI TTL is tuned for a client that has already gone away, where
reaping late costs nothing; a blocked assistant pays for every second of it. The
strand deadline still clears the re-issue threshold with room for a recovered
stand-up to land, so a merely slow orchestrator is not mistaken for an absent
one.

## The secretary executes (seal + persona)

The sealed Haiku secretary gains the ability to *run* a search task:

- **Seal (guard script).** `recall-agent-guard.sh` permits the **read-only**
  verbs a directed hunt needs — `ark search …`, `ark chunks …`, `ark fetch …`
  (open any indexed file, with no path-approval friction — unlike `cat`, which
  only reaches user-approved paths), and the read-only lookups `ark files …`
  (locate by name) and `ark grams …` (trigram debug). `Read`, `Write`, `Edit`,
  network, and every other verb stay denied as a class — including `ark tag`,
  since bare `tag` would admit the mutating `tag set`. Each denial's stderr
  remains the runway (Fumble Onboarding).
- **Persona.** The secretary recognizes a `## Search task` doc and follows the
  crank handle in its body — it does not need the search *craft* in its persona
  (the crank handle is the craft). Its identity addition is one line: a search
  task is executed, not curated. The curation path is unchanged.
- **Minimap is an enhancement, not a requirement here.** The crank handle's
  explicit scope→targets mapping is enough to execute; loading `/minimap` at
  warm spawn (richer cross-layer navigation) stays a later step.

## The finding (return channel)

A finding is a **directed response** — unlike `surface` / `recommend`, which are
*ambient* (the recall agent volunteers them; the assistant never asked), a
finding answers a search the assistant *specifically called for*. It rides its
**own `@ark-bloodhound-result=<S>` channel** — distinct from recall's
`@ark-recall-result` — but the assistant's single `listen` subscribes to both,
so it's one inbound lane. Findings are their own docs that **pile up** on the
channel and are drained one at a time. Because a finding is a *response to a
request*, it must tie back to that request: the
`## Finding:` header **echoes the originating clue** (below), and the assistant
consumes it as the answer it asked for — folding it into its own reasoning —
rather than as a user-facing suggestion to gate.

The secretary emits results through a new builder verb, sibling to `surface` /
`recommend`:

```
ark connections recall finding <B> -loc <path>:<range> -note "<curated line>"
ark connections recall finding <B> -answer "<1–3 synthesized sentences>" -loc <path>:<range>
ark connections recall close <B> --nonce <N>
```

- **One item per call**, mirroring `surface` — keeps the weak agent's flag
  generation simple. The `want` governs *what* the agent emits, not new verbs:
  `passages` / `pointers` / `inventory` are repeated `-loc` findings (with or
  without `-note`); `answer` / `verdict` is a single `-answer` finding carrying
  the synthesized text plus its source `-loc`.
- For a `-loc` finding the server resolves content/size via `ChunkText(path,
  range)` exactly as `surface` does; no chunkid crosses the wire. **No
  own-session gate** — a directed search may legitimately point at a chunk in
  the requester's own session (unlike pushed recall, which suppresses
  own-session candidates).
- `close <cookie>` writes `tmp://ARK-BLOODHOUND/finding-<S>-<B>` tagged
  `@ark-bloodhound-result: <S>` iff any finding was added (else silent-close),
  removes the `tmp://ARK-BLOODHOUND/task-<S>-<B>` doc when it wrote none (and
  keeps it for the caller when it did; "The task doc stays for the caller",
  below), and appends a monitoring record — the same close machinery curation uses. The bloodhound's own tmp://
  namespace (`ARK-BLOODHOUND/`, separate from `ARK-RECALL/`) means the two
  independent per-session counters can never collide on a path; the cookie
  carries a kind-marker so the shared `close`/`finding` verbs route to the
  bloodhound's namespace and its own in-flight maps.

### Result doc — the `## Finding:` H2

The result-doc *format* ([simple-recall.md](simple-recall.md) "Result doc
shape") gains a third H2 kind, `## Finding:`, alongside `## Surface:` /
`## Recommend:`. A given doc instance is one kind or the other: a recall fire's
`close` writes a `tmp://ARK-RECALL/result-<S>-<F>` doc of surface/recommend
items; a bloodhound `close` writes a `tmp://ARK-BLOODHOUND/finding-<S>-<B>` doc
of finding items. A recall result carries `@ark-recall-result=<S>`, a bloodhound
finding carries `@ark-bloodhound-result=<S>`; the assistant's `listen` subscribes
to both, so one lane drains both — distinct tags, distinct namespaces, one
consumer.

```
@ark-bloodhound-result: <S>

## Finding: <originating clue, echoed with tag-starting @ escaped>

<answer text, when the want is answer/verdict>

- <path>:<range> (<size>) — <curated note>
- <path>:<range> (<size>) — <curated note>
```

The header echoes the **originating clue** — the assistant's own watermark
prose, which the server retains keyed by `<B>` when the watcher mints the task
and stamps into the header at `close`. That verbatim echo is the correlation
handle: the assistant recognizes *this is the answer to the question I asked*,
not an ambient hit it must guess the relevance of. The assistant's `listen`
returns the doc unchanged; it recognizes `## Finding:` (vs the recall H2s),
reads the digest, and **folds it into its own reasoning** (it asked) — distinct
from surface/recommend, which it gates on "should I show the *user* this?".
Delivery is async — the lead simply arrives a later turn.

### The task doc stays for the caller

The secretary's task doc holds the hunt's **Recall seed**, and the seed is often
worth more to the caller than the finding admits: a chat chunk in it can be the
thread being chased, best followed in that session's neighbourhood rather than
by a fresh search. Deciding which seed chat is worth chasing is a judgment the
Haiku secretary cannot be trusted with, so the caller makes it, and to make it
the caller has to be able to see the seed (Bill, 2026-10-30).

So a hunt that delivers a finding **keeps its task doc** until the caller moves
on, instead of the doc going at close:

- **Which doc.** For a hunt the session's own secretary served, the task doc
  `tmp://ARK-BLOODHOUND/task-<S>-<B>`. For one the pool served, the watermark's
  request doc `tmp://BLOODHOUND-CLI/<id>`, which carries the same seed and crank
  handle. The pool secretary's close rewrites that doc with its raw findings and
  normally cuts the seed and crank handle, so Luhmann curates a clean doc; a
  watermark's doc is never curated, so for a watermark the close keeps them
  (found missing in the first live test, 2026-10-31). A CLI-origin request keeps
  today's behaviour: the cut, and its doc dropped at the return hop.
- **Retired by the caller's next finding.** When `listen` hands the caller one
  or more findings, it removes the docs kept from the previous delivery and keeps
  the ones behind the findings it is delivering now. So the kept doc is always
  the one behind the finding just read, and a session holds at most one
  delivery's worth. An ambient recollection retires nothing: it arrives on the
  watcher's schedule rather than the caller's, and would otherwise sweep the doc
  away before the caller decided whether to look.
- **A hunt that delivers nothing keeps nothing.** A silent close, or a finding
  with no subscriber to receive it, removes the doc at close as before, since
  nothing will ever retrieve it.
- **`listen` names it.** After the result docs, `listen` adds one line per kept
  doc: the `ark fetch` command that reads it, that it is kept until the next
  finding, and that a `.jsonl` hit in its seed is a session whose neighbourhood
  `ark chunks <path:range> --before N --after N` opens. The caller reads the doc
  only when it wants to, piping `ark fetch` through grep or sed for the parts it
  needs, so nothing enters its context unasked.
- **A kept doc can linger.** A session that never listens again keeps its last
  delivery's docs until the server restarts, when `tmp://` is gone anyway: one
  delivery's worth per session, so no sweep.

## Recommend — the directed hunt also curates

A finding is *consumed and evaporates*; the corpus is no denser afterward. A
directed hunt can instead lay down a **persistent connection** — the
highest-value use of the corpus. So the bloodhound emits `## Recommend:`
connecting-tag proposals **alongside** `## Finding:`, promoting a query that
proved its worth into a tag on the chunks it surfaced. This is **Query
Crystallization**: search and tagging are the same act at different
time-horizons, and a query that keeps earning its keep gets promoted into a tag
so the corpus answers it for free thereafter.

**The query is the tag context.** The clue that directed the hunt is exactly
the signal a good tag needs: it steered the search *and* colors the proposed
value. A chunk surfaced by a clue about French-Indian fusion earns `@cuisine:
mostly French, influenced by Indian` — the value carries the query's angle. A
recommend on a directed search is therefore better warranted, and less
intrusive, than an ambient one: the bridge to the user's intent is explicit,
not guessed.

**The deposit lands on the found chunks.** The secretary is given the clue and
the seed chunks, never the current conversation, so it tags only what the hunt
surfaced. (Applying a tag to the *current context* is recall's move — recall
has no query, so its conversation context does that double duty. The bloodhound
is query-pure.)

The flow is **agent-driven** — two LLM passes, not the statistical
find-connections substrate:

1. The **seed** already carries each seed chunk's full tag set
   (`AllTagsForChunk`, the `[tags]` on every `## Recall seed` line), so the
   secretary sees the bridge vocabulary already near the query's angle and can
   avoid redundant proposals.
2. The **secretary** (Haiku) proposes connecting tags along the clue's angle
   for the chunks it holds — skipping a chunk's existing tags, refining an
   existing tag, or coining a new name (its agent definition runs `ark tag defs`
   at the top, so it knows the vocabulary's names *and meanings*). It emits each
   via `ark connections recall recommend`. New tag **names** are in scope; tag
   **definitions** are not (that stays #5, RP/RPE/RR). The secretary is
   **disposition-agnostic** — it does not choose internal versus external, and
   phrases a refinement in English ("replace the existing value with …").
3. `close` flushes the recommends into `ark-bloodhound-result` **alongside** the
   findings (see "Recommends ride the finding stream"). Today a `## Recommend:`
   fired during a directed hunt is dropped; routing it into the bloodhound
   stream is a core fix this feature makes.
4. The **calling assistant** reads the result, folds the finding in, and
   **winnows** the recommends at its discernment gate (`discussed-tags.md`) —
   dropping weak bridges, refining, adding its own. This second pass *is* the
   cap; no fixed N.
5. For each survivor the assistant **authors a durable candidate** — `ark ext
   candidate TARGET tag value --disposition <int|ext> [--replace]` — stamping
   the disposition (asked once per context, default external) and translating a
   secretary's English "replace" intent into `--replace`. The candidate is the
   durable async hand-off: the assistant accepts it on the user's OK, or it
   waits for the Tag Forge or a later `ark ext accept`.

**Proposals are inert.** A `## Recommend:` tag is written back-quoted (see
[simple-recall.md](simple-recall.md), "Result doc shape") so ark never indexes
the *proposal* as a live tag on the doc carrying it. The invariant must hold at
every indexed hop — secretary curation doc, result doc, session — which is the
**Watermark** pattern: the tag rides content already scanned, recognized by the
assistant, never acted on by the indexer.

### Recommends ride the finding stream

Two in-flight doc streams exist per session: the finding stream keyed by the
bloodhound cookie, and the ambient result stream keyed by the fire token. A
`## Recommend:` fired during a **directed** hunt must ride the **finding**
stream so `close` flushes it into `tmp://ARK-BLOODHOUND/finding-<S>-<B>`
alongside the `## Finding:` items, under the `@ark-bloodhound-result=<S>` tag
the assistant already listens on. Without this routing the directed recommend
is left on the ambient stream, which the bloodhound `close` never touches, and
the proposal is silently dropped.

### Opt-out — `<BLOODHOUND notags>`

A bare `<BLOODHOUND>clue</BLOODHOUND>` curates. `<BLOODHOUND notags>` suppresses
the whole tag apparatus for **that hunt**: the watcher omits the `[tags]` from
the seed lines and the crank handle tells the secretary to propose nothing, so
the hunt returns findings only. Plenty of directed searches are mere lookups
where a connection is clutter; `notags` is the escape hatch for them. The
ambient counterpart is `<RECALL notags/>` (see [simple-recall.md](simple-recall.md),
"Opt-out").

## Scoping a hunt — file globs

A hunt is **pull**: the assistant asked a specific question, so narrowing where
the answer may live is legitimate in a way it never is for ambient recall. The
opening tag therefore takes two **repeatable** attributes, alongside `notags`:

```
<BLOODHOUND filter-files="~/work/ark/**" filter-files="~/work/microfts2/**" exclude-files="**/*.jsonl">
where did we settle the chunker interface? pointers
</BLOODHOUND>
```

- `filter-files="GLOB"` — positive. A path must match **at least one** positive
  glob to be a candidate. With none present, every path is a candidate (the
  unscoped default, which stays the norm).
- `exclude-files="GLOB"` — negative, applied after the positive set; an
  exclusion wins over a match.
- Both repeat freely, in any order, mixed with each other and with `notags`.
- An attribute whose value is empty is ignored rather than treated as a glob
  that matches nothing — a stray `filter-files=""` must not silently empty the
  corpus.
- **No scope breaches the fence.** `system_exclude`
  ([search-filtering.md](search-filtering.md)) holds for every hunt, scoped or
  not, at both enforcement points below: a `filter-files=` pointing into a
  fenced directory still yields nothing from it. Unlike a positive `-files`,
  a hunt's scope is never read as a person asking to look inside the fence.

### Globs mean what `ark search -files` means

The secretary widens the trail with its own `ark search` calls, so a hunt's
scope has **two** enforcement points: the Go-side `Recall` seed and the
secretary's CLI searches. If they interpret a glob differently the hunt is
scoped to two different things and nothing says so. They are therefore held to
one meaning — the meaning `ark search -files GLOB` already has:

- **Anchoring.** A glob starting with `/`, `~`, or `tmp://` is absolute and
  passes through (on Windows, so is one starting with a drive or `\`). Any other glob is **relative to the current project** and is
  joined to it, exactly as the `ark search` CLI joins an unanchored `-files`
  glob to the client's working directory ([cli-commands.md](cli-commands.md),
  `-files`). So `**/*.jsonl` in a hunt means "the JSONL under this project",
  which is what it reads as.
- **Matching.** After anchoring, a path matches by basename or by full-path
  glob — the same test `-files` applies.

"The current project" is resolved per surface, and neither surface has to be
told: a watermark takes the **session's own working directory**, read from the
`cwd` field of the assistant JSONL line carrying it (every assistant line
carries one); `ark bloodhound search` takes the **client's** working directory
and anchors CLI-side before submitting, the way `ark search` already anchors
`-files`.

The leading `/` is therefore the escape hatch from project-anchoring, and the
difference is easy to miss:

| glob | means | matches |
|---|---|---|
| `/**/*.go` | any indexed Go file, anywhere in the corpus | every project |
| `**/*.go` | Go files at any depth **within this project** | this project only |
| `*.go` | Go files at this project's **top level** | no subdirectories |
| `~/work/ark/**` | that tree, wherever the hunt was emitted from | one named tree |

The third row is the sharp edge: a bare `*.go` is joined to the project
directory *before* matching, so it never becomes the match-any-basename pattern
it resembles. Depth always needs an explicit `**/`.

Anchoring happens **once**, at the surface that knows the directory, and what
travels onward is always an absolute glob. That is what makes the two
enforcement points agree: the seed filters on the absolute glob, and the
secretary's `ark search -files` receives the same absolute glob and passes it
through its own anchoring untouched. No cwd is ever inferred server-side and no
glob is anchored twice.

**The scope is applied at admission, not after ranking.** The `Recall` substrate
gates every candidate chunk through a single admission point, and the path check
belongs *there* — so out-of-scope chunks never enter the scored set and the
hunt's top-K is computed **within** the scope. Filtering the ranked result
instead would apply K first, so a scoped hunt whose global top-K all fell
outside the scope would return little or nothing while looking exactly like a
hunt that found nothing. Admission-time filtering is the difference between a
narrowed hunt and a silently truncated one.

**Every search leg honors the scope before its own cut.** The substrate's legs
(meaning, trigram, and the tag axis) each gather a capped candidate set before
admission, so a leg that took a corpus-wide top-N and left the scope to
admission would rebuild the rejected post-filter one level down. Each leg
therefore applies the scope inside its own retrieval: the meaning leg skips
out-of-scope chunks while it walks the embeddings, the trigram leg searches
only the files the scope resolved to (the same set admission uses, so the
globs are read once), and the tag axis counts only values that carry an
in-scope chunk. Found 2026-10-24: a hunt scoped to six rulebooks
seeded nothing, because identical copies of those books elsewhere in the corpus,
and months of chat about them, filled every leg's cut.

The scope governs **search candidates only**. Chunks the caller injects as
conversation context (`RecallOpts.ConversationChunks`, the `--propose` path) are
the caller's own material rather than search hits, and are never path-filtered.
A bloodhound seed injects none, so this is a contract on the shared substrate,
not a bloodhound behavior.

**A positive glob that matches no indexed file says so.** If a hunt carries
positive globs and none of them match any indexed path, the `## Recall seed`
block states that explicitly, naming the globs — distinct from the ordinary
empty-seed note. Otherwise a mistyped glob is indistinguishable from a corpus
that has nothing, and the hunt returns a confident "nothing found" that is
wrong. The hunt still dispatches: the secretary can widen, and the note tells it
(and the reader of the finding) why the seed was bare.

**The globs never become the secretary's judgment.** The Haiku is not told to
add flags to its searches. The crank handle carries the scope as a **ready-made
`-with -files` / `-without -files` filter string**, already anchored and quoted,
which the secretary appends to every search verbatim — it transcribes, it does
not compose. A mistyped or forgotten glob must never be a weak-model decision.
The scope directive rides beside the `no-tags` directive under the `## Search
task` header, where the crank handle's scope→filters step reads it. The filter
string **composes with** the `scope` word's own mapping rather than replacing
it: both are `-with -files` rows, which intersect, so `scope: code` plus
`filter-files="~/work/ark/**"` means Go files under that tree.

One asymmetry is worth naming because it is **pre-existing and untouched**: the
seed applies the file globs but not the `scope` word, since `scope` is a
directive rather than a search idea and was never folded into the seed search.
The file globs are precisely the part of a hunt's scope this feature makes
consistent across both enforcement points; the `scope` word's own looseness is
unchanged.

**Opt-in per hunt, never inherited.** Scope lives on the watermark that carries
it and nowhere else. Ambient recall does not read this tag and so cannot acquire
a scope from it; the standing rule that recall must not filter by current-project
scope is untouched.

## Async only (sync deferred)

Delivery is **fire-and-forget**: the assistant emits the watermark, keeps
reasoning, and the finding surfaces through `listen` in a later turn — the truer
Sherlock. The opt-in **sync** path (watermark + an explicit block on the
specific `<B>` result, for "need it now") is a deliberate non-goal of this
slice; it would need the assistant to hold `<B>` and a blocking fetch keyed on
it. Recorded for a later seam.

## What this slice does not do

- **No sync/blocking delivery.** Async via `listen` only (above).
- **No `/minimap` at warm spawn.** The crank handle's scope mapping suffices;
  the richer navigation primer is a later step.
- **Own result subscription, shared input tube.** The bloodhound's *input*
  rides the shared `@ark-secretary-work` tube (one secretary `next` for all task
  types); its *output* gets its own `@ark-bloodhound-result` subscription, which
  the assistant's `listen` subscribes to and which gates recognition — decoupled
  from ambient recall's `@ark-recall-result` gate.
- **No watcher interaction with the ambient fire.** Recognition is orthogonal
  to arm/cancel/fire; it neither triggers nor suppresses a curation pass.
- **No new tag *definitions*, no secretary-authored RJ writes.** The bloodhound
  now recommends connecting tags (see "Recommend — the directed hunt also
  curates"): new tag *names* are in scope, but definitions stay #5 (RP/RPE/RR).
  The secretary only proposes; the calling assistant winnows and authors the
  durable candidate, so no RJ record is written by the secretary (unchanged from
  simple-recall.md).

## Test strategy

- **Recognition** — `OnAppend` fed `newBytes` containing an assistant line with
  `<BLOODHOUND>…</BLOODHOUND>` writes `tmp://ARK-BLOODHOUND/task-<S>-<B>` with the
  crank handle wrapping the captured payload; an append with no watermark writes
  none.
- **Recall seed** — a dispatched task doc carries a `## Recall seed` block
  between the `## Search task` payload and the crank handle, holding the top
  `Recall` candidates as `<path>:<range> (<size>) <score>` locator lines (no
  chunkid); a payload with no corpus match yields the empty-seed note and the
  task still dispatches.
- **Multi-line payload** — a watermark whose payload spans lines is captured
  whole (DOTALL).
- **Once-only** — the same watermark across two separate appends yields two
  tasks; within one append, one.
- **Independence from fire** — a watermark with no `turn_duration` still
  dispatches a task; it does not arm or cancel `pendingTimer`, and does not
  alter `pendingChunks`.
- **Bloodhound gate (decoupled)** — with no `@ark-bloodhound-result=<S>`
  subscriber, a watermark writes no task doc *even if* `@ark-recall-result` is
  subscribed; with the bloodhound-sub present, it does. Independent of the
  ambient gate, **and independent of whether a session secretary is standing** —
  recognition no longer requires one.
- **Server selection** — with both a session secretary and a free pool
  secretary available, the task doc lands on `@ark-secretary-work=<S>` (the
  session's own is preferred); with only the pool available, it is routed to a
  pool secretary as a raw hunt; with a session secretary and an empty pool, the
  session's own serves it as before.
- **Pool path is raw** — a watermark served by the pool returns to
  `@ark-bloodhound-result=<S>` directly and pushes **nothing** onto Luhmann's
  `next` queue, so an idle Luhmann is untouched by a watermark hunt.
- **Unservable reports** — subscribed, but no session secretary and a full
  pool with no room: a `## Finding:` doc lands on `@ark-bloodhound-result=<S>`
  naming the failed condition, rather than nothing at all. The negative case is
  the one this item exists to fix, so it is asserted, not assumed.
- **Dispatch priority** — with both a pending curation doc and a pending
  bloodhound doc, `next` returns the bloodhound doc first; lowest id within kind.
- **Seal** — the secretary running `ark search` / `ark chunks` is permitted;
  `Read` of an arbitrary path, `ark fetch`, and mutating verbs are still denied,
  and the denial stderr names the loop driver.
- **finding → result** — a `-loc` finding then `close` emits a `## Finding:`
  result doc tagged `@ark-bloodhound-result=<S>`; `-answer` carries synthesized
  text; `close` with no prior finding is a silent-close that still removes the
  task doc and logs.
- **Kept for the caller** — a close that wrote a finding leaves the task doc in
  place; the next `listen` delivering a finding removes the doc kept by the
  delivery before it and names the one it keeps; an ambient delivery removes
  nothing; a pool-served watermark's request doc is kept the same way, and a
  CLI-origin request doc is still dropped.
- **No own-session gate on finding** — a finding whose `-loc` resolves to the
  requester's own session is accepted (unlike `surface`).

## Sequencing

Depends on (all landed): Simple Recall watcher + secretary + builder verbs
([simple-recall.md](simple-recall.md)), the result-doc `listen` consumer, the
`ark-search` skill + finalized search crank handle (SHERLOCK.md "Build-step 2").

On landing, flip the `ark-search` skill's "forthcoming (2026-06-08)" marker on
the `<BLOODHOUND>` section — the path is now live.

Independent of: `ark-usage` trim and the `ark → /ark-search` wiring (step 4),
`/minimap` at warm spawn (step 4), and any sync-delivery seam.

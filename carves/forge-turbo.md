# Carve: Find Connections turbo

**Opened** 2026-11-12, split out of [cleanup](done/cleanup.md) Item 1.

Turbo is the agent mode of the Tag Forge's Find Connections. You pin a set of
chunks, and a Haiku sidecar (the `ark-connections` agent) reads them and
proposes **themes** that span the set and **shared tag candidates**, a tag name
with a value, each citing the chunk IDs that motivate it. Normal mode is the
Go-only substrate: sub-second, it proposes tag *names* from the existing
vocabulary, with no themes and no values. Turbo was the 5 to 60 second layer on
top. Both are specified in [specs/find-connections-substrate.md](../specs/find-connections-substrate.md).

DECIDED (Bill, 2026-11-12): **turbo is deferred, not retired.** The forge
itself has never been used in earnest; it remains a suspected powerful and
untested part of ark. Deciding turbo's fate before the forge has been used
would be deciding from a design document rather than from experience. So
cleanup Item 1 retires only spectral's LLM steps, and turbo stays wired in,
unused, until the forge has told us what it needs.

## Status

- [ ] **Item 1 — use the forge.** **OPEN.** Real curation sessions in the Tag
      Forge on normal mode, noting where its tag-name proposals fall short.
- [ ] **Item 2 — decide turbo's form.** **OPEN.** Waits on Item 1.
- [ ] **Item 3 — carry out the decision.** **OPEN.** Waits on Item 2.

<a id="1"></a>
## Item 1

What would show turbo is needed: a pinned set where the useful answer is a
grouping ("these five are all about X") or a *value* for a tag, which normal
mode cannot give. What would show it is not: normal mode's names, plus recall
and an occasional hunt, already carry the session.

Measured 2026-11-12: nothing in `apps/ark` requests `mode = "turbo"`, and the
server log holds no turbo request. That says it is unused, not that it is
unwanted, since the forge itself is unused.

<a id="2"></a>
## Item 2

The forks known so far, kept blurry until Item 1 sharpens them:

- **A forge-side hunt.** The forge sends the pinned chunks as a bloodhound
  clue and asks for themes and tag proposals. Hunts already deposit tags. This
  is distinct from the planned bloodhound option in the `<ark-search>`
  component, which takes a query and returns passages: that covers spectral's
  deep ask, not turbo's input or output shape.
- **Its own secretary class**, with themes and tag proposals as its doc shape.
  This needs the generic pool, where a class names its secretaries' skill
  (cleanup Item 1, DECIDED 2026-11-08), which does not exist yet.
- **Drop it**, if normal mode plus recall covers the forge.

Whichever wins, the current sidecar machinery goes: the Librarian's connections
queue, the `ark connections sidecar-*` verbs and their endpoints, the
`mcp.findConnections` bridge's turbo path, and the agent with its guard. Gap
O140 lists each with the requirements that retire. Normal mode shares the
`FindConnections` entry point and stays.

<a id="3"></a>
## Item 3

Not yet shaped.

# Deleted specs

A tombstone registry, not a spec: it describes nothing the system does. Each
entry names a spec that was deleted outright because its behavior is gone,
says what it covered, and lists the requirements it owned. Those requirements
are all retired and keep this file as their `**Source:**`, so a struck-through
`Rn` in an old design card or code comment still leads somewhere.

## spectral-search.md

Deleted 2026-11-12. LLM query expansion for the search panel: a Haiku step
guessed alternative tag names and values, a trigram match found them in the
tag-value index, and a second Haiku step curated the matches. It began as a
`claude --print` co-process (retired 2026-07-03) and ended as a sidecar queue
drained by the `ark-expansion` agent through `/search/curate` and
`ark search expand`. No client ever called it. What replaced it: the
related-tags lookup over per-term vectors ([tag-embeddings.md](tag-embeddings.md),
"Related Tags"), shown in `<ark-search>` and by `ark tag related`, and the
bloodhound mode of `<ark-search>` for the deep ask
([ark-search.md](ark-search.md)).

Owned R1235–R1273 and R1378–R1383. R1266 and R1267, a scroll rule for the
content page that had nothing to do with search and had gone stale, retired
in favor of a requirement under viewer.md.

# Sequence: Related Tags

**Requirements:** R3889-3897, R3900, R3903-3906, R3917, R3922

## Lookup and candidates

```
ark-search            Host page        Server/Librarian                     Store
  |                      |                     |                               |
1.
  |--relatedTags(q)----->|                     |                               |
1.1                      |--POST /search/related {query, k}------------------->|
1.2                      |                     |--EmbedQuery(q)                |
1.3                      |                     |--TvidMap snapshot: live values, tagTerms(value) → live terms, counts
1.4                      |                     |--ScanTagValueEmbeddings------>|
1.5                      |                     |--ScanTermEmbeddings---------->|
1.6                      |                     |  cosine every live EV + live EW; merge term = whole value; top k
  |                      |<--[]TagMatch--------|                               |
  |<--TagMatch[]---------|                     |                               |
1.7 render related row (<= 8)                  |                               |
1.8
  |--tagFiles(top 5)---->|                     |                               |
1.8.1                    |--POST /search/related/files [{tag, value}]--------->|
1.8.2                    |                     |  relatedFilesOp: fts.Copy(); SearchGrouped per pair
  |                      |<--groups per pair---|                               |
  |<--SearchResultGroup[]|                     |                               |
1.8.3 merge as candidates, drop paths literal results already show
```

## Command line

```
ark tag related         Server/Librarian
  |                            |
2.
  |--POST /search/related----->|   (same as 1.1-1.6)
  |<--[]TagMatch---------------|
2.1 print `- @tag: value` bullets best first (or --json)
```

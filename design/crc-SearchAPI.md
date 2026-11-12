# SearchAPI
**Requirements:** R1352, R1353, R1354, R1355, R3900, R3901, R3902

TypeScript interface defining the contract between the search
component and the server. The search-relevant subset of HostAPI.

## Knows
- nothing — it is an interface, not a class

## Does
- search(query, mode?): returns grouped results
- tagComplete(prefix): returns tag name completions from D records
- tagValueComplete(tag, prefix): returns value completions for a tag
- navigate(path): asks host to open a different file
- showInFolder?(path): show file in native file manager
- relatedTags?(query, k?): the related-tags lookup, returns TagMatch[] (R3900)
- tagFiles?(tags): the files carrying each tag/value pair, returns SearchResultGroup[] (R3900)
- hunt?(clue): a bloodhound hunt, resolves to HuntResult — `{findings:
  HuntFinding[]}` (path, range, note) or `{failure: "no-luhmann" | "busy" |
  "timeout", message}` (R3900, R3901)
- none of the optional methods present → literal search alone (R3902)

## Collaborators
- ArkSearchElement: depends on this interface
- HostAPI: extends this interface with save(), setTags()

## Sequences
- seq-tag-click.md
- seq-ark-search-render.md

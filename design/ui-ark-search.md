# UI: ark-search filter layouts
**Requirements:** R1438-1442, R1448-1453, R4050

Two layouts inside the `<ark-search>` element (crc-ArkSearchElement.md), both
built by `ark-search/src/ark-search-element.ts`. The intent behind them is in
[specs/ark-search.md](../specs/ark-search.md) (Query Expansion and OR Groups, Filter Persistence); this
file numbers their elements so the code can cite each one with `UI:`.

### 1. OR Group

An expanded filter row becomes a group of concrete rows, any of which may match.

```
┌─ OR ──────────────────────────────────────────────┐   ← 1.1
│ [with ▾] [tag ▾] @[decision]: [LMDB________] [x]  │   ← 1.2, 1.3
│ [with ▾] [tag ▾] @[direction]: [LMDB_______] [x]  │
└───────────────────────────────────────────────────┘
```

1.1 the group's border and its "OR" label set it apart from a plain filter row; it is drawn only for two rows or more (R1442)
1.2 each row of a freshly expanded group starts with the polarity of the row it was expanded from (R1439)
1.3 `x` removes its row, and removing the last one removes the group (R1440, R1441)

### 2. Chip Bar

Saved filter presets, shown below the filter rows (R1448).

```
[+ save] | [ark project x] [no jsonl x] [...]      ← 2.1, 2.2, 2.3, 2.4
```

2.1 `[+ save]` prompts for a name and saves the current filter groups to localStorage under `ark-search-filters` (R1449, R1452)
2.2 clicking a chip's name loads its saved groups and rows back into the element (R1450, R1453)
2.3 `x` removes the chip from localStorage (R1451)
2.4 `[...]` opens a dropdown holding the chips past the first three (R4050)

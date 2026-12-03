# Test Design: FilterPolarity
**Source:** crc-ArkSearchElement.md

The group owns a filter's polarity: the chunk filters the element sends carry
`group.polarity`, never a row's. Before 2026-11-30 a row's `[with ▾]` select
wrote only `row.polarity`, so changing it re-ran the same search. These tests
guard the rule in `filter-polarity.ts`. They do not guard the element's call to
it, which needs a DOM the package's `node --test` suite does not have.

## Test: a single row's polarity change reaches the group the search reads
**Purpose:** setting a one-row group's polarity changes the polarity its chunk filter is sent with
**Input:** a group of one `with` row, set to `without`
**Expected:** the group and its row both read `without`
**Refs:** crc-ArkSearchElement.md, ui-ark-search.md
**Code:** ark-search/src/filter-polarity.test.ts
**Alarm:** 1
**Fire alarm:** leave `group.polarity` unset in setGroupPolarity, the original defect's effect; both tests go red, `expected: 'without' actual: 'with'`
**Inject:** ark-search/src/filter-polarity.ts:setGroupPolarity
@alarm-hash: 59997e2846d28192
**Pulled:** 2026-12-01 — re-pulled to fingerprint under minispec #145: with `group.polarity` left unset, both tests red, `expected: 'without' actual: 'with'`; restored clean *Earlier —* 2026-11-30 — rang: with `group.polarity` left unset both tests failed, `expected: 'without' actual: 'with'`; restored clean

## Test: every row of an OR group follows the group
**Purpose:** an OR group has one polarity, so its rows all show it
**Input:** a group of three `without` rows, set to `with`
**Expected:** the group and all three rows read `with`
**Refs:** crc-ArkSearchElement.md, ui-ark-search.md
**Code:** ark-search/src/filter-polarity.test.ts

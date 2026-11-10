# Test Design: TmpStrategy
**Source:** crc-DB.md
**Requirements:** R2913

## Test: tmp:// writes extract tags with the document's strategy
**Purpose:** AddTmpFile, UpdateTmpFile and AppendTmpFile read tags with the strategy they were given, so markdown's mention rules apply (gap O263)
**Input:** a fixture DB whose "markdown" chunker yields the whole file as one chunk; content holding a fenced `@fenced: no` and a bare `@real: yes`, written through each of the three paths
**Expected:** after each write the overlay holds `real=yes` and no `fenced`
**Refs:** crc-DB.md, crc-Indexer.md
**Code:** tmp_tag_store_test.go
**Alarm:** 1
**Fire alarm:** restore the pre-fix accumulator at the three sites, `&chunkAccumulator{tagless: db.strategyTagless(strategy)}`, which drops the strategy; all three paths report `fenced:no`
**Inject:** db.go:AddTmpFile, db.go:UpdateTmpFile, db.go:AppendTmpFile
@alarm-hash: eff03dc9fced3aea
**Pulled:** 2026-11-10 — rang: with the pre-fix accumulator restored at all three sites, AddTmpFile, UpdateTmpFile and AppendTmpFile each reported map[fenced:no real:yes]

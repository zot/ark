# Test Design: a hunt's clue plants no tag
**Source:** crc-RecallWatcher.md, crc-RecallAgentBuilder.md

## Test: the escape round-trips and leaves no tag
**Purpose:** the clue survives the request doc exactly, and its escaped form is never a tag
**Input:** clues with a tag-shaped `@` mid-line, at the start, after a newline and after a tab; ones already holding one and two backslashes before an `@`; an email address; backquoted and quoted mentions; a trailing backslash
**Expected:** unescapeClueTags(escapeClueTags(c)) == c for each; ExtractTagValues on each escaped clue yields nothing
**Refs:** crc-RecallWatcher.md, R3879, R3880
**Code:** clue_mention_test.go
**Alarm:** 1
**Fire alarm:** make rewriteClueAts ignore the backslashes already in front of an `@` (always write exactly one, or none when unescaping). Red: the round trip changes "already escaped \@x: y"
**Inject:** recall_watcher_cli.go:rewriteClueAts
@alarm-hash: b95f6b4e4691954d
**Pulled:** 2026-11-11 — rang: rewriteClueAts writing a fixed run instead of lengthening or shortening the one already there, "round trip changed the clue" for the already-escaped cases; restored clean

## Test: task doc and finding header plant no clue tag
**Purpose:** the two docs the secretary and the caller read carry the clue as a mention and keep their routing head tags
**Input:** buildSearchTask and bloodhoundFindingHeader for the clue "Which @pattern: tag values do we use?"
**Expected:** no `pattern` tag in either; `ark-secretary-work` and `ark-bloodhound-result` still extracted; the escaped clue is present
**Refs:** crc-RecallAgentBuilder.md, R3879
**Code:** clue_mention_test.go
**Alarm:** 2
**Fire alarm:** write the clue raw in bloodhoundFindingHeader, as before. Red: "the finding header planted the clue's @pattern: as a tag"
**Inject:** recall_agent_builder.go:bloodhoundFindingHeader
@alarm-hash: 14a9f48013e4817b
**Pulled:** 2026-11-11 — rang: the clue written raw in bloodhoundFindingHeader, "the finding header planted the clue's @pattern: as a tag"; restored clean

## Test: a request doc reads back as written
**Purpose:** the escape never reaches the seed or the task: the request doc that carries a hunt reads back as the caller's clue
**Input:** a real DB; a request doc in the form BloodhoundCLIOpen writes, its payload escaped; readCLIRequestPayload
**Expected:** the payload as written, backslashes the caller typed included
**Refs:** crc-RecallWatcher.md, R3880
**Code:** clue_mention_test.go
**Alarm:** 3
**Fire alarm:** drop unescapeClueTags from readCLIRequestPayload. Red: "request doc read back as ... want the clue as written". Before this test the whole suite stayed green under that injection (2026-11-11)
**Inject:** recall_watcher_cli.go:RecallWatcher.readCLIRequestPayload
@alarm-hash: 74199e7473424a1d
**Pulled:** 2026-11-11 — rang: unescapeClueTags dropped from readCLIRequestPayload, "request doc read back as" the doubly escaped `Which \@pattern: ...` instead of the clue as written; before this test the suite stayed green under the same injection; restored clean

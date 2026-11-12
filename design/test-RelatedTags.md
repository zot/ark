# Test Design: the related-tags lookup and its term vectors
**Source:** crc-Librarian.md

The lookup's decisions are pure once the vectors are in hand: which terms a
value yields, which stored vectors are live, how a term and a whole value
merge, which terms still need embedding. So the ranking is split from the
model (`rankRelated` takes the query vector), and these tests feed it small
hand-built vectors with no model and no index. The store half runs against a
real bbolt file, like the other Store tests.

## Test: a list-shaped value yields one term per part, any other value itself
**Purpose:** tagTerms splits only values whose commas join items, so prose values never become fragments
**Input:** `theology, vele, cosmology`; `judaeo-christian, free-will.`; `post, don't call: the work goroutine posts next`; `yes, but: not today` (short parts, so only the punctuation rule holds it whole); `use LMDB`; `a, ` + a 45-character part; `a,,b`
**Expected:** three terms; two terms with the trailing period dropped; both prose values whole; `use LMDB` whole; the over-long-part value whole; the empty-part value whole
**Refs:** crc-Librarian.md, R3882, R3883
**Code:** related_tags_test.go
**Alarm:** 1
**Fire alarm:** drop the sentence-punctuation check from isListShaped. Red: `yes, but: not today` splits into `yes` and `but: not today`. (The longer prose value does not ring: its second part is 41 characters, so the length rule holds it whole on its own.)
**Inject:** librarian.go:isListShaped
@alarm-hash: 71a47784092f93af
**Pulled:** 2026-11-12 — rang: with the punctuation check dropped from isListShaped, tagTerms("yes, but: not today") returned ["yes" "but: not today"]. A first pull with only the long prose value did not ring: its 41-character part trips the length rule on its own, so the case was added. Restore byte-identical.

## Test: only live vectors are ranked
**Purpose:** a stored vector whose value or term no longer exists never reaches the user (R3887's leftovers are skipped)
**Input:** a value map holding `topic: theology, vele`; EV vectors for its tvid and for a tvid the map does not hold; EW vectors for `topic/theology` and for `topic/doctrine`, which no current value carries; every vector equal to the query
**Expected:** entries for the live value, `theology` and `vele` where vectors exist; none for the dead tvid or for `doctrine`
**Refs:** crc-Librarian.md, R3889, R3890
**Code:** related_tags_test.go
**Alarm:** 2
**Fire alarm:** skip the live-term check for EW vectors in rankRelated. Red: `doctrine` appears.
**Inject:** librarian.go:rankRelated
@alarm-hash: 6a997ddda40e5bc3
**Pulled:** 2026-11-12 — rang: without the live-term check in rankRelated's EW loop, "topic: doctrine" (no current value carries it) appeared among the entries. Restore byte-identical.

## Test: a term that is also a whole value is one entry, and counts its values
**Purpose:** the row never shows the same tag and word twice, and a term's count says how many values carry it
**Input:** values `topic: theology` and `topic: theology, vele` and `topic: vele, cosmology`; EV vectors for all three, EW vectors for `theology`, `vele`, `cosmology`, scored so the EW `theology` beats the EV `theology`
**Expected:** one `topic: theology` entry at the EW score, count 2; `vele` count 2; `cosmology` count 1
**Refs:** crc-Librarian.md, R3891, R3892
**Code:** related_tags_test.go
**Alarm:** 3
**Fire alarm:** append EW entries without merging into a same-named EV entry. Red: two `topic: theology` entries.
**Inject:** librarian.go:rankRelated
@alarm-hash: 6a997ddda40e5bc3
**Pulled:** 2026-11-12 — rang: with EW entries appended beside the EV entries instead of merged into them, "topic: theology appears 2 times, want once". Restore byte-identical.

## Test: only terms without a vector are embedded
**Purpose:** the batch embed computes exactly the live (tag, term) pairs that have no EW record
**Input:** values `topic: theology, vele` and `pattern: baton`; existing EW keys `topic/theology` and `topic/doctrine`
**Expected:** missing is `topic/vele` and `pattern/baton`, nothing else
**Refs:** crc-Librarian.md, R3886
**Code:** related_tags_test.go
**Alarm:** 4
**Fire alarm:** stop subtracting the existing keys in missingTerms. Red: `topic/theology` is listed again.
**Inject:** librarian.go:missingTerms
@alarm-hash: e013459cc9f2c22d
**Pulled:** 2026-11-12 — rang: with missingTerms no longer subtracting existing keys, it returned [{pattern baton} {topic theology} {topic vele}]. Restore byte-identical.

## Test: EW records round-trip, and rebuild drops them
**Purpose:** a term vector is stored int8 and read back, and DropEmbeddings removes every EW record with the other model-derived records
**Input:** a fresh store; write two term vectors; scan; DropEmbeddings; scan again
**Expected:** the first scan returns both (tag, term) keys with vectors whose cosine to the originals is above 0.99; the second returns none
**Refs:** crc-Store.md, R3885, R3887
**Code:** related_tags_test.go
**Alarm:** 5
**Fire alarm:** leave the EW prefix out of DropEmbeddings. Red: the second scan returns two records.
**Inject:** store.go:Store.DropEmbeddings
@alarm-hash: 5198a837bd51e3da
**Pulled:** 2026-11-12 — rang: with the EW deletion removed from DropEmbeddings, "DropEmbeddings left 2 EW records, want 0". Restore byte-identical.

## Test: the lookup refuses without a model
**Purpose:** `POST /search/related` answers 503 rather than an empty list when nothing can embed, so a client can tell "no related tags" from "no lookup"
**Input:** a Librarian with no model configured; a POST through the handler
**Expected:** status 503, and the body names the missing model
**Refs:** crc-Librarian.md, R3893, R3897
**Code:** related_tags_test.go
**Alarm:** 6
**Fire alarm:** answer 200 with an empty list when EmbeddingAvailable is false. Red: status 200.
**Inject:** librarian.go:Librarian.HandleRelated
@alarm-hash: 1b43da7df176d470
**Pulled:** 2026-11-12 — rang: answering 200 with an empty list when no model is configured gave "status = 200, want 503". Restore byte-identical.

## Test: `ark tag related` prints one bullet per entry
**Purpose:** the CLI's output is markdown an agent reads directly: the tag and value in tag syntax, the score, and the count only where it says something
**Input:** entries `topic: theology` (0.88, count 2) and `pattern: baton` (0.61, count 1)
**Expected:** `- @topic: theology (0.88, 2 values)` then `- @pattern: baton (0.61)`
**Refs:** crc-CLITree.md, R3895
**Code:** cmd/ark/tag_cli_test.go
**Alarm:** 7
**Fire alarm:** print the count for every entry. Red: `- @pattern: baton (0.61, 1 values)`.
**Inject:** cmd/ark/tag_cli.go:formatRelatedTags
@alarm-hash: 3bd714ae71b92497
**Pulled:** 2026-11-12 — rang: printing the count for every entry broke the expected output (`- @pattern: baton (0.61, 1 values)`). Restore byte-identical.

## Test: tag definitions take no part
**Purpose:** a `@tag:` value is a definition, not vocabulary in use, so it yields no terms and never ranks (R3922)
**Input:** values `tag: issue -- An open issue` and `topic: theology`; EV vectors for both and an EW vector for `tag/issue -- An open issue`, all equal to the query; then missingTerms over the same values with no EW records
**Expected:** rankRelated returns only `topic: theology` entries; missingTerms lists only `topic/theology`
**Refs:** crc-Librarian.md, R3922
**Code:** related_tags_test.go
**Alarm:** 8
**Fire alarm:** let liveTerms count values of the tag `tag`. Red: missingTerms lists `tag/issue -- An open issue` and the definition ranks.
**Inject:** librarian.go:liveTerms
@alarm-hash: 54005dc1f8caa6f2
**Pulled:** 2026-11-12 — rang: with liveTerms counting values of the tag `tag`, missingTerms listed {tag issue -- An open issue}. Restore byte-identical.


## Test: a term is embedded with its hyphens as spaces
**Purpose:** the model reads a hyphenated term as words, the same conversion tag names and values get
**Input:** `judaeo-christian`
**Expected:** `judaeo christian`
**Refs:** crc-Librarian.md, R3884
**Code:** related_tags_test.go
**Alarm:** 9
**Fire alarm:** return the term unchanged from termEmbedText. Red: `judaeo-christian`. Found 2026-11-12 by injecting past the list: with this conversion removed the whole suite stayed green.
**Inject:** librarian.go:termEmbedText
@alarm-hash: 1e7858d0c621b47e
**Pulled:** 2026-11-12 — rang: with termEmbedText returning the term unchanged, it gave "judaeo-christian". Restore byte-identical.

# Test Design: ContainsTerms
**Source:** crc-Searcher.md, crc-CLI.md

#206: each `-contains` argument and bare term is one term, taken as the shell
delivered it, and the terms travel as a list to the search (never joined and
split again). The fixture tells the readings apart: a file with `"hello world"`
in quotes, one with the bare phrase, one with the two words apart.

## Test: the primary contains search takes its terms as given
**Purpose:** R3786, R3788, R3789: `SearchSplit` with `ContainsTerms` searches each term as-is (a quote is a character, a space part of the term) and requires every term; with only `Contains` it reads the string by the query syntax, as the Lua UI and an older client send it
**Input:** the three-file fixture; `ContainsTerms` `["\"hello world\""]`, `["hello world"]`, `["hello","world"]`, and `Contains` `"\"hello world\""` alone
**Expected:** the quoted term hits only the quoted file; the spaced term the quoted and bare files; two terms all three; the string alone the quoted and bare files
**Refs:** crc-Searcher.md, R3786, R3788, R3789
**Code:** contains_terms_test.go
**Alarm:** 1
**Fire alarm:** make `searchContains` join the terms and search the string, `s.fts.Search(strings.Join(opts.ContainsTerms, " "), ...)`, the join-and-decode #206 removes; red is the quoted term also hitting bare.md
**Inject:** search.go:searchContains
@alarm-hash: b24971b3a72fb02e
**Pulled:** 2026-11-03 — rang: `primary, quote is a character: hit [bare.md quoted.md], want [quoted.md]`; restore clean

## Test: a contains filter row takes its terms as given
**Purpose:** R3788: a row's `Terms` keep a chunk holding every term, each as-is, the same as the primary; `-without` subtracts on the same test
**Input:** primary `said` (all three files); rows with terms `["\"hello world\""]`, `["hello","world"]`, and `-without` `["hello world"]`
**Expected:** only the quoted file; all three; only the apart file
**Refs:** crc-Searcher.md, R3788
**Code:** contains_terms_test.go
**Alarm:** 2
**Fire alarm:** route every contains row to the old single-substring filter, `ContainsChunkFilter(row.Query, ...)`, ignoring `Terms`; red is the two-term row dropping apart.md
**Inject:** search.go:rowChunkFilter
@alarm-hash: d303d26aa123c0fa
**Pulled:** 2026-11-03 — rang: `row: two terms, both required: hit [bare.md quoted.md], want [apart.md bare.md quoted.md]` (injected by skipping the Terms branch, which routes to ContainsChunkFilter(row.Query)); restore clean

## Test: the filter stack keeps each argument as one term
**Purpose:** R3786, R3787, R3790: `parseFilterStack` keeps each argument as one term, bare terms join the current contains entry, a row keeps its own terms, and `-parse` lists them, quoting (with `\"`) only a term holding a space or a quote or starting with `-`
**Input:** `fred ethel`; `-contains "format version" 2`; `-contains '"x"'`; `-contains -bubba fred`; `fred -without lucy ricky`
**Expected:** the terms as given per entry, and `-parse` lines `-contains fred ethel`, `-contains "format version" 2`, `-contains "\"x\""`, `-contains "-bubba" fred`, `-contains fred -without -contains lucy ricky`
**Refs:** crc-CLI.md, R3786, R3787, R3790
**Code:** cmd/ark/filterstack_terms_test.go
**Alarm:** 3
**Fire alarm:** have the parser split its arguments on spaces, `strings.Fields(strings.Join(accum, " "))` for the entry's terms; red is the phrase case reading `["format" "version" "2"]`
**Inject:** cmd/ark/main.go:parseFilterStack
@alarm-hash: 1aecdda2373cdfed
**Pulled:** 2026-11-03 — rang: `a phrase is one argument: terms [["format" "version" "2"]], want [["format version" "2"]]`; restore clean

## Test: the server reads the terms from the request
**Purpose:** R3789: `buildSearchOpts` carries `contains_terms` into `SearchOpts.ContainsTerms`, so a running server searches the terms the CLI parsed
**Input:** a `searchRequest` with `Contains` `a b` and `ContainsTerms` `["a b"]`
**Expected:** `ContainsTerms` is `["a b"]`
**Refs:** crc-Server.md, R3789
**Code:** contains_terms_test.go
**Alarm:** 4
**Fire alarm:** drop the `ContainsTerms` line from `buildSearchOpts`; red names `ContainsTerms` as empty
**Inject:** server.go:buildSearchOpts
@alarm-hash: a1a2886d0710b0cf
**Pulled:** 2026-11-03 — rang: `ContainsTerms = [], want ["a b"]`; restore clean

## Test: --multi over a contains entry takes its terms as given
**Purpose:** R3786: `Searcher.SearchMulti` searches a contains entry's terms through microfts2's `SearchMultiTerms`, so a quote stays a character there too. Found missing 2026-11-03 by injecting past the list: disabling the branch left the whole suite green
**Input:** the three-file fixture; `SearchMulti` with the query and `Contains` both `"\"hello world\""` and `ContainsTerms` `["\"hello world\""]`
**Expected:** only the quoted file
**Refs:** crc-Searcher.md, R3786
**Code:** contains_terms_test.go
**Alarm:** 5
**Fire alarm:** disable the terms branch in `SearchMulti`, so the contains string goes to `SearchMulti`; red is the quoted term also hitting bare.md
**Inject:** search.go:Searcher.SearchMulti
@alarm-hash: 58a957854c6983f9
**Pulled:** 2026-11-03 — rang: `multi with the quoted term hit [bare.md quoted.md], want [quoted.md]`; restore clean

## Test: the UI's contains text is split like a shell command line
**Purpose:** R3791, R3792: `ShellTerms` follows the shell's rules for double quotes and backslashes: unquoted whitespace separates, a quoted run keeps its spaces and joins its word, `\` outside quotes makes the next character literal, inside quotes only `\"` and `\\` escape, single quotes are ordinary, an unterminated quote runs to the end, a trailing backslash is itself
**Input:** a table of strings, among them `"\"hello\""` (Bill's example), `\"hello\"`, `foo"bar baz"`, `a\ b`, `"C:\Users\zot"`, `"a \\ b"`, `'single quotes'`, `"unterminated run`, `trailing\`
**Expected:** `"hello"` with its quotes, `"hello"`, `foobar baz`, `a b`, `C:\Users\zot`, `a \ b`, two terms with their single quotes, `unterminated run`, `trailing\`
**Refs:** crc-Searcher.md, R3791, R3792
**Code:** shellterms_test.go
**Alarm:** 6
**Fire alarm:** drop the inside-quotes escape, so `\"` inside quotes is copied as two characters; red names `"\"hello\""` splitting wrongly
**Inject:** shellterms.go:ShellTerms
@alarm-hash: 78afa15042cabe83
**Pulled:** 2026-11-03 — rang: `ShellTerms("\"hello\"") = ["\\hello\""], want ["\"hello\""]`; restore clean

## Test: /search/grouped reads the field like a shell
**Purpose:** R3791: the real `handleSearchGrouped` splits the primary's contains text and a contains row's text by `ShellTerms` and searches the terms as the CLI does
**Input:** the three-file fixture; POSTs with `"\"hello world\""`, `"hello world"` and `hello world` as the contains primary, and rows with `"\"hello world\""` and `hello world` under a primary `said`. Each carries a `session`, because `SearchGrouped` builds row filters only when a session supplies a chunk cache (storage Item 13, #209); once that is fixed this should send none, as the UI does
**Expected:** only quoted.md; quoted.md and bare.md; all three; only quoted.md; all three
**Refs:** crc-Server.md, crc-Searcher.md, R3791
**Code:** shellterms_test.go
**Alarm:** 7
**Fire alarm:** remove the `shellContainsTerms(&opts)` call from `handleSearchGrouped`; red is the escaped-quote primary finding nothing, since the string then falls back to microfts2's query syntax, where `\"` ends the phrase
**Inject:** server.go:handleSearchGrouped
@alarm-hash: 0b092c5b2d4fbfd5
**Pulled:** 2026-11-03 — rang: `escaped quotes are characters: hit [], want [quoted.md]`; restore clean. An injection past the list, emptying the row loop in shellContainsTerms, also went red: `a row is read the same way: hit [], want [quoted.md]`

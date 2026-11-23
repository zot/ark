# Test Design: PtyAttach
**Source:** crc-PtyAttach.md

The detach scanner is pure: chunks in, bytes to forward and actions out, no terminal and no
server. The properties that matter are invisible when violated: a missed prefix form just
types into Claude (found live 2026-11-23: Windows Terminal's `CSI 91;5u` let `d` through), a
held sequence never released stalls a bare Esc only until the next key, and a cancel that
discards one byte of an arrow key leaks `[A` into the child. Each reads as working until
someone tries to detach.

## Test: the prefix in every form detaches
**Purpose:** Ctrl-] as 0x1D, as the kitty protocol's `CSI 93;5u`, and as Windows Terminal's `CSI 91;5u`, with alternates, lock bits or an explicit press event, followed by `d`, `D`, `CSI 100u` or `CSI 100:68;2u`, detaches (R4005, R4006)
**Input:** scanAll over the eight forms, some split across chunks
**Expected:** actions show-prompt then detach; nothing after the prefix is forwarded
**Refs:** crc-PtyAttach.md, seq-pty-attach.md#1.4.1
**Code:** cmd/ark/luhmann_detach_test.go
**Alarm:** 1
**Fire alarm:** drop code 91 from the prefix test, keeping only the kitty spec's 93; the measured Windows Terminal case goes red
**Inject:** cmd/ark/luhmann_detach.go:classifyKey
@alarm-hash: f788acb0c270c436
**Pulled:** 2026-11-23 — 2026-11-23 — rang: TestDetachPrefixForms `windows terminal 91: actions [], want [1 3]` and the d forwarded

## Test: other modifiers and other keys are not the prefix
**Purpose:** ctrl+alt+], ctrl+super+], a bare ], ctrl+a, ctrl+\, a private-marker reply, ctrl+up and a bracketed paste pass through unchanged and open no escape (R4005, R4007)
**Input:** scanAll over each, one chunk
**Expected:** forwarded byte for byte, no actions, not in the escape
**Refs:** crc-PtyAttach.md
**Code:** cmd/ark/luhmann_detach_test.go
**Alarm:** 2
**Fire alarm:** drop the "no alt, super, hyper or meta" clause from the prefix test; ctrl+alt+] and ctrl+super+] open the escape and go red
**Inject:** cmd/ark/luhmann_detach.go:classifyKey
@alarm-hash: f788acb0c270c436
**Pulled:** 2026-11-23 — 2026-11-23 — rang: TestDetachPrefixNotOtherKeys `"\x1b[93;7u": forwarded "" with [1] (inEscape true)` and the ctrl+super case

## Test: release, repeat and modifier keys
**Purpose:** a release of the prefix is dropped; inside the escape a release, a repeat of the prefix and a modifier pressed alone leave it pending, and a prefix repeat outside it enters it (R4005, R4006)
**Input:** `x` + prefix release; prefix, its release, its repeat, LEFT_CONTROL and LEFT_SHIFT events, then `d`; a lone prefix repeat
**Expected:** `x` only; show-prompt then detach with nothing forwarded; in the escape after the lone repeat
**Refs:** crc-PtyAttach.md, seq-pty-attach.md#1.4.2
**Code:** cmd/ark/luhmann_detach_test.go
**Alarm:** 3
**Fire alarm:** stop skipping releases and modifier-only keys in the escape, so the prefix's own release cancels it; the in-escape case goes red
**Inject:** cmd/ark/luhmann_detach.go:detachScanner.scan
@alarm-hash: 251493df5eaeb20c
**Pulled:** 2026-11-23 — 2026-11-23 — rang: TestDetachReleaseRepeatModifier `actions [1 2 1 2] forwarded "\x1b[93;5:3u\x1b[57441ud"`

## Test: a doubled prefix forwards its bytes as received
**Purpose:** the prefix twice, in any mix of forms, forwards the second one's bytes and resolves the escape (R4006)
**Input:** `1d 1d`, kitty twice, WT then byte, byte then WT, each followed by `d`
**Expected:** the second prefix's bytes then `d`; show-prompt, resolved
**Refs:** crc-PtyAttach.md, seq-pty-attach.md#1.4.2
**Code:** cmd/ark/luhmann_detach_test.go
**Alarm:** 4
**Fire alarm:** forward 0x1D for a doubled prefix, as the byte-only code did; the CSI-u cases go red
**Inject:** cmd/ark/luhmann_detach.go:detachScanner.scan
@alarm-hash: 251493df5eaeb20c
**Pulled:** 2026-11-23 — 2026-11-23 — rang: TestDetachDoubledPrefix `forwarded "\x1dd" ... want "\x1b[93;5ud"` for the two CSI-u second prefixes

## Test: a cancelling key is discarded whole
**Purpose:** after the prefix, any other key, whether a byte, an arrow's `ESC [ A`, an SS3 key, a CSI-u event, a UTF-8 character or Alt+x, is discarded in full and resolves the escape (R4006, R3138)
**Input:** prefix, then each key, then `z`, in one chunk
**Expected:** only `z` forwarded; show-prompt, resolved
**Refs:** crc-PtyAttach.md, seq-pty-attach.md#1.4.2
**Code:** cmd/ark/luhmann_detach_test.go
**Alarm:** 5
**Fire alarm:** discard only the cancelling key's first byte and re-scan the rest, as the byte-only code did; `[A` and the rest leak and the test goes red
**Inject:** cmd/ark/luhmann_detach.go:detachScanner.scan
@alarm-hash: 251493df5eaeb20c
**Pulled:** 2026-11-23 — 2026-11-23 — rang: TestDetachCancelDiscardsWholeKey `prefix then "\x1b[A": forwarded "[Az"` and the SS3, CSI-u, UTF-8 cases

## Test: a sequence split across reads is held, then completed
**Purpose:** the kitty prefix split at every offset still detaches with only the earlier byte forwarded, and an unrelated sequence split the same way is held, then forwarded whole and unchanged (R4007)
**Input:** `a` + prefix split at each offset, then `d`; `ESC [ 1 ; 5 A` split at each offset
**Expected:** `a` and a detach; the first half held and nothing forwarded until the second half, then the whole sequence
**Refs:** crc-PtyAttach.md, seq-pty-attach.md#1.4.1
**Code:** cmd/ark/luhmann_detach_test.go
**Alarm:** 6
**Fire alarm:** never hold: treat the end of every read as final; the split prefix is forwarded as fragments and the test goes red
**Inject:** cmd/ark/luhmann_detach.go:detachScanner.scan
@alarm-hash: 251493df5eaeb20c
**Pulled:** 2026-11-23 — 2026-11-23 — rang: TestDetachSplitAcrossReads `split at 1: forwarded "a\x1b[93;5ud" actions []` at every offset

## Test: a bare Esc is held only until the flush
**Purpose:** a bare Esc is held, and the flush (the 50 ms hold expiring) forwards it; complete sequences and plain bytes pass at once; in the escape, a held Esc released by the flush cancels (R4007)
**Input:** feed `ESC`, flush; feed complete sequences with text; feed `h` and a UTF-8 lead byte; prefix + `ESC`, flush
**Expected:** Esc forwarded by the flush; the sequences and bytes forwarded immediately, nothing held; the escape resolved with nothing forwarded
**Refs:** crc-PtyAttach.md, seq-pty-attach.md#1.4.1
**Code:** cmd/ark/luhmann_detach_test.go
**Alarm:** 7
**Fire alarm:** make flush drop the held bytes instead of handling them; a bare Esc never reaches the child and the test goes red
**Inject:** cmd/ark/luhmann_detach.go:detachScanner.flush
@alarm-hash: 054d0e3423814e1f
**Pulled:** 2026-11-23 — 2026-11-23 — rang: TestDetachEscPassThrough `bare Esc after the hold: forwarded "" with []` and the in-escape cancel

## Test: the restore leaves the child's keyboard modes
**Purpose:** the exit sequence pops the kitty keyboard stack and resets modifyOtherKeys, beside the cursor restore (R4008, R3140)
**Input:** termSanitize
**Expected:** contains `CSI < 99 u`, `CSI > 4 m` and `CSI ? 25 h`
**Refs:** crc-PtyAttach.md, seq-pty-attach.md#1.6.1
**Code:** cmd/ark/luhmann_detach_test.go
**Alarm:** 8
**Fire alarm:** drop kittyKeyboardPopAll from termSanitize; the test goes red
**Inject:** cmd/ark/luhmann_attach.go:termSanitize
@alarm-hash: 8b83964cf194e13f
**Pulled:** 2026-11-23 — 2026-11-23 — rang: TestTermSanitizeKeyboardModes `termSanitize lacks "\x1b[<99u"`

## Test: the input loop releases a held Esc and detaches
**Purpose:** the real pipeInput loop (stdin a pipe, the host a net.Pipe) forwards a bare Esc once the hold expires with no further input, and detaches on Windows Terminal's prefix followed by `d` (R4007, R4005, R3123)
**Input:** write `ESC`; read the host's frames; then write `CSI 91;5u` and `d`
**Expected:** an input frame holding the Esc within 2 s; then exit with `[detached]` and no input frame
**Refs:** crc-PtyAttach.md, seq-pty-attach.md#1.4
**Code:** cmd/ark/luhmann_detach_test.go
**Alarm:** 9
**Fire alarm:** never arm the hold timer in pipeInput, so a held sequence waits for the next read; the bare Esc is never forwarded and the test goes red
**Inject:** cmd/ark/luhmann_attach.go:pipeInput
@alarm-hash: a019a8ab051c1787
**Pulled:** 2026-11-23 — 2026-11-23 — rang: TestPipeInputHoldAndDetach `bare Esc: never forwarded; the hold was not released` (2 s timeout)

# Test Design: ModeMenu
**Source:** crc-ArkSearchElement.md

The pure rules behind `<ark-search>`'s mode menu, run with `node --test` (`make -C ark-search test`). The element's wiring of them was checked once in a headless browser on 2026-11-12 (bundle injected into a blank page, fake API): every step below behaved the same through the DOM.

## Test: bloodhound is offered first, only with hunt and availability
**Purpose:** R3929 — the choice appears only when the host can hunt and says it may, and leads the list.
**Input:** `offeredModes` with hunt and availability, without availability, and without hunt.
**Expected:** bloodhound first then the literal modes and tag; the other two give the literal modes and tag only.
**Refs:** crc-ArkSearchElement.md
**Code:** ark-search/src/mode-menu.test.ts

## Test: only hunt="off" makes hunting unavailable
**Purpose:** R3930 — a host that never sets the attribute keeps the bloodhound, and ui-engine removes an attribute bound to false, so absence must mean available.
**Input:** no attribute, `on`, `true`, `off`.
**Expected:** available for all but `off`.
**Refs:** crc-ArkSearchElement.md
**Code:** ark-search/src/mode-menu.test.ts

## Test: the host cannot select a mode the menu does not offer
**Purpose:** R3932 — selecting bloodhound while it is unavailable, or a name that is no mode, changes nothing.
**Input:** `selectableMode` for bloodhound and a nonsense name against a menu without bloodhound, regex against it, and bloodhound against a menu with it.
**Expected:** null, null, regex, bloodhound.
**Refs:** crc-ArkSearchElement.md
**Code:** ark-search/src/mode-menu.test.ts

## Test: the bloodhound going away returns to the mode before it
**Purpose:** R3931 — the fallback is the mode the user had before bloodhound (Bill, 2026-11-12). Invisible when violated: the selection still lands on some valid mode, just not the user's.
**Input:** a plain change, a change into bloodhound from regex, a reselection of bloodhound; then the menu losing bloodhound while it is selected, and while fuzzy is.
**Expected:** only the change into bloodhound records regex; losing bloodhound selects regex; fuzzy stays fuzzy.
**Refs:** crc-ArkSearchElement.md
**Code:** ark-search/src/mode-menu.test.ts
**Alarm:** 1
**Fire alarm:** make `rememberBefore` return `next`'s predecessor unconditionally (always `current`), so reselecting bloodhound forgets regex; red is `before` reading `bloodhound` instead of `regex`.
**Inject:** ark-search/src/mode-menu.ts:rememberBefore
@alarm-hash: 844f31e586472942
**Pulled:** 2026-12-01 — re-pulled to fingerprint under minispec #145: with rememberBefore returning `current`, test 4 red, `expected: 'regex' actual: 'bloodhound'`; restored clean *Earlier —* 2026-11-12 — rang: test 4 failed with `before` reading `bloodhound` where `regex` was expected, at the reselection step.

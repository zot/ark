# Test Design: Appearance
**Source:** crc-InkArkEditor.md

The pure rule behind the ink-mde editor's appearance, run with `node --test` (`make -C markdown-editor test`).

## Test: light text means a dark theme
**Purpose:** R3933 — ark's dark themes show light text, and the editor must take ink's dark appearance there or its block backgrounds sit light under light text (O277).
**Input:** ark's measured dark-theme text `rgb(224, 224, 232)`, a near-white `rgba`, and the space-separated `rgb` form.
**Expected:** `dark` for each.
**Refs:** crc-InkArkEditor.md
**Code:** markdown-editor/src/appearance.test.ts
**Alarm:** 1
**Fire alarm:** swap the comparison so light text gives `light`, the O277 symptom; red is ark's measured color reading `light`.
**Inject:** markdown-editor/src/appearance.ts:appearanceForColor
@alarm-hash: 0897c82757f71c3e
**Pulled:** 2026-12-01 — re-pulled to fingerprint under minispec #145: with the comparison swapped, ark's light text reads `light`, `expected: 'dark' actual: 'light'`; restored clean *Earlier —* 2026-11-12 — rang: test 1 failed with ark's measured `rgb(224, 224, 232)` reading `light` (the O277 symptom); test 2 failed too.

## Test: dark text means a light theme
**Purpose:** R3933 — the light themes keep ink's light appearance.
**Input:** black and a dark grey.
**Expected:** `light` for each.
**Refs:** crc-InkArkEditor.md
**Code:** markdown-editor/src/appearance.test.ts

## Test: an unreadable color leaves ink its own choice
**Purpose:** R3933 — a color the rule cannot parse must not force either appearance.
**Input:** an empty string and a `color(display-p3 …)` value.
**Expected:** `auto` for both.
**Refs:** crc-InkArkEditor.md
**Code:** markdown-editor/src/appearance.test.ts

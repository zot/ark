# Test Design: Emptied source at startup
**Source:** crc-Server.md

A source with indexed files and none on disk stops `ark serve` until the user
disables it, removes it, or quits.

## Test: a source is emptied only when none of its indexed files exists
**Purpose:** emptiedSources reports a source all of whose indexed paths are gone, with its count, and not one with any path left, one with none indexed, or a path under no source (R3811)
**Input:** sources `/s/gone`, `/s/part`, `/s/blank`; paths: two under gone (both absent), two under part (one present), one under no source (absent); an injected exists
**Expected:** exactly `/s/gone` with 2
**Refs:** crc-DB.md, R3811
**Code:** emptied_source_test.go
**Alarm:** 1
**Fire alarm:** report a source as soon as one of its paths is missing (any, not all); red is `/s/part` reported
**Inject:** db.go:emptiedSources
@alarm-hash: 911694ff00dc8696
**Pulled:** 2026-11-04 — rang: /s/part reported beside /s/gone

## Test: the answer disables, removes, or stops startup
**Purpose:** resolveEmptied applies disable and remove to the config and saves ark.toml; quit, or no dialog, returns an error naming the source, its count, and the commands (R3812, R3813)
**Input:** a DB with a config of two sources and an ark.toml path; resolveEmptied with an ask answering disable, then remove, then quit; two sources with a quit at the first; then a nil ask
**Expected:** after disable the saved ark.toml loads with the source disabled; after remove it is gone; quit and nil each return an error naming the dir, the count, and `disable-source`; a quit at the first of two sources asks once and the error names both
**Refs:** crc-Server.md, R3812, R3813
**Code:** emptied_source_test.go
**Alarm:** 2
**Fire alarm:** skip SaveConfig after the edit; red is the reloaded ark.toml without the source disabled
**Inject:** server.go:resolveEmptied
@alarm-hash: 5b57695023c800a9
**Pulled:** 2026-11-04 — rang: ark.toml was never written, so the reload failed. Probe past the list, the loop going on after a quit: green until the two-source case was added, then red, "asked 2 times, want 1"
(Found past the list, 2026-11-04: letting the loop go on after a quit stayed green until the two-source case was added.)

## Test: the Linux dialog's command and answer
**Purpose:** zenity and kdialog are asked with labeled buttons, and their exit codes and output map to disable, remove and quit (R3814)
**Input:** emptiedDialogCommand for zenity and for kdialog; emptiedDialogChoice over each tool's answers (zenity: exit 0, exit 1 with "Remove" printed, exit 1 with nothing; kdialog: exit 0, 1, 2)
**Expected:** both commands carry the three labels; zenity 0 = disable, 1 + "Remove" = remove, 1 alone = quit; kdialog 0 = disable, 1 = remove, 2 = quit
**Refs:** crc-CLI.md, R3814
**Code:** cmd/ark/emptied_dialog_test.go
**Alarm:** 3
**Fire alarm:** map kdialog's exit 1 to quit; red is kdialog's No reading as quit
**Inject:** cmd/ark/emptied_dialog_linux.go:emptiedDialogChoice
@alarm-hash: 9707229fc1b88da2
**Pulled:** 2026-11-04 — rang: kdialog exit 1 read as quit, want remove

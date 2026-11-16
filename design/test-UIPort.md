# Test Design: UIPort
**Requirements:** R3947-3951, R3954, R3955
**Source:** crc-Server.md, crc-Config.md, crc-CLI.md

## Test: free port is kept
**Purpose:** chooseUIPort returns the wanted port when nothing holds it (R3949)
**Input:** a port found free by listening on 127.0.0.1:0 and closing; fallback true
**Expected:** `{port: want, taken: 0, refused: false}`
**Refs:** crc-Server.md
**Code:** ui_port_test.go

## Test: zero means random, unchecked
**Purpose:** port 0 is passed through without a check (R3947, R3949)
**Input:** want 0, fallback false
**Expected:** `{port: 0, taken: 0, refused: false}`
**Refs:** crc-Server.md
**Code:** ui_port_test.go

## Test: taken port falls back
**Purpose:** a held port with fallback on yields a random port and names the taken one (R3950)
**Input:** a listener held on 127.0.0.1:P; want P, fallback true
**Expected:** `{port: 0, taken: P, refused: false}`
**Refs:** crc-Server.md
**Code:** ui_port_test.go
**Alarm:** 1
**Fire alarm:** make chooseUIPort ignore the listen error and return `want`; red shows `port` = P where 0 was expected
**Inject:** ui_port.go:chooseUIPort
@alarm-hash: f05f0dd5e64df463
**Pulled:** 2026-11-16 — 2026-11-16 — rang: TestChooseUIPortTakenFallsBack got {port:P taken:0} for a held port

## Test: taken port refused without fallback
**Purpose:** a held port with fallback off refuses (R3951)
**Input:** a listener held on 127.0.0.1:P; want P, fallback false
**Expected:** `{port: 0, taken: P, refused: true}`
**Refs:** crc-Server.md
**Code:** ui_port_test.go
**Alarm:** 2
**Fire alarm:** drop the fallback check so a taken port always falls back; red shows `refused` false
**Inject:** ui_port.go:chooseUIPort
@alarm-hash: f05f0dd5e64df463
**Pulled:** 2026-11-16 — 2026-11-16 — rang: TestChooseUIPortTakenRefused got refused:false with fallback forced on

## Test: [ui] defaults
**Purpose:** an absent `[ui]` table means port 4214 with fallback; explicit 0 and false are kept (R3947, R3948)
**Input:** a zero UIConfig; a UIConfig decoded from `[ui]\nport = 0\nport_fallback = false`
**Expected:** 4214/true for the zero value; 0/false for the decoded one
**Refs:** crc-Config.md
**Code:** ui_port_test.go
**Alarm:** 3
**Fire alarm:** make EffectivePort return 4214 whenever the value is 0 (the non-pointer mistake); red shows explicit `port = 0` read as 4214
**Inject:** config.go:UIConfig.EffectivePort
@alarm-hash: 152b5ef82446f40c
**Pulled:** 2026-11-16 — 2026-11-16 — rang: TestUIConfigDefaults read explicit port = 0 as 4214

## Test: status line
**Purpose:** the `ui:` line names a taken port on fallback and refusal (R3954, R3955, R442)
**Input:** StatusInfo running on 38211 with and without uiPortTaken 4214; not running with uiPortTaken 4214; not running with none
**Expected:** `ui: running (port 38211)`, `ui: running (port 38211; port 4214 was taken)`, `ui: not running (port 4214 was taken and [ui] port_fallback is false)`, `ui: not available`
**Refs:** crc-CLI.md
**Code:** cmd/ark/ui_status_line_test.go
**Alarm:** 4
**Fire alarm:** let uiStatusLine ignore UIPortTaken when not running; red shows `ui: not available` for the refusal case
**Inject:** cmd/ark/main.go:uiStatusLine
@alarm-hash: e68f15ced65faecf
**Pulled:** 2026-11-16 — 2026-11-16 — rang: TestUIStatusLine printed ui: not available for the refusal case

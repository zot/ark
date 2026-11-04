# Test Design: Disabled sources
**Source:** crc-Config.md

A disabled source keeps its ark.toml entry and nothing else: it is out of the
active source list from load to save, and its indexed files are swept.

## Test: a disabled source is out of the active list and survives a save
**Purpose:** load moves a `disabled = true` entry out of Sources, and SaveConfig writes it back with its patterns (R3807)
**Input:** an ark.toml with two sources, one `disabled = true` with an `include.add` pattern; LoadConfig; SaveConfig to a new path; LoadConfig that
**Expected:** Sources holds only the enabled source after each load; the disabled one is in DisabledSources both times, still disabled, its pattern intact
**Refs:** crc-Config.md, R3807
**Code:** disabled_sources_test.go
**Alarm:** 1
**Fire alarm:** write only Sources in SaveConfig; red is the disabled entry missing after the round trip
**Inject:** config.go:Config.SaveConfig
@alarm-hash: 6a273f8d71ec1261
**Pulled:** 2026-11-04 — rang: after a save the disabled entry was gone (disabled sources [])

## Test: the I-record snapshot keeps a disabled source
**Purpose:** WriteConfig records disabled sources too, so `ark config recover` brings them back (R3807)
**Input:** a config with one active and one disabled source; Store.WriteConfig; Store.ReadConfig
**Expected:** the read config's sources include the disabled one, still disabled
**Refs:** crc-Store.md, R3807
**Code:** disabled_sources_test.go
**Alarm:** 2
**Fire alarm:** write cfg.Sources instead of allSources() in WriteConfig; red is the disabled source absent from the read config
**Inject:** store.go:Store.WriteConfig
@alarm-hash: 48c98e4e651242e8
**Pulled:** 2026-11-04 — rang: the config read back from I records had no disabled source

## Test: disable and enable move a source, and refuse what they must
**Purpose:** DisableSource and EnableSource move the entry and flip the flag; glob, glob-managed and unknown dirs are refused; AddSource refuses a disabled dir; RemoveSource removes a disabled one; findSource names it disabled (R3808, R3809)
**Input:** a config with a plain source, a glob source and a glob-managed source; the operations in turn
**Expected:** as in the purpose, each refusal an error and each move reflected in both lists
**Refs:** crc-Config.md, R3808, R3809
**Code:** disabled_sources_test.go
**Alarm:** 3
**Fire alarm:** let AddSource accept a disabled dir (check Sources only); red is a second entry for the same dir
**Inject:** config.go:Config.AddSource
@alarm-hash: 10e435ced9ac8cc1
**Pulled:** 2026-11-04 — rang: AddSource accepted a disabled dir (and findSource then found the duplicate as editable)

## Test: the sweep drops a disabled source's files
**Purpose:** once disabled, a source's indexed files are unclaimed and the sweep removes them, in batches (R3806, R3807)
**Input:** two sources' files indexed; DisableSource on one; Sweep
**Expected:** the disabled source's files are no longer indexed and are in the result; the other source's file remains
**Refs:** crc-DB.md, R3806, R3807
**Code:** disabled_sources_test.go
**Alarm:** 4
**Fire alarm:** skip the removal in sweepWith (collect the paths, remove nothing); red is the disabled source's file still indexed
**Inject:** db.go:sweepWith

## Test: disabling every source is not a lost config
**Purpose:** the config diff counts disabled sources as configured, so a config whose only source is disabled starts, rather than tripping the all-sources-gone guard (R3815). Found 2026-11-04 by the emptied-source rig: after `disable-source`, `ark serve` refused with `sources_catastrophe`
**Input:** I records written from a config with one active source; the live config has that source disabled; DiffConfig
**Expected:** no `sources_catastrophe` change
**Refs:** crc-DB.md, R3815
**Code:** disabled_sources_test.go
**Alarm:** 6
**Fire alarm:** count only active sources in the catastrophe check; red is `sources_catastrophe` reported
**Inject:** db.go:DB.DiffConfig
@alarm-hash: 8b34abb2236457ce
**Pulled:** 2026-11-04 — rang: sources_catastrophe reported for a config whose only source is disabled

## Test: ark sources marks a disabled source
**Purpose:** a disabled source is listed with the others, marked `disabled` (R3810)
**Input:** formatSourceList with an active source and one with Disabled set
**Expected:** the disabled one's bullet carries `disabled`; the active one's does not
**Refs:** crc-CLI.md, R3810
**Code:** cmd/ark/config_feedback_test.go
**Alarm:** 5
**Fire alarm:** drop the disabled mark from formatSourceList; red is the bullet without it
**Inject:** cmd/ark/config_cli.go:formatSourceList
@alarm-hash: e80daa043d0fe6f4
**Pulled:** 2026-11-04 — rang: the bullet came out without "disabled" *Earlier —* 2026-11-04 — rang: the disabled source's file was still indexed after the sweep. Probe past the list, DisableSource leaving the entry in Sources: red, file kept and absent from the result, so the move out of Sources is what drops it

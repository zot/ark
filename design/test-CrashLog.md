# Test Design: CrashLog
**Source:** crc-Server.md
**Requirements:** R3860

## Test: a crashing server leaves its trace in ark.log
**Purpose:** a runtime crash reaches ark.log, not only stderr (R3860)
**Input:** the test binary re-runs itself as a child with an env var set; the child calls setupLogging on a temp dir, then dies of an unrecovered panic carrying a marker string
**Expected:** the child exits nonzero, and `logs/ark.log` in the temp dir contains the marker and a goroutine trace
**Refs:** crc-Server.md
**Code:** crash_log_test.go
**Alarm:** 1
**Fire alarm:** drop the `debug.SetCrashOutput` call from setupLogging; the child still crashes but ark.log holds no marker, so the test fails naming the log's contents
**Inject:** server.go:setupLogging
@alarm-hash: 0f5a9d0c42e7e2b5
**Pulled:** 2026-11-10 — rang: with the SetCrashOutput call neutralized the child still crashed with the marker on stderr, and the test failed at the ark.log assertion with an empty log

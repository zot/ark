# Test Design: ArkOp
**Source:** crc-ArkOp.md

Covers `serveInProcess` and the `arkOp` host operation's argument reading,
against a small test mux: no DB, no UI runtime. The registration through
flib's `OnSessionSetup` (R3992) needs a running UI runtime and is checked
live; flib tests the hook itself. So is the start-up order it depends on
(`Serve` assigns `uiMux` before starting the UI engine): no unit test here
reaches `Serve`, and the first live check, 2026-11-20, found `ui.arkOp`
missing because that order was wrong while all four tests passed.

## Test: a 2xx JSON reply becomes plain values
**Purpose:** R3994. The result must reach Lua as maps, slices and scalars;
ui-engine's `GoToLua` turns anything else into a string.
**Input:** a mux route answering `{"sources":[{"dir":"/a"}],"n":2,"ok":true}`;
`serveInProcess` on it.
**Expected:** a `map[string]any` whose `sources` is a `[]any` of maps, `n` is
`float64(2)` and `ok` is `true`.
**Refs:** crc-ArkOp.md
**Code:** arkop_test.go
**Alarm:** 1
**Fire alarm:** return the raw reply text (`string(rec.body)`) instead of the
decoded value. The test fails: the result is a string, not a map.
**Inject:** arkop.go:serveInProcess
@alarm-hash: dd63879aec56caa0
**Pulled:** 2026-11-20 — 2026-11-20 — rang: `result is string, want map[string]any`; the echo test failed too, its body arriving as a JSON string.

## Test: an empty 2xx reply is nil
**Purpose:** R3994. The config-edit routes answer 200 with no body.
**Input:** a route that only calls `WriteHeader(200)`.
**Expected:** result nil, error nil.
**Refs:** crc-ArkOp.md
**Code:** arkop_test.go

## Test: a non-2xx reply is the error, with method, path, status and text
**Purpose:** R3995. A route's `http.Error` must reach Lua as the error, not as
a result.
**Input:** a route answering `http.Error(w, "file is outside every configured source", 400)`.
**Expected:** nil result; the error contains `POST`, the path, `400` and the
reply's text.
**Refs:** crc-ArkOp.md
**Code:** arkop_test.go
**Alarm:** 2
**Fire alarm:** drop the status check, so every reply goes to JSON decoding.
The test fails: no error comes back for the 400, or the decoder's error
replaces the route's text.
**Inject:** arkop.go:serveInProcess
@alarm-hash: dd63879aec56caa0
**Pulled:** 2026-11-20 — 2026-11-20 — rang: the error became "reply is not JSON: invalid character ..." and lacked "400" and the route text.

## Test: arkOp reads method, path and body on the executor
**Purpose:** R3993. The body table travels as the route's JSON body, and
non-string `method` or `path` fails the call before any work runs.
**Input:** an `arkOp` built over a test mux whose route echoes its decoded
body; call it with Lua values `"POST"`, `"/echo"`, a table `{dir = "/x"}`, and
run the work it returns. Then call it with a number for `method`.
**Expected:** the echoed result has `dir` `"/x"`; the second call returns an
error and no work.
**Refs:** crc-ArkOp.md
**Code:** arkop_test.go
**Alarm:** 3
**Fire alarm:** stop forwarding the body (serve with a nil body). The route
then decodes nothing and the echo lacks `dir`.
**Inject:** arkop.go:Server.arkOp
@alarm-hash: ad9c3a2d1fbb7a0e
**Pulled:** 2026-11-20 — 2026-11-20 — rang: "echoed body = null, want dir /x". The injection needs `_ = body` beside the nil body, or Go refuses the unused variable and the test never runs.

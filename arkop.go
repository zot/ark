package ark

// CRC: crc-ArkOp.md | R3992-R3996

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	lua "github.com/yuin/gopher-lua"
	"github.com/zot/ui-engine/cli"
)

// arkOpName is the `ui` field the app calls: ui.arkOp(target, field, method,
// path, body [, cb]).
const arkOpName = "arkOp"

// arkOpNoDeadline: a route runs to completion, as it does for a CLI call.
// CRC: crc-ArkOp.md | R3996
const arkOpNoDeadline = 0

// errArkOpArgs is the call error for a method or path that is not a string.
var errArkOpArgs = errors.New("arkOp: method and path must be strings")

// registerArkOp gives every session of the current UI runtime the arkOp host
// operation. registerLuaFunctions calls it, which happens once per runtime
// (startup, and after a reload builds a new one), so each runtime holds one
// hook. It must run off the session executor, as registerLuaFunctions does.
// CRC: crc-ArkOp.md | R3992, R3996
func (srv *Server) registerArkOp() {
	if srv.uiRuntime == nil {
		return
	}
	if srv.uiMux == nil {
		// Serve creates the mux before the UI engine starts; reaching here
		// means that order broke, and the app would lose every server call.
		log.Printf("ui: %s not defined: the server's route table does not exist yet", arkOpName)
		return
	}
	err := srv.uiRuntime.OnSessionSetup(func(rig cli.LuaRig) error {
		rig.DefineHostOp(arkOpName, arkOpNoDeadline, srv.arkOp)
		return nil
	})
	if err != nil {
		log.Printf("ui: %s: %v", arkOpName, err)
	}
}

// arkOp is the host operation. It runs on the executor, so it reads the Lua
// arguments here into plain Go values, and returns the work that serves the
// request off the executor.
// CRC: crc-ArkOp.md | R3993
func (srv *Server) arkOp(args []lua.LValue) (func(context.Context) (any, error), error) {
	if len(args) < 2 {
		return nil, errArkOpArgs
	}
	method, ok := args[0].(lua.LString)
	if !ok {
		return nil, errArkOpArgs
	}
	path, ok := args[1].(lua.LString)
	if !ok {
		return nil, errArkOpArgs
	}
	var body []byte
	if len(args) > 2 && args[2] != lua.LNil {
		b, err := json.Marshal(cli.LuaToGo(args[2]))
		if err != nil {
			return nil, fmt.Errorf("%s: body: %w", arkOpName, err)
		}
		body = b
	}
	m, p, h := string(method), string(path), srv.uiMux
	return func(ctx context.Context) (any, error) {
		return serveInProcess(ctx, h, m, p, body)
	}, nil
}

// serveInProcess serves one request through h with no socket, and maps the
// reply: a 2xx JSON body decoded into plain values (ui-engine's GoToLua turns a
// Go struct into its %v string), nil for an empty one, and any other status an
// error naming the method, path and status with the reply's text.
// CRC: crc-ArkOp.md | R3993, R3994, R3995
func serveInProcess(ctx context.Context, h http.Handler, method, path string, body []byte) (any, error) {
	req, err := http.NewRequestWithContext(ctx, method, path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := &inProcessRecorder{status: http.StatusOK}
	h.ServeHTTP(rec, req)
	if rec.status < http.StatusOK || rec.status >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("%s %s: %d %s", method, path, rec.status, strings.TrimSpace(string(rec.body)))
	}
	if len(bytes.TrimSpace(rec.body)) == 0 {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal(rec.body, &v); err != nil {
		return nil, fmt.Errorf("%s %s: reply is not JSON: %w", method, path, err)
	}
	return v, nil
}

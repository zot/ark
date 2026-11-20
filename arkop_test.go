package ark

// CRC: crc-ArkOp.md | Test: test-ArkOp.md | R3993-R3995

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

const outsideSourceText = "file is outside every configured source"

// arkOpTestMux has one route per test case.
func arkOpTestMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /shape", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"sources":[{"dir":"/a"}],"n":2,"ok":true}`)
	})
	mux.HandleFunc("POST /empty", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /bad", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, outsideSourceText, http.StatusBadRequest)
	})
	mux.HandleFunc("POST /echo", func(w http.ResponseWriter, r *http.Request) {
		io.Copy(w, r.Body)
	})
	return mux
}

// test-ArkOp.md#1 (R3994): the result is plain values, never a string.
func TestServeInProcessDecodesJSON(t *testing.T) {
	v, err := serveInProcess(context.Background(), arkOpTestMux(), http.MethodGet, "/shape", nil)
	if err != nil {
		t.Fatal(err)
	}
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("result is %T, want map[string]any: %v", v, v)
	}
	sources, ok := m["sources"].([]any)
	if !ok || len(sources) != 1 {
		t.Fatalf("sources = %#v, want a one-element []any", m["sources"])
	}
	if _, ok := sources[0].(map[string]any); !ok {
		t.Errorf("sources[0] is %T, want map[string]any", sources[0])
	}
	if m["n"] != float64(2) || m["ok"] != true {
		t.Errorf("n = %#v, ok = %#v; want 2 and true", m["n"], m["ok"])
	}
}

// test-ArkOp.md#2 (R3994): the config-edit routes answer 200 with no body.
func TestServeInProcessEmptyReplyIsNil(t *testing.T) {
	v, err := serveInProcess(context.Background(), arkOpTestMux(), http.MethodPost, "/empty", nil)
	if err != nil || v != nil {
		t.Fatalf("got (%v, %v), want (nil, nil)", v, err)
	}
}

// test-ArkOp.md#3 (R3995): a non-2xx reply is the error, with its text.
func TestServeInProcessErrorStatus(t *testing.T) {
	v, err := serveInProcess(context.Background(), arkOpTestMux(), http.MethodPost, "/bad", nil)
	if err == nil {
		t.Fatalf("no error for a 400; result %v", v)
	}
	if v != nil {
		t.Errorf("result %v alongside the error, want nil", v)
	}
	for _, want := range []string{"POST", "/bad", "400", outsideSourceText} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

// test-ArkOp.md#4 (R3993): the body table is the route's JSON body, and a
// method or path that is not a string fails the call with no work.
func TestArkOpReadsArguments(t *testing.T) {
	srv := &Server{uiMux: arkOpTestMux()}
	L := lua.NewState()
	defer L.Close()
	body := L.NewTable()
	L.SetField(body, "dir", lua.LString("/x"))

	work, err := srv.arkOp([]lua.LValue{lua.LString(http.MethodPost), lua.LString("/echo"), body})
	if err != nil {
		t.Fatal(err)
	}
	v, err := work(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(v)
	if m, _ := v.(map[string]any); m["dir"] != "/x" {
		t.Errorf("echoed body = %s, want dir /x", got)
	}

	work, err = srv.arkOp([]lua.LValue{lua.LNumber(1), lua.LString("/echo")})
	if err == nil || work != nil {
		t.Errorf("a number for method: got work %v, err %v; want no work and an error", work != nil, err)
	}
}

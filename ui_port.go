package ark

import (
	"log"
	"net"
	"strconv"
)

// uiHost is the address the UI's HTTP server listens on.
const uiHost = "127.0.0.1"

// uiPortChoice is what the port check decided for one UI start or reload.
type uiPortChoice struct {
	port    int  // the port to pass to flib.Config.Port; 0 means random
	taken   int  // the wanted port when it was taken, else 0
	refused bool // taken with fallback off: the UI must not start
}

// chooseUIPort checks that want is free by listening on it and closing the
// listener at once. ui-engine opens its backend socket before its TCP bind,
// so a failed Start cannot simply be retried on another port; checking first
// keeps the fallback in ark. Another program can take the port between this
// check and ui-engine's bind; that is an ordinary start failure (R3949).
// CRC: crc-Server.md | Seq: seq-server-startup.md | R3949, R3950, R3951
func chooseUIPort(want int, fallback bool) uiPortChoice {
	if want == 0 {
		return uiPortChoice{}
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(uiHost, strconv.Itoa(want)))
	if err == nil {
		ln.Close()
		return uiPortChoice{port: want}
	}
	if fallback {
		log.Printf("ui: port %d is taken (%v); using a random port ([ui] port_fallback)", want, err)
		return uiPortChoice{taken: want}
	}
	log.Printf("ui: port %d is taken (%v) and [ui] port_fallback is false; the UI will not start", want, err)
	return uiPortChoice{taken: want, refused: true}
}

// uiPortConfig reads the [ui] table on the DB actor, where the config lives.
// CRC: crc-Server.md | R3947, R3948
func (srv *Server) uiPortConfig() UIConfig {
	ui, _ := Sync(srv.db, func(db *DB) (UIConfig, error) { return db.Config().UI, nil })
	return ui
}

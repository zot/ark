package main

// CRC: crc-CLI.md | Test: test-UIPort.md | R442, R3954, R3955

import (
	"testing"

	"github.com/zot/ark"
)

func TestUIStatusLine(t *testing.T) {
	cases := []struct {
		status ark.StatusInfo
		want   string
	}{
		{ark.StatusInfo{UIRunning: true, UIPort: 38211}, "ui: running (port 38211)"},
		{ark.StatusInfo{UIRunning: true, UIPort: 38211, UIPortTaken: 4214}, "ui: running (port 38211; port 4214 was taken)"},
		{ark.StatusInfo{UIPortTaken: 4214}, "ui: not running (port 4214 was taken and [ui] port_fallback is false)"},
		{ark.StatusInfo{}, "ui: not available"},
	}
	for _, c := range cases {
		if got := uiStatusLine(c.status); got != c.want {
			t.Errorf("uiStatusLine(%+v) = %q, want %q", c.status, got, c.want)
		}
	}
}

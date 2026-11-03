package ark

// CRC: crc-Opener.md | Test: test-Opener.md | R3781

import (
	"slices"
	"testing"
)

func TestOpenerCommand(t *testing.T) {
	const target = "http://127.0.0.1:1234/?a=1&b=2"
	cases := []struct {
		goos string
		name string
		args []string
	}{
		{"darwin", "open", []string{target}},
		{"windows", "rundll32", []string{"url.dll,FileProtocolHandler", target}},
		{"linux", "xdg-open", []string{target}},
		{"freebsd", "xdg-open", []string{target}},
	}
	for _, c := range cases {
		name, args := openerCommand(c.goos, target)
		if name != c.name || !slices.Equal(args, c.args) {
			t.Errorf("%s: got %s %q, want %s %q", c.goos, name, args, c.name, c.args)
		}
	}
}

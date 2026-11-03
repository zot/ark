package ark

// CRC: crc-DB.md | Test: test-IndexDurability.md | R3784, R3785

import (
	"errors"
	"strings"
	"testing"

	"github.com/zot/microfts2"
)

// TestOpenIndexErrorSaysWhatToDo: microfts2's refusal of an index in another
// format becomes a message naming the index, both formats and the remedy, and
// the refusal stays reachable with errors.As. Other errors pass through.
func TestOpenIndexErrorSaysWhatToDo(t *testing.T) {
	const path = `C:\Users\zot\.ark\index.db`
	refusal := func(stored string) error {
		return &microfts2.FormatVersionError{DBName: "fts", Stored: stored, Want: "3"}
	}
	cases := []struct {
		name, stored  string
		want, notWant []string
	}{
		{"older", "2", []string{path, "older ark", "index format 2", "format 3", "ark rebuild", "files are untouched"}, []string{"ark update", "ark stop"}},
		{"newer", "4", []string{path, "newer ark", "index format 4", "format 3", "ark update"}, []string{"ark rebuild"}},
		{"not a number", "x", []string{path, "ark rebuild"}, []string{"ark update"}},
	}
	for _, c := range cases {
		err := openIndexError(path, refusal(c.stored))
		msg := err.Error()
		for _, w := range c.want {
			if !strings.Contains(msg, w) {
				t.Errorf("%s: message lacks %q:\n%s", c.name, w, msg)
			}
		}
		for _, w := range c.notWant {
			if strings.Contains(msg, w) {
				t.Errorf("%s: message should not say %q:\n%s", c.name, w, msg)
			}
		}
		var fe *microfts2.FormatVersionError
		if !errors.As(err, &fe) || fe.Stored != c.stored {
			t.Errorf("%s: the microfts2 refusal is not reachable with errors.As", c.name)
		}
	}
	other := openIndexError(path, errors.New("timeout"))
	if got := other.Error(); got != "open microfts2: timeout" {
		t.Errorf("another open failure = %q, want it wrapped as before", got)
	}
}

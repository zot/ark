package main

import (
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zot/ark"
)

// CRC: crc-PtyAttach.md | Test: test-PtyAttach.md | R4005, R4006, R4007, R4008

const (
	csiCtrlBracket   = "\x1b[93;5u" // Ctrl-] per the kitty protocol
	csiCtrlBracketWT = "\x1b[91;5u" // Ctrl-] as Windows Terminal sent it (measured 2026-11-23)
)

// scanAll feeds each chunk in turn, flushing a held sequence only when flush
// is set after the last chunk, and returns everything forwarded plus the
// actions in order.
func scanAll(chunks []string, flush bool) (string, []detachAction, *detachScanner) {
	var s detachScanner
	var out []byte
	var acts []detachAction
	for _, c := range chunks {
		o, a := s.feed([]byte(c))
		out = append(out, o...)
		acts = append(acts, a...)
		if slices.Contains(a, detachNow) {
			return string(out), acts, &s
		}
	}
	if flush {
		o, a := s.flush()
		out = append(out, o...)
		acts = append(acts, a...)
	}
	return string(out), acts, &s
}

// Test: test-PtyAttach.md | R4005, R4006 -- the prefix in every form detaches
func TestDetachPrefixForms(t *testing.T) {
	cases := []struct {
		name   string
		chunks []string
	}{
		{"byte prefix, byte d", []string{"ab\x1dd"}},
		{"byte prefix, D", []string{"\x1dD"}},
		{"kitty 93", []string{"ab" + csiCtrlBracket + "d"}},
		{"windows terminal 91", []string{csiCtrlBracketWT, "d"}},
		{"with alternates and caps lock", []string{"\x1b[93:125;69u", "d"}},
		{"explicit press event", []string{"\x1b[93;5:1u", "d"}},
		{"d as a CSI-u key event", []string{csiCtrlBracket + "\x1b[100u"}},
		{"shifted d as a CSI-u key event", []string{csiCtrlBracket + "\x1b[100:68;2u"}},
	}
	for _, c := range cases {
		out, acts, _ := scanAll(c.chunks, false)
		want := []detachAction{detachShowPrompt, detachNow}
		if !slices.Equal(acts, want) {
			t.Errorf("%s: actions %v, want %v", c.name, acts, want)
		}
		if strings.Contains(out, "d") || strings.Contains(out, "\x1b") || strings.Contains(out, "\x1d") {
			t.Errorf("%s: forwarded %q, want only the bytes before the prefix", c.name, out)
		}
	}
}

// Test: test-PtyAttach.md | R4005 -- other modifiers and other keys are not the prefix
func TestDetachPrefixNotOtherKeys(t *testing.T) {
	for _, in := range []string{
		"\x1b[93;7u",          // ctrl+alt+]
		"\x1b[93;13u",         // ctrl+super+]
		"\x1b[93;1u",          // ] with no ctrl
		"\x1b[97;5u",          // ctrl+a
		"\x1b[92;5u",          // ctrl+\
		"\x1b[?93;5u",         // a private-marker reply, not a key
		"\x1b[1;5A",           // ctrl+up
		"\x1b[200~x\x1b[201~", // bracketed paste
	} {
		out, acts, s := scanAll([]string{in}, false)
		if out != in || len(acts) != 0 || s.inEscape {
			t.Errorf("%q: forwarded %q with %v (inEscape %t), want it unchanged and no escape", in, out, acts, s.inEscape)
		}
	}
}

// Test: test-PtyAttach.md | R4005, R4006 -- release, repeat and modifier keys
func TestDetachReleaseRepeatModifier(t *testing.T) {
	// A release of the prefix outside the escape is dropped, not forwarded.
	if out, acts, _ := scanAll([]string{"x\x1b[93;5:3u"}, false); out != "x" || len(acts) != 0 {
		t.Errorf("lone prefix release: forwarded %q with %v, want \"x\" and nothing", out, acts)
	}
	// In the escape: the prefix's release, its repeat (key held) and a
	// modifier pressed alone do not resolve it; d then detaches.
	chunks := []string{csiCtrlBracket, "\x1b[93;5:3u", "\x1b[93;5:2u", "\x1b[57442;5u", "\x1b[57441u", "d"}
	out, acts, _ := scanAll(chunks, false)
	if want := []detachAction{detachShowPrompt, detachNow}; !slices.Equal(acts, want) || out != "" {
		t.Errorf("release/repeat/modifier in the escape: actions %v forwarded %q, want %v and nothing", acts, out, want)
	}
	// A repeat outside the escape enters it, as a press does.
	if _, acts, s := scanAll([]string{"\x1b[93;5:2u"}, false); !s.inEscape || !slices.Equal(acts, []detachAction{detachShowPrompt}) {
		t.Errorf("prefix repeat outside the escape: actions %v inEscape %t", acts, s.inEscape)
	}
}

// Test: test-PtyAttach.md | R4006 -- a doubled prefix forwards its bytes as received
func TestDetachDoubledPrefix(t *testing.T) {
	cases := []struct{ in, want string }{
		{"\x1d\x1d", "\x1d"},
		{csiCtrlBracket + csiCtrlBracket, csiCtrlBracket},
		{csiCtrlBracketWT + "\x1d", "\x1d"},
		{"\x1d" + csiCtrlBracketWT, csiCtrlBracketWT},
	}
	for _, c := range cases {
		out, acts, s := scanAll([]string{c.in, "d"}, false)
		if want := []detachAction{detachShowPrompt, detachResolved}; !slices.Equal(acts, want) || out != c.want+"d" || s.inEscape {
			t.Errorf("%q then d: forwarded %q actions %v, want %q and %v", c.in, out, acts, c.want+"d", want)
		}
	}
}

// Test: test-PtyAttach.md | R4006, R3138 -- a cancelling key is discarded whole
func TestDetachCancelDiscardsWholeKey(t *testing.T) {
	for _, key := range []string{"x", "\x1b[A", "\x1bOP", "\x1b[97;5u", "é", "\x1bx"} {
		out, acts, s := scanAll([]string{"\x1d" + key + "z"}, false)
		if want := []detachAction{detachShowPrompt, detachResolved}; out != "z" || !slices.Equal(acts, want) || s.inEscape {
			t.Errorf("prefix then %q: forwarded %q actions %v, want \"z\" and %v", key, out, acts, want)
		}
	}
}

// Test: test-PtyAttach.md | R4007 -- a sequence split across reads is held, then completed
func TestDetachSplitAcrossReads(t *testing.T) {
	for split := 1; split < len(csiCtrlBracket); split++ {
		out, acts, _ := scanAll([]string{"a" + csiCtrlBracket[:split], csiCtrlBracket[split:], "d"}, false)
		if want := []detachAction{detachShowPrompt, detachNow}; out != "a" || !slices.Equal(acts, want) {
			t.Errorf("split at %d: forwarded %q actions %v, want \"a\" and %v", split, out, acts, want)
		}
	}
	// An unrelated sequence split the same way comes out whole and unchanged.
	const up = "\x1b[1;5A"
	for split := 1; split < len(up); split++ {
		var s detachScanner
		o1, _ := s.feed([]byte(up[:split]))
		if len(o1) != 0 || !s.holding() {
			t.Errorf("split %d: first half forwarded %q holding %t, want it held", split, o1, s.holding())
		}
		o2, _ := s.feed([]byte(up[split:]))
		if string(o1)+string(o2) != up || s.holding() {
			t.Errorf("split %d: forwarded %q, want %q", split, string(o1)+string(o2), up)
		}
	}
}

// Test: test-PtyAttach.md | R4007 -- a bare Esc is held only until the flush; whole sequences pass at once
func TestDetachEscPassThrough(t *testing.T) {
	var s detachScanner
	if out, _ := s.feed([]byte("\x1b")); len(out) != 0 || !s.holding() {
		t.Fatalf("bare Esc: forwarded %q holding %t, want held", out, s.holding())
	}
	if out, acts := s.flush(); string(out) != "\x1b" || len(acts) != 0 || s.holding() {
		t.Errorf("bare Esc after the hold: forwarded %q with %v, want the Esc", out, acts)
	}
	if out, _ := s.feed([]byte("\x1b[Ax\x1b[1;5D")); string(out) != "\x1b[Ax\x1b[1;5D" || s.holding() {
		t.Errorf("complete sequences: forwarded %q holding %t, want all at once", out, s.holding())
	}
	// Plain bytes are never held, even a UTF-8 lead byte outside the escape.
	if out, _ := s.feed([]byte{'h', 0xc3}); string(out) != "h\xc3" || s.holding() {
		t.Errorf("plain bytes: forwarded %q holding %t", out, s.holding())
	}
	// In the escape a bare Esc that the hold releases is a cancelling key.
	var e detachScanner
	e.feed([]byte("\x1d\x1b"))
	if out, acts := e.flush(); len(out) != 0 || !slices.Equal(acts, []detachAction{detachResolved}) || e.inEscape {
		t.Errorf("prefix then a held Esc: forwarded %q actions %v, want a cancel", out, acts)
	}
}

// Test: test-PtyAttach.md | R4008 -- the restore leaves the child's keyboard modes
func TestTermSanitizeKeyboardModes(t *testing.T) {
	for _, want := range []string{"\x1b[<99u", "\x1b[>4m", "\x1b[?25h"} {
		if !strings.Contains(termSanitize, want) {
			t.Errorf("termSanitize lacks %q", want)
		}
	}
}

// Test: test-PtyAttach.md | R4007, R4005 -- pipeInput releases a held Esc and detaches on Windows Terminal's prefix
// Drives the real loop: stdin is a pipe, the host side a net.Pipe read frame by
// frame. A hold timer that never fires would leave the bare Esc unsent.
func TestPipeInputHoldAndDetach(t *testing.T) {
	const frameInput, frameRepaint = 'd', 'p' // ark's client→host frame kinds
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	prev := os.Stdin
	os.Stdin = r
	client, host := net.Pipe()
	t.Cleanup(func() { os.Stdin = prev; w.Close(); r.Close(); host.Close(); client.Close() })

	inputs := make(chan string, 8)
	go func() {
		for {
			kind, data, _, err := ark.ReadPtyFrame(host)
			if err != nil {
				return
			}
			if kind == frameInput {
				inputs <- string(data)
			} else if kind == frameRepaint {
				inputs <- "<repaint>"
			}
		}
	}()
	exited := make(chan string, 1)
	go pipeInput(client, func(msg string) { exited <- msg })

	w.Write([]byte("\x1b"))
	select {
	case got := <-inputs:
		if got != "\x1b" {
			t.Fatalf("bare Esc: host got %q, want the Esc", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("bare Esc: never forwarded; the hold was not released")
	}
	w.Write([]byte(csiCtrlBracketWT))
	w.Write([]byte("d"))
	select {
	case msg := <-exited:
		if msg != "[detached]" {
			t.Errorf("exit message %q, want [detached]", msg)
		}
	case got := <-inputs:
		t.Fatalf("Windows Terminal prefix then d: host got %q instead of a detach", got)
	case <-time.After(2 * time.Second):
		t.Fatal("Windows Terminal prefix then d: no detach")
	}
}

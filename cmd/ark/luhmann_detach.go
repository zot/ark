package main

// The attach client's detach scanner: a pure state machine over stdin chunks
// that finds the detach escape (Ctrl-] then d) whether the terminal sends
// Ctrl-] as the byte 0x1D or, under the kitty keyboard protocol Claude Code
// turns on, as a CSI-u key event. See specs/managed-pty.md ("The detach escape
// under the kitty keyboard protocol") and crc-PtyAttach.md.
//
// CRC: crc-PtyAttach.md | Seq: seq-pty-attach.md#1.4.1, seq-pty-attach.md#1.4.2 | R4005, R4006, R4007

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	escByte = 0x1b

	// detachHoldDelay bounds how long an escape sequence left unfinished at
	// the end of a read waits for the rest before it is handled as complete
	// (R4007), so a bare Esc still reaches the child promptly.
	detachHoldDelay = 50 * time.Millisecond

	// maxHeldSeq caps an unfinished CSI: a longer run is handled as complete.
	maxHeldSeq = 64

	// CSI-u key codes the detach escape cares about.
	kittyKeyBracketRight = 93 // ']' — what the kitty protocol sends for Ctrl-]
	kittyKeyBracketLeft  = 91 // '[' — what Windows Terminal sends for Ctrl-] (measured 2026-11-23)
	kittyKeyD            = 100
	kittyKeyShiftD       = 68
	kittyModKeyFirst     = 57441 // LEFT_SHIFT … ISO_LEVEL5_SHIFT: modifier keys pressed alone
	kittyModKeyLast      = 57454

	// Kitty modifier bits (the field carries 1 + bits) and event types.
	kittyModCtrl   = 4
	kittyModOthers = 2 | 8 | 16 | 32 // alt, super, hyper, meta
	kittyModNoText = kittyModCtrl | kittyModOthers
	kittyPress     = 1
	kittyRepeat    = 2
	kittyRelease   = 3
)

// detachAction is what pipeInput must do besides forwarding bytes.
type detachAction int

const (
	detachShowPrompt detachAction = iota + 1 // the prefix arrived: paint the prompt
	detachResolved                           // cancelled or literal: wipe the prompt with a repaint
	detachNow                                // d after the prefix: detach
)

// detachScanner holds the escape's state across reads.
type detachScanner struct {
	inEscape bool
	held     []byte // an escape sequence left unfinished at the end of a read
}

// holding reports whether a sequence is waiting for the rest (R4007).
func (s *detachScanner) holding() bool { return len(s.held) > 0 }

// feed scans one stdin chunk and returns the bytes to forward and the actions
// in order. After detachNow the rest of the chunk is dropped.
// CRC: crc-PtyAttach.md | Seq: seq-pty-attach.md#1.4.1 | R4005, R4006, R4007
func (s *detachScanner) feed(p []byte) ([]byte, []detachAction) {
	return s.scan(append(s.held, p...), false)
}

// flush handles a held sequence as complete once the hold expires (R4007).
func (s *detachScanner) flush() ([]byte, []detachAction) {
	return s.scan(s.held, true)
}

func (s *detachScanner) scan(b []byte, final bool) (out []byte, acts []detachAction) {
	s.held = nil
	for len(b) > 0 {
		if !s.inEscape && b[0] != escByte && b[0] != ptyDetachPrefix {
			out = append(out, b[0]) // R4007: a plain byte is never held
			b = b[1:]
			continue
		}
		n, ok := keyToken(b, final)
		if !ok {
			s.held = append([]byte(nil), b...)
			return out, acts
		}
		tok := b[:n]
		b = b[n:]
		k := classifyKey(tok)
		if !s.inEscape {
			switch {
			case k.prefix && k.event != kittyRelease:
				s.inEscape = true
				acts = append(acts, detachShowPrompt)
			case k.prefix: // R4005: its press was already consumed
			default:
				out = append(out, tok...)
			}
			continue
		}
		switch {
		case k.release || k.modifierOnly || (k.prefix && k.event == kittyRepeat):
			// R4006: not the next key; the escape stays pending
		case k.detach:
			return out, append(acts, detachNow)
		case k.prefix:
			s.inEscape = false
			out = append(out, tok...) // R4006: literal Ctrl-], bytes as received
			acts = append(acts, detachResolved)
		default:
			s.inEscape = false // R4006, R3138: any other key cancels, discarded whole
			acts = append(acts, detachResolved)
		}
	}
	return out, acts
}

// keyToken returns the length of the key at b[0]: an escape sequence (CSI,
// SS3, or Esc plus one byte), a UTF-8 character, or one byte. ok is false when
// the key is unfinished and more input may complete it.
func keyToken(b []byte, final bool) (n int, ok bool) {
	if b[0] != escByte {
		if b[0] < utf8.RuneSelf {
			return 1, true
		}
		if !utf8.FullRune(b) && !final {
			return 0, false
		}
		_, size := utf8.DecodeRune(b)
		return size, true
	}
	if len(b) < 2 {
		return 1, final
	}
	switch b[1] {
	case '[':
		for i := 2; i < len(b); i++ {
			c := b[i]
			switch {
			case c >= 0x40 && c <= 0x7e: // final byte
				return i + 1, true
			case c >= 0x20 && c <= 0x3f: // parameter or intermediate
				if i+1 >= maxHeldSeq {
					return i + 1, true
				}
			default: // malformed: the sequence ends before this byte
				return i, true
			}
		}
		return len(b), final
	case 'O':
		if len(b) < 3 {
			return len(b), final
		}
		return 3, true
	case escByte:
		return 1, true
	}
	return 2, true
}

// keyClass is what the scanner needs to know about one key token.
type keyClass struct {
	prefix       bool // Ctrl-]: 0x1D or a CSI-u form (R4005)
	detach       bool // d or D (R4006)
	release      bool // a CSI-u release event
	modifierOnly bool // a modifier key reported on its own
	event        int  // CSI-u event type; kittyPress for a plain byte
}

// classifyKey reads one complete key token.
// CRC: crc-PtyAttach.md | R4005, R4006
func classifyKey(tok []byte) keyClass {
	if len(tok) == 1 {
		return keyClass{
			prefix: tok[0] == ptyDetachPrefix,
			detach: tok[0] == 'd' || tok[0] == 'D',
			event:  kittyPress,
		}
	}
	code, mods, event, ok := parseCSIu(tok)
	if !ok {
		return keyClass{event: kittyPress}
	}
	return keyClass{
		prefix: (code == kittyKeyBracketRight || code == kittyKeyBracketLeft) &&
			mods&kittyModCtrl != 0 && mods&kittyModOthers == 0,
		detach:       (code == kittyKeyD || code == kittyKeyShiftD) && mods&kittyModNoText == 0,
		release:      event == kittyRelease,
		modifierOnly: code >= kittyModKeyFirst && code <= kittyModKeyLast,
		event:        event,
	}
}

// parseCSIu parses `CSI code[:alternates] [; modifiers[:event] [; text]] u`
// and returns the key code, the modifier bits (the field minus one) and the
// event type (press when absent). ok is false for anything else.
func parseCSIu(tok []byte) (code, mods, event int, ok bool) {
	if len(tok) < 4 || tok[0] != escByte || tok[1] != '[' || tok[len(tok)-1] != 'u' {
		return 0, 0, 0, false
	}
	fields := strings.Split(string(tok[2:len(tok)-1]), ";")
	code, err := strconv.Atoi(strings.SplitN(fields[0], ":", 2)[0])
	if err != nil || code < 0 {
		return 0, 0, 0, false
	}
	mods, event = 0, kittyPress
	if len(fields) > 1 && fields[1] != "" {
		sub := strings.SplitN(fields[1], ":", 2)
		m, err := strconv.Atoi(sub[0])
		if err != nil || m < 1 {
			return 0, 0, 0, false
		}
		mods = m - 1
		if len(sub) > 1 {
			if event, err = strconv.Atoi(sub[1]); err != nil {
				return 0, 0, 0, false
			}
		}
	}
	return code, mods, event, true
}

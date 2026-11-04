//go:build !windows && !linux

package main

// CRC: crc-CLI.md | R3814

import "github.com/zot/ark"

// askEmptied has no dialog here: `ark serve` refuses with the fix instead.
func askEmptied() func(ark.EmptiedSource) ark.EmptiedChoice { return nil }

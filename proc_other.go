//go:build !windows

package ark

import "os/exec"

// hideConsole changes nothing off Windows (R3981).
// CRC: crc-Server.md | R3981
func hideConsole(*exec.Cmd) {}

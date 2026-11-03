//go:build !windows

package main

import "os/exec"

// startDetached starts the command newCmd builds and lets it run on its own.
// CRC: crc-CLI.md | R430
func startDetached(newCmd func() *exec.Cmd) error {
	cmd := newCmd()
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

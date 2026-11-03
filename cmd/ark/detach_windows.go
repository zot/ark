//go:build windows

package main

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// startDetached starts the command newCmd builds with no console window, in
// its own process group, and out of the caller's job (winget's, or an ssh
// session's) so that ending the job does not kill it; where the job forbids
// breaking away, it starts inside the job instead. A Cmd starts only once, so
// the retry builds a fresh one.
// CRC: crc-CLI.md | R3798, R3696
func startDetached(newCmd func() *exec.Cmd) error {
	start := func(flags uint32) error {
		cmd := newCmd()
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: flags}
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	base := uint32(windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP)
	if err := start(base | windows.CREATE_BREAKAWAY_FROM_JOB); err != nil {
		return start(base)
	}
	return nil
}

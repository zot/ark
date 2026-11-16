//go:build windows

package ark

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// hideConsole creates the process with no console window (R3979). Its output
// is read through pipes, which need no console.
// CRC: crc-Server.md | R3979
func hideConsole(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}

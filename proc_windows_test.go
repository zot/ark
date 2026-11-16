//go:build windows

package ark

// CRC: crc-Server.md | Test: test-HiddenCommand.md | R3979

import (
	"context"
	"testing"

	"golang.org/x/sys/windows"
)

func TestHiddenCommandNoWindow(t *testing.T) {
	c := hiddenCommand("cmd", "/c", "exit")
	if c.SysProcAttr == nil || c.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("hiddenCommand: no CREATE_NO_WINDOW in %+v", c.SysProcAttr)
	}
	c = hiddenCommandContext(context.Background(), "cmd", "/c", "exit")
	if c.SysProcAttr == nil || c.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("hiddenCommandContext: no CREATE_NO_WINDOW in %+v", c.SysProcAttr)
	}
	if err := c.Run(); err != nil {
		t.Fatalf("a hidden command still runs: %v", err)
	}
}

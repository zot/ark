package ark

import (
	"context"
	"os/exec"
)

// hiddenCommand builds a subprocess of ark's library. On Windows it opens no
// console window. ark's own detached start already gives the server a hidden
// console its children share (measured 2026-11-16: no flash), so this guards a
// server started some other way, with no console at all. Elsewhere it is
// exec.Command. Every subprocess the library starts
// comes through here or hiddenCommandContext; proc_test.go enforces it.
// CRC: crc-Server.md | R3979, R3980, R3981
func hiddenCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	hideConsole(cmd)
	return cmd
}

// hiddenCommandContext is hiddenCommand with a context, as exec.CommandContext.
// CRC: crc-Server.md | R3979, R3980, R3981
func hiddenCommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	hideConsole(cmd)
	return cmd
}

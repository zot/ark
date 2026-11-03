package ark

// CRC: crc-Opener.md | Seq: seq-search.md | R3781, R411
//
// Ark's one platform opener. Both `ark ui open` and mcp:open launch through
// it, so the platform list exists once: when each call site kept its own,
// one learned macOS and neither learned Windows.

import (
	"os/exec"
	"runtime"
)

// openerCommand returns the program and arguments that hand target to the
// desktop's handler on goos. target is passed as one argument, never through
// a shell, so a URL's `&` reaches the handler intact.
// CRC: crc-Opener.md | R3781
func openerCommand(goos, target string) (string, []string) {
	switch goos {
	case goosDarwin:
		return "open", []string{target}
	case goosWindows:
		return "rundll32", []string{"url.dll,FileProtocolHandler", target}
	default:
		return "xdg-open", []string{target}
	}
}

// OpenExternal starts the platform opener on target and returns without
// waiting for it; the child is reaped in the background, so a long-running
// server leaves no zombie behind.
// CRC: crc-Opener.md | R3781, R411
func OpenExternal(target string) error {
	name, args := openerCommand(runtime.GOOS, target)
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

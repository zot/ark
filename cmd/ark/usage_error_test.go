package main

// CRC: crc-CLITree.md | Test: test-CLIUsageError.md | R2926, R2927

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const usageChildEnv = "ARK_USAGE_CHILD"

// argSep separates the child's arguments in usageChildEnv.
const argSep = "\x1f"

// TestUsageErrorExitsOne: a bad flag on any urfave-routed command prints
// `error: <msg>` and exits 1. Before the fix urfave printed "Incorrect Usage:"
// plus help and the process exited 0, which is how the ark app's Add Source
// form failed silently (it passes `--strategy`, which `config add-source`
// does not have). main() exits, so each case runs in a child copy of this
// test binary.
func TestUsageErrorExitsOne(t *testing.T) {
	if args := os.Getenv(usageChildEnv); args != "" {
		os.Args = append([]string{"ark"}, strings.Split(args, argSep)...)
		main()
		os.Exit(0)
	}
	dir := t.TempDir()
	cases := map[string][]string{
		"root":               {"--bogus"},
		"top-level command":  {"--dir", dir, "config", "--bogus"},
		"nested subcommand":  {"--dir", dir, "config", "add-source", "--strategy", "markdown", dir},
		"message subcommand": {"--dir", dir, "message", "inbox", "--bogus"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestUsageErrorExitsOne$")
			cmd.Env = append(os.Environ(), usageChildEnv+"="+strings.Join(args, argSep))
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != errorExitCode {
				t.Fatalf("ark %s: exit = %v, want %d; output:\n%s", strings.Join(args, " "), err, errorExitCode, out)
			}
			if !strings.Contains(string(out), "error: flag provided but not defined") {
				t.Errorf("ark %s: no `error:` line; output:\n%s", strings.Join(args, " "), out)
			}
			if strings.Contains(string(out), "Incorrect Usage") {
				t.Errorf("ark %s: urfave's default rendering leaked; output:\n%s", strings.Join(args, " "), out)
			}
		})
	}
}

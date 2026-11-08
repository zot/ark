package main

// CRC: crc-CLI.md | Test: test-Recall.md

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	ucli "github.com/urfave/cli/v3"
	"github.com/zot/ark"
)

const embedChildEnv = "ARK_EMBED_CHILD"

// Test: test-Recall.md — embed text and embed bench run with no claude
// anywhere (R3849). Both actions end in fatal, which exits, so each runs in a
// child copy of this test binary with no claude on the PATH and a home holding
// no native or desktop copy; the only thing missing is the embedding model, so
// that is what each must fail on.
func TestEmbedNeedsNoClaude(t *testing.T) {
	if spec := os.Getenv(embedChildEnv); spec != "" {
		dir, args, _ := strings.Cut(spec, "\n")
		arkDir = dir
		root := &ucli.Command{Name: "ark", Commands: arkCommands()}
		_ = root.Run(context.Background(), append([]string{"ark"}, strings.Fields(args)...))
		os.Exit(0) // not reached: the missing model must end in fatal
	}
	for _, args := range []string{"embed text hello", "embed bench tags"} {
		t.Run(args, func(t *testing.T) {
			dir := t.TempDir()
			if err := ark.Init(dir, ark.InitOpts{}); err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			cmd := exec.Command(os.Args[0], "-test.run=^TestEmbedNeedsNoClaude$")
			cmd.Env = append(os.Environ(),
				embedChildEnv+"="+dir+"\n"+args,
				"PATH=", "HOME="+home, "USERPROFILE="+home,
				"LOCALAPPDATA="+filepath.Join(home, "lad"))
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 {
				t.Fatalf("ark %s exit = %v, want 1; output:\n%s", args, err, out)
			}
			if strings.Contains(strings.ToLower(string(out)), "claude") {
				t.Errorf("ark %s checked for claude (R3849):\n%s", args, out)
			}
			if !strings.Contains(string(out), "[embedding] model") {
				t.Errorf("ark %s did not fail on the missing model:\n%s", args, out)
			}
		})
	}
}

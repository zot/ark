package main

// CRC: crc-CLI.md | Test: test-AppActivation.md | R3999, R4000
//
// `ark ui linkapp` is Frictionless's applink command run against ~/.ark. The
// link's rules are applink's and tested there; this pins ark's wiring: the base
// directory is ~/.ark and all three verbs reach it.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestUILinkappRunsApplinkOnArkDir: add makes lua/demo, list names it, remove
// deletes it and leaves the app. R4000, R3999
func TestUILinkappRunsApplinkOnArkDir(t *testing.T) {
	home := t.TempDir()
	saved := arkDir
	arkDir = home
	t.Cleanup(func() { arkDir = saved })
	appDir := filepath.Join(home, "apps", "demo")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "lua", "demo")

	out := captureStdout(t, func() { cmdUILinkapp([]string{"add", "demo"}) })
	if !strings.Contains(out, "demo active") {
		t.Errorf("add printed %q, want applink's `Done: demo active`", out)
	}
	if fi, err := os.Stat(link); err != nil || !fi.IsDir() {
		t.Fatalf("lua/demo does not resolve to the app after add: %v", err)
	}
	if runtime.GOOS != "windows" {
		if target, _ := os.Readlink(link); target != filepath.Join("..", "apps", "demo") {
			t.Errorf("lua/demo -> %q, want the relative ../apps/demo", target)
		}
	}

	out = captureStdout(t, func() { cmdUILinkapp([]string{"list"}) })
	if !strings.Contains(out, "Active apps:") || !strings.Contains(out, "  demo") {
		t.Errorf("list printed %q, want `Active apps:` and demo", out)
	}

	captureStdout(t, func() { cmdUILinkapp([]string{"remove", "demo"}) })
	if _, err := os.Lstat(link); err == nil {
		t.Error("lua/demo survived remove")
	}
	if _, err := os.Stat(appDir); err != nil {
		t.Error("remove touched the app directory")
	}
}

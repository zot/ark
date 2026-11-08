// CRC: crc-ClaudeLocator.md | Test: test-ClaudeLocator.md
package ark

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// locatorTree is a throwaway home and %LOCALAPPDATA% for one search, so the
// tests run on any host with no real Claude install.
type locatorTree struct {
	t            *testing.T
	home         string
	localAppData string
}

func newLocatorTree(t *testing.T) *locatorTree {
	root := t.TempDir()
	return &locatorTree{t: t, home: filepath.Join(root, "home"), localAppData: filepath.Join(root, "lad")}
}

func (lt *locatorTree) touch(parts ...string) string {
	lt.t.Helper()
	p := filepath.Join(parts...)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		lt.t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o755); err != nil {
		lt.t.Fatal(err)
	}
	return p
}

// desktop writes a desktop-app copy under the current data root (or the old
// Store-redirected one) and returns its executable path.
func (lt *locatorTree) desktop(oldRoot bool, version string, verified bool) string {
	root := filepath.Join(lt.localAppData, "Claude-Data", "claude_pzs8sxrjxfjjc")
	if oldRoot {
		root = filepath.Join(lt.localAppData, "Packages", "Claude_pzs8sxrjxfjjc", "LocalCache", "Roaming", "Claude")
	}
	dir := filepath.Join(root, "claude-code", version, "c17a819afb40")
	if verified {
		lt.touch(dir, claudeVerifiedMark)
	}
	return lt.touch(dir, "claude.exe")
}

func (lt *locatorTree) search(goos string, path string) claudeSearch {
	return claudeSearch{
		goos: goos, home: lt.home, localAppData: lt.localAppData,
		lookPath: func(string) (string, error) {
			if path == "" {
				return "", errors.New("not on PATH")
			}
			return path, nil
		},
	}
}

// Test: test-ClaudeLocator.md — desktop copy wins over PATH and native (R3846).
func TestClaudeLocatorDesktopFirst(t *testing.T) {
	lt := newLocatorTree(t)
	want := lt.desktop(false, "2.1.308", true)
	lt.touch(lt.home, ".local", "bin", "claude.exe")
	got, err := lt.search("windows", `C:\on\path\claude.exe`).find()
	if err != nil || got != want {
		t.Errorf("got %q, %v; want the desktop app's copy %q first (R3846)", got, err, want)
	}
}

// Test: test-ClaudeLocator.md — highest verified version, numerically (R3847).
func TestClaudeLocatorHighestVerified(t *testing.T) {
	lt := newLocatorTree(t)
	lt.desktop(false, "2.1.9", true)
	want := lt.desktop(true, "2.1.10", true) // old root still searched
	lt.desktop(false, "2.1.11", false)       // no .verified: a download in progress
	lt.desktop(false, "latest", true)        // not a version: skipped
	got, err := lt.search("windows", "").find()
	if err != nil || got != want {
		t.Errorf("got %q, %v; want %q (2.1.10 beats 2.1.9 numerically; 2.1.11 is unverified)", got, err, want)
	}
}

// Test: test-ClaudeLocator.md — PATH, then native, off Windows (R3846).
func TestClaudeLocatorOffWindows(t *testing.T) {
	lt := newLocatorTree(t)
	// Ignored off Windows. The tree carries both names, so a desktop search
	// that ran off Windows would find it rather than miss it by file name.
	desk := lt.desktop(false, "2.1.308", true)
	lt.touch(filepath.Dir(desk), "claude")
	native := lt.touch(lt.home, ".local", "bin", "claude")

	got, err := lt.search("linux", "/usr/bin/claude").find()
	if err != nil || got != "/usr/bin/claude" {
		t.Errorf("got %q, %v; want the PATH hit before the native copy", got, err)
	}
	got, err = lt.search("linux", "").find()
	if err != nil || got != native {
		t.Errorf("got %q, %v; want the native copy %q when claude is off the PATH", got, err, native)
	}
}

// Test: test-ClaudeLocator.md — nothing found names every place (R3848).
func TestClaudeLocatorNotFound(t *testing.T) {
	lt := newLocatorTree(t)
	_, err := lt.search("windows", "").find()
	if err == nil {
		t.Fatal("found a claude in an empty tree")
	}
	msg := err.Error()
	for _, want := range []string{
		filepath.Join(lt.localAppData, "Claude-Data"),
		filepath.Join(lt.localAppData, "Packages"),
		"PATH",
		filepath.Join(lt.home, ".local", "bin", "claude.exe"),
		"[luhmann]",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error does not name %q:\n%s", want, msg)
		}
	}
}

func TestVersionLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		less bool
	}{
		{"2.1.9", "2.1.10", true},
		{"2.1.10", "2.1.9", false},
		{"2.1", "2.1.0", true},
		{"2.1.308", "2.1.308", false},
	} {
		a, _ := parseVersion(c.a)
		b, _ := parseVersion(c.b)
		if got := versionLess(a, b); got != c.less {
			t.Errorf("versionLess(%s, %s) = %v, want %v", c.a, c.b, got, c.less)
		}
	}
}

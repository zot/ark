package ark

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	claudeName         = "claude"
	claudeVerifiedMark = ".verified" // written by the desktop app once a download completes (R3847)
)

// claudeSearch is one search for the `claude` executable the managed pty forks.
// Its inputs are fields so a test can point it at a throwaway tree; production
// fills them from the real environment in locateClaude. It holds nothing between
// launches: the CLI updates itself and an update can move it, so a remembered
// path goes stale (R3845).
// CRC: crc-ClaudeLocator.md | R3845
type claudeSearch struct {
	goos         string
	home         string
	localAppData string
	lookPath     func(string) (string, error)
}

// locateClaude searches the real environment. It is what the server hands
// LuhmannConfig.EffectiveChildArgv, so the search runs at every launch that has
// no `command` override.
// CRC: crc-ClaudeLocator.md | R3845
func locateClaude() (string, error) {
	home, _ := os.UserHomeDir()
	return claudeSearch{
		goos:         runtime.GOOS,
		home:         home,
		localAppData: os.Getenv("LOCALAPPDATA"),
		lookPath:     exec.LookPath,
	}.find()
}

// find returns the first candidate that exists, in R3846 order: the desktop
// app's copy (Windows only), `claude` on the PATH, then the native installer's
// copy. The desktop copy comes first because it is the one a Windows user
// already has (Bill, 2026-11-07).
// CRC: crc-ClaudeLocator.md | R3846, R3848
func (s claudeSearch) find() (string, error) {
	var looked []string
	if s.goos == "windows" {
		if p := s.desktopCopy(); p != "" {
			return p, nil
		}
		looked = append(looked, s.desktopRoots()...)
	}
	if p, err := s.lookPath(claudeName); err == nil {
		return p, nil
	}
	looked = append(looked, "`claude` on the PATH")
	native := filepath.Join(s.home, ".local", "bin", s.exeName())
	if isRegularFile(native) {
		return native, nil
	}
	looked = append(looked, native)
	return "", claudeNotFound(looked)
}

// claudeNotFoundError is the R3848 error. It carries the places searched so the
// setup check can show them without parsing the message (R3957).
// CRC: crc-ClaudeLocator.md | R3848, R3957
type claudeNotFoundError struct{ looked []string }

func (e *claudeNotFoundError) Error() string { return claudeNotFoundText(e.looked) }

// claudeNotFound is the R3848 error: every place searched, then the way to
// point ark at a copy by hand.
// CRC: crc-ClaudeLocator.md | R3848
func claudeNotFound(looked []string) error { return &claudeNotFoundError{looked: looked} }

func claudeNotFoundText(looked []string) string {
	var b strings.Builder
	b.WriteString("Luhmann needs the Claude Code CLI, and ark could not find it. It looked in:\n")
	for _, l := range looked {
		b.WriteString("- " + l + "\n")
	}
	b.WriteString("Install the Claude desktop app or Claude Code, or point ark at a copy by setting `command` under `[luhmann]` in ~/.ark/ark.toml, for example `command = ['/path/to/claude', '--model', 'opus']`.")
	return b.String()
}

func (s claudeSearch) exeName() string {
	if s.goos == "windows" {
		return claudeName + ".exe"
	}
	return claudeName
}

// desktopRoots are the glob patterns for the desktop app's data folder: where
// it keeps it now, and the Store-redirected folder it used before (R3847).
// CRC: crc-ClaudeLocator.md | R3847
func (s claudeSearch) desktopRoots() []string {
	return []string{
		filepath.Join(s.localAppData, "Claude-Data", "claude_*"),
		filepath.Join(s.localAppData, "Packages", "Claude_*", "LocalCache", "Roaming", "Claude"),
	}
}

// desktopCopy returns the desktop app's highest verified CLI, or "" when there
// is none. Its layout is claude-code/<version>/<hash>/claude.exe; only a hash
// folder holding the app's .verified marker counts, and a version folder that is
// not dotted digits is skipped rather than guessed at.
// CRC: crc-ClaudeLocator.md | R3847
func (s claudeSearch) desktopCopy() string {
	var best string
	var bestVer []int
	for _, pattern := range s.desktopRoots() {
		roots, _ := filepath.Glob(pattern)
		for _, root := range roots {
			versions, _ := os.ReadDir(filepath.Join(root, "claude-code"))
			for _, v := range versions {
				ver, ok := parseVersion(v.Name())
				if !ok || !v.IsDir() {
					continue
				}
				if best != "" && !versionLess(bestVer, ver) {
					continue // not better than the best verified copy so far
				}
				if p := s.verifiedExe(filepath.Join(root, "claude-code", v.Name())); p != "" {
					best, bestVer = p, ver
				}
			}
		}
	}
	return best
}

// verifiedExe returns the executable in the first hash folder under verDir that
// carries the .verified marker, or "".
func (s claudeSearch) verifiedExe(verDir string) string {
	hashes, _ := os.ReadDir(verDir)
	for _, h := range hashes {
		dir := filepath.Join(verDir, h.Name())
		exe := filepath.Join(dir, s.exeName())
		if h.IsDir() && isRegularFile(filepath.Join(dir, claudeVerifiedMark)) && isRegularFile(exe) {
			return exe
		}
	}
	return ""
}

// parseVersion reads a dotted-digits folder name; anything else is not a version.
func parseVersion(name string) ([]int, bool) {
	parts := strings.Split(name, ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}

// versionLess compares by dotted component, numerically, so 2.1.10 > 2.1.9; a
// version that is a prefix of another is the lesser.
// CRC: crc-ClaudeLocator.md | R3847
func versionLess(a, b []int) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

func isRegularFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

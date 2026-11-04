package ark

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// configFixture is a hand-written ark.toml: comments, odd spacing, a
// commented-out key, a multi-line array with comments inside, an unknown key,
// and sources with their own comments. %A, %B and %C are source dirs.
const configFixture = `# my ark config
dotfiles = true   # I want dotfiles
default_include = [
  "*.md",  # notes
  "*.go",
]
default_exclude = [".git/"]
#search_exclude = ["~/x/**"]
mystery_key = "from the future"

[strategies]
  "*.md" = "markdown"

# work notes
[[source]]
  dir = "%A"
  include = ["*.md"]

# code, kept tight
[[source]]
dir="%B"   # tight spacing
include = ["*.go"]

# the third
[[source]]
  dir = "%C"
  include = ["*.txt"]
`

func writeFixture(t *testing.T) (path string, dirs [3]string) {
	t.Helper()
	root := t.TempDir()
	text := configFixture
	for i, name := range []string{"A", "B", "C"} {
		dirs[i] = filepath.Join(root, strings.ToLower(name))
		if err := os.MkdirAll(dirs[i], 0755); err != nil {
			t.Fatal(err)
		}
		text = strings.ReplaceAll(text, "%"+name, dirs[i])
	}
	path = filepath.Join(root, "ark.toml")
	if err := os.WriteFile(path, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
	return path, dirs
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func loadSave(t *testing.T, path string, change func(*Config)) string {
	t.Helper()
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(cfg)
	}
	if err := cfg.SaveConfig(path); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	return readFile(t, path)
}

// keepsLines reports the first line of want that does not appear, in order, in got.
func keepsLines(want, got string) string {
	gl := strings.Split(got, "\n")
	i := 0
	for _, w := range strings.Split(want, "\n") {
		for i < len(gl) && gl[i] != w {
			i++
		}
		if i == len(gl) {
			return w
		}
		i++
	}
	return ""
}

// TestSaveKeepsUnchangedBytes: a save keeps every line of the hand-written
// file in order (the load adds defaults, which the first save writes), and a
// second save of the same config changes no byte.
// Test: test-ConfigSave.md | CRC: crc-ConfigFile.md | R3825, R3826, R3828
func TestSaveKeepsUnchangedBytes(t *testing.T) {
	path, _ := writeFixture(t)
	before := readFile(t, path)
	first := loadSave(t, path, nil)
	if lost := keepsLines(before, first); lost != "" {
		t.Errorf("first save lost the line %q:\n%s", lost, first)
	}
	if second := loadSave(t, path, nil); second != first {
		t.Errorf("second save changed the file:\n--- first\n%s\n--- second\n%s", first, second)
	}
}

// TestSaveRewritesOnlyChangedValues: two changed values are the only bytes
// that move.
// Test: test-ConfigSave.md | CRC: crc-ConfigFile.md | R3826
func TestSaveRewritesOnlyChangedValues(t *testing.T) {
	path, dirs := writeFixture(t)
	base := loadSave(t, path, nil)
	got := loadSave(t, path, func(c *Config) {
		c.Dotfiles = false
		for i := range c.Sources {
			if c.Sources[i].Dir == dirs[1] {
				c.Sources[i].Include = PatternSpec{Replace: []string{"*.go", "*.mod"}}
			}
		}
	})
	want := strings.Replace(base, "dotfiles = true   # I want dotfiles", "dotfiles = false   # I want dotfiles", 1)
	want = strings.Replace(want, "dir=\""+dirs[1]+"\"   # tight spacing\ninclude = [\"*.go\"]",
		"dir=\""+dirs[1]+"\"   # tight spacing\ninclude = [\"*.go\", \"*.mod\"]", 1)
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestSaveAddsAndRemovesInPlace: a key turned on joins its table, a key turned
// off goes, a new source follows the last, a removed source takes its header
// and keys and leaves its comment.
// Test: test-ConfigSave.md | CRC: crc-ConfigFile.md | R3827, R3829, R3830
func TestSaveAddsAndRemovesInPlace(t *testing.T) {
	path, dirs := writeFixture(t)
	base := loadSave(t, path, nil)
	extra := filepath.Join(filepath.Dir(path), "d")
	if err := os.MkdirAll(extra, 0755); err != nil {
		t.Fatal(err)
	}
	got := loadSave(t, path, func(c *Config) {
		c.AutoCompact = true
		c.Dotfiles = true
		c.Strategies = nil
		if err := c.AddSource(extra); err != nil {
			t.Fatal(err)
		}
		if err := c.RemoveSource(dirs[1]); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(got, "mystery_key = \"from the future\"\nauto_compact = true\n") &&
		!strings.Contains(got, "\nauto_compact = true\n") {
		t.Errorf("auto_compact not added as a root key:\n%s", got)
	}
	if strings.Contains(got, "[strategies]") || strings.Contains(got, `"*.md" = "markdown"`) {
		t.Errorf("the emptied [strategies] table stayed:\n%s", got)
	}
	if strings.Contains(got, dirs[1]) {
		t.Errorf("the removed source stayed:\n%s", got)
	}
	if !strings.Contains(got, "# code, kept tight\n") {
		t.Errorf("the removed source's comment went with it:\n%s", got)
	}
	third := "# the third\n[[source]]\n  dir = \"" + dirs[2] + "\"\n  include = [\"*.txt\"]\n"
	if !strings.Contains(got, third) {
		t.Errorf("the third source moved or changed:\n%s", got)
	}
	if i, j := strings.Index(got, dirs[2]), strings.Index(got, extra+"\""); j < 0 || j < i {
		t.Errorf("the new source is not after the last one:\n%s", got)
	}
	if lost := keepsLines(strings.Replace(strings.Replace(base, "[strategies]\n  \"*.md\" = \"markdown\"\n", "", 1),
		"[[source]]\ndir=\""+dirs[1]+"\"   # tight spacing\ninclude = [\"*.go\"]\n", "", 1), got); lost != "" {
		t.Errorf("lost the line %q:\n%s", lost, got)
	}
}

// TestSaveMatchesSourcesByDir: removing the first source leaves the others'
// lines exactly where their own comments are.
// Test: test-ConfigSave.md | CRC: crc-ConfigFile.md | R3829
func TestSaveMatchesSourcesByDir(t *testing.T) {
	path, dirs := writeFixture(t)
	loadSave(t, path, nil)
	got := loadSave(t, path, func(c *Config) {
		if err := c.RemoveSource(dirs[0]); err != nil {
			t.Fatal(err)
		}
	})
	for _, want := range []string{
		"# code, kept tight\n[[source]]\ndir=\"" + dirs[1] + "\"   # tight spacing\ninclude = [\"*.go\"]\n",
		"# the third\n[[source]]\n  dir = \"" + dirs[2] + "\"\n  include = [\"*.txt\"]\n",
		"# work notes\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, dirs[0]) {
		t.Errorf("the removed source stayed:\n%s", got)
	}
}

// TestSaveLeavesBuiltinSourcesOut: O254. The ensured sources are not written,
// and an ark-home entry the file already holds is kept.
// Test: test-ConfigSave.md | CRC: crc-Config.md | R3831
func TestSaveLeavesBuiltinSourcesOut(t *testing.T) {
	path, dirs := writeFixture(t)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.EnsureArkSource()
	cfg.EnsureLuhmannSource()
	if len(cfg.Sources) < 4 {
		t.Fatalf("EnsureArkSource added nothing: %d sources", len(cfg.Sources))
	}
	if err := cfg.SaveConfig(path); err != nil {
		t.Fatal(err)
	}
	got := readFile(t, path)
	if n := strings.Count(got, "[[source]]"); n != 3 {
		t.Errorf("%d sources written, want 3:\n%s", n, got)
	}
	home := filepath.Dir(path)
	if strings.Contains(got, "dir = \""+home+"\"") {
		t.Errorf("the ark home was written:\n%s", got)
	}

	// A file that names the ark home itself keeps it.
	text := strings.Replace(got, "dir = \""+dirs[2]+"\"", "dir = \""+home+"\"", 1)
	if err := os.WriteFile(path, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.EnsureArkSource()
	if err := cfg.SaveConfig(path); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); !strings.Contains(got, "dir = \""+home+"\"") {
		t.Errorf("the file's own ark-home entry was dropped:\n%s", got)
	}
}

// TestVerifySaveRefusesAMismatch: a merged text that does not hold the config
// is refused, naming the line.
// Test: test-ConfigSave.md | CRC: crc-ConfigFile.md | R3832
func TestVerifySaveRefusesAMismatch(t *testing.T) {
	dir := t.TempDir()
	desired := "dotfiles = true\nauto_compact = true\n"
	if err := verifySave(desired, desired, dir); err != nil {
		t.Fatalf("identical texts refused: %v", err)
	}
	err := verifySave("dotfiles = true\n", desired, dir)
	if err == nil || !strings.Contains(err.Error(), "auto_compact = true") {
		t.Errorf("err = %v, want one naming auto_compact", err)
	}
}

// TestSaveNewFile: with no file, the encoding is written and no temp file is
// left.
// Test: test-ConfigSave.md | CRC: crc-ConfigFile.md | R3824, R3833
func TestSaveNewFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ark.toml")
	cfg := &Config{Dotfiles: true, AutoCompact: true}
	if err := cfg.SaveConfig(path); err != nil {
		t.Fatal(err)
	}
	back, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !back.Dotfiles || !back.AutoCompact {
		t.Errorf("saved config reads back as %+v", back)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("directory holds %v, want only ark.toml", names)
	}
}

// TestSaveAfterAnUnterminatedLastLine: a key added to a file whose last line
// has no newline goes on a line of its own.
// Test: test-ConfigSave.md | CRC: crc-ConfigFile.md | R3827
func TestSaveAfterAnUnterminatedLastLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ark.toml")
	if err := os.WriteFile(path, []byte("dotfiles = true # no newline"), 0644); err != nil {
		t.Fatal(err)
	}
	got := loadSave(t, path, func(c *Config) { c.AutoCompact = true })
	if !strings.HasPrefix(got, "dotfiles = true # no newline\n") || !strings.Contains(got, "\nauto_compact = true\n") {
		t.Errorf("got:\n%s", got)
	}
}

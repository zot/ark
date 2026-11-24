package ark

// CRC: crc-Config.md | Test: test-DisabledSources.md | R3806, R3807, R3808, R3809, R3815

import (
	"os"
	"path/filepath"
	"testing"
)

// writeDisabledConfig writes an ark.toml with one active source and one
// disabled source carrying an include pattern, and returns its path and the
// two directories.
func writeDisabledConfig(t *testing.T) (path, live, off string) {
	t.Helper()
	dir := t.TempDir()
	live, off = filepath.Join(dir, "live"), filepath.Join(dir, "off")
	for _, d := range []string{live, off} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	path = filepath.Join(dir, "ark.toml")
	content := "[[source]]\ndir = '" + live + "'\n\n[[source]]\ndir = '" + off + "'\ndisabled = true\ninclude.add = [\"*.kept\"]\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path, live, off
}

func sourceDirs(srcs []Source) []string {
	var out []string
	for _, s := range srcs {
		out = append(out, s.Dir)
	}
	return out
}

// checkSplit asserts the active list holds only live and the disabled list
// holds off, still disabled, with its pattern.
func checkSplit(t *testing.T, cfg *Config, live, off, when string) {
	t.Helper()
	if got := sourceDirs(cfg.Sources); len(got) != 1 || got[0] != live {
		t.Errorf("%s: active sources %v, want only %s", when, got, live)
	}
	if len(cfg.DisabledSources) != 1 {
		t.Fatalf("%s: disabled sources %v, want only %s", when, sourceDirs(cfg.DisabledSources), off)
	}
	d := cfg.DisabledSources[0]
	if d.Dir != off || !d.Disabled {
		t.Errorf("%s: disabled entry %+v, want %s with Disabled set", when, d, off)
	}
	if len(d.Include.Add) != 1 || d.Include.Add[0] != "*.kept" {
		t.Errorf("%s: disabled entry lost its pattern: %+v", when, d.Include)
	}
}

// TestDisabledSourceSplitAndSave: load moves a disabled entry out of the
// active list, and SaveConfig writes it back intact. R3807
func TestDisabledSourceSplitAndSave(t *testing.T) {
	path, live, off := writeDisabledConfig(t)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	checkSplit(t, cfg, live, off, "first load")
	saved := filepath.Join(t.TempDir(), "ark.toml")
	if err := cfg.SaveConfig(saved); err != nil {
		t.Fatal(err)
	}
	again, err := LoadConfig(saved)
	if err != nil {
		t.Fatal(err)
	}
	checkSplit(t, again, live, off, "after a save")
}

// TestDisabledSourceInIRecords: the I-record snapshot keeps a disabled
// source, so `ark config recover` brings it back. R3807
func TestDisabledSourceInIRecords(t *testing.T) {
	path, live, off := writeDisabledConfig(t)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	s := testStore(t)
	if err := s.WriteConfig(cfg); err != nil {
		t.Fatal(err)
	}
	read, err := s.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	checkSplit(t, read, live, off, "read back from I records")
}

// TestDisableEnableSource: the verbs move a source and flip its flag, and
// refuse globs, glob-managed and unknown sources; AddSource refuses a disabled
// dir, RemoveSource removes one, and findSource names it disabled. R3808, R3809
func TestDisableEnableSource(t *testing.T) {
	plain := t.TempDir()
	cfg := &Config{Sources: []Source{
		{Dir: plain},
		{Dir: "/g/*"},
		{Dir: "/g/one", FromGlob: "/g/*"},
	}}
	for _, dir := range []string{"/g/*", "/g/one", "/nowhere"} {
		if err := cfg.DisableSource(dir); err == nil {
			t.Errorf("DisableSource(%s) succeeded, want refused", dir)
		}
	}
	if err := cfg.DisableSource(plain); err != nil {
		t.Fatal(err)
	}
	if i := cfg.disabledIndex(plain); i < 0 || !cfg.DisabledSources[i].Disabled {
		t.Fatalf("after disable: %+v, want %s disabled", cfg.DisabledSources, plain)
	}
	for _, s := range cfg.Sources {
		if s.Dir == plain {
			t.Error("disabled source still in the active list")
		}
	}
	if err := cfg.AddSource(plain); err == nil {
		t.Error("AddSource accepted a disabled dir")
	}
	if _, err := cfg.findSource(plain); err == nil {
		t.Error("findSource found a disabled source as editable")
	}
	if err := cfg.EnableSource(plain); err != nil {
		t.Fatal(err)
	}
	if cfg.disabledIndex(plain) >= 0 || cfg.Sources[len(cfg.Sources)-1].Dir != plain || cfg.Sources[len(cfg.Sources)-1].Disabled {
		t.Errorf("after enable: active %v, disabled %v", sourceDirs(cfg.Sources), sourceDirs(cfg.DisabledSources))
	}
	if err := cfg.EnableSource(plain); err == nil {
		t.Error("EnableSource of an active source succeeded")
	}
	if err := cfg.DisableSource(plain); err != nil {
		t.Fatal(err)
	}
	if err := cfg.RemoveSource(plain); err != nil {
		t.Fatalf("RemoveSource of a disabled source: %v", err)
	}
	if cfg.disabledIndex(plain) >= 0 {
		t.Error("removed source still listed as disabled")
	}
}

// TestSweepDropsDisabledSource: once a source is disabled its files are
// unclaimed, and the sweep removes them. R3806, R3807
func TestSweepDropsDisabledSource(t *testing.T) {
	_, db := setupRecall(t)
	live, off := filepath.Join(db.dbPath, "live"), filepath.Join(db.dbPath, "off")
	for _, d := range []string{live, off} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_, keep := indexLine(t, db, "live/keep.md", "kept text\n")
	_, drop := indexLine(t, db, "off/drop.md", "dropped text\n")
	md := PatternSpec{Add: []string{"*.md"}}
	setTestConfig(db, &Config{Sources: []Source{{Dir: live, Include: md}, {Dir: off, Include: md}}})
	db.matcher = &Matcher{}
	if err := db.Config().DisableSource(off); err != nil {
		t.Fatal(err)
	}
	res, err := db.Sweep()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.fts.CheckFile(drop); err == nil {
		t.Error("disabled source's file still indexed after the sweep")
	}
	found := false
	for _, p := range res.Removed {
		found = found || p == drop
	}
	if !found {
		t.Errorf("sweep result %v lacks %s", res.Removed, drop)
	}
	if _, err := db.fts.CheckFile(keep); err != nil {
		t.Errorf("active source's file dropped: %v", err)
	}
}

// TestDisablingEverySourceIsNoCatastrophe: a config whose only source is
// disabled still has a configured source, so the diff does not report the
// all-sources-gone catastrophe. Found by the emptied-source rig. R3815
func TestDisablingEverySourceIsNoCatastrophe(t *testing.T) {
	_, db := setupRecall(t)
	dir := t.TempDir()
	if err := db.store.WriteConfig(&Config{Sources: []Source{{Dir: dir}}}); err != nil {
		t.Fatal(err)
	}
	setTestConfig(db, &Config{DisabledSources: []Source{{Dir: dir, Disabled: true}}})
	changes, err := db.DiffConfig()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if c.Field == "sources_catastrophe" {
			t.Errorf("disabling the only source read as a lost config: %+v", changes)
		}
	}
}

package ark

// CRC: crc-Server.md | Test: test-EmptiedSource.md | R3811, R3812, R3813

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEmptiedSources: a source is reported only when every one of its indexed
// paths is gone. R3811
func TestEmptiedSources(t *testing.T) {
	cfg := &Config{Sources: []Source{{Dir: "/s/gone"}, {Dir: "/s/part"}, {Dir: "/s/blank"}}}
	present := map[string]bool{"/s/part/here.md": true}
	paths := []string{"/s/gone/a.md", "/s/gone/b.md", "/s/part/here.md", "/s/part/gone.md", "/nowhere/x.md"}
	got := emptiedSources(cfg, paths, func(p string) bool { return present[p] })
	if len(got) != 1 || got[0] != (EmptiedSource{Dir: "/s/gone", Files: 2}) {
		t.Errorf("got %+v, want only /s/gone with 2", got)
	}
}

// TestResolveEmptied: disable and remove edit and save ark.toml; quit and no
// dialog stop startup with the fix. R3812, R3813
func TestResolveEmptied(t *testing.T) {
	_, db := setupRecall(t)
	a, b := filepath.Join(db.dbPath, "a"), filepath.Join(db.dbPath, "b")
	for _, d := range []string{a, b} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := SyncVoid(db, func(db *DB) error {
		setTestConfig(db, &Config{Sources: []Source{{Dir: a}, {Dir: b}}})
		// The holders installConfig points at the new config, zero-valued as in
		// setupAnnounceDB, since nothing here reads through them.
		db.matcher = &Matcher{}
		db.search = &Searcher{}
		db.scanner = &Scanner{links: &LinkTable{}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	answer := func(c EmptiedChoice) func(EmptiedSource) EmptiedChoice {
		return func(EmptiedSource) EmptiedChoice { return c }
	}
	reload := func() *Config {
		t.Helper()
		cfg, err := LoadConfig(db.ConfigPath())
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}

	if err := resolveEmptied(db, []EmptiedSource{{Dir: a, Files: 3}}, answer(EmptiedDisable)); err != nil {
		t.Fatal(err)
	}
	if cfg := reload(); cfg.disabledIndex(a) < 0 {
		t.Errorf("after disable, ark.toml has %v active and %v disabled", sourceDirs(cfg.Sources), sourceDirs(cfg.DisabledSources))
	}
	if err := resolveEmptied(db, []EmptiedSource{{Dir: b, Files: 1}}, answer(EmptiedRemove)); err != nil {
		t.Fatal(err)
	}
	if cfg := reload(); len(cfg.Sources) != 0 {
		t.Errorf("after remove, ark.toml still lists %v", sourceDirs(cfg.Sources))
	}

	// A quit ends the questions: the sources after it are neither asked about
	// nor changed, and the error names them all.
	asked := 0
	quitFirst := func(EmptiedSource) EmptiedChoice {
		asked++
		if asked == 1 {
			return EmptiedQuit
		}
		return EmptiedDisable
	}
	if err := resolveEmptied(db, []EmptiedSource{{Dir: "/mnt/first", Files: 1}, {Dir: "/mnt/second", Files: 2}}, quitFirst); err == nil {
		t.Error("quit at the first source allowed startup")
	} else if !strings.Contains(err.Error(), "/mnt/second") {
		t.Errorf("error after a quit omits the later source: %v", err)
	}
	if asked != 1 {
		t.Errorf("asked %d times, want 1: a quit ends the questions", asked)
	}

	for name, ask := range map[string]func(EmptiedSource) EmptiedChoice{"quit": answer(EmptiedQuit), "no dialog": nil} {
		err := resolveEmptied(db, []EmptiedSource{{Dir: "/mnt/music", Files: 12408}}, ask)
		if err == nil {
			t.Errorf("%s: startup allowed", name)
			continue
		}
		for _, want := range []string{"/mnt/music", "12408", "disable-source"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error lacks %q: %v", name, want, err)
			}
		}
	}
}

package ark

// CRC: crc-DB.md | Test: test-ConfigAnnounce.md

import (
	"testing"
	"time"

	"github.com/zot/microfts2"
)

// setupAnnounceDB is setupTmpDB plus the holders installConfig points at the
// new config, zero-valued since nothing here reads through them.
func setupAnnounceDB(t *testing.T, withPubSub bool) (*DB, *PubSub) {
	t.Helper()
	db, ps, cleanup := setupTmpDB(t)
	t.Cleanup(cleanup)
	if !withPubSub {
		db.SetPubSub(nil)
		ps = nil
	}
	// announceConfig writes with the markdown strategy a server registers.
	if err := db.fts.AddChunker("markdown", microfts2.FuncChunker{Fn: microfts2.LineChunkFunc}); err != nil {
		t.Fatal(err)
	}
	setTestConfig(db, &Config{})
	db.matcher = &Matcher{}
	db.indexer = &Indexer{}
	db.search = &Searcher{}
	db.scanner = &Scanner{links: &LinkTable{}}
	if ps != nil {
		ps.Subscribe("test", []*TagSub{
			{Predicate: mustParseSub(t, tagConfigChanged), FilterFiles: []string{configAnnounceDoc}},
		})
	}
	return db, ps
}

// flushActor returns once every closure posted before it has run.
func flushActor(t *testing.T, db *DB) {
	t.Helper()
	if err := SyncVoid(db, func(*DB) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func announcedValues(ps *PubSub) []string {
	var vals []string
	for _, e := range ps.Listen("test", 200*time.Millisecond) {
		if e.Tag == tagConfigChanged {
			vals = append(vals, e.Value)
		}
	}
	return vals
}

// R3700, R3701
func TestConfigInstallAnnouncesCount(t *testing.T) {
	db, ps := setupAnnounceDB(t, true)
	for range 2 {
		if err := SyncVoid(db, func(d *DB) error {
			return d.MutateConfig(func(*Config) error { return nil })
		}); err != nil {
			t.Fatal(err)
		}
	}
	flushActor(t, db)
	vals := announcedValues(ps)
	if len(vals) != 2 || vals[0] != "1" || vals[1] != "2" {
		t.Fatalf("want announcements [1 2], got %v", vals)
	}
	content, err := Sync(db, func(d *DB) ([]byte, error) { return d.TmpContent(configAnnounceDoc) })
	if err != nil {
		t.Fatal(err)
	}
	if want := "@config-changed: 2\n"; string(content) != want {
		t.Errorf("document = %q, want %q", content, want)
	}
}

// R3701: ReloadConfig installs from off the actor.
func TestConfigInstallOffActorAnnounces(t *testing.T) {
	db, ps := setupAnnounceDB(t, true)
	db.installConfig(&Config{})
	flushActor(t, db)
	if vals := announcedValues(ps); len(vals) != 1 || vals[0] != "1" {
		t.Fatalf("want announcements [1], got %v", vals)
	}
}

// R3702
func TestConfigInstallWithoutPubSubIsSilent(t *testing.T) {
	db, _ := setupAnnounceDB(t, false)
	if err := SyncVoid(db, func(d *DB) error {
		return d.MutateConfig(func(*Config) error { return nil })
	}); err != nil {
		t.Fatal(err)
	}
	flushActor(t, db)
	if db.hasTmpPath(configAnnounceDoc) {
		t.Errorf("%s written with no pub/sub", configAnnounceDoc)
	}
}

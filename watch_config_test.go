package ark

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// CRC: crc-DB.md | Test: test-WatchConfig.md | R3866
//
// The handoff keeps only the newest Config and never blocks its one sender.
func TestOfferConfigNewestWins(t *testing.T) {
	offerConfig(nil, &Config{}) // no watcher: takes nothing, no panic
	sink := make(chan *Config, 1)
	older, newer := &Config{}, &Config{}
	offerConfig(sink, older)
	offerConfig(sink, newer) // a full slot must not block the actor
	if got := <-sink; got != newer {
		t.Fatalf("handoff kept an older Config: got %p, want the newest %p", got, newer)
	}
	select {
	case extra := <-sink:
		t.Fatalf("handoff held a second Config %p", extra)
	default:
	}
}

// CRC: crc-DB.md | Test: test-WatchConfig.md | R3865, R3866
//
// An install on the actor offers the installed Config to a subscribed watch loop.
func TestInstallOffersConfigToWatchLoop(t *testing.T) {
	db := encodingDB(t)
	sink := make(chan *Config, 1)
	if err := SyncVoid(db, func(db *DB) error { db.configSink = sink; return nil }); err != nil {
		t.Fatal(err)
	}
	installed, err := Sync(db, func(db *DB) (*Config, error) {
		if err := db.MutateConfig(func(*Config) error { return nil }); err != nil {
			return nil, err
		}
		return db.Config(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-sink:
		if got != installed {
			t.Fatalf("watch loop was offered %p, but %p was installed", got, installed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("an install offered nothing to the watch loop")
	}
}

// CRC: crc-Server.md | Test: test-WatchConfig.md | R3867, R3868
//
// The watch loop classifies against its own copy, and taking a new copy
// clears the negative cache built under the old one.
func TestWatchLoopClassifiesAgainstItsOwnConfig(t *testing.T) {
	root := t.TempDir()
	srcA, srcB := filepath.Join(root, "a"), filepath.Join(root, "b")
	fileB := filepath.Join(srcB, "note.md")
	for _, d := range []string{srcA, srcB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(fileB, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	onlyA := &Config{Sources: []Source{{Dir: srcA}}, DefaultInclude: []string{"*.md"}}
	withB := &Config{Sources: []Source{{Dir: srcA}, {Dir: srcB}}, DefaultInclude: []string{"*.md"}}

	// The DB already runs withB; the watch loop still holds onlyA.
	srv := &Server{
		db:           &DB{cfg: fixedConfig(withB), matcher: &Matcher{}},
		watchConfig:  onlyA,
		ignoredPaths: make(map[string]struct{}),
	}
	if got := srv.classifyEvent(fileB); got != eventIgnore {
		t.Fatalf("classifyEvent under the loop's old copy = %v, want eventIgnore: it read the DB's Config", got)
	}
	if _, cached := srv.ignoredPaths[fileB]; !cached {
		t.Fatal("setup: the rejected path should be in the negative cache")
	}

	srv.takeConfig(withB)
	if srv.watchConfig != withB {
		t.Fatal("takeConfig did not replace the watch loop's copy")
	}
	if got := srv.classifyEvent(fileB); got != eventIndex {
		t.Fatalf("after takeConfig, classifyEvent = %v, want eventIndex: the negative cache outlived its Config", got)
	}
}

// CRC: crc-Server.md | Test: test-WatchConfig.md | R3866
//
// startWatching subscribes the watch loop to installs and takes its first copy
// in the same actor turn.
func TestStartWatchingSubscribesToInstalls(t *testing.T) {
	db := encodingDB(t)
	srv := &Server{db: db}
	srv.startWatching()
	if srv.watcher == nil {
		t.Fatal("startWatching made no watcher")
	}
	t.Cleanup(func() { srv.watcher.Close() }) // runs before encodingDB's Close
	sink, first := srv.configHandoff, srv.watchConfig
	subscribed, err := Sync(db, func(db *DB) (bool, error) {
		return db.configSink == sink && db.Config() == first, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if sink == nil || !subscribed {
		t.Fatal("the watch loop is not subscribed to installs, or its first copy is not the DB's Config")
	}
}

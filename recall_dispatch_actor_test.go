package ark

// CRC: crc-RecallAgentBuilder.md | Seq: seq-recall-agent.md | Test: test-FileListing.md

import (
	"testing"
	"time"
)

// CRC: crc-RecallAgentBuilder.md | Test: test-FileListing.md | R4038
// The secretary's dispatch lookups run on every pass of `next`'s loop, so each
// must find its work without a DB actor turn. The test holds the actor busy
// and requires all three to return, and to find the doc waiting for them.
func TestDispatchLookupsTakeNoActorTurn(t *testing.T) {
	w := newRoutingWatcher(t, &fakeLuhmannHub{owner: "L"})
	db := w.db
	const sess = "sess-A"
	subscribeTag(t, db, "ark-recall-result", sess)
	subscribeTag(t, db, "ark-bloodhound-result", sess)
	writeCuration(t, db, sess, 3, sess)
	for path, body := range map[string]string{
		bloodhoundTaskPrefix + sess + "-5": "task\n",
		bloodhoundCLIPrefix + "77":         "@ark-secretary-work: " + sess + "\nhunt\n",
	} {
		if err := SyncVoid(db, func(db *DB) error {
			_, e := db.AddTmpFile(path, "markdown", []byte(body))
			return e
		}); err != nil {
			t.Fatalf("AddTmpFile(%s): %v", path, err)
		}
	}

	// Hold the DB actor until the lookups are done.
	entered, release := make(chan struct{}), make(chan struct{})
	go SyncVoid(db, func(*DB) error { close(entered); <-release; return nil })
	<-entered
	defer close(release)

	b := NewRecallAgentBuilder(db)
	for name, lookup := range map[string]func() bool{
		"lowestPendingCuration":   func() bool { _, _, _, ok := b.lowestPendingCuration(sess); return ok },
		"lowestPendingBloodhound": func() bool { _, _, _, ok := b.lowestPendingBloodhound(sess); return ok },
		"lowestPendingCLIHunt":    func() bool { _, ok := b.lowestPendingCLIHunt(sess); return ok },
	} {
		found := make(chan bool, 1)
		go func() { found <- lookup() }()
		select {
		case ok := <-found:
			if !ok {
				t.Errorf("%s found no pending doc", name)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s waited on the busy DB actor: dispatch must list tmp:// docs without an actor turn (R4038)", name)
		}
	}
}

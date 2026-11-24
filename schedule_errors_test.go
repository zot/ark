package ark

// CRC: crc-ScheduleErrors.md | Test: test-ScheduleErrors.md | R3712, R3713, R3716-R3723, R3726, R3727

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// TestScheduleParseError judges one-shot and recurring values.
// Test: test-ScheduleErrors.md | R3716, R3717
func TestScheduleParseError(t *testing.T) {
	for _, v := range []string{"2026-12-25", "every monday at 5pm", "every monday until 2026-01-01"} {
		if err := ScheduleParseError(v, time.Local); err != nil {
			t.Errorf("ScheduleParseError(%q) = %v, want nil", v, err)
		}
	}
	for _, v := range []string{"2026-13-45", "every 4th thursday of novembr", "every monday at noonish", "every 30th of february"} {
		if err := ScheduleParseError(v, time.Local); err == nil {
			t.Errorf("ScheduleParseError(%q) = nil, want an error", v)
		}
	}
}

// TestScheduleErrorValueAndKey pins the entry format and its date-free key.
// Test: test-ScheduleErrors.md | R3718
func TestScheduleErrorValueAndKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	path := filepath.Join(home, "notes", "h.md")
	f := scheduleFailure{Tag: "thanksgiving", Value: "every 4th thursday of novembr"}
	rest := filepath.Join("~", "notes", "h.md") + ` @thanksgiving: could not parse "every 4th thursday of novembr"`
	if got := scheduleErrorValue("2026-10-30", path, f); got != "schedule-parsing 2026-10-30 "+rest {
		t.Errorf("value = %q", got)
	}
	if got := scheduleErrorRest(path, f); got != rest {
		t.Errorf("rest = %q", got)
	}
}

// storeWith returns an in-memory store holding values, in one file.
func storeWith(t *testing.T, values ...string) *ErrorStore {
	t.Helper()
	s, err := LoadErrorStore(filepath.Join(t.TempDir(), "errors"))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range values {
		if err := s.Add(v); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func storeValues(s *ErrorStore) []string {
	vs := entryValues(s.Entries())
	sort.Strings(vs)
	return vs
}

// TestReconcileErrorEntries: add missing, remove stale, leave matches with
// their dates, touch neither unrecorded paths nor other subsystems.
// Test: test-ScheduleErrors.md | R3712, R3713, R3721, R3723
func TestReconcileErrorEntries(t *testing.T) {
	a, b := "/notes/a.md", "/notes/b.md"
	match := scheduleFailure{Tag: "dentist", Value: "2026-13-45"}
	stale := scheduleFailure{Tag: "old", Value: "every blursday"}
	fresh := scheduleFailure{Tag: "retro", Value: "every 4th thursday of novembr"}
	other := "other-subsystem 2020-01-01 " + scheduleErrorRest(a, match)
	s := storeWith(t,
		scheduleErrorValue("2020-01-01", a, match),
		scheduleErrorValue("2020-01-01", a, stale),
		scheduleErrorValue("2020-01-01", b, stale),
		other)
	if err := reconcileErrorEntries(s, map[string]pathRecord{a: {failures: []scheduleFailure{match, fresh}}}, "2026-10-30"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		scheduleErrorValue("2020-01-01", a, match),
		scheduleErrorValue("2026-10-30", a, fresh),
		scheduleErrorValue("2020-01-01", b, stale),
		other,
	}
	sort.Strings(want)
	if got := storeValues(s); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("entries =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestReconcileEmptyRecordClears: a fixed value removes its entry.
// Test: test-ScheduleErrors.md | R3719, R3721
func TestReconcileEmptyRecordClears(t *testing.T) {
	s := storeWith(t, scheduleErrorValue("2020-01-01", "/notes/a.md", scheduleFailure{Tag: "x", Value: "2026-13-45"}))
	if err := reconcileErrorEntries(s, map[string]pathRecord{"/notes/a.md": {}}, "2026-10-30"); err != nil {
		t.Fatal(err)
	}
	if len(s.Entries()) != 0 {
		t.Errorf("entries = %q, want none", storeValues(s))
	}
}

// TestRecordFiltersEmptyThroughStore: an empty record is kept only for a path
// with entries; any kept record sets pending.
// Test: test-ScheduleErrors.md | R3719, R3720, R3726
func TestRecordFiltersEmptyThroughStore(t *testing.T) {
	var se scheduleErrors
	se.store = storeWith(t, scheduleErrorValue("2020-01-01", "/n/a.md", scheduleFailure{Tag: "x", Value: "2026-13-45"}))
	if se.record("", "/n/b.md", nil, false) || se.pending {
		t.Fatal("empty record for a path without entries must be dropped")
	}
	if !se.record("", "/n/a.md", nil, false) || !se.pending {
		t.Fatal("empty record for a path with entries must be kept and set pending")
	}
	if !se.record("", "/n/c.md", []scheduleFailure{{Tag: "y", Value: "bad"}}, false) {
		t.Fatal("a record with failures must be kept")
	}
}

// TestAppendNeverClears: an append sees only its new chunks, so its record adds
// entries and removes none, and merges into a waiting record.
// Test: test-ScheduleErrors.md | R3727
func TestAppendNeverClears(t *testing.T) {
	old := scheduleFailure{Tag: "dentist", Value: "2026-13-45"}
	added := scheduleFailure{Tag: "retro", Value: "every blursday"}
	var se scheduleErrors
	se.store = storeWith(t, scheduleErrorValue("2020-01-01", "/n/a.md", old))
	if se.record("", "/n/a.md", nil, true) {
		t.Fatal("an empty partial record says nothing and must be dropped")
	}
	if !se.record("", "/n/a.md", []scheduleFailure{added}, true) {
		t.Fatal("a partial record with failures must be kept")
	}
	if err := reconcileErrorEntries(se.store, se.failures, "2026-10-30"); err != nil {
		t.Fatal(err)
	}
	want := []string{scheduleErrorValue("2020-01-01", "/n/a.md", old), scheduleErrorValue("2026-10-30", "/n/a.md", added)}
	sort.Strings(want)
	if got := storeValues(se.store); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("entries = %q, want %q", got, want)
	}

	// A partial record merges into a waiting whole one and keeps it whole.
	se = scheduleErrors{store: storeWith(t)}
	se.record("", "/n/b.md", []scheduleFailure{old}, false)
	se.record("", "/n/b.md", []scheduleFailure{added}, true)
	rec := se.failures["/n/b.md"]
	if rec.partial || len(rec.failures) != 2 {
		t.Errorf("merged record = %+v, want whole with both failures", rec)
	}
}

// TestErrorPassStartsWhenIdleAndHolds: the pass starts only when idle, once,
// and running holds writeIdle false.
// Test: test-ScheduleErrors.md | R3720, R3722
func TestErrorPassStartsWhenIdleAndHolds(t *testing.T) {
	db := &DB{}
	db.scheduleErrors.pending = true
	db.writeQueue = append(db.writeQueue, nil)
	if _, ok := db.scheduleErrors.take(db.writeIdle()); ok {
		t.Fatal("a pass must not start while a write is queued")
	}
	db.writeQueue = nil
	if _, ok := db.scheduleErrors.take(db.writeIdle()); !ok {
		t.Fatal("an idle DB with a pending record must start a pass")
	}
	if db.scheduleErrors.pending || !db.scheduleErrors.running {
		t.Error("starting a pass clears pending and sets running")
	}
	if db.writeIdle() {
		t.Error("writeIdle must be false while the pass runs")
	}
	db.scheduleErrors.pending = true
	if _, ok := db.scheduleErrors.take(true); ok {
		t.Error("a second pass must not start while one runs")
	}
}

// TestWriteDateIndexAppendIsPartial drives the real writeDateIndex through a
// live DB actor: an append that finds no failures must not clear a file's
// entry, while a whole store that finds none does. A past-the-list probe found
// the whole/partial direction at this call untested (2026-10-30).
// Test: test-ScheduleErrors.md | R3719, R3727
func TestWriteDateIndexAppendIsPartial(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notes", "h.md")
	for _, tc := range []struct {
		whole bool
		left  int
	}{{false, 1}, {true, 0}} {
		db := &DB{dbPath: dir, svc: newChanSvc(16)}
		db.svc.start()
		db.scheduleErrors.store = storeWith(t, scheduleErrorValue("2020-01-01", path, scheduleFailure{Tag: "dentist", Value: "2026-13-45"}))
		cfg := &Config{dbPath: dir, Schedule: ScheduleConfig{Tag: map[string]ScheduleTagConfig{"dentist": {}}}}
		idx := &Indexer{scheduler: &EventScheduler{}, cfg: fixedConfig(cfg), db: db}
		idx.writeDateIndex(path, []TagValue{{Tag: "dentist", Value: "2026-12-15"}}, tc.whole)
		left, _ := Sync(db, func(db *DB) (int, error) { return len(db.scheduleErrors.store.Entries()), nil })
		if left != tc.left {
			t.Errorf("whole=%v: %d entries left, want %d", tc.whole, left, tc.left)
		}
		_ = SyncVoid(db, func(*DB) error { return nil }) // let a pass's write-back finish posting
		db.svc.stop()
	}
}

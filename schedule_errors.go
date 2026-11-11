package ark

// Schedule parse errors: a schedule tag value that does not parse never fires,
// so it is recorded as an error entry owned by schedule-parsing. Indexing
// records each stored file's failures on the DB actor; one error pass runs when
// writes go idle and reconciles the entries against those records.
// CRC: crc-ScheduleErrors.md | Seq: seq-schedule-errors.md

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const scheduleErrorSubsystem = "schedule-parsing"

// errUnreadableRecurrence is the reason for a recurring value ComputeNext
// cannot place anywhere: the grammar does not read it, or it never occurs.
var errUnreadableRecurrence = errors.New("not a recurrence rule ark can read, or one that never occurs")

// scheduleFailure is one schedule tag value that does not parse.
type scheduleFailure struct {
	Tag, Value, Reason string
}

// pathRecord is one path's latest failures. A partial record came from an
// append, which sees only the appended content: it adds error files and never
// clears one. R3727
type pathRecord struct {
	failures []scheduleFailure
	partial  bool
}

// scheduleErrors is the DB actor's schedule-error state. Every field is read
// and written only on the DB actor, so none needs a lock.
// CRC: crc-ScheduleErrors.md | R3719, R3720, R3722, R3726
type scheduleErrors struct {
	failures map[string]pathRecord // latest record per stored path; emptied by each pass
	pending  bool                  // a record arrived since the last pass started
	running  bool                  // a pass's writes are in flight; holds writeIdle false
	store    *ErrorStore           // the error-file cache; nil until first use
}

// errorStore returns the error-file cache, loading it on first use. R3731
func (se *scheduleErrors) errorStore(dir string) *ErrorStore {
	if se.store == nil {
		store, err := LoadErrorStore(dir)
		if err != nil {
			log.Printf("schedule errors: load %s: %v", dir, err)
		}
		se.store = store
	}
	return se.store
}

// ScheduleParseError reports why a schedule tag value cannot be scheduled, or
// nil. A recurring value is an error when, bounds stripped, it has no
// occurrence from now at all; a bounded rule whose end has passed is finished,
// not an error. A one-shot value is an error when ParseDateValue rejects it.
// CRC: crc-ScheduleErrors.md | R3716, R3717
func ScheduleParseError(value string, loc *time.Location) error {
	if IsRecurringSpec(value) {
		_, _, spec := ExtractBounds(value, loc)
		if ComputeNext(spec, time.Now().In(loc), time.Time{}).IsZero() {
			return errUnreadableRecurrence
		}
		return nil
	}
	_, err := ParseDateValue(value, "", loc)
	return err
}

// tildePath writes path with ~ for the home directory.
func tildePath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if rel, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return filepath.Join("~", rel)
	}
	return path
}

// scheduleErrorRestPrefix is how the rest of every entry naming path starts;
// the trailing " @" keeps notes.md from matching notes.md.bak.
func scheduleErrorRestPrefix(path string) string { return tildePath(path) + " @" }

// scheduleErrorRest is an entry's rest: the path, the tag and the failing value.
func scheduleErrorRest(path string, f scheduleFailure) string {
	return fmt.Sprintf("%s%s: could not parse %q", scheduleErrorRestPrefix(path), f.Tag, f.Value)
}

// scheduleErrorValue is the @ark-error: value recording one failure first seen
// on date. CRC: crc-ScheduleErrors.md | R3718
func scheduleErrorValue(date, path string, f scheduleFailure) string {
	return scheduleErrorSubsystem + " " + date + " " + scheduleErrorRest(path, f)
}

// record keeps a stored file's failures. A whole record replaces any earlier
// one for the path; an empty whole record is kept only when path has error
// files, so a fixed value clears its error and an ordinary file costs nothing.
// A partial record (an append) is merged into the earlier one and keeps its
// wholeness; an empty partial record says nothing and is dropped. Reports
// whether it kept the record.
// CRC: crc-ScheduleErrors.md | R3719, R3720, R3726, R3727
func (se *scheduleErrors) record(dir, path string, fs []scheduleFailure, partial bool) bool {
	if len(fs) == 0 && (partial || !se.errorStore(dir).HasEntry(scheduleErrorSubsystem, scheduleErrorRestPrefix(path))) {
		return false
	}
	if se.failures == nil {
		se.failures = map[string]pathRecord{}
	}
	rec := pathRecord{failures: fs, partial: partial}
	if prev, ok := se.failures[path]; ok && partial {
		rec = pathRecord{failures: append(append([]scheduleFailure(nil), prev.failures...), fs...), partial: prev.partial}
	}
	se.failures[path] = rec
	se.pending = true
	return true
}

// take starts a pass when one is due and none is running: it clears pending,
// hands over the records and sets running. idle is the DB's writeIdle.
// CRC: crc-ScheduleErrors.md | R3720, R3722
func (se *scheduleErrors) take(idle bool) (map[string]pathRecord, bool) {
	if !se.pending || se.running || !idle {
		return nil, false
	}
	records := se.failures
	se.failures = nil
	se.pending = false
	se.running = true
	return records, true
}

// recordScheduleFailures is the DB actor's side of a store: it records the
// file's failures and starts a pass if writes are already idle.
// CRC: crc-ScheduleErrors.md | Seq: seq-schedule-errors.md#1.4 | R3719, R3720, R3727
func (db *DB) recordScheduleFailures(path string, fs []scheduleFailure, partial bool) {
	if db.scheduleErrors.record(ErrorDir(db.dbPath), path, fs, partial) {
		db.maybeStartErrorPass()
	}
}

// postScheduleFailures hands a stored or removed file's failures to the DB
// actor. Called from the write goroutine during a store, so the record reaches
// the actor ahead of the store's completion closure. No-op without an actor.
// CRC: crc-ScheduleErrors.md | Seq: seq-schedule-errors.md#1.2 | R3719
func (db *DB) postScheduleFailures(path string, fs []scheduleFailure, partial bool) {
	if db == nil || db.svc == nil {
		return
	}
	svc(db.svc, func() { db.recordScheduleFailures(path, fs, partial) })
}

// postErrorFileChanged hands the DB actor an error file indexing saw change:
// its content, or that it is gone. Read in the write goroutine, off the actor.
// CRC: crc-ScheduleErrors.md | Seq: seq-schedule-errors.md#1.3 | R3732
func (db *DB) postErrorFileChanged(path, content string, exists bool) {
	if db == nil || db.svc == nil {
		return
	}
	svc(db.svc, func() {
		db.scheduleErrors.errorStore(ErrorDir(db.dbPath)).Reload(path, content, exists)
	})
}

// isErrorFile reports whether path lies in the error directory.
func isErrorFile(dbPath, path string) bool {
	return strings.HasPrefix(path, ErrorDir(dbPath)+string(filepath.Separator))
}

// maybeStartErrorPass runs on the DB actor from checkWriteIdle and after a
// record: when writes are idle and a record is pending, it reconciles the
// error-file cache against the records, on the actor, and writes the changed
// files through off it. While the writes run it holds writeIdle false, so passes
// never overlap; the watcher indexes the files.
// CRC: crc-ScheduleErrors.md | Seq: seq-schedule-errors.md#2.2, seq-schedule-errors.md#2.3, seq-schedule-errors.md#3.3 | R3720, R3721, R3722
func (db *DB) maybeStartErrorPass() {
	if db.Closing() {
		return // R3869: no new pass once closing
	}
	se := &db.scheduleErrors
	records, ok := se.take(db.writeIdle())
	if !ok {
		return
	}
	dir := ErrorDir(db.dbPath)
	store := se.errorStore(dir)
	if err := reconcileErrorEntries(store, records, time.Now().Format(errorDateLayout)); err != nil {
		log.Printf("schedule errors: %v", err)
	}
	writes := store.Flush()
	if len(writes) == 0 {
		se.running = false
		return
	}
	db.spawn(workerErrorPass, func() { // R3870
		if err := applyErrorWrites(dir, writes); err != nil {
			log.Printf("schedule errors: %v", err)
		}
		svc(db.svc, func() {
			se.running = false
			db.checkWriteIdle()
		})
	})
}

// reconcileErrorEntries makes the schedule-parsing entries in store match
// records: for each recorded path, an entry dated today for each failure whose
// key no entry has, no entry for a failure that is gone (none removed on a
// partial record), and a matching entry left alone with its first-seen date.
// Entries naming unrecorded paths, and other subsystems' entries, are untouched.
// CRC: crc-ScheduleErrors.md | Seq: seq-schedule-errors.md#2.2 | R3713, R3721, R3723, R3727
func reconcileErrorEntries(store *ErrorStore, records map[string]pathRecord, today string) error {
	paths := make([]string, 0, len(records))
	for path := range records {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	var errs []error
	for _, path := range paths {
		rec := records[path]
		wanted := map[string]bool{}
		for _, f := range rec.failures {
			wanted[scheduleErrorRest(path, f)] = true
		}
		prefix := scheduleErrorRestPrefix(path)
		var stale []string
		for _, e := range store.Entries() {
			if e.Subsystem() != scheduleErrorSubsystem || !strings.HasPrefix(e.Rest(), prefix) {
				continue
			}
			if wanted[e.Rest()] {
				delete(wanted, e.Rest()) // a later duplicate is no longer wanted
				continue
			}
			if !rec.partial {
				stale = append(stale, e.Value())
			}
		}
		for _, v := range stale {
			if err := store.Remove(v); err != nil {
				errs = append(errs, err)
			}
		}
		rests := make([]string, 0, len(wanted))
		for rest := range wanted {
			rests = append(rests, rest)
		}
		sort.Strings(rests)
		for _, rest := range rests {
			if err := store.Add(scheduleErrorSubsystem + " " + today + " " + rest); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

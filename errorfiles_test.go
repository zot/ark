package ark

// CRC: crc-ErrorFiles.md | Test: test-ScheduleErrors.md | R3710-R3713, R3728-R3732

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleErrorFile = "# ark errors\n\nIntro paragraph.\n\nA note a person wrote.\n\n" +
	"@ark-error: schedule-parsing 2026-10-01 ~/a.md @x: could not parse \"1\"\n\n" +
	"@ark-error: oops\n\n" +
	"@ark-error: other-sub 2026-10-02 ~/b.md something\n\n" +
	"```\n@ark-error: fenced 2026-10-03 not an entry\n```\n"

func entryValues(es []*ErrorEntry) []string {
	var vs []string
	for _, e := range es {
		vs = append(vs, e.Value())
	}
	return vs
}

// TestParseErrorFile: entries are stencilled nodes, misfits are reported, a
// fenced line is no entry, and the file round-trips.
// Test: test-ScheduleErrors.md | R3711, R3729
func TestParseErrorFile(t *testing.T) {
	f := ParseErrorFile("errors-1.md", sampleErrorFile)
	es := f.Entries()
	if len(es) != 2 {
		t.Fatalf("entries = %q, want 2", entryValues(es))
	}
	if es[0].Subsystem() != "schedule-parsing" || es[0].Date() != "2026-10-01" || es[0].Rest() != `~/a.md @x: could not parse "1"` {
		t.Errorf("first entry fields = %q %q %q", es[0].Subsystem(), es[0].Date(), es[0].Rest())
	}
	if es[1].Key() != "other-sub ~/b.md something" {
		t.Errorf("second key = %q", es[1].Key())
	}
	if len(f.Unread()) != 1 || f.Unread()[0] != 9 {
		t.Errorf("unread = %v, want [9] (the oops line)", f.Unread())
	}
	if got, _ := f.Render(); got != sampleErrorFile {
		t.Errorf("render does not round-trip:\n%q", got)
	}
}

// TestErrorFileAddRemoveInPlace: edits touch only the entry and read back.
// Test: test-ScheduleErrors.md | R3710, R3713, R3729, R3730
func TestErrorFileAddRemoveInPlace(t *testing.T) {
	f := ParseErrorFile("errors-1.md", sampleErrorFile)
	added := "schedule-parsing 2026-10-30 ~/c.md @y: could not parse \"2\""
	if err := f.Add(added); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.Render(); got != sampleErrorFile+"\n@ark-error: "+added+"\n" {
		t.Errorf("after Add:\n%q", got)
	}
	if err := f.Remove(f.Entries()[0].Value()); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(sampleErrorFile, "@ark-error: schedule-parsing 2026-10-01 ~/a.md @x: could not parse \"1\"\n\n", "", 1) +
		"\n@ark-error: " + added + "\n"
	if got, _ := f.Render(); got != want {
		t.Errorf("after Remove:\n%q\nwant\n%q", got, want)
	}
	if vs := entryValues(f.Entries()); len(vs) != 2 || !strings.HasPrefix(vs[0], "other-sub") || vs[1] != added {
		t.Errorf("entries after Remove = %q", vs)
	}
}

// TestErrorStoreFillsAndDeletes: capacity, new files from the header, empty
// files deleted, and a reload of what was written.
// Test: test-ScheduleErrors.md | R3728, R3731
func TestErrorStoreFillsAndDeletes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "errors")
	s, err := LoadErrorStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.capacity = 2
	for _, v := range []string{"sub 2026-10-30 one", "sub 2026-10-30 two", "sub 2026-10-30 three"} {
		if err := s.Add(v); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyErrorWrites(dir, s.Flush()); err != nil {
		t.Fatal(err)
	}
	one, _ := os.ReadFile(filepath.Join(dir, "errors-1.md"))
	two, _ := os.ReadFile(filepath.Join(dir, "errors-2.md"))
	if !strings.HasPrefix(string(one), errorFileHeader) || strings.Count(string(one), "@ark-error:") != 2 {
		t.Errorf("errors-1.md = %q", one)
	}
	if strings.Count(string(two), "@ark-error:") != 1 {
		t.Errorf("errors-2.md = %q", two)
	}
	for _, v := range []string{"sub 2026-10-30 one", "sub 2026-10-30 two"} {
		if err := s.Remove(v); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyErrorWrites(dir, s.Flush()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "errors-1.md")); !os.IsNotExist(err) {
		t.Errorf("emptied errors-1.md should be deleted, stat err = %v", err)
	}
	again, err := LoadErrorStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if vs := entryValues(again.Entries()); len(vs) != 1 || vs[0] != "sub 2026-10-30 three" {
		t.Errorf("reloaded entries = %q", vs)
	}
}

// TestErrorStoreRecognizesOwnWrites: reloading what the store wrote changes
// nothing; a hand edit is re-read.
// Test: test-ScheduleErrors.md | R3732
func TestErrorStoreRecognizesOwnWrites(t *testing.T) {
	dir := t.TempDir()
	s, _ := LoadErrorStore(dir)
	_ = s.Add("sub 2026-10-30 one")
	_ = s.Add("sub 2026-10-30 two")
	writes := s.Flush()
	if len(writes) != 1 {
		t.Fatalf("writes = %d, want 1", len(writes))
	}
	if s.Reload(writes[0].Path, writes[0].Content, true) {
		t.Error("reloading the store's own write must change nothing")
	}
	edited := strings.Replace(writes[0].Content, "@ark-error: sub 2026-10-30 one\n\n", "", 1)
	if !s.Reload(writes[0].Path, edited, true) {
		t.Fatal("a hand edit must be re-read")
	}
	if s.HasEntry("sub", "one") {
		t.Error("the entry removed by hand must be gone from the store")
	}
	if !s.Reload(writes[0].Path, "", false) || len(s.Entries()) != 0 {
		t.Error("a deleted file must leave the store")
	}
}

// TestErrorStoreKeepsHandWrittenText: a file whose last entry goes is kept
// when a person wrote something in it. Test: test-ScheduleErrors.md | R3728
func TestErrorStoreKeepsHandWrittenText(t *testing.T) {
	dir := t.TempDir()
	s, _ := LoadErrorStore(dir)
	_ = s.Add("sub 2026-10-30 one")
	writes := s.Flush()
	path := writes[0].Path
	s.Reload(path, writes[0].Content+"\nMy note.\n", true)
	if err := s.Remove("sub 2026-10-30 one"); err != nil {
		t.Fatal(err)
	}
	writes = s.Flush()
	if len(writes) != 1 || writes[0].Delete || !strings.Contains(writes[0].Content, "My note.") {
		t.Errorf("writes = %+v, want the file kept with the note", writes)
	}
}

// TestErrorFileCollapsesToHeader: removing every entry, in any order, leaves
// the header and one empty line, which Flush treats as header-only.
// Test: test-ScheduleErrors.md | R3713, R3728
func TestErrorFileCollapsesToHeader(t *testing.T) {
	for _, order := range [][]string{{"sub 2026-10-30 one", "sub 2026-10-30 two"}, {"sub 2026-10-30 two", "sub 2026-10-30 one"}} {
		f := ParseErrorFile("errors-1.md", errorFileHeader)
		for _, v := range []string{"sub 2026-10-30 one", "sub 2026-10-30 two"} {
			if err := f.Add(v); err != nil {
				t.Fatal(err)
			}
		}
		for _, v := range order {
			if err := f.Remove(v); err != nil {
				t.Fatal(err)
			}
		}
		if got, _ := f.Render(); got != errorFileHeader+"\n" {
			t.Errorf("removing %q left %q, want the header and one empty line", order, got)
		}
	}
}

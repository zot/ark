package ark

import (
	"strings"
	"testing"
)

// CRC: crc-RecallWatcher.md | Test: test-ClueMention.md | R3879, R3880
//
// The escape round-trips any clue, and the escaped clue yields no tag.
func TestClueEscapeRoundTripsAndPlantsNoTag(t *testing.T) {
	clues := []string{
		"Which @pattern: tag values do we use?",
		"@topic: at the start of the clue",
		"two lines\n@line: starts the second",
		"tab\t@tabbed: value",
		"already escaped \\@x: y",
		"two backslashes \\\\@z: w",
		"mail me at a@b.c, not a tag",
		"`@code:` and \"@quoted:\" are mentions already",
		"trailing backslash \\",
	}
	for _, c := range clues {
		esc := escapeClueTags(c)
		if back := unescapeClueTags(esc); back != c {
			t.Errorf("round trip changed the clue:\n  in:  %q\n  out: %q", c, back)
		}
		if vals := ExtractTagValues([]byte(esc), "markdown"); len(vals) > 0 {
			t.Errorf("escaped clue %q still yields tags %v", esc, vals)
		}
	}
}

// CRC: crc-RecallAgentBuilder.md | Test: test-ClueMention.md | R3879
//
// The task doc and a finding's header carry the clue without planting it as a
// tag, and keep the head tags they route by.
func TestTaskDocAndFindingHeaderPlantNoClueTag(t *testing.T) {
	clue := "Which @pattern: tag values do we use?"
	docs := map[string]string{
		"task doc":       buildSearchTask("sess", "c1", "", bloodhoundReq{payload: "depth: lookup\n\n" + clue}),
		"finding header": bloodhoundFindingHeader("sess", clue),
	}
	heads := map[string]string{"task doc": "ark-secretary-work", "finding header": "ark-bloodhound-result"}
	for name, doc := range docs {
		tags := map[string]bool{}
		for _, v := range ExtractTagValues([]byte(doc), "markdown") {
			tags[v.Tag] = true
		}
		if tags["pattern"] {
			t.Errorf("the %s planted the clue's @pattern: as a tag", name)
		}
		if !tags[heads[name]] {
			t.Errorf("the %s lost its @%s head tag", name, heads[name])
		}
		if !strings.Contains(doc, "Which \\@pattern:") {
			t.Errorf("the %s does not carry the clue escaped: %q", name, doc)
		}
	}
}

// CRC: crc-RecallWatcher.md | Test: test-ClueMention.md | R3880
//
// A request doc written with the clue escaped reads back as the clue the
// caller wrote, so the seed and the task never see the escape.
func TestRequestDocReadsBackTheClueAsWritten(t *testing.T) {
	db := encodingDB(t)
	w := &RecallWatcher{db: db}
	payload := "depth: lookup\n\nWhich @pattern: tag values, and \\@why?"
	path := bloodhoundCLIPrefix + "probe"
	body := "@" + bloodhoundCLIRequestTag + ": probe\n\n" + escapeClueTags(payload) + "\n"
	if err := SyncVoid(db, func(db *DB) error {
		_, err := db.AddTmpFile(path, "markdown", []byte(body))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	got, err := w.readCLIRequestPayload(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimRight(got, "\n") != payload {
		t.Fatalf("request doc read back as %q, want the clue as written %q", got, payload)
	}
}

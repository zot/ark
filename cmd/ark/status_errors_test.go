package main

// CRC: crc-CLI.md | Test: test-ScheduleErrors.md | R3715, R3725

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// TestScheduleParseReportsErrors: an unreadable rule is an error with a
// reason, never "past end bound". Test: test-ScheduleErrors.md | R3725
func TestScheduleParseReportsErrors(t *testing.T) {
	out, err := scheduleParseResult("every 4th thursday of novembr", time.Local)
	if err == nil || strings.Contains(out, "past end bound") {
		t.Errorf("out %q, err %v; want an error and no end-bound claim", out, err)
	}
	if out, err := scheduleParseResult("every 4th thursday of november", time.Local); err != nil || !strings.Contains(out, "next:") {
		t.Errorf("good rule: out %q, err %v", out, err)
	}
}

// TestPrintErrorFiles: a count and one line per value; nothing for none.
// Test: test-ScheduleErrors.md | R3715
func TestPrintErrorFiles(t *testing.T) {
	var b bytes.Buffer
	printErrorFiles(&b, []string{"schedule-parsing ~/a.md @x: could not parse \"1\"", "other y"})
	want := "errors: 2\n  schedule-parsing ~/a.md @x: could not parse \"1\"\n  other y\n"
	if b.String() != want {
		t.Errorf("got %q\nwant %q", b.String(), want)
	}
	b.Reset()
	printErrorFiles(&b, nil)
	if b.Len() != 0 {
		t.Errorf("no files should print nothing, got %q", b.String())
	}
}

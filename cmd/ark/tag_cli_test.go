package main

import (
	"testing"

	"github.com/zot/ark"
)

// CRC: crc-CLITree.md | Test: test-RelatedTags.md | R3895
func TestFormatRelatedTags(t *testing.T) {
	got := formatRelatedTags([]ark.TagMatch{
		{Tag: "topic", Value: "theology", Count: 2, Score: 0.88},
		{Tag: "pattern", Value: "baton", Count: 1, Score: 0.61},
	})
	want := "- @topic: theology (0.88, 2 values)\n- @pattern: baton (0.61)\n"
	if got != want {
		t.Errorf("formatRelatedTags =\n%s\nwant\n%s", got, want)
	}
}

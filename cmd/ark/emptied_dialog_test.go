//go:build linux

package main

// CRC: crc-CLI.md | Test: test-EmptiedSource.md | R3814

import (
	"slices"
	"strings"
	"testing"

	"github.com/zot/ark"
)

// TestEmptiedDialogCommand: both tools are asked with the three labels.
func TestEmptiedDialogCommand(t *testing.T) {
	src := ark.EmptiedSource{Dir: "/mnt/music", Files: 7}
	for _, tool := range []string{toolZenity, toolKdialog} {
		cmd := strings.Join(emptiedDialogCommand(tool, src), "\x00")
		for _, want := range []string{labelDisable, labelRemove, labelQuit, "/mnt/music"} {
			if !strings.Contains(cmd, want) {
				t.Errorf("%s command lacks %q: %q", tool, want, strings.Split(cmd, "\x00"))
			}
		}
	}
	if args := emptiedDialogCommand(toolKdialog, src); !slices.Contains(args, "--yesnocancel") {
		t.Errorf("kdialog not asked --yesnocancel: %q", args)
	}
}

// TestEmptiedDialogChoice: each tool's exit codes and output map to the three
// answers.
func TestEmptiedDialogChoice(t *testing.T) {
	cases := []struct {
		tool string
		code int
		out  string
		want ark.EmptiedChoice
	}{
		{toolZenity, 0, "", ark.EmptiedDisable},
		{toolZenity, 1, "Remove\n", ark.EmptiedRemove},
		{toolZenity, 1, "", ark.EmptiedQuit},
		{toolZenity, 5, "", ark.EmptiedQuit},
		{toolKdialog, 0, "", ark.EmptiedDisable},
		{toolKdialog, 1, "", ark.EmptiedRemove},
		{toolKdialog, 2, "", ark.EmptiedQuit},
	}
	for _, c := range cases {
		if got := emptiedDialogChoice(c.tool, c.code, c.out); got != c.want {
			t.Errorf("%s exit %d %q: got %v, want %v", c.tool, c.code, c.out, got, c.want)
		}
	}
}

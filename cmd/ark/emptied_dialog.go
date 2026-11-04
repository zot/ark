package main

// CRC: crc-CLI.md | R3812, R3814
//
// The words of the emptied-source question, shared by every platform's dialog.

import (
	"fmt"

	"github.com/zot/ark"
)

const emptiedTitle = "ark: a source has no files"

// emptiedQuestion is the dialog's body; buttonHelp explains the buttons where
// they cannot be labeled (Windows' MessageBox).
func emptiedQuestion(src ark.EmptiedSource, buttonHelp bool) string {
	text := fmt.Sprintf("%s has %d indexed files, but none of them is on disk. Is its drive unplugged or not mounted?", src.Dir, src.Files)
	if buttonHelp {
		text += "\n\nYes = disable it (keep its settings)\nNo = remove it from ark.toml\nCancel = quit; mount it and start ark again"
	} else {
		text += "\n\nDisable keeps its settings in ark.toml. Remove drops it. Quit lets you mount it and start ark again."
	}
	return text
}

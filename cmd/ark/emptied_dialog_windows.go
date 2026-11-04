//go:build windows

package main

// CRC: crc-CLI.md | R3814
//
// The emptied-source question as a Yes/No/Cancel MessageBox, when anyone can
// see it. A task dialog would label the buttons but needs Common Controls v6,
// and so an application manifest ark.exe does not carry.

import (
	"golang.org/x/sys/windows"

	"github.com/zot/ark"
)

const idNo = 7 // IDNO; IDYES is idYes

// askEmptied returns the dialog for `ark serve`, or nil when no desktop is
// visible (ssh, a scheduled task), where a modal box would wait forever.
func askEmptied() func(ark.EmptiedSource) ark.EmptiedChoice {
	if !desktopVisible() {
		return nil
	}
	return func(src ark.EmptiedSource) ark.EmptiedChoice {
		text, err := windows.UTF16PtrFromString(emptiedQuestion(src, true))
		if err != nil {
			return ark.EmptiedQuit
		}
		caption, err := windows.UTF16PtrFromString(emptiedTitle)
		if err != nil {
			return ark.EmptiedQuit
		}
		ret, _ := windows.MessageBox(0, text, caption,
			windows.MB_YESNOCANCEL|windows.MB_ICONWARNING|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
		switch ret {
		case idYes:
			return ark.EmptiedDisable
		case idNo:
			return ark.EmptiedRemove
		}
		return ark.EmptiedQuit
	}
}

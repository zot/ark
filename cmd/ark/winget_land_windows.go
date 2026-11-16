//go:build windows

package main

// CRC: crc-WingetInstall.md | R3794
//
// The landing's two Windows calls: whether anyone can see a dialog, and the
// dialog itself. Both through user32 with x/sys/windows, so the binary stays
// CGO-free.

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procGetProcessWindowStation   = windows.NewLazySystemDLL("user32.dll").NewProc("GetProcessWindowStation")
	procGetUserObjectInformationW = windows.NewLazySystemDLL("user32.dll").NewProc("GetUserObjectInformationW")
)

const (
	uoiFlags   = 1 // UOI_FLAGS
	wsfVisible = 1 // WSF_VISIBLE
	idYes      = 6 // IDYES
)

// userObjectFlags is USEROBJECTFLAGS.
type userObjectFlags struct {
	Inherit  int32
	Reserved int32
	Flags    uint32
}

// desktopVisible reports whether this process's window station is the visible
// one. Under ssh or a scheduled task it is not, and a modal box there would
// wait forever for a click nobody can make. R3794, R3988
func desktopVisible() bool {
	station, _, _ := procGetProcessWindowStation.Call()
	if station == 0 {
		return false
	}
	var flags userObjectFlags
	var needed uint32
	ok, _, _ := procGetUserObjectInformationW.Call(station, uoiFlags,
		uintptr(unsafe.Pointer(&flags)), unsafe.Sizeof(flags), uintptr(unsafe.Pointer(&needed)))
	return ok != 0 && flags.Flags&wsfVisible != 0
}

// askLand shows the Yes/No box, in front of winget's terminal. R3794
func askLand() bool {
	text, err := windows.UTF16PtrFromString(landQuestion)
	if err != nil {
		return false
	}
	caption, err := windows.UTF16PtrFromString(landCaption)
	if err != nil {
		return false
	}
	ret, _ := windows.MessageBox(0, text, caption,
		windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	return ret == idYes
}

//go:build windows

package main

// CRC: crc-UIOpener.md | Seq: seq-ui-open.md#1.1 | R3985
//
// ark.exe is a console program, so the Start Menu shortcut gets a console
// window of its own. `ark ui` hides it and reports in a message box instead.

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	procGetConsoleProcessList = kernel32.NewProc("GetConsoleProcessList")
	procGetConsoleWindow      = kernel32.NewProc("GetConsoleWindow")
	procFreeConsole           = kernel32.NewProc("FreeConsole")
	procShowWindow            = windows.NewLazySystemDLL("user32.dll").NewProc("ShowWindow")
)

// hideOwnConsole hides and leaves this process's console when no other
// process is attached to it: started from a terminal, the terminal's shell
// shares it and it is left alone. R3985
func hideOwnConsole() bool {
	var pids [2]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	if n != 1 {
		return false
	}
	if hwnd, _, _ := procGetConsoleWindow.Call(); hwnd != 0 {
		procShowWindow.Call(hwnd, windows.SW_HIDE)
	}
	procFreeConsole.Call()
	return true
}

// alert shows msg in a message box, in front. R3985
func alert(msg string) {
	text, err := windows.UTF16PtrFromString(msg)
	if err != nil {
		return
	}
	caption, err := windows.UTF16PtrFromString(landCaption)
	if err != nil {
		return
	}
	windows.MessageBox(0, text, caption, windows.MB_OK|windows.MB_ICONINFORMATION|windows.MB_SETFOREGROUND)
}

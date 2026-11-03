//go:build !windows

package main

// CRC: crc-WingetInstall.md | R3796
//
// `_winget-install` refuses off Windows before it could land; these only keep
// the landing compiling there, and say there is no one to ask.

func desktopVisible() bool { return false }

func askLand() bool { return false }

//go:build !windows

package main

// CRC: crc-UIOpener.md | R3985
//
// Off Windows `ark ui` always runs in a terminal it shares, so there is no
// console to hide and no one to tell but stderr.

func hideOwnConsole() bool { return false }

func alert(string) {}

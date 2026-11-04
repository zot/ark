//go:build linux

package main

// CRC: crc-CLI.md | R3814
//
// The emptied-source question through zenity, or kdialog, both of which label
// their buttons. Only in a graphical session that is not an ssh one.

import (
	"errors"
	"os"
	"os/exec"
	"strings"

	"github.com/zot/ark"
)

const (
	labelDisable = "Disable"
	labelRemove  = "Remove"
	labelQuit    = "Quit"
	toolZenity   = "zenity"
	toolKdialog  = "kdialog"
)

// askEmptied returns the dialog for `ark serve`, or nil when there is no
// graphical session, it is an ssh one, or neither tool is installed.
func askEmptied() func(ark.EmptiedSource) ark.EmptiedChoice {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return nil
	}
	if os.Getenv("SSH_CONNECTION") != "" {
		return nil
	}
	tool := ""
	for _, t := range []string{toolZenity, toolKdialog} {
		if _, err := exec.LookPath(t); err == nil {
			tool = t
			break
		}
	}
	if tool == "" {
		return nil
	}
	return func(src ark.EmptiedSource) ark.EmptiedChoice {
		args := emptiedDialogCommand(tool, src)
		out, err := exec.Command(args[0], args[1:]...).Output()
		code := 0
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		} else if err != nil {
			return ark.EmptiedQuit
		}
		return emptiedDialogChoice(tool, code, string(out))
	}
}

// emptiedDialogCommand is the command line asking about src.
func emptiedDialogCommand(tool string, src ark.EmptiedSource) []string {
	text := emptiedQuestion(src, false)
	if tool == toolKdialog {
		return []string{toolKdialog, "--title", emptiedTitle, "--yesnocancel", text,
			"--yes-label", labelDisable, "--no-label", labelRemove, "--cancel-label", labelQuit}
	}
	return []string{toolZenity, "--question", "--title=" + emptiedTitle, "--text=" + text,
		"--ok-label=" + labelDisable, "--cancel-label=" + labelQuit, "--extra-button=" + labelRemove}
}

// emptiedDialogChoice reads the tool's answer. zenity exits 0 for its OK
// button and 1 for cancel, printing the label when the extra button was
// pressed; kdialog's --yesnocancel exits 0, 1, 2. Anything else is quit.
func emptiedDialogChoice(tool string, code int, out string) ark.EmptiedChoice {
	if tool == toolKdialog {
		switch code {
		case 0:
			return ark.EmptiedDisable
		case 1:
			return ark.EmptiedRemove
		}
		return ark.EmptiedQuit
	}
	switch {
	case code == 0:
		return ark.EmptiedDisable
	case code == 1 && strings.TrimSpace(out) == labelRemove:
		return ark.EmptiedRemove
	}
	return ark.EmptiedQuit
}

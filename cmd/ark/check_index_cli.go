package main

// `ark _check-index PATH`: the child process the parent's index check runs
// (specs/index-durability.md). It exists as a separate process because bbolt
// reports some damage by panicking in a goroutine of its own; here that panic
// just ends this process, and the parent reads the exit as damage. Internal
// (leading `_`), and never contacts a server.

import (
	"context"
	"fmt"
	"os"

	ucli "github.com/urfave/cli/v3"
	"github.com/zot/ark"
)

// CRC: crc-CLI.md | R3772, R3773
func checkIndexCommand() *ucli.Command {
	return &ucli.Command{
		Name:      "_check-index",
		Usage:     "internal: check an index file's consistency (exit 0 sound, 3 busy, other damaged)",
		ArgsUsage: "PATH",
		Action: func(_ context.Context, c *ucli.Command) error {
			if c.Args().Len() != 1 {
				return fmt.Errorf("usage: ark _check-index PATH")
			}
			code, err := ark.CheckIndexFile(c.Args().Get(0))
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
			os.Exit(code)
			return nil
		},
	}
}

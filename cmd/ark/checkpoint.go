package main

// CRC: crc-Checkpoint.md
// `ark ui checkpoint` delegates to Frictionless's checkpoint package, which owns
// the fossil machinery and its safety contract (Frictionless specs/checkpoint.md).
// ark supplies the apps directory, the output stream and the app-console refresh.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/zot/frictionless/checkpoint"
)

// checkpointRefreshLua makes app-console re-read its checkpoint display.
const checkpointRefreshLua = "if appConsole then appConsole._checkpointsTime = 0 end"

// CRC: crc-Checkpoint.md | R287, R3997
func cmdUICheckpoint(args []string) {
	if err := uiCheckpoint(args, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// uiCheckpoint runs one checkpoint verb for an app under the ark home's apps
// directory, refreshing app-console after a verb that changed checkpoints.
// CRC: crc-Checkpoint.md | R3997, R3998
func uiCheckpoint(args []string, out io.Writer) error {
	return checkpoint.Command(args, filepath.Join(arkDir, appSourceDir), out, notifyCheckpointChange)
}

// notifyCheckpointChange tells the UI to refresh checkpoint state. Best effort:
// with no server, or on any error, it does nothing.
// CRC: crc-Checkpoint.md | R3998
func notifyCheckpointChange() {
	client := serverClient(arkDir)
	if client == nil {
		return
	}
	body, _ := json.Marshal(map[string]string{"code": checkpointRefreshLua})
	req, err := http.NewRequest("POST", "http://ark/api/ui_run", strings.NewReader(string(body)))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}

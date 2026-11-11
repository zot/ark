package main

import (
	"testing"

	"github.com/zot/ark"
)

// CRC: crc-CLI.md | Test: test-CloseDrain.md | R3874
//
// `ark stop` waits at least as long as the server may drain, plus a margin for
// syncing and closing, so a graceful stop is never killed mid-drain.
func TestStopWaitCoversServerDrain(t *testing.T) {
	if stopGraceTimeout < ark.CloseDrainLimit+closeSyncMargin {
		t.Fatalf("stopGraceTimeout %v is shorter than the drain limit %v plus the margin %v",
			stopGraceTimeout, ark.CloseDrainLimit, closeSyncMargin)
	}
	if closeSyncMargin <= 0 {
		t.Fatal("no margin for syncing and closing the index after the drain")
	}
}

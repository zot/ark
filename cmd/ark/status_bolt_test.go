package main

// CRC: crc-CLI.md | Test: test-BoltStats.md | R3817

import (
	"strings"
	"testing"

	"github.com/zot/ark"
)

// TestFormatBoltStatsSaysWhose: the header names the server's handle or this
// process's own.
func TestFormatBoltStatsSaysWhose(t *testing.T) {
	served := formatBoltStats(&ark.BoltStats{OpenReadTxns: 2, PendingPages: 311, Served: true})
	if !strings.Contains(served, "the server's handle") {
		t.Errorf("served counters lack the server header:\n%s", served)
	}
	local := formatBoltStats(&ark.BoltStats{})
	if strings.Contains(local, "the server's handle") || !strings.Contains(local, "this process's own handle") {
		t.Errorf("local counters claim the wrong handle:\n%s", local)
	}
	if !strings.Contains(served, "pending pages               311") {
		t.Errorf("pending pages not shown:\n%s", served)
	}
}

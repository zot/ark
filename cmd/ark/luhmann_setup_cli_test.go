package main

// CRC: crc-PtyAttach.md | Test: test-LuhmannSetup.md | R3960

import (
	"errors"
	"testing"
)

func TestSetupFromError(t *testing.T) {
	msg, url := setupFromError(&proxyStatusError{status: 409, body: []byte(`{"error":"x","setup":"http://h/p"}`)})
	if msg != "x" || url != "http://h/p" {
		t.Errorf("setup 409: got %q %q", msg, url)
	}
	if msg, _ := setupFromError(&proxyStatusError{status: 409, body: []byte("a Luhmann session is already hosted")}); msg != "" {
		t.Errorf("plain 409 read as setup: %q", msg)
	}
	if msg, _ := setupFromError(errors.New("dial")); msg != "" {
		t.Errorf("transport error read as setup: %q", msg)
	}
}

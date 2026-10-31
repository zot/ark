package main

// CRC: test-InboxTree.md | R3404, R3406, R3407, R3408, R3410

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zot/ark"
)

// captureStdout is defined in chats_test.go (same package).

// TestInboxNodeNestsFilteredResponse pins R3406/R3407: a completed response —
// which the default row view hides — still nests under its open request, with
// the bookmark stated in words. This is the miss the feature exists to fix.
func TestInboxNodeNestsFilteredResponse(t *testing.T) {
	req := &ark.InboxEntry{
		Status: "open", From: "microfts2", To: "mini-spec",
		Summary: "harvest scope", RequestID: "X", StatusDate: "2026-08-06",
		Kind: "request",
	}
	resp := &ark.InboxEntry{
		Status: "completed", From: "mini-spec", To: "microfts2",
		RequestID: "X", StatusDate: "2026-09-16", ResponseHandled: "",
		Kind: "response",
	}
	out := captureStdout(t, func() { printInboxNode(req, resp) })

	for _, want := range []string{
		"- open  microfts2 → mini-spec  harvest scope  (2026-08-06)",
		"- response: completed  mini-spec → microfts2  (2026-09-16)",
		"microfts2 has not handled this response yet",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\ngot:\n%s", want, out)
		}
	}
}

// TestInboxNodeNoResponse pins R3408: an unanswered request says so, rather
// than reading like a response that failed to render.
func TestInboxNodeNoResponse(t *testing.T) {
	req := &ark.InboxEntry{
		Status: "open", From: "ui-engine", To: "ark",
		Summary: "svc ordering", StatusDate: "2026-08-01", Kind: "request",
	}
	out := captureStdout(t, func() { printInboxNode(req, nil) })
	if !strings.Contains(out, "- no response") {
		t.Errorf("output missing %q\ngot:\n%s", "- no response", out)
	}
}

// TestInboxEmptyHintNamesProjects pins R3410: an over-narrow filter echoes the
// filter and lists the projects present, sorted, so a minispec/mini-spec typo
// is correctable rather than a silent empty result.
func TestInboxEmptyHintNamesProjects(t *testing.T) {
	entries := []ark.InboxEntry{
		{From: "mini-spec", To: "microfts2"},
		{From: "ark", To: "microfts2"},
	}
	out := captureStdout(t, func() { printInboxEmptyHint(entries, "", "", "minispec") })

	for _, want := range []string{
		"no messages match (--from minispec)",
		"from-projects present: ark, mini-spec",
		"to-projects present: microfts2",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\ngot:\n%s", want, out)
		}
	}
}

// TestNewMessageStampsCreated pins R3439: new-request and new-response stamp an
// immutable @created date at creation, equal to @status-date at that moment.
// CRC: test-MessageCreated.md | R3439
func TestNewMessageStampsCreated(t *testing.T) {
	now := time.Date(2026, 9, 18, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		tb   *ark.TagBlock
	}{
		{"request", newRequestTags("fix-bug", "ark", "microfts2", "the issue", now)},
		{"response", newResponseTags("fix-bug", "microfts2", "ark", now)},
	}
	for _, tc := range cases {
		created, ok := tc.tb.Get("created")
		if !ok || created != "2026-09-18" {
			t.Errorf("%s: @created = %q (ok=%v), want 2026-09-18", tc.name, created, ok)
		}
		if sd, _ := tc.tb.Get("status-date"); sd != created {
			t.Errorf("%s: @created %q != @status-date %q at creation", tc.name, created, sd)
		}
	}
}

const respFile = "@ark-response: fix-bug  \n@from-project: microfts2  \n@to-project: ark  \n@status: accepted  \n@status-date: 2026-10-01  \n\n# RESP fix-bug\n\nfirst line\nsecond line\n"

func writeMsg(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "RESP-fix-bug.md")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestAppendAddsAndNeverReplaces: the original file stays byte for byte, the
// text follows a blank line, and the stanza names what was appended.
// Test: test-MessageCreated.md | R3738, R3740
func TestAppendAddsAndNeverReplaces(t *testing.T) {
	path := writeMsg(t, respFile)
	stanza, err := appendMessage(path, "progress note\nmore", "")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(got), respFile) {
		t.Errorf("original body lost:\n%s", got)
	}
	if !strings.HasSuffix(string(got), "second line\n\nprogress note\nmore\n") {
		t.Errorf("text not appended after a blank line:\n%s", got)
	}
	for _, want := range []string{"## ark message append", "- path: " + path, "- status: accepted\n", "- changed: appended 2 lines to the body"} {
		if !strings.Contains(stanza, want) {
			t.Errorf("stanza missing %q:\n%s", want, stanza)
		}
	}
}

// TestAppendRefusesNonMessage: a file with no message tag, or no file at all,
// is refused with no stanza and left unchanged.
// Test: test-MessageCreated.md | R3738, R3740
func TestAppendRefusesNonMessage(t *testing.T) {
	notes := "# notes\n\nsome text\n"
	path := writeMsg(t, notes)
	if stanza, err := appendMessage(path, "x", ""); err == nil || stanza != "" {
		t.Errorf("appended to a file that is not a message: err=%v stanza=%q", err, stanza)
	}
	if got, _ := os.ReadFile(path); string(got) != notes {
		t.Errorf("refused file changed:\n%s", got)
	}
	if stanza, err := appendMessage(filepath.Join(t.TempDir(), "missing.md"), "x", ""); err == nil || stanza != "" {
		t.Errorf("missing file: err=%v stanza=%q", err, stanza)
	}
}

// TestAppendSetsStatusInSameWrite: --status lands with the text, and the
// stanza says what the status was.
// Test: test-MessageCreated.md | R3739, R3740
func TestAppendSetsStatusInSameWrite(t *testing.T) {
	path := writeMsg(t, respFile)
	stanza, err := appendMessage(path, "done: see a1b2c3", "completed")
	if err != nil {
		t.Fatal(err)
	}
	tb := ark.ParseTagBlock(mustRead(t, path))
	if st, _ := tb.Get("status"); st != "completed" {
		t.Errorf("status = %q, want completed", st)
	}
	if sd, _ := tb.Get("status-date"); sd != time.Now().Format("2006-01-02") {
		t.Errorf("status-date = %q, want today", sd)
	}
	if !strings.Contains(stanza, "- status: completed (was accepted)") {
		t.Errorf("stanza does not name the previous status:\n%s", stanza)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestWritingVerbsPrintStanza: new-request, new-response and tag set each end
// with the stanza on stdout, run through the real command tree.
// Test: test-MessageCreated.md | R3740, R3742
func TestWritingVerbsPrintStanza(t *testing.T) {
	dir := t.TempDir()
	req, resp := filepath.Join(dir, "fix-bug.md"), filepath.Join(dir, "RESP-fix-bug.md")
	run := func(args ...string) string {
		return captureStdout(t, func() {
			if err := messageCommand().Run(context.Background(), append([]string{"message"}, args...)); err != nil {
				t.Fatal(err)
			}
		})
	}
	out := run("new-request", "--from", "ark", "--to", "microfts2", "--issue", "the issue", "--content", "body", req)
	for _, want := range []string{"## ark message new-request", "- path: " + req, "- status: open\n", "- changed: created request fix-bug to microfts2"} {
		if !strings.Contains(out, want) {
			t.Errorf("new-request stanza missing %q:\n%s", want, out)
		}
	}
	out = run("new-response", "--from", "microfts2", "--to", "ark", "--request", "fix-bug", "--content", "on it", resp)
	if !strings.Contains(out, "## ark message new-response") || !strings.Contains(out, "- status: accepted\n") {
		t.Errorf("new-response printed no stanza:\n%s", out)
	}
	out = captureStdout(t, func() { cmdTagSet([]string{resp, "status", "completed"}) })
	for _, want := range []string{"## ark tag set", "- status: completed (was accepted)", "- changed: set status: completed"} {
		if !strings.Contains(out, want) {
			t.Errorf("tag set printed no stanza with %q:\n%s", want, out)
		}
	}
}

// TestAppendKeepsUTF16: a message saved as UTF-16 (PowerShell 5's default)
// stays UTF-16 after an append. A past-the-list probe found this unguarded,
// 2026-10-31.
// Test: test-MessageCreated.md | R3739
func TestAppendKeepsUTF16(t *testing.T) {
	path := filepath.Join(t.TempDir(), "RESP-fix-bug.md")
	if err := os.WriteFile(path, ark.EncodeText([]byte(respFile), ark.EncodingUTF16LE), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := appendMessage(path, "note", ""); err != nil {
		t.Fatal(err)
	}
	raw := mustRead(t, path)
	if ark.DetectEncoding(raw) != ark.EncodingUTF16LE {
		t.Fatalf("append rewrote a UTF-16 message in another encoding")
	}
	text, err := ark.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(text), "second line\n\nnote\n") {
		t.Errorf("UTF-16 content wrong after append:\n%s", text)
	}
}

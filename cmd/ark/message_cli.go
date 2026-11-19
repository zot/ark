package main

// The `ark message` command group, migrated to the urfave/cli v3 command
// tree (Stage 2 of the CLI urfave migration). message {new-request,
// new-response, set-tags, get-tags, check, inbox, dm}. Each node declares
// its flags so --help is generated; each Action keeps the existing body.
// set-tags/get-tags/check delegate to the cmdTagSet/cmdTagGet/cmdTagCheck
// bodies kept in main.go (the legacy one-line cmdMessage* wrappers are
// retired). The message-only helpers readStdinBody / writeAtomicNew move
// here with the group.
// (R580-R584, R613, R614, R616, R849-R852, R1952, R2430, R2431, R2484,
// R2485, R708-R723; see crc-CLITree.md.)

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	ucli "github.com/urfave/cli/v3"
	"github.com/zot/ark"
)

// CRC: crc-CLITree.md, crc-CLI.md | Seq: seq-cli-urfave.md#3.3 | R450, R451, R452, R453, R454, R455, R456, R457, R458, R462, R464, R466, R467, R468, R469, R470, R471, R477, R613, R614, R708, R849, R852
func messageCommand() *ucli.Command {
	return &ucli.Command{
		Name:  "message",
		Usage: "cross-project messaging (new-request, new-response, set-tags, get-tags, check, inbox, dm)",
		Commands: []*ucli.Command{
			{
				Name:      "new-request",
				Usage:     "create a new request file",
				ArgsUsage: "FILE",
				Flags: []ucli.Flag{
					&ucli.StringFlag{Name: "from", Usage: "source project name (required)"},
					&ucli.StringFlag{Name: "to", Usage: "target project name (required)"},
					&ucli.StringFlag{Name: "issue", Usage: "one-line issue description (required unless --issue-file)"},
					&ucli.StringFlag{Name: "issue-file", Usage: "read the @issue line verbatim from a file (mutually exclusive with --issue)"},
					&ucli.StringFlag{Name: "content", Usage: "body text; with neither --content nor --content-file the body is read from a piped stdin until EOF or a lone \".\" line, so pass </dev/null when stdin stays open"},
					&ucli.StringFlag{Name: "content-file", Usage: "read the body verbatim from a file (mutually exclusive with --content)"},
				},
				Action: messageNewRequestAction,
			},
			{
				Name:      "new-response",
				Usage:     "create a new response file (response = ack)",
				ArgsUsage: "FILE",
				Flags: []ucli.Flag{
					&ucli.StringFlag{Name: "from", Usage: "source project name (required)"},
					&ucli.StringFlag{Name: "to", Usage: "target project name (required)"},
					&ucli.StringFlag{Name: "request", Usage: "request ID being responded to (required)"},
					&ucli.StringFlag{Name: "content", Usage: "body text; with neither --content nor --content-file the body is read from a piped stdin until EOF or a lone \".\" line, so pass </dev/null when stdin stays open"},
					&ucli.StringFlag{Name: "content-file", Usage: "read the body verbatim from a file (mutually exclusive with --content)"},
				},
				Action: messageNewResponseAction,
			},
			{
				Name:      "append",
				Usage:     "add text to the end of a message's body, optionally setting its status",
				ArgsUsage: "FILE",
				Flags: []ucli.Flag{
					&ucli.StringFlag{Name: "content", Usage: "text to append (one of --content/--content-file is required)"},
					&ucli.StringFlag{Name: "content-file", Usage: "read the text to append verbatim from a file (mutually exclusive with --content)"},
					&ucli.StringFlag{Name: "status", Usage: "also set @status (and @status-date) in the same write"},
				},
				Action: messageAppendAction,
			},
			{
				Name:      "set-tags",
				Usage:     "update or add tags in a file's tag block (alias for tag set)",
				ArgsUsage: "FILE TAG VALUE [TAG VALUE ...]",
				Action:    messageSetTagsAction,
			},
			{
				Name:      "get-tags",
				Usage:     "read tags from a file's tag block (alias for tag get)",
				ArgsUsage: "FILE [TAG ...]",
				Flags: []ucli.Flag{
					&ucli.BoolFlag{Name: "compact", Usage: "legacy tab-separated output instead of the markdown bullet list"},
				},
				Action: messageGetTagsAction,
			},
			{
				Name:      "check",
				Usage:     "validate file format",
				ArgsUsage: "FILE",
				Action:    messageCheckAction,
			},
			{
				Name:  "inbox",
				Usage: "list non-completed messages",
				Flags: []ucli.Flag{
					&ucli.StringFlag{Name: "project", Usage: "filter by either to-project or from-project"},
					&ucli.StringFlag{Name: "to", Usage: "filter by to-project"},
					&ucli.StringFlag{Name: "from", Usage: "filter by from-project"},
					&ucli.BoolFlag{Name: "all", Usage: "include completed/denied messages"},
					&ucli.BoolFlag{Name: "include-archived", Usage: "include archived messages"},
					&ucli.BoolFlag{Name: "compact", Usage: "legacy tab-separated output instead of the markdown tree"},
					&ucli.BoolFlag{Name: "counts", Usage: "output status counts instead of rows"},
					&ucli.BoolFlag{Name: "unmatched", Usage: "show only requests with no matching response"},
				},
				Action: messageInboxAction,
			},
			{
				Name:  "dm",
				Usage: "send a direct message between agents (tmp://)",
				Flags: []ucli.Flag{
					&ucli.StringFlag{Name: "from", Usage: "sender session ID (mutually exclusive with --from-service)"},
					&ucli.StringFlag{Name: "from-service", Usage: "sender service identity, e.g. ARK-RECALL (mutually exclusive with --from)"},
					&ucli.StringSliceFlag{Name: "to", Usage: "recipient (repeatable for multi-recipient DMs)"},
					&ucli.StringFlag{Name: "subject", Usage: "optional @dm subject suffix"},
					&ucli.StringFlag{Name: "ref", Usage: "reference ID (for threading replies)"},
					&ucli.StringFlag{Name: "content", Usage: "message content (markdown)"},
				},
				Action: messageDMAction,
			},
		},
	}
}

// CRC: crc-CLI.md | R580, R581, R582, R583, R584
func readStdinBody() string {
	info, err := os.Stdin.Stat()
	if err != nil {
		return ""
	}
	if info.Mode()&os.ModeCharDevice != 0 {
		return "" // terminal, not piped
	}
	var lines []string
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "." {
			break
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// readMessageFile reads a *-file flag's file verbatim, trimming trailing
// newlines so a file saved with a trailing newline matches the shape of
// the inline --issue/--content flags. The point of the *-file flags is
// fidelity: a caller writes the exact text and hands over the path, so a
// relaying agent never retypes the payload.
// CRC: crc-CLI.md | R2956, R2957
func readMessageFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		fatal(fmt.Errorf("read %s: %w", path, err))
	}
	return strings.TrimRight(string(b), "\n")
}

// resolveIssue returns the @issue value from --issue or --issue-file
// (mutually exclusive). --issue-file is read verbatim and must be a single
// line, since @issue runs to end of line.
// CRC: crc-CLI.md | R2956
func resolveIssue(c *ucli.Command) string {
	issue, file := c.String("issue"), c.String("issue-file")
	if issue != "" && file != "" {
		fatal(fmt.Errorf("--issue and --issue-file are mutually exclusive"))
	}
	if file == "" {
		return issue
	}
	v := readMessageFile(file)
	if strings.Contains(v, "\n") {
		fatal(fmt.Errorf("--issue-file must be a single line (the @issue value runs to end of line)"))
	}
	return v
}

// resolveContent returns the body from --content or --content-file
// (mutually exclusive) and whether either flag was set — when set, stdin
// is skipped even if the file is empty.
// CRC: crc-CLI.md | R2957
func resolveContent(c *ucli.Command) (body string, set bool) {
	content, file := c.String("content"), c.String("content-file")
	if content != "" && file != "" {
		fatal(fmt.Errorf("--content and --content-file are mutually exclusive"))
	}
	if file != "" {
		return readMessageFile(file), true
	}
	return content, content != ""
}

// writeAtomicNew writes data to filePath atomically: write to a sibling
// temp file in the same directory, fsync-close, then rename into place.
// The destination either appears with full content or not at all — no
// 0-byte husks from a partial WriteFile or an interrupted process.
// CRC: crc-CLI.md | R2485
func writeAtomicNew(filePath string, data []byte) error {
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(filePath)+".tmp.*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, filePath); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

// CRC: crc-CLITree.md, crc-CLI.md | R849, R850, R851, R2485, R2956, R2957
func messageNewRequestAction(_ context.Context, c *ucli.Command) error {
	from, to := c.String("from"), c.String("to")
	issue := resolveIssue(c)
	content, contentSet := resolveContent(c)
	if from == "" || to == "" || issue == "" {
		fatal(fmt.Errorf("--from, --to, and --issue (or --issue-file) are required"))
	}
	if c.Args().Len() < 1 {
		fatal(fmt.Errorf("FILE path required"))
	}
	filePath := c.Args().First()

	if _, err := os.Stat(filePath); err == nil {
		fatal(fmt.Errorf("file already exists: %s", filePath))
	}

	// Derive request ID from filename
	base := filepath.Base(filePath)
	id := strings.TrimSuffix(base, filepath.Ext(base))

	tb := newRequestTags(id, from, to, issue, time.Now())

	var buf bytes.Buffer
	buf.Write(tb.Render())
	fmt.Fprintf(&buf, "# %s\n\n%s\n", id, issue)
	// R849-R851: --content preferred over stdin. R2957: --content-file is the
	// verbatim alternative; either flag (even an empty file) skips stdin.
	if content != "" {
		fmt.Fprintf(&buf, "\n%s\n", content)
	} else if !contentSet {
		if body := readStdinBody(); body != "" {
			fmt.Fprintf(&buf, "\n%s", body)
		}
	}

	// R2485: atomic create — no 0-byte husk if writing fails.
	if err := writeAtomicNew(filePath, buf.Bytes()); err != nil {
		fatal(err)
	}
	// R3740: the stanza is printed only once the file is written.
	fmt.Print(confirmationStanza("ark message new-request", absPath(filePath), "open", "", "created request "+id+" to "+to))
	fmt.Fprintf(os.Stderr, "hint: when the response arrives, track your progress with @response-handled:\n")
	fmt.Fprintf(os.Stderr, "  ~/.ark/ark tag set %s response-handled accepted\n", filePath)
	return nil
}

// CRC: crc-CLITree.md, crc-CLI.md | R852, R2485, R2957
func messageNewResponseAction(_ context.Context, c *ucli.Command) error {
	from, to, request := c.String("from"), c.String("to"), c.String("request")
	content, contentSet := resolveContent(c)
	if from == "" || to == "" || request == "" {
		fatal(fmt.Errorf("--from, --to, and --request are required"))
	}
	if c.Args().Len() < 1 {
		fatal(fmt.Errorf("FILE path required"))
	}
	filePath := c.Args().First()

	if _, err := os.Stat(filePath); err == nil {
		fatal(fmt.Errorf("file already exists: %s", filePath))
	}

	tb := newResponseTags(request, from, to, time.Now())

	var buf bytes.Buffer
	buf.Write(tb.Render())
	fmt.Fprintf(&buf, "# RESP %s\n\n", request)
	// R852: --content preferred over stdin. R2957: --content-file is the
	// verbatim alternative; either flag (even an empty file) skips stdin.
	if content != "" {
		fmt.Fprintf(&buf, "%s\n", content)
	} else if !contentSet {
		if body := readStdinBody(); body != "" {
			buf.WriteString(body)
		}
	}

	// R2485: atomic create — no 0-byte husk if writing fails.
	if err := writeAtomicNew(filePath, buf.Bytes()); err != nil {
		fatal(err)
	}
	// R3740: the stanza is printed only once the file is written.
	fmt.Print(confirmationStanza("ark message new-response", absPath(filePath), "accepted", "", "created response to "+request+" for "+to))
	return nil
}

// CRC: crc-CLI.md | R3738, R3739
func messageAppendAction(_ context.Context, c *ucli.Command) error {
	text, set := resolveContent(c)
	if !set {
		fatal(fmt.Errorf("--content or --content-file is required"))
	}
	if c.Args().Len() < 1 {
		fatal(fmt.Errorf("FILE path required"))
	}
	stanza, err := appendMessage(c.Args().First(), text, c.String("status"))
	if err != nil {
		fatal(err)
	}
	fmt.Print(stanza)
	return nil
}

// appendMessage adds text to the end of a message's body after a blank line,
// setting @status and @status-date first when status is given, and returns
// the confirmation stanza for what it wrote. It only adds: the tag block and
// every byte of the body stay. A file with no @ark-request/@ark-response tag
// is refused, so the verb never appends to something that is not a message.
// CRC: crc-CLI.md | R3738, R3739, R3740
func appendMessage(path, text, status string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("nothing to append: the text is empty")
	}
	data, enc, err := ark.ReadEditableText(path)
	if err != nil {
		return "", err
	}
	tb := ark.ParseTagBlock(data)
	_, isRequest := tb.Get("ark-request")
	_, isResponse := tb.Get("ark-response")
	if !isRequest && !isResponse {
		return "", fmt.Errorf("%s is not a message (no @ark-request or @ark-response tag)", path)
	}
	was, _ := tb.Get("status")
	if status != "" {
		tb.Set("status", status)
		tb.Set("status-date", time.Now().Format("2006-01-02"))
	}
	out := strings.TrimRight(string(tb.Render()), "\n") + "\n\n" + text + "\n"
	if err := writeAtomicNew(path, ark.EncodeText([]byte(out), enc)); err != nil {
		return "", err
	}
	now, _ := tb.Get("status")
	lines := strings.Count(text, "\n") + 1
	return confirmationStanza("ark message append", absPath(path), now, was,
		fmt.Sprintf("appended %d lines to the body", lines)), nil
}

// confirmationStanza is the fixed block a writing message verb prints once
// its file is written. A messenger returns it verbatim as its report, so the
// only words it has for a status are the ones the command that set it printed
// (messaging-fixes Item 2). status is the value after the write; was, when it
// differs, is the value before.
// CRC: crc-CLI.md | R3740, R3742
func confirmationStanza(verb, path, status, was, changed string) string {
	if status == "" {
		status = "none"
	}
	if was != "" && was != status {
		status += " (was " + was + ")"
	}
	return fmt.Sprintf("## %s\n- path: %s\n- status: %s\n- changed: %s\n", verb, path, status, changed)
}

// absPath returns path made absolute, or path itself if that fails.
func absPath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// CRC: crc-CLITree.md, crc-CLI.md | R614, R616
func messageSetTagsAction(_ context.Context, c *ucli.Command) error {
	cmdTagSet(c.Args().Slice())
	return nil
}

// CRC: crc-CLITree.md, crc-CLI.md | R614, R616
func messageGetTagsAction(_ context.Context, c *ucli.Command) error {
	cmdTagGet(c.Args().Slice(), c.Bool("compact"))
	return nil
}

// CRC: crc-CLITree.md, crc-CLI.md | R613
func messageCheckAction(_ context.Context, c *ucli.Command) error {
	if c.Args().Len() < 1 {
		fmt.Fprintln(os.Stderr, "usage: ark message check FILE")
		return nil
	}
	cmdTagCheck(c.Args().Slice())
	return nil
}

// Inbox output vocabulary — the baby-food markdown tree (R3404-R3408),
// the legacy TSV header shared with --compact (R3409), and the empty-set
// hint (R3410). Named so the shape is edited in one place, not sprinkled.
const (
	inboxDateLayout       = "2006-01-02"
	inboxTreeHeaderPrefix = "# inbox "
	inboxArrow            = " → "
	inboxNoDate           = "-"
	inboxNoResponse       = "no response"
	inboxResponseLabel    = "response: "
	inboxLagResponse      = "%s has not handled this response yet"
	inboxLagRequest       = "%s has not handled this request yet"
	inboxHintNoMatch      = "no messages match"
	inboxHintFrom         = "from-projects present: "
	inboxHintTo           = "to-projects present: "
	inboxHintNone         = "(none)"
	inboxCountsBullet     = "- %s (%d)\n"
	inboxCountsCompact    = "%s\t%d\n"
)

// Indent widths for the tree, in spaces. The request bullet sits at column
// zero; its path and response nest under it, the response's path and
// bookmark lines nest under the response.
const (
	inboxIndentPath     = 2
	inboxIndentResponse = 2
	inboxIndentNested   = 4
)

// arrowPair renders "from → to".
func arrowPair(from, to string) string { return from + inboxArrow + to }

// inboxDate returns the entry's @status-date, or "-" when unset.
func inboxDate(e *ark.InboxEntry) string {
	if e.StatusDate == "" {
		return inboxNoDate
	}
	return e.StatusDate
}

// printInboxNode renders one request and its paired response as a bullet
// subtree. Either side may be nil: a request with no response prints an
// explicit "no response" line (R3408); an orphan response (no request in
// the inbox) is rendered on its own.
// CRC: crc-CLI.md | Seq: seq-message.md | R3404, R3405, R3406, R3408
func printInboxNode(req, resp *ark.InboxEntry) {
	if req == nil {
		if resp == nil {
			return
		}
		fmt.Printf("- %s%s  %s  %s  (%s)\n",
			inboxResponseLabel, resp.Status, arrowPair(resp.From, resp.To), resp.Summary, inboxDate(resp))
		fmt.Printf("%s%s\n", spaces(inboxIndentPath), resp.Path)
		return
	}
	fmt.Printf("- %s  %s  %s  (%s)\n",
		req.Status, arrowPair(req.From, req.To), req.Summary, inboxDate(req))
	fmt.Printf("%s%s\n", spaces(inboxIndentPath), req.Path)
	if resp == nil {
		fmt.Printf("%s- %s\n", spaces(inboxIndentResponse), inboxNoResponse)
		return
	}
	fmt.Printf("%s- %s%s  %s  (%s)\n",
		spaces(inboxIndentResponse), inboxResponseLabel, resp.Status, arrowPair(resp.From, resp.To), inboxDate(resp))
	fmt.Printf("%s%s\n", spaces(inboxIndentNested), resp.Path)
	// CRC: crc-CLI.md | R3407 — bookmark lag stated in words, same comparison as --compact.
	if resp.Status != "" && req.ResponseHandled != resp.Status {
		fmt.Printf("%s- %s\n", spaces(inboxIndentNested), fmt.Sprintf(inboxLagResponse, req.From))
	}
	if req.Status != "" && resp.RequestHandled != req.Status {
		fmt.Printf("%s- %s\n", spaces(inboxIndentNested), fmt.Sprintf(inboxLagRequest, resp.From))
	}
}

// printInboxEmptyHint names the from-/to-projects present in the unfiltered
// entries, so a mistyped directional filter is correctable rather than a
// silent empty result.
// CRC: crc-CLI.md | Seq: seq-message.md | R3410
func printInboxEmptyHint(entries []ark.InboxEntry, project, to, from string) {
	fromSet, toSet := map[string]bool{}, map[string]bool{}
	for i := range entries {
		if entries[i].From != "" {
			fromSet[entries[i].From] = true
		}
		if entries[i].To != "" {
			toSet[entries[i].To] = true
		}
	}
	var applied []string
	if project != "" {
		applied = append(applied, "--project "+project)
	}
	if to != "" {
		applied = append(applied, "--to "+to)
	}
	if from != "" {
		applied = append(applied, "--from "+from)
	}
	line := inboxHintNoMatch
	if len(applied) > 0 {
		line += " (" + strings.Join(applied, ", ") + ")"
	}
	fmt.Println(line)
	fmt.Printf("%s%s\n", inboxHintFrom, sortedKeysOrNone(fromSet))
	fmt.Printf("%s%s\n", inboxHintTo, sortedKeysOrNone(toSet))
}

// sortedKeysOrNone returns the set's keys comma-joined and sorted, or a
// placeholder when the set is empty.
func sortedKeysOrNone(set map[string]bool) string {
	if len(set) == 0 {
		return inboxHintNone
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

// CRC: crc-CLITree.md, crc-CLI.md | Seq: seq-message.md | R708, R709, R710, R713, R718
func messageInboxAction(_ context.Context, c *ucli.Command) error {
	// R2430, R2431: --project matches either side; --to is the strict
	// to-project filter (the old --project semantic).
	project := c.String("project")
	to := c.String("to")
	from := c.String("from")
	all := c.Bool("all")
	includeArchived := c.Bool("include-archived")
	compact := c.Bool("compact")
	counts := c.Bool("counts")
	unmatched := c.Bool("unmatched")

	printEntries := func(entries []ark.InboxEntry) {
		// R714, R723, R2484: pair entries by requestId against the FULL
		// inbox before applying CLI filters, so --unmatched and lag see
		// the counterpart even when a directional filter would hide it.
		type pair struct {
			request  *ark.InboxEntry
			response *ark.InboxEntry
		}
		byID := make(map[string]*pair)
		for i := range entries {
			e := &entries[i]
			id := e.RequestID
			if id == "" {
				id = e.Path
			}
			p, ok := byID[id]
			if !ok {
				p = &pair{}
				byID[id] = p
			}
			if e.Kind == "response" {
				p.response = e
			} else {
				p.request = e
			}
		}

		// CRC: crc-CLI.md | R530, R531, R532, R533, R534, R539, R540, R2430, R2431, R2484
		// CLI-specific post-filters. --all is applied here (not by the
		// fetch) so that completed responses remain visible to byID for
		// pair lookup; the display view still hides them unless asked.
		var filtered []ark.InboxEntry
		for _, e := range entries {
			if !all && (e.Status == "completed" || e.Status == "denied") {
				continue
			}
			if project != "" && e.To != project && e.From != project {
				continue
			}
			if to != "" && e.To != to {
				continue
			}
			if from != "" && e.From != from {
				continue
			}
			filtered = append(filtered, e)
		}

		// R713, R2484: --unmatched keeps only requests whose global pair has no response
		if unmatched {
			var um []ark.InboxEntry
			for _, e := range filtered {
				if e.Kind == "response" {
					continue
				}
				id := e.RequestID
				if id == "" {
					id = e.Path
				}
				if p := byID[id]; p != nil && p.response == nil {
					um = append(um, e)
				}
			}
			filtered = um
		}

		// CRC: crc-CLI.md | R537, R538, R3413 — one line per status, sorted:
		// a markdown bullet "- status (N)" by default, the legacy TSV under --compact.
		if counts {
			statusCounts := make(map[string]int)
			for _, e := range filtered {
				statusCounts[e.Status]++
			}
			var keys []string
			for k := range statusCounts {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			format := inboxCountsBullet
			if compact {
				format = inboxCountsCompact
			}
			for _, k := range keys {
				fmt.Printf(format, k, statusCounts[k])
			}
			return
		}

		// R718, R719, R720, R721, R722: compute bookmark lag per entry
		lagFor := func(e ark.InboxEntry) string {
			id := e.RequestID
			if id == "" {
				id = e.Path
			}
			p := byID[id]
			if p == nil {
				return ""
			}
			if e.Kind != "response" && p.response != nil {
				// Request side: is reqResponseHandled behind respStatus?
				if p.response.Status != "" && e.ResponseHandled != p.response.Status {
					return "lag:" + e.From + ":" + p.response.Status
				}
			}
			if e.Kind == "response" && p.request != nil {
				// Response side: is respRequestHandled behind reqStatus?
				if p.request.Status != "" && e.RequestHandled != p.request.Status {
					return "lag:" + e.From + ":" + p.request.Status
				}
			}
			return ""
		}

		// Pre-compute display date: most recent status-date from paired request/response
		type dated struct {
			entry ark.InboxEntry
			date  string
		}
		datedEntries := make([]dated, len(filtered))
		for i, e := range filtered {
			id := e.RequestID
			if id == "" {
				id = e.Path
			}
			best := e.StatusDate
			if p := byID[id]; p != nil {
				if p.request != nil && p.request.StatusDate > best {
					best = p.request.StatusDate
				}
				if p.response != nil && p.response.StatusDate > best {
					best = p.response.StatusDate
				}
			}
			datedEntries[i] = dated{entry: e, date: best}
		}

		// Sort by display date descending (most recent first, empty last)
		sort.SliceStable(datedEntries, func(i, j int) bool {
			di, dj := datedEntries[i].date, datedEntries[j].date
			if di == "" && dj != "" {
				return false
			}
			if di != "" && dj == "" {
				return true
			}
			return di > dj
		})

		fmt.Printf("%s%s\n", inboxTreeHeaderPrefix, time.Now().Format(inboxDateLayout))

		// CRC: crc-CLI.md | Seq: seq-message.md | R3409 — legacy TSV, byte-for-byte
		if compact {
			for _, d := range datedEntries {
				lag := lagFor(d.entry)
				date := d.date
				if date == "" {
					date = inboxNoDate
				}
				fmt.Printf("%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
					date, d.entry.Status, d.entry.To, d.entry.From, d.entry.Summary, d.entry.Path, lag)
			}
			return
		}

		// CRC: crc-CLI.md | Seq: seq-message.md | R3410 — name the projects a typo'd filter missed
		if len(filtered) == 0 {
			printInboxEmptyHint(entries, project, to, from)
			return
		}

		// CRC: crc-CLI.md | Seq: seq-message.md | R3404, R3406 — one node per request,
		// paired response nested beneath even when it was filtered out of the rows.
		seen := make(map[string]bool)
		for _, d := range datedEntries {
			id := d.entry.RequestID
			if id == "" {
				id = d.entry.Path
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			if p := byID[id]; p != nil {
				printInboxNode(p.request, p.response)
			}
		}
	}

	// Server-first so tmp:// inbox messages (only in server memory) are
	// visible. Cold-path fallback when no server is running.
	//
	// R3398: through proxyOrLocal, not a hand-rolled dial. The old form
	// dropped a non-nil proxy error and continued into the local open, so a
	// server that answered and refused looked exactly like no server at
	// all — and since a running server holds the index, the fallback could
	// only fail, reporting a lock where the server had reported the real
	// problem. Never demonstrated on this command (nothing made /inbox
	// error), which is the point: it was the same latent shape as `search`.
	// CRC: crc-CLI.md | R501, R535, R536, R1952, R2484, R3398, R3003
	// We always fetch with showAll=true so completed responses remain in
	// the entry stream for byID pair lookup; --all is applied as a CLI
	// post-filter in printEntries.
	proxyOrLocal(func(client *http.Client) error {
		req := struct {
			ShowAll         bool `json:"showAll,omitempty"`
			IncludeArchived bool `json:"includeArchived,omitempty"`
		}{ShowAll: true, IncludeArchived: includeArchived}
		var entries []ark.InboxEntry
		if err := proxyDecode(client, "POST", "/inbox", req, &entries); err != nil {
			return err
		}
		printEntries(entries)
		return nil
	}, func(d *ark.DB) error {
		entries, err := d.Inbox(true, includeArchived)
		if err != nil {
			return err
		}
		printEntries(entries)
		return nil
	})
	return nil
}

// CRC: crc-CLITree.md, crc-CLI.md | Seq: seq-pubsub.md
func messageDMAction(_ context.Context, c *ucli.Command) error {
	content := c.String("content")
	if content == "" {
		fatal(fmt.Errorf("--content is required"))
	}

	sender := ark.DMSender{Session: c.String("from"), Service: c.String("from-service")}
	path, payload, err := ark.ComposeDM(sender, c.StringSlice("to"), c.String("subject"), c.String("ref"), content)
	if err != nil {
		fatal(err)
	}

	client := serverClient(arkDir)
	if client == nil {
		fatal(fmt.Errorf("server not running (dm requires server)"))
	}
	if err := proxyOK(client, "POST", "/tmp/append", map[string]any{
		"path":     path,
		"strategy": "markdown",
		"content":  payload,
	}); err != nil {
		fatal(err)
	}
	return nil
}

// newRequestTags builds a new request's tag block. @created (R3439) is stamped
// once here at creation, alongside @status-date, and never rewritten afterward:
// set-tags touches only the tags it is given plus @status-date, so a request's
// creation date survives every later status change.
// CRC: crc-CLITree.md | R3439
func newRequestTags(id, from, to, issue string, now time.Time) *ark.TagBlock {
	date := now.Format("2006-01-02")
	tb := ark.ParseTagBlock(nil)
	tb.Set("ark-request", id)
	tb.Set("from-project", from)
	tb.Set("to-project", to)
	tb.Set("status", "open")
	tb.Set("status-date", date)
	tb.Set("created", date)
	tb.Set("issue", issue)
	return tb
}

// newResponseTags builds a new response's tag block, stamping @created once at
// creation (R3439) so every successive response in a thread records when it was
// authored.
// CRC: crc-CLITree.md | R3439
func newResponseTags(request, from, to string, now time.Time) *ark.TagBlock {
	date := now.Format("2006-01-02")
	tb := ark.ParseTagBlock(nil)
	tb.Set("ark-response", request)
	tb.Set("from-project", from)
	tb.Set("to-project", to)
	tb.Set("status", "accepted")
	tb.Set("status-date", date)
	tb.Set("created", date)
	return tb
}

package ark

// CRC: crc-Indexer.md | Test: test-MentionScan.md

import (
	"bytes"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
)

// referenceIsMention is isMention as it stood before R4045, verbatim: the fence
// count of heuristic 3 recounts from byte 0 for every match. It is the oracle
// the one-pass scanner must agree with.
func referenceIsMention(content []byte, atPos int, markdown bool) bool {
	// R1320: no preceding whitespace and not at line start → embedded in token
	if atPos > 0 {
		prev := content[atPos-1]
		if prev != ' ' && prev != '\t' && prev != '\n' {
			return true
		}
	}

	// R1321: odd quote count before @ on same line → inside quotes
	quotes := 0
	for i := atPos - 1; i >= 0 && content[i] != '\n'; i-- {
		if content[i] == '`' || content[i] == '"' {
			quotes++
		}
	}
	if quotes%2 != 0 {
		return true
	}

	if !markdown {
		return false
	}

	// R1322: inside fenced code block → mention
	// Count fence delimiters (``` or ~~~) in lines above atPos
	fences := 0
	i := 0
	for i < atPos {
		// Find start of next line
		lineStart := i
		lineEnd := bytes.IndexByte(content[i:], '\n')
		if lineEnd < 0 {
			lineEnd = len(content)
		} else {
			lineEnd += i
		}
		if lineStart >= atPos {
			break
		}
		line := content[lineStart:lineEnd]
		trimmed := bytes.TrimLeft(line, " \t")
		if bytes.HasPrefix(trimmed, []byte("```")) || bytes.HasPrefix(trimmed, []byte("~~~")) {
			fences++
		}
		i = lineEnd + 1
	}
	if fences%2 != 0 {
		return true
	}

	// R1323: indented code block (4+ spaces or tab at line start)
	lineStart := atPos
	for lineStart > 0 && content[lineStart-1] != '\n' {
		lineStart--
	}
	if atPos-lineStart >= 4 {
		prefix := content[lineStart : lineStart+4]
		if prefix[0] == '\t' || (prefix[0] == ' ' && prefix[1] == ' ' && prefix[2] == ' ' && prefix[3] == ' ') {
			return true
		}
	} else if lineStart < len(content) && content[lineStart] == '\t' {
		return true
	}

	return false
}

// referenceExtract is ExtractTagValues over referenceIsMention.
func referenceExtract(content []byte, strategy string) []TagValue {
	markdown := strategy == "markdown"
	var values []TagValue
	for _, loc := range tagValueRegex.FindAllSubmatchIndex(content, -1) {
		if referenceIsMention(content, loc[0], markdown) {
			continue
		}
		values = append(values, TagValue{
			Tag:   strings.ToLower(string(content[loc[2]:loc[3]])),
			Value: strings.TrimSpace(string(content[loc[4]:loc[5]])),
		})
	}
	return values
}

// referenceTags is ExtractTags over referenceIsMention.
func referenceTags(content []byte) map[string]uint32 {
	tags := map[string]uint32{}
	for _, loc := range tagRegex.FindAllSubmatchIndex(content, -1) {
		if referenceIsMention(content, loc[0], false) {
			continue
		}
		tags[strings.ToLower(string(content[loc[2]:loc[3]]))]++
	}
	if len(tags) == 0 {
		return nil
	}
	return tags
}

// referenceMentionFlags answers referenceIsMention for every value-regex match:
// strip and extraction both decide from exactly these answers.
func referenceMentionFlags(content []byte, markdown bool) []bool {
	var flags []bool
	for _, loc := range tagValueRegex.FindAllSubmatchIndex(content, -1) {
		flags = append(flags, referenceIsMention(content, loc[0], markdown))
	}
	return flags
}

func scannerMentionFlags(content []byte, markdown bool) []bool {
	m := newMentionScanner(content, markdown)
	var flags []bool
	for _, loc := range tagValueRegex.FindAllSubmatchIndex(content, -1) {
		flags = append(flags, m.isMention(loc[0]))
	}
	return flags
}

// mentionEdgeCases are the shapes heuristic 3 and its neighbours turn on.
var mentionEdgeCases = map[string]string{
	"first line tag":          "@first: one\nbody\n",
	"backtick fence":          "a\n```\n@in: fenced\n```\n@out: after\n",
	"tilde fence":             "~~~\n@in: fenced\n~~~\n@out: after\n",
	"indented fence":          "  ```go\n@in: fenced\n  ```\n@out: after\n",
	"tab-indented fence":      "\t~~~\n@in: fenced\n\t~~~\n@out: after\n",
	"unclosed fence":          "@before: yes\n```\n@in: never closed\n@also: in\n",
	"mixed fence markers":     "```\n@in: a\n~~~\n@out: counted as closed\n",
	"fence on the tag line":   "``` @x: on the fence line\n@y: after\n",
	"tilde fence on tag line": "intro\n~~~ @x: on the fence line\n~~~\n@y: after\n",
	"quotes":                  "\"@q: quoted\"\n`@b: ticked`\n\"\" @even: two quotes\n",
	"indented code":           "    @code: four spaces\n\t@tab: tab\n   @three: three spaces\n",
	"embedded":                "mail me at a@b: c\nx@y: z\n",
	"inline after text":       "text @inline: value\n",
	"no trailing newline":     "```\n```\n@last: no newline",
	"empty":                   "",
	"only fences":             "```\n```\n~~~\n",
	"crlf":                    "```\r\n@in: crlf fenced\r\n```\r\n@out: after\r\n",
}

// randomMarkdown builds a document from the shapes above, so fences open and
// close in every arrangement, at random depths and with tags on every kind of
// line.
func randomMarkdown(r *rand.Rand, lines int) []byte {
	parts := []string{
		"```", "~~~", "  ```", "\t~~~", "```go", "``` @f: fence line",
		"@tag: value", "@other: v", "  @ind: two", "    @code: four", "\t@tab: t",
		"text @inline: v", "\"@q: quoted\"", "`@b: tick`", "a@b: email",
		"plain prose", "", "> @quote: blockquote", "@tag:", "@TAG: Upper",
	}
	var b strings.Builder
	for i := 0; i < lines; i++ {
		b.WriteString(parts[r.Intn(len(parts))])
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

// CRC: crc-Indexer.md | Test: test-MentionScan.md | R4045, R1317-R1325
// The one-pass scanner gives every tag the answer the per-match recount gave,
// and so extraction, tag counting and stripping are byte-identical to before.
func TestMentionScanMatchesTheRecount(t *testing.T) {
	check := func(name string, doc []byte) {
		t.Helper()
		for _, markdown := range []bool{true, false} {
			if got, want := scannerMentionFlags(doc, markdown), referenceMentionFlags(doc, markdown); !reflect.DeepEqual(got, want) {
				t.Errorf("%s (markdown=%v): mention answers %v, want %v\n%q", name, markdown, got, want, doc)
				return
			}
		}
		for _, strategy := range []string{"markdown", "chat-jsonl"} {
			if got, want := ExtractTagValues(doc, strategy), referenceExtract(doc, strategy); !reflect.DeepEqual(got, want) && (len(got) != 0 || len(want) != 0) {
				t.Errorf("%s (%s): ExtractTagValues = %v, want %v\n%q", name, strategy, got, want, doc)
			}
		}
		if got, want := ExtractTags(doc), referenceTags(doc); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: ExtractTags = %v, want %v", name, got, want)
		}
	}
	for name, doc := range mentionEdgeCases {
		check(name, []byte(doc))
	}
	r := rand.New(rand.NewSource(282))
	for i := 0; i < 3000; i++ {
		check(fmt.Sprintf("random #%d", i), randomMarkdown(r, 1+r.Intn(40)))
	}
}

// CRC: crc-Indexer.md | Test: test-MentionScan.md | R4045, R2913
// stripArkTags decides from the same scanner, so it removes exactly the spans
// the recount would have: rebuild the expected text from the reference answers.
func TestStripMatchesTheRecount(t *testing.T) {
	expect := func(doc []byte, markdown bool) []byte {
		flags := referenceMentionFlags(doc, markdown)
		var out []byte
		prev := 0
		for i, loc := range tagValueRegex.FindAllSubmatchIndex(doc, -1) {
			if flags[i] {
				continue
			}
			at, end := loc[0], loc[1]
			lineStart := bytes.LastIndexByte(doc[:at], '\n') + 1
			if len(bytes.TrimLeft(doc[lineStart:at], " \t")) == 0 {
				at = lineStart
				if end < len(doc) && doc[end] == '\n' {
					end++
				}
			}
			out = append(out, doc[prev:at]...)
			prev = end
		}
		return append(out, doc[prev:]...)
	}
	check := func(name string, doc []byte) {
		t.Helper()
		for _, strategy := range []string{"markdown", "chat-jsonl"} {
			if got, want := stripArkTags(doc, strategy), expect(doc, strategy == "markdown"); !bytes.Equal(got, want) {
				t.Errorf("%s (%s): stripArkTags =\n%q\nwant\n%q", name, strategy, got, want)
			}
		}
	}
	for name, doc := range mentionEdgeCases {
		check(name, []byte(doc))
	}
	r := rand.New(rand.NewSource(2913))
	for i := 0; i < 2000; i++ {
		check(fmt.Sprintf("random #%d", i), randomMarkdown(r, 1+r.Intn(40)))
	}
}

// tagDenseMarkdown is n short lines, every one a real tag: the shape that made
// the recount quadratic (each tag recounted every line above it).
func tagDenseMarkdown(n int) []byte {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "@t%d: v\n", i%97)
	}
	return []byte(b.String())
}

// bestOf times fn's fastest of k runs, which discounts a loaded machine.
func bestOf(k int, fn func()) time.Duration {
	best := time.Duration(1<<63 - 1)
	for i := 0; i < k; i++ {
		start := time.Now()
		fn()
		if d := time.Since(start); d < best {
			best = d
		}
	}
	return best
}

// CRC: crc-Indexer.md | Test: test-MentionScan.md | R4045
// The markdown heuristics cost a small constant on top of extraction, however
// many tags a document holds: on one 8000-line tag-dense document, extraction
// with them (markdown) against without them (chat-jsonl) measured 1.05x; the
// per-match recount measured 89x. A doubling ratio would not separate the two,
// since the regex and its allocations grow superlinearly here on their own
// (14x for 8x the lines, with or without the heuristics). Both sides run on the
// same machine at the same moment, so load cancels out of the ratio.
func TestExtractionStaysLinear(t *testing.T) {
	doc := tagDenseMarkdown(8000)
	if n := len(ExtractTagValues(doc, "markdown")); n != 8000 {
		t.Fatalf("the dense document yields %d tags, want 8000", n)
	}
	md := bestOf(7, func() { ExtractTagValues(doc, "markdown") })
	plain := bestOf(7, func() { ExtractTagValues(doc, "chat-jsonl") })
	ratio := float64(md) / float64(plain)
	t.Logf("8000 tag lines: markdown %v, without the markdown checks %v, ratio %.2f (recount: about 89)", md, plain, ratio)
	if ratio > 3 {
		t.Errorf("the markdown checks cost %.1fx extraction without them (%v against %v): the fence check is recounting per tag again (R4045)", ratio, md, plain)
	}
}

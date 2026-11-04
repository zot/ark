package ark

// The ark.toml text as a person wrote it, modelled only as far as a save needs
// to edit it: logical lines, tables and keys, each with the byte spans a save
// may rewrite. Everything outside those spans is re-emitted untouched, which is
// what lets SaveConfig keep comments, blank lines and formatting (specs/config-save.md).

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/zot/simple-dom/sdom"
)

// tomlLang is TOML's lexical groups for simple-dom's bracket parser. The
// triple-quoted strings come before the single-quoted ones because the first
// match wins.
// CRC: crc-ConfigFile.md | R3825
var tomlLang = sdom.BracketLang{Comment: sdom.CommentStyle{Prefix: "# ", Suffix: "\n", Kind: "comment"}, Brackets: []sdom.BracketGroup{
	{Open: []string{"#"}, Close: "\n", AllowedInner: []string{}, Kind: "comment"},
	{Open: []string{`"""`}, Close: `"""`, Escape: `\`, AllowedInner: []string{}},
	{Open: []string{"'''"}, Close: "'''", AllowedInner: []string{}},
	{Open: []string{`"`}, Close: `"`, Escape: `\`, AllowedInner: []string{}},
	{Open: []string{"'"}, Close: "'", AllowedInner: []string{}},
	{Open: []string{"["}, Close: "]"},
	{Open: []string{"{"}, Close: "}"},
}}

// The identity keys of the repeated tables matched by content rather than by
// position (R3829).
const (
	tomlSourceTable  = "source"
	tomlChunkerTable = "chunker"
	tomlSourceID     = "dir"
	tomlChunkerID    = "name"
)

type tomlSpan struct{ start, end int }

type tomlKey struct {
	path   string   // dotted path within its table, parts joined by "."
	line   tomlSpan // the whole logical line, newline included
	val    tomlSpan // the value, without a trailing comment or spaces
	indent string
}

type tomlTable struct {
	path   []string
	array  bool
	header *tomlSpan // the header's line; nil for the root table
	keys   []*tomlKey
	end    int    // end of the header line or of the last key line
	id     string // identity, for matching across documents (R3829)
	kind   string // the id without an entry's own name: "of its kind"
}

func (t *tomlTable) start() int {
	if t.header == nil {
		return 0
	}
	return t.header.start
}

func (t *tomlTable) key(path string) *tomlKey {
	for _, k := range t.keys {
		if k.path == path {
			return k
		}
	}
	return nil
}

type tomlDoc struct {
	src    string
	tables []*tomlTable
}

// byte classes from the bracket parse
const (
	tomlTop     = iota // outside every group
	tomlGrouped        // inside a string, array or inline table
	tomlComment        // a comment outside every other group
)

// parseTOML models src's lines, tables and keys.
// CRC: crc-ConfigFile.md | R3825, R3829
func parseTOML(src string) *tomlDoc {
	class, breaks := classifyTOML(src)
	doc := &tomlDoc{src: src}
	cur := &tomlTable{}
	doc.tables = append(doc.tables, cur)
	start := 0
	for _, nl := range append(breaks, len(src)) {
		end := nl
		if nl < len(src) {
			end = nl + 1
		}
		if start < end {
			if t := parseTOMLLine(src, class, tomlSpan{start, end}, cur); t != nil {
				cur = t
				doc.tables = append(doc.tables, t)
			}
		}
		start = end
	}
	doc.identify()
	return doc
}

// classifyTOML marks every byte by group and lists the newlines that end a
// logical line: those outside every group, and the newline closing a comment
// that is itself outside every group.
func classifyTOML(src string) ([]byte, []int) {
	p := sdom.NewBracketParser(&tomlLang)
	d := sdom.Parse(src, 0, p)
	class := make([]byte, len(src))
	var breaks []int
	var stack []bool // per open group: is it a comment?
	// classify is the byte class for the current stack: outside every group,
	// inside a lone top-level comment, or deeper inside any other nesting.
	classify := func() byte {
		switch {
		case len(stack) == 0:
			return tomlTop
		case len(stack) == 1 && stack[0]:
			return tomlComment
		default:
			return tomlGrouped
		}
	}
	off := 0
	for _, n := range d.Nodes() {
		s, _ := n.Render()
		var mark byte
		switch n.(type) {
		case *sdom.Opener:
			stack = append(stack, s == "#")
			mark = classify() // the group this opener just pushed
		case *sdom.Closer:
			if len(stack) == 0 {
				mark = tomlGrouped // a stray closer with no opener (sdom's any-close fallback)
				break
			}
			mark = classify() // the group this closer is ending, still on the stack
			stack = stack[:len(stack)-1]
			if mark == tomlComment && s == "\n" {
				breaks = append(breaks, off)
			}
		default:
			mark = classify()
			if mark == tomlTop {
				for i := 0; i < len(s); i++ {
					if s[i] == '\n' {
						breaks = append(breaks, off+i)
					}
				}
			}
		}
		for i := 0; i < len(s); i++ {
			class[off+i] = mark
		}
		off += len(s)
	}
	return class, breaks
}

// parseTOMLLine reads one logical line into cur, or returns the table its
// header opens. Blank and comment-only lines are not recorded: they belong to
// no span, which is what keeps them.
func parseTOMLLine(src string, class []byte, line tomlSpan, cur *tomlTable) *tomlTable {
	first := -1
	for i := line.start; i < line.end; i++ {
		if class[i] == tomlComment {
			break
		}
		if c := src[i]; c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			first = i
			break
		}
	}
	if first < 0 {
		return nil
	}
	last := line.end
	for last > first && (class[last-1] == tomlComment || isTOMLSpace(src[last-1])) {
		last--
	}
	if src[first] == '[' {
		text := src[first:last]
		t := &tomlTable{header: &line, end: line.end}
		if strings.HasPrefix(text, "[[") && strings.HasSuffix(text, "]]") {
			t.array, text = true, text[2:len(text)-2]
		} else {
			text = strings.TrimSuffix(strings.TrimPrefix(text, "["), "]")
		}
		t.path = splitTOMLKey(text)
		return t
	}
	eq := -1
	for i := first; i < last; i++ {
		if src[i] == '=' && class[i] == tomlTop {
			eq = i
			break
		}
	}
	if eq < 0 {
		return nil // not a key line; left as it is
	}
	v := eq + 1
	for v < last && isTOMLSpace(src[v]) {
		v++
	}
	cur.keys = append(cur.keys, &tomlKey{
		path:   strings.Join(splitTOMLKey(src[first:eq]), "."),
		line:   line,
		val:    tomlSpan{v, last},
		indent: src[line.start:first],
	})
	cur.end = line.end
	return nil
}

func isTOMLSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// splitTOMLKey splits a dotted key outside quotes and unquotes each part.
func splitTOMLKey(s string) []string {
	var parts []string
	var b strings.Builder
	var quote byte
	flush := func() {
		parts = append(parts, strings.TrimSpace(b.String()))
		b.Reset()
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0 && c == quote:
			quote = 0
		case quote == '"' && c == '\\' && i+1 < len(s):
			i++
			b.WriteByte(s[i])
		case quote != 0:
			b.WriteByte(c)
		case c == '"' || c == '\'':
			quote = c
		case c == '.':
			flush()
		case c != ' ' && c != '\t':
			b.WriteByte(c)
		}
	}
	flush()
	return parts
}

// identify names every table so the two documents can be matched: a table by
// its path, a repeated entry by its identity key or its position, and a
// sub-table from the latest entry of the repeated table its path begins with.
// CRC: crc-ConfigFile.md | R3829
func (d *tomlDoc) identify() {
	latest := map[string]*tomlTable{} // repeated table path → its latest entry
	count := map[string]int{}
	used := map[string]bool{}
	for _, t := range d.tables {
		if t.header == nil {
			continue
		}
		parent, rel := "", t.path
		for n := len(t.path) - 1; n > 0; n-- {
			if e := latest[strings.Join(t.path[:n], ".")]; e != nil {
				parent, rel = e.id, t.path[n:]
				break
			}
		}
		t.kind = parent + "/" + strings.Join(rel, ".")
		t.id = t.kind
		if t.array {
			name := "#" + strconv.Itoa(count[t.kind])
			count[t.kind]++
			if parent == "" {
				if v := d.identityValue(t); v != "" {
					name = v
				}
			}
			t.id = t.kind + "[" + name + "]"
			latest[strings.Join(t.path, ".")] = t
		}
		for used[t.id] {
			t.id += "+"
		}
		used[t.id] = true
	}
}

// identityValue is a top-level repeated entry's identity key, normalized as
// LoadConfig normalizes it, or "" when it has none.
func (d *tomlDoc) identityValue(t *tomlTable) string {
	var key string
	switch strings.Join(t.path, ".") {
	case tomlSourceTable:
		key = tomlSourceID
	case tomlChunkerTable:
		key = tomlChunkerID
	default:
		return ""
	}
	k := t.key(key)
	if k == nil {
		return ""
	}
	s, ok := decodeTOMLValue(d.src[k.val.start:k.val.end]).(string)
	if !ok {
		return ""
	}
	if key == tomlSourceID {
		s = DiskSpelling(ExpandTilde(s))
	}
	return key + "=" + s
}

// groupEnd is the end of t and of every sub-table that follows it.
func (d *tomlDoc) groupEnd(t *tomlTable) int {
	end := t.end
	for _, o := range d.tables {
		if strings.HasPrefix(o.id, t.id+"/") && o.end > end {
			end = o.end
		}
	}
	return end
}

// decodeTOMLValue decodes one value's text, or nil when it does not decode.
func decodeTOMLValue(text string) any {
	var m map[string]any
	if _, err := toml.Decode("v = "+text, &m); err != nil {
		return nil
	}
	return m["v"]
}

// sameTOMLValue reports whether two values' texts decode equal, with strings
// tilde-expanded as LoadConfig expands paths.
func sameTOMLValue(a, b string) bool {
	if a == b {
		return true
	}
	va, vb := decodeTOMLValue(a), decodeTOMLValue(b)
	return va != nil && reflect.DeepEqual(expandTOMLStrings(va), expandTOMLStrings(vb))
}

func expandTOMLStrings(v any) any {
	switch x := v.(type) {
	case string:
		return ExpandTilde(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = expandTOMLStrings(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = expandTOMLStrings(e)
		}
		return out
	}
	return v
}

// tomlEdit replaces existing[start:end] with text; start == end inserts.
type tomlEdit struct {
	start, end int
	text       string
	seq        int
}

// mergeTOML returns the edits that make the existing text hold the desired
// document. undecoded names the dotted paths TOML did not decode into the
// config; those keys and tables are never removed.
// CRC: crc-ConfigFile.md | R3826, R3827, R3828, R3829, R3830
func mergeTOML(e, d *tomlDoc, undecoded map[string]bool) []tomlEdit {
	var edits []tomlEdit
	add := func(start, end int, text string) {
		edits = append(edits, tomlEdit{start, end, text, len(edits)})
	}
	byID := map[string]*tomlTable{}
	for _, t := range e.tables {
		byID[t.id] = t
	}
	matched := map[*tomlTable]bool{}
	anchors := map[string]int{} // a new table's id → where it went
	for _, dt := range d.tables {
		et := byID[dt.id]
		if et == nil {
			pid := parentID(dt)
			pos := len(e.src)
			if p, ok := anchors[pid]; ok && pid != "" {
				pos = p
			} else if pt := byID[pid]; pid != "" && pt != nil {
				pos = e.groupEnd(pt)
			} else if last := lastOfKind(e, dt.kind); last != nil {
				pos = e.groupEnd(last)
			}
			anchors[dt.id] = pos
			text := d.src[dt.start():dt.end]
			if pid == "" {
				text = "\n" + text
			}
			add(pos, pos, lineStartAt(e.src, pos)+text)
			continue
		}
		matched[et] = true
		indent := ""
		if len(et.keys) > 0 {
			indent = et.keys[0].indent
		} else if len(dt.keys) > 0 {
			indent = dt.keys[0].indent
		}
		for _, dk := range dt.keys {
			ek := et.key(dk.path)
			dv := d.src[dk.val.start:dk.val.end]
			if ek == nil {
				line := strings.TrimLeft(d.src[dk.line.start:dk.line.end], " \t")
				if !strings.HasSuffix(line, "\n") {
					line += "\n"
				}
				add(et.end, et.end, lineStartAt(e.src, et.end)+indent+line)
				continue
			}
			if !sameTOMLValue(e.src[ek.val.start:ek.val.end], dv) {
				add(ek.val.start, ek.val.end, dv)
			}
		}
		for _, ek := range et.keys {
			if dt.key(ek.path) == nil && !undecoded[tablePathKey(et, ek.path)] {
				add(ek.line.start, ek.line.end, "")
			}
		}
	}
	for _, et := range e.tables {
		if et.header != nil && !matched[et] && !undecoded[strings.Join(et.path, ".")] {
			add(et.start(), et.end, "")
		}
	}
	return edits
}

// lineStartAt is "\n" when pos is not at the start of a line, so an inserted
// line never joins the one before it.
func lineStartAt(src string, pos int) string {
	if pos > 0 && src[pos-1] != '\n' {
		return "\n"
	}
	return ""
}

func parentID(t *tomlTable) string {
	i := strings.LastIndex(t.kind, "/")
	if i <= 0 {
		return ""
	}
	return t.kind[:i]
}

func lastOfKind(d *tomlDoc, kind string) *tomlTable {
	var last *tomlTable
	for _, t := range d.tables {
		if t.kind == kind {
			last = t
		}
	}
	return last
}

func tablePathKey(t *tomlTable, key string) string {
	if len(t.path) == 0 {
		return key
	}
	return strings.Join(t.path, ".") + "." + key
}

// spliceTOML applies the edits to src: in order of position, an insertion
// before a replacement at the same point, ties in the order they were made.
// Overlapping edits are a bug in the merge and are refused.
// CRC: crc-ConfigFile.md | R3825
func spliceTOML(src string, edits []tomlEdit) (string, error) {
	sort.SliceStable(edits, func(i, j int) bool {
		a, b := edits[i], edits[j]
		if a.start != b.start {
			return a.start < b.start
		}
		if (a.start == a.end) != (b.start == b.end) {
			return a.start == a.end
		}
		return a.seq < b.seq
	})
	var b strings.Builder
	pos := 0
	for _, ed := range edits {
		if ed.start < pos {
			return "", fmt.Errorf("overlapping edits at byte %d", ed.start)
		}
		b.WriteString(src[pos:ed.start])
		b.WriteString(ed.text)
		pos = ed.end
	}
	b.WriteString(src[pos:])
	return b.String(), nil
}

// mergeConfigText merges the desired encoding into the existing ark.toml text.
// CRC: crc-ConfigFile.md | R3825
func mergeConfigText(existing, desired string) (string, error) {
	var probe Config
	md, err := toml.Decode(existing, &probe)
	if err != nil {
		return "", fmt.Errorf("the existing file does not parse: %w", err)
	}
	undecoded := map[string]bool{}
	for _, k := range md.Undecoded() {
		undecoded[k.String()] = true
	}
	return spliceTOML(existing, mergeTOML(parseTOML(existing), parseTOML(desired), undecoded))
}

// verifySave checks that the merged text holds the same config as the desired
// encoding, read the way LoadConfig reads a file, and names the first line
// where they differ.
// CRC: crc-ConfigFile.md | R3832
func verifySave(merged, desired, dir string) error {
	got, err := canonicalConfig(merged, dir)
	if err != nil {
		return fmt.Errorf("the merged file does not load: %w", err)
	}
	want, err := canonicalConfig(desired, dir)
	if err != nil {
		return err
	}
	if got == want {
		return nil
	}
	gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(gl) || i < len(wl); i++ {
		g, w := lineAt(gl, i), lineAt(wl, i)
		if g != w {
			return fmt.Errorf("the merged file would not hold the config: %q where %q belongs", strings.TrimSpace(g), strings.TrimSpace(w))
		}
	}
	return nil
}

func lineAt(lines []string, i int) string {
	if i < len(lines) {
		return lines[i]
	}
	return ""
}

// canonicalConfig is text loaded as LoadConfig loads it, then encoded.
func canonicalConfig(text, dir string) (string, error) {
	cfg, err := parseConfigData([]byte(text), dir)
	if err != nil {
		return "", err
	}
	out := *cfg
	out.Sources = cfg.allSources()
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(&out); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// writeConfigAtomic writes text to a sibling temp file, syncs it, and renames
// it over path (the link's target when path is a symlink).
// CRC: crc-ConfigFile.md | R3833
func writeConfigAtomic(path, text string) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	mode := fs.FileMode(0644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".save-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.WriteString(text)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, mode)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

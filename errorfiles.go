package ark

// Error files: the error entries in ~/.ark/errors/errors-N.md, a few shared
// plain-markdown files with one @ark-error: line per entry, entries separated
// by blank lines. The files are the record — the index is disposable. An entry
// is self-contained (subsystem, first-seen date, the rest), so which file holds
// it does not matter. Edited in place with simple-dom, so every byte it does not
// model survives. Subsystem-neutral: nothing here knows what an error means.
// CRC: crc-ErrorFiles.md | R3710, R3711, R3729

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/zot/simple-dom/sdom"
	"github.com/zot/simple-dom/sdom/schema"
)

const (
	errorTag          = "ark-error"
	errorDirName      = "errors"
	errorDateLayout   = "2006-01-02"
	errorFileCapacity = 100 // entries per file before the next is started; a guess, not a measurement
)

// errorFileHeader is what a new error file starts with. Keep it short and
// plain: a file whose entries are all gone is deleted only when nothing but this
// header is left, so rewording it makes older files outlive their last entry. R3710, R3728
const errorFileHeader = "# ark errors\n\nProblems ark found in your files. Each line goes away when its problem is fixed.\n"

var (
	// errorEntryRe is the entry stencil: subsystem, date and rest are its fields. R3729
	errorEntryRe = regexp.MustCompile(`^@ark-error: (?P<subsystem>\S+) (?P<date>\d{4}-\d{2}-\d{2}) (?P<rest>\S.*)$`)
	// errorFileRe names the error files; N orders them.
	errorFileRe = regexp.MustCompile(`^errors-([1-9][0-9]*)\.md$`)
	// errErrorEntryNotFound: Remove was asked for a value no entry has.
	errErrorEntryNotFound = errors.New("error entry not found")
)

// ErrorDir is the error-file directory under the ark home directory.
func ErrorDir(dbPath string) string { return filepath.Join(dbPath, errorDirName) }

// ErrorEntry is one entry line as a node: its subsystem, date and rest are live
// text nodes cut by the stencil, and the rest of the line is glue.
// CRC: crc-ErrorFiles.md | R3711, R3729
type ErrorEntry struct {
	sdom.Compound
	subsystem, date, rest *sdom.Text
}

func textOf(t *sdom.Text) string { s, _ := t.Render(); return s }

func (e *ErrorEntry) Subsystem() string { return textOf(e.subsystem) }
func (e *ErrorEntry) Date() string      { return textOf(e.date) }
func (e *ErrorEntry) Rest() string      { return textOf(e.rest) }

// Value is the whole @ark-error: value.
func (e *ErrorEntry) Value() string { return e.Subsystem() + " " + e.Date() + " " + e.Rest() }

// Key is the value without its date: what matching compares, so a problem that
// persists keeps its first-seen date. R3713
func (e *ErrorEntry) Key() string { return errorKey(e.Subsystem(), e.Rest()) }

func errorKey(subsystem, rest string) string { return subsystem + " " + rest }

// OwnedBy reports whether an @ark-error: value belongs to subsystem: its first
// word is the subsystem's name.
// CRC: crc-ErrorFiles.md | R3712
func OwnedBy(value, subsystem string) bool {
	first, _, _ := strings.Cut(value, " ")
	return first == subsystem
}

// ErrorFile is one parsed error file.
// CRC: crc-ErrorFiles.md | R3729
type ErrorFile struct {
	Path    string
	doc     *sdom.Doc
	entries []*ErrorEntry
	unread  []int // lines that start @ark-error: but do not fit the stencil
}

// ParseErrorFile parses src and splices an entry node over every line, at the
// start of a text outside any code fence, that fits the stencil.
// CRC: crc-ErrorFiles.md | R3729
func ParseErrorFile(path, src string) *ErrorFile {
	f := &ErrorFile{Path: path}
	f.parse(src)
	return f
}

func (f *ErrorFile) Entries() []*ErrorEntry  { return f.entries }
func (f *ErrorFile) Unread() []int           { return f.unread }
func (f *ErrorFile) Render() (string, error) { return f.doc.Render() }

// lineSpan is one entry line inside a text node, relative to the node.
type lineSpan struct{ start, end int }

func (f *ErrorFile) parse(src string) {
	p := schema.NewMarkdownParser()
	f.doc = sdom.Parse(src, 0, p)
	ctx := p.Indent().Brackets().Context()
	f.entries, f.unread = nil, nil
	// Find every entry line first, against the parse as it came, because a
	// splice makes nodes the bracket context has never seen.
	type found struct {
		t     *sdom.Text
		lines []lineSpan
	}
	var work []found
	for _, n := range f.doc.Nodes() {
		t, ok := n.(*sdom.Text)
		if !ok || inCodeGroup(ctx, t) {
			continue
		}
		s := textOf(t)
		var lines []lineSpan
		for start := 0; start < len(s); {
			end := strings.IndexByte(s[start:], '\n')
			if end < 0 {
				end = len(s)
			} else {
				end += start
			}
			if lineStartsNode(f.doc, t, start) && strings.HasPrefix(s[start:end], "@"+errorTag+":") {
				if errorEntryRe.MatchString(s[start:end]) {
					lines = append(lines, lineSpan{start, end})
				} else {
					f.unread = append(f.unread, f.doc.Line(t.Location().Offset()+start))
				}
			}
			start = end + 1
		}
		if len(lines) > 0 {
			work = append(work, found{t, lines})
		}
	}
	for _, w := range work {
		_ = f.doc.Mutate(func() error { return f.splice(w.t, w.lines) })
	}
	for _, n := range f.doc.Nodes() {
		if e, ok := n.(*ErrorEntry); ok {
			f.entries = append(f.entries, e)
		}
	}
}

// lineStartsNode reports whether offset start within t begins a line of the
// document: start is 0 and the node before t ends a line, or t has a newline
// just before start.
func lineStartsNode(d *sdom.Doc, t *sdom.Text, start int) bool {
	if start > 0 {
		return true // the scan only stops at line starts within t
	}
	prev := d.Prev(t)
	if prev == nil {
		return true
	}
	s, _ := prev.Render()
	return strings.HasSuffix(s, "\n")
}

// inCodeGroup reports whether n sits inside a code fence or code span.
func inCodeGroup(ctx *sdom.BracketContext, n sdom.Node) bool {
	lang := ctx.Language()
	for enc := ctx.Enclosing(n); enc != nil; enc = ctx.Enclosing(enc) {
		s, _ := enc.Render()
		if g := lang.GroupFor(s); g != nil && g.Kind == "code" {
			return true
		}
	}
	return false
}

// splice cuts each entry line out of t and replaces it with an entry node,
// last line first so the earlier offsets stay valid in the left part.
func (f *ErrorFile) splice(t *sdom.Text, lines []lineSpan) error {
	var cur sdom.Node = t
	for i := len(lines) - 1; i >= 0; i-- {
		l := lines[i]
		curLen := len(textOf(cur.(*sdom.Text)))
		left := cur
		if l.end < curLen {
			var err error
			if left, _, err = f.doc.Split(cur, l.end); err != nil {
				return err
			}
		}
		mid := left
		cur = nil
		if l.start > 0 {
			var err error
			if cur, mid, err = f.doc.Split(left, l.start); err != nil {
				return err
			}
		}
		e := newErrorEntry(mid.(*sdom.Text))
		if e == nil {
			continue
		}
		if err := f.doc.Replace(mid, e); err != nil {
			return err
		}
		if cur == nil {
			break
		}
	}
	return nil
}

// newErrorEntry stencils t, one whole entry line, into an entry node.
// CRC: crc-ErrorFiles.md | R3729
func newErrorEntry(t *sdom.Text) *ErrorEntry {
	b, ok := sdom.NewStencilBuilder(errorEntryRe, textOf(t), t.Location())
	if !ok {
		return nil
	}
	e := &ErrorEntry{}
	e.subsystem = sdom.NewText(b.Group("subsystem"))
	b.Put("subsystem", e.subsystem)
	e.date = sdom.NewText(b.Group("date"))
	b.Put("date", e.date)
	e.rest = sdom.NewText(b.Group("rest"))
	b.Put("rest", e.rest)
	kids, _ := b.Done()
	e.Compound = *sdom.NewCompound(t.Location(), kids...)
	return e
}

// reload parses the file again from its own render, so the entries and the
// document are rebuilt together.
func (f *ErrorFile) reload() error {
	src, err := f.doc.Render()
	if err != nil {
		return err
	}
	f.parse(src)
	return nil
}

func (f *ErrorFile) count(value string) int {
	n := 0
	for _, e := range f.entries {
		if e.Value() == value {
			n++
		}
	}
	return n
}

// readBack checks a write landed: the file, parsed again, holds want entries
// with value. R3730
func (f *ErrorFile) readBack(op, value string, want int) error {
	if err := f.reload(); err != nil {
		return err
	}
	if got := f.count(value); got != want {
		return fmt.Errorf("error file %s: %s %q did not read back: %d entries with it, want %d", f.Path, op, value, got, want)
	}
	return nil
}

// Add appends value as a new entry line, a blank line before it, and reads it
// back.
// CRC: crc-ErrorFiles.md | R3710, R3730
func (f *ErrorFile) Add(value string) error {
	src, err := f.doc.Render()
	if err != nil {
		return err
	}
	sep := ""
	switch {
	case src == "" || strings.HasSuffix(src, "\n\n"):
	case strings.HasSuffix(src, "\n"):
		sep = "\n"
	default:
		sep = "\n\n"
	}
	line := sep + "@" + errorTag + ": " + value + "\n"
	want := f.count(value) + 1
	if err := f.doc.Mutate(func() error {
		return f.doc.Insert(nil, sdom.NewText(line, sdom.Synthetic(len(line))))
	}); err != nil {
		return err
	}
	return f.readBack("add", value, want)
}

// Remove deletes the first entry with value, the newline ending its line and
// the blank line after it, and reads it back.
// CRC: crc-ErrorFiles.md | R3713, R3730
func (f *ErrorFile) Remove(value string) error {
	var target *ErrorEntry
	for _, e := range f.entries {
		if e.Value() == value {
			target = e
			break
		}
	}
	if target == nil {
		return errErrorEntryNotFound
	}
	want := f.count(value) - 1
	next := f.doc.Next(target) // positions are not available inside the window
	if err := f.doc.Mutate(func() error {
		if err := f.doc.Remove(target); err != nil {
			return err
		}
		t, ok := next.(*sdom.Text)
		if !ok {
			return nil
		}
		s := textOf(t)
		n := 0
		for n < len(s) && n < 2 && s[n] == '\n' {
			n++
		}
		switch {
		case n == 0:
			return nil
		case n == len(s):
			return f.doc.Remove(t)
		default:
			left, _, err := f.doc.Split(t, n)
			if err != nil {
				return err
			}
			return f.doc.Remove(left)
		}
	}); err != nil {
		return err
	}
	return f.readBack("remove", value, want)
}

// errorWrite is one write-through: a file's new content, or its deletion.
type errorWrite struct {
	Path    string
	Content string
	Delete  bool
}

// ErrorStore is the parsed error files: the server's write-through cache, owned
// by the DB actor. The CLI loads one to read entries.
// CRC: crc-ErrorFiles.md | R3728, R3731, R3732
type ErrorStore struct {
	dir      string
	capacity int
	files    []*ErrorFile // in N order
	dirty    map[string]bool
	written  map[string]string // path → content as last written or loaded; absent once deleted
}

// LoadErrorStore parses every errors-N.md in dir, in N order. A missing
// directory is an empty store.
// CRC: crc-ErrorFiles.md | R3731
func LoadErrorStore(dir string) (*ErrorStore, error) {
	s := &ErrorStore{dir: dir, capacity: errorFileCapacity, dirty: map[string]bool{}, written: map[string]string{}}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	var errs []error
	for _, de := range entries {
		if de.IsDir() || !errorFileRe.MatchString(de.Name()) {
			continue
		}
		path := filepath.Join(dir, de.Name())
		content, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		s.files = append(s.files, ParseErrorFile(path, string(content)))
		s.written[path] = string(content)
	}
	s.sortFiles()
	return s, errors.Join(errs...)
}

func errorFileNumber(path string) int {
	m := errorFileRe.FindStringSubmatch(filepath.Base(path))
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func (s *ErrorStore) sortFiles() {
	sort.Slice(s.files, func(i, j int) bool { return errorFileNumber(s.files[i].Path) < errorFileNumber(s.files[j].Path) })
}

// Entries is every entry, file by file.
// CRC: crc-ErrorFiles.md | R3715
func (s *ErrorStore) Entries() []*ErrorEntry {
	var all []*ErrorEntry
	for _, f := range s.files {
		all = append(all, f.Entries()...)
	}
	return all
}

// HasEntry reports whether an entry of subsystem has a rest starting restPrefix.
func (s *ErrorStore) HasEntry(subsystem, restPrefix string) bool {
	for _, e := range s.Entries() {
		if e.Subsystem() == subsystem && strings.HasPrefix(e.Rest(), restPrefix) {
			return true
		}
	}
	return false
}

// Add puts value into the lowest-numbered file with room, starting the lowest
// unused errors-N.md from the header when every file is full.
// CRC: crc-ErrorFiles.md | R3728
func (s *ErrorStore) Add(value string) error {
	var target *ErrorFile
	for _, f := range s.files {
		if len(f.Entries()) < s.capacity {
			target = f
			break
		}
	}
	if target == nil {
		used := map[int]bool{}
		for _, f := range s.files {
			used[errorFileNumber(f.Path)] = true
		}
		n := 1
		for used[n] {
			n++
		}
		target = ParseErrorFile(filepath.Join(s.dir, fmt.Sprintf("errors-%d.md", n)), errorFileHeader)
		s.files = append(s.files, target)
		s.sortFiles()
	}
	if err := target.Add(value); err != nil {
		return err
	}
	s.dirty[target.Path] = true
	return nil
}

// Remove deletes the first entry with value from whichever file holds it.
// CRC: crc-ErrorFiles.md | R3713
func (s *ErrorStore) Remove(value string) error {
	for _, f := range s.files {
		if f.count(value) > 0 {
			if err := f.Remove(value); err != nil {
				return err
			}
			s.dirty[f.Path] = true
			return nil
		}
	}
	return errErrorEntryNotFound
}

// Flush renders every file changed since the last flush: it is written, or,
// when it has no entries and nothing besides the header, deleted and dropped
// from the store. Each write is
// recorded so Reload can recognize it.
// CRC: crc-ErrorFiles.md | R3728, R3731
func (s *ErrorStore) Flush() []errorWrite {
	var writes []errorWrite
	var keep []*ErrorFile
	for _, f := range s.files {
		if !s.dirty[f.Path] {
			keep = append(keep, f)
			continue
		}
		content, err := f.Render()
		if err != nil {
			keep = append(keep, f)
			continue
		}
		// An emptied file goes only when nothing a person wrote is left in it. R3728
		if len(f.Entries()) == 0 && strings.TrimSpace(content) == strings.TrimSpace(errorFileHeader) {
			writes = append(writes, errorWrite{Path: f.Path, Delete: true})
			delete(s.written, f.Path)
			continue
		}
		writes = append(writes, errorWrite{Path: f.Path, Content: content})
		s.written[f.Path] = content
		keep = append(keep, f)
	}
	s.files = keep
	s.dirty = map[string]bool{}
	return writes
}

// Reload takes in an error file that changed on disk. Content equal to what the
// store last wrote is its own write and changes nothing; anything else is parsed
// into the store, and a file that is gone leaves it. Reports whether the store
// changed.
// CRC: crc-ErrorFiles.md | R3732
func (s *ErrorStore) Reload(path, content string, exists bool) bool {
	if !errorFileRe.MatchString(filepath.Base(path)) {
		return false
	}
	at := -1
	for i, f := range s.files {
		if f.Path == path {
			at = i
		}
	}
	if !exists {
		delete(s.written, path)
		if at < 0 {
			return false
		}
		s.files = append(s.files[:at], s.files[at+1:]...)
		return true
	}
	if w, ok := s.written[path]; ok && w == content {
		return false
	}
	f := ParseErrorFile(path, content)
	s.written[path] = content
	if at >= 0 {
		s.files[at] = f
	} else {
		s.files = append(s.files, f)
		s.sortFiles()
	}
	return true
}

// applyErrorWrites performs a flush's writes off the actor. Each file goes to a
// temp file in the same directory and is renamed into place, so a reader never
// sees half a file.
// CRC: crc-ErrorFiles.md | R3731
func applyErrorWrites(dir string, writes []errorWrite) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	var errs []error
	for _, w := range writes {
		if w.Delete {
			if err := os.Remove(w.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		tmp, err := os.CreateTemp(dir, ".errors-*.tmp")
		if err != nil {
			errs = append(errs, err)
			continue
		}
		_, werr := tmp.WriteString(w.Content)
		if cerr := tmp.Close(); werr == nil {
			werr = cerr
		}
		if werr == nil {
			werr = os.Rename(tmp.Name(), w.Path)
		}
		if werr != nil {
			os.Remove(tmp.Name())
			errs = append(errs, werr)
		}
	}
	return errors.Join(errs...)
}

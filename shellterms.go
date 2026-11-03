package ark

// CRC: crc-Searcher.md | R3791, R3792
//
// The search field is typed text, so ark reads a contains string from the UI
// the way a shell reads a command line, double quotes and backslashes only,
// and then searches the terms as `ark search` does. One reading for the CLI
// and the UI: the shell splits the CLI's arguments, this splits the UI's.

import "strings"

// ShellTerms splits s into terms by the shell's rules for double quotes:
// unquoted whitespace separates terms, a quoted run keeps its spaces and joins
// the unquoted text touching it, a backslash outside quotes makes the next
// character literal, and inside quotes only `\"` and `\\` are escapes. An
// unterminated quote runs to the end; a trailing lone backslash is itself.
// CRC: crc-Searcher.md | R3791, R3792
func ShellTerms(s string) []string {
	var terms []string
	var cur strings.Builder
	inTerm, quoted := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quoted:
			switch {
			case c == '"':
				quoted = false
			case c == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\'):
				i++
				cur.WriteByte(s[i])
			default:
				cur.WriteByte(c)
			}
		case c == '"':
			quoted, inTerm = true, true
		case c == '\\':
			inTerm = true
			if i+1 < len(s) {
				i++
			}
			cur.WriteByte(s[i])
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if inTerm {
				terms = append(terms, cur.String())
				cur.Reset()
				inTerm = false
			}
		default:
			inTerm = true
			cur.WriteByte(c)
		}
	}
	if inTerm {
		terms = append(terms, cur.String())
	}
	return terms
}

// shellContainsTerms gives a request's contains strings their terms by
// ShellTerms, the primary's and each contains row's, where the client sent
// only the string (the UI). Terms a client already sent are kept.
// CRC: crc-Searcher.md | R3791
func shellContainsTerms(opts *SearchOpts) {
	if opts.Contains != "" && opts.ContainsTerms == nil {
		opts.ContainsTerms = ShellTerms(opts.Contains)
	}
	for i := range opts.ChunkFilters {
		r := &opts.ChunkFilters[i]
		if r.Mode == "contains" && r.Terms == nil {
			r.Terms = ShellTerms(r.Query)
		}
	}
}

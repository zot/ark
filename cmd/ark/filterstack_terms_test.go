package main

// CRC: crc-CLI.md | Test: test-ContainsTerms.md | R3786, R3787, R3790

import (
	"reflect"
	"testing"
)

// TestFilterStackKeepsTermsAsGiven: each -contains argument and bare term is
// one term exactly as the shell delivered it, bare terms join the current
// contains entry, and -parse lists the terms, quoting only where needed.
func TestFilterStackKeepsTermsAsGiven(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		terms [][]string // per contains entry, in order
		parse string
	}{
		{"bare terms join one entry", []string{"fred", "ethel"}, [][]string{{"fred", "ethel"}},
			`ark search -contains fred ethel`},
		{"a phrase is one argument", []string{"-contains", "format version", "2"}, [][]string{{"format version", "2"}},
			`ark search -contains "format version" 2`},
		{"a quote is a character", []string{"-contains", `"x"`}, [][]string{{`"x"`}},
			`ark search -contains "\"x\""`},
		{"a flag-like term", []string{"-contains", "-bubba", "fred"}, [][]string{{"-bubba", "fred"}},
			`ark search -contains "-bubba" fred`},
		{"a row keeps its own terms", []string{"fred", "-without", "lucy", "ricky"}, [][]string{{"fred"}, {"lucy", "ricky"}},
			`ark search -contains fred -without -contains lucy ricky`},
	}
	for _, c := range cases {
		entries, _, _ := parseFilterStack(c.args)
		var got [][]string
		for _, e := range entries {
			if e.mode == "contains" {
				got = append(got, e.terms)
			}
		}
		if !reflect.DeepEqual(got, c.terms) {
			t.Errorf("%s: terms %q, want %q", c.name, got, c.terms)
		}
		if p := formatFilterStack(entries); p != c.parse {
			t.Errorf("%s: -parse = %s, want %s", c.name, p, c.parse)
		}
	}
}

package hocon_test

import (
	"errors"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// What a path inside ${...} may be made of (o3co/xx.hocon#204): an unquoted element
// may start with `-`, as in a key, and `"""` opens a triple-quoted string, as
// anywhere else. Every row is Lightbend 1.4.10's.

func TestSubstitutionPathStrings(t *testing.T) {
	for _, tc := range []struct{ doc, body string }{
		// an unquoted element that starts with `-`
		{"-b = 1", "-b"},
		{"- = 1", "-"},
		{"--b = 1", "--b"},
		{"a.-b = 1", "a.-b"},
		{"a.-b = 1", "?a.-b"},
		{"-b.c = 1", "-b.c"},
		{"-.b = 1", "-.b"},
		{"a.- = 1", "a.-"},
		{"\"- b\" = 1", "- b"},
		{"-b = 1", "-\"b\""},
		{"-b = 1", "\"-b\""},
		{"-/b = 1", "-/b"},
		{"-1b = 1", "-1b"},
		// a triple-quoted string
		{"q = 1", "\"\"\"q\"\"\""},
		{"\"q\\\"\\\"\" = 1", "?\"\"\"q\"\"\"\"\""},
		{"\"\\\"\" = 1", "\"\"\"\"\"\"\""},
		{"\"\" = 1", "\"\"\"\"\"\""},
		{"\"a\\\\nb\" = 1", "\"\"\"a\\nb\"\"\""},
		{"\"a\\nb\" = 1", "\"\"\"a\nb\"\"\""},
		{"\"a\\r\\nb\" = 1", "\"\"\"a\r\nb\"\"\""},
		{"\"a\\tb\" = 1", "\"\"\"a\tb\"\"\""},
		{"\"a.b\" = 1", "\"\"\"a.b\"\"\""},
		{"a.b.c = 1", "a.\"\"\"b\"\"\".c"},
		{"ab = 1", "\"\"\"a\"\"\"b"},
		{"ab = 1", "a\"\"\"b\"\"\""},
		{"\"a b\" = 1", "\"\"\"a\"\"\" \"\"\"b\"\"\""},
		{"ab = 1", "\"a\"\"\"\"b\"\"\""},
		{"ab = 1", "\"a\"\"b\""},
		{"\"}\" = 1", "\"\"\"}\"\"\""},
		{"\"x//y\" = 1", "\"\"\"x//y\"\"\""},
		{"\"${a}\" = 1", "\"\"\"${a}\"\"\""},
	} {
		cfg, err := hocon.ParseString(tc.doc + "\nr = ${" + tc.body + "}")
		if err != nil {
			t.Errorf("%q with ${%q}: %v", tc.doc, tc.body, err)
			continue
		}
		if got := cfg.GetInt("r"); got != 1 {
			t.Errorf("%q with ${%q} = %d, want 1", tc.doc, tc.body, got)
		}
	}
}

func TestSubstitutionPathStringsParseErrors(t *testing.T) {
	for _, body := range []string{
		"?\"\"\"\"",
		"?\"\"\"a\"",
		"?\"\"\"a\"\"",
		"?\"\"\"a",
		"?\"\"\"a\"\"\"\"b\"",
		"?\"\"\"a\"\"\"\n",
		"?\n\"\"\"a\"\"\"",
		"?\"\"\"a\"\"\"//b",
		"?-//b",
		"?-.",
		"?-..b",
		"?-b.",
	} {
		_, err := hocon.ParseString("r = ${" + body + "}")
		var parseErr *hocon.ParseError
		if !errors.As(err, &parseErr) {
			t.Errorf("${%q}: want a *ParseError, got %v", body, err)
		}
	}
}

// A position after a newline in a triple-quoted string is on its own line.
func TestPositionAfterNewlineInSubstitution(t *testing.T) {
	for _, tc := range []struct {
		doc       string
		line, col int
	}{
		{"r = ${\"\"\"a\nb\"\"\".?}", 2, 6},
		{"r = ${\"\"\"a\nb\"\"\"}\n}", 3, 1},
	} {
		_, err := hocon.ParseString(tc.doc)
		var parseErr *hocon.ParseError
		if !errors.As(err, &parseErr) || parseErr.Line != tc.line || parseErr.Col != tc.col {
			t.Errorf("%q: want a *ParseError at %d:%d, got %v", tc.doc, tc.line, tc.col, err)
		}
	}
}

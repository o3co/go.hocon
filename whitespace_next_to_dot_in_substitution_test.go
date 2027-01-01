package hocon_test

import (
	"errors"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// Whitespace next to a dot inside ${...} is part of the path element it
// touches, as in a key; only what follows the `${` and precedes the `}` is not
// (o3co/xx.hocon#199). Every row is Lightbend 1.4.10's.

const whitespaceNextToDotDoc = "a = {b = 1, \" b\" = 2, \"b \" = 3, \" -b\" = 4, \" \" = {b = 5}, \" b c\" = 6}\n\"a \" = {b = 7, \" b\" = 8}\n\"a\\t\" = {b = 9}\n\"a\\u00a0\" = {b = 10}\n"

func TestWhitespaceNextToDotInSubstitution(t *testing.T) {
	for _, tc := range []struct {
		body string
		want int
	}{
		{"a. b", 2},
		{"a .b", 7},
		{"a . b", 8},
		{"\"a\". b", 2},
		{"a. \"b\"", 2},
		{"\"a\" .b", 7},
		{" a.b ", 1},
		{" a . b ", 8},
		{"a\t.b", 9},
		{"a\u00a0.b", 10},
		{"a. -b", 4},
		{"a. .b", 5},
		{"a. b c", 6},
		{"a. b []", 2},
		{"a . b[]", 8},
	} {
		cfg, err := hocon.ParseString(whitespaceNextToDotDoc + "r = ${" + tc.body + "}")
		if err != nil {
			t.Errorf("${%s}: %v", tc.body, err)
			continue
		}
		if got := cfg.GetInt("r"); got != tc.want {
			t.Errorf("${%s} = %d, want %d", tc.body, got, tc.want)
		}
	}
	for _, body := range []string{"a  .b", "a. b.c", "a. . b"} {
		cfg, err := hocon.ParseString(whitespaceNextToDotDoc + "r = ${?" + body + "}")
		if err != nil || cfg.Has("r") {
			t.Errorf("${?%s}: want no r, got %v, %v", body, cfg, err)
		}
	}
	for _, body := range []string{"a. ", "a .", " .a", ". a", "a . ", "a. []", "a.. b"} {
		_, err := hocon.ParseString(whitespaceNextToDotDoc + "r = ${?" + body + "}")
		var parseErr *hocon.ParseError
		if !errors.As(err, &parseErr) {
			t.Errorf("${?%s}: want a *ParseError, got %v", body, err)
		}
	}
}

func TestKeyAndReferenceWithWhitespaceNextToDotMeet(t *testing.T) {
	for _, path := range []string{"a . b", "a .b", "a. b", `"a" . b`, "a b . c d", "a\t.b"} {
		cfg, err := hocon.ParseString(path + " = 1\nr = ${" + path + "}")
		if err != nil || cfg.GetInt("r") != 1 {
			t.Errorf("%q: want r = 1, got %v, %v", path, cfg, err)
		}
	}
}

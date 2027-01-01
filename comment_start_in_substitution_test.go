package hocon_test

import (
	"errors"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// `//` outside quotes starts a comment inside ${...} too, so nothing closes the
// substitution (o3co/xx.hocon#200). Every row is Lightbend 1.4.10's.

func TestCommentStartInSubstitutionIsParseError(t *testing.T) {
	for _, body := range []string{
		"x//y",
		"?x//y",
		"?x // y",
		"//x",
		"?//x",
		"? //x",
		"x//",
		"?x.//y",
		"?x. //y",
		"?x.y//",
		"?\"x\"//y",
		"?x//\"y\"",
		"?x///y",
		"?1//2",
		"?x[]//",
		"?x//[]",
		"?x//y\n",
	} {
		_, err := hocon.ParseString("a = ${" + body + "}")
		var parseErr *hocon.ParseError
		if !errors.As(err, &parseErr) {
			t.Errorf("${%s}: want a *ParseError, got %v", body, err)
		}
	}
}

func TestSlashesInSubstitutionThatStartNoComment(t *testing.T) {
	const doc = "\"x//y\" = 2\n\"x/y\" = 3\n\"x/ /y\" = 4\n"
	for _, tc := range []struct {
		body string
		want int
	}{
		{"?\"x//y\"", 2},
		{"?x/\"/\"y", 2},
		{"?x\"/\"/y", 2},
		{"?x/y", 3},
		{"?x/ /y", 4},
	} {
		cfg, err := hocon.ParseString(doc + "a = ${" + tc.body + "}")
		if err != nil {
			t.Errorf("${%s}: %v", tc.body, err)
			continue
		}
		if got := cfg.GetInt("a"); got != tc.want {
			t.Errorf("${%s} = %d, want %d", tc.body, got, tc.want)
		}
	}
}

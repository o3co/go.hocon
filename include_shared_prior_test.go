package hocon_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/o3co/go.hocon"
)

// A previous value used twice (`a = ${a}${a}`) is one array in the tree. An
// include under a key prefixed the paths in it once per use (`w.w.b`), so an
// optional substitution was dropped and a required one failed.
func TestInclude_SharedPriorIsPrefixedOnce(t *testing.T) {
	const once = `{"a":[1,1,2],"b":1}`
	cases := []struct{ name, inner, want string }{
		{"optional", "b = 1\na = [${?b}]\na = ${a}${a}\na = ${a} [2]\n", once},
		{"required", "b = 1\na = [${b}]\na = ${a}${a}\na = ${a} [2]\n", once},
		{"object in an array", "b = 1\na = [{ v = ${b} }]\na = ${a}${a}\na = ${a} [2]\n", `{"a":[{"v":1},{"v":1},2],"b":1}`},
		{"an object used twice", "b = 1\na = { v = ${b} }\na = ${a} { w = 2 } ${a}\n", `{"a":{"v":1,"w":2},"b":1}`},
		{"used once", "b = 1\na = [${b}]\na = ${a} [2]\n", `{"a":[1,2],"b":1}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, text string) string {
				p := filepath.Join(dir, name)
				if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
				return p
			}
			render := func(path string) string {
				t.Helper()
				cfg, err := hocon.ParseFile(path)
				if err != nil {
					t.Fatalf("%s: %v", filepath.Base(path), err)
				}
				got, err := cfg.RenderJSONForTest()
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			inner := write("inner.conf", tc.inner)
			outer := write("outer.conf", "w { include \"inner.conf\" }\n")
			nested := write("nested.conf", "v { include \"outer.conf\" }\n")
			if got := render(inner); got != tc.want {
				t.Errorf("alone: got %s, want %s", got, tc.want)
			}
			if got, want := render(outer), `{"w":`+tc.want+`}`; got != want {
				t.Errorf("under a key: got %s, want %s", got, want)
			}
			if got, want := render(nested), `{"v":{"w":`+tc.want+`}}`; got != want {
				t.Errorf("under two keys: got %s, want %s", got, want)
			}
		})
	}
}

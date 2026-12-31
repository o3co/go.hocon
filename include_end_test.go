package hocon_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// Where an include ends: each `(` is closed, and a newline, `,`, `}` or the end
// of the document follows (o3co/xx.hocon#129). Lightbend 1.4.10 agrees on every
// row except the package(...) ones, which it does not have.

func loadIncludeEnd(t *testing.T, src string) (*hocon.Config, error) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"x.conf": "a = 1\n", "main.conf": src} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return hocon.ParseFile(filepath.Join(dir, "main.conf"))
}

func TestIncludeEndUnfinished(t *testing.T) {
	for _, src := range []string{
		`include required("x.conf"`,
		"include required(\"x.conf\"\nb = 2",
		`include required(file("x.conf")`,
		"include file(\"x.conf\"\nb = 2",
		`o { include required("x.conf" }`,
		`include required("x.conf"))`,
		"include file(\"x.conf\"))\nb = 2",
		`include required("x.conf") )`,
		`include required("x.conf")x`,
		`include "x.conf" b = 2`,
		`include "x.conf"b = 2`,
		`{ include "x.conf" b = 2 }`,
		`include "x.conf" include "x.conf"`,
		`include required("x.conf") b = 2`,
		`include file("x.conf") b = 2`,
		`include required(file("x.conf")) b = 2`,
		`include file "x.conf"`,
		`include file(("x.conf"))`,
		`include file())("x.conf"`,
		`include package("p", "x.conf"`,
		`include package("p", "x.conf"))`,
		`include package("p", "x.conf") b = 2`,
		`include required(package("p", "x.conf")`,
		`include required(package("p", "x.conf")) b = 2`,
	} {
		cfg, err := loadIncludeEnd(t, src)
		var parseErr *hocon.ParseError
		if !errors.As(err, &parseErr) {
			t.Errorf("%q: want a *ParseError, got %v, %v", src, cfg, err)
		}
	}
}

func TestIncludeEndErrorPosition(t *testing.T) {
	for _, tt := range []struct {
		src       string
		line, col int
	}{
		{"include required(\"x.conf\"\nb = 2", 1, 26},
		{`include required("x.conf"))`, 1, 27},
		{`include "x.conf" b = 2`, 1, 18},
		{"include\nfile(\"x.conf\")x", 2, 14},
	} {
		_, err := loadIncludeEnd(t, tt.src)
		var parseErr *hocon.ParseError
		if !errors.As(err, &parseErr) || parseErr.Line != tt.line || parseErr.Col != tt.col {
			t.Errorf("%q: want an error at %d:%d, got %v", tt.src, tt.line, tt.col, err)
		}
	}
}

func TestIncludeEndFinished(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{`include "x.conf", b = 2`, `{"a":1,"b":2}`},
		{"include \"x.conf\"\nb = 2", `{"a":1,"b":2}`},
		{"include \"x.conf\" # c\nb = 2", `{"a":1,"b":2}`},
		{`{ include "x.conf" }`, `{"a":1}`},
		{`o { include "x.conf" }`, `{"o":{"a":1}}`},
		{`include required( "x.conf" )`, `{"a":1}`},
		{`include file("missing.conf"), b = 2`, `{"b":2}`},
		{"include file(\"missing.conf\")\nb = 2", `{"b":2}`},
	} {
		cfg, err := loadIncludeEnd(t, tt.src)
		if err != nil {
			t.Errorf("%q: %v", tt.src, err)
			continue
		}
		var got map[string]any
		if err := cfg.Unmarshal(&got); err != nil {
			t.Errorf("%q: %v", tt.src, err)
			continue
		}
		if b, _ := json.Marshal(got); string(b) != tt.want {
			t.Errorf("%q: got %s, want %s", tt.src, b, tt.want)
		}
	}
}

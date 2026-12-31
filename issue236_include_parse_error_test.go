// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// go.hocon#236: a syntax error in an included document is a *ParseError that
// names that document and the position in it.
func TestIssue236_IncludedSyntaxErrorIsAParseError(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"bad.conf":          "ok = 1\nx = [",
		"nested.conf":       "a = 1\ninclude \"bad.conf\"\n",
		"escape.properties": "k = \\uZZZZ\n",
		"array.conf":        "[1]",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const id = "github.com/example/issue236"
	if err := hocon.RegisterPackage(id, "bad.conf", []byte("ok = 1\nx = [")); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad.conf")
	for _, c := range []struct {
		src, file string
		line      int
	}{
		{`include "bad.conf"`, bad, 2},
		{`include required("bad.conf")`, bad, 2},
		{`include "bad"`, bad, 2},
		{`include "nested.conf"`, bad, 2},
		{`o { include "bad.conf" }`, bad, 2},
		{`include "escape.properties"`, filepath.Join(dir, "escape.properties"), 0},
		{`include package("` + id + `", "bad.conf")`, "package:" + id + ":bad.conf", 2},
	} {
		main := filepath.Join(dir, "main.conf")
		if err := os.WriteFile(main, []byte("m = 1\n\n\n"+c.src+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, resolve := range []bool{true, false} {
			_, err := hocon.ParseFileWithOptions(main, hocon.DefaultParseOptions().WithResolveSubstitutions(resolve))
			var pe *hocon.ParseError
			if !errors.As(err, &pe) {
				t.Errorf("%s: want a *ParseError, got %T: %v", c.src, err, err)
				continue
			}
			if pe.FilePath != c.file || pe.Line != c.line || !strings.Contains(err.Error(), c.file) || strings.Contains(err.Error(), "line 0") {
				t.Errorf("%s: got file %q line %d (%v), want %q line %d", c.src, pe.FilePath, pe.Line, err, c.file, c.line)
			}
		}
	}

	// An array at the root is well-formed: its type is wrong, not its syntax.
	if err := os.WriteFile(filepath.Join(dir, "main.conf"), []byte(`include "array.conf"`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := hocon.ParseFile(filepath.Join(dir, "main.conf"))
	var re *hocon.ResolveError
	if !errors.As(err, &re) {
		t.Errorf("array root: want a *ResolveError, got %T: %v", err, err)
	}
}

// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package resolver_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/o3co/go.hocon/internal/parser"
	"github.com/o3co/go.hocon/internal/resolver"
)

// go.hocon#120: a self-reference inside a list or an object that is its key's
// whole value overflowed the stack, and was then made to read the value the key had
// before the assignment. It reads the key's final value instead, as in
// Lightbend, so a required one is a cycle; only a self-reference that is
// itself (part of a concatenation that is) the assigned value looks back (`a = ${a} ["x"]`).
func TestIssue120_SelfReferenceInsideItsOwnValueIsACycle(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"list", "a = [init]\na = [${a}, x]"},
		{"list twice", "a = [init]\na = [${a}, x]\na = [${a}, y]"},
		{"only element", "a = [init]\na = [${a}]\na = [${a}]"},
		{"object", "o = { v = 1 }\no = { history = ${o}, v = 2 }"},
		{"object twice", "o = { v = 1 }\no = { history = ${o}, v = 2 }\no = { history = ${o}, v = 3 }"},
		{"list after a concatenation", "a = [init]\na = ${a} [x]\na = [${a}, y]"},
		{"below a key path", "r.s = { v = 1 }\nr.s = { history = ${r.s}, v = 2 }"},
		{"in an included file", "o = { v = 1 }\ninclude \"inc.conf\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "inc.conf"), "o = { history = ${o}, v = 2 }")
			ast, err := parser.Parse(tc.src)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			_, err = resolver.Resolve(ast, resolver.Options{BaseDir: dir})
			if err == nil || !strings.Contains(err.Error(), "circular reference") {
				t.Errorf("want a cycle error, got %v", err)
			}
		})
	}
}

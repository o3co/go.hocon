// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// S23.4 — .properties dotted-key conflict: object wins over scalar (HOCON.md L1485).
// Fixtures: testdata/hocon/properties-conflict/*.properties (every fixture fetched from xx.hocon).
// Expected: testdata/expected/properties-conflict/<stem>-expected.json.
//
// The fixtures are loaded via ParseString with a temporary inline include directive
// so that propsToObjectVal() is exercised through the real resolver path.

package hocon_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// loadPropertiesViaInclude loads a .properties fixture through an inline
// `include file("…")`, so that the real resolver path is what gets checked.
func loadPropertiesViaInclude(c fixtureCase) (*hocon.Config, error) {
	abs, err := filepath.Abs(c.path)
	if err != nil {
		return nil, err
	}
	return hocon.ParseString(fmt.Sprintf(`include file(%q)`, filepath.ToSlash(abs)))
}

// TestS23_4_PC_ObjectWins drives every properties-conflict fixture: each must
// resolve to its expected JSON, where conflicting dotted keys yield objects,
// not scalars.
func TestS23_4_PC_ObjectWins(t *testing.T) {
	runFixtureGroup(t, fixtureGroup{name: "properties-conflict", ext: ".properties", load: loadPropertiesViaInclude})
}

// TestS23_4_InlineForwardOrder verifies the object-wins rule inline (forward order).
// "a=hello\na.b=world" → a should be an object {b: "world"}, not the string "hello".
func TestS23_4_InlineForwardOrder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.properties")
	if err := os.WriteFile(path, []byte("a=hello\na.b=world\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	slashPath := filepath.ToSlash(path)
	cfg, err := hocon.ParseString(fmt.Sprintf(`include file("%s")`, slashPath))
	if err != nil {
		t.Fatalf("ParseString: %v", err)
	}
	got, ok := cfg.GetStringOption("a.b").Get()
	if !ok || got != "world" {
		t.Errorf("a.b = %q (ok=%v), want %q (object wins)", got, ok, "world")
	}
	if cfg.GetStringOption("a").IsSome() {
		t.Error("a must not be a plain string — object {b: world} wins over scalar 'hello'")
	}
}

// TestS23_4_InlineReverseOrder verifies that sort-based processing makes reverse-order
// identical to forward-order (both must produce {a: {b: "world"}}).
func TestS23_4_InlineReverseOrder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.properties")
	if err := os.WriteFile(path, []byte("a.b=world\na=hello\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	slashPath := filepath.ToSlash(path)
	cfg, err := hocon.ParseString(fmt.Sprintf(`include file("%s")`, slashPath))
	if err != nil {
		t.Fatalf("ParseString: %v", err)
	}
	got, ok := cfg.GetStringOption("a.b").Get()
	if !ok || got != "world" {
		t.Errorf("a.b = %q (ok=%v), want %q (reverse order, sort makes it same)", got, ok, "world")
	}
}

// TestS23_4_DeepNest verifies the object-wins rule at deeper nesting levels.
// "a.b.c=v1\na.b=v2" → a.b should be an object {c: "v1"}, not the string "v2".
func TestS23_4_DeepNest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.properties")
	if err := os.WriteFile(path, []byte("a.b.c=v1\na.b=v2\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	slashPath := filepath.ToSlash(path)
	cfg, err := hocon.ParseString(fmt.Sprintf(`include file("%s")`, slashPath))
	if err != nil {
		t.Fatalf("ParseString: %v", err)
	}
	got, ok := cfg.GetStringOption("a.b.c").Get()
	if !ok || got != "v1" {
		t.Errorf("a.b.c = %q (ok=%v), want %q (object wins at depth 2)", got, ok, "v1")
	}
}

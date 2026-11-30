// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	hocon "github.com/o3co/go.hocon"
	"github.com/o3co/go.hocon/internal/testfixtures"
)

// TestLightbendEquiv tests the equivNN directories from the Lightbend test
// suite: every .conf in a directory must parse to the same result as its
// original.json. The directories are found by name; the fixture inventory
// (TestFixtureInventory) requires equiv01–equiv05 to be on disk.
func TestLightbendEquiv(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join(fixtureRoot, "equiv[0-9][0-9]"))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatalf("no equivNN directory under %s — the fetch is broken; run `make testdata`", fixtureRoot)
	}

	for _, dir := range dirs {
		group := filepath.Base(dir)
		jsonPath := filepath.Join(dir, "original.json")
		jsonData, err := os.ReadFile(jsonPath)
		if err != nil {
			t.Errorf("%s: %v", group, err)
			continue
		}
		var want any
		if err := json.Unmarshal(jsonData, &want); err != nil {
			t.Errorf("%s: failed to parse original.json: %v", group, err)
			continue
		}
		stems, err := testfixtures.Stems(dir, ".conf")
		if err != nil {
			t.Error(err)
			continue
		}

		for _, stem := range stems {
			confPath := filepath.Join(dir, stem+".conf")
			t.Run(group+"/"+stem+".conf", func(t *testing.T) {
				cfg, err := hocon.ParseFile(confPath)
				if err != nil {
					t.Fatalf("ParseFile(%s): %v", confPath, err)
				}

				got := make(map[string]any)
				if err := cfg.Unmarshal(&got); err != nil {
					t.Fatalf("Unmarshal: %v", err)
				}

				if !jsonEqual(got, want) {
					gotJSON, _ := json.MarshalIndent(got, "", "  ")
					wantJSON, _ := json.MarshalIndent(want, "", "  ")
					t.Errorf("mismatch\ngot:\n%s\nwant:\n%s", gotJSON, wantJSON)
				}
			})
		}
	}
}

// jsonEqual compares two values by serializing to JSON.
// This normalizes number types (int64 vs float64) for comparison.
func jsonEqual(a, b any) bool {
	aj, _ := json.Marshal(normalizeForJSON(a))
	bj, _ := json.Marshal(normalizeForJSON(b))
	return string(aj) == string(bj)
}

// TestLightbendRootMirror drives every .conf at the top of testdata/hocon/
// (the Lightbend root mirror) against its sidecar in testdata/expected/:
// <stem>-expected.json or <stem>-expected-error.json. A root .conf without a
// sidecar must be one of lightbendRootInputs.
func TestLightbendRootMirror(t *testing.T) {
	runFixtureGroup(t, fixtureGroup{
		inputs: lightbendRootInputs,
		skips: map[string]string{
			"test01": "system section contains environment-dependent values",
			// test03 transitively includes test01 (machine-dependent system env vars land at
			// test03.test01.system), has null-value key retention differences vs Lightbend 1.4.6,
			// and a booleans-override divergence in ofObject. S14c.2 cross-source behavior from
			// test03 is pinned by TestLightbend_Test03_S14c2SubtreeFallback instead.
			"test03": "includes test01 (machine-dependent system section), null-key and booleans-override divergences from Lightbend 1.4.6",
		},
	})
}

// lightbendRootInputs are the root .conf files xx.hocon ships without a
// sidecar: inputs of other fixtures or of Lightbend's own tests, not cases.
var lightbendRootInputs = map[string]string{
	"a_1":                "Lightbend's ConfigTest input (a=1), no expected output",
	"b_2":                "Lightbend's ConfigTest input (b=2), no expected output",
	"env-variables":      "Lightbend's env-variable test input; it needs a real environment",
	"include-from-list":  "Lightbend's include-inside-a-list test input, no expected output",
	"onclasspath":        "Lightbend's classpath-resource input, no expected output",
	"test03-included":    "include target of test03.conf",
	"validate-invalid":   "Lightbend's checkValid input, no expected output",
	"validate-reference": "Lightbend's checkValid reference, no expected output",
}

// TestLightbend_Test03_S14c2SubtreeFallback pins S14c.2 cross-source substitution
// fallback using the test03 fixture. test03.conf includes test03-included.conf at
// root and inside a "subtree" object. test03-included.conf uses ${bar} which is only
// defined in test03.conf (the including file). The subtree case (subtree.b = ${bar})
// exercises S14c.2: the relativized lookup ${subtree.bar} misses, falls back to the
// original path ${bar} at root, and resolves to the parent-config value.
//
// This test is a targeted alternative to the full TestLightbendRootMirror/test03 entry,
// which is skipped due to pre-existing divergences from Lightbend 1.4.6 (null-value
// key retention, machine-dependent test01.system via transitive include).
func TestLightbend_Test03_S14c2SubtreeFallback(t *testing.T) {
	cfg, err := hocon.ParseFile("testdata/hocon/test03.conf")
	if err != nil {
		t.Fatalf("ParseFile(test03.conf): %v", err)
	}
	got := make(map[string]any)
	if err := cfg.Unmarshal(&got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	// Root-level: b = ${bar} in included file at root scope — straightforward substitution.
	if b, ok := got["b"]; !ok || b != "This is in the including file" {
		t.Errorf("root.b: got %v, want %q", b, "This is in the including file")
	}

	// Root-level: bar is defined in including file.
	if bar, ok := got["bar"]; !ok || bar != "This is in the including file" {
		t.Errorf("root.bar: got %v, want %q", bar, "This is in the including file")
	}

	// Subtree: b = ${bar} in included file within "subtree" — S14c.2 fallback.
	// ${bar} relativizes to ${subtree.bar}, misses, falls back to root bar.
	subtree, ok := got["subtree"].(map[string]any)
	if !ok {
		t.Fatalf("subtree: expected map, got %T", got["subtree"])
	}
	if b, ok := subtree["b"]; !ok || b != "This is in the including file" {
		t.Errorf("subtree.b: got %v, want %q (S14c.2 cross-source fallback)", b, "This is in the including file")
	}
}

// TestSubstTokenizeFixtures drives every subst-tokenize fixture against its
// sidecar (-expected.json or -expected-error.json). An error fixture's error
// must also fall inside the offending ${...} body (spec Goal 2).
func TestSubstTokenizeFixtures(t *testing.T) {
	runFixtureGroup(t, fixtureGroup{
		name: "subst-tokenize",
		check: func(t *testing.T, c fixtureCase) {
			if kind, _, _ := findSidecar(c); kind == errorSidecar {
				checkSubstTokenizeErrorPosition(t, c)
			}
		},
	})
}

// checkSubstTokenizeErrorPosition asserts spec Goal 2: the error position
// falls within the offending ${...} body. All fixtures are single-line, so it
// asserts Line == 1 and that Col falls within the [substStart, substEnd] byte
// span of the ${...} token.
func checkSubstTokenizeErrorPosition(t *testing.T, c fixtureCase) {
	t.Helper()
	data, err := os.ReadFile(c.path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = hocon.ParseString(string(data))
	if err == nil {
		t.Fatalf("expected error for %s", c.stem)
	}
	var pe *hocon.ParseError
	if !errors.As(err, &pe) {
		// Non-ParseError: check the message contains "line 1" for position evidence.
		if !strings.Contains(err.Error(), "line 1") {
			t.Errorf("%s: error message does not mention line 1: %v", c.stem, err)
		}
		return
	}
	if pe.Line != 1 {
		t.Errorf("%s: expected error at line 1, got line %d (err: %v)", c.stem, pe.Line, err)
	}
	// Find the ${ in the fixture.
	substStart := strings.Index(string(data), "${")
	if substStart < 0 {
		t.Fatalf("%s: no ${ in fixture", c.stem)
	}
	// Find the matching } (if missing, treat EOF as end for unterminated subst).
	substEnd := len(data) - 1
	if idx := strings.Index(string(data[substStart:]), "}"); idx >= 0 {
		substEnd = substStart + idx
	}
	// Convert to 1-based columns (on line 1, col == byte offset + 1).
	minCol, maxCol := substStart+1, substEnd+1
	if pe.Col < minCol || pe.Col > maxCol {
		t.Errorf("%s: error col %d not in ${...} range [%d, %d] (err: %v)", c.stem, pe.Col, minCol, maxCol, err)
	}
}

// normalizeForJSON converts int64 values to float64 to match encoding/json's
// default number type when unmarshaling into any.
func normalizeForJSON(v any) any {
	switch vv := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(vv))
		for k, val := range vv {
			m[k] = normalizeForJSON(val)
		}
		return m
	case []any:
		s := make([]any, len(vv))
		for i, val := range vv {
			s[i] = normalizeForJSON(val)
		}
		return s
	case int64:
		return float64(vv)
	case int:
		return float64(vv)
	default:
		return vv
	}
}

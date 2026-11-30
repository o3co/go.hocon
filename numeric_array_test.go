// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// Package hocon_test — S15 numeric-object-to-array conformance tests.
// Loads each xx.hocon fixture from testdata/hocon/numeric-obj-array/ and
// asserts the o3co accessor result per the spec and divergence docs.
package hocon_test

import (
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// mustParseFile is a test helper that parses a fixture file and fatals on error.
func mustParseFile(t *testing.T, path string) *hocon.Config {
	t.Helper()
	cfg, err := hocon.ParseFile(path)
	if err != nil {
		t.Fatalf("ParseFile(%s): %v", path, err)
	}
	return cfg
}

// assertSlice compares two []string for equality (length + element-wise).
func assertSlice(t *testing.T, path string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: length=%d want %d; got %v want %v", path, len(got), len(want), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%s: [%d]=%q want %q", path, i, got[i], want[i])
		}
	}
}

// naOverrides are go.hocon's accessor assertions on the numeric-obj-array
// fixtures (S15), on top of the sidecar check: the o3co accessor result per
// the spec and the divergence docs (testdata/expected/numeric-obj-array/
// *.divergence.md).
var naOverrides = map[string]func(t *testing.T, c fixtureCase){
	// verifies S15.1: object {"0":"a","1":"b"}
	// is converted to ["a","b"] when GetStringSlice is called.
	"na01": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		got := cfg.GetStringSlice("items")
		assertSlice(t, "items", got, []string{"a", "b"})
	},
	// verifies S15.2: a numeric-keyed object
	// remains accessible as an object; conversion is NOT eager.
	"na02": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		// Object access must NOT trigger conversion.
		sub := cfg.GetConfig("items")
		if got := sub.GetString("0"); got != "a" {
			t.Errorf("items.0=%q want %q (laziness violated)", got, "a")
		}
		if got := sub.GetString("1"); got != "b" {
			t.Errorf("items.1=%q want %q (laziness violated)", got, "b")
		}
		// Array access DOES trigger conversion.
		got := cfg.GetStringSlice("items")
		assertSlice(t, "items", got, []string{"a", "b"})
	},
	// verifies S15.3: [a] ${obj} where obj has
	// numeric keys → arr = ["a", "x", "y"] after concat-time conversion.
	"na03a": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		got := cfg.GetStringSlice("arr")
		assertSlice(t, "arr", got, []string{"a", "x", "y"})
	},
	// verifies S15.3 symmetric case: ${obj} [a]
	// → arr = ["x", "y", "a"] after concat-time conversion.
	"na03b": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		got := cfg.GetStringSlice("arr")
		assertSlice(t, "arr", got, []string{"x", "y", "a"})
	},
	// verifies that ${obj1} ${obj2} with
	// both sides being objects produces an S10.3 object merge — no array conversion.
	// The merged object IS accessible as an object, and GetStringSlice triggers
	// accessor-side conversion.
	"na03c": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		// The resolved arr is the merged object {"0":"x","1":"y","2":"z","3":"w"}.
		// Accessor-side conversion fires for GetStringSlice.
		got := cfg.GetStringSlice("arr")
		assertSlice(t, "arr", got, []string{"x", "y", "z", "w"})
	},
	// verifies the NORMATIVE left-to-right
	// pairwise fold: ${obj1} ${obj2} [a].
	// Fold: join(obj1,obj2) → merged object {0:x,1:y,2:z,3:w};
	//
	//	join(merged, [a]) → numericObjectToArray → ["x","y","z","w","a"].
	"na03d": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		got := cfg.GetStringSlice("arr")
		assertSlice(t, "arr", got, []string{"x", "y", "z", "w", "a"})
	},
	// verifies the NORMATIVE left-to-right
	// pairwise fold with overlapping numeric keys across adjacent objects.
	// obj1={"0":"x","1":"y"}, obj2={"0":"z"}, arr = ${obj1} ${obj2} [a]
	// Pairwise fold: join(obj1,obj2) → object-merge → {"0":"z","1":"y"} (obj2 wins key "0")
	//
	//	join(merged, [a]) → numericObjectToArray → ["z","y","a"].
	//
	// A single-pass loop converting each object independently would produce ["x","y","z","a"],
	// which is WRONG. This fixture is the regression guard added after multi-agent review (2026-05-16).
	"na03e": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		got := cfg.GetStringSlice("arr")
		assertSlice(t, "arr", got, []string{"z", "y", "a"})
	},
	// verifies S15.4: empty {} is NOT
	// converted; GetStringSliceOption returns None (type mismatch).
	"na04": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		if cfg.GetStringSliceOption("items").IsSome() {
			t.Errorf("empty object must NOT convert to array (S15.4)")
		}
	},
	// verifies S15.5: {"0":"a","foo":"b","1":"c"}
	// → ["a","c"] (non-int key "foo" is ignored).
	"na05": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		got := cfg.GetStringSlice("items")
		assertSlice(t, "items", got, []string{"a", "c"})
	},
	// verifies S15.6: {"0":"a","2":"c"} → ["a","c"]
	// (gap at index 1 is compacted away).
	"na06": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		got := cfg.GetStringSlice("items")
		assertSlice(t, "items", got, []string{"a", "c"})
	},
	// verifies S15.7: {"1":"b","0":"a"} → ["a","b"]
	// (sorted by integer key value, regardless of insertion order).
	"na07": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		got := cfg.GetStringSlice("items")
		assertSlice(t, "items", got, []string{"a", "b"})
	},
	// verifies E2 (extra-spec): "00" is
	// non-canonical and ineligible. Only "0" is eligible → result is ["b"].
	// Lightbend divergence: Lightbend accepts "00" as 0 (HashMap collision,
	// non-deterministic winner). o3co rejects "00" for canonical-text guarantee.
	// See testdata/expected/numeric-obj-array/na08-leading-zero.divergence.md.
	"na08": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		got := cfg.GetStringSlice("items")
		assertSlice(t, "items", got, []string{"b"})
	},
	// verifies that "-1" is ineligible (negative).
	// Only "0" is eligible → result is ["b"].
	"na09": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		got := cfg.GetStringSlice("items")
		assertSlice(t, "items", got, []string{"b"})
	},
	// verifies E3 (extra-spec): "+1" has a
	// leading sign character and is ineligible. Only "0" is eligible → result is ["b"].
	// Lightbend divergence: Lightbend accepts "+1" as 1 → result would be ["b","a"].
	// See testdata/expected/numeric-obj-array/na10a-plus-sign.divergence.md.
	"na10a": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		got := cfg.GetStringSlice("items")
		assertSlice(t, "items", got, []string{"b"})
	},
	// verifies E4 (extra-spec): "-0" has a
	// leading sign character and is ineligible. Only "0" is eligible → result is ["b"].
	// Lightbend divergence: Lightbend HashMap collision, non-deterministic winner.
	// See testdata/expected/numeric-obj-array/na10b-minus-zero.divergence.md.
	"na10b": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		got := cfg.GetStringSlice("items")
		assertSlice(t, "items", got, []string{"b"})
	},
	// verifies that "99999999999" exceeds i32
	// range and is rejected. Only "0" is eligible → result is ["b"].
	"na11": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		got := cfg.GetStringSlice("items")
		assertSlice(t, "items", got, []string{"b"})
	},
	// verifies that when no keys are eligible,
	// numericObjectToArray returns None and GetStringSliceOption returns None
	// (type mismatch — no conversion possible).
	"na12": func(t *testing.T, c fixtureCase) {
		cfg := mustParseFile(t, c.path)
		if cfg.GetStringSliceOption("items").IsSome() {
			t.Errorf("all-non-int keys: expected None (no conversion), got Some")
		}
	},
}

// TestS15_NumericObjArrayFixtures drives every numeric-obj-array fixture:
// the sidecar check, then the naOverrides accessor assertions.
func TestS15_NumericObjArrayFixtures(t *testing.T) {
	runFixtureGroup(t, fixtureGroup{name: "numeric-obj-array", overrides: naOverrides})
}

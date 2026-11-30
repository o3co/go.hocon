// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// S13a.13 — optional self-referential substitution look-back conformance tests.
// Spec authority: HOCON.md L837–L854 (self-referential substitutions).
// Fixtures: testdata/hocon/self-ref-lookback/ (every fixture fetched), with
// sidecars in testdata/expected/self-ref-lookback/.
//
// The core fix: `a = ${?a}foo` with no prior `a` must resolve to "foo", not
// "foofoo". The self-ref look-back must short-circuit to UNDEFINED when no
// prior value exists — not fall through and resolve the current concat.

package hocon_test

import (
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// TestS13a13_SelfRefLookback_Fixtures drives every self-ref-lookback fixture:
// a success fixture must resolve to its expected JSON, an error fixture
// (sr05-required-no-prior) must fail. sr12–sr16 pin the S13a.x follow-ups
// (xx.hocon#27, E14); sr17 (sandwich) separates below-resolution ({a:2, c:1})
// from final-tree resolution ({a:2}); sr18 pins the two-layer merge form
// (S13a.12, xx.hocon#90).
func TestS13a13_SelfRefLookback_Fixtures(t *testing.T) {
	runFixtureGroup(t, fixtureGroup{name: "self-ref-lookback", gaps: dedicatedRunnerGaps["self-ref-lookback"]})
}

// TestS13a13_NestedPriorDoesNotCollideWithTopLevel is a regression test for the
// go-T3 fix: a nested self-ref overwrite (foo.a = ${?foo.a}bar) must NOT pollute
// r.priorValues under the bare leaf key "a", which would cause an unrelated
// top-level `a = ${?a}zzz` to incorrectly inherit "nested" as its prior value.
func TestS13a13_NestedPriorDoesNotCollideWithTopLevel(t *testing.T) {
	const src = `foo.a = "nested"` + "\n" + `foo.a = ${?foo.a}bar` + "\n" + `a = ${?a}zzz`
	cfg, err := hocon.ParseString(src)
	if err != nil {
		t.Fatalf("ParseString error: %v", err)
	}

	if got := cfg.GetString("foo.a"); got != "nestedbar" {
		t.Errorf("foo.a: got %q, want %q", got, "nestedbar")
	}
	if got := cfg.GetString("a"); got != "zzz" {
		t.Errorf("a: got %q, want %q (must NOT inherit nested prior via bare-key collision)", got, "zzz")
	}
}

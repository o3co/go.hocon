// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/o3co/go.hocon/internal/yamlscenario"
)

// zz01 stands for a fixture of an open xx.hocon PR: go reads a = 1, the
// scenario wants 2, so the integer getter and the int64 decode both fail.
const zz01Failing = `description: a stand-in known gap
sources:
  receiver:
    parseString: "a = 1"
build:
  - { op: take, source: receiver, as: r0 }
  - { op: resolve, this: r0, allowUnresolved: false, useSystemEnvironment: false, as: result }
expect:
  outcome: success
  isResolved: true
  getter:
    - { path: "a", expectInt: 2 }
`

func writeScenario(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// verdictOf runs the scenario at path as the known gap gap.
func verdictOf(t *testing.T, path string, gap knownGap) (failure, skip string) {
	t.Helper()
	return gapVerdict("zz01", gap, recordScenario(t, "zz01", path, gap.kinds))
}

// A known gap whose fixture is not published yet is neither a pass nor a fail;
// once the fixture is on disk, it is an ordinary typed gap.
func TestDeferredResolutionGapStates(t *testing.T) {
	gap := knownGap{"stand-in", []failureKind{failIntGetter, failIntDecode}}
	gaps := map[string]knownGap{"zz01": gap}

	t.Run("absent: not yet published", func(t *testing.T) {
		dir := t.TempDir()
		run, unpublished, err := planDRFixtures(dir, gaps)
		if err != nil {
			t.Fatal(err)
		}
		if len(run) != 0 || !slices.Equal(unpublished, []string{"zz01"}) {
			t.Fatalf("run=%v unpublished=%v, want no run and zz01 unpublished", run, unpublished)
		}
		// The real driver stays green: a skip, not a "listed gap passes".
		runDRFixtures(t, dir, gaps)
	})

	t.Run("present: an ordinary typed gap", func(t *testing.T) {
		dir := t.TempDir()
		path := writeScenario(t, dir, "zz01-stand-in.yaml", zz01Failing)
		run, unpublished, err := planDRFixtures(dir, gaps)
		if err != nil {
			t.Fatal(err)
		}
		if len(unpublished) != 0 || len(run) != 1 || run[0].id != "zz01" || run[0].gap == nil {
			t.Fatalf("run=%v unpublished=%v, want zz01 run with its gap", run, unpublished)
		}
		if failure, skip := verdictOf(t, path, gap); failure != "" || skip == "" {
			t.Fatalf("the gap should hold: failure=%q", failure)
		}
		runDRFixtures(t, dir, gaps)
	})

	dir := t.TempDir()
	failing := writeScenario(t, dir, "zz01-failing.yaml", zz01Failing)
	for _, tc := range []struct {
		name, path string
		gap        knownGap
		want       string
	}{
		{"a kind the gap does not list", failing,
			knownGap{"stand-in", []failureKind{failIntGetter}}, "not expected for this gap"},
		{"another kind than the gap's", failing,
			knownGap{"stand-in", []failureKind{failGetter}}, "not expected for this gap"},
		{"a listed kind that no longer fails", failing,
			knownGap{"stand-in", []failureKind{failIntGetter, failIntDecode, failJSON}}, "no longer fail"},
		{"the scenario passes", writeScenario(t, dir, "zz01-passing.yaml", strings.Replace(zz01Failing, "expectInt: 2", "expectInt: 1", 1)),
			gap, "passes — remove the entry"},
		{"a runner error", writeScenario(t, dir, "zz01-runner.yaml", strings.Replace(zz01Failing, "op: take", "op: bogus", 1)),
			gap, "failed for another reason"},
		{"an unknown getter key", writeScenario(t, dir, "zz01-key.yaml", strings.Replace(zz01Failing, "expectInt: 2", "expectInt: 2, expectBogus: 2", 1)),
			gap, "failed for another reason"},
		{"a runner failure under a gap that lists other", writeScenario(t, dir, "zz01-probe.yaml", strings.Replace(zz01Failing, "expectInt: 2", "probe: bool, expectError: TypeError", 1)),
			knownGap{"stand-in", []failureKind{failOther}}, "fix the entry"},
		{"a kind listed twice", failing,
			knownGap{"stand-in", []failureKind{failIntGetter, failIntDecode, failIntGetter}}, "fix the entry"},
		{"no kind", failing, knownGap{"stand-in", nil}, "fix the entry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure, _ := verdictOf(t, tc.path, tc.gap)
			if !strings.Contains(failure, tc.want) {
				t.Fatalf("failure = %q, want it to contain %q", failure, tc.want)
			}
		})
	}
}

// Every drKnownGaps entry is well formed, whether its fixture is on disk or
// not.
func TestDeferredResolutionGapEntries(t *testing.T) {
	for id, gap := range drKnownGaps {
		if err := checkGapEntry(gap); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
}

// A key the runner does not know, next to keys it knows, fails the run
// instead of being skipped (fixture-conventions, "Unknown keys"); so do an
// integer expectation that is not an integer (or null), and a second document.
func TestDeferredResolutionRejectsUnknownKeys(t *testing.T) {
	const passing = `description: reads a = 1
sources:
  receiver:
    parseString: "a = 1"
build:
  - { op: take, source: receiver, as: r0 }
  - { op: resolve, this: r0, as: result }
expect:
  outcome: success
  isResolved: true
  getter:
    - { path: "a", expectInt: 1 }
`
	dir := t.TempDir()
	if rec := recordScenario(t, "base", writeScenario(t, dir, "base.yaml", passing), nil); len(rec.failures) > 0 {
		t.Fatalf("the unmutated scenario fails: %v", rec.failures)
	}
	for name, mutated := range map[string]string{
		"getter key":                          strings.Replace(passing, "expectInt: 1 }", "expectInt: 1, expectBool: true }", 1),
		"expect key":                          strings.Replace(passing, "isResolved: true", "isResolved: true\n  expectBogus: 1", 1),
		"top key":                             strings.Replace(passing, "description:", "bogus: 1\ndescription:", 1),
		"step key":                            strings.Replace(passing, "as: r0 }", "as: r0, bogus: 1 }", 1),
		"float expectInt":                     strings.Replace(passing, "expectInt: 1 }", "expectInt: 1.9 }", 1),
		"string expectArray":                  strings.Replace(passing, `{ path: "a", expectInt: 1 }`, `{ path: "a", expectArray: ["x"] }`, 1),
		"second document":                     passing + "---\nbogus: 1\n",
		"null expectArray element":            strings.Replace(passing, `{ path: "a", expectInt: 1 }`, `{ path: "a", expectArray: [1, null] }`, 1),
		"quoted tagged expectInt":             strings.Replace(passing, "expectInt: 1 }", `expectInt: !!int "1" }`, 1),
		"null expectInt next to expectString": strings.Replace(passing, "expectInt: 1 }", "expectInt: 1 }\n    - { path: \"a\", expectString: \"1\", expectInt: null }", 1),
		"null getter entry":                   strings.Replace(passing, `    - { path: "a", expectInt: 1 }`, "    - { path: \"a\", expectInt: 1 }\n    - ~", 1),
		"merge key in a getter":               strings.Replace(passing, `{ path: "a", expectInt: 1 }`, `{ <<: {expectInt: ~}, path: "a", expectString: "1" }`, 1),
		"merge key in expect":                 strings.Replace(passing, "  outcome: success", "  <<: {errorAt: ~}\n  outcome: success", 1),
		"null expect key":                     strings.Replace(passing, "isResolved: true", "isResolved: true\n  errorAt: ~", 1),
		"overflowing tagged int":              strings.Replace(passing, "expectInt: 1 }", "expectInt: !!int 99999999999999999999 }", 1),
		"scalar expectArray":                  strings.Replace(passing, `{ path: "a", expectInt: 1 }`, `{ path: "a", expectArray: 1 }`, 1),
		"block tagged expectInt":              strings.Replace(passing, `    - { path: "a", expectInt: 1 }`, "    - path: a\n      expectInt: !!int |-\n        1", 1),
		"empty json":                          strings.Replace(passing, "isResolved: true", "isResolved: true\n  json: \"\"", 1),
		"empty errorCategory":                 strings.Replace(passing, "isResolved: true", "isResolved: true\n  errorCategory: ''", 1),
		"empty errorContains":                 strings.Replace(passing, "isResolved: true", "isResolved: true\n  errorContains: \"\"", 1),
		"empty getter":                        strings.Replace(passing, "  getter:\n    - { path: \"a\", expectInt: 1 }\n", "  getter: []\n", 1),
	} {
		t.Run(name, func(t *testing.T) {
			rec := recordScenario(t, "mut", writeScenario(t, dir, "mut.yaml", mutated), nil)
			if len(rec.failures) != 1 || !strings.Contains(rec.failures[0], "decode ") {
				t.Fatalf("failures = %v, want one decode failure", rec.failures)
			}
		})
	}
}

// An integer reached through an alias is still an integer.
func TestDeferredResolutionIntAlias(t *testing.T) {
	sc, err := yamlscenario.Decode([]byte("description: x\nexpect:\n  outcome: success\n  getter:\n    - { path: a, expectInt: &one 1 }\n    - { path: b, expectArray: [*one, 2] }\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := sc.Expect.Getter[1].ExpectArray; len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("expectArray = %v, want [1 2]", got)
	}
}

// Decode on documents without the usual shape: an error where the scenario
// cannot be read, never a panic.
func TestDeferredResolutionDecodeShapes(t *testing.T) {
	for _, tc := range []struct {
		name, doc string
		wantErr   bool
	}{
		{"empty document", "", true},
		{"YAML syntax error", "a: [", true},
		{"no expect", "description: x\n", false},
		{"expect is a scalar", "expect: 1\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := yamlscenario.Decode([]byte(tc.doc)); (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error: %v", err, tc.wantErr)
			}
		})
	}
}

// An expect key of the other outcome would be skipped, so it fails the
// scenario (go.hocon#245) with kind "other": no known gap absorbs it, even one
// that lists every kind the scenario otherwise fails with.
func TestDeferredResolutionRejectsOtherOutcomeKeys(t *testing.T) {
	const errorScenario = `description: a required substitution with no value
sources:
  receiver:
    parseString: "a = ${missing}"
    parseOptions: { resolveSubstitutions: false }
build:
  - { op: take, source: receiver, as: r0 }
  - { op: resolve, this: r0, allowUnresolved: false, useSystemEnvironment: false, as: result }
expect:
  outcome: error
  errorCategory: NotResolved
`
	// Bases that end in a fatal: every step succeeds under outcome: error,
	// and a step fails under outcome: success. The check runs first, so the
	// key is still reported, and a gap of the fatal's kind does not hide it.
	const noErrorScenario = `description: every step succeeds
sources:
  receiver:
    parseString: "a = 1"
build:
  - { op: take, source: receiver, as: r0 }
  - { op: resolve, this: r0, allowUnresolved: false, useSystemEnvironment: false, as: result }
expect:
  outcome: error
  errorCategory: ResolveError
`
	failingStepScenario := strings.Replace(errorScenario, "outcome: error\n  errorCategory: NotResolved\n", "outcome: success\n", 1)
	dir := t.TempDir()
	for _, tc := range []struct {
		name, base, mutated, want string
	}{
		{"isResolved on error, after a fatal", noErrorScenario, noErrorScenario + "  isResolved: false\n", "[isResolved] apply only to outcome: success"},
		{"errorCategory on success, after a fatal", failingStepScenario, failingStepScenario + "  errorCategory: NotResolved\n", "[errorCategory] apply only to outcome: error"},
		{"errorAt on success", zz01Failing, strings.Replace(zz01Failing, "isResolved: true", "isResolved: true\n  errorAt: 3", 1), "[errorAt] apply only to outcome: error"},
		{"errorCategory on success", zz01Failing, strings.Replace(zz01Failing, "isResolved: true", "isResolved: true\n  errorCategory: NotResolved", 1), "[errorCategory] apply only to outcome: error"},
		{"errorContains on success", zz01Failing, strings.Replace(zz01Failing, "isResolved: true", "isResolved: true\n  errorContains: x", 1), "[errorContains] apply only to outcome: error"},
		{"json on error", errorScenario, errorScenario + "  json: '{}'\n", "[json] apply only to outcome: success"},
		{"isResolved on error", errorScenario, errorScenario + "  isResolved: false\n", "[isResolved] apply only to outcome: success"},
		{"getter on error", errorScenario, errorScenario + "  getter:\n    - { path: \"a\", expectString: \"x\" }\n", "[getter] apply only to outcome: success"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Each base fails as a stand-in gap: zz01 with its integer reads,
			// the error scenario with its category (go reports ResolveError).
			gap := knownGap{"stand-in", []failureKind{failIntGetter, failIntDecode}}
			switch tc.base {
			case errorScenario:
				gap = knownGap{"stand-in", []failureKind{failErrorCategory}}
			case noErrorScenario:
				gap = knownGap{"stand-in", []failureKind{failErrorExpected}}
			case failingStepScenario:
				gap = knownGap{"stand-in", []failureKind{failStepError}}
			}
			if failure, _ := verdictOf(t, writeScenario(t, dir, "base.yaml", tc.base), gap); failure != "" {
				t.Fatalf("the unmutated gap should hold: %s", failure)
			}
			path := writeScenario(t, dir, "mut.yaml", tc.mutated)
			rec := recordScenario(t, "mut", path, gap.kinds)
			if len(rec.failures) != 1 || !strings.HasPrefix(rec.failures[0], "other (not expected for this gap): ") || !strings.Contains(rec.failures[0], tc.want) {
				t.Fatalf("failures = %v, want one \"other\" failure containing %q", rec.failures, tc.want)
			}
			if failure, _ := gapVerdict("mut", gap, rec); !strings.Contains(failure, "failed for another reason") {
				t.Fatalf("a gap absorbed the key: failure = %q", failure)
			}
		})
	}
}

// A json expectation on a config that stays unresolved is a JSON failure,
// not a skip (go.hocon#246), so a gap that lists only isResolved cannot hide
// it.
func TestDeferredResolutionJSONOnUnresolved(t *testing.T) {
	const scenario = `description: the config stays unresolved
sources:
  receiver:
    parseString: "a = 1\nb = ${missing}"
    parseOptions: { resolveSubstitutions: false }
build:
  - { op: take, source: receiver, as: r0 }
  - { op: resolve, this: r0, allowUnresolved: true, useSystemEnvironment: false, as: result }
expect:
  outcome: success
  isResolved: true
`
	dir := t.TempDir()
	isResolvedOnly := knownGap{"stand-in", []failureKind{failIsResolved}}
	if failure, _ := verdictOf(t, writeScenario(t, dir, "base.yaml", scenario), isResolvedOnly); failure != "" {
		t.Fatalf("without json, an isResolved-only gap should hold: %s", failure)
	}
	withJSON := strings.Replace(scenario, "isResolved: true", "isResolved: true\n  json: '{\"a\":1}'", 1)
	path := writeScenario(t, dir, "json.yaml", withJSON)
	if failure, _ := verdictOf(t, path, isResolvedOnly); !strings.Contains(failure, "JSON (not expected for this gap): scenario zz01: json expected, but the config is unresolved") {
		t.Fatalf("failure = %q, want the unresolved JSON reported", failure)
	}
	// A malformed expectation is a fixture error, not a JSON failure, so the
	// gap does not absorb it.
	malformed := writeScenario(t, dir, "bad.yaml", strings.Replace(withJSON, `'{"a":1}'`, `'{"a":'`, 1))
	if failure, _ := verdictOf(t, malformed, knownGap{"stand-in", []failureKind{failIsResolved, failJSON}}); !strings.Contains(failure, "is not valid JSON") ||
		!strings.Contains(failure, "failed for another reason") {
		t.Fatalf("failure = %q, want the malformed expectation reported unabsorbed", failure)
	}
	both := knownGap{"stand-in", []failureKind{failIsResolved, failJSON}}
	if failure, skip := verdictOf(t, path, both); failure != "" || skip == "" {
		t.Fatalf("a gap listing isResolved and JSON should hold: failure = %q", failure)
	}
	// json with isResolved: false can never pass: a broken scenario, which no
	// gap absorbs.
	contradiction := writeScenario(t, dir, "contra.yaml", strings.Replace(withJSON, "isResolved: true", "isResolved: false", 1))
	if failure, _ := verdictOf(t, contradiction, knownGap{"stand-in", []failureKind{failJSON}}); !strings.Contains(failure, "json is the resolved tree") ||
		!strings.Contains(failure, "failed for another reason") {
		t.Fatalf("failure = %q, want the contradiction reported as other", failure)
	}
}

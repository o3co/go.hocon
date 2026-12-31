// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

// The runner every xx.hocon fixture group shares.
//
// `make testdata` fetches each group into testdata/hocon/<group>/ and its
// sidecars into testdata/expected/<group>/; xx.hocon is their only source,
// and nothing under either directory is committed. runFixtureGroup lists the
// group's directory instead of naming fixtures, so a fixture xx.hocon adds is
// run as soon as it is fetched. A missing or empty directory fails the run.
//
// Each fixture <stem><ext> is checked against its one sidecar:
//
//   - <stem>-expected.json: it must load, to that JSON;
//   - <stem>.error or <stem>-expected-error.json: it must fail to load.
//
// Assertions of go.hocon's own (a getter's value, an error's wording) are
// overrides, keyed by fixture ID, run after the sidecar check. A fixture with
// neither a sidecar nor an override fails: it would otherwise pass unchecked.
// A `<id>-inner` stem without a sidecar is an include target, not a fixture.
//
// A fixture go.hocon does not pass yet is a typed known gap (knownGap, the
// mechanism the deferred-resolution runner uses): it holds only while the
// fixture fails with exactly the gap's kind, so a gap that closes fails the
// run until its entry is removed.

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	hocon "github.com/o3co/go.hocon"
	"github.com/o3co/go.hocon/internal/errcategory"
	"github.com/o3co/go.hocon/internal/testfixtures"
)

const (
	fixtureRoot  = "testdata/hocon"
	expectedRoot = "testdata/expected"
)

// expectationKinds are the kind: values an .expectation.md sidecar may have
// (xx.hocon docs/fixture-conventions.md, "Resolution-model fixtures"). A kind
// outside the list, a misspelled o3co-limit say, would make a limit case count
// as an ordinary one.
var expectationKinds = map[string]bool{
	"e23-order": true, "e23-view-reentry": true, "e23-memo": true, "e23-cycle-break": true,
	"o3co-J1": true, "o3co-J2": true, "o3co-J3": true, "o3co-J4": true, "o3co-J5": true,
	"o3co-J7": true, "o3co-J8": true, "o3co-J10": true, "o3co-limit": true,
}

// modelErrorClass starts the class line of an .error the reference model
// wrote; such a case has an .expectation.md, which says why.
const modelErrorClass = "Exception class: o3co reference model"

// caseExpectation is the kind of c's .expectation.md sidecar (next to the
// fixture), "" when it has none. A sidecar without a kind: line or with a kind
// outside expectationKinds, and an .error the reference model wrote with no
// sidecar, are fixture faults.
func caseExpectation(c fixtureCase, kind sidecarKind, sidecar string) (string, error) {
	path := filepath.Join(filepath.Dir(c.path), c.stem+".expectation.md")
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", err
		}
		if kind == errorSidecar {
			text, err := os.ReadFile(sidecar)
			if err != nil {
				return "", err
			}
			if strings.HasPrefix(string(text), modelErrorClass) {
				return "", fmt.Errorf("%s was written by the reference model, and %s has no .expectation.md to say why", sidecar, c.stem)
			}
		}
		return "", nil
	}
	for _, line := range strings.Split(string(data), "\n") {
		if k, ok := strings.CutPrefix(strings.TrimSpace(line), "kind:"); ok {
			k = strings.TrimSpace(k)
			if !expectationKinds[k] {
				return "", fmt.Errorf("%s: kind %q is not one of fixture-conventions' kinds", path, k)
			}
			return k, nil
		}
	}
	return "", fmt.Errorf("%s has no kind: line", path)
}

// fixtureCase is one fixture file of a group.
type fixtureCase struct {
	id, stem string
	path     string // the fixture file
	expected string // the group's sidecar directory
}

func (c fixtureCase) sidecar(suffix string) string {
	return filepath.Join(c.expected, c.stem+suffix)
}

// fixtureGroup is how one group runs. Keys of overrides, gaps, skips and
// inputs are fixture IDs, or whole stems where several fixtures share an ID
// (the Lightbend root mirror's test13-*).
type fixtureGroup struct {
	name       string // directory under testdata/hocon/; "" is the Lightbend root mirror
	ext        string // ".conf" when empty
	noExpected bool   // xx.hocon ships no testdata/expected/<name>/ (overrides only)

	// dir and expectedDir replace the fetched directories (the runner's own tests).
	dir, expectedDir string

	inputs    map[string]string                          // stem → why it is an input of other fixtures, not a fixture
	skips     map[string]string                          // key → why the fixture is not run
	prepare   func(t *testing.T, c fixtureCase)          // runs first (env-var-list's .env sidecar)
	load      func(c fixtureCase) (*hocon.Config, error) // hocon.ParseFile when nil
	check     func(t *testing.T, c fixtureCase)          // an assertion of go.hocon's own on every fixture; not a stand-in for a sidecar
	overrides map[string]func(t *testing.T, c fixtureCase)
	gaps      map[string]knownGap
}

func (g fixtureGroup) dirs() (dir, expected string) {
	dir, expected = g.dir, g.expectedDir
	if dir == "" {
		dir = filepath.Join(fixtureRoot, g.name)
	}
	if expected == "" {
		expected = filepath.Join(expectedRoot, g.name)
	}
	return dir, expected
}

// fixturePlan is what a group runs: its fixtures, and the gaps whose fixture
// is not on disk yet (not yet published: neither a pass nor a fail).
type fixturePlan struct {
	cases       []fixtureCase
	unpublished []string
}

// planFixtureGroup lists g's fixtures. It fails when the fetch is broken (a
// directory missing or empty) and when an entry of g is wrong: an override or
// skip that names no fixture, an input that names no file, a key two
// fixtures share, a gap whose kind is not a sidecar outcome, and a gap on a
// fixture that never runs (an input or an include target).
func planFixtureGroup(g fixtureGroup) (fixturePlan, error) {
	ext := g.ext
	if ext == "" {
		ext = ".conf"
	}
	dir, expected := g.dirs()
	stems, err := testfixtures.Stems(dir, ext)
	if err != nil {
		return fixturePlan{}, err
	}
	if !g.noExpected {
		if err := testfixtures.NonEmptyDir(expected); err != nil {
			return fixturePlan{}, err
		}
	}

	var plan fixturePlan
	var caseStems []string
	for _, s := range stems {
		c := fixtureCase{id: testfixtures.ID(s), stem: s, path: filepath.Join(dir, s+ext), expected: expected}
		if _, ok := g.inputs[s]; ok {
			continue
		}
		if kind, _, _ := findSidecar(c); kind == noSidecar && testfixtures.IsIncludeTarget(s) {
			continue
		}
		plan.cases = append(plan.cases, c)
		caseStems = append(caseStems, s)
	}
	if len(plan.cases) == 0 {
		return fixturePlan{}, fmt.Errorf("%s holds no fixture, only inputs and include targets — the fetch is broken; run `make testdata`", dir)
	}

	var problems []string
	keys := slices.Concat(slices.Collect(maps.Keys(g.overrides)), slices.Collect(maps.Keys(g.skips)))
	if unknown := testfixtures.Unknown(caseStems, keys); len(unknown) > 0 {
		problems = append(problems, fmt.Sprintf("override or skip %v names no fixture in %s", unknown, dir))
	}
	for _, k := range slices.Sorted(maps.Keys(g.inputs)) {
		if !slices.Contains(stems, k) {
			problems = append(problems, fmt.Sprintf("input %s names no file in %s", k, dir))
		}
	}
	byID := map[string]int{}
	for _, c := range plan.cases {
		byID[c.id]++
	}
	for _, k := range slices.Concat(keys, slices.Collect(maps.Keys(g.gaps))) {
		if byID[k] > 1 && !slices.Contains(caseStems, k) {
			problems = append(problems, fmt.Sprintf("key %s is the ID of %d fixtures: key them by stem", k, byID[k]))
		}
	}
	for _, k := range slices.Sorted(maps.Keys(g.gaps)) {
		if err := checkSidecarGapEntry(g.gaps[k]); err != nil {
			problems = append(problems, fmt.Sprintf("known gap %s: %v", k, err))
		}
		switch {
		case len(testfixtures.Unknown(caseStems, []string{k})) == 0:
		case len(testfixtures.Unknown(stems, []string{k})) == 0:
			problems = append(problems, fmt.Sprintf("known gap %s is on an input or include target, which never runs", k))
		default:
			plan.unpublished = append(plan.unpublished, k)
		}
	}
	if len(problems) > 0 {
		slices.Sort(problems)
		return fixturePlan{}, fmt.Errorf("%s: %s", dir, strings.Join(problems, "; "))
	}
	return plan, nil
}

// checkSidecarGapEntry requires a sidecar fixture's gap to list one kind,
// the outcome a sidecar check can have.
func checkSidecarGapEntry(gap knownGap) error {
	if err := checkGapEntry(gap); err != nil {
		return err
	}
	if len(gap.kinds) != 1 || !slices.Contains(sidecarGapKinds, gap.kinds[0]) {
		return fmt.Errorf("lists %v; a sidecar fixture fails with one of %q", gap.kinds, sidecarGapKinds)
	}
	return nil
}

// lookup finds c's entry in m: by stem, then by ID.
func lookup[V any](m map[string]V, c fixtureCase) (V, bool) {
	if v, ok := m[c.stem]; ok {
		return v, true
	}
	v, ok := m[c.id]
	return v, ok
}

// runFixtureGroup runs every fixture of g as a subtest named by its stem.
func runFixtureGroup(t *testing.T, g fixtureGroup) {
	t.Helper()
	plan, err := planFixtureGroup(g)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range plan.cases {
		t.Run(c.stem, func(t *testing.T) { runFixtureCase(t, g, c) })
	}
	for _, k := range plan.unpublished {
		t.Run(k, func(t *testing.T) { t.Skipf("known gap, fixture not yet published (%s)", g.gaps[k].reason) })
	}
}

func runFixtureCase(t *testing.T, g fixtureGroup, c fixtureCase) {
	t.Helper()
	// Every case runs: the runner contract has no skip by name (a
	// -pending-step-b case is checked like any other). The one exception is
	// the go-C table's not-run list (goc_limits_test.go): a case that,
	// without §10.3, theoretically does unbounded work.
	if _, ok := goCNotRun[g.name+"/"+c.id]; ok {
		skipUntilGoC(t, g.name+"/"+c.id)
	}
	if reason, ok := lookup(g.skips, c); ok {
		t.Skip(reason)
	}
	if g.prepare != nil {
		g.prepare(t, c)
	}
	kind, sidecar, err := findSidecar(c)
	if err != nil {
		t.Fatal(err)
	}
	override, hasOverride := lookup(g.overrides, c)
	gap, isGap := lookup(g.gaps, c)
	if problem := unsidecarredProblem(c, kind, hasOverride, isGap); problem != "" {
		t.Fatal(problem)
	}
	expectation, err := caseExpectation(c, kind, sidecar)
	if err != nil {
		t.Fatal(err)
	}
	var gapSkip string
	if kind != noSidecar {
		var kinds []failureKind
		if isGap {
			kinds = gap.kinds
		}
		rec := recordRun(t, kinds, func(st scenarioT) { checkSidecar(st, g, c, kind, sidecar, expectation) })
		if isGap {
			failure, skip := gapVerdict(c.stem, gap, rec)
			if failure == "" {
				pin, _ := lookup(corpusGapPins[g.name], c)
				failure = pinVerdict(c.stem, pin, rec)
			}
			if failure != "" {
				t.Fatal(failure)
			}
			gapSkip = skip
		} else if len(rec.failures) > 0 {
			t.Fatal(strings.Join(rec.failures, "\n"))
		}
	}
	if g.check != nil {
		g.check(t, c)
	}
	if hasOverride {
		override(t, c)
	}
	if gapSkip != "" {
		t.Skip(gapSkip)
	}
}

// unsidecarredProblem is why fixture c cannot run, or "": a fixture with no
// sidecar needs an override (a group-wide check does not stand in for one,
// since it may assert nothing on such a fixture), and cannot be a known gap,
// which types a sidecar outcome.
func unsidecarredProblem(c fixtureCase, kind sidecarKind, hasOverride, isGap bool) string {
	switch {
	case kind != noSidecar:
		return ""
	case isGap:
		return fmt.Sprintf("%s: a known gap types a sidecar outcome, and %s has no sidecar in %s", c.id, c.stem, c.expected)
	case !hasOverride:
		return fmt.Sprintf("%s has no sidecar in %s and no override: it would pass unchecked", c.path, c.expected)
	}
	return ""
}

type sidecarKind int

const (
	noSidecar sidecarKind = iota
	jsonSidecar
	errorSidecar
)

// findSidecar returns c's sidecar. More than one is a fixture-author error.
func findSidecar(c fixtureCase) (sidecarKind, string, error) {
	var found []string
	kind := noSidecar
	for _, s := range []struct {
		suffix string
		kind   sidecarKind
	}{{"-expected.json", jsonSidecar}, {".error", errorSidecar}, {"-expected-error.json", errorSidecar}} {
		if p := c.sidecar(s.suffix); fileExists(p) {
			found = append(found, p)
			kind = s.kind
		}
	}
	switch len(found) {
	case 0:
		return noSidecar, "", nil
	case 1:
		return kind, found[0], nil
	}
	return noSidecar, "", fmt.Errorf("%s has %d sidecars %v; want one", c.stem, len(found), found)
}

// checkSidecar checks c against its sidecar, reporting each failure with the
// kind a known gap types it by: failErrorExpected (an error sidecar, and the
// fixture loads), failNotLimit (an o3co-limit case, by its expectation, fails
// with another error than a resolution limit: resolution-model's runner
// contract), failErrorCategory (it fails with another category than the
// sidecar's), failStepError (a JSON sidecar, and the fixture fails to load)
// or failJSON (it loads, to another value). An error sidecar without a
// category is a fault of the fixture: it fails before the fixture loads, and
// no gap accepts it.
func checkSidecar(st scenarioT, g fixtureGroup, c fixtureCase, kind sidecarKind, sidecar, expectation string) {
	st.Helper()
	load := g.load
	if load == nil {
		load = func(c fixtureCase) (*hocon.Config, error) { return hocon.ParseFile(c.path) }
	}
	var wantCat fixtureCategory
	if kind == errorSidecar {
		var ferr error
		if wantCat, ferr = sidecarCategory(sidecar); ferr != nil {
			st.Fatalf("%v", ferr)
			return
		}
	}
	cfg, err := load(c)
	if kind == errorSidecar {
		switch got := categoryOf(err); {
		case err == nil:
			reportFailure(st, failErrorExpected, "%s loads, and %s expects an error", c.path, sidecar)
		case got == catNone:
			// an error of no category (an internal error, a crash) is never a
			// gap, an o3co-limit case's included
			reportFailure(st, failOther, "%s: want %s, got an error of no category (%T %v)", c.path, wantCat.scenarioName(), err, err)
		case expectation == "o3co-limit" && got != catResolutionLimit:
			reportFailure(st, failNotLimit, "%s: %v (an o3co-limit case must fail with its resolution-limit error)", c.path, err)
		case got != wantCat:
			reportFailure(st, failErrorCategory, "%s: want %s, got %q (%T %v)", c.path, wantCat.scenarioName(), got.scenarioName(), err, err)
		}
		return
	}
	if err != nil {
		fatalFailure(st, failStepError, "%s: %v (%s expects it to load)", c.path, err, sidecar)
	}
	data, err := os.ReadFile(sidecar)
	if err != nil {
		st.Fatalf("%v", err)
	}
	var want any
	if err := json.Unmarshal(data, &want); err != nil {
		st.Fatalf("%s: %v", sidecar, err)
	}
	got := make(map[string]any)
	if err := cfg.Unmarshal(&got); err != nil {
		fatalFailure(st, failStepError, "%s: Unmarshal: %v", c.path, err)
	}
	if !jsonEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(normalizeForJSON(got), "", "  ")
		wantJSON, _ := json.MarshalIndent(want, "", "  ")
		reportFailure(st, failJSON, "%s: mismatch\ngot:\n%s\nwant:\n%s", c.path, gotJSON, wantJSON)
	}
}

// sidecarCategory is the category an error sidecar names: the Category line of
// an .error (its second line), or the category of a -expected-error.json. A
// missing or unknown category is a fault of the fixture.
func sidecarCategory(sidecar string) (fixtureCategory, error) {
	data, err := os.ReadFile(sidecar)
	if err != nil {
		return catNone, err
	}
	var name string
	if strings.HasSuffix(sidecar, "-expected-error.json") {
		var rec struct {
			Category string `json:"category"`
		}
		if err := json.Unmarshal(data, &rec); err != nil {
			return catNone, fmt.Errorf("%s: %v", sidecar, err)
		}
		name = rec.Category
	} else if lines := strings.Split(string(data), "\n"); len(lines) > 1 {
		if n, ok := strings.CutPrefix(lines[1], "Category: "); ok {
			name = n
		}
	}
	c, ok := errcategory.ByName(name)
	if !ok {
		return catNone, fmt.Errorf("%s names no error category (%q): a fault of the fixture", sidecar, name)
	}
	return fixtureCategory(c), nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

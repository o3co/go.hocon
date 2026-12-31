// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

// Tests of runFixtureGroup's planning and verdicts, on synthetic groups.

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	hocon "github.com/o3co/go.hocon"
	"github.com/o3co/go.hocon/internal/errcategory"
)

// syntheticGroup writes files (name → content) into a fixture directory and
// an expected directory, and returns a group over them.
func syntheticGroup(t *testing.T, fixtures, expected map[string]string) fixtureGroup {
	t.Helper()
	g := fixtureGroup{name: "synthetic", dir: t.TempDir(), expectedDir: t.TempDir()}
	for dir, files := range map[string]map[string]string{g.dir: fixtures, g.expectedDir: expected} {
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return g
}

func planStems(p fixturePlan) []string {
	var stems []string
	for _, c := range p.cases {
		stems = append(stems, c.stem)
	}
	return stems
}

func TestFixtureGroupPlan(t *testing.T) {
	g := syntheticGroup(t,
		map[string]string{
			"zz01-a.conf": "a = 1", "zz01-inner.conf": "b = 2", "zz02-b.conf": "a = 2",
			"zz03-input.conf": "c = 3", "zz04-inner.conf": "d = 4", "README.md": "",
		},
		map[string]string{"zz01-a-expected.json": `{"a":1}`, "zz02-b.error": "", "zz04-inner-expected.json": `{"d":4}`})
	g.inputs = map[string]string{"zz03-input": "an input"}
	g.gaps = map[string]knownGap{"zz09": {"stand-in", []failureKind{failJSON}}}
	plan, err := planFixtureGroup(g)
	if err != nil {
		t.Fatal(err)
	}
	// zz01-inner has no sidecar: an include target. zz04-inner has one: a fixture.
	if got, want := planStems(plan), []string{"zz01-a", "zz02-b", "zz04-inner"}; !slices.Equal(got, want) {
		t.Errorf("cases = %v, want %v", got, want)
	}
	if !slices.Equal(plan.unpublished, []string{"zz09"}) {
		t.Errorf("unpublished = %v, want [zz09] (a gap whose fixture is not on disk yet)", plan.unpublished)
	}
}

// A broken fetch and a wrong entry each fail the plan.
func TestFixtureGroupPlanErrors(t *testing.T) {
	ok := map[string]string{
		"zz01-a.conf": "a = 1", "zz01-a.x.conf": "a = 2", "zz02-inner.conf": "b = 1", "zz04-input.conf": "d = 1",
	}
	sidecars := map[string]string{"zz01-a-expected.json": `{"a":1}`}
	for _, tc := range []struct {
		name   string
		mutate func(g *fixtureGroup)
		want   string
	}{
		{"missing directory", func(g *fixtureGroup) { g.dir = filepath.Join(g.dir, "absent") }, "is missing"},
		{"no fixture", func(g *fixtureGroup) { g.ext = ".yaml" }, "holds no *.yaml"},
		{"missing expected directory", func(g *fixtureGroup) { g.expectedDir = filepath.Join(g.expectedDir, "absent") }, "is missing"},
		{"override names no fixture", func(g *fixtureGroup) {
			g.overrides = map[string]func(*testing.T, fixtureCase){"zz07": nil}
		}, "[zz07] names no fixture"},
		{"override for an include target", func(g *fixtureGroup) {
			g.overrides = map[string]func(*testing.T, fixtureCase){"zz02": nil}
		}, "[zz02] names no fixture"},
		{"input names no file", func(g *fixtureGroup) { g.inputs = map[string]string{"zz08-gone": "x"} }, "input zz08-gone names no file"},
		{"gap on an include target", func(g *fixtureGroup) {
			g.gaps = map[string]knownGap{"zz02-inner": {"stand-in", []failureKind{failJSON}}}
		}, "on an input or include target"},
		{"gap on an input", func(g *fixtureGroup) {
			g.inputs = map[string]string{"zz04-input": "x"}
			g.gaps = map[string]knownGap{"zz04": {"stand-in", []failureKind{failJSON}}}
		}, "on an input or include target"},
		{"key two fixtures share", func(g *fixtureGroup) { g.skips = map[string]string{"zz01": "x"} }, "ID of 2 fixtures"},
		{"gap of no sidecar kind", func(g *fixtureGroup) {
			g.gaps = map[string]knownGap{"zz01-a": {"stand-in", []failureKind{failGetter}}}
		}, "a sidecar fixture fails with one of"},
		{"gap of two kinds", func(g *fixtureGroup) {
			g.gaps = map[string]knownGap{"zz01-a": {"stand-in", []failureKind{failJSON, failStepError}}}
		}, "a sidecar fixture fails with one of"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := syntheticGroup(t, ok, sidecars)
			tc.mutate(&g)
			if _, err := planFixtureGroup(g); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
	t.Run("only include targets", func(t *testing.T) {
		g := syntheticGroup(t, map[string]string{"zz01-inner.conf": ""}, sidecars)
		if _, err := planFixtureGroup(g); err == nil || !strings.Contains(err.Error(), "holds no fixture") {
			t.Fatalf("err = %v", err)
		}
	})
}

// errorText is an .error sidecar naming category.
func errorText(category string) string {
	return "Exception class: X\nCategory: " + category + "\nMessage: m\n"
}

// The sidecar check types each failure the way a known gap lists it, and a
// gap holds only while the fixture fails with exactly its kind.
func TestFixtureGroupSidecarVerdicts(t *testing.T) {
	g := syntheticGroup(t,
		map[string]string{
			"zz01-ok.conf": "a = 1", "zz02-mismatch.conf": "a = 2", "zz03-loads.conf": "a = 1",
			"zz04-fails.conf": "a = ${missing}", "zz05-two.conf": "a = 1",
			"zz06-category.conf": "a = ${missing}", "zz07-no-category.conf": "a = ${missing}",
			"zz08-right.conf": "a = ${missing}", "zz09-legacy.conf": "a = ${missing}", "zz10-no-prefix.conf": "a = ${a}",
		},
		map[string]string{
			"zz01-ok-expected.json": `{"a":1}`, "zz02-mismatch-expected.json": `{"a":1}`, "zz03-loads.error": errorText("ResolveError"),
			"zz04-fails-expected.json": `{"a":1}`, "zz05-two-expected.json": `{"a":1}`, "zz05-two.error": "",
			"zz06-category.error": errorText("CycleError"), "zz07-no-category.error": "Exception class: X\nMessage: m\n",
			"zz10-no-prefix.error": "Exception class: X\nCycleError\nMessage: m\n",
			"zz08-right.error":     errorText("ResolveError"), "zz09-legacy-expected-error.json": `{"category":"CycleError"}`,
		})
	plan, err := planFixtureGroup(fixtureGroup{name: g.name, dir: g.dir, expectedDir: g.expectedDir})
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]fixtureCase{}
	for _, c := range plan.cases {
		cases[c.id] = c
	}
	run := func(id string, kinds []failureKind) *gapRecorder {
		c := cases[id]
		kind, sidecar, err := findSidecar(c)
		if err != nil {
			t.Fatal(err)
		}
		return recordRun(t, kinds, func(st scenarioT) { checkSidecar(st, g, c, kind, sidecar, "") })
	}

	if rec := run("zz01", nil); len(rec.failures) > 0 {
		t.Errorf("zz01 passes, got %v", rec.failures)
	}
	for _, id := range []string{"zz01", "zz08"} {
		if rec := run(id, nil); len(rec.failures) > 0 {
			t.Errorf("%s passes, got %v", id, rec.failures)
		}
	}
	for id, want := range map[string]failureKind{
		"zz02": failJSON, "zz03": failErrorExpected, "zz04": failStepError, "zz06": failErrorCategory, "zz09": failErrorCategory,
	} {
		gap := knownGap{"stand-in", []failureKind{want}}
		if failure, skip := gapVerdict(id, gap, run(id, gap.kinds)); failure != "" || skip == "" {
			t.Errorf("%s: a gap of kind %q should hold, got failure %q", id, want, failure)
		}
		if rec := run(id, nil); len(rec.failures) != 1 || !strings.HasPrefix(rec.failures[0], want.String()+": ") {
			t.Errorf("%s without a gap: failures = %v, want one %q failure", id, rec.failures, want)
		}
	}
	for _, tc := range []struct {
		id   string
		gap  knownGap
		want string
	}{
		{"zz01", knownGap{"stand-in", []failureKind{failJSON}}, "passes — remove the entry"},
		{"zz02", knownGap{"stand-in", []failureKind{failStepError}}, "not expected for this gap"},
		{"zz04", knownGap{"stand-in", []failureKind{failJSON}}, "not expected for this gap"},
	} {
		if failure, _ := gapVerdict(tc.id, tc.gap, run(tc.id, tc.gap.kinds)); !strings.Contains(failure, tc.want) {
			t.Errorf("%s under %v: failure = %q, want it to contain %q", tc.id, tc.gap.kinds, failure, tc.want)
		}
	}
	// An error sidecar without a category is a fault of the fixture: no gap
	// holds it, whatever its kinds.
	gap := knownGap{"stand-in", []failureKind{failErrorCategory, failErrorExpected}}
	for _, id := range []string{"zz07", "zz10"} { // no Category line; a category name without its "Category: "
		if failure, _ := gapVerdict(id, gap, run(id, gap.kinds)); !strings.Contains(failure, "names no error category") {
			t.Errorf("%s under a gap: failure = %q, want the fixture fault", id, failure)
		}
	}
	if _, _, err := findSidecar(cases["zz05"]); err == nil || !strings.Contains(err.Error(), "2 sidecars") {
		t.Errorf("zz05 has two sidecars: err = %v", err)
	}
}

// A fixture without a sidecar runs only under an override; a group-wide check
// does not stand in for one, and a known gap cannot type it.
func TestFixtureGroupUnsidecarred(t *testing.T) {
	c := fixtureCase{id: "zz01", stem: "zz01-a", path: "zz01-a.conf", expected: "exp"}
	for _, tc := range []struct {
		name               string
		kind               sidecarKind
		hasOverride, isGap bool
		want               string
	}{
		{"sidecar", jsonSidecar, false, false, ""},
		{"sidecar and gap", errorSidecar, false, true, ""},
		{"override", noSidecar, true, false, ""},
		{"nothing", noSidecar, false, false, "would pass unchecked"},
		{"gap", noSidecar, true, true, "a known gap types a sidecar outcome"},
	} {
		got := unsidecarredProblem(c, tc.kind, tc.hasOverride, tc.isGap)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: problem = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A corpus gap awaiting an xx.hocon PR, keyed by the stem the PR publishes:
// absent (the case not on disk yet), it is not yet published, which neither
// passes nor fails; present, it holds like any gap,
// and the awaiting entry is dead. Only a gap that awaits a PR may be
// unpublished, and only an unpublished one may await a PR.
func TestCorpusGapAwaitingXX(t *testing.T) {
	gaps := map[string]knownGap{"zz03-x": {"stand-in", []failureKind{failJSON}}}
	awaiting := map[string]string{"zz03-x": "stand-in PR"}

	t.Run("absent: not yet published", func(t *testing.T) {
		g := syntheticGroup(t, map[string]string{"zz01-a.conf": "a = 1"},
			map[string]string{"zz01-a-expected.json": `{"a":1}`})
		g.gaps = gaps
		plan, err := planFixtureGroup(g)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(plan.unpublished, []string{"zz03-x"}) {
			t.Fatalf("unpublished = %v, want [zz03-x]", plan.unpublished)
		}
		if stray := strayCorpusGaps(plan.unpublished, awaiting); len(stray) != 0 {
			t.Errorf("stray = %v, want none: the gap awaits its PR", stray)
		}
		if stray := strayCorpusGaps(plan.unpublished, nil); !slices.Equal(stray, []string{"zz03-x"}) {
			t.Errorf("stray = %v, want [zz03-x]: an unpublished gap that awaits no PR", stray)
		}
		if published := publishedAwaitingGaps(plan, awaiting); len(published) != 0 {
			t.Errorf("published = %v, want none: the case is not on disk yet", published)
		}
		runFixtureGroup(t, g) // a skip, not a "listed gap passes"
	})

	t.Run("present: an ordinary typed gap, the awaiting entry dead", func(t *testing.T) {
		g := syntheticGroup(t, map[string]string{"zz01-a.conf": "a = 1", "zz03-x.conf": "c = 1"},
			map[string]string{"zz01-a-expected.json": `{"a":1}`, "zz03-x-expected.json": `{"c":2}`})
		g.gaps = gaps
		plan, err := planFixtureGroup(g)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.unpublished) != 0 || !slices.Equal(planStems(plan), []string{"zz01-a", "zz03-x"}) {
			t.Fatalf("cases = %v, unpublished = %v, want zz03-x run", planStems(plan), plan.unpublished)
		}
		if published := publishedAwaitingGaps(plan, awaiting); !slices.Equal(published, []string{"zz03-x"}) {
			t.Errorf("published = %v, want [zz03-x]: the PR merged, so the awaiting entry is dead", published)
		}
		if published := publishedAwaitingGaps(plan, nil); len(published) != 0 {
			t.Errorf("published = %v, want none: nothing awaits a PR", published)
		}
		runFixtureGroup(t, g) // the gap holds: zz03-x fails with failJSON
	})
}

// A -pending-step-b case is planned and run like any other: the runner
// contract skips no case by name.
func TestFixtureGroupPendingStepBRuns(t *testing.T) {
	g := syntheticGroup(t, map[string]string{"zz03-x-pending-step-b.conf": "c = 1"},
		map[string]string{"zz03-x-pending-step-b-expected.json": `{"c":2}`})
	g.gaps = map[string]knownGap{"zz03": {"stand-in", []failureKind{failJSON}}}
	plan, err := planFixtureGroup(g)
	if err != nil {
		t.Fatalf("a gap on a -pending-step-b case is an ordinary gap: %v", err)
	}
	if !slices.Equal(planStems(plan), []string{"zz03-x-pending-step-b"}) {
		t.Fatalf("cases = %v", planStems(plan))
	}
	runFixtureGroup(t, g) // the gap holds: the case runs and fails with failJSON
}

// The .expectation.md sidecar: its kind must be one fixture-conventions
// lists, a reference-model .error needs one, and an o3co-limit .error case
// must fail with a resolution-limit error (failNotLimit otherwise).
func TestFixtureGroupExpectation(t *testing.T) {
	model := modelErrorClass + " (generate/reference-model, not Lightbend)\nCategory: ResolutionLimit\nMessage: x\n"
	for _, tc := range []struct {
		name        string
		expectation string // "" for no sidecar
		errorText   string // the .error
		want        string // the kind, or the start of the error
		wantErr     bool
	}{
		{"no sidecar, a Lightbend .error", "", "Exception class: com.typesafe.config.ConfigException$Parse\n", "", false},
		{"no sidecar, a model .error", "", model, "was written by the reference model", true},
		{"a kind", "# x\n\nkind: o3co-limit\nlightbend-1.4.10: none\n", model, "o3co-limit", false},
		{"a misspelled kind", "kind: o3co-limt\n", model, `kind "o3co-limt" is not one of`, true},
		{"no kind line", "# x\n", model, "has no kind: line", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"zz01-a.conf": "a = ${missing}"}
			if tc.expectation != "" {
				files["zz01-a.expectation.md"] = tc.expectation
			}
			g := syntheticGroup(t, files, map[string]string{"zz01-a.error": tc.errorText})
			plan, err := planFixtureGroup(g)
			if err != nil {
				t.Fatal(err)
			}
			c := plan.cases[0]
			kind, sidecar, err := findSidecar(c)
			if err != nil {
				t.Fatal(err)
			}
			got, err := caseExpectation(c, kind, sidecar)
			if (err != nil) != tc.wantErr || err != nil && !strings.Contains(err.Error(), tc.want) || err == nil && got != tc.want {
				t.Fatalf("kind = %q, err = %v; want %q (error: %v)", got, err, tc.want, tc.wantErr)
			}
		})
	}

	g := syntheticGroup(t, map[string]string{"zz01-a.conf": "a = ${missing}", "zz02-b.conf": "a = 1"},
		map[string]string{"zz01-a.error": model, "zz02-b.error": model})
	plan, err := planFixtureGroup(g)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range plan.cases {
		rec := recordRun(t, nil, func(st scenarioT) { checkSidecar(st, g, c, errorSidecar, c.sidecar(".error"), "o3co-limit") })
		want := map[string]string{"zz01": "not a limit error: ", "zz02": "error expected: "}[c.id]
		if len(rec.failures) != 1 || !strings.HasPrefix(rec.failures[0], want) {
			t.Errorf("%s: failures = %v, want one %q failure", c.id, rec.failures, want)
		}
		// A resolution-limit error passes an o3co-limit case.
		lg := g
		lg.load = func(fixtureCase) (*hocon.Config, error) {
			return nil, &hocon.ResolveError{Message: "x: " + errcategory.LimitText + ": more than 100000 lookups"}
		}
		if rec := recordRun(t, nil, func(st scenarioT) { checkSidecar(st, lg, c, errorSidecar, c.sidecar(".error"), "o3co-limit") }); len(rec.failures) != 0 {
			t.Errorf("%s with a limit error: failures = %v", c.id, rec.failures)
		}
		// An error of no category is failOther even in an o3co-limit case: no
		// gap (a failNotLimit one included) holds it.
		ng := g
		ng.load = func(fixtureCase) (*hocon.Config, error) { return nil, errors.New("a crash") }
		if rec := recordRun(t, []failureKind{failNotLimit}, func(st scenarioT) {
			checkSidecar(st, ng, c, errorSidecar, c.sidecar(".error"), "o3co-limit")
		}); len(rec.mismatches) != 0 || len(rec.failures) != 1 {
			t.Errorf("%s with an error of no category: mismatches %v, failures %v; want one failure of no gap kind", c.id, rec.mismatches, rec.failures)
		}
		// Without the o3co-limit kind, the sidecar's category decides:
		// zz01's undefined substitution is not its ResolutionLimit.
		rec = recordRun(t, nil, func(st scenarioT) { checkSidecar(st, g, c, errorSidecar, c.sidecar(".error"), "o3co-J1") })
		if c.id == "zz01" && (len(rec.failures) != 1 || !strings.HasPrefix(rec.failures[0], failErrorCategory.String()+": ")) {
			t.Errorf("%s under another kind: failures = %v, want one error category failure", c.id, rec.failures)
		}
	}
}

// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

// The xx.hocon fixture groups that have no runner of their own, and the
// inventory that keeps every fetched group run.
//
// Every directory under testdata/hocon/ is run by a dedicated runner
// (dedicatedGroups, which names its file), holds inputs that are not cases
// (notRunGroups), or is run here by TestXXCorpusFixtures. A group xx.hocon
// adds is therefore run as soon as it is fetched, with no change to this
// file; it cannot sit on disk unrun.

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	hocon "github.com/o3co/go.hocon"
	"github.com/o3co/go.hocon/internal/testfixtures"
)

// dedicatedRunner is the test file that runs a group, and the text that
// shows it reads the group's directory: `<group>"` unless marker is set. The
// marker check is a cheap guard against a runner that was removed or renamed,
// not a proof that the runner enumerates the group: runFixtureGroup and the
// testfixtures guards do that.
type dedicatedRunner struct {
	file, marker string
}

var dedicatedGroups = map[string]dedicatedRunner{
	"array-root":             {file: "s3_5_array_root_test.go"},
	"byte-single-letter":     {file: "s21_4_bsl_test.go"},
	"concat-errors":          {file: "internal/resolver/concat_errors_test.go"},
	"deferred-resolution":    {file: "deferred_resolution_fixture_test.go"},
	"empty-file":             {file: "s3_1_empty_file_test.go"},
	"env-var-list":           {file: "s13c_env_var_list_test.go"},
	"equiv01":                {file: "lightbend_test.go", marker: `"equiv[0-9][0-9]"`},
	"equiv02":                {file: "lightbend_test.go", marker: `"equiv[0-9][0-9]"`},
	"equiv03":                {file: "lightbend_test.go", marker: `"equiv[0-9][0-9]"`},
	"equiv04":                {file: "lightbend_test.go", marker: `"equiv[0-9][0-9]"`},
	"equiv05":                {file: "lightbend_test.go", marker: `"equiv[0-9][0-9]"`},
	"include-optional-prior": {file: "issue115_include_optional_prior_test.go"},
	"include-package":        {file: "e11_include_package_test.go"},
	"include-reservation":    {file: "internal/parser/include_reservation_test.go"},
	"key-hyphen-position":    {file: "e13_key_hyphen_position_test.go"},
	"numeric-obj-array":      {file: "numeric_array_test.go"},
	"optional-cycle-repeat":  {file: "issue218_optional_cycle_reentry_test.go"},
	"path-empty-segment":     {file: "issue68_path_empty_segment_test.go"},
	"path-expr-whitespace":   {file: "e13_path_expr_whitespace_test.go"},
	"properties-conflict":    {file: "s23_4_pc_test.go"},
	"properties-syntax":      {file: "s23_5_6_ps_test.go"},
	"quoted-control":         {file: "issue130_quoted_control_test.go"},
	"self-ref-lookback":      {file: "s13a13_self_ref_lookback_test.go"},
	"subst-tokenize":         {file: "lightbend_test.go"},
	"units-default":          {file: "spec_s18_units_default_test.go"},
	"unquoted-forbidden":     {file: "issue68_path_empty_segment_test.go"},
	"unquoted-parens":        {file: "s8_unquoted_parens_test.go"},
	"unquoted-starts":        {file: "s8_unquoted_starts_test.go"},
}

// notRunGroups hold inputs, not cases.
var notRunGroups = map[string]string{
	"beanconfig": "Lightbend's ConfigBeanFactory input; xx.hocon ships no expected output for it",
	"subdir":     "include targets of the root mirror's file-include.conf (TestLightbendRootMirror)",
}

// fetchedGroups lists the group directories under testdata/hocon/, failing
// on a broken fetch.
func fetchedGroups(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(fixtureRoot)
	if err != nil {
		t.Fatalf("%s is missing (%v) — run `make testdata` to fetch it from xx.hocon", fixtureRoot, err)
	}
	var groups []string
	for _, e := range entries {
		if e.IsDir() {
			groups = append(groups, e.Name())
		}
	}
	if len(groups) == 0 {
		t.Fatalf("%s holds no fixture group — the fetch is broken; run `make testdata`", fixtureRoot)
	}
	return groups
}

// corpusGroups are the fetched groups with no dedicated runner.
func corpusGroups(t *testing.T) []string {
	t.Helper()
	var groups []string
	for _, g := range fetchedGroups(t) {
		_, dedicated := dedicatedGroups[g]
		_, notRun := notRunGroups[g]
		if !dedicated && !notRun {
			groups = append(groups, g)
		}
	}
	return groups
}

// TestFixtureInventory checks the lists above against the fetch: each listed
// group is on disk (a group xx.hocon renames or removes is noticed instead of
// listed forever), each dedicated runner reads its group, and each corpus gap
// names a group the corpus runs.
func TestFixtureInventory(t *testing.T) {
	fetched := fetchedGroups(t)
	for g, r := range dedicatedGroups {
		if !slices.Contains(fetched, g) {
			t.Errorf("dedicated group %s (%s) is not under %s", g, r.file, fixtureRoot)
		}
		src, err := os.ReadFile(filepath.FromSlash(r.file))
		if err != nil {
			t.Errorf("dedicated group %s: runner %v", g, err)
			continue
		}
		marker := r.marker
		if marker == "" {
			marker = g + `"`
		}
		if !strings.Contains(string(src), marker) {
			t.Errorf("dedicated group %s: %s does not read it (no %s)", g, r.file, marker)
		}
		if _, ok := notRunGroups[g]; ok {
			t.Errorf("group %s is both dedicated and not run", g)
		}
	}
	for g := range notRunGroups {
		if !slices.Contains(fetched, g) {
			t.Errorf("not-run group %s is not under %s", g, fixtureRoot)
		}
	}
	corpus := corpusGroups(t)
	for g := range corpusGaps {
		if !slices.Contains(corpus, g) {
			t.Errorf("corpusGaps lists %s, which the corpus does not run", g)
		}
	}
	for _, g := range corpus {
		// The corpus runs .conf cases only; another fixture kind would sit
		// on disk unrun.
		entries, err := os.ReadDir(filepath.Join(fixtureRoot, g))
		if err != nil {
			t.Error(err)
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".conf") && !strings.HasSuffix(e.Name(), ".md") {
				t.Errorf("corpus group %s holds %s, which the corpus runner does not run: give the group a dedicated runner", g, e.Name())
			}
		}
		// Corpus gaps are measured on the fetched tree, so each names a case
		// on disk; one that does not is a typo or a case xx.hocon removed.
		plan, err := planFixtureGroup(fixtureGroup{name: g, gaps: corpusGaps[g]})
		if err != nil {
			t.Error(err)
			continue
		}
		if stray := strayCorpusGaps(plan.unpublished, corpusGapsAwaitingXX[g]); len(stray) > 0 {
			t.Errorf("corpusGaps[%s] lists %v, which name no case on disk: remove them", g, stray)
		}
		if published := publishedAwaitingGaps(plan, corpusGapsAwaitingXX[g]); len(published) > 0 {
			t.Errorf("corpusGapsAwaitingXX[%s] lists %v, whose case is on disk now (the PR merged): remove them", g, published)
		}
	}
	// The gaps of dedicated runners: a group with a dedicated runner, each key
	// a case on disk (a typo or a removed case would otherwise skip forever as
	// "not yet published").
	for g, gaps := range dedicatedRunnerGaps {
		if _, ok := dedicatedGroups[g]; !ok {
			t.Errorf("dedicatedRunnerGaps lists %s, which has no dedicated runner", g)
			continue
		}
		plan, err := planFixtureGroup(fixtureGroup{name: g, gaps: gaps})
		if err != nil {
			t.Error(err)
			continue
		}
		if len(plan.unpublished) > 0 {
			t.Errorf("dedicatedRunnerGaps[%s] lists %v, which name no case on disk: remove them", g, plan.unpublished)
		}
	}
	// A category gap is typed by the categories wanted and given
	// (fixture-conventions "Semantics for conformance test runners"): each
	// failErrorCategory gap has its pin.
	for _, table := range []map[string]map[string]knownGap{corpusGaps, dedicatedRunnerGaps} {
		for g, gaps := range table {
			for k, gap := range gaps {
				if slices.Contains(gap.kinds, failErrorCategory) && corpusGapPins[g][k] == "" {
					t.Errorf("%s/%s: a failErrorCategory gap needs its pin in corpusGapPins (want X, got \"Y\")", g, k)
				}
			}
		}
	}
	for g, pins := range corpusGapPins {
		for k := range pins {
			_, corpus := corpusGaps[g][k]
			_, dedicated := dedicatedRunnerGaps[g][k]
			if !corpus && !dedicated {
				t.Errorf("corpusGapPins[%s] pins %s, which neither corpusGaps nor dedicatedRunnerGaps lists: remove the pin", g, k)
			}
		}
	}
	for g, keys := range corpusGapsAwaitingXX {
		for k := range keys {
			if _, ok := corpusGaps[g][k]; !ok {
				t.Errorf("corpusGapsAwaitingXX[%s] lists %s, which corpusGaps does not: remove it", g, k)
			}
		}
	}
}

// strayCorpusGaps are the unpublished gaps of a group that await no xx.hocon
// PR (awaiting, the group's corpusGapsAwaitingXX): a typo, or a case xx.hocon
// removed.
func strayCorpusGaps(unpublished []string, awaiting map[string]string) []string {
	var stray []string
	for _, k := range unpublished {
		if _, ok := awaiting[k]; !ok {
			stray = append(stray, k)
		}
	}
	return stray
}

// publishedAwaitingGaps are the awaiting entries of a group (awaiting, its
// corpusGapsAwaitingXX) that name a case on disk: the PR has merged, so the
// gap holds like any other, and the entry is dead.
func publishedAwaitingGaps(plan fixturePlan, awaiting map[string]string) []string {
	keys := slices.Sorted(maps.Keys(awaiting))
	unknown := testfixtures.Unknown(planStems(plan), keys)
	return slices.DeleteFunc(keys, func(k string) bool { return slices.Contains(unknown, k) })
}

// corpusGapsAwaitingXX are corpus gaps on a case an open xx.hocon PR
// publishes, by group, with the PR. Absent from the fetch (xx.hocon main
// before the PR merges), the case is not yet published: a skip, neither a
// pass nor a fail. Present (the PR merged), its gap holds like any other,
// and the inventory fails until the entry is removed. Empty between
// companions.
var corpusGapsAwaitingXX = map[string]map[string]string{}

// TestXXCorpusFixtures runs every fixture of every group without a dedicated
// runner against its sidecar (runFixtureGroup). A case go.hocon does not pass
// yet is a typed gap in corpusGaps.
func TestXXCorpusFixtures(t *testing.T) {
	groups := corpusGroups(t)
	if len(groups) == 0 {
		t.Fatal("no corpus group — every fetched group has a dedicated runner or is not run; " +
			"keep this runner only while xx.hocon ships a group without one")
	}
	for _, g := range groups {
		t.Run(g, func(t *testing.T) {
			runFixtureGroup(t, fixtureGroup{name: g, gaps: corpusGaps[g]})
		})
	}
}

// corpusGaps are the corpus cases go.hocon does not pass yet, by group: the
// §10.3 limits go-C ports after the resolver window (goc_limits_test.go). The
// kind is the case's one outcome: failErrorExpected (an .error case that
// loads), failErrorCategory (it fails with another category; pinned to the pair
// in corpusGapPins), failNotLimit (an o3co-limit case that fails with another
// error), failStepError (a JSON case that fails to load) or failJSON (it loads,
// to another value).
var corpusGaps = map[string]map[string]knownGap{
	"resolution-model": {
		"rv142": {goCLimitsGap, []failureKind{failErrorExpected}},
		"rv147": {goCLimitsGap, []failureKind{failErrorExpected}},
		"rv149": {goCLimitsGap, []failureKind{failErrorExpected}},
	},
}

// corpusGapPins are the exact errors some corpus gaps hold with, by group and
// case ID: the gap holds only while its failure reports this error (pinVerdict),
// so a case that starts failing with another error fails the run instead of
// passing as the same gap. Every pin belongs to a corpusGaps or
// dedicatedRunnerGaps entry (TestFixtureInventory). None at present.
var corpusGapPins = map[string]map[string]string{}

// dedicatedRunnerGaps are the known gaps of the groups with a dedicated runner
// that passes them to runFixtureGroup, by group; corpusGapPins may pin them.
// None at present.
var dedicatedRunnerGaps = map[string]map[string]knownGap{}

// TestInternalRunnerGroupSidecars runs the full sidecar check on the two
// groups whose dedicated runner sits in an internal package and asserts only
// "error" or "no error" there (internal/resolver concat-errors,
// internal/parser include-reservation): here each -expected.json value is
// compared too. ir03 and ir04 have no sidecar (Lightbend accepts them);
// go.hocon rejects them per HOCON.md L570 (E9) — the same list as implErrors
// in internal/parser/include_reservation_test.go: change both together.
func TestInternalRunnerGroupSidecars(t *testing.T) {
	mustFail := func(t *testing.T, c fixtureCase) {
		if _, err := hocon.ParseFile(c.path); err == nil {
			t.Errorf("%s: go.hocon must reject it (strict S12.5, HOCON.md L570), got success", c.stem)
		}
	}
	t.Run("concat-errors", func(t *testing.T) { runFixtureGroup(t, fixtureGroup{name: "concat-errors"}) })
	t.Run("include-reservation", func(t *testing.T) {
		runFixtureGroup(t, fixtureGroup{
			name:      "include-reservation",
			overrides: map[string]func(*testing.T, fixtureCase){"ir03": mustFail, "ir04": mustFail},
		})
	})
}

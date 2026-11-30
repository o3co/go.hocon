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

// corpusGaps are the corpus cases go.hocon does not pass yet, by group. All
// are in the resolver-window groups go has not ported (o3co/xx.hocon#67):
// the table is the port's checklist. The kind is the case's one outcome:
// failErrorExpected (an .error case that loads), failErrorCategory (it fails
// with another category; pinned to the pair in corpusGapPins), failNotLimit
// (an o3co-limit case that fails with another error), failStepError (a JSON
// case that fails to load) or failJSON (it loads, to another value).
var corpusGaps = map[string]map[string]knownGap{
	"resolution-model": { // 101
		"rv001": {xx67WindowGap, []failureKind{failStepError}},
		"rv002": {xx67WindowGap, []failureKind{failStepError}},
		"rv003": {xx67WindowGap, []failureKind{failStepError}},
		"rv004": {xx67WindowGap, []failureKind{failStepError}},
		"rv008": {xx67WindowGap, []failureKind{failStepError}},
		"rv009": {xx67WindowGap, []failureKind{failStepError}},
		"rv010": {xx67WindowGap, []failureKind{failStepError}},
		"rv012": {xx67WindowGap, []failureKind{failStepError}},
		"rv013": {xx67WindowGap, []failureKind{failStepError}},
		"rv014": {xx67WindowGap, []failureKind{failJSON}},
		"rv015": {xx67WindowGap, []failureKind{failJSON}},
		"rv016": {xx67WindowGap, []failureKind{failStepError}},
		"rv017": {xx67WindowGap, []failureKind{failStepError}},
		"rv018": {xx67WindowGap, []failureKind{failJSON}},
		"rv020": {xx67WindowGap, []failureKind{failJSON}},
		"rv022": {xx67WindowGap, []failureKind{failStepError}},
		"rv023": {xx67WindowGap, []failureKind{failStepError}},
		"rv024": {xx67WindowGap, []failureKind{failStepError}},
		"rv025": {xx67WindowGap, []failureKind{failStepError}},
		"rv026": {xx67WindowGap, []failureKind{failStepError}},
		"rv027": {xx67WindowGap, []failureKind{failStepError}},
		"rv030": {xx67WindowGap, []failureKind{failStepError}},
		"rv031": {xx67WindowGap, []failureKind{failStepError}},
		"rv032": {xx67WindowGap, []failureKind{failStepError}},
		"rv033": {xx67WindowGap, []failureKind{failErrorExpected}},
		"rv034": {xx67WindowGap, []failureKind{failErrorExpected}},
		"rv036": {xx67WindowGap, []failureKind{failStepError}},
		"rv037": {xx67WindowGap, []failureKind{failStepError}},
		"rv042": {xx67WindowGap, []failureKind{failStepError}},
		"rv043": {xx67WindowGap, []failureKind{failStepError}},
		"rv044": {xx67WindowGap, []failureKind{failStepError}},
		"rv047": {xx67WindowGap, []failureKind{failStepError}},
		"rv048": {xx67WindowGap, []failureKind{failStepError}},
		"rv049": {xx67WindowGap, []failureKind{failStepError}},
		"rv052": {xx67WindowGap, []failureKind{failStepError}},
		"rv053": {xx67WindowGap, []failureKind{failStepError}},
		"rv054": {xx67WindowGap, []failureKind{failStepError}},
		"rv057": {xx67WindowGap, []failureKind{failJSON}},
		"rv058": {xx67WindowGap, []failureKind{failJSON}},
		"rv063": {xx67WindowGap, []failureKind{failStepError}},
		"rv064": {xx67WindowGap, []failureKind{failStepError}},
		"rv070": {xx67WindowGap, []failureKind{failStepError}},
		"rv072": {xx67WindowGap, []failureKind{failJSON}},
		"rv073": {xx67WindowGap, []failureKind{failJSON}},
		"rv075": {xx67WindowGap, []failureKind{failStepError}},
		"rv078": {xx67WindowGap, []failureKind{failStepError}},
		"rv089": {xx67WindowGap, []failureKind{failErrorExpected}},
		"rv095": {xx67WindowGap, []failureKind{failErrorExpected}},
		"rv096": {xx67WindowGap, []failureKind{failErrorExpected}},
		"rv097": {xx67WindowGap, []failureKind{failErrorExpected}},
		"rv098": {xx67WindowGap, []failureKind{failStepError}},
		"rv100": {xx67WindowGap, []failureKind{failStepError}},
		"rv101": {xx67WindowGap, []failureKind{failStepError}},
		"rv102": {xx67WindowGap, []failureKind{failStepError}},
		"rv103": {xx67WindowGap, []failureKind{failStepError}},
		"rv104": {xx67WindowGap, []failureKind{failStepError}},
		"rv105": {xx67WindowGap, []failureKind{failStepError}},
		"rv106": {xx67WindowGap, []failureKind{failStepError}},
		"rv107": {xx67WindowGap, []failureKind{failStepError}},
		"rv111": {xx67WindowGap, []failureKind{failStepError}},
		"rv112": {xx67WindowGap, []failureKind{failStepError}},
		"rv113": {xx67WindowGap, []failureKind{failJSON}},
		"rv114": {xx67WindowGap, []failureKind{failStepError}},
		"rv115": {xx67WindowGap, []failureKind{failErrorExpected}},
		"rv116": {xx67WindowGap, []failureKind{failStepError}},
		"rv117": {xx67WindowGap, []failureKind{failErrorExpected}},
		"rv118": {xx67WindowGap, []failureKind{failErrorExpected}},
		"rv121": {xx188StepBGap, []failureKind{failStepError}},
		"rv122": {xx67WindowGap, []failureKind{failErrorExpected}},
		"rv123": {xx67WindowGap, []failureKind{failErrorExpected}},
		"rv124": {xx67WindowGap, []failureKind{failStepError}},
		"rv126": {xx67WindowGap, []failureKind{failJSON}},
		"rv129": {xx67WindowGap, []failureKind{failStepError}},
		"rv131": {xx67WindowGap, []failureKind{failStepError}},
		"rv132": {xx67WindowGap, []failureKind{failJSON}},
		"rv133": {xx67WindowGap, []failureKind{failJSON}},
		"rv134": {xx67WindowGap, []failureKind{failJSON}},
		"rv135": {xx67WindowGap, []failureKind{failJSON}},
		"rv137": {xx67WindowGap, []failureKind{failJSON}},
		"rv138": {xx67WindowGap, []failureKind{failJSON}},
		"rv141": {xx67WindowGap, []failureKind{failJSON}},
		"rv142": {xx67WindowGap, []failureKind{failErrorExpected}},
		"rv145": {xx67WindowGap, []failureKind{failJSON}},
		"rv146": {xx67WindowGap, []failureKind{failJSON}},
		"rv147": {xx67WindowGap, []failureKind{failErrorExpected}},
		// rv148 and rv149 fail at parse, before resolution starts (xx.hocon#134),
		// not for a window reason; pinned to that error (corpusGapPins).
		"rv148": {xx134Gap, []failureKind{failStepError}},
		"rv149": {xx134Gap, []failureKind{failNotLimit}},
		"rv150": {xx67WindowGap, []failureKind{failJSON}},
		"rv151": {xx67WindowGap, []failureKind{failJSON}},
		"rv153": {xx67WindowGap, []failureKind{failJSON}},
		"rv154": {xx67WindowGap, []failureKind{failErrorExpected}},
		"rv155": {xx67WindowGap, []failureKind{failJSON}},
		"rv158": {xx67WindowGap, []failureKind{failStepError}},
		"rv159": {xx67WindowGap, []failureKind{failStepError}},
		"rv160": {xx67WindowGap, []failureKind{failJSON}},
		"rv162": {xx67WindowGap, []failureKind{failStepError}},
		"rv164": {xx67WindowGap, []failureKind{failJSON}},
		"rv166": {xx67WindowGap, []failureKind{failStepError}},
		"rv167": {xx67WindowGap, []failureKind{failStepError}},
		"rv168": {xx67WindowGap, []failureKind{failStepError}},
		"rv169": {xx67WindowGap, []failureKind{failErrorExpected}},
		// o3co/xx.hocon#153: fails, with another category than the fixture's (pinned in corpusGapPins)
		"rv011": {xx153CycleCategoryGap, []failureKind{failErrorCategory}},
		"rv021": {xx153CycleCategoryGap, []failureKind{failErrorCategory}},
		"rv055": {xx153CycleCategoryGap, []failureKind{failErrorCategory}},
		"rv061": {xx153CycleCategoryGap, []failureKind{failErrorCategory}},
		"rv062": {xx153CycleCategoryGap, []failureKind{failErrorCategory}},
		"rv066": {xx153CycleCategoryGap, []failureKind{failErrorCategory}},
		"rv067": {xx153CycleCategoryGap, []failureKind{failErrorCategory}},
		"rv120": {xx153CycleCategoryGap, []failureKind{failErrorCategory}},
		"rv079": {selfRefCycleGap, []failureKind{failErrorCategory}},
		"rv080": {selfRefCycleGap, []failureKind{failErrorCategory}},
		"rv090": {selfRefCycleGap, []failureKind{failErrorCategory}},
		"rv094": {xx153CycleCategoryGap, []failureKind{failErrorCategory}},
		"rv161": {xx153CycleCategoryGap, []failureKind{failErrorCategory}},
		"rv165": {xx153CycleCategoryGap, []failureKind{failErrorCategory}},
	},
	"resolve-memo": { // 2
		"rm01": {xx125WindowGap, []failureKind{failStepError}},
		"rm03": {xx125WindowGap, []failureKind{failStepError}},
	},
	"stack-override": { // 4
		"so01": {xx125WindowGap, []failureKind{failStepError}},
		"so03": {xx125WindowGap, []failureKind{failStepError}},
		"so04": {xx125WindowGap, []failureKind{failStepError}},
		"so02": {xx153CycleCategoryGap, []failureKind{failErrorCategory}},
	},
	"subst-removed-target": { // 23
		"rq01": {xx123Gap, []failureKind{failErrorExpected}},
		"rq02": {xx123Gap, []failureKind{failErrorExpected}},
		"rq03": {xx123Gap, []failureKind{failErrorExpected}},
		"rq04": {xx123Gap, []failureKind{failErrorExpected}},
		"rq05": {xx123Gap, []failureKind{failErrorExpected}},
		"rq06": {xx123Gap, []failureKind{failErrorExpected}},
		"rq07": {xx123Gap, []failureKind{failErrorExpected}},
		"rq08": {xx123Gap, []failureKind{failErrorExpected}},
		"rq09": {xx123Gap, []failureKind{failErrorExpected}},
		"rq10": {xx123Gap, []failureKind{failErrorExpected}},
		"rq11": {xx123Gap, []failureKind{failErrorExpected}},
		"rq12": {xx123Gap, []failureKind{failErrorExpected}},
		"rq13": {xx123Gap, []failureKind{failErrorExpected}},
		"rq14": {xx123Gap, []failureKind{failErrorExpected}},
		"rq15": {xx123Gap, []failureKind{failErrorExpected}},
		"rq16": {xx123Gap, []failureKind{failErrorExpected}},
		"rq29": {xx123Gap, []failureKind{failErrorExpected}},
		"rq30": {xx123Gap, []failureKind{failJSON}},
		"rq31": {xx123Gap, []failureKind{failJSON}},
		"rq32": {xx123Gap, []failureKind{failJSON}},
		"rq33": {xx123Gap, []failureKind{failJSON}},
		"rq37": {xx123Gap, []failureKind{failStepError}},
		"rq40": {xx123Gap, []failureKind{failErrorExpected}},
	},
}

// corpusGapPins are the exact errors some corpus gaps hold with, by group and
// case ID: the gap holds only while its failure reports this error (pinVerdict),
// so a case that starts failing with another error fails the run instead of
// passing as the same gap. Every pin belongs to a corpusGaps entry
// (TestFixtureInventory).
var corpusGapPins = map[string]map[string]string{
	"resolution-model": {
		"rv148": xx134ParseError,
		"rv149": xx134ParseError,
		"rv011": pinCycleAsResolve,
		"rv021": pinCycleAsResolve,
		"rv055": pinCycleAsResolve,
		"rv061": pinCycleAsResolve,
		"rv062": pinCycleAsResolve,
		"rv066": pinCycleAsResolve,
		"rv067": pinCycleAsResolve,
		"rv120": pinCycleAsResolve,
		"rv079": pinCycleAsResolve,
		"rv080": pinCycleAsResolve,
		"rv090": pinCycleAsResolve,
		"rv094": pinResolveAsCycle,
		"rv161": pinResolveAsCycle,
		"rv165": pinResolveAsCycle,
	},
	"stack-override": {
		"so02": pinCycleAsResolve,
	},
	"self-ref-lookback": {
		"sr05": pinCycleAsResolve,
	},
}

// The two category differences of the o3co/xx.hocon#153 gaps, as checkSidecar
// reports them: a cycle reported as an undefined substitution, and the reverse.
const (
	pinCycleAsResolve = `want CycleError, got "ResolveError"`
	pinResolveAsCycle = `want ResolveError, got "CycleError"`
)

// dedicatedRunnerGaps are the known gaps of the groups with a dedicated runner
// that passes them to runFixtureGroup, by group; corpusGapPins may pin them.
var dedicatedRunnerGaps = map[string]map[string]knownGap{
	"self-ref-lookback": {
		"sr05": {selfRefCycleGap, []failureKind{failErrorCategory}},
	},
}

// xx134ParseError is go.hocon's error on the valid surrogate-pair escape of
// rv148 and rv149 (xx.hocon#134), up to the end of the error: the " (" is the
// start of the runner's own note after it.
const xx134ParseError = "at line 4, col 5: invalid unicode escape: surrogate codepoint ("

const xx134Gap = "o3co/xx.hocon#134: go.hocon rejects a valid \\uXXXX surrogate-pair escape in a quoted " +
	"string (ParseError \"invalid unicode escape: surrogate codepoint\") before resolution starts, so the " +
	"o3co-limit case rv149 fails with that instead of its resolution-limit error, and rv148 does not load — " +
	"a parser fix, not the window port"

const xx153CycleCategoryGap = "o3co/xx.hocon#153 (resolution-model §0, §6): the case fails, but go.hocon's " +
	"resolver reports a cycle as an unresolved substitution or an unresolved substitution as a cycle " +
	"(circular reference detected) — pending go window port (o3co/xx.hocon#67)"

const xx67WindowGap = "resolution-model (o3co/xx.hocon#67, #125–#128 window): merge stacks, " +
	"look-back views, restricted lookup, memo and the interim cycle rule — pending go window port"

const xx188StepBGap = "window step (b), o3co/xx.hocon#188 (resolution-model §6.3, E23 rule 1): in the cycle " +
	"${?b} → b = ${a.y} → a, the optional ${?b} gives MISSING (a = {y: 1}, b = 1), where go.hocon raises " +
	"an unresolved substitution; port pending"

const xx125WindowGap = "o3co/xx.hocon#67 / #125 window step (a): resolved values memoized per value " +
	"instance, not per path (resolve-memo), and a stack that re-enters its own object (E23, " +
	"stack-override) — pending go window port"

const xx123Gap = "S13.10 (o3co/xx.hocon#123): a required substitution whose target an undefined " +
	"optional removed resolves silently instead of failing; the -pending-125 and -window cases need " +
	"the #125 merge stacks too — pending go window port (o3co/xx.hocon#67)"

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

// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// Package hocon_test — Layer-2 E12 YAML scenario runner.
//
// Each scenario YAML in testdata/hocon/deferred-resolution/ is interpreted
// by this runner using the public hocon API.  Outcome is compared to the
// expected/* artefact (Lightbend ground truth) and to in-YAML assertions.
package hocon_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"

	hocon "github.com/o3co/go.hocon"
	"github.com/o3co/go.hocon/internal/testfixtures"
	"github.com/o3co/go.hocon/internal/yamlscenario"
)

const (
	drYAMLDir     = "testdata/hocon/deferred-resolution"
	drExpectedDir = "testdata/expected/deferred-resolution"
)

// errorContainsSkip lists scenarios where go.hocon's error message format
// is intentionally different from Lightbend's, so the YAML errorContains
// substring doesn't apply.  Scenarios listed here still run; only the
// errorContains substring check is downgraded to t.Logf.
//
// This map is for scenarios that otherwise pass but whose Lightbend-format
// errorContains hint doesn't match go.hocon's.
var errorContainsSkip = map[string]string{
	// (currently empty — dr08 verified to match; expand if cross-impl
	//  divergence surfaces in new fixtures)
}

// drKnownGaps lists scenarios whose expected result go.hocon does not produce
// yet. Each is a strict expected failure of exactly the kinds it lists: the
// scenario still runs, and it is reported as a skip when it fails with every
// listed kind and no other. Any other failure (a failure of another kind, a
// malformed scenario, a runner error, a panic) fails the test as usual, and so
// does a listed kind that no longer fails, or a scenario that passes, so the
// entry is corrected or removed.
//
// An entry whose scenario is not on disk yet (a fixture of an open xx.hocon PR)
// is "not yet published": reported as a skip, neither a pass nor a fail. It
// becomes an ordinary typed gap once `make testdata` fetches the fixture.
var drKnownGaps = map[string]knownGap{
	// a = ${a} with no prior value is a cycle (resolution-model §6.2,
	// E23-am3); go.hocon reports it as an undefined substitution.
	"dr06": {selfRefCycleGap, []failureKind{failErrorCategory}},
	"dr31": {xx139KnownGap, []failureKind{failJSON}},
	"dr32": {xx139KnownGap, []failureKind{failJSON}},
	// Kept merge stacks (resolution-model §3.4 / J7, §8.2): a lookup through
	// a stack that keeps an unresolved entry. Reader first or last, the key
	// present, absent, raw, aliased, copied or in a list; go resolves where
	// the window fails NotResolved, and misses the key dr40 finds.
	"dr36": {keptStackKnownGap, []failureKind{failErrorExpected}},
	"dr37": {keptStackKnownGap, []failureKind{failErrorExpected}},
	"dr38": {keptStackKnownGap, []failureKind{failErrorExpected}},
	"dr39": {keptStackKnownGap, []failureKind{failErrorExpected}},
	"dr40": {keptStackKnownGap, []failureKind{failIsResolved, failIntGetter, failIntDecode}},
	"dr41": {keptStackKnownGap, []failureKind{failErrorExpected}},
	"dr42": {keptStackKnownGap, []failureKind{failErrorExpected}},
	"dr43": {keptStackKnownGap, []failureKind{failErrorExpected}},
	"dr44": {keptStackKnownGap, []failureKind{failErrorExpected}},
	"dr45": {keptStackKnownGap, []failureKind{failErrorExpected}},
	"dr46": {keptStackKnownGap, []failureKind{failErrorExpected}},
	"dr47": {keptStackKnownGap, []failureKind{failErrorExpected}},
	"dr48": {keptStackKnownGap, []failureKind{failErrorExpected}},
	// A cycle through a kept stack, broken in document order (E23); go
	// resolves where the window fails NotResolved.
	"dr51": {keptCycleOrderKnownGap, []failureKind{failErrorExpected}},
	"dr52": {keptCycleOrderKnownGap, []failureKind{failErrorExpected}},
	// Pending merges and kept stacks under allowUnresolved (resolution-model
	// §1.3, §3.2 W2, §4.4, §5.5, §8.2): go resolves what the window keeps
	// (dr54, dr56, dr57), reports a concatenation TypeError where the window
	// fails NotResolved (dr55, dr58, dr60), and fails the resolve where the
	// window keeps the concatenation (dr61). dr59 passes.
	"dr54": {xx167KnownGap, []failureKind{failIsResolved, failGetter}},
	"dr55": {xx167KnownGap, []failureKind{failErrorCategory}},
	"dr56": {xx167KnownGap, []failureKind{failIsResolved}},
	"dr57": {xx167KnownGap, []failureKind{failIsResolved}},
	"dr58": {xx167KnownGap, []failureKind{failErrorCategory}},
	"dr60": {xx167KnownGap, []failureKind{failErrorCategory}},
	"dr61": {xx167KnownGap, []failureKind{failStepError}},
	// Number strings read through the typed number getters and the typed
	// decode (xx.hocon#172). Where go differs from Lightbend's reading,
	// go.hocon#243 ports it: the integer getter rejects the whole-valued "1.0"
	// (dr62), the double getter and the decode into float64 accept underscores
	// (dr70, dr71), and the decode into int64 accepts a trailing NEL, NBSP or
	// LINE SEPARATOR (dr67-dr69). Whether every implementation must accept the
	// padding of code points <= U+0020 (dr63-dr66) and truncate "1.5" with the
	// integer getter (dr72) is still open in xx.hocon#171.
	"dr62": {goWindowPortGap, []failureKind{failIntGetter}},
	"dr63": {xx171Gap, []failureKind{failIntGetter, failDoubleGetter, failDoubleDecode}},
	"dr64": {xx171Gap, []failureKind{failIntGetter, failDoubleGetter, failDoubleDecode}},
	"dr65": {xx171Gap, []failureKind{failIntGetter, failDoubleGetter, failIntDecode, failDoubleDecode}},
	"dr66": {xx171Gap, []failureKind{failIntGetter, failDoubleGetter, failIntDecode, failDoubleDecode}},
	"dr67": {goWindowPortGap, []failureKind{failIntDecode}},
	"dr68": {goWindowPortGap, []failureKind{failIntDecode}},
	"dr69": {goWindowPortGap, []failureKind{failIntDecode}},
	"dr70": {goWindowPortGap, []failureKind{failDoubleGetter, failDoubleDecode}},
	"dr71": {goWindowPortGap, []failureKind{failDoubleGetter, failDoubleDecode}},
	"dr72": {xx171Gap, []failureKind{failIntGetter, failIntDecode}},
}

// drGapPins are the exact errors some known gaps hold with: the gap holds
// only while its failure reports this error, so one that starts failing with
// another error fails the run instead of passing as the same gap. Every pin
// belongs to a drKnownGaps entry (TestDeferredResolutionGapEntries).
var drGapPins = map[string]string{
	"dr06": `error category = "ResolveError" (*hocon.ResolveError resolve error at path "a": unresolved self-referential substitution)`,
}

const selfRefCycleGap = "resolution-model §6.2 (E23-am3, o3co/xx.hocon#67 window): a self-reference with " +
	"no prior value (a = ${a}) is a cycle, CycleError; go.hocon reports an unresolved substitution " +
	"(ResolveError) — pending go window port"

const goWindowPortGap = "go.hocon#243: pending go window port"

const xx171Gap = "pending xx.hocon#171"

const xx167KnownGap = "xx.hocon#167: pending go window port"

const keptCycleOrderKnownGap = "o3co/xx.hocon#67 (resolution-model §8.2, §11; E23): a cycle through a kept " +
	"merge stack is broken in document order and fails NotResolved, independent of key names — " +
	"implemented by the resolution layer (o3co/xx.hocon#67 window); py: o3co/py.hocon#79"

const keptStackKnownGap = "o3co/xx.hocon#146 (resolution-model §3.4, J7, §8.2): a lookup through a kept " +
	"merge stack walks its entries from the top and stops at a value that ignores fallbacks, or fails " +
	"NotResolved at a kept unresolved entry — implemented by the resolution layer (o3co/xx.hocon#67 window)"

const xx139KnownGap = "o3co/xx.hocon#139 (resolution-model §8.3): a cycle of optionals across a " +
	"nested withFallback nests both fields instead of keeping the nested value in the receiver's " +
	"field only — fixed by the resolution layer (o3co/xx.hocon#67 window); py: o3co/py.hocon#67"

func TestDeferredResolutionFixtures(t *testing.T) {
	// The guard: a missing or empty fetch fails here. runDRFixtures itself
	// accepts an empty directory, for the gap-state tests.
	if _, err := testfixtures.Stems(drYAMLDir, ".yaml"); err != nil {
		t.Fatal(err)
	}
	if err := testfixtures.NonEmptyDir(drExpectedDir); err != nil {
		t.Fatal(err)
	}
	runDRFixtures(t, drYAMLDir, drKnownGaps)
}

// drCase is one scenario file to run, with its known gap if it has one.
type drCase struct {
	id, path string
	gap      *knownGap
}

// planDRFixtures lists the scenarios in dir, each with its gap, and the ids
// of the gaps whose scenario is not in dir (not yet published).
func planDRFixtures(dir string, gaps map[string]knownGap) (run []drCase, unpublished []string, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	present := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		c := drCase{id: scenarioID(e.Name()), path: filepath.Join(dir, e.Name())}
		if gap, ok := gaps[c.id]; ok {
			c.gap = &gap
		}
		present[c.id] = true
		run = append(run, c)
	}
	for id := range gaps {
		if !present[id] {
			unpublished = append(unpublished, id)
		}
	}
	sort.Strings(unpublished)
	return run, unpublished, nil
}

func runDRFixtures(t *testing.T, dir string, gaps map[string]knownGap) {
	t.Helper()
	run, unpublished, err := planDRFixtures(dir, gaps)
	if err != nil {
		t.Fatalf("ReadDir %s: %v (did you run 'make testdata'?)", dir, err)
	}
	for _, c := range run {
		// Every scenario runs, lightbendSkip ones too (fixture-conventions,
		// "Per-impl test runner contract").
		if c.gap != nil {
			t.Run(c.id, func(t *testing.T) { runKnownGap(t, c.id, c.path, *c.gap) })
			continue
		}
		t.Run(c.id, func(t *testing.T) { runScenario(t, c.id, c.path) })
	}
	for _, id := range unpublished {
		reason := gaps[id].reason
		t.Run(id, func(t *testing.T) { t.Skipf("known gap, fixture not yet published (%s)", reason) })
	}
}

func scenarioID(filename string) string {
	// "dr01-basic-fallback.yaml" → "dr01"
	// "dr11a-resolve-with-source-keys-absent.yaml" → "dr11a"
	base := strings.TrimSuffix(filename, ".yaml")
	if dash := strings.Index(base, "-"); dash > 0 {
		return base[:dash]
	}
	return base
}

// runKnownGap runs a drKnownGaps scenario and requires it to fail with
// exactly the gap's kinds.
func runKnownGap(t *testing.T, id, yamlPath string, gap knownGap) {
	t.Helper()
	rec := recordScenario(t, id, yamlPath, gap.kinds)
	failure, skip := gapVerdict(id, gap, rec)
	if failure == "" {
		failure = pinVerdict(id, drGapPins[id], rec)
	}
	if failure != "" {
		t.Fatal(failure)
	}
	t.Skip(skip)
}

// pinVerdict is the failure of a known gap that holds by its kinds but not
// with its pinned error (pin; "" for no pin), or "".
func pinVerdict(id, pin string, rec *gapRecorder) string {
	if pin == "" {
		return ""
	}
	for _, m := range rec.mismatches {
		if strings.Contains(m, pin) {
			return ""
		}
	}
	return fmt.Sprintf("%s: the known gap holds by its kind, but not with its pinned error %q:\n%s",
		id, pin, strings.Join(rec.mismatches, "\n"))
}

// recordScenario runs a scenario against a gapRecorder expecting kinds. A
// panic in the scenario is recorded as a failure of no expected kind, so it
// fails the test without aborting the test binary.
func recordScenario(t *testing.T, id, yamlPath string, kinds []failureKind) *gapRecorder {
	t.Helper()
	return recordRun(t, kinds, func(st scenarioT) { runScenario(st, id, yamlPath) })
}

func runScenario(t scenarioT, id, yamlPath string) {
	t.Helper()

	sc, err := readScenario(yamlPath)
	if err != nil {
		t.Fatalf("%v", err)
	}
	// The checks no known gap may accept, before any step runs (fixture-
	// conventions, "Order: checks no known gap may accept, before step
	// errors"): a step-error gap would otherwise end the scenario first.
	tree, ok := drFixtureFaults(t, id, sc, drExpectedDir, yamlPath)
	if !ok {
		return
	}

	// Build sources -> Config artefacts.
	artefacts := make(map[string]*hocon.Config, len(sc.Sources))
	sourceErr := make(map[string]error, len(sc.Sources))
	for name, src := range sc.Sources {
		cfg, err := buildSource(src)
		if err != nil {
			sourceErr[name] = err
			continue
		}
		artefacts[name] = cfg
	}

	// Walk build steps; record per-step error (if any) for errorAt assertions.
	var stepErrors []error
	finalName := "result"
	for i, step := range sc.Build {
		stepErr := executeStep(i, step, artefacts, sourceErr)
		stepErrors = append(stepErrors, stepErr)
		if step.As != "" {
			finalName = step.As
		}
	}

	switch sc.Expect.Outcome {
	case "success":
		validateSuccess(t, id, sc, artefacts, finalName, stepErrors, tree)
	case "error":
		validateError(t, id, sc, stepErrors)
	default:
		t.Fatalf("scenario %s: unknown expect.outcome %q", id, sc.Expect.Outcome)
	}
}

// readScenario reads a scenario file; a key the schema does not define is an
// error, not a key to skip.
func readScenario(yamlPath string) (yamlscenario.Scenario, error) {
	data, err := os.ReadFile(yamlPath)
	if err != nil {
		return yamlscenario.Scenario{}, fmt.Errorf("read %s: %w", yamlPath, err)
	}
	sc, err := yamlscenario.Decode(data)
	if err != nil {
		return yamlscenario.Scenario{}, fmt.Errorf("decode %s: %w", yamlPath, err)
	}
	return sc, nil
}

func buildSource(src yamlscenario.Source) (*hocon.Config, error) {
	if src.ParseString != "" {
		// Per fixture-conventions / scenario YAML README: parseString sources
		// default to ResolveSubstitutions=false (deferred mode).  Caller can
		// explicitly opt back into fused mode via parseOptions.resolveSubstitutions: true.
		opts := hocon.DefaultParseOptions().WithResolveSubstitutions(false)
		if src.ParseOptions != nil {
			if src.ParseOptions.ResolveSubstitutions != nil {
				opts = opts.WithResolveSubstitutions(*src.ParseOptions.ResolveSubstitutions)
			}
			if src.ParseOptions.OriginDescription != "" {
				opts = opts.WithOriginDescription(src.ParseOptions.OriginDescription)
			}
		}
		return hocon.ParseStringWithOptions(src.ParseString, opts)
	}
	if src.FromMap != nil {
		return hocon.FromMap(src.FromMap, src.OriginDescription)
	}
	return hocon.Empty(src.OriginDescription), nil
}

// runnerError is a step error the runner raised itself (a malformed step, a
// runtime panic), not one the library returned. It is never a known gap's
// expected failure.
type runnerError struct{ msg string }

func (e *runnerError) Error() string { return e.msg }

func runnerErrorf(format string, args ...any) error {
	return &runnerError{fmt.Sprintf(format, args...)}
}

func isRunnerError(err error) bool {
	var re *runnerError
	return errors.As(err, &re)
}

func executeStep(i int, step yamlscenario.Step, artefacts map[string]*hocon.Config, sourceErr map[string]error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			// A library error raised as a panic is the step's error; a
			// runtime panic, or a panic of a non-error value, is the runner's.
			perr, ok := r.(error)
			var rerr runtime.Error
			if ok && !errors.As(perr, &rerr) {
				err = perr
			} else {
				err = runnerErrorf("step %d panic: %v", i, r)
			}
		}
	}()
	switch step.Op {
	case "take":
		if e, hadErr := sourceErr[step.Source]; hadErr {
			return e
		}
		cfg, ok := artefacts[step.Source]
		if !ok {
			return runnerErrorf("take: source %q not found", step.Source)
		}
		artefacts[step.As] = cfg
		return nil
	case "extract":
		base, ok := artefacts[step.This]
		if !ok {
			return runnerErrorf("extract: this=%q not found", step.This)
		}
		sub := base.GetConfig(step.Path)
		artefacts[step.As] = sub
		return nil
	case "withFallback":
		base, ok := artefacts[step.This]
		if !ok {
			return runnerErrorf("withFallback: this=%q not found", step.This)
		}
		fb, ok := artefacts[step.Other]
		if !ok {
			if e, hadErr := sourceErr[step.Other]; hadErr {
				return e
			}
			return runnerErrorf("withFallback: other=%q not found", step.Other)
		}
		artefacts[step.As] = base.WithFallback(fb)
		return nil
	case "resolve":
		base, ok := artefacts[step.This]
		if !ok {
			return runnerErrorf("resolve: this=%q not found", step.This)
		}
		opts := hocon.DefaultResolveOptions()
		if step.AllowUnresolved != nil {
			opts = opts.WithAllowUnresolved(*step.AllowUnresolved)
		}
		if step.UseSystemEnvironment != nil {
			opts = opts.WithUseSystemEnvironment(*step.UseSystemEnvironment)
		}
		out, err := base.Resolve(opts)
		if err != nil {
			return err
		}
		artefacts[step.As] = out
		return nil
	case "resolveWith":
		base, ok := artefacts[step.This]
		if !ok {
			return runnerErrorf("resolveWith: this=%q not found", step.This)
		}
		src, ok := artefacts[step.Source]
		if !ok {
			if e, hadErr := sourceErr[step.Source]; hadErr {
				return e
			}
			return runnerErrorf("resolveWith: source=%q not found", step.Source)
		}
		opts := hocon.DefaultResolveOptions()
		if step.AllowUnresolved != nil {
			opts = opts.WithAllowUnresolved(*step.AllowUnresolved)
		}
		if step.UseSystemEnvironment != nil {
			opts = opts.WithUseSystemEnvironment(*step.UseSystemEnvironment)
		}
		out, err := base.ResolveWith(src, opts)
		if err != nil {
			return err
		}
		artefacts[step.As] = out
		return nil
	default:
		return runnerErrorf("unknown op %q", step.Op)
	}
}

// errorOnlyKeys are the expect keys that apply only to outcome: error.
func errorOnlyKeys(e yamlscenario.Expect) []string {
	var keys []string
	if e.ErrorAt != nil {
		keys = append(keys, "errorAt")
	}
	if e.ErrorCategory != "" {
		keys = append(keys, "errorCategory")
	}
	if e.ErrorContains != "" {
		keys = append(keys, "errorContains")
	}
	return keys
}

// successOnlyKeys are the expect keys that apply only to outcome: success.
func successOnlyKeys(e yamlscenario.Expect) []string {
	var keys []string
	if e.JSON != "" {
		keys = append(keys, "json")
	}
	if e.IsResolved != nil {
		keys = append(keys, "isResolved")
	}
	if len(e.Getter) > 0 {
		keys = append(keys, "getter")
	}
	return keys
}

// rejectInapplicableExpect fails a scenario whose expect cannot be checked:
// a key of the other outcome, which the runner would skip, so it would pass
// unchecked (go.hocon#245), or json with isResolved: false, which can never
// pass. Each failure has kind "other", which no known gap can list. It
// reports whether the scenario is free of both.
func rejectInapplicableExpect(t scenarioT, id string, sc yamlscenario.Scenario) bool {
	t.Helper()
	ok := true
	keys, other := errorOnlyKeys(sc.Expect), "error"
	if sc.Expect.Outcome == "error" {
		keys, other = successOnlyKeys(sc.Expect), "success"
	}
	if len(keys) > 0 {
		reportFailure(t, failOther, "scenario %s: expect %v apply only to outcome: %s, and this scenario expects %s — they would be skipped",
			id, keys, other, sc.Expect.Outcome)
		ok = false
	}
	// json is the resolved tree, so it cannot go with isResolved: false: such
	// a scenario can never pass, and a gap listing JSON would keep it forever.
	if sc.Expect.JSON != "" && sc.Expect.IsResolved != nil && !*sc.Expect.IsResolved {
		reportFailure(t, failOther, "scenario %s: expect json with isResolved: false — json is the resolved tree", id)
		ok = false
	}
	return ok
}

// drFixtureFaults makes the checks no known gap may accept, all decidable
// from the fixture alone, and returns the tree a success scenario expects
// (drExpectedTree). Lightbend's files for the scenario are in expectedDir. ok is false when the fixture is at fault; each fault is
// reported without a kind, so no gap absorbs it:
//
//   - an expect key of the other outcome, or a YAML json with isResolved:
//     false (rejectInapplicableExpect);
//   - an error scenario with no errorCategory (the README: REQUIRED), or one
//     that names no category;
//   - a Lightbend -expected.json and a YAML json that differ, or either not
//     valid JSON;
//   - a resolved success scenario Lightbend runs that has neither: its
//     -expected.txt decides whether it is resolved, and one that says
//     isResolved: true, or is missing, leaves its tree unchecked. Only the
//     result shows this for a lightbendSkip scenario (checkTree).
//
// Unknown keys are refused earlier, when the scenario is decoded.
func drFixtureFaults(t scenarioT, id string, sc yamlscenario.Scenario, expectedDir, yamlPath string) (tree []byte, ok bool) {
	t.Helper()
	ok = rejectInapplicableExpect(t, id, sc)
	if sc.Expect.Outcome == "error" && !scenarioCategories[sc.Expect.ErrorCategory] {
		t.Errorf("scenario %s: errorCategory %q is not one of the fixture categories (an error scenario requires one)", id, sc.Expect.ErrorCategory)
		ok = false
	}
	if sc.Expect.Outcome != "success" {
		return nil, ok
	}
	lightbend, err := readLightbendJSON(expectedDir, yamlPath)
	if err != nil {
		t.Errorf("scenario %s: %v", id, err)
		return nil, false
	}
	if sc.Expect.IsResolved != nil && !*sc.Expect.IsResolved {
		// No tree is compared (checkTree), and Lightbend's render of an
		// unresolved config is not JSON (fixture-conventions, "Generator
		// behaviour"); a YAML json here is refused above.
		return nil, ok
	}
	tree, broken := drExpectedTree(t, id, sc, lightbend)
	if broken {
		return nil, false
	}
	if tree == nil && !sc.LightbendSkip {
		resolved, err := lightbendIsResolved(expectedDir, yamlPath)
		switch {
		case err != nil:
			t.Errorf("scenario %s: a success scenario with no Lightbend -expected.json and no YAML json, and its -expected.txt cannot tell whether it is resolved: %v", id, err)
			ok = false
		case resolved:
			t.Errorf("scenario %s: a resolved success scenario (its -expected.txt says isResolved: true) with no Lightbend -expected.json and no YAML json: nothing checks its tree", id)
			ok = false
		}
	}
	return tree, ok
}

// lightbendIsResolved reads the isResolved line of the scenario's Lightbend
// <stem>-expected.txt in dir. A missing file, or one without the line, is an
// error.
func lightbendIsResolved(dir, yamlPath string) (bool, error) {
	path := filepath.Join(dir, strings.TrimSuffix(filepath.Base(yamlPath), ".yaml")+"-expected.txt")
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		switch strings.TrimSpace(line) {
		case "isResolved: true":
			return true, nil
		case "isResolved: false":
			return false, nil
		}
	}
	return false, fmt.Errorf("%s has no isResolved: true or isResolved: false line", path)
}

// validateSuccess checks a success scenario's result: its getters, then its
// tree against tree, the one it expects (drFixtureFaults, checkTree).
func validateSuccess(t scenarioT, id string, sc yamlscenario.Scenario, artefacts map[string]*hocon.Config, finalName string, stepErrors []error, tree []byte) {
	t.Helper()
	for i, e := range stepErrors {
		if e != nil {
			if isRunnerError(e) {
				t.Fatalf("scenario %s: unexpected error at step %d: %v", id, i, e)
			}
			fatalFailure(t, failStepError, "scenario %s: unexpected error at step %d: %v", id, i, e)
		}
	}
	cfg, ok := artefacts[finalName]
	if !ok {
		t.Fatalf("scenario %s: final artefact %q not found", id, finalName)
	}
	if sc.Expect.IsResolved != nil && cfg.IsResolved() != *sc.Expect.IsResolved {
		reportFailure(t, failIsResolved, "scenario %s: isResolved = %v, want %v", id, cfg.IsResolved(), *sc.Expect.IsResolved)
	}
	// The getters first, as ts.hocon does, so a gap's getters are checked
	// whatever the tree comparison finds.
	for _, g := range sc.Expect.Getter {
		runGetter(t, id, cfg, g)
	}
	checkTree(t, id, sc, cfg, tree)
}

func validateError(t scenarioT, id string, sc yamlscenario.Scenario, stepErrors []error) {
	t.Helper()
	idx := -1
	var firstErr error
	for i, e := range stepErrors {
		if e != nil {
			idx = i
			firstErr = e
			break
		}
	}
	if firstErr == nil {
		fatalFailure(t, failErrorExpected, "scenario %s: expected error (category=%s) but all steps succeeded", id, sc.Expect.ErrorCategory)
	}
	if isRunnerError(firstErr) {
		t.Fatalf("scenario %s: runner error at step %d: %v", id, idx, firstErr)
	}
	if sc.Expect.ErrorAt != nil && yamlscenario.Int(idx) != *sc.Expect.ErrorAt {
		t.Errorf("scenario %s: errorAt = %d, want %d (err=%v)", id, idx, *sc.Expect.ErrorAt, firstErr)
	}
	// The category is compared exactly, through the one mapping
	// (fixture_category_test.go): no keyword matching.
	if got := categoryOf(firstErr).scenarioName(); got != sc.Expect.ErrorCategory {
		reportFailure(t, failErrorCategory, "scenario %s: error category = %q (%T %v), want %s", id, got, firstErr, firstErr, sc.Expect.ErrorCategory)
	}
	if sc.Expect.ErrorContains != "" && !strings.Contains(firstErr.Error(), sc.Expect.ErrorContains) {
		if _, skip := errorContainsSkip[id]; skip {
			// Known impl-format divergence — record but don't fail.
			t.Logf("scenario %s: errorContains %q not in %q (impl-specific format, expected)", id, sc.Expect.ErrorContains, firstErr.Error())
		} else {
			t.Errorf("scenario %s: error message %q does not contain expected substring %q", id, firstErr.Error(), sc.Expect.ErrorContains)
		}
	}
}

// checkTree compares a success scenario's resolved tree with tree, the one it
// expects (drExpectedTree, nil when it has none), unless the scenario wants
// the config unresolved: then there is none to compare (a YAML json with
// isResolved: false is a fixture fault, drFixtureFaults). It mirrors
// ts.hocon's successFailures (#272).
func checkTree(t scenarioT, id string, sc yamlscenario.Scenario, cfg *hocon.Config, tree []byte) {
	t.Helper()
	if sc.Expect.IsResolved != nil && !*sc.Expect.IsResolved {
		return
	}
	switch {
	case tree == nil && cfg.IsResolved():
		// Nothing checks the resolved tree, which no gap absorbs. For a
		// lightbendSkip scenario only the result shows it; a scenario
		// Lightbend runs was checked before its steps from its
		// -expected.txt (drFixtureFaults), and reaches here when that says
		// isResolved: false and go.hocon resolves it anyway.
		t.Errorf("scenario %s: a resolved success scenario with no Lightbend -expected.json and no YAML json: nothing checks its tree", id)
	case tree == nil:
	case !cfg.IsResolved():
		// A tree is expected, so the config must be resolved, whether or not
		// the scenario says isResolved: true (go.hocon#246): a failure, not a
		// skip.
		reportFailure(t, failJSON, "scenario %s: a tree is expected, but the config is unresolved", id)
	default:
		compareJSON(t, id, tree, cfg)
	}
}

// drExpectedTree is the tree a success scenario expects: lightbend (the text
// of its Lightbend -expected.json, nil when xx.hocon generated none) when
// there is one, else the YAML json, as the xx.hocon deferred-resolution
// README has it (ts, rs and py read it the same way), or nil when there is
// neither. broken is true when the expectation is invalid JSON, or a file and
// a YAML json that disagree (an xx.hocon fixture problem); it is reported
// without a kind, so no gap absorbs it.
func drExpectedTree(t scenarioT, id string, sc yamlscenario.Scenario, lightbend []byte) (tree []byte, broken bool) {
	t.Helper()
	inline := []byte(sc.Expect.JSON)
	if lightbend != nil && !json.Valid(lightbend) {
		t.Errorf("scenario %s: Lightbend's expected JSON is not valid JSON: %s", id, lightbend)
		return nil, true
	}
	if sc.Expect.JSON != "" && !json.Valid(inline) {
		t.Errorf("scenario %s: the YAML json is not valid JSON: %s", id, inline)
		return nil, true
	}
	switch {
	case lightbend != nil && sc.Expect.JSON != "":
		if !drJSONEqual(lightbend, inline) {
			t.Errorf("scenario %s: Lightbend's expected JSON and the YAML json differ (an xx.hocon fixture problem)\n file: %s\n yaml: %s",
				id, lightbend, inline)
			return nil, true
		}
		return lightbend, false
	case lightbend != nil:
		return lightbend, false
	case sc.Expect.JSON != "":
		return inline, false
	}
	return nil, false
}

// readLightbendJSON is the text of the scenario's Lightbend
// <stem>-expected.json in dir (the scenario file name without .yaml, matched
// whole), or nil when xx.hocon generated none.
func readLightbendJSON(dir, yamlPath string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(dir, strings.TrimSuffix(filepath.Base(yamlPath), ".yaml")+"-expected.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

func compareJSON(t scenarioT, id string, expectedRaw []byte, cfg *hocon.Config) {
	t.Helper()
	actualStr, err := hocon.RenderJSON_ForTest(cfg)
	if err != nil {
		t.Fatalf("scenario %s: renderJSON: %v", id, err)
	}
	if !drJSONValid(t, id, expectedRaw, []byte(actualStr)) {
		return
	}
	if !drJSONEqual(expectedRaw, []byte(actualStr)) {
		reportFailure(t, failJSON, "scenario %s: JSON mismatch\n want: %s\n got:  %s", id, string(expectedRaw), actualStr)
	}
}

// drJSONValid fails the scenario when either side is not valid JSON, so text
// that cannot be compared never counts as a (known-gap) JSON mismatch.
func drJSONValid(t scenarioT, id string, expected, actual []byte) bool {
	t.Helper()
	if !json.Valid(expected) {
		t.Errorf("scenario %s: expected JSON is not valid JSON: %s", id, expected)
		return false
	}
	if !json.Valid(actual) {
		t.Errorf("scenario %s: rendered JSON is not valid JSON: %s", id, actual)
		return false
	}
	return true
}

// drJSONEqual compares two JSON byte slices for semantic equality (ignoring
// whitespace, key ordering, and number representation differences like 42 vs
// 42.0). Named with "dr" prefix to avoid conflict with lightbend_test.go's
// jsonEqual(a, b any) helper.
func drJSONEqual(a, b []byte) bool {
	var ja, jb any
	if err := json.Unmarshal(a, &ja); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &jb); err != nil {
		return false
	}
	return drJSONDeepEqual(ja, jb)
}

func drJSONDeepEqual(a, b any) bool {
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, v := range av {
			w, ok := bv[k]
			if !ok || !drJSONDeepEqual(v, w) {
				return false
			}
		}
		return true
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !drJSONDeepEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	default:
		// Decoded JSON scalars keep their type: the string "1.5" is not the
		// number 1.5, and null is not a missing key.
		return reflect.DeepEqual(a, b)
	}
}

func runGetter(t scenarioT, id string, cfg *hocon.Config, g yamlscenario.GetterAssert) {
	t.Helper()
	// A getter assertion sets exactly one expectation; one this runner does
	// not know would otherwise pass without calling a getter.
	set := 0
	for _, isSet := range []bool{g.ExpectString != nil, g.ExpectInt != nil, g.ExpectDouble != nil,
		g.ExpectObject != nil, g.ExpectArray != nil, g.ExpectError != ""} {
		if isSet {
			set++
		}
	}
	if set != 1 {
		reportFailure(t, failOther, "scenario %s getter %q: want exactly one expectation, got %d", id, g.Path, set)
		return
	}
	if g.Probe != "" {
		reads, ok := numberReads[g.Probe]
		switch {
		case !ok:
			reportFailure(t, failOther, "scenario %s getter %q: unknown probe %q", id, g.Path, g.Probe)
		case g.ExpectError == "":
			reportFailure(t, failOther, "scenario %s getter %q: probe %q without expectError", id, g.Path, g.Probe)
		default:
			probeNumberError(t, id, cfg, g, reads)
		}
		return
	}
	switch g.ExpectError {
	case "", "NotResolved":
	case "TypeError":
		// The string getter raises WrongType on a value of another type,
		// resolved or not (Lightbend's ConfigException.WrongType): a type
		// mismatch, not a missing key, a null or NotResolved.
		if _, err := cfg.GetStringE(g.Path); !wrongType(err) {
			reportFailure(t, failGetter, "scenario %s getter %q: want a type error (WrongType), got %v", id, g.Path, err)
		}
		return
	default:
		reportFailure(t, failOther, "scenario %s getter %q: unknown expectError %q", id, g.Path, g.ExpectError)
		return
	}
	if g.ExpectError == "NotResolved" {
		defer func() {
			rec := recover()
			ce, ok := rec.(*hocon.ConfigError)
			switch {
			case ok && errors.Is(ce, hocon.ErrNotResolved):
			case rec == nil || ok:
				// No panic, or a config error of another kind.
				reportFailure(t, failGetter, "scenario %s getter %q: expected NotResolved panic, got %T %v", id, g.Path, rec, rec)
			default:
				t.Errorf("scenario %s getter %q: expected NotResolved panic, got %T %v", id, g.Path, rec, rec)
			}
		}()
		_ = cfg.GetString(g.Path)
		return
	}
	// The E variants: a missing key or a wrong type is a getter failure, not
	// a panic that would end the scenario.
	switch {
	case g.ExpectString != nil:
		if got, err := cfg.GetStringE(g.Path); err != nil || got != *g.ExpectString {
			reportFailure(t, failGetter, "scenario %s getter %q: got %q (%v) want %q", id, g.Path, got, err, *g.ExpectString)
		}
	case g.ExpectInt != nil:
		checkNumber(t, id, cfg, g.Path, numberReads["int"], int64(*g.ExpectInt))
	case g.ExpectDouble != nil:
		checkNumber(t, id, cfg, g.Path, numberReads["double"], *g.ExpectDouble)
	case g.ExpectObject != nil:
		sub, err := cfg.GetConfigE(g.Path)
		if err != nil {
			reportFailure(t, failGetter, "scenario %s getter %q: %v", id, g.Path, err)
			return
		}
		got, err := sub.RenderJSONForTest()
		if err != nil {
			reportFailure(t, failGetter, "scenario %s getter %q: %v", id, g.Path, err)
			return
		}
		var gotV any
		if err := json.Unmarshal([]byte(got), &gotV); err != nil {
			reportFailure(t, failOther, "scenario %s getter %q: rendered JSON is not valid: %v", id, g.Path, err)
			return
		}
		// jsonEqual keeps types and key presence.
		if !jsonEqual(g.ExpectObject, gotV) {
			reportFailure(t, failGetter, "scenario %s getter %q: got %s want %v", id, g.Path, got, g.ExpectObject)
		}
	case g.ExpectArray != nil:
		actual, err := cfg.GetIntSliceE(g.Path)
		if err != nil {
			reportFailure(t, failGetter, "scenario %s getter %q: %v", id, g.Path, err)
			return
		}
		if len(actual) != len(g.ExpectArray) {
			reportFailure(t, failGetter, "scenario %s getter %q: len(actual)=%d want %d", id, g.Path, len(actual), len(g.ExpectArray))
			return
		}
		for i, want := range g.ExpectArray {
			if int64(actual[i]) != int64(want) {
				reportFailure(t, failGetter, "scenario %s getter %q[%d]: got %d want %d", id, g.Path, i, actual[i], want)
			}
		}
	}
}

// typedRead is one reading of a number at a path, and the failure kind it
// reports.
type typedRead struct {
	kind failureKind
	name string
	read func(cfg *hocon.Config, path string) (any, error)
}

// numberReads are the integer and the double readings, by probe name: the
// getter, and the typed decode into the same Go type, which asserts the same
// expectations (fixture-conventions, "Typed number getters").
var numberReads = map[string][]typedRead{
	"int": {
		{failIntGetter, "GetInt64E", func(cfg *hocon.Config, path string) (any, error) {
			v, err := cfg.GetInt64E(path)
			return v, err
		}},
		{failIntDecode, "UnmarshalPath int64", func(cfg *hocon.Config, path string) (any, error) {
			var v int64
			err := cfg.UnmarshalPath(path, &v)
			return v, err
		}},
	},
	"double": {
		{failDoubleGetter, "GetFloat64E", func(cfg *hocon.Config, path string) (any, error) {
			v, err := cfg.GetFloat64E(path)
			return v, err
		}},
		{failDoubleDecode, "UnmarshalPath float64", func(cfg *hocon.Config, path string) (any, error) {
			var v float64
			err := cfg.UnmarshalPath(path, &v)
			return v, err
		}},
	},
}

// checkNumber requires each reading to give want (an int64 or a float64).
func checkNumber(t scenarioT, id string, cfg *hocon.Config, path string, reads []typedRead, want any) {
	t.Helper()
	for _, r := range reads {
		if got, err := r.read(cfg, path); err != nil || got != want {
			reportFailure(t, r.kind, "scenario %s getter %q: %s got %v (%v) want %v", id, path, r.name, got, err, want)
		}
	}
}

// probeNumberError requires each reading to raise the assertion's error.
func probeNumberError(t scenarioT, id string, cfg *hocon.Config, g yamlscenario.GetterAssert, reads []typedRead) {
	t.Helper()
	for _, r := range reads {
		got, err := r.read(cfg, g.Path)
		var ok bool
		switch g.ExpectError {
		case "TypeError":
			ok = wrongType(err)
		case "NotResolved":
			ok = errors.Is(err, hocon.ErrNotResolved)
		default:
			reportFailure(t, failOther, "scenario %s getter %q: unknown expectError %q", id, g.Path, g.ExpectError)
			return
		}
		if !ok {
			reportFailure(t, r.kind, "scenario %s getter %q: %s want %s, got %v (%v)", id, g.Path, r.name, g.ExpectError, got, err)
		}
	}
}

// wrongType reports whether err is a type mismatch (Lightbend's WrongType):
// a getter's "expected <type>" ConfigError, or the typed decode's
// "hocon: expected <type>" error. A missing key, a null and NotResolved are
// not.
func wrongType(err error) bool {
	if err == nil || errors.Is(err, hocon.ErrNotResolved) {
		return false
	}
	var ce *hocon.ConfigError
	if errors.As(err, &ce) {
		return categoryOf(err) == catType // the shared mapping
	}
	return strings.Contains(err.Error(), "hocon: expected ")
}

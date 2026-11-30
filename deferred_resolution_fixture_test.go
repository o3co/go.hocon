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
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/o3co/go.hocon"
	"github.com/o3co/go.hocon/internal/testfixtures"
	"github.com/o3co/go.hocon/internal/yamlscenario"
)

const (
	drYAMLDir     = "testdata/hocon/deferred-resolution"
	drExpectedDir = "testdata/expected/deferred-resolution"
)

// dr17 is the E11 package-include scenario; the YAML runner can't register
// packages, so we skip it here.  dr17 has dedicated coverage in
// TestDr17_E11PackageIncludeDeferred (Task 12).
//
// dr19 (idempotency double-resolve) has a programmatic counterpart in
// TestResolve_OnAlreadyResolvedIsIdempotent — the YAML covers the single
// resolve.
//
// dr12 (origin preservation) checks Lightbend-format error position strings
// that don't translate to go.hocon's format; go.hocon's per-impl test
// covers the same intent (dr06 / dr08 / dr18 error tests).
var drYAMLSkip = map[string]string{
	"dr17": "E11 package-include — covered by TestDr17_E11PackageIncludeDeferred (programmatic)",
	"dr12": "origin format differs from Lightbend — go.hocon position info covered by dr06 / dr08 / dr18 error tests",
}

// errorContainsSkip lists scenarios where go.hocon's error message format
// is intentionally different from Lightbend's, so the YAML errorContains
// substring doesn't apply.  Scenarios listed here still run; only the
// errorContains substring check is downgraded to t.Logf.
//
// dr12 is already in drYAMLSkip; this map is for scenarios that otherwise
// pass but whose Lightbend-format errorContains hint doesn't match go.hocon's.
var errorContainsSkip = map[string]string{
	// (currently empty — dr08 verified to match; expand if cross-impl
	//  divergence surfaces in new fixtures)
}

// failureKind classifies a scenario failure, so a known gap can pin which
// failures it expects.
type failureKind int

const (
	failOther         failureKind = iota // a malformed scenario, a panic, a check without a kind: never expected
	failJSON                             // the resolved tree differs from the expected one
	failErrorExpected                    // the scenario expects an error and every step succeeded
	failIsResolved                       // isResolved differs
	failGetter                           // the string, object or list getter: its value differs, or its key is missing
	failStepError                        // the scenario expects success and a step returned an error
	failErrorCategory                    // the scenario's expected error has another category
	failIntGetter                        // the integer getter (GetInt64E): another value, or another error
	failDoubleGetter                     // the double getter (GetFloat64E): another value, or another error
	failIntDecode                        // the typed decode into int64 (UnmarshalPath): another value, or another error
	failDoubleDecode                     // the typed decode into float64 (UnmarshalPath): another value, or another error
)

func (k failureKind) String() string {
	return [...]string{"other", "JSON", "error expected", "isResolved", "getter", "step error", "error category",
		"int getter", "double getter", "int decode", "double decode"}[k]
}

// knownGap is a scenario go.hocon does not pass yet, and the failure kinds
// it is expected to fail with.
type knownGap struct {
	reason string
	kinds  []failureKind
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
		if reason, skip := drYAMLSkip[c.id]; skip {
			// A skipped scenario still has only keys the runner knows.
			t.Run(c.id, func(t *testing.T) {
				if _, err := readScenario(c.path); err != nil {
					t.Fatal(err)
				}
				t.Skip(reason)
			})
			continue
		}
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

// scenarioT is the part of *testing.T the scenario checks use, so a known
// gap can run them against gapRecorder instead of failing the test.
type scenarioT interface {
	Helper()
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
	Logf(format string, args ...any)
}

// gapRecorder collects a known gap's failures instead of reporting them;
// runKnownGap reports them on the real t afterwards.
type gapRecorder struct {
	t          *testing.T
	expected   []failureKind
	mismatches []string             // failures of an expected kind
	seen       map[failureKind]bool // the expected kinds that failed
	failures   []string             // anything else: still a real failure
}

func (r *gapRecorder) Helper() {}

func (r *gapRecorder) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

// Fatalf stops the scenario as t.Fatalf would; runKnownGap runs it on its own
// goroutine so runtime.Goexit ends only that goroutine.
func (r *gapRecorder) Fatalf(format string, args ...any) {
	r.Errorf(format, args...)
	runtime.Goexit()
}

func (r *gapRecorder) Logf(format string, args ...any) { r.t.Logf(format, args...) }

// reportFailure reports a failure of kind. For a known gap that lists the
// kind, it is the expected failure; anything else is an ordinary t.Errorf.
func reportFailure(t scenarioT, kind failureKind, format string, args ...any) {
	t.Helper()
	if rec, ok := t.(*gapRecorder); ok {
		for _, k := range rec.expected {
			if k == kind {
				rec.mismatches = append(rec.mismatches, kind.String()+": "+fmt.Sprintf(format, args...))
				if rec.seen == nil {
					rec.seen = map[failureKind]bool{}
				}
				rec.seen[kind] = true
				return
			}
		}
		if len(rec.expected) == 0 {
			rec.failures = append(rec.failures, kind.String()+": "+fmt.Sprintf(format, args...))
			return
		}
		rec.failures = append(rec.failures, kind.String()+" (not expected for this gap): "+fmt.Sprintf(format, args...))
		return
	}
	t.Errorf(format, args...)
}

// fatalFailure is reportFailure, then stops the scenario as t.Fatalf would.
func fatalFailure(t scenarioT, kind failureKind, format string, args ...any) {
	t.Helper()
	if rec, ok := t.(*gapRecorder); ok {
		reportFailure(rec, kind, format, args...)
		runtime.Goexit()
	}
	t.Fatalf(format, args...)
}

// checkGapEntry requires a gap to list at least one kind, each once, and never
// "other": a runner failure is never a gap's expected failure.
func checkGapEntry(gap knownGap) error {
	listed := map[failureKind]bool{}
	for _, k := range gap.kinds {
		if k == failOther || listed[k] {
			return fmt.Errorf("lists %q twice or lists \"other\"", k)
		}
		listed[k] = true
	}
	if len(listed) == 0 {
		return errors.New("lists no kind")
	}
	return nil
}

// runKnownGap runs a drKnownGaps scenario and requires it to fail with
// exactly the gap's kinds.
func runKnownGap(t *testing.T, id, yamlPath string, gap knownGap) {
	t.Helper()
	failure, skip := gapVerdict(id, gap, recordScenario(t, id, yamlPath, gap.kinds))
	if failure != "" {
		t.Fatal(failure)
	}
	t.Skip(skip)
}

// recordScenario runs a scenario against a gapRecorder expecting kinds. A
// panic in the scenario is recorded as a failure of no expected kind, so it
// fails the test without aborting the test binary.
func recordScenario(t *testing.T, id, yamlPath string, kinds []failureKind) *gapRecorder {
	t.Helper()
	return recordRun(t, kinds, func(st scenarioT) { runScenario(st, id, yamlPath) })
}

// recordRun runs check against a gapRecorder expecting kinds, on a goroutine
// of its own so that a Fatalf ends only the check. A panic in check is
// recorded as a failure of no expected kind, so it fails the test without
// aborting the test binary.
func recordRun(t *testing.T, kinds []failureKind, check func(scenarioT)) *gapRecorder {
	t.Helper()
	rec := &gapRecorder{t: t, expected: kinds}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if p := recover(); p != nil {
				rec.failures = append(rec.failures, fmt.Sprintf("panic: %v", p))
			}
		}()
		check(rec)
	}()
	<-done
	return rec
}

// gapVerdict judges a known gap's recorded run: the failure message when the
// run is not exactly the gap's failure, otherwise the skip message.
func gapVerdict(id string, gap knownGap, rec *gapRecorder) (failure, skip string) {
	if err := checkGapEntry(gap); err != nil {
		return fmt.Sprintf("%s: known-gap entry %v: fix the entry", id, err), ""
	}
	if len(rec.failures) > 0 {
		return fmt.Sprintf("%s (known gap, but failed for another reason):\n%s", id, strings.Join(rec.failures, "\n")), ""
	}
	if len(rec.mismatches) == 0 {
		return fmt.Sprintf("%s: listed as a known gap but passes — remove the entry (%s)", id, gap.reason), ""
	}
	var closed []string
	for _, k := range gap.kinds {
		if !rec.seen[k] {
			closed = append(closed, k.String())
		}
	}
	if len(closed) > 0 {
		return fmt.Sprintf("%s: the known gap lists %s, which no longer fail — remove them (%s)\n%s",
			id, strings.Join(closed, ", "), gap.reason, strings.Join(rec.mismatches, "\n")), ""
	}
	return "", fmt.Sprintf("known gap: %s\n%s", gap.reason, strings.Join(rec.mismatches, "\n"))
}

func runScenario(t scenarioT, id, yamlPath string) {
	t.Helper()

	sc, err := readScenario(yamlPath)
	if err != nil {
		t.Fatalf("%v", err)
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
		validateSuccess(t, id, sc, artefacts, finalName, stepErrors)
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

func validateSuccess(t scenarioT, id string, sc yamlscenario.Scenario, artefacts map[string]*hocon.Config, finalName string, stepErrors []error) {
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
	if sc.Expect.JSON != "" && cfg.IsResolved() {
		expectedJSON, err := loadExpectedJSON(id)
		if err == nil {
			compareJSON(t, id, expectedJSON, cfg)
		} else {
			compareJSONString(t, id, sc.Expect.JSON, cfg)
		}
	}
	for _, g := range sc.Expect.Getter {
		runGetter(t, id, cfg, g)
	}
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
	if sc.Expect.ErrorAt != nil && idx != *sc.Expect.ErrorAt {
		t.Errorf("scenario %s: errorAt = %d, want %d (err=%v)", id, idx, *sc.Expect.ErrorAt, firstErr)
	}
	if !categoryMatches(sc.Expect.ErrorCategory, firstErr) {
		reportFailure(t, failErrorCategory, "scenario %s: error category = %T %v, want %s", id, firstErr, firstErr, sc.Expect.ErrorCategory)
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

func categoryMatches(category string, err error) bool {
	switch category {
	case "ParseError":
		var pe *hocon.ParseError
		return errors.As(err, &pe)
	case "ResolveError":
		var re *hocon.ResolveError
		return errors.As(err, &re)
	case "NotResolved":
		return errors.Is(err, hocon.ErrNotResolved)
	case "TypeError":
		// go.hocon surfaces type errors as parse, resolve, or config errors
		// (ConfigError since S3.5 — the array-at-file-root class).
		var pe *hocon.ParseError
		var re *hocon.ResolveError
		var ce *hocon.ConfigError
		return errors.As(err, &pe) || errors.As(err, &re) || errors.As(err, &ce)
	case "CycleError":
		// go.hocon surfaces cycles as ResolveError with "circular" / "cycle" / "self-referential" message.
		var re *hocon.ResolveError
		if !errors.As(err, &re) {
			return false
		}
		msg := strings.ToLower(re.Message)
		return strings.Contains(msg, "circular") || strings.Contains(msg, "cycle") ||
			strings.Contains(msg, "self-referential")
	}
	return false
}

func loadExpectedJSON(id string) ([]byte, error) {
	entries, err := os.ReadDir(drExpectedDir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, id+"-") || !strings.HasSuffix(name, "-expected.json") {
			continue
		}
		return os.ReadFile(filepath.Join(drExpectedDir, name))
	}
	return nil, fmt.Errorf("no expected json for %s", id)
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

func compareJSONString(t scenarioT, id, expected string, cfg *hocon.Config) {
	t.Helper()
	actual, err := hocon.RenderJSON_ForTest(cfg)
	if err != nil {
		t.Fatalf("scenario %s: renderJSON: %v", id, err)
	}
	if !drJSONValid(t, id, []byte(expected), []byte(actual)) {
		return
	}
	if !drJSONEqual([]byte(expected), []byte(actual)) {
		reportFailure(t, failJSON, "scenario %s: in-YAML JSON mismatch\n want: %s\n got:  %s", id, expected, actual)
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
			if !drJSONDeepEqual(v, bv[k]) {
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
		return fmt.Sprintf("%v", a) == fmt.Sprintf("%v", b)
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
		// jsonEqual keeps types and key presence (drJSONDeepEqual compares
		// scalars as strings and treats a missing key as null).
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
		return strings.HasPrefix(ce.Message, "expected ")
	}
	return strings.Contains(err.Error(), "hocon: expected ")
}

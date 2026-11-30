// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

// Typed known gaps: the vocabulary every fixture runner shares.
//
// A fixture go.hocon does not pass yet is a knownGap: its reason and the
// failure kinds it fails with. A runner runs the fixture's checks against a
// gapRecorder (recordRun), then gapVerdict holds the gap only while the
// fixture fails with exactly the gap's kinds: a gap that passes, fails with
// another kind, or fails for a reason of no kind fails the run. The
// deferred-resolution runner uses every kind up to failDoubleDecode; the sidecar
// runner (runFixtureGroup) uses failJSON, failErrorExpected, failErrorCategory,
// failNotLimit and failStepError;
// the model-corpora runner (model_corpora_test.go) adds the kept form, its
// weight and the time budget.

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// failureKind classifies a fixture failure, so a known gap can pin which
// failures it expects. The sidecar runner reports only failJSON,
// failErrorExpected and failStepError (sidecarGapKinds).
type failureKind int

const (
	failOther         failureKind = iota // a malformed scenario, a panic, a check without a kind: never expected
	failJSON                             // the expected tree is not produced: it differs, or the config is unresolved
	failErrorExpected                    // the scenario expects an error and every step succeeded
	failIsResolved                       // isResolved differs
	failGetter                           // the string, object or list getter: its value differs, or its key is missing
	failStepError                        // the scenario expects success and a step returned an error
	failErrorCategory                    // the scenario's expected error has another category
	failIntGetter                        // the integer getter (GetInt64E): another value, or another error
	failDoubleGetter                     // the double getter (GetFloat64E): another value, or another error
	failIntDecode                        // the typed decode into int64 (UnmarshalPath): another value, or another error
	failDoubleDecode                     // the typed decode into float64 (UnmarshalPath): another value, or another error
	failKeptForm                         // model corpora: the allowUnresolved kept form differs
	failKeptWeight                       // model corpora: its written-out weight differs
	failTimeout                          // model corpora: a mode ran past its time budget
	failNotLimit                         // an o3co-limit .error case fails, but not with a resolution-limit error
)

// sidecarGapKinds are the outcomes a sidecar check can fail with.
var sidecarGapKinds = []failureKind{failErrorExpected, failStepError, failJSON, failNotLimit, failErrorCategory}

func (k failureKind) String() string {
	return [...]string{"other", "JSON", "error expected", "isResolved", "getter", "step error", "error category",
		"int getter", "double getter", "int decode", "double decode", "kept form", "kept weight", "time budget",
		"not a limit error"}[k]
}

// knownGap is a fixture go.hocon does not pass yet, and the failure kinds
// it is expected to fail with.
type knownGap struct {
	reason string
	kinds  []failureKind
}

// scenarioT is the part of *testing.T a fixture's checks use, so they can
// run against a gapRecorder instead of failing the test.
type scenarioT interface {
	Helper()
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
	Logf(format string, args ...any)
}

// gapRecorder collects a fixture's failures instead of reporting them; the
// runner reports them on the real t afterwards (gapVerdict for a known gap).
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

// Fatalf stops the check as t.Fatalf would; recordRun runs it on its own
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

// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

// The go-C table: what waits for xx.hocon resolution-model §10.3, the limits
// after a cycle break, which go-C ports after the resolver window (go-B).
//
// Two kinds of entry, both named here so go-C knows its whole checklist:
//
//   - A record gap with the reason goCLimitsGap, in the fixture runners' gap
//     tables (corpusGaps, drKnownGaps, corpusRecordGaps, corpusFamilyGaps). The
//     case runs and fails with exactly its kind, as any typed gap.
//   - A not-run entry in goCNotRun: a case that, without §10.3, theoretically
//     does work that has no useful bound (a dense web of optional cycles, a
//     doubling ring). It is not run at all, never as an unbounded run; the
//     reason states the theory.
//
// TestGoCTableMustBeEmpty fails once a release of the window's minor
// (1.15.0 or later) is in the CHANGELOG while the table is not empty: go-C
// must land, and empty it, before the window is released.

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"testing"
)

const goCLimitsGap = "resolution-model §10.3 (limits after a cycle break, J6): pending go-C"

// goCNotRun are the cases not run until go-C, by test name or by
// "<group>/<case ID>" for a fixture, each with why (theory, not measured).
var goCNotRun = map[string]string{
	"resolution-model/rv140": "dense5 (five keys each reading all five, written twice): its cycle region " +
		"theoretically starts about 425,000 lookups, past §10.3's L = 100,000 (rv140.expectation.md); " +
		"without the limit the fixture's ResolutionLimit cannot be met, and the work grows faster than " +
		"exponentially in the key count",
	"model-corpora/duplicate_0083": dupRingLimit,
	"model-corpora/duplicate_0128": dupRingLimit,
	"model-corpora/duplicate_0412": dupRingLimit,
	"model-corpora/duplicate_0475": dupRingLimit,
	"model-corpora/duplicate_0721": dupRingLimit,
	"model-corpora/duplicate_0745": dupRingLimit,
	"model-corpora/duplicate_0887": dupRingLimit,
	"TestIssue218_DoublingRingsAreAnError": "a 16-key ring written twice doubles its value on every lap; " +
		"without §10.3's weight limit B the string ring theoretically builds the whole doubled value " +
		"(about 16·2^16 bytes per key) instead of failing",
	"TestIssue218_LargeRingIsNotExponential": "a 40-key optional ring written twice: each key's lookup " +
		"looks back through the ring's earlier pass under a new view, and the views multiply with the ring " +
		"length (§10.3, the same class as dense rings); without the lookup limit L it has no practical bound",
	"TestIssue218_PostCutResourceBounds": "dense10 written twice: the number of look-back views grows " +
		"faster than exponentially in the key count (§10.3), so without the lookup limit L it has no " +
		"practical bound; the padded string ring likewise needs the weight limit B",
}

// dupRingLimit: a concat-join-set duplicate record the model fails with
// ResolutionLimit. Its duplicate-join ring reads every key from every level,
// so the look-back views it opens grow without bound with the ring (§10.3);
// only the lookup limit L ends it.
const dupRingLimit = "a duplicate-join ring the model ends with ResolutionLimit: without §10.3's lookup " +
	"limit L its look-back views grow without bound with the ring"

// skipUntilGoC skips a not-run case (goCNotRun).
func skipUntilGoC(t *testing.T, key string) {
	t.Helper()
	reason, ok := goCNotRun[key]
	if !ok {
		t.Fatalf("skipUntilGoC(%q): not in goCNotRun", key)
	}
	t.Skipf("not run until go-C: %s", reason)
}

// goCRecordGaps are the typed gaps whose reason is goCLimitsGap, by table.
func goCRecordGaps() []string {
	var out []string
	for g, gaps := range corpusGaps {
		for k, gap := range gaps {
			if gap.reason == goCLimitsGap {
				out = append(out, "corpus "+g+"/"+k)
			}
		}
	}
	for k, gap := range drKnownGaps {
		if gap.reason == goCLimitsGap {
			out = append(out, "deferred-resolution "+k)
		}
	}
	for k, gap := range corpusRecordGaps {
		if gap.reason == goCLimitsGap {
			out = append(out, "model-corpora record "+k)
		}
	}
	for k, gap := range corpusFamilyGaps {
		if gap.reason == goCLimitsGap {
			out = append(out, "model-corpora family "+k)
		}
	}
	slices.Sort(out)
	return out
}

// windowMinorReleased reports whether the CHANGELOG has a release of 1.15.0
// or later: the window's minor (go-B), which go-C must precede.
func windowMinorReleased(changelog string) bool {
	re := regexp.MustCompile(`(?m)^## \[(\d+)\.(\d+)\.(\d+)\]`)
	for _, m := range re.FindAllStringSubmatch(changelog, -1) {
		major, _ := strconv.Atoi(m[1])
		minor, _ := strconv.Atoi(m[2])
		if major > 1 || major == 1 && minor >= 15 {
			return true
		}
	}
	return false
}

func TestGoCTableMustBeEmpty(t *testing.T) {
	data, err := os.ReadFile("CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	var table []string
	for k := range goCNotRun {
		table = append(table, "not run "+k)
	}
	table = append(table, goCRecordGaps()...)
	slices.Sort(table)
	if len(table) > 0 && windowMinorReleased(string(data)) {
		t.Fatalf("a release of the window's minor is in the CHANGELOG, but the go-C table still holds %d "+
			"entries: port §10.3 (go-C) and empty it first:\n%v", len(table), table)
	}
	t.Logf("go-C table (%d): %v", len(table), table)
}

func TestGoCWindowMinorReleased(t *testing.T) {
	for text, want := range map[string]bool{
		"## [Unreleased]\n## [1.14.2] - 2026-10-17\n": false,
		"## [1.14.9] - 2027-01-01\n":                  false,
		"## [1.15.0] - 2027-01-01\n":                  true,
		"## [2.0.0] - 2027-01-01\n":                   true,
	} {
		if got := windowMinorReleased(text); got != want {
			t.Errorf("%q: got %v, want %v", text, got, want)
		}
	}
}

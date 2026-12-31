// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// go.hocon#218 — a substitution cycle written twice (`a = ${?b}` /
// `b = ${?a}` twice) overflowed the stack and killed the process: the
// in-progress branch of the old resolver re-entered a key's saved prior
// forever. The resolution model (xx.hocon docs/resolution-model.md §6) keeps
// the substitutions being resolved, so a re-entry ends the cycle. Expected
// values are the model's.
//
// Fixtures: testdata/hocon/optional-cycle-repeat/ (o3co/xx.hocon#136).

package hocon_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	hocon "github.com/o3co/go.hocon"
)

// TestIssue218_OptionalCycleRepeatFixtures drives every optional-cycle-repeat fixture.
func TestIssue218_OptionalCycleRepeatFixtures(t *testing.T) {
	runFixtureGroup(t, fixtureGroup{name: "optional-cycle-repeat"})
}

func TestIssue218_UnbreakableCycleThroughPriors(t *testing.T) {
	ok := []struct{ name, src, want string }{
		{"optional-twice", "a = ${?b}\nb = ${?a}\na = ${?b}\nb = ${?a}\n", `{}`},
		{"optional-thrice", "a = ${?b}\nb = ${?a}\na = ${?b}\nb = ${?a}\na = ${?b}\nb = ${?a}\n", `{}`},
		{"three-keys-twice", "a = ${?b}\nb = ${?c}\nc = ${?a}\na = ${?b}\nb = ${?c}\nc = ${?a}\n", `{}`},
		{"nested-path", "o.a = ${?o.b}\no.b = ${?o.a}\no.a = ${?o.b}\no.b = ${?o.a}\n", `{"o":{}}`},
		{"referenced-in-concat", "a = ${?b}\nb = ${?a}\na = ${?b}\nb = ${?a}\nc = ${?a}x\n", `{"c":"x"}`},
		{"later-value-breaks-it", "a = ${?b}\nb = ${?a}\na = ${?b}\nb = ${?a}\na = 1\n", `{"a":1,"b":1}`},
		// A look-back inside a cycle is not itself a re-entry.
		{"legal-reentry", "o = { y = ${?a} }\na = ${o.y}\no.x = 5\no.y += [3]\n", `{"a":[[3]],"o":{"x":5,"y":[[3]]}}`},
		{"self-ref-chain", "a = 1\na = ${a}x\na = ${a}y\nb = ${a}\n", `{"a":"1xy","b":"1xy"}`},
		// Cycles through a path into a field that is itself a substitution.
		{"legal-reentry-field-path", "o = { y = ${?k} }\nk = [${?o.y}]\nk = ${?m}\nm = ${?k}\no = ${?k}\n", `{"k":[],"m":[],"o":[]}`},
		{"legal-reentry-field-path-2", "o = { y = ${?k} }\nk = [${?o.y}, 1]\nk = ${?m}\nm = ${?k}\no = ${?k}\n", `{"k":[1],"m":[1],"o":[1]}`},
		{"legal-reentry-prefix-prior", "x = ${a}\nx = ${a}\na = ${?x.y}\na = ${?a}ok\n", `{"a":"ok","x":"ok"}`},
	}
	for _, tc := range ok {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := hocon.ParseString(tc.src)
			if err != nil {
				t.Fatalf("ParseString: %v", err)
			}
			got, err := cfg.RenderJSONForTest()
			if err != nil {
				t.Fatalf("RenderJSONForTest: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
	// The required form of an unbreakable cycle is an error, never a crash.
	for name, src := range map[string]string{
		"required-twice": "a = ${b}\nb = ${a}\na = ${b}\nb = ${a}\n",
		"mixed-twice":    "a = ${?b}\nb = ${a}\na = ${?b}\nb = ${a}\n",
		// k's own ${k} finds nothing below it: ${?o.x} is missing.
		"required-over-missing": "o = ${?k}z\no.y = ${?o.y}\nk = ${?o.x}\nk = ${k}z\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := hocon.ParseString(src); err == nil {
				t.Error("expected a resolve error, got success")
			}
		})
	}
}

// TestIssue218_RingsAndWebsAreBounded: rings and webs of optional references
// written twice, which ran for minutes or exhausted memory without a bound.
// The interim guard's errors are gone; the limits after a cycle break
// (resolution-model §10.3) decide, and give what the reference model gives.
//
// Dropped with the guard: the string ring beside a 10,000-item list. The
// weight limit grows with the document and has no cap, so theoretically it
// may build strings of about 1.6 GB there before it stops.
func TestIssue218_RingsAndWebsAreBounded(t *testing.T) {
	ring := func(n int, body string) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "a%d = "+body+"\n", i, (i+1)%n)
		}
		return b.String() + b.String()
	}
	once := func(twice string) string { return twice[:len(twice)/2] }
	var dense strings.Builder
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&dense, "k%d = ", i)
		for j := 0; j < 10; j++ {
			fmt.Fprintf(&dense, "${?k%d}", j)
		}
		dense.WriteString("\n")
	}
	for name, tc := range map[string]struct {
		src     string
		limited bool
	}{
		"plain ring, 8 keys":   {ring(8, "${?a%[2]d}"), false},
		"plain ring, 40 keys":  {ring(40, "${?a%[2]d}"), true}, // {} under the interim guard
		"the same, once":       {once(ring(40, "${?a%[2]d}")), false},
		"string ring, 16 keys": {ring(16, "${?a%[2]d}${?a%[2]d}x"), true},
		"array ring, 16 keys":  {ring(16, "[${?a%[2]d}, ${?a%[2]d}]"), false}, // an error under the interim guard
		"array ring, 64 keys":  {ring(64, "[${?a%[2]d}, ${?a%[2]d}]"), true},
		"dense web, 10 keys":   {dense.String() + dense.String(), true},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := hocon.ParseString(tc.src)
			if tc.limited && !errors.Is(err, hocon.ErrResolutionLimit) || !tc.limited && err != nil {
				t.Errorf("err = %v, want a resolution limit: %v", err, tc.limited)
			}
		})
	}
}

// TestIssue218_ValueBudgetSparesAcyclicConfigs: the limits only apply after a
// cycle break, so an exponential but acyclic chain of references still loads.
func TestIssue218_ValueBudgetSparesAcyclicConfigs(t *testing.T) {
	var b strings.Builder
	b.WriteString("a0 = { v = 1 }\n")
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&b, "a%d = { x = ${a%d}, y = ${a%d} }\n", i, i-1, i-1)
	}
	if _, err := hocon.ParseString(b.String()); err != nil {
		t.Fatalf("an acyclic exponential chain must still load: %v", err)
	}
}

// TestIssue218_SharedPriorsWalkIsLinear: current values and saved priors
// share children, and nested prefixes overridden from deepest to shallowest
// made the longest-substitution-path walk exponential (go.hocon#223 review:
// depth 24 took a second, ×4 per two more levels). Depth 40 must finish.
func TestIssue218_SharedPriorsWalkIsLinear(t *testing.T) {
	const depth = 40
	segs := make([]string, depth)
	for i := range segs {
		segs[i] = fmt.Sprintf("k%d", i)
	}
	var b strings.Builder
	for i := depth; i > 0; i-- {
		fmt.Fprintf(&b, "%s = { v = 1 }\n", strings.Join(segs[:i], "."))
	}
	b.WriteString("k0 = 1\no = { y = ${?a} }\na = ${o.y}\no.x = 5\no.y += [3]\n")
	done := make(chan error, 1)
	go func() {
		_, err := hocon.ParseString(b.String())
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ParseString: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("depth-40 shared-prior document did not resolve within 20s")
	}
}

// TestIssue218_CycleThroughIncludeTerminates: the repetition can come from an
// included file (go crashed here even where rs did not).
func TestIssue218_CycleThroughIncludeTerminates(t *testing.T) {
	dir := t.TempDir()
	inner := filepath.Join(dir, "inner.conf")
	if err := os.WriteFile(inner, []byte("a = ${?b}\nb = ${?a}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(dir, "main.conf")
	if err := os.WriteFile(main, []byte("a = ${?b}\nb = ${?a}\ninclude \"inner.conf\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := hocon.ParseFile(main)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	if got, _ := cfg.RenderJSONForTest(); got != `{}` {
		t.Errorf("got %s, want {}", got)
	}
}

// TestIssue218_ConcatCycle: a cycle written twice through string
// concatenation gives Lightbend's value.
func TestIssue218_ConcatCycle(t *testing.T) {
	cfg, err := hocon.ParseString("a = ${?b}x\nb = ${?a}y\na = ${?b}x\nb = ${?a}y\n")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := cfg.RenderJSONForTest(); got != `{"a":"yxyx","b":"yxy"}` {
		t.Errorf("got %s", got)
	}
}

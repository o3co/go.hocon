// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// go.hocon#233 — there was no nesting-depth guard. About 860,000 nested
// arrays exhausted Go's 1 GB goroutine stack (`fatal error: stack overflow`,
// which no recover can catch), and nested objects cost about 70 KB and
// quadratic time per level. MaxNestingDepth (5,000) bounds the depth; deeper
// input is a typed error instead.

package hocon_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// maxNestingDepth mirrors the parser's MaxNestingDepth, which is not part of
// the public API; the README documents the value.
const maxNestingDepth = 5000

// nestedArrays is `x = [[…1…]]` with the innermost array at depth n.
func nestedArrays(n int) string {
	return "x = " + strings.Repeat("[", n) + "1" + strings.Repeat("]", n) + "\n"
}

// nestedObjects is `a { a { … x = 1 } }` with the innermost object at depth n.
func nestedObjects(n int) string {
	return strings.Repeat("a { ", n) + "x = 1" + strings.Repeat(" }", n) + "\n"
}

// nestedMixed alternates arrays and objects (`x = [{ a = [{ a = … 1 }] }]`)
// with the innermost container at depth n.
func nestedMixed(n int) string {
	var open, close strings.Builder
	open.WriteString("x = ")
	for i := 0; i < n; i++ {
		if i%2 == 0 {
			open.WriteString("[")
		} else {
			open.WriteString("{ a = ")
		}
	}
	for i := n - 1; i >= 0; i-- {
		if i%2 == 0 {
			close.WriteString("]")
		} else {
			close.WriteString(" }")
		}
	}
	return open.String() + "1" + close.String() + "\n"
}

// keyPath is `a.a.….a = 1` with n segments: the implied objects reach depth
// n-1.
func keyPath(n int) string {
	return strings.TrimSuffix(strings.Repeat("a.", n), ".") + " = 1\n"
}

func wantNestingParseError(t *testing.T, input string) *hocon.ParseError {
	t.Helper()
	_, err := hocon.ParseString(input)
	var pe *hocon.ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("want *hocon.ParseError, got %T: %v", err, err)
	}
	if !strings.Contains(pe.Message, "nesting too deep") {
		t.Fatalf("want a nesting-depth error, got %q", pe.Message)
	}
	return pe
}

func TestIssue233_DocumentNestingAtTheLimitLoads(t *testing.T) {
	const n = maxNestingDepth
	for name, input := range map[string]string{
		"arrays":  nestedArrays(n),
		"objects": nestedObjects(n),
		"mixed":   nestedMixed(n),
		// n+1 segments: the implied objects reach depth n.
		"key path": keyPath(n + 1),
		// The braces of a braced root do not count: the root is depth 0.
		"braced root": "{ " + nestedArrays(n) + " }",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := hocon.ParseString(input); err != nil {
				t.Fatalf("depth %d must load: %v", n, err)
			}
		})
	}
}

func TestIssue233_DocumentNestingOverTheLimitIsAParseError(t *testing.T) {
	const n = maxNestingDepth + 1
	for name, input := range map[string]string{
		"arrays":      nestedArrays(n),
		"objects":     nestedObjects(n),
		"mixed":       nestedMixed(n),
		"key path":    keyPath(n + 1),
		"braced root": "{ " + nestedArrays(n) + " }",
		// Key-path levels and braces add up: 4,999 implied objects, then
		// two braced ones.
		"key path then braces": keyPath(maxNestingDepth) + "\n" +
			strings.TrimSuffix(strings.Repeat("a.", maxNestingDepth), ".") + " { b { c = 1 } }\n",
		// Inside a root array the elements start at depth 1.
		"root array": strings.Repeat("[", n+1) + strings.Repeat("]", n+1),
	} {
		t.Run(name, func(t *testing.T) {
			_ = wantNestingParseError(t, input)
		})
	}
}

func TestIssue233_ErrorPointsAtTheFirstTooDeepContainer(t *testing.T) {
	// `x = ` is four columns, so bracket number 5,001 is at column 5,005.
	pe := wantNestingParseError(t, nestedArrays(maxNestingDepth+1))
	if pe.Line != 1 || pe.Col != 4+maxNestingDepth+1 {
		t.Fatalf("error at %d:%d, want 1:%d", pe.Line, pe.Col, 4+maxNestingDepth+1)
	}
}

// The go#233 reproducers: before the guard, 864,400 nested arrays killed the
// process with a fatal stack overflow, and nested objects took gigabytes.
// Each now fails fast with a ParseError.
func TestIssue233_FormerCrashInputsFailWithAParseError(t *testing.T) {
	const n = 864_400
	for name, input := range map[string]string{
		"arrays":   nestedArrays(n),
		"objects":  nestedObjects(n),
		"mixed":    nestedMixed(n),
		"key path": keyPath(n),
	} {
		t.Run(name, func(t *testing.T) {
			_ = wantNestingParseError(t, input)
		})
	}
}

// Depth is per path, not a running total: siblings each return to their
// parent's depth, so many shallow containers load however many there are.
func TestIssue233_SiblingsDoNotAddUp(t *testing.T) {
	var b strings.Builder
	b.WriteString("x = [")
	for i := 0; i < 2*maxNestingDepth; i++ {
		b.WriteString("[{ a = [1] }], ")
	}
	b.WriteString("]\n")
	for i := 0; i < 2*maxNestingDepth; i++ {
		b.WriteString("p.q.r = { s = 1 }\n")
	}
	if _, err := hocon.ParseString(b.String()); err != nil {
		t.Fatalf("shallow siblings must load: %v", err)
	}
}

// --- Resolution: values nested deeper than any one document -------------

func wantNestingResolveError(t *testing.T, cfg *hocon.Config, err error) *hocon.ResolveError {
	t.Helper()
	var re *hocon.ResolveError
	if !errors.As(err, &re) {
		t.Fatalf("want *hocon.ResolveError, got %T: %v (config %v)", err, err, cfg != nil)
	}
	if !strings.Contains(re.Message, "nesting too deep") {
		t.Fatalf("want a nesting-depth error, got %q", re.Message)
	}
	return re
}

// wantPhase1NestingError asserts that building the tree already fails —
// with substitutions left unresolved, too — with a located ResolveError, so
// the guard under test is the one in phase 1, not the check on the result.
func wantPhase1NestingError(t *testing.T, parse func(hocon.ParseOptions) (*hocon.Config, error)) {
	t.Helper()
	for _, resolve := range []bool{true, false} {
		cfg, err := parse(hocon.DefaultParseOptions().WithResolveSubstitutions(resolve))
		re := wantNestingResolveError(t, cfg, err)
		if re.Line == 0 && re.Path == "" {
			t.Fatalf("resolve=%v: want a located error, got %+v", resolve, re)
		}
	}
}

func parseFileWith(path string) func(hocon.ParseOptions) (*hocon.Config, error) {
	return func(o hocon.ParseOptions) (*hocon.Config, error) { return hocon.ParseFileWithOptions(path, o) }
}

func parseStringWith(input string) func(hocon.ParseOptions) (*hocon.Config, error) {
	return func(o hocon.ParseOptions) (*hocon.Config, error) { return hocon.ParseStringWithOptions(input, o) }
}

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// includeAt nests `include "inc.conf"` inside n objects (`a { a { … } }`).
func includeAt(n int, target string) string {
	return strings.Repeat("a { ", n) + "include \"" + target + "\"" + strings.Repeat(" }", n) + "\n"
}

// An include grafts its file below the include site, so the depths add up:
// the site's depth plus the included file's own nesting.
func TestIssue233_IncludeAddsItsSiteDepth(t *testing.T) {
	const site = 4000
	for name, tc := range map[string]struct {
		main string
		inc  func(n int) string
	}{
		"under objects": {includeAt(site, "inc.conf"), nestedArrays},
		// pathPrefix does not see array levels; the depth counter does.
		"under arrays": {"a = " + strings.Repeat("[", site-1) + "{ include \"inc.conf\" }" + strings.Repeat("]", site-1) + "\n", nestedArrays},
		"key path":     {includeAt(site, "inc.conf"), func(n int) string { return keyPath(n + 1) }},
	} {
		t.Run(name, func(t *testing.T) {
			ok := writeFiles(t, map[string]string{"main.conf": tc.main, "inc.conf": tc.inc(maxNestingDepth - site)})
			if _, err := hocon.ParseFile(filepath.Join(ok, "main.conf")); err != nil {
				t.Fatalf("site %d + %d levels must load: %v", site, maxNestingDepth-site, err)
			}
			deep := writeFiles(t, map[string]string{"main.conf": tc.main, "inc.conf": tc.inc(maxNestingDepth - site + 1)})
			wantPhase1NestingError(t, parseFileWith(filepath.Join(deep, "main.conf")))
		})
	}
}

// A package include is parsed by its own child resolver, which starts at the
// include site like a file include's.
func TestIssue233_PackageIncludeAddsItsSiteDepth(t *testing.T) {
	t.Cleanup(hocon.ResetPackageRegistry)
	const site = 4000
	main := strings.Repeat("a { ", site) + `include package("example.com/go233", "deep.conf")` + strings.Repeat(" }", site) + "\n"
	for _, tc := range []struct {
		levels int
		ok     bool
	}{{maxNestingDepth - site, true}, {maxNestingDepth - site + 1, false}} {
		hocon.ResetPackageRegistry()
		if err := hocon.RegisterPackage("example.com/go233", "deep.conf", []byte(nestedArrays(tc.levels))); err != nil {
			t.Fatal(err)
		}
		for _, resolve := range []bool{true, false} {
			_, err := hocon.ParseStringWithOptions(main, hocon.DefaultParseOptions().WithResolveSubstitutions(resolve))
			if tc.ok && err != nil {
				t.Fatalf("site %d + %d levels must load: %v", site, tc.levels, err)
			}
			if !tc.ok && (err == nil || !strings.Contains(err.Error(), "nesting too deep")) {
				t.Fatalf("resolve=%v: site %d + %d levels: want a nesting-depth error, got %v", resolve, site, tc.levels, err)
			}
		}
	}
}

// A .properties include never reaches the HOCON parser; each key segment
// before the last implies an object.
func TestIssue233_PropertiesIncludeKeyDepth(t *testing.T) {
	props := func(segments int) string {
		return strings.TrimSuffix(strings.Repeat("k.", segments), ".") + "=1\n"
	}
	for name, main := range map[string]string{
		"at the root":   "include \"p.properties\"\n",
		"below objects": includeAt(10, "p.properties"),
	} {
		t.Run(name, func(t *testing.T) {
			base := 0
			if name == "below objects" {
				base = 10
			}
			ok := writeFiles(t, map[string]string{"main.conf": main, "p.properties": props(maxNestingDepth - base + 1)})
			if _, err := hocon.ParseFile(filepath.Join(ok, "main.conf")); err != nil {
				t.Fatalf("must load: %v", err)
			}
			deep := writeFiles(t, map[string]string{"main.conf": main, "p.properties": props(maxNestingDepth - base + 2)})
			wantPhase1NestingError(t, parseFileWith(filepath.Join(deep, "main.conf")))
		})
	}
}

// substChain is c0 = <leaf>, then c_i = wrap(${c_(i-1)}) for i = 1..n, in
// forward or reverse order (reverse makes resolution lazy and recursive;
// forward reuses each cached result).
func substChain(n int, leaf string, wrap func(ref string) string, reverse bool) string {
	lines := make([]string, 0, n+1)
	lines = append(lines, "c0 = "+leaf)
	for i := 1; i <= n; i++ {
		lines = append(lines, fmt.Sprintf("c%d = %s", i, wrap(fmt.Sprintf("${c%d}", i-1))))
	}
	if reverse {
		for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
			lines[i], lines[j] = lines[j], lines[i]
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// Substitutions splice values deeper than their source. The result is held
// to the same limit as a document.
func TestIssue233_SubstitutionChainsAreHeldToTheLimit(t *testing.T) {
	inObject := func(ref string) string { return "{ v = " + ref + " }" }
	inArray := func(ref string) string { return "[" + ref + "]" }
	// c0 is nested 4,990 deep and each hop adds one level, so c_10 sits at
	// exactly the limit. (Reverse chains re-resolve every hop, quadratic in
	// the hops; a deep leaf keeps them short.)
	const leafDepth, hops = 4990, maxNestingDepth - 4990
	for _, tc := range []struct {
		name    string
		leaf    string
		wrap    func(string) string
		atLimit int
	}{
		{"objects", strings.Repeat("{ v = ", leafDepth) + "1" + strings.Repeat(" }", leafDepth), inObject, hops},
		{"arrays", nestedArrays(leafDepth)[len("x = "):], inArray, hops},
	} {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reverse=%v", tc.name, reverse), func(t *testing.T) {
				if _, err := hocon.ParseString(substChain(tc.atLimit, strings.TrimSpace(tc.leaf), tc.wrap, reverse)); err != nil {
					t.Fatalf("c_%d at depth %d must load: %v", tc.atLimit, maxNestingDepth, err)
				}
				cfg, err := hocon.ParseString(substChain(tc.atLimit+1, strings.TrimSpace(tc.leaf), tc.wrap, reverse))
				_ = wantNestingResolveError(t, cfg, err)
			})
		}
	}
}

// Each line wraps the previous value in more levels; with 4,999 a line,
// about 200 lines (2 MB) reached the million levels that used to exhaust the
// stack. 101 lines of 100 are past the recursion bound (twice the limit), and
// the error must come from the guard on the recursion (it names the
// substitution), not from the final check on the result, which only runs
// once resolution has returned.
func TestIssue233_DeepSplicesFailBeforeTheStackDoes(t *testing.T) {
	const n, lines = 100, 2*maxNestingDepth/100 + 1
	wraps := map[string]func(string) string{
		"arrays":  func(ref string) string { return strings.Repeat("[", n) + ref + strings.Repeat("]", n) },
		"objects": func(ref string) string { return strings.Repeat("{ v = ", n) + ref + strings.Repeat(" }", n) },
	}
	for name, wrap := range wraps {
		// Forward order reuses each cached result (the splice check);
		// reverse order resolves each target at its use (the depth count).
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reverse=%v", name, reverse), func(t *testing.T) {
				cfg, err := hocon.ParseString(substChain(lines, "1", wrap, reverse))
				if re := wantNestingResolveError(t, cfg, err); re.Path == "" {
					t.Fatalf("want the error from the recursion guard (with a path), got %+v", re)
				}
			})
		}
	}
}

// A duplicate self-referential assignment nests the old value in the new
// one: `a = [[…${?a}…]]` (50 arrays) written 100 times makes a 5,000 levels
// deep.
func TestIssue233_SelfReferenceChainsAreHeldToTheLimit(t *testing.T) {
	const per = 50
	line := "a = " + strings.Repeat("[", per) + "${?a}" + strings.Repeat("]", per) + "\n"
	chain := func(lines int, extra string) string {
		return "a = 1\n" + strings.Repeat(line, lines) + extra
	}
	if _, err := hocon.ParseString(chain(maxNestingDepth/per, "")); err != nil {
		t.Fatalf("a at depth %d must load: %v", maxNestingDepth, err)
	}
	cfg, err := hocon.ParseString(chain(maxNestingDepth/per, "a = [${?a}]\n"))
	_ = wantNestingResolveError(t, cfg, err)
}

// w wraps ref in 4,999 arrays: one such line fits, a second folded around it
// does not.
func w(ref string) string {
	return strings.Repeat("[", maxNestingDepth-1) + ref + strings.Repeat("]", maxNestingDepth-1)
}

// Folding a self-reference composes values without walking them; each site
// that saves a prior or merges is checked when it does, in phase 1.
func TestIssue233_ComposedValuesAreCheckedWhereTheyAreMade(t *testing.T) {
	three := func(line string) string { return strings.Repeat(line+"\n", 3) }
	for name, input := range map[string]string{
		"field prior":         "a = 1\n" + three("a = "+w("${?a}")),
		"key-path prior":      "x.a = 1\n" + three("x.a = "+w("${?x.a}")),
		"200 lines, one site": "a = 1\n" + strings.Repeat("a = "+w("${?a}")+"\n", 200),
	} {
		t.Run(name, func(t *testing.T) {
			wantPhase1NestingError(t, parseStringWith(input))
		})
	}
	for name, files := range map[string]map[string]string{
		"include prior": {
			"main.conf": "a = 1\n" + three(`include "w.conf"`),
			"w.conf":    "a = " + w("${?a}") + "\n",
		},
		// An object included over an object saves the existing one as the
		// prior, folding its self-reference into the older prior.
		"include over object prior": {
			"main.conf": "o = { h = 1 }\no = { h = " + w("${?o}") + " }\n" + `include "z.conf"` + "\n",
			"z.conf":    "o { z = 1 }\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := writeFiles(t, files)
			wantPhase1NestingError(t, parseFileWith(filepath.Join(dir, "main.conf")))
		})
	}
}

// --- No change below the limit ----------------------------------------

// Substitution hops are not nesting: Lightbend 1.4.10 loads a scalar chain
// of about 6,100 hops, and so must this.
func TestIssue233_ScalarChainsAreNotCapped(t *testing.T) {
	ident := func(ref string) string { return ref }
	for _, reverse := range []bool{false, true} {
		t.Run(fmt.Sprintf("reverse=%v", reverse), func(t *testing.T) {
			cfg, err := hocon.ParseString(substChain(6100, "1", ident, reverse))
			if err != nil {
				t.Fatalf("6,100 hops must load: %v", err)
			}
			if got := cfg.GetInt("c6100"); got != 1 {
				t.Fatalf("c6100 = %d, want 1", got)
			}
		})
	}
}

// Appending is concatenation, not nesting: `+=` desugars to
// `a = ${?a} [v]`, whose folded prior is a chain of concatenations at one
// level, however long.
func TestIssue233_AppendChainsAreNotNesting(t *testing.T) {
	const n = 4 * maxNestingDepth
	input := "a = []\n" + strings.Repeat("a += 1\n", n) + "b = [0]\n" + strings.Repeat("b = ${b} [1]\n", n)
	cfg, err := hocon.ParseString(input)
	if err != nil {
		t.Fatalf("%d appends must load: %v", n, err)
	}
	for _, k := range []string{"a", "b"} {
		got, err := cfg.GetIntSliceE(k)
		if err != nil || len(got) < n {
			t.Fatalf("%s has %d elements (%v), want at least %d", k, len(got), err, n)
		}
	}
}

// Width is not depth.
func TestIssue233_WideShallowTreesLoad(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 50_000; i++ {
		fmt.Fprintf(&b, "k%d { a = [1, 2, { b = %d }] }\n", i, i)
	}
	b.WriteString("big = [" + strings.Repeat("{ x = [1] }, ", 50_000) + "]\n")
	b.WriteString("refs = [" + strings.Repeat("${k1}, ", 5_000) + "]\n")
	if _, err := hocon.ParseString(b.String()); err != nil {
		t.Fatalf("wide, shallow config must load: %v", err)
	}
}

// One cached value placed at several depths: each use is held to the limit
// at its own depth, and uses within it load.
func TestIssue233_CachedValueReusedAtDifferentDepths(t *testing.T) {
	const height = 3000
	big := "big = " + strings.Repeat("[", height) + "1" + strings.Repeat("]", height) + "\n"
	use := func(depth int) string {
		// `${big}` as a field of an object at depth-1: big's outer array sits
		// at depth, its innermost at depth+height-1.
		return strings.Repeat("u { ", depth-1) + "v = ${big}" + strings.Repeat(" }", depth-1) + "\n"
	}
	fits := maxNestingDepth - height + 1
	input := big + "top = ${big}\n" + use(fits) + "w = [[[${big}]]]\n"
	if _, err := hocon.ParseString(input); err != nil {
		t.Fatalf("every use within the limit must load: %v", err)
	}
	// The same value, used once more one level deeper, is too deep there.
	cfg, err := hocon.ParseString(big + "top = ${big}\n" + strings.Repeat("u { ", fits) + "v = ${big}" + strings.Repeat(" }", fits) + "\n")
	_ = wantNestingResolveError(t, cfg, err)
}

// --- FromMap ------------------------------------------------------------

func TestIssue233_FromMapDepth(t *testing.T) {
	nest := func(n int, slice bool) map[string]any {
		var v any = 1
		for i := 0; i < n; i++ {
			if slice && i%2 == 0 {
				v = []any{v}
			} else {
				v = map[string]any{"a": v}
			}
		}
		return map[string]any{"root": v}
	}
	for _, slice := range []bool{false, true} {
		if _, err := hocon.FromMap(nest(maxNestingDepth, slice), ""); err != nil {
			t.Fatalf("slice=%v: depth %d must load: %v", slice, maxNestingDepth, err)
		}
		_, err := hocon.FromMap(nest(maxNestingDepth+1, slice), "")
		if err == nil || !strings.Contains(err.Error(), "nesting too deep") {
			t.Fatalf("slice=%v: want a nesting-depth error, got %v", slice, err)
		}
		// Not wrapped once per level: that message would be O(depth²).
		if len(err.Error()) > 200 {
			t.Fatalf("slice=%v: error message is %d bytes", slice, len(err.Error()))
		}
	}
	// A map that contains itself recursed until the process died.
	cyclic := map[string]any{}
	cyclic["self"] = cyclic
	if _, err := hocon.FromMap(cyclic, ""); err == nil || !strings.Contains(err.Error(), "nesting too deep") {
		t.Fatalf("want a nesting-depth error for a cyclic map, got %v", err)
	}
}

// An env-var list is an array built where it is used, one level below.
func TestIssue233_EnvListCountsItsLevel(t *testing.T) {
	t.Setenv("HOCON_GO233_LIST_0", "x")
	at := func(objects int) string {
		return strings.Repeat("a { ", objects) + "v = ${HOCON_GO233_LIST[]}" + strings.Repeat(" }", objects) + "\n"
	}
	cfg, err := hocon.ParseString(at(maxNestingDepth - 1))
	if err != nil {
		t.Fatalf("list at depth %d must load: %v", maxNestingDepth, err)
	}
	got, err := cfg.GetStringSliceE(strings.TrimSuffix(strings.Repeat("a.", maxNestingDepth-1), ".") + ".v")
	if err != nil || len(got) != 1 || got[0] != "x" {
		t.Fatalf("list = %v (%v), want [x]", got, err)
	}
	cfg, err = hocon.ParseString(at(maxNestingDepth))
	_ = wantNestingResolveError(t, cfg, err)
}

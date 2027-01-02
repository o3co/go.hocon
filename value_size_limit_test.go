// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// The size of a value (xx.hocon resolution-model §10.4, E25): substitutions
// add at most 5,000,000 weight units to the document's own size. The shapes and
// outcomes are those of xx.hocon generate/reference-model/limit_probes.py.

const sizeError = "resolved value too large"

// skipWithCoverage skips a test that builds up to the limit many times. Counting
// each statement makes it ten times as slow, and a run without coverage has it.
func skipWithCoverage(t *testing.T) {
	t.Helper()
	if testing.CoverMode() != "" {
		t.Skip("too slow with coverage")
	}
}

// lines is n lines, format filled with each line's number.
func lines(n int, format string) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, format, i)
	}
	return b.String()
}

// doubling is a0 = first and a_i = body, P standing for a_(i-1): no cycle.
func doubling(first, body string, n int) string {
	var b strings.Builder
	b.WriteString("a0 = " + first + "\n")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "a%d = %s\n", i, strings.ReplaceAll(body, "P", fmt.Sprintf("${a%d}", i-1)))
	}
	return b.String()
}

// textOf is a quoted string that weighs w.
func textOf(w int) string { return `"` + strings.Repeat("x", 16*(w-1)) + `"` }

// pastSize adds 5,000,000 + extra to the document's own size.
func pastSize(extra int) string {
	return "t = " + textOf(50_001) + "\nb = " + strings.Repeat("${t}", 100) + "\ne = " + textOf(100+extra) + "\nc = ${e}\n"
}

func TestValueSizeLimit(t *testing.T) {
	skipWithCoverage(t)
	x16 := strings.Repeat("x", 16)
	wide := "[1" + strings.Repeat(", 1", 1999) + "]"
	longKey := "{ " + strings.Repeat("k", 100_000) + " = 1 }"
	text20 := doubling(x16, "PP", 20)
	keptStacks := func(n int) string {
		s := "s0 = [${missing}]\n"
		for i := 1; i <= n; i++ {
			s += strings.Repeat(fmt.Sprintf("s%d = ${s%d}\n", i, i-1), 2)
		}
		return s
	}
	type shape struct {
		name, src       string
		loads           bool
		allowUnresolved bool
	}
	shapes := []shape{
		{"at the limit", pastSize(0), true, false},
		{"one past the limit", pastSize(1), false, false},
		// What is built is summed, so many values under the limit do not get past it.
		{"one text joined in 40 fields", text20 + lines(40, "b%d = ${a20}x\n"), false, false},
		{"one field rebuilt 40 times", text20 + "b = x\nb = ${a20}x${b}\n" + strings.Repeat("b = ${b}x\n", 40), false, false},
		{"kept concatenation of 40 texts", text20 + "b = " + strings.Repeat("${a20}", 40) + "${missing}\n", false, true},
		// What grows part by part stops before a part takes it past the limit.
		{"one field assigned a kept stack 400 times", keptStacks(18) + strings.Repeat("b = ${s18}\n", 400), false, true},
		{"one field of 400 kept concatenations", doubling("x${missing}", "PP", 18) + "b = " + strings.Repeat("${a18}", 400) + "\n", false, true},
		// Objects merge without being copied; their fields are put together when they are read.
		{"read through 60 double references", "r = ${a60.x}\ny = 1\n" + strings.Repeat(doubling("{ x = ${y} }", "P", 60), 2), false, false},
		{"list kept in an object merged 60 times", doubling("{ x = [${missing}] }", "PP", 60), false, true},
		{"kept stacks under a reader", "z = ${?a60.x.y}\n" + strings.Repeat(doubling("${missing}", "P", 60), 2), false, true},
		// V² / 8 makes room for a value appended to line by line.
		{"4,000 appends", lines(4000, "a += %d\n"), true, false},
		{"4,000 appends to a text", "a = x\n" + lines(4000, "a = ${a}\" line %d of a text\"\n"), true, false},
	}
	for _, d := range []struct {
		name            string
		build           func(int) string
		last            int // the last n that loads
		allowUnresolved bool
	}{
		{"list", func(n int) string { return doubling("[1]", "[P, P]", n) }, 19, false},
		{"object", func(n int) string { return doubling("{ v = 1 }", "{ x = P, y = P }", n) }, 19, false},
		{"text", func(n int) string { return doubling(x16, "PP", n) }, 21, false},
		{"joined list", func(n int) string { return doubling("[1]", "P P", n) }, 21, false},
		{"wide list", func(n int) string { return doubling(wide, "[P, P]", n) }, 10, false},
		{"long key", func(n int) string { return doubling(longKey, "[P, P]", n) }, 8, false},
		{"kept concatenation", func(n int) string { return doubling("x${missing}", "PP", n) }, 20, true},
		{"kept stack", keptStacks, 20, true},
	} {
		for _, n := range []int{d.last, d.last + 1, 60} {
			shapes = append(shapes, shape{fmt.Sprintf("%s doubled %d times", d.name, n), d.build(n), n == d.last, d.allowUnresolved})
		}
	}
	for _, s := range shapes {
		t.Run(s.name, func(t *testing.T) {
			cfg, err := hocon.ParseStringWithOptions(s.src, hocon.DefaultParseOptions().WithResolveSubstitutions(false))
			if err != nil {
				t.Fatal(err)
			}
			_, err = cfg.Resolve(hocon.DefaultResolveOptions().WithUseSystemEnvironment(false).WithAllowUnresolved(s.allowUnresolved))
			if s.loads {
				if err != nil {
					t.Errorf("err = %v, want it to load", err)
				}
				return
			}
			var re *hocon.ResolveError
			if !errors.As(err, &re) || !errors.Is(err, hocon.ErrResolutionLimit) || !strings.Contains(re.Message, sizeError) {
				t.Errorf("err = %T %v, want %q caused by ErrResolutionLimit", err, err, sizeError)
			}
		})
	}
}

func TestValueSizeErrorNamesTheLimit(t *testing.T) {
	for _, tc := range []struct{ src, message, path string }{
		// The document weighs 50,204.
		{pastSize(1), "resolved value too large: more than 5050204 weight units", ""},
		// The document weighs 64 and holds 63 values: 63² / 8 = 496. No optional substitution catches it.
		{"z = ${?a20}\n" + doubling(strings.Repeat("x", 16), "PP", 30), "resolved value too large: more than 5000560 weight units built", "a22"},
	} {
		_, err := hocon.ParseString(tc.src)
		var re *hocon.ResolveError
		if !errors.As(err, &re) || !errors.Is(err, hocon.ErrResolutionLimit) {
			t.Fatalf("err = %T %v", err, err)
		}
		if re.Message != tc.message || re.Path != tc.path {
			t.Errorf("message %q at %q, want %q at %q", re.Message, re.Path, tc.message, tc.path)
		}
	}
}

// For ResolveWith the document is the receiver, before its substitutions are
// replaced, and the source: 103 and 50,506 + 1 + w here.
func TestValueSizeLimitOfResolveWith(t *testing.T) {
	receiver, err := hocon.ParseStringWithOptions("b = "+strings.Repeat("${t}", 100)+"\nc = ${u}\nd = ${u}\n", hocon.DefaultParseOptions().WithResolveSubstitutions(false))
	if err != nil {
		t.Fatal(err)
	}
	for w, loads := range map[int]bool{108: true, 109: false} {
		source, err := hocon.ParseString("t = " + textOf(50_506) + "\nu = " + textOf(w) + "\n")
		if err != nil {
			t.Fatal(err)
		}
		_, err = receiver.ResolveWith(source, hocon.DefaultResolveOptions())
		if loads && err != nil || !loads && !errors.Is(err, hocon.ErrResolutionLimit) {
			t.Errorf("u of weight %d: err = %v, want it to load: %v", w, err, loads)
		}
	}
}

// ResolveWith puts one value of the source in many places. It is resolved
// once, so 3,000 references to 50,000 values end in the limit, not in 150
// million copies.
func TestValueSizeLimitSharesTheSource(t *testing.T) {
	for _, source := range []string{
		"l = [1" + strings.Repeat(", 1", 49_999) + "]\n",
		"l = {" + lines(50_000, "k%d = 1\n") + "}\n",
	} {
		receiver, err := hocon.ParseStringWithOptions(lines(3000, "f%d = ${l}\n"), hocon.DefaultParseOptions().WithResolveSubstitutions(false))
		if err != nil {
			t.Fatal(err)
		}
		src, err := hocon.ParseString(source)
		if err != nil {
			t.Fatal(err)
		}
		mb := allocated(func() { _, err = receiver.ResolveWith(src, hocon.DefaultResolveOptions()) })
		if !errors.Is(err, hocon.ErrResolutionLimit) {
			t.Errorf("err = %v, want ErrResolutionLimit", err)
		}
		if mb > 500 {
			t.Errorf("%d MB allocated", mb)
		}
	}
}

// A list joined to an object with numeric keys is a resolved list like any
// other, which is not resolved again where it is read again (r): that would
// make each of its 2^40 parts.
func TestValueSizeLimitOfAConvertedListReadAgain(t *testing.T) {
	src := "o = { \"0\" = 1 }\n" + doubling("${o} [2]", "[P, P]", 40) + "w = { v = ${a40} }\ns = ${w}\nr = ${s.v}\n"
	if _, err := hocon.ParseString(src); !errors.Is(err, hocon.ErrResolutionLimit) {
		t.Errorf("err = %v, want ErrResolutionLimit", err)
	}
}

// The size of the result is checked before all of it is put together: 1,000
// fields that each add a key to an object of 50,000 end in the limit after
// about 100 of them. Nothing more is put together once a merged field is past
// the limit: objects merged at every level would go on to 2^60 fields.
func TestValueSizeLimitStopsEarly(t *testing.T) {
	skipWithCoverage(t)
	template := "t = {" + lines(50_000, "k%d = 1\n") + "}\n"
	for _, src := range []string{
		template + lines(1000, "f%d = ${t} { extra = 1 }\n"),
		template + lines(1000, "f%[1]d = ${t}\nf%[1]d = { extra = 1 }\n"),
		strings.Repeat(doubling("{ x = 1 }", "{ x = P, y = P }", 60), 2),
	} {
		var err error
		mb := allocated(func() { _, err = hocon.ParseString(src) })
		if !errors.Is(err, hocon.ErrResolutionLimit) {
			t.Errorf("err = %v, want ErrResolutionLimit", err)
		}
		if mb > 2000 {
			t.Errorf("%d MB allocated", mb)
		}
	}
}

// The list of ${NAME[]} is made once: 3,000 references to 2,000 variables end
// in the limit, not in 6 million copies, also when ResolveWith puts it there.
func TestValueSizeLimitSharesEnvironmentLists(t *testing.T) {
	for i := 0; i < 2000; i++ {
		t.Setenv(fmt.Sprintf("HOCON_SIZE_TEST_%d", i), "x")
	}
	src := lines(3000, "f%d = ${HOCON_SIZE_TEST[]}\n")
	receiver, err := hocon.ParseStringWithOptions(src, hocon.DefaultParseOptions().WithResolveSubstitutions(false))
	if err != nil {
		t.Fatal(err)
	}
	empty, err := hocon.ParseString("")
	if err != nil {
		t.Fatal(err)
	}
	for name, resolve := range map[string]func() error{
		"ParseString": func() error { _, err := hocon.ParseString(src); return err },
		"ResolveWith": func() error { _, err := receiver.ResolveWith(empty, hocon.DefaultResolveOptions()); return err },
	} {
		var err error
		mb := allocated(func() { err = resolve() })
		if !errors.Is(err, hocon.ErrResolutionLimit) {
			t.Errorf("%s: err = %v, want ErrResolutionLimit", name, err)
		}
		if mb > 50 {
			t.Errorf("%s: %d MB allocated", name, mb)
		}
	}
}

// What AllowUnresolved keeps of a ResolveWith is written anew. A value there
// that a later assignment hides is not put together: 100 MB of text and 40
// million items here.
func TestValueSizeLimitOfWhatIsHidden(t *testing.T) {
	for _, tc := range []struct {
		refs  int
		value string
	}{
		{1000, `"` + strings.Repeat("x", 100_000) + `"`},
		{100, "[1" + strings.Repeat(", 1", 399_999) + "]"},
	} {
		receiver, err := hocon.ParseStringWithOptions("x = "+strings.Repeat("${t}", tc.refs)+"\nx = ${u}\ny = ${missing}\n", hocon.DefaultParseOptions().WithResolveSubstitutions(false))
		if err != nil {
			t.Fatal(err)
		}
		src, err := hocon.ParseString("u = 7\nt = " + tc.value + "\n")
		if err != nil {
			t.Fatal(err)
		}
		var left *hocon.Config
		mb := allocated(func() {
			left, err = receiver.ResolveWith(src, hocon.DefaultResolveOptions().WithAllowUnresolved(true))
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := left.GetInt("x"); got != 7 {
			t.Errorf("x = %d, want 7", got)
		}
		if mb > 200 {
			t.Errorf("%d MB allocated", mb)
		}
	}
}

// A concatenation of many texts makes one text, not one for each piece: 3 MB
// here, not 30 GB.
func TestLongConcatenationIsJoinedOnce(t *testing.T) {
	const n = 20_000
	text := strings.Repeat("x", 150)
	var cfg *hocon.Config
	var err error
	mb := allocated(func() {
		cfg, err = hocon.ParseString(`t = "` + text + "\"\nx = " + strings.Repeat("${t}", n) + "\n")
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(cfg.GetString("x")); got != n*len(text) {
		t.Errorf("x has %d bytes, want %d", got, n*len(text))
	}
	if mb > 200 {
		t.Errorf("%d MB allocated", mb)
	}
}

// What AllowUnresolved keeps of a ResolveWith joins its lists in one array too:
// 80 MB here, not one copy for each piece.
func TestLongListConcatenationIsJoinedOnce(t *testing.T) {
	const n = 200
	receiver, err := hocon.ParseStringWithOptions("x = "+strings.Repeat("${t}", n)+"\ny = ${missing}\n", hocon.DefaultParseOptions().WithResolveSubstitutions(false))
	if err != nil {
		t.Fatal(err)
	}
	src, err := hocon.ParseString("t = [1" + strings.Repeat(", 1", 9_999) + "]\n")
	if err != nil {
		t.Fatal(err)
	}
	mb := allocated(func() {
		_, err = receiver.ResolveWith(src, hocon.DefaultResolveOptions().WithAllowUnresolved(true))
	})
	if err != nil {
		t.Fatal(err)
	}
	if mb > 1500 {
		t.Errorf("%d MB allocated", mb)
	}
}

// A value that keeps something unresolved is resolved again where it is read,
// not shared: the x of c is {w = 3} alone.
func TestKeptValueReadAgain(t *testing.T) {
	cfg, err := hocon.ParseStringWithOptions("a = {}\na = [${U}]\np.b = {x = ${a}}\np.b = {x = {w = 3}}\nc = ${p.b}\n", hocon.DefaultParseOptions().WithResolveSubstitutions(false))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = cfg.Resolve(hocon.DefaultResolveOptions().WithAllowUnresolved(true))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.GetInt("c.x.w"); got != 3 {
		t.Errorf("c.x.w = %d, want 3", got)
	}
}

// A resolved value that is read again is a value of its own, though it is not
// copied until something reads it: what its fields are goes by where they stand
// (xx.hocon resolution-model §10.2 item 11). Lightbend 1.4.10 gives the first
// result and rejects the second document too.
func TestResolvedValueReadAgain(t *testing.T) {
	cfg, err := hocon.ParseString("b = ${?a.x} {}\na.x.x = 0\na.x.x = ${?b}\na.x.x = ${b.x}\n")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := cfg.GetIntE("a.x.x"); err != nil || got != 0 {
		t.Errorf("a.x.x = %d, %v, want 0", got, err)
	}
	_, err = hocon.ParseString(`
		c.x = ${?c}
		b.x.y = ${c}
		a = { z = ${?b.x} } { x = { y = ${a.x} }, z = ${a.x}, x = { y = ${b.x} } }
		a.x.x = [ ${?a} ]
		c.x = ${b}
		a = ${?b} ${c.x}
	`)
	if err == nil || !strings.Contains(err.Error(), "circular reference") {
		t.Errorf("err = %v, want a circular reference", err)
	}
}

// An object that replaces a list ignores fallbacks from there on. Setting that
// flag does not copy the object: one of 5,000 keys gets it in 2,000 places here,
// which the limit stops, and the fields are not made 2,000 times before that.
func TestReferenceOverAListSharesTheObject(t *testing.T) {
	receiver, err := hocon.ParseStringWithOptions(lines(2000, "p%[1]d = [1]\np%[1]d = ${s}\n"), hocon.DefaultParseOptions().WithResolveSubstitutions(false))
	if err != nil {
		t.Fatal(err)
	}
	src, err := hocon.ParseString("s {\n" + lines(5000, "k%[1]d = 1\n") + "}\n")
	if err != nil {
		t.Fatal(err)
	}
	mb := allocated(func() { _, err = receiver.ResolveWith(src, hocon.DefaultResolveOptions()) })
	if !errors.Is(err, hocon.ErrResolutionLimit) {
		t.Errorf("err = %v, want the limit", err)
	}
	if mb > 200 {
		t.Errorf("%d MB allocated", mb)
	}
}

// Such an object still ignores fallbacks once it is resolved, and one that is
// read through it does not.
func TestReferenceOverAListIgnoresFallbacks(t *testing.T) {
	cfg, err := hocon.ParseString("s = {k = {x = 1}}\nc = ${s}\na = [1]\na = ${c}\nb = ${a}\n")
	if err != nil {
		t.Fatal(err)
	}
	fb, err := hocon.ParseString("a.y = 2\na.k.y = 2\nb.y = 2\nc.y = 2\n")
	if err != nil {
		t.Fatal(err)
	}
	merged := cfg.WithFallback(fb)
	for path, want := range map[string]bool{"a.y": false, "a.k.y": false, "a.k.x": true, "b.y": true, "c.y": true} {
		if got := merged.Has(path); got != want {
			t.Errorf("Has(%s) = %v, want %v", path, got, want)
		}
	}
}

// allocated is how many MB f allocates in all.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return (after.TotalAlloc - before.TotalAlloc) >> 20
}

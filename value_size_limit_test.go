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
		{"objects merged at every level", strings.Repeat(doubling("{ x = 1 }", "{ x = P, y = P }", 60), 2), false, false},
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
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err = receiver.ResolveWith(src, hocon.DefaultResolveOptions())
		runtime.ReadMemStats(&after)
		if !errors.Is(err, hocon.ErrResolutionLimit) {
			t.Errorf("err = %v, want ErrResolutionLimit", err)
		}
		if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 500 {
			t.Errorf("%d MB allocated", mb)
		}
	}
}

// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/o3co/go.hocon/internal/parser"
)

// The shapes of xx.hocon generate/reference-model/limit_probes.py, small ones
// only, with the counts the reference model gives (resolution-model §10.3).

// ring: a_i = body(a_(i+1)), written twice; %[1]d is the next key.
func ring(n int, body string) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "a%d = %s\n", i, fmt.Sprintf(body, (i+1)%n))
	}
	return b.String() + b.String()
}

// dense: k keys, each reading all k, written twice.
func dense(k int) string {
	var refs, b strings.Builder
	for j := 1; j <= k; j++ {
		fmt.Fprintf(&refs, "${?k%d}", j)
	}
	for i := 1; i <= k; i++ {
		fmt.Fprintf(&b, "k%d = %s\n", i, refs.String())
	}
	return b.String() + b.String()
}

// wide: a two-key cycle, each value reading the other key w times.
func wide(w int) string {
	return strings.Repeat("a = "+strings.Repeat("${?b}", w)+"\nb = "+strings.Repeat("${?a}", w)+"\n", 2)
}

// cyclicChain: c0 = ${?c_n}, c_i = { v = ${?c_(i-1)} }.
func cyclicChain(n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "c0 = ${?c%d}\n", n)
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "c%d = { v = ${?c%d} }\n", i, i-1)
	}
	return b.String()
}

const (
	loads   = "loads"
	atCount = "more than 100000 lookups"
	atSize  = "weight units built"
)

func TestLimitCountsAreTheModels(t *testing.T) {
	const str, arr, obj = "${?a%[1]d}${?a%[1]d}x", "[${?a%[1]d}, ${?a%[1]d}]", "{ x = ${?a%[1]d}, y = ${?a%[1]d} }"
	x64, y64 := strings.Repeat("x", 64), strings.Repeat("y", 64)
	for _, tc := range []struct {
		name, src  string
		unresolved bool
		values     int64
		lookups    int
		weight     int64
		outcome    string
	}{
		{"dense4", dense(4), false, 33, 6472, 0, loads},
		{"dense5", dense(5), false, 51, 100001, 0, atCount},
		{"wide8", wide(8), false, 33, 133, 0, loads},
		{"ring_plain8", ring(8, "${?a%d}"), false, 17, 2183, 0, loads},
		{"ring_plain40", ring(40, "${?a%d}"), false, 81, 100001, 0, atCount},
		{"ring_str16", ring(16, str), false, 97, 22, 1048606, atSize},
		{"ring_str64", ring(64, str), false, 385, 24, 4194336, atSize},
		{"ring_arr16", ring(16, arr), false, 97, 15, 98271, loads},
		{"ring_arr64", ring(64, arr), false, 385, 21, 4194260, atSize},
		{"ring_obj16", ring(16, obj), false, 81, 47, 851902, atSize},
		{"ring_obj16_keys64", ring(16, "{ "+x64+" = ${?a%[1]d}, "+y64+" = ${?a%[1]d} }"), false, 81, 47, 851902, atSize},
		{"ring_obj16_pad1000", "pad = [1" + strings.Repeat(", 1", 999) + "]\n" + ring(16, obj), false, 1082, 47, 2490250, loads},
		{"cyclic_chain_n500", cyclicChain(500), false, 1002, 0, 125250, loads},
		// allowUnresolved (§8.2): a kept value weighs 1 + what it keeps.
		{"ring_str_unresolved8", ring(8, str+"${missing}"), true, 65, 30, 201300, loads},
		{"ring_str_unresolved16", ring(16, str+"${missing}"), true, 129, 36, 1572865, atSize},
		{"ring_arr_unresolved8", ring(8, "[${?a%[1]d}, ${?a%[1]d}, ${missing}]"), true, 65, 35, 63679, loads},
		{"ring_arr_unresolved12", ring(12, "[${?a%[1]d}, ${?a%[1]d}, ${missing}]"), true, 97, 45, 1019403, atSize},
		{"kept_duplicate_object", "p = ${?q}\nq = ${?p}${a}\nb = ${missing}\nb = {x=1}\na = ${b}\na = ${b}\n", true, 9, 4, 24, loads},
		{"j10_document_list_folded_once", "p = ${?q}\nq = ${?p}${a}\na = ${c.y}\nc.y {x : [${m}]}\nc : ${?c}\n", true, 10, 4, 11, loads},
		{"kept_guard_after_kept_value", "p = ${?q}\nq = ${?p}${d}\nd = 1${b.y.k}\nd : ${?b} {}\nd = ${d}\n", true, 9, 4, 26, loads},
		{"kept_guard_overlay_field", "p = ${?q}\nq = ${?p}${b}\nc {x {x = {} {}, y : 1}}\nb = ${?c}\nb : {y {}, k {}, x = ${c.k.x}}\nb : {}${?b}\n", true, 15, 4, 37, loads},
		{"kept_reference_carries", "p = ${?q}\nq = ${?p}${a}\nb = [[]]\nb = ${missing}\nb = {x=1}\na = ${b}\n", true, 10, 3, 5, loads},
		{"kept_shadow_skip", "p = ${?q}\nq = ${?p}${a}\nb = ${z}\nb = {x=1}\na.x = 2\na = ${b}\na = ${b}\n", true, 11, 4, 24, loads},
		// A space after a list is dropped by the join and weighs nothing.
		{"dropped spaces", "p = ${?q}\nq = ${?p}${a}\nl = [1]\na = ${l} ${l}   ${l}\n", false, 11, 4, 24, loads},
		// A §5.5 result weighs as its base: x.c's three entries, not the
		// reference that replaces them.
		{"rewritten child", "p = ${?q}\nq = ${?p}${a}\nx.c = [[]]\nx.c = ${missing}\nx.c = {x=1}\na = ${x}\n", true, 11, 3, 20, loads},
		// No region: a self re-entry (E23) does not open one.
		{"self re-entry", "a = ${?a}\nb = [${?b}, ${?b}]\nc = ${b}${b}\n", false, 7, 0, 0, loads},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ast, err := parser.ParseBytes([]byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			root, err := Build(ast, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			Freeze(root)
			if got := documentValues(root); got != tc.values {
				t.Errorf("V = %d, want %d", got, tc.values)
			}
			r := newResolver(root, Options{AllowUnresolved: tc.unresolved})
			_, err = r.resolveObj(root, RootView, nil)
			var e *Error
			switch {
			case err == nil && tc.outcome != loads:
				t.Errorf("it loads, want the limit %q", tc.outcome)
			case err != nil && (tc.outcome == loads || !errors.As(err, &e) || e.Kind != KindLimit || !strings.Contains(e.Message, tc.outcome)):
				t.Errorf("err = %v, want %s", err, tc.outcome)
			}
			if r.limits.lookups != tc.lookups || r.limits.weight != tc.weight {
				t.Errorf("lookups %d, weight %d; want %d, %d", r.limits.lookups, r.limits.weight, tc.lookups, tc.weight)
			}
		})
	}
}

// What a resolve builds (§10.4), and the size of its result, as the reference
// model counts them.
func TestBuiltCountsAreTheModels(t *testing.T) {
	for _, tc := range []struct {
		name, src   string
		unresolved  bool
		built, size int64
	}{
		{"joined texts", "a = xxxxxxxxxxxxxxxx\nb = ${a}${a}\nc = ${b} ${b}\n", false, 11, 11},
		{"appended list", "a = [1]\na += 2\na += 3\n", false, 9, 5},
		{"merged objects", "t = { x = { p = 1 } }\na = ${t}\na = { x = { q = 2 } }\nb = ${t} ${a}\n", false, 20, 12},
		{"objects read through a path", "r = ${c.x}\ny = 1\na = { x = ${y} }\nb = ${a}\nb = ${a}\nc = ${b}\nc = ${b}\n", false, 22, 9},
		{"list and object", "r = ${?b.x}\ny = 1\na = [${y}]\na = { x = ${y} }\nb = ${a}\nb = ${a}\n", false, 7, 6},
		{"kept concatenation", "a = x${missing}\nb = ${a}${a}\nc = ${b}y${b}\n", true, 18, 19},
		{"kept stack", "a = [${missing}]\nb = ${a}\nb = ${a}\nc = ${b}\nc = ${b}\n", true, 8, 15},
		{"list kept in merged objects", "a = { x = [${missing}] }\nb = ${a}${a}\nc = ${b}${b}\n", true, 26, 18},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ast, err := parser.ParseBytes([]byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			root, err := Build(ast, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			Freeze(root)
			r := newResolver(root, Options{AllowUnresolved: tc.unresolved})
			out, err := r.resolveObj(root, RootView, nil)
			if err == nil {
				err = r.limits.finished(out)
			}
			if err != nil {
				t.Fatal(err)
			}
			if size := (&Weigher{keys: true}).Weight(out); r.limits.built != tc.built || size != tc.size {
				t.Errorf("built %d, size %d; want %d, %d", r.limits.built, size, tc.built, tc.size)
			}
		})
	}
}

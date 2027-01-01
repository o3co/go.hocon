// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// ResolveWith looks substitutions up in the source only (xx.hocon#202;
// resolution-model §8.4).

package hocon_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

const failed = "error"

func deferredConfig(t *testing.T, text string) *hocon.Config {
	t.Helper()
	c, err := hocon.ParseStringWithOptions(text, hocon.DefaultParseOptions().WithResolveSubstitutions(false))
	if err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	return c
}

func sourceConfig(t *testing.T, text string) *hocon.Config {
	t.Helper()
	c, err := deferredConfig(t, text).Resolve(hermetic)
	if err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	return c
}

var hermetic = hocon.DefaultResolveOptions().WithUseSystemEnvironment(false)

// outcome is c as JSON, or failed when err is a resolve error.
func outcome(t *testing.T, c *hocon.Config, err error) string {
	t.Helper()
	if err != nil {
		var re *hocon.ResolveError
		if !errors.As(err, &re) {
			t.Fatalf("not a ResolveError: %v", err)
		}
		return failed
	}
	out, err := c.RenderJSONForTest()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestResolveWithReadsTheSourceAndNotTheReceiver(t *testing.T) {
	for _, tc := range []struct{ receiver, source, want string }{
		// Every result is Lightbend 1.4.10's.
		{"x = ${a}\na = 1", "a = 2", `{"a":1,"x":2}`},
		{"x = ${a}\na = 1", "b = 2", failed},
		{"x = ${?a}\na = 1", "b = 2", `{"a":1}`},
		{"x = ${a}", "a = 2\nb = 3", `{"x":2}`},
		{"x = ${a}", "a = null", `{"x":null}`},
		{"x = ${a.b}", "a.b = 2", `{"x":2}`},
		{"x = ${a.b}", "a = 2", failed},
		{"x = ${x}", "x = 2", `{"x":2}`},
		{"x = ${?x}", "y = 2", "{}"},
		{"a.x = ${?m}", "a.x = 2", `{"a":{}}`},
		{"v = ${?m}", "v = 2", "{}"},
		{"a += 2", "a = [7]", `{"a":[7,2]}`},
		{"a = ${a} [2]", "a = [7]", `{"a":[7,2]}`},
		{"a += 2", "b = 1", `{"a":[2]}`},
		{"a = {x = 1, y = ${a.x}}", "a.x = 5", `{"a":{"x":1,"y":5}}`},
		{"a = {x = 1}\na = {y = ${a.x}}", "a.x = 5", `{"a":{"x":1,"y":5}}`},
		{"a = {x = 1}\na = {y = ${a.x}}", "b = 1", failed},
		{"a = [1]\na = [${a}]", "a = 5", `{"a":[5]}`},
		{"a = [1]\na = [${a}]", "b = 5", failed},
		{"a = null\na = {x = ${a}}", "a = 5", `{"a":{"x":5}}`},
		{"x = ${o}", "o = {k = 1}", `{"x":{"k":1}}`},
		{"x = ${o}{c = 1}", "o = {d = 2}", `{"x":{"c":1,"d":2}}`},
		{"x = ${o}[3]", "o = [1, 2]", `{"x":[1,2,3]}`},
		{"x = ${a}${b}", "a = 1\nb = 2", `{"x":"12"}`},
		{"x = ${a}[1]", "a = 2", failed},
		{"x = ${a} ${?m} s", "a = 1", `{"x":"1  s"}`},
		{"x = ${?m}${?n}", "a = 1", "{}"},
		{"x = [${?m}, ${a}, 3]", "a = 1", `{"x":[1,3]}`},
		{"x = [{y = ${a}}]", "a = 1", `{"x":[{"y":1}]}`},
		{"x = ${m}\ny = ${x}", "x = 3\nm = 4", `{"x":4,"y":3}`},
		{"x = ${m}\nx = 5", "a = 1", `{"x":5}`},
		{"x = {y = ${m}}\nx = 5", "a = 1", `{"x":5}`},
		// a scalar or a list hides what is assigned before it
		{"a = {k = [1]}\na = [5]\na.k += 2", "a.k = [7]", `{"a":{"k":[7,2]}}`},

		// Lightbend has no answer here (ConfigException.BugOrBroken): a field
		// with several assignments left. Its own earlier ones are read by a
		// look-back, and merged as in any document.
		{"a = [1]\na += 2", "a = [7]", `{"a":[1,2]}`},
		{"a = [1]\na = ${a} [2]", "b = 1", `{"a":[1,2]}`},
		{"a = {x = 1}\na = ${a}{y = 2}", "b = 1", `{"a":{"x":1,"y":2}}`},
		{"a = {b = {c = 1}}\na = ${a.b}", "a.b = {d = 5}", `{"a":{"b":{"c":1},"c":1}}`},
		{"a = ${?m}\na += 2", "a = [7]", `{"a":[7,2]}`},
		{"a = {x = 1}\na = ${b}", "b = {y = 2}", `{"a":{"x":1,"y":2}}`},
		{"a = ${b}\na = {x = 1}", "b = {z = 3}\na = {y = 2}", `{"a":{"x":1,"z":3}}`},
		{"a = 1\na = ${?m}", "b = 1", `{"a":1}`},
		{"a = ${m}\na = ${b}", "b = 5", `{"a":5}`},
		{"a = ${m}\na = ${b}", "b = {k = 1}", failed},
		{"x = ${o}\nx.k += 2", "o = {k = [1]}\nx.k = [7]", `{"x":{"k":[1,2]}}`},
		{"x = ${o}\nx.j.k = ${x.j.k} [2]", "o.j.k = [1]", `{"x":{"j":{"k":[1,2]}}}`},
		{"x = {k = [1]}\nx = ${?m}\nx.k += 2", "b = 1", `{"x":{"k":[1,2]}}`},
		// a scalar or a list hides what is assigned before it
		{"a = ${o}\na = ${s}\na.k += 2", "o.k = [1]\ns = 3\na.k = [7]", `{"a":{"k":[7,2]}}`},
		{"a = ${o}\na = ${s} x\na.k += 2", "o.k = [1]\ns = y\na.k = [7]", `{"a":{"k":[7,2]}}`},
		{"a = ${o}\na = ${l} [1]\na.k += 2", "o.k = [1]\nl = [3]\na.k = [7]", `{"a":{"k":[7,2]}}`},
		// nothing inside a list is looked back to
		{"a = [{b = 1, b = ${?a.b}}]", "a.b = 2", `{"a":[{"b":2}]}`},
		{"a = [{b = 1, b = ${a.b}}]", "a.b = 2", `{"a":[{"b":2}]}`},
		{"a = [[{b = {c = 1}, b = {c = ${a.b.c}}}]]", "a.b.c = 2", `{"a":[[{"b":{"c":2}}]]}`},
		{"a = [{b = 1, b = ${a.b}}]", "c = 2", failed},
	} {
		got, err := deferredConfig(t, tc.receiver).ResolveWith(sourceConfig(t, tc.source), hermetic)
		if got := outcome(t, got, err); got != tc.want {
			t.Errorf("%q with %q: got %s, want %s", tc.receiver, tc.source, got, tc.want)
		}
	}
}

// Resolved with the source as far as it goes, then with the fallback. Every
// result is Lightbend 1.4.10's.
func TestWhatAPartialResolveWithLeftIsADocumentOfItsOwn(t *testing.T) {
	for _, tc := range []struct{ receiver, source, fallback, want string }{
		{"x = ${a}\ny = ${m}", "a = 1", "m = 2", `{"m":2,"x":1,"y":2}`},
		{"x = ${a}\ny = ${m}", "a = 1", "a = 9\nm = 2", `{"a":9,"m":2,"x":1,"y":2}`},
		{"x = ${?a}\ny = ${m}", "b = 1", "a = 9\nm = 2", `{"a":9,"m":2,"y":2}`},
		{"x = ${a}${m}", "a = 1", "m = 2", `{"m":2,"x":"12"}`},
		{"x = [${?a}, ${m}]", "b = 1", "a = 9\nm = 2", `{"a":9,"m":2,"x":[2]}`},
		{"x = ${m}\ny = ${x}", "x = 3", "m = 9", `{"m":9,"x":9,"y":3}`},
		{"x = ${m}\nm = 1", "a = 1", "b = 2", `{"b":2,"m":1,"x":1}`},
		{"x = ${o}\ny = ${m}", "o = {k = 1}", "x = {j = 2}\nm = 3", `{"m":3,"x":{"j":2,"k":1},"y":3}`},
		{"x = ${o}\ny = ${m}", "o = null\no = {k = 1}", "x = {j = 2}\nm = 3", `{"m":3,"x":{"j":2,"k":1},"y":3}`},
		{"a = null\na = {k = ${v}}\ny = ${m}", "v = 1", "a = {j = 2}\nm = 3", `{"a":{"k":1},"m":3,"y":3}`},
		{"a.x = ${v}\ny = ${m}", "a.z = 1\nv = 2", "m = 3", `{"a":{"x":2},"m":3,"y":3}`},
		{"x = ${o} ${p} {j = 2}\ny = ${m}", "o = {k = 1, l = {a = 1}}\np = {k = 3, l = {b = 2}}", "m = 1", `{"m":1,"x":{"j":2,"k":3,"l":{"a":1,"b":2}},"y":1}`},
		{"a = {k = [1]}\na = [5]\na.k += 2\nz = ${m}", "a.k = [7]", "m = 1", `{"a":{"k":[7,2]},"m":1,"z":1}`},
		{"a = ${o}\na = [${u}]\na.k += 2\nz = ${m}", "o.k = [1]\na.k = [7]", "m = 1\nu = 1", `{"a":{"k":[7,2]},"m":1,"u":1,"z":1}`},
	} {
		left := partly(t, tc.receiver, tc.source)
		got, err := left.WithFallback(sourceConfig(t, tc.fallback)).Resolve(hermetic)
		if got := outcome(t, got, err); got != tc.want {
			t.Errorf("%q with %q, then %q: got %s, want %s", tc.receiver, tc.source, tc.fallback, got, tc.want)
		}
	}
}

// Lightbend has no answer here (ConfigException.BugOrBroken).
func TestWhatAPartialResolveWithLeftWithoutAnAnswerOfLightbends(t *testing.T) {
	for _, tc := range []struct{ receiver, source, fallback, want string }{
		// never joined: a later value hides it
		{"x = ${a}[1]\nx = ${b}\ny = ${m}", "a = 2\nb = 5", "m = 3", `{"m":3,"x":5,"y":3}`},
		// a scalar or a list hides what is assigned before it
		{"a = ${o}\na = ${s}\na.k += 2\nz = ${m}", "o.k = [1]\ns = 3\na.k = [7]", "m = 1", `{"a":{"k":[7,2]},"m":1,"z":1}`},
		// joined once the object can be read as a list
		{"x = ${l}{0 = 1, 0 = ${m}}", "l = [7]", "m = 2", `{"m":2,"x":[7,2]}`},
	} {
		got, err := partly(t, tc.receiver, tc.source).WithFallback(sourceConfig(t, tc.fallback)).Resolve(hermetic)
		if got := outcome(t, got, err); got != tc.want {
			t.Errorf("%q with %q: got %s, want %s", tc.receiver, tc.source, got, tc.want)
		}
	}
}

// partly is receiver resolved with source as far as it goes, something left.
func partly(t *testing.T, receiver, source string) *hocon.Config {
	t.Helper()
	left, err := deferredConfig(t, receiver).ResolveWith(sourceConfig(t, source), hermetic.WithAllowUnresolved(true))
	if err != nil {
		t.Fatalf("%q with %q: %v", receiver, source, err)
	}
	if left.IsResolved() {
		t.Fatalf("%q with %q: nothing is left", receiver, source)
	}
	return left
}

func TestAPartialResultDoesNotRememberTheSource(t *testing.T) {
	left := partly(t, "x = ${m}\ny = ${?a}", "a = {k = 1}\nb = 2")
	got, err := left.WithFallback(deferredConfig(t, "m = ${b}")).Resolve(hermetic)
	if got := outcome(t, got, err); got != failed {
		t.Errorf("b is the source's only: got %s", got)
	}
	got, err = left.WithFallback(sourceConfig(t, "m = 3")).Resolve(hermetic)
	if got := outcome(t, got, err); got != `{"m":3,"x":3,"y":{"k":1}}` {
		t.Errorf("got %s", got)
	}
}

func TestAValueUsedTwiceIsNotChangedByWhatIsWrittenOnIt(t *testing.T) {
	for _, tc := range []struct{ receiver, source, want string }{
		{
			"x = ${o}{j = 1}\nx.k = 5\nx.l.a = 6\ny = ${o}\nz = ${m}",
			"o = {k = 1, l = {a = 1}}",
			`{"m":2,"x":{"j":1,"k":5,"l":{"a":6}},"y":{"k":1,"l":{"a":1}},"z":2}`,
		},
		{ // a stack of the copy grows
			"x = ${o}\nx.k = ${?x.k} [2, ${m}]\ny = ${o}",
			"o = {k = [1]}",
			`{"m":2,"x":{"k":[1,2,2]},"y":{"k":[1]}}`,
		},
	} {
		source := sourceConfig(t, tc.source)
		left, err := deferredConfig(t, tc.receiver).ResolveWith(source, hermetic.WithAllowUnresolved(true))
		if err != nil {
			t.Fatal(err)
		}
		got, err := left.WithFallback(sourceConfig(t, "m = 2")).Resolve(hermetic)
		if got := outcome(t, got, err); got != tc.want {
			t.Errorf("%q: got %s, want %s", tc.receiver, got, tc.want)
		}
	}
}

func TestResolveWithReadsAnIncludedPathInFullThenAsWritten(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"i.conf": "x = ${v}\nv = 1", "main.conf": `p { include "i.conf" }`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	receiver, err := hocon.ParseFileWithOptions(filepath.Join(dir, "main.conf"),
		hocon.DefaultParseOptions().WithResolveSubstitutions(false))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ source, want string }{
		{"p.v = 2\nv = 3", `{"p":{"v":1,"x":2}}`},
		{"v = 3", `{"p":{"v":1,"x":3}}`},
		{"q = 3", failed},
	} {
		got, err := receiver.ResolveWith(sourceConfig(t, tc.source), hermetic)
		if got := outcome(t, got, err); got != tc.want {
			t.Errorf("%q: got %s, want %s", tc.source, got, tc.want)
		}
	}
}

func TestResolveWithReadsTheEnvironmentAfterTheSource(t *testing.T) {
	t.Setenv("RW_ONLY", "env")
	t.Setenv("RW_LIST_0", "e0")
	receiver := deferredConfig(t, "x = ${RW_ONLY}\ny = ${?RW_LIST[]}\nz = ${m}\nRW_ONLY = own")
	opts := hocon.DefaultResolveOptions()
	for _, tc := range []struct{ source, want string }{
		{"m = 1", `{"RW_ONLY":"own","x":"env","y":["e0"],"z":1}`},
		{"m = 1\nRW_ONLY = src", `{"RW_ONLY":"own","x":"src","y":["e0"],"z":1}`},
	} {
		got, err := receiver.ResolveWith(sourceConfig(t, tc.source), opts)
		if got := outcome(t, got, err); got != tc.want {
			t.Errorf("%q: got %s, want %s", tc.source, got, tc.want)
		}
	}
	// Put in place also when something else is left unresolved.
	left, err := receiver.ResolveWith(sourceConfig(t, "a = 1"), opts.WithAllowUnresolved(true))
	if err != nil {
		t.Fatal(err)
	}
	got, err := left.WithFallback(sourceConfig(t, "m = 1")).Resolve(hermetic)
	if got := outcome(t, got, err); got != `{"RW_ONLY":"own","m":1,"x":"env","y":["e0"],"z":1}` {
		t.Errorf("after a partial ResolveWith: got %s", got)
	}
}

func TestResolveWithNilIsAnEmptySource(t *testing.T) {
	got, err := deferredConfig(t, "x = ${?a}\na = 1").ResolveWith(nil, hermetic)
	if got := outcome(t, got, err); got != `{"a":1}` {
		t.Errorf("got %s", got)
	}
}

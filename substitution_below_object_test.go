// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// `b = ${x}` stays below the object that later lines build at b.
func TestSubstitutionBelowLaterLines(t *testing.T) {
	const both = `{"b":{"c":1,"d":2,"k":1},"x":{"k":1}}`
	for _, tc := range []struct{ name, src, want string }{
		{"one dotted key", "b = ${x}\nb.c = 1", `{"b":{"c":1,"k":1},"x":{"k":1}}`},
		{"two dotted keys", "b = ${x}\nb.c = 1\nb.d = 2", both},
		{"two objects", "b = ${x}\nb { c = 1 }\nb { d = 2 }", both},
		{"a concatenation", "b = ${x} { c = 1 }\nb.d = 2", both},
		{"overridden", "b = ${x}\nb.k = 0\nb.c = 1", `{"b":{"c":1,"k":0},"x":{"k":1}}`},
		{"in an object", "o { b = ${x}\nb.c = 1\nb.d.e = 2 }", `{"o":{"b":{"c":1,"d":{"e":2},"k":1}},"x":{"k":1}}`},
		{"undefined", "b = ${?u}\nb.c = 1", `{"b":{"c":1},"x":{"k":1}}`},
		{"undefined over an object", "b.a = 1\nb = ${?u}\nb.c = 1", `{"b":{"a":1,"c":1},"x":{"k":1}}`},
		{"text and lists", "b = ${x}\nb { t = 10 s, l = [1, { z = 2 }] }\nb { d = 2 }", `{"b":{"d":2,"k":1,"l":[1,{"z":2}],"t":"10 s"},"x":{"k":1}}`},
		{"text below", "b = 10 s\nb.c = 1\nb { d = 2 }", `{"b":{"c":1,"d":2},"x":{"k":1}}`},
		{"a later list with a substitution", "b = ${?u}\nb { l = [${?u}, 3] }\nb { d = 2 }", `{"b":{"d":2,"l":[3]},"x":{"k":1}}`},
		{"a later concatenation of objects", "b = ${?u}\nb { o = { p = 1 } { q = 2 } }\nb { d = 2 }", `{"b":{"d":2,"o":{"p":1,"q":2}},"x":{"k":1}}`},
		{"a later key set twice", "b = ${?u}\nb { l = ${?u}, l = 3 }\nb { d = 2 }", `{"b":{"d":2,"l":3},"x":{"k":1}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := hocon.ParseString("x { k = 1 }\n" + tc.src)
			if err != nil {
				t.Fatal(err)
			}
			got, err := cfg.RenderJSONForTest()
			if err != nil {
				t.Fatal(err)
			}
			assertSameJSON(t, got, tc.want)
		})
	}

	_, err := hocon.ParseString("b = ${u}\nb.c = 1")
	var re *hocon.ResolveError
	if !errors.As(err, &re) {
		t.Errorf("a required undefined substitution: got %v, want a *ResolveError", err)
	}
}

// A substitution below the receiver's object does not shut out the fallback.
func TestSubstitutionBelowObjectWithFallback(t *testing.T) {
	parse := func(src string) *hocon.Config {
		cfg, err := hocon.ParseStringWithOptions(src, hocon.DefaultParseOptions().WithResolveSubstitutions(false))
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	for _, top := range []string{"db = ${?u}\ndb.port = 1", "db = ${?u}\ndb { port = 1 }"} {
		cfg, err := parse(top).WithFallback(parse("db.host = h")).Resolve(hocon.DefaultResolveOptions())
		if err != nil {
			t.Fatal(err)
		}
		got, err := cfg.RenderJSONForTest()
		if err != nil {
			t.Fatal(err)
		}
		assertSameJSON(t, got, `{"db":{"host":"h","port":1}}`)
	}
}

// The same in a file included under a key, where ${x} names a key of the file.
func TestSubstitutionBelowLaterLinesInAnInclude(t *testing.T) {
	for name, tc := range map[string]struct{ main, inc, want string }{
		"x in the file":     {`o { include "inc.conf" }`, "x { k = 1 }\nb = ${x}\nb.c = 1", `{"o":{"b":{"c":1,"k":1},"x":{"k":1}}}`},
		"x in the includer": {"x { k = 1 }\n" + `o { include "inc.conf" }`, "b = ${x}\nb.c = 1", `{"o":{"b":{"c":1,"k":1}},"x":{"k":1}}`},
		"a line after it":   {`o { include "inc.conf" }` + "\no.b.d = 2", "x { k = 1 }\nb = ${x}\nb.c = 1", `{"o":{"b":{"c":1,"d":2,"k":1},"x":{"k":1}}}`},
	} {
		t.Run(name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"main.conf": tc.main, "inc.conf": tc.inc})
			cfg, err := hocon.ParseFile(dir + "/main.conf")
			if err != nil {
				t.Fatal(err)
			}
			got, err := cfg.RenderJSONForTest()
			if err != nil {
				t.Fatal(err)
			}
			assertSameJSON(t, got, tc.want)
		})
	}
	dir := writeFiles(t, map[string]string{"main.conf": `o { include "inc.conf" }`, "inc.conf": "b = ${x}\nb.c = 1"})
	var re *hocon.ResolveError
	if _, err := hocon.ParseFile(dir + "/main.conf"); !errors.As(err, &re) {
		t.Errorf("a required undefined substitution: got %v, want a *ResolveError", err)
	}
}

func assertSameJSON(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

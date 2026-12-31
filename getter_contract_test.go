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
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// The getter contract (E12 decision 12, xx.hocon docs/fixture-conventions.md
// "Getter assertions"): the type is checked first, then whether the value is
// resolved; a path below a null is missing (o3co/xx.hocon#191), below another
// scalar or a list a type mismatch.
func TestGetterContract(t *testing.T) {
	const (
		value       = "value"
		missing     = "missing"
		typeErr     = "type error"
		notResolved = "not resolved"
		null        = "null"
	)
	outcome := func(err error) string {
		var ce *hocon.ConfigError
		switch {
		case err == nil:
			return value
		case errors.Is(err, hocon.ErrNotResolved):
			return notResolved
		case errors.As(err, &ce) && ce.Message == "key not found":
			return missing
		case errors.As(err, &ce) && ce.Message == "value is null":
			return null
		case wrongType(err):
			return typeErr
		}
		return err.Error()
	}
	const src = `
n = null
s = 1
l = [1]
o { x = 1, u = ${m} }
u = ${m}
c = ${m} x
lu = [${m}]
# a merge kept unresolved, an object on top: x ignores fallbacks, y does not
k = ${m}
k { x = 1, y { z = 1 }, l = [2], w = ${m} }
# a merge kept unresolved, a reference on top
r { x = 1 }
r = ${m}
`
	type want struct{ str, arr, obj string }
	for name, resolve := range map[string]bool{"resolved as far as it goes": true, "not resolved yet": false} {
		cfg, err := hocon.ParseStringWithOptions(src, hocon.DefaultParseOptions().WithResolveSubstitutions(false))
		if err != nil {
			t.Fatal(err)
		}
		if resolve {
			if cfg, err = cfg.Resolve(hocon.DefaultResolveOptions().WithUseSystemEnvironment(false).WithAllowUnresolved(true)); err != nil {
				t.Fatal(err)
			}
		}
		for path, w := range map[string]want{
			"n":     {null, typeErr, typeErr},
			"n.x":   {missing, missing, missing},
			"n.x.y": {missing, missing, missing},
			"no":    {missing, missing, missing},
			"s":     {value, typeErr, typeErr},
			"s.x":   {typeErr, typeErr, typeErr},
			"l":     {typeErr, value, typeErr},
			"l.x":   {typeErr, typeErr, typeErr},
			"o":     {typeErr, typeErr, notResolved},
			"o.x":   {value, typeErr, typeErr},
			"o.x.y": {typeErr, typeErr, typeErr},
			"o.u":   {notResolved, notResolved, notResolved},
			"o.no":  {missing, missing, missing},
			"u":     {notResolved, notResolved, notResolved},
			"u.x":   {notResolved, notResolved, notResolved},
			"c":     {notResolved, notResolved, notResolved},
			"lu":    {typeErr, notResolved, typeErr},
			"k":     {typeErr, notResolved, notResolved},
			"k.x":   {value, typeErr, typeErr},
			"k.x.y": {typeErr, typeErr, typeErr},
			"k.l":   {typeErr, value, typeErr},
			"k.y":   {notResolved, notResolved, notResolved},
			"k.y.z": {notResolved, notResolved, notResolved},
			"k.w":   {notResolved, notResolved, notResolved},
			"k.no":  {notResolved, notResolved, notResolved},
			"r":     {notResolved, notResolved, notResolved},
			"r.x":   {notResolved, notResolved, notResolved},
		} {
			_, serr := cfg.GetStringE(path)
			_, aerr := cfg.GetIntSliceE(path)
			_, oerr := cfg.GetConfigE(path)
			if got := (want{outcome(serr), outcome(aerr), outcome(oerr)}); got != w {
				t.Errorf("%s: %s: got %v, want %v (%v)", name, path, got, w, serr)
			}
			// The option and the panicking getters, and the typed decode, agree
			// with the E form.
			if got := cfg.GetStringOption(path).IsSome(); got != (w.str == value) {
				t.Errorf("%s: GetStringOption(%s).IsSome() = %v, want %v", name, path, got, w.str)
			}
			if got := recovered(func() { cfg.GetString(path) }); (got == nil) != (serr == nil) || got != nil && got.Error() != serr.Error() {
				t.Errorf("%s: GetString(%s) panics with %v, want %v", name, path, got, serr)
			}
			var str string
			if err := cfg.UnmarshalPath(path, &str); w.str == typeErr && !wrongType(err) ||
				w.str == notResolved && !errors.Is(err, hocon.ErrNotResolved) || w.str == value && err != nil {
				t.Errorf("%s: UnmarshalPath(%s): got %v, want %s", name, path, err, w.str)
			}
		}
		for path, w := range map[string]bool{"n": true, "n.x": false, "u": true, "u.x": false, "o": true, "o.u": true,
			"k": true, "k.x": true, "k.y": false, "k.no": false, "s.x": false, "no": false} {
			if got := cfg.Has(path); got != w {
				t.Errorf("%s: Has(%s) = %v, want %v", name, path, got, w)
			}
		}
	}
}

// The list getters convert an index-keyed object before they ask whether its
// items are resolved, so a key they ignore does not matter; and the zero
// Config is empty.
func TestGetterContract_ListsAndZeroConfig(t *testing.T) {
	cfg, err := hocon.ParseStringWithOptions("a = { 0 = 1, other = ${m} }\nb = { 0 = ${m} }",
		hocon.DefaultParseOptions().WithResolveSubstitutions(false))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := cfg.GetIntSliceE("a"); err != nil || len(got) != 1 || got[0] != 1 {
		t.Errorf("GetIntSliceE(a) = %v, %v", got, err)
	}
	if !cfg.GetIntSliceOption("a").IsSome() {
		t.Error("GetIntSliceOption(a) is None, GetIntSliceE(a) has a value")
	}
	if _, err := cfg.GetIntSliceE("b"); !errors.Is(err, hocon.ErrNotResolved) || cfg.GetIntSliceOption("b").IsSome() {
		t.Errorf("b: got %v, want not resolved and None", err)
	}
	var zero hocon.Config
	if zero.Has("x") || !zero.IsResolved() {
		t.Error("the zero Config is empty and resolved")
	}
}

// ResolveWith keeps what a Config resolved from one text keeps: an object
// that replaced a null does not merge with a fallback's.
func TestResolveWithKeepsTheFallbackBarrier(t *testing.T) {
	deferred, err := hocon.ParseStringWithOptions("a = null\na = { x = 1 }\nb = ${v}",
		hocon.DefaultParseOptions().WithResolveSubstitutions(false))
	if err != nil {
		t.Fatal(err)
	}
	source, err := hocon.ParseString("v = 2")
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := deferred.ResolveWith(source, hocon.DefaultResolveOptions())
	if err != nil {
		t.Fatal(err)
	}
	fallback, err := hocon.ParseString("a.y = 3")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := resolved.WithFallback(fallback).RenderJSONForTest(); got != `{"a":{"x":1},"b":2}` {
		t.Errorf("got %s", got)
	}

	// The receiver's null is below an object whose own merge is still open.
	if deferred, err = hocon.ParseStringWithOptions("a.b = null\na = ${?u}\na.b.x = 1",
		hocon.DefaultParseOptions().WithResolveSubstitutions(false)); err != nil {
		t.Fatal(err)
	}
	if resolved, err = deferred.ResolveWith(source, hocon.DefaultResolveOptions()); err != nil {
		t.Fatal(err)
	}
	nested, err := hocon.ParseString("a.b.y = 2")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := resolved.WithFallback(nested).RenderJSONForTest(); got != `{"a":{"b":{"x":1}}}` {
		t.Errorf("a null below an open merge: got %s", got)
	}

	// A null of the source is not the receiver's.
	if deferred, err = hocon.ParseStringWithOptions("a = { x = 1 }\nb = ${v}",
		hocon.DefaultParseOptions().WithResolveSubstitutions(false)); err != nil {
		t.Fatal(err)
	}
	if source, err = hocon.ParseString("a = null\nv = 2"); err != nil {
		t.Fatal(err)
	}
	if resolved, err = deferred.ResolveWith(source, hocon.DefaultResolveOptions()); err != nil {
		t.Fatal(err)
	}
	if got, _ := resolved.WithFallback(fallback).RenderJSONForTest(); got != `{"a":{"x":1,"y":3},"b":2}` {
		t.Errorf("a source with a = null: got %s", got)
	}
}

// A parse error the resolver finds names the document as the parser's do.
func TestParseErrorFromTheResolverNamesTheDocument(t *testing.T) {
	const src = "a = [{ b += 1 }]"
	var pe *hocon.ParseError
	_, err := hocon.ParseStringWithOptions(src, hocon.DefaultParseOptions().WithOriginDescription("input"))
	if !errors.As(err, &pe) || pe.OriginDescription != "input" || pe.FilePath != "" {
		t.Errorf("got %+v", err)
	}
	dir := writeFiles(t, map[string]string{"main.conf": src})
	_, err = hocon.ParseFile(dir + "/main.conf")
	if !errors.As(err, &pe) || pe.FilePath != dir+"/main.conf" {
		t.Errorf("got %+v", err)
	}
}

// recovered is the error f panics with, or nil.
func recovered(f func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = r.(*hocon.ConfigError)
		}
	}()
	f()
	return nil
}

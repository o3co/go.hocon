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
	"strings"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// The zero Config is an empty one on either side of a merge or a resolve.
func TestZeroConfigComposes(t *testing.T) {
	resolved, err := hocon.ParseString("a = 1")
	if err != nil {
		t.Fatal(err)
	}
	deferred, err := hocon.ParseStringWithOptions("a = 1, b = ${?a}", hocon.DefaultParseOptions().WithResolveSubstitutions(false))
	if err != nil {
		t.Fatal(err)
	}
	opts := hocon.DefaultResolveOptions()
	var zero hocon.Config
	for name, f := range map[string]func() (*hocon.Config, error){
		"zero.WithFallback(resolved)": func() (*hocon.Config, error) { return zero.WithFallback(resolved), nil },
		"zero.WithFallback(deferred)": func() (*hocon.Config, error) { return zero.WithFallback(deferred).Resolve(opts) },
		"resolved.WithFallback(zero)": func() (*hocon.Config, error) { return resolved.WithFallback(&zero), nil },
		"deferred.WithFallback(zero)": func() (*hocon.Config, error) { return deferred.WithFallback(&zero).Resolve(opts) },
		"deferred.ResolveWith(zero)":  func() (*hocon.Config, error) { return deferred.ResolveWith(&zero, opts) },
	} {
		c, err := f()
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := c.GetInt("a"); got != 1 {
			t.Errorf("%s: a = %d, want 1", name, got)
		}
	}
	if got := zero.WithFallback(&zero); got.Has("a") || !got.IsResolved() {
		t.Error("zero.WithFallback(zero) is not an empty, resolved Config")
	}
}

// A merge of two resolved Configs shares the values a substitution shares,
// so it costs the values, not the 2^n places they appear in.
func TestResolvedMergeKeepsSharedValues(t *testing.T) {
	const n = 16
	for _, level := range []string{"[${a%d}, ${a%d}]", "{ l = ${a%d}, r = ${a%d} }"} {
		var b strings.Builder
		b.WriteString("a0 = { x = 1 }\n")
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, "a%d = "+level+"\n", i, i-1, i-1)
		}
		c, err := hocon.ParseString(b.String())
		if err != nil {
			t.Fatal(err)
		}
		for name, fallback := range map[string]*hocon.Config{"empty": hocon.Empty("e"), "itself": c} {
			// In theory a few allocations per level; one per place is over 65,536.
			if got := testing.AllocsPerRun(1, func() { c.WithFallback(fallback) }); got > 1000 {
				t.Errorf("%s over %s: %.0f allocations", level, name, got)
			}
		}
	}
}

// An error found while a nested package include is built keeps its kind,
// position and file, whatever includes are around it.
func TestNestedPackageIncludeKeepsTheError(t *testing.T) {
	hocon.ResetPackageRegistry()
	defer hocon.ResetPackageRegistry()
	for file, content := range map[string]string{
		"outer.conf": `include package("nested", "mid.conf")`,
		"mid.conf":   `include package("nested", "inner.conf")`,
		"inner.conf": "\na = [{ b += 1 }]",
	} {
		if err := hocon.RegisterPackage("nested", file, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"inner.conf", "mid.conf", "outer.conf"} {
		_, err := hocon.ParseString(`include package("nested", "` + file + `")`)
		var pe *hocon.ParseError
		if !errors.As(err, &pe) {
			t.Errorf("%s: got %T (%v), want a ParseError", file, err, err)
			continue
		}
		if pe.FilePath != "package:nested:inner.conf" || pe.Line != 2 {
			t.Errorf("%s: at %s line %d, want package:nested:inner.conf line 2", file, pe.FilePath, pe.Line)
		}
	}
}

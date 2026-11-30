// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

// go.hocon's errors in the vocabulary of xx.hocon's fixtures, for the fixture
// runners: internal/errcategory, the one mapping that the runners and the
// differential adapter cmd/hocon-json share (xx.hocon docs/resolution-model.md
// §0). The runners compare the category exactly.

import (
	"os"
	"path/filepath"
	"testing"

	hocon "github.com/o3co/go.hocon"
	"github.com/o3co/go.hocon/internal/errcategory"
)

// fixtureCategory is an error category of the fixtures.
type fixtureCategory errcategory.Category

const (
	catNone            = fixtureCategory(errcategory.None)
	catParse           = fixtureCategory(errcategory.Parse)
	catResolve         = fixtureCategory(errcategory.Resolve)
	catCycle           = fixtureCategory(errcategory.Cycle)
	catNotResolved     = fixtureCategory(errcategory.NotResolved)
	catType            = fixtureCategory(errcategory.Type)
	catResolutionLimit = fixtureCategory(errcategory.ResolutionLimit)
)

// scenarioName is the category's name in a sidecar's Category line and a
// deferred-resolution scenario's errorCategory, "" for catNone.
func (c fixtureCategory) scenarioName() string { return errcategory.Category(c).Name() }

// corporaName is the category's name in a model-corpora record, "" for
// catNone.
func (c fixtureCategory) corporaName() string {
	if c == catParse {
		return "parse"
	}
	return c.scenarioName()
}

// scenarioCategories are the errorCategory values a scenario may name.
var scenarioCategories = map[string]bool{
	"ParseError": true, "ResolveError": true, "CycleError": true, "NotResolved": true, "TypeError": true, "ResolutionLimit": true,
}

// categoryOf is the category of an error a parse, a resolve or a step of a
// scenario returns.
func categoryOf(err error) fixtureCategory { return fixtureCategory(errcategory.Of(err)) }

// includingBad writes a document that includes a file with a syntax error and
// returns its path: the include's own parser error reaches the caller.
func includingBad(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.conf"), []byte("a = {"), 0o600); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(dir, "main.conf")
	if err := os.WriteFile(main, []byte(`include "bad.conf"`), 0o600); err != nil {
		t.Fatal(err)
	}
	return main
}

// The mapping, on the errors go.hocon returns (built ones only for the
// resolution bounds, which need a large input to reach): each category, and
// errors that match none.
func TestFixtureCategory(t *testing.T) {
	noEnv := hocon.DefaultResolveOptions().WithUseSystemEnvironment(false)
	resolveErr := func(src string) error {
		t.Helper()
		cfg, err := hocon.ParseStringWithOptions(src, hocon.DefaultParseOptions().WithResolveSubstitutions(false))
		if err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		_, err = cfg.Resolve(noEnv)
		return err
	}
	parseErr := func(src string) error {
		t.Helper()
		_, err := hocon.ParseString(src)
		return err
	}
	fileErr := func(path string) error {
		t.Helper()
		_, err := hocon.ParseFile(path)
		return err
	}
	getErr := func(src, path string) error {
		t.Helper()
		cfg, err := hocon.ParseStringWithOptions(src, hocon.DefaultParseOptions().WithResolveSubstitutions(false))
		if err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		_, err = cfg.GetConfigE(path)
		return err
	}
	for _, tc := range []struct {
		name string
		err  error
		want fixtureCategory
	}{
		{"no error", nil, catNone},
		{"syntax", parseErr("a = {"), catParse},
		{"undefined", resolveErr("a = ${missing}"), catResolve},
		{"self-reference, no prior", resolveErr("a = ${a}"), catResolve},
		{"cycle", resolveErr("a = ${b}\nb = ${a}"), catCycle},
		{"concatenation of kinds", resolveErr("a = [1]\nb = ${a} x"), catType},
		{"array at file root", parseErr("[1, 2]"), catType},
		{"getter, another type", getErr("a = 1", "a"), catType},
		{"getter, missing key", getErr("a = 1", "b"), catNone},
		{"getter, unresolved", getErr("a = ${m}", "a"), catNotResolved},
		{"bound: cycle", &hocon.ResolveError{Message: "substitution cycle too complex to resolve"}, catResolutionLimit},
		{"bound: value", &hocon.ResolveError{Message: "resolved value too large: x"}, catResolutionLimit},
		{"nesting depth (not a §10.3 limit)", &hocon.ResolveError{Message: "nesting too deep: x"}, catNone},
		{"a variant of a pinned message", &hocon.ResolveError{Message: "circular reference detected, or a cycle"}, catNone},
		// load-time failures: the parse-error category (resolution-model §0)
		{"missing required include", parseErr(`include required("nope-xx153.conf")`), catParse},
		{"circular include", &hocon.ResolveError{Message: "circular include: /a.conf"}, catParse},
		{"unreadable include", &hocon.ResolveError{Message: "cannot read include file: x"}, catParse},
		{"included array root", &hocon.ResolveError{Message: "included file has array at file root — x"}, catType},
		{"missing top-level file", fileErr("/nonexistent/xx153.conf"), catParse},
		{"syntax error in an included file", fileErr(includingBad(t)), catParse},
		{"package not in the registry", parseErr(`include package("xx153.example/none", "a.conf")`), catParse},
	} {
		if got := categoryOf(tc.err); got != tc.want {
			t.Errorf("%s: categoryOf(%v) = %q, want %q", tc.name, tc.err, got.scenarioName(), tc.want.scenarioName())
		}
	}
	if catParse.scenarioName() != "ParseError" || catParse.corporaName() != "parse" || catCycle.corporaName() != "CycleError" {
		t.Error("category names")
	}
	for c := catParse; c <= catResolutionLimit; c++ {
		if !scenarioCategories[c.scenarioName()] {
			t.Errorf("%s is not a scenario category", c.scenarioName())
		}
	}
}

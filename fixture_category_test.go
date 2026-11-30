// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

// go.hocon's errors in the vocabulary of xx.hocon's fixtures: the error
// categories of the deferred-resolution scenarios (errorCategory), of the
// model corpora (category) and of the resolution-model limit cases, which are
// one list (xx.hocon docs/resolution-model.md §0). Every fixture runner maps a
// go.hocon error here, at the boundary, and compares the category exactly.
//
// go.hocon raises an undefined substitution, a cycle, a concatenation of
// mismatched kinds (Lightbend's WrongType) and its own resolution bounds all
// as a ResolveError, told apart by the message; an error that matches none of
// them is catNone, which equals no expected category.

import (
	"errors"
	"strings"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// fixtureCategory is an error category of the fixtures.
type fixtureCategory int

const (
	catNone            fixtureCategory = iota // matches no category
	catParse                                  // a syntax error (Lightbend ConfigException.Parse)
	catResolve                                // an undefined required substitution (UnresolvedSubstitution)
	catCycle                                  // a substitution cycle
	catNotResolved                            // a value read or used while unresolved (NotResolved)
	catType                                   // a value of the wrong type (WrongType)
	catResolutionLimit                        // a resolution limit (resolution-model §10.3)
)

// scenarioName is the category's name in a deferred-resolution scenario's
// errorCategory, "" for catNone.
func (c fixtureCategory) scenarioName() string {
	return [...]string{"", "ParseError", "ResolveError", "CycleError", "NotResolved", "TypeError", "ResolutionLimit"}[c]
}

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

// resolutionLimitText is what §10.3's ResolutionLimit error message must
// contain (resolution-model §10.3 "The error").
const resolutionLimitText = "resolution limit exceeded after a cycle break"

// arrayAtRoot is in the message of an array-root document (S3.5), Lightbend's
// WrongType at the file root; the message has a position before it and the
// spec reference after it.
const arrayAtRoot = "document has type array rather than object at file root"

// categoryOf is the category of an error a parse, a resolve or a step of a
// scenario returns.
func categoryOf(err error) fixtureCategory {
	var pe *hocon.ParseError
	var re *hocon.ResolveError
	var ce *hocon.ConfigError
	switch {
	case err == nil:
		return catNone
	case errors.Is(err, hocon.ErrNotResolved):
		return catNotResolved
	case errors.As(err, &pe):
		return catParse
	case errors.As(err, &re):
		m := re.Message
		switch {
		case m == "unresolved substitution", m == "unresolved self-referential substitution":
			// a self-reference with no prior value is undefined, not a cycle
			return catResolve
		case m == "circular reference detected":
			return catCycle
		case strings.HasPrefix(m, "cannot concatenate "):
			return catType
		case strings.Contains(m, resolutionLimitText):
			// §10.3: the message must contain this text (go-C).
			return catResolutionLimit
		case m == "substitution cycle too complex to resolve", strings.HasPrefix(m, "resolved value too large: "):
			// go.hocon's own bounds on a resolve: its resolution-limit class,
			// though they do not fire where the model's §10.3 limits do.
			return catResolutionLimit
		}
	case errors.As(err, &ce):
		switch {
		case strings.Contains(ce.Message, arrayAtRoot):
			return catType
		case strings.HasPrefix(ce.Message, "expected "):
			// A getter (an extract step's GetConfig): the value is there, of
			// another type. A missing key (Lightbend's Missing) is none.
			return catType
		}
	}
	return catNone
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
		{"§10.3", &hocon.ResolveError{Message: "x: " + resolutionLimitText + ": more than 100000 lookups"}, catResolutionLimit},
		{"nesting depth (not a §10.3 limit)", &hocon.ResolveError{Message: "nesting too deep: x"}, catNone},
		{"a variant of a pinned message", &hocon.ResolveError{Message: "circular reference detected, or a cycle"}, catNone},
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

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

// arrayAtRoot ends the message of an array-root document (S3.5), Lightbend's
// WrongType at the file root.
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
		if strings.HasPrefix(pe.Message, "cannot concatenate ") {
			return catType
		}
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
		case m == "substitution cycle too complex to resolve", strings.HasPrefix(m, "resolved value too large: "):
			// go.hocon's own bounds on a resolve: its resolution-limit class,
			// though they do not fire where the model's §10.3 limits do.
			return catResolutionLimit
		}
	case errors.As(err, &ce):
		switch {
		case strings.HasSuffix(ce.Message, arrayAtRoot):
			return catType
		case strings.HasPrefix(ce.Message, "expected "):
			// A getter (an extract step's GetConfig): the value is there, of
			// another type. A missing key (Lightbend's Missing) is none.
			return catType
		}
	}
	return catNone
}

// The mapping, on go.hocon's error values: each category, and errors that
// match none (a missing key, an unknown resolve message).
func TestFixtureCategory(t *testing.T) {
	notResolved, err := hocon.ParseStringWithOptions("a = ${m}", hocon.DefaultParseOptions().WithResolveSubstitutions(false))
	if err != nil {
		t.Fatal(err)
	}
	_, notResolvedErr := notResolved.GetStringE("a")
	for _, tc := range []struct {
		err  error
		want fixtureCategory
	}{
		{nil, catNone},
		{&hocon.ParseError{Message: "unexpected token"}, catParse},
		{&hocon.ParseError{Message: "cannot concatenate a list and an object"}, catType},
		{&hocon.ResolveError{Message: "unresolved substitution"}, catResolve},
		{&hocon.ResolveError{Message: "unresolved self-referential substitution"}, catResolve},
		{&hocon.ResolveError{Message: "circular reference detected"}, catCycle},
		{&hocon.ResolveError{Message: "cannot concatenate a list and a string"}, catType},
		{&hocon.ResolveError{Message: "substitution cycle too complex to resolve"}, catResolutionLimit},
		{&hocon.ResolveError{Message: "resolved value too large: x"}, catResolutionLimit},
		{&hocon.ResolveError{Message: "nesting too deep: x"}, catNone},
		{&hocon.ResolveError{Message: "circular reference detected, or a cycle"}, catNone},
		{&hocon.ConfigError{Message: "x.conf: " + arrayAtRoot}, catType},
		{&hocon.ConfigError{Message: "expected object, got *resolver.ScalarVal"}, catType},
		{&hocon.ConfigError{Message: "key not found"}, catNone},
		{notResolvedErr, catNotResolved},
	} {
		if got := categoryOf(tc.err); got != tc.want {
			t.Errorf("categoryOf(%v) = %q, want %q", tc.err, got.scenarioName(), tc.want.scenarioName())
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

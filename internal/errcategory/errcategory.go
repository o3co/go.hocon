// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// Package errcategory maps go.hocon's errors onto the error categories of
// xx.hocon's fixtures (docs/resolution-model.md §0): the Category line of an
// .error sidecar, the category of a legacy -expected-error.json, a
// deferred-resolution scenario's errorCategory and a model-corpora record's
// category. It is the one place go.hocon's errors are mapped onto them: the
// fixture runners (fixture_category_test.go) and the differential adapter
// cmd/hocon-json use it, and compare the category exactly.
//
// go.hocon raises an undefined substitution, a cycle, a concatenation of
// mismatched kinds (Lightbend's WrongType), its own resolution bounds and some
// load-time failures all as a ResolveError, told apart by the message; an error
// that matches none of them is None, which equals no expected category.
package errcategory

import (
	"errors"
	"strings"

	hocon "github.com/o3co/go.hocon"
	"github.com/o3co/go.hocon/internal/parser"
)

// Category is an error category of the fixtures.
type Category int

const (
	None            Category = iota // matches no category
	Parse                           // a syntax or load-time error (Lightbend Parse, BadPath, IO)
	Resolve                         // an undefined required substitution (UnresolvedSubstitution)
	Cycle                           // a substitution cycle
	NotResolved                     // a value read or used while unresolved (NotResolved)
	Type                            // a value of the wrong type (WrongType)
	ResolutionLimit                 // a resolution limit (resolution-model §10.3)
)

// Name is the category's name in a sidecar's Category line and a scenario's
// errorCategory, "" for None.
func (c Category) Name() string {
	return [...]string{"", "ParseError", "ResolveError", "CycleError", "NotResolved", "TypeError", "ResolutionLimit"}[c]
}

// ByName is the category a sidecar or scenario names, and whether it is one.
func ByName(name string) (Category, bool) {
	for c := Parse; c <= ResolutionLimit; c++ {
		if c.Name() == name {
			return c, true
		}
	}
	return None, false
}

// arrayAtRoot is in the message of an array-root document (S3.5), Lightbend's
// WrongType at the file root; the message has a position before it and the
// spec reference after it.
const arrayAtRoot = "document has type array rather than object at file root"

// loadTime are the starts of the ResolveErrors raised while loading an include:
// §0's parse-error category covers load-time failures, a missing required
// include among them.
var loadTime = []string{
	"circular include: ", "cannot read include file: ", "cannot parse include file: ", "cannot stat include file: ",
	"cannot determine working directory: ",
	"package(", // a package include that cannot be looked up (not in the registry, no lookup configured)
}

// Of is the category of an error a parse, a resolve, a getter or a step of a
// scenario returns.
func Of(err error) Category {
	var pe *hocon.ParseError
	var ppe *parser.Error
	var re *hocon.ResolveError
	var ce *hocon.ConfigError
	switch {
	case err == nil:
		return None
	case errors.Is(err, hocon.ErrNotResolved):
		return NotResolved
	case errors.As(err, &pe):
		// the top-level file that cannot be read is a ParseError too (Lightbend's IO)
		return Parse
	case errors.As(err, &ppe):
		// a syntax error in an included file: the parser's own error, returned
		// as is or as the Cause of a package include's ResolveError
		return Parse
	case errors.As(err, &re):
		m := re.Message
		switch {
		case m == "unresolved substitution", m == "unresolved self-referential substitution",
			strings.HasPrefix(m, "required env-var list "):
			// a self-reference with no prior value is undefined, not a cycle;
			// a required ${X[]} with no X_0 element is undefined (S13c.3)
			return Resolve
		case m == "circular reference detected":
			return Cycle
		case strings.HasPrefix(m, "cannot concatenate "),
			strings.HasPrefix(m, "included file has array at file root"):
			return Type
		case m == "substitution cycle too complex to resolve", strings.HasPrefix(m, "resolved value too large: "):
			// go.hocon's own bounds on a resolve: its resolution-limit class,
			// though they do not fire where the model's §10.3 limits do.
			return ResolutionLimit
		}
		for _, p := range loadTime {
			if strings.HasPrefix(m, p) {
				return Parse
			}
		}
	case errors.As(err, &ce):
		switch {
		case strings.Contains(ce.Message, arrayAtRoot):
			return Type
		case strings.HasPrefix(ce.Message, "expected "):
			// A getter (an extract step's GetConfig): the value is there, of
			// another type. A missing key (Lightbend's Missing) is none.
			return Type
		}
	}
	return None
}

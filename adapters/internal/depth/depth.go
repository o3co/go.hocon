// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// Package depth holds the ceilings on how deep an adapter's input may nest:
// MaxPathSegments for one *name*, MaxNesting for a document.
//
// One environment variable name, or one dotted Properties key, produces one
// arbitrarily deep chain of objects. So unlike a nested document — which needs
// a deep document to get deep — the input needed here is a single long string,
// no structure required, and that is reachable for anything bulk-mounting a
// container environment.
//
// Go is the implementation least troubled by the consequence: goroutine stacks
// grow on demand, so a deep chain costs memory and time rather than crashing,
// where py.hocon raised RecursionError at 497 segments and rs.hocon aborted the
// process. The limit is here anyway, at the same number the three siblings use,
// because the alternative is that the same environment mounts in one
// implementation and errors in another — which is the divergence this project
// exists to keep out, whether or not it also crashes.
//
// A document has to be deep to nest deep, so its ceiling is much higher. It is
// needed all the same: enough nesting exhausts Go's 1 GB goroutine stack, which
// ends the process and which no recover can catch (go.hocon#233, #234).
package depth

import "fmt"

// MaxPathSegments is the most segments one name may map to (spec F1.2 for env,
// S23.x for Properties). Shared with ts.hocon, py.hocon and rs.hocon.
const MaxPathSegments = 64

// TooDeep reports whether a mapped path is over MaxPathSegments.
func TooDeep(segments int) bool { return segments > MaxPathSegments }

// MaxNesting is the deepest an object or array may sit in a document, counted
// from the root object (depth 0). It is the core's own limit, which FromMap
// applies too: a decoder that stops here refuses nothing FromMap would take.
// It is written out because the core keeps its constant internal.
const MaxNesting = 5000

// CheckNesting returns an error when an object or array at the given depth is
// over MaxNesting.
func CheckNesting(depth int) error {
	if depth > MaxNesting {
		return fmt.Errorf("nesting too deep: more than %d levels of objects and arrays (go.hocon#234)", MaxNesting)
	}
	return nil
}

// CheckTree returns an error when an object or array in v, a decoded document,
// is over MaxNesting. It copies nothing, so it is safe to run first on a tree
// that contains itself.
func CheckTree(v any) error { return checkTree(v, 0) }

func checkTree(v any, depth int) error {
	switch x := v.(type) {
	case map[string]any:
		if err := CheckNesting(depth); err != nil {
			return err
		}
		for _, e := range x {
			if err := checkTree(e, depth+1); err != nil {
				return err
			}
		}
	case map[any]any:
		if err := CheckNesting(depth); err != nil {
			return err
		}
		for _, e := range x {
			if err := checkTree(e, depth+1); err != nil {
				return err
			}
		}
	case []any:
		if err := CheckNesting(depth); err != nil {
			return err
		}
		for _, e := range x {
			if err := checkTree(e, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

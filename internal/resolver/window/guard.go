// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

// The depth guard (go.hocon#233), in one place until go-C replaces the
// resolver's bounds with §10.3's limits after a cycle break.
//
// It is not a §10.3 limit: it protects Go's 1 GB goroutine stack, which the
// runtime reports as an uncatchable `fatal error: stack overflow` when
// exhausted, from nesting the resolver would follow (resolution-model §10.3
// "Host depth is outside this rule").
//
//   - MaxDepth is the documented limit on the config: what a document nests
//     (the parser's own bound) and what a resolve returns (CheckDepth).
//   - stackBound only protects the stack, for the nesting of the resolver's
//     own walks (guard). It is twenty times MaxDepth, theoretically far below
//     what exhausts the stack (about 860,000 levels of the parser's recursion;
//     the resolver's frames are of the same order), so neither bound can be
//     mistaken for the other.

import (
	"fmt"

	"github.com/o3co/go.hocon/internal/parser"
)

// MaxDepth is the deepest a resolved value may nest (go.hocon#233).
const MaxDepth = parser.MaxNestingDepth

const stackBound = 20 * MaxDepth

// guard counts how deep the resolver's walks nest.
type guard struct{ depth int }

func (g *guard) enter(path Path) error {
	g.depth++
	if g.depth > stackBound {
		g.depth--
		return &Error{Kind: KindDepth, Path: pathText(path),
			Message: fmt.Sprintf("nesting too deep: overridden values or values being resolved would be nested more than %d levels (go.hocon#233)", stackBound)}
	}
	return nil
}

func (g *guard) leave() { g.depth-- }

// CheckDepth fails when a resolved value nests objects and lists deeper than
// MaxDepth. The walk is iterative and stops as soon as it is too deep, so
// neither a deep value nor its own check can exhaust the stack.
func CheckDepth(root Object) error {
	type item struct {
		v     Val
		depth int
		path  Path
	}
	todo := []item{{root, 1, nil}}
	for len(todo) > 0 {
		it := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if it.depth > MaxDepth {
			return &Error{Kind: KindDepth, Path: pathText(it.path),
				Message: fmt.Sprintf("nesting too deep: the resolved value would be nested more than %d levels of objects and arrays (go.hocon#233)", MaxDepth)}
		}
		switch x := it.v.(type) {
		case Object:
			for _, k := range x.FieldKeys() {
				for _, e := range x.GetField(k).Stack.E() {
					todo = append(todo, item{e, it.depth + 1, joinPath(it.path, k)})
				}
			}
		case *Lst:
			for _, e := range x.Items {
				todo = append(todo, item{e, it.depth + 1, it.path})
			}
		case *Unresolved:
			for _, e := range x.Stack {
				todo = append(todo, item{e, it.depth, it.path})
			}
			for _, e := range x.Pieces {
				todo = append(todo, item{e, it.depth, it.path})
			}
		}
	}
	return nil
}

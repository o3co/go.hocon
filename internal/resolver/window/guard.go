// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

// The depth guard (go.hocon#233), in one place.
//
// It is not a §10.3 limit: it protects Go's 1 GB goroutine stack, which the
// runtime reports as an uncatchable `fatal error: stack overflow` when
// exhausted, from nesting the resolver would follow (resolution-model §10.3
// "Host depth is outside this rule").
//
//   - MaxDepth is the documented limit on the config: what a document nests,
//     counted from the root through every include site (the parser's bound
//     and the builder's, tooDeep), and what a resolve returns (the check on
//     the result, in internal/resolver).
//   - stackBound only protects the stack. It is twenty times MaxDepth,
//     theoretically far below what exhausts the stack (about 860,000 levels
//     of the parser's recursion; the resolver's frames are of the same
//     order), so neither bound can be mistaken for the other.
//
// Every recursion of the resolver is bounded by stackBound, by theory:
//
//   - Its own walks (valueOf, resolveObj, a list's items): the guard counts how deep they
//     nest. A substitution hop, a concatenation's look-back (`a += 1` written
//     n times) and a reverse chain each nest one valueOf, so the guard counts
//     them too.
//   - A value spliced in by a substitution, computed now or reused from the
//     memo: its height (objects and lists below it) plus the guard's depth at
//     the use is held to stackBound (splice). A walk that enters the value
//     there (a predicate, the conversion of the result) recurses at most that
//     deep.
//   - A lazy object (Overlay, Patch, Substituted) reads its fields through
//     the objects under it, so an accessor recurses as deep as that chain
//     (lazyDepth, kept on each lazy object as it is made). The chain plus the
//     guard's depth is held to stackBound wherever a value is returned
//     (valueOf, splice), so a chain the memo extends one link per lookup is
//     seen as it grows.
//   - The builder recurses as deep as the parser did; Relativize and
//     MergeIncluded as deep as an included tree, which is within MaxDepth.

import (
	"fmt"

	"github.com/o3co/go.hocon/internal/parser"
)

// MaxDepth is the deepest a value of the config may nest (go.hocon#233).
const MaxDepth = parser.MaxNestingDepth

const stackBound = 20 * MaxDepth

// tooDeep is the error for a value of the config nested deeper than
// MaxDepth, at line:col of the container that passes it.
func tooDeep(line, col int) *Error {
	return &Error{Kind: KindDepth, Line: line, Col: col, Message: fmt.Sprintf(
		"nesting too deep: the resolved value would be nested more than %d levels of objects and arrays (go.hocon#233)", MaxDepth)}
}

// guard counts how deep the resolver's walks nest, and holds what they
// splice to stackBound.
type guard struct {
	depth int
	// at are the slots being resolved, innermost last: an error names the
	// innermost.
	at []Path
	// heights memoizes the height of the values spliced so far (values do
	// not change once resolved).
	heights map[uint64]int
}

func (g *guard) tooDeep() *Error {
	var at Path
	if len(g.at) > 0 {
		at = g.at[len(g.at)-1]
	}
	return &Error{Kind: KindDepth, Path: pathText(at),
		Message: fmt.Sprintf("nesting too deep: overridden values or values being resolved would be nested more than %d levels (go.hocon#233)", stackBound)}
}

// enter is one level of the resolver's walks; path is the slot it resolves,
// or nil.
func (g *guard) enter(path Path) error {
	if g.depth+1 > stackBound {
		return g.tooDeep()
	}
	g.depth++
	if path != nil {
		g.at = append(g.at, path)
	}
	return nil
}

func (g *guard) leave(path Path) {
	g.depth--
	if path != nil {
		g.at = g.at[:len(g.at)-1]
	}
}

// returned holds a value the walk returns to stackBound through its lazy
// chain.
func (g *guard) returned(v Val) error {
	if o, ok := v.(Object); ok && g.depth+o.lazyDepth() > stackBound {
		return g.tooDeep()
	}
	return nil
}

// splice holds a value a substitution puts at the walk's depth to
// stackBound: its lazy chain, then its height.
func (g *guard) splice(v Val) error {
	if err := g.returned(v); err != nil {
		return err
	}
	if g.depth+g.height(v) > stackBound {
		return g.tooDeep()
	}
	return nil
}

// height is how many objects and lists nest in v (a scalar, a substitution:
// 0; a concatenation or a kept value: its tallest part, joined at its own
// level). The walk is iterative and memoized, so it is linear in the values
// it has not seen.
func (g *guard) height(v Val) int {
	if g.heights == nil {
		g.heights = map[uint64]int{}
	}
	type frame struct {
		v       Val
		kids    []Val
		next    int
		level   int
		tallest int
	}
	known := func(x Val) (int, bool) {
		switch x.(type) {
		case Object, *Lst, *Concat, *Unresolved:
			n, ok := g.heights[x.ID()]
			return n, ok
		}
		return 0, true
	}
	if n, ok := known(v); ok {
		return n
	}
	open := func(x Val) frame {
		kids, level := heightKids(x)
		return frame{v: x, kids: kids, level: level}
	}
	stack := []frame{open(v)}
	for {
		top := &stack[len(stack)-1]
		if top.next < len(top.kids) {
			kid := top.kids[top.next]
			top.next++
			if n, ok := known(kid); ok {
				top.tallest = max(top.tallest, n)
				continue
			}
			stack = append(stack, open(kid))
			continue
		}
		n := top.level + top.tallest
		g.heights[top.v.ID()] = n
		stack = stack[:len(stack)-1]
		if len(stack) == 0 {
			return n
		}
		parent := &stack[len(stack)-1]
		parent.tallest = max(parent.tallest, n)
	}
}

// heightKids are the values directly below x, and whether x is a level. A lazy
// merge or a patch is asked for its parts, not its fields, which would put
// them together (§10.4 counts that): it nests no deeper than they do.
func heightKids(x Val) ([]Val, int) {
	switch t := x.(type) {
	case *Substituted:
		// The rewrite keeps the base's shape, or puts a reference (height
		// 0) where a child was.
		return []Val{t.Inner}, 0
	case *Copied:
		return []Val{t.Inner}, 0
	case *Flagged:
		return []Val{t.Inner}, 0
	case *Overlay:
		var kids []Val
		for l := range t.layers {
			kids = append(kids, l)
		}
		return kids, 0
	case *Patch:
		// The base is a level itself. The field put in it is one level down
		// too, which a list around its entries stands for.
		kids := []Val{t.Base}
		if t.Field != nil {
			kids = append(kids, NewLst(t.Field.Stack.E(), false))
		}
		return kids, 0
	case Object:
		var kids []Val
		for _, k := range t.FieldKeys() {
			if s := t.GetField(k); s != nil {
				kids = append(kids, s.Stack.E()...)
			}
		}
		return kids, 1
	case *Lst:
		return t.Items, 1
	case *Concat:
		return t.Pieces, 0
	case *Unresolved:
		kids := append(append([]Val(nil), t.Stack...), t.Pieces...)
		if t.Value != nil {
			kids = append(kids, t.Value)
		}
		return kids, 0
	}
	return nil, 0
}

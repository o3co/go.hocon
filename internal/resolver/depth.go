// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package resolver

import (
	"fmt"

	"github.com/o3co/go.hocon/internal/parser"
)

// Nesting depth (go.hocon#233). The parser bounds each document to
// parser.MaxNestingDepth; resolution can nest values deeper than any one
// document — an include grafts a file below its site, a substitution splices
// a value below its use, a duplicate self-referential assignment folds the
// old value into the new one. Without a bound, about 860,000 levels exhausted
// Go's 1 GB goroutine stack in one of the recursive walks over values, which
// the runtime reports as an uncatchable `fatal error: stack overflow`.
//
// The bound is kept in three ways:
//
//   - Phase 1 counts the depth of the value it builds (resolver.depth),
//     starting an include's child resolver at the include site, and rejects a
//     value nested deeper than maxDepth. Self-reference priors and deep
//     merges, which compose values without walking them, are checked when
//     they are made (checkComposed), against maxDepth relative to the value.
//   - Phase 2 counts the containers it is resolving, against stackBound. A
//     substitution's target is resolved at the use site, so a fresh result is
//     within the count; a cached result arrives without being walked, so its
//     height is checked at the use site (spliceCached). These bound the
//     recursion, not the result: a value read through a path (a prior
//     navigated by a prefix self-reference) is resolved at the use site, so
//     the count can exceed the depth of what is finally placed.
//   - ResolveTree checks its input against stackBound (trees merged by
//     WithFallback did not pass phase 1 as one tree; a tree from BuildTree
//     is within it already) and its output against maxDepth exactly. Phase 2
//     records in resolver.deepest the deepest any container it produced may
//     sit — the count when it builds one, the use-site depth plus the height
//     of a cached result, one below the use site for an env list; merges
//     never go deeper than their operands — so the exact walk only runs for
//     a result that may be too deep.
const (
	maxDepth   = parser.MaxNestingDepth
	stackBound = 2 * maxDepth
)

// errNestingTooDeep is the ResolveError for a value nested deeper than the
// bound; path, line and col locate it when known.
func errNestingTooDeep(path string, line, col int) *ResolveError {
	return &ResolveError{
		Message: fmt.Sprintf("nesting too deep: the resolved value would be nested more than %d levels of objects and arrays (go.hocon#233)", maxDepth),
		Path:    path,
		Line:    line,
		Col:     col,
	}
}

// heights memoizes the height of containers: 0 for a scalar or an unresolved
// substitution, 1 + the tallest child for an object or an array, and the
// tallest part for a concatenation, which merges its parts at its own level.
// An object's saved priors count as children: the recursive walks over values
// visit them. Values are shared (a prior holds the value it replaced), so the
// memo keeps a walk linear in distinct containers.
//
// A memoized height is only right while the value does not change. Phase-2
// results never do (keepObjects). In phase 1 arrays and concatenations never
// change once built, but objects do — a key path assigns into an existing
// object — so phase 1 keeps the heights of arrays and concatenations across
// checks and recomputes objects on every check. An array kept this way holds
// the height its objects had when it was first checked: the value a prior
// captured at that point, which is what a prior means.
type heights struct {
	kept        map[Val]int
	keepObjects bool
}

func newHeights(keepObjects bool) *heights {
	return &heights{kept: map[Val]int{}, keepObjects: keepObjects}
}

// exceeds reports whether the height of v is greater than limit. The walk is
// iterative and stops as soon as it is deeper than limit, so neither a deep
// value nor its own check can exhaust the stack.
func (h *heights) exceeds(v Val, limit int) bool {
	n, ok := h.height(v, limit)
	return !ok || n > limit
}

// height returns the height of v. It returns ok=false, without a height,
// when the walk stops early because v is deeper than limit; a height it does
// return can still exceed limit (a memoized part can be taller).
func (h *heights) height(v Val, limit int) (n int, ok bool) {
	var objects map[Val]int // this walk's objects, when they are not kept
	known := func(x Val) (int, bool) {
		switch x.(type) {
		case *ObjectVal:
			if !h.keepObjects {
				n, ok := objects[x]
				return n, ok
			}
		case *ArrayVal, *concatPlaceholder:
		default:
			return 0, true // scalars and substitutions
		}
		n, ok := h.kept[x]
		return n, ok
	}
	record := func(x Val, n int) {
		if _, isObj := x.(*ObjectVal); isObj && !h.keepObjects {
			if objects == nil {
				objects = map[Val]int{}
			}
			objects[x] = n
			return
		}
		h.kept[x] = n
	}
	if n, ok := known(v); ok {
		return n, true
	}
	type frame struct {
		v       Val
		kids    []Val
		next    int
		level   int // 1 for an object or array, 0 for a concatenation
		depth   int // containers from v down to this frame, inclusive
		tallest int // height of the tallest child seen so far
	}
	kids, level := children(v)
	stack := []frame{{v: v, kids: kids, level: level, depth: level}}
	for len(stack) > 0 {
		top := len(stack) - 1
		f := &stack[top]
		if f.next < len(f.kids) {
			k := f.kids[f.next]
			f.next++
			if n, ok := known(k); ok {
				f.tallest = max(f.tallest, n)
				continue
			}
			kk, kl := children(k)
			d := f.depth + kl
			if d > limit {
				return 0, false
			}
			stack = append(stack, frame{v: k, kids: kk, level: kl, depth: d})
			continue
		}
		n := f.tallest + f.level
		record(f.v, n)
		stack = stack[:top]
		if top > 0 {
			stack[top-1].tallest = max(stack[top-1].tallest, n)
		}
	}
	n, _ = known(v)
	if _, isObj := v.(*ObjectVal); isObj && !h.keepObjects {
		n = objects[v]
	}
	return n, true
}

// children returns the values one level below v and the level v adds.
func children(v Val) ([]Val, int) {
	switch vv := v.(type) {
	case *ObjectVal:
		kids := make([]Val, 0, len(vv.keys)+len(vv.priorValues))
		for _, k := range vv.keys {
			kids = append(kids, vv.values[k])
		}
		for _, p := range vv.priorValues {
			kids = append(kids, p)
		}
		return kids, 1
	case *ArrayVal:
		return vv.Elements, 1
	case *concatPlaceholder:
		return vv.vals, 0
	}
	return nil, 0
}

// descend enters a container node in phase 1, or fails when it would sit
// deeper than maxDepth. Every descend that succeeds is paired with ascend.
func (r *resolver) descend(n positioned, pathPrefix []string) error {
	if r.depth+1 > maxDepth {
		line, col := n.Pos()
		return errNestingTooDeep(segmentsToKey(pathPrefix), line, col)
	}
	r.depth++
	return nil
}

func (r *resolver) ascend() { r.depth-- }

// positioned is a parser node or field, which knows its source position.
type positioned interface{ Pos() (line, col int) }

// checkComposed fails, located at at, when a value phase 1 composed without
// walking it (a folded prior, a rehydrated value, a deep merge) is taller
// than maxDepth. The bound is relative to the value, not to where it sits,
// so everything phase 1 hands on stays within stackBound; values that reach
// the result are held to maxDepth exactly by ResolveTree.
func (r *resolver) checkComposed(v Val, path string, at positioned) error {
	if v == nil {
		return nil
	}
	if r.composed == nil {
		r.composed = newHeights(false)
	}
	if r.composed.exceeds(v, maxDepth) {
		line, col := at.Pos()
		return errNestingTooDeep(path, line, col)
	}
	return nil
}

// spliceCached returns a cached substitution result for use below r.depth
// containers, or an error when it would sit deeper than stackBound. The
// cache holds finished phase-2 values, which never change, so their heights
// are memoized across uses.
func (r *resolver) spliceCached(cached Val, key string, n *parser.SubstNode) (Val, error) {
	if r.heights == nil {
		r.heights = newHeights(true)
	}
	room := stackBound - r.depth
	h, ok := r.heights.height(cached, room)
	if !ok || h > room {
		return nil, errNestingTooDeep(key, n.Line(), n.Col())
	}
	r.deepest = max(r.deepest, r.depth+h)
	return cached, nil
}

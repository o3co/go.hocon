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
// Two bounds. maxDepth is the documented limit on the config: what a
// document nests, what phase 1 builds as a key's value, and what resolution
// returns. stackBound only protects the stack, for what the config never
// returns: the values a key held before it was overridden (go resolves some
// of them, Lightbend does not), and the recursion of phase 2, which resolves
// discarded priors and values read through a path at the depth of their use.
// stackBound is twenty times maxDepth, far below what exhausts the stack
// (about 860,000 levels of the parser's recursion; resolution's frames are
// of the same order), so neither bound can be mistaken for the other.
//
//   - Phase 1 counts the depth of the value it builds (resolver.depth),
//     starting an include's child resolver at the include site, and rejects a
//     value nested deeper than maxDepth. Self-reference priors, deep merges
//     and included trees, which are composed without walking them, are
//     checked when they are made (checkComposed), against stackBound.
//   - Phase 2 counts the containers it is resolving, against stackBound; a
//     cached result arrives without being walked, so its height is checked at
//     the use site (spliceCached).
//   - ResolveTree checks its input against stackBound (a tree merged by
//     WithFallback did not pass phase 1 as one tree) and its output against
//     maxDepth exactly. Phase 2 records in resolver.deepest the deepest any
//     container it produced may sit — the count when it builds one, the
//     use-site depth plus the height of a cached result, one below the use
//     site for an env list; merges never go deeper than their operands — so
//     the exact walk only runs for a result that may be too deep.
const (
	maxDepth   = parser.MaxNestingDepth
	stackBound = 20 * maxDepth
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
// results never do (keepAll). In phase 1 arrays, concatenations and scalars
// never change once built, but an object does when a key path assigns into
// it — and a merge may share that object with a saved prior. setPath, the
// only place that changes an object after it is built, bumps epoch; the
// height of a value with an object anywhere below it is only reused within
// the epoch it was computed in. (An object being built is not yet a value
// anywhere, so no check can meet it.)
type heights struct {
	memo    map[Val]heightEntry
	epoch   int
	keepAll bool
}

type heightEntry struct {
	n, epoch  int
	permanent bool // no object below: valid in every epoch
}

func newHeights(keepAll bool) *heights {
	return &heights{memo: map[Val]heightEntry{}, keepAll: keepAll}
}

// known returns the memoized height of x, and whether it is permanent.
func (h *heights) known(x Val) (n int, permanent, ok bool) {
	switch x.(type) {
	case *ObjectVal, *ArrayVal, *concatPlaceholder:
	default:
		return 0, true, true // scalars and substitutions
	}
	e, ok := h.memo[x]
	if !ok || (!e.permanent && !h.keepAll && e.epoch != h.epoch) {
		return 0, false, false // unknown, or computed before an object changed
	}
	return e.n, e.permanent, true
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
	if n, _, ok := h.known(v); ok {
		return n, true
	}
	type frame struct {
		v       Val
		kids    []Val
		next    int
		level   int  // 1 for an object or array, 0 for a concatenation
		depth   int  // containers from v down to this frame, inclusive
		tallest int  // height of the tallest child seen so far
		object  bool // an object is at or below this frame
	}
	newFrame := func(x Val, depth int) frame {
		kids, level := children(x)
		_, isObj := x.(*ObjectVal)
		return frame{v: x, kids: kids, level: level, depth: depth + level, object: isObj}
	}
	stack := []frame{newFrame(v, 0)}
	for len(stack) > 0 {
		top := len(stack) - 1
		f := &stack[top]
		if f.next < len(f.kids) {
			k := f.kids[f.next]
			f.next++
			if n, permanent, ok := h.known(k); ok {
				f.tallest = max(f.tallest, n)
				f.object = f.object || !permanent
				continue
			}
			nf := newFrame(k, f.depth)
			if nf.depth > limit {
				return 0, false
			}
			stack = append(stack, nf)
			continue
		}
		n := f.tallest + f.level
		h.memo[f.v] = heightEntry{n: n, epoch: h.epoch, permanent: !f.object}
		object := f.object
		stack = stack[:top]
		if top > 0 {
			p := &stack[top-1]
			p.tallest = max(p.tallest, n)
			p.object = p.object || object
		}
	}
	return h.memo[v].n, true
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
// walking it (a folded prior, a rehydrated value, a deep merge, an included
// tree) would sit deeper than stackBound as the value of a key in an object
// at depth base. A key's value itself is held to maxDepth as it is built
// (descend); what this bounds beyond that is only ever walked, never
// returned.
func (r *resolver) checkComposed(v Val, base int, path string, at positioned) error {
	if v == nil {
		return nil
	}
	if r.composed == nil {
		r.composed = newHeights(false)
	}
	if r.composed.exceeds(v, stackBound-base) {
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

// objectChanged records that setPath is about to change an object that was
// already built (see heights).
func (r *resolver) objectChanged() {
	if r.composed != nil {
		r.composed.epoch++
	}
}

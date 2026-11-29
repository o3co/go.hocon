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
//
// Not bounded: recursion through substitution hops and concatenations
// (a reverse chain `c_i = ${c_(i-1)}`, `a += 1` written n times), which add
// no nesting. Each costs stack (about 2.5 KB per hop, 0.5 KB per append), but
// reaching 1 GB takes about 400,000 hops or 2,000,000 appends, whose
// resolution is quadratic in time (10,000 reverse hops take about a minute),
// as it was before.
const (
	maxDepth   = parser.MaxNestingDepth
	stackBound = 20 * maxDepth
)

// errNestingTooDeep is the ResolveError for a value of the config nested
// deeper than maxDepth; path, line and col locate it when known.
func errNestingTooDeep(path string, line, col int) *ResolveError {
	return &ResolveError{
		Message: fmt.Sprintf("nesting too deep: the resolved value would be nested more than %d levels of objects and arrays (go.hocon#233)", maxDepth),
		Path:    path,
		Line:    line,
		Col:     col,
	}
}

// errTooDeepToResolve is the ResolveError for what passes stackBound: values
// the config does not return (what a key held before it was overridden), or
// the recursion of resolving.
func errTooDeepToResolve(path string, line, col int) *ResolveError {
	return &ResolveError{
		Message: fmt.Sprintf("nesting too deep: overridden values or values being resolved would be nested more than %d levels (go.hocon#233)", stackBound),
		Path:    path,
		Line:    line,
		Col:     col,
	}
}

// tooDeepKey returns the first key of root whose value (or, with priors,
// saved prior) is taller than limit, so that the error can name it.
func tooDeepKey(root *ObjectVal, limit int, priors bool) (string, bool) {
	h := newHeights(true)
	for _, k := range root.keys {
		if h.exceeds(root.values[k], limit) {
			return k, true
		}
	}
	if priors {
		for k, p := range root.priorValues {
			if h.exceeds(p, limit) {
				return k, true
			}
		}
	}
	return "", false
}

// heights memoizes the height of containers: 0 for a scalar or an unresolved
// substitution, 1 + the tallest child for an object or an array, and the
// tallest part for a concatenation, which merges its parts at its own level.
// An object's saved priors count as children: the recursive walks over values
// visit them. Values are shared (a prior holds the value it replaced), so a
// walk memoizes what it has seen and stays linear in distinct containers.
//
// What is kept beyond one walk:
//   - Phase 2 keeps everything (keepAll): its results never change, and the
//     cache that reuses them keeps them alive anyway.
//   - Phase 1 keeps the heights of values with no object below them
//     (arrays, concatenations and scalars never change once built, and there
//     are about as many of them as the input has), and, through keep, the
//     height of each saved prior until forget is called for it once it is
//     superseded. A prior is alive while it is saved, and the next prior of
//     the same key usually holds it, so a chain of priors is checked in
//     constant time per link; keeping every object would also keep each
//     superseded merge result alive. An object changes in place when a key
//     path assigns into it, and a merge may share that object with a saved
//     prior; setPath, the only place that changes an object after it is
//     built, bumps epoch, and a kept height with an object below it is only
//     reused within its epoch. (An object being built is not yet a value
//     anywhere, so no check can meet it.)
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

// exceeds reports whether the height of v is greater than limit. The walk is
// iterative and stops as soon as it is deeper than limit, so neither a deep
// value nor its own check can exhaust the stack.
func (h *heights) exceeds(v Val, limit int) bool {
	n, ok := h.height(v, limit)
	return !ok || n > limit
}

// keep records the height n of v, a value phase 1 just saved as a prior.
func (h *heights) keep(v Val, n int) {
	if e, ok := h.memo[v]; !ok || !e.permanent {
		h.memo[v] = heightEntry{n: n, epoch: h.epoch}
	}
}

// forget drops what keep recorded for v, a prior that has been superseded.
func (h *heights) forget(v Val) {
	if e, ok := h.memo[v]; ok && !e.permanent {
		delete(h.memo, v)
	}
}

// height returns the height of v. It returns ok=false, without a height,
// when the walk stops early because v is deeper than limit; a height it does
// return can still exceed limit (a memoized part can be taller).
func (h *heights) height(v Val, limit int) (n int, ok bool) {
	walk := map[Val]int{} // this walk's heights of values with an object below
	known := func(x Val) (n int, permanent, ok bool) {
		switch x.(type) {
		case *ObjectVal, *ArrayVal, *concatPlaceholder:
		default:
			return 0, true, true // scalars and substitutions
		}
		if e, ok := h.memo[x]; ok && (e.permanent || h.keepAll || e.epoch == h.epoch) {
			return e.n, e.permanent, true
		}
		n, ok = walk[x]
		return n, false, ok
	}
	if n, _, ok := known(v); ok {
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
			if n, permanent, ok := known(k); ok {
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
		n = f.tallest + f.level
		if f.object && !h.keepAll {
			walk[f.v] = n
		} else {
			h.memo[f.v] = heightEntry{n: n, epoch: h.epoch, permanent: !f.object}
		}
		object := f.object
		stack = stack[:top]
		if top > 0 {
			p := &stack[top-1]
			p.tallest = max(p.tallest, n)
			p.object = p.object || object
		}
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
	}
	// known treats every other type as a leaf, so v is a concatenation.
	return v.(*concatPlaceholder).vals, 0
}

// descend enters a container node in phase 1, or fails when it would sit
// deeper than maxDepth. Every descend that succeeds is paired with ascend.
func (r *resolver) descend(n positioned, pathPrefix []string) error {
	if r.depth+1 > maxDepth {
		line, col := n.Pos()
		return r.inFile(errNestingTooDeep(segmentsToKey(pathPrefix), line, col))
	}
	r.depth++
	return nil
}

func (r *resolver) ascend() { r.depth-- }

// positioned is a parser node or field, which knows its source position.
type positioned interface{ Pos() (line, col int) }

// noteComposed records an error, located at at, when a value phase 1
// composed without walking it (a rehydrated value, a deep merge, an included
// tree) would sit deeper than stackBound as the value of a key in an object
// at depth base. A key's value itself is held to maxDepth as it is built
// (descend); what this bounds beyond that is only ever walked, never
// returned. resolveObject returns the first error recorded before it builds
// anything more (checkNoted).
func (r *resolver) noteComposed(v Val, base int, path string, at positioned) {
	r.composedHeight(v, base, path, at)
}

// notePrior is noteComposed for v saved as a key's prior over the values in
// superseded (every slot the save overwrites). It keeps v's height, so the
// key's next prior, which usually holds v, is checked without walking v
// again, and forgets the superseded ones', so a replaced prior is not kept
// alive. A prior that is the key's current value, existing, as it was set
// (no self-reference folded into it), is already held to the bounds at this
// place, and is not walked.
func (r *resolver) notePrior(v, existing Val, base int, path string, at positioned, superseded ...Val) {
	if r.composedErr != nil {
		return
	}
	if r.composed == nil {
		r.composed = newHeights(false)
	}
	if v != existing {
		// Walk v first: it usually holds a superseded prior, whose kept
		// height the walk reuses.
		n, ok := r.composedHeight(v, base, path, at)
		if !ok {
			return
		}
		switch v.(type) {
		case *ObjectVal, *ArrayVal, *concatPlaceholder:
			r.composed.keep(v, n)
		}
	}
	for _, old := range superseded {
		if old != nil && old != v {
			r.composed.forget(old)
		}
	}
}

// composedHeight returns the height of v, or records the error and returns
// ok=false when v is too deep, or when an error is already recorded.
func (r *resolver) composedHeight(v Val, base int, path string, at positioned) (int, bool) {
	if r.composedErr != nil {
		return 0, false
	}
	if r.composed == nil {
		r.composed = newHeights(false)
	}
	limit := stackBound - base
	n, ok := r.composed.height(v, limit)
	if !ok || n > limit {
		line, col := at.Pos()
		r.composedErr = r.inFile(errTooDeepToResolve(path, line, col))
		return 0, false
	}
	return n, true
}

// checkNoted returns the first error noteComposed or notePrior recorded.
func (r *resolver) checkNoted() error { return r.composedErr }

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
		return nil, errTooDeepToResolve(key, n.Line(), n.Col())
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

// inFile names, on an error raised while building an included file, the file
// its position refers to.
func (r *resolver) inFile(e *ResolveError) *ResolveError {
	if e.FilePath == "" {
		e.FilePath = r.filePath
	}
	return e
}

// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

import "fmt"

// The limits after a cycle break (resolution-model §10.3).
//
// §10.1 bounds how deep lookups nest, not how many run or how large a value
// they build: a dense web of optional cycles, or a ring that doubles its value
// on each lap, theoretically has no useful bound. So a cycle break arms two
// counts, until the outermost substitution frame active at the break is done
// (the region):
//
//   - lookups: the substitutions that start resolving, at most lookupLimit;
//   - weight: what concatenations join and unrestricted lookups return, at
//     most weightPerValue for each value of the documents.
//
// Outside a region nothing is counted, so a document without a cycle break is
// never limited. Past a limit the resolve fails (KindLimit); no optional
// substitution catches that, and no partial result is returned.
//
// The resolver reports what happens (lookup, found, join, broke, left); what
// is counted, and when, is decided here. Nesting depth is not a §10.3 limit
// (guard.go).

const (
	lookupLimit    = 100_000 // L
	weightPerValue = 10_000  // B per document value
)

// limits are the counts of one resolve, summed over its regions.
type limits struct {
	// documents are the roots whose values V counts, each on its own.
	documents []Object
	armed     bool
	lookups   int
	weight    int64
	// budget is B, counted when it is first needed: the documents do not
	// change while they are resolved.
	budget  int64
	weigher Weigher
}

// broke: a cycle break, which opens a region. The caller leaves out a self
// re-entry (`x = ${?x}`), which abandons no other substitution's work.
func (l *limits) broke() { l.armed = true }

// left: a substitution frame is done, and active frames are left. The
// outermost one closes the region.
func (l *limits) left(active int) {
	if active == 0 {
		l.armed = false
	}
}

// lookup: s starts resolving (§6.1 step 3).
func (l *limits) lookup(s *Subst) error {
	if !l.armed {
		return nil
	}
	l.lookups++
	if l.lookups > lookupLimit {
		return limitError(fmt.Sprintf("more than %d lookups", lookupLimit), s.Path, s.Line, s.Col)
	}
	return nil
}

// found: the unrestricted lookup of s gives v, which weighs what it is
// written out.
func (l *limits) found(s *Subst, v Val) error {
	if !l.armed || IsMissing(v) {
		return nil
	}
	return l.charge(l.weigher.Weight(v), s.Path, s.Line, s.Col)
}

// join: c joins pieces, none of them kept unresolved. A scalar weighs its
// text, a list itself and its items, an object 1; a whitespace piece the join
// drops (§1.3 rule 3) weighs nothing.
func (l *limits) join(c *Concat, pieces []Val) error {
	if !l.armed {
		return nil
	}
	var n int64
	dropsSpace := false // the piece before is a list or an object
	for _, p := range pieces {
		if dropsSpace && isWhitespaceString(p) {
			continue
		}
		dropsSpace = true
		switch x := p.(type) {
		case *Scalar:
			n += scalarWeight(x)
			dropsSpace = false
		case *Lst:
			n += 1 + int64(len(x.Items))
		default:
			n++
		}
	}
	return l.charge(n, c.FPath, c.Line, c.Col)
}

func (l *limits) charge(n int64, at Path, line, col int) error {
	if l.budget == 0 {
		for _, d := range l.documents {
			l.budget += weightPerValue * documentValues(d)
		}
	}
	l.weight += n
	if l.weight > l.budget {
		return limitError(fmt.Sprintf("more than %d weight units built", l.budget), at, line, col)
	}
	return nil
}

func limitError(what string, at Path, line, col int) *Error {
	return &Error{Kind: KindLimit, Path: pathText(at), Line: line, Col: col,
		Message: "resolution limit exceeded after a cycle break: " + what}
}

// documentValues is V for one root: every scalar, substitution, list and
// object of the tree a resolve starts from, once per place. An object adds
// every entry of every field; a concatenation counts only its pieces; keys
// count nothing.
func documentValues(root Object) int64 {
	var n int64
	todo := []Val{root}
	for len(todo) > 0 {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		switch x := v.(type) {
		case *Concat:
			todo = append(todo, x.Pieces...)
			continue
		case *Lst:
			todo = append(todo, x.Items...)
		case Object:
			for _, k := range x.FieldKeys() {
				todo = append(todo, x.GetField(k).Stack.E()...)
			}
		}
		n++
	}
	return n
}

// Weigher computes written-out weights (resolution-model §10.3). It keeps the
// weight of every value it has weighed: resolved values share what they
// splice, so the written-out form can theoretically be exponential in the
// values, and weighing it is linear in them. A weight stops at maxWeight,
// which is above any budget.
type Weigher struct{ memo map[uint64]int64 }

const maxWeight = 1 << 61

// AddWeight adds two written-out weights and stops at maxWeight, so that a sum
// of any number of them does not overflow.
func AddWeight(a, b int64) int64 { return min(a+b, maxWeight) }

// scalarWeight is 1, plus 1 per 16 bytes of the text. A Go string is the
// UTF-8 of the decoded text; it cannot hold an unpaired surrogate (the lexer
// rejects one).
func scalarWeight(s *Scalar) int64 { return 1 + int64(len(s.Raw)/16) }

// Weight is the written-out weight of v: a scalar's own weight, a list 1 + its
// items, an object 1 + every entry of every field (a field that keeps several
// entries adds them all), a value kept unresolved 1 + each piece or entry it
// keeps, a kept substitution 1. A §5.5 result is weighed as its base wherever
// the weigher reaches it directly. It recurses as deep as v nests, which the
// guard bounds.
func (w *Weigher) Weight(v Val) int64 {
	var parts []Val
	switch x := v.(type) {
	case *Scalar:
		return scalarWeight(x)
	case *Substituted:
		return w.Weight(x.Base)
	}
	if n, ok := w.memo[v.ID()]; ok {
		return n
	}
	switch x := v.(type) {
	case *Lst:
		parts = x.Items
	case Object:
		for _, k := range x.FieldKeys() {
			parts = append(parts, x.GetField(k).Stack.E()...)
		}
	case *Concat:
		parts = x.Pieces
	case *Unresolved:
		parts = x.Pieces
		if parts == nil {
			parts = x.Stack
		}
	case *Partial:
		parts = x.Stack
	}
	n := AddWeight(1, w.Sum(parts))
	if w.memo == nil {
		w.memo = map[uint64]int64{}
	}
	w.memo[v.ID()] = n
	return n
}

// Sum is the written-out weight of vs together, stopped at maxWeight too.
func (w *Weigher) Sum(vs []Val) int64 {
	var n int64
	for _, v := range vs {
		n = AddWeight(n, w.Weight(v))
	}
	return n
}

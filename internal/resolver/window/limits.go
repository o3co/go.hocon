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
//     most weightPerValue for each value of the document.
//
// Outside a region nothing is counted, so a document without a cycle break is
// never limited. Past a limit the resolve fails (KindLimit); no optional
// substitution catches that, and no partial result is returned.
//
// The size of a value (§10.4), with or without a cycle break. Substitutions
// may add at most sizeAllowance weight units to what the document itself
// weighs. That is checked on the result, whose shared parts are written out
// once per place, and, with V² / 8 more, on the sum of what concatenations and
// merge stacks build on the way. Past either the resolve fails the same way.
// What grows part by part is checked before each part is added.
//
// The resolver reports what happens (lookup, found, join, kept, keptGrows,
// stack, stackGrows, room, mergedField, broke, left, finished); what is
// counted, and when, is decided here. Nesting depth is not one of these limits
// (guard.go).

const (
	lookupLimit    = 100_000 // L
	weightPerValue = 10_000  // B per document value

	sizeAllowance = 5_000_000 // W, what substitutions may add (§10.4)
	fieldWeight   = 8         // what a merged field weighs besides its entries
)

// limits are the counts of one resolve, summed over its regions.
type limits struct {
	// document is the root whose values V counts.
	document Object
	// written is what the caller wrote, when that is not document: for
	// ResolveWith, the receiver before its substitutions are replaced, and the
	// source (§10.4).
	written []Object
	armed   bool
	lookups int
	weight  int64
	// budget is B, counted when it is first needed: the document does not
	// change while it is resolved.
	budget  int64
	weigher Weigher
	built   int64      // what concatenations and merge stacks built (§10.4)
	sizes   *sizeLimit // counted when first needed
	// over is set where no error can be returned, in the fold of a lazy merge
	// (room, mergedField): the fold stops there, and the resolver asks past and
	// fails.
	over *Error
}

// sizeLimit is what the result may weigh, D + W, and what may be built on the
// way, D + W + V² / 8.
type sizeLimit struct{ result, built int64 }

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
	n := joinWeight(pieces)
	if l.armed {
		if err := l.charge(n, c.FPath, c.Line, c.Col); err != nil {
			return err
		}
	}
	if len(pieces) < 2 {
		return nil
	}
	return l.build(n, c.FPath, c.Line, c.Col)
}

// fitsResult: the value that pieces join to may be in a result. It weighs as
// much as they do, without the 1 of each piece. Nothing is counted.
func (l *limits) fitsResult(pieces []Val) bool {
	n := joinWeight(pieces) - int64(len(pieces))
	return n <= sizeAllowance || n <= l.size().result
}

// kept: c is kept with pieces (§8.2).
func (l *limits) kept(c *Concat, pieces []Val) error {
	return l.build(1+joinWeight(pieces), c.FPath, c.Line, c.Col)
}

// keptGrows: c is about to have so many pieces, as it takes in those of a kept
// one. What they weigh is counted when c is complete (join, kept).
func (l *limits) keptGrows(c *Concat, pieces int) error {
	return l.fits(1+int64(pieces), c.FPath, c.Line, c.Col)
}

// stack: the walk of the field at returns a stack of entries.
func (l *limits) stack(at Path, entries int) error {
	return l.build(1+int64(entries), at, 0, 0)
}

// stackGrows: the stack of a walk is about to have entries.
func (l *limits) stackGrows(at Path, entries int) error {
	return l.fits(1+int64(entries), at, 0, 0)
}

// mergedField: the field that several merged objects have is put together, of
// entries. It counts more than they do, as it is a field and mostly an object
// too. Outside a resolve (nil) nothing counts.
func (l *limits) mergedField(entries int) {
	if l == nil {
		return
	}
	if err := l.build(fieldWeight+int64(entries), nil, 0, 0); err != nil && l.over == nil {
		l.over = err.(*Error)
	}
}

// room: the entries of two objects' stacks are about to be put together in such
// a field. When they may not, the resolve fails, and nothing more is put
// together. Two single entries are not checked, as they may merge into one.
func (l *limits) room(upper, lower int) bool {
	if l == nil {
		return true
	}
	if l.over != nil {
		return false
	}
	if upper == 1 && lower == 1 {
		return true
	}
	if err := l.fits(fieldWeight+int64(upper)+int64(lower), nil, 0, 0); err != nil {
		l.over = err.(*Error)
		return false
	}
	return true
}

// past is the error room or mergedField left, or nil.
func (l *limits) past() error {
	if l.over == nil {
		return nil
	}
	return l.over
}

// finished: the resolve is done, and result is not written out yet.
func (l *limits) finished(result Object) error {
	// Weighing folds the lazy merges nothing has read yet, so it stops at the
	// limit: 3,000 fields that each add a key to an object of 50,000 would put
	// 150 million together.
	over := exceeds(result, sizeAllowance) && exceeds(result, l.size().result)
	if err := l.past(); err != nil {
		return err
	}
	if !over {
		return nil
	}
	return sizeError(fmt.Sprintf("more than %d weight units", l.size().result), nil, 0, 0)
}

func (l *limits) build(n int64, at Path, line, col int) error {
	err := l.fits(n, at, line, col)
	l.built += n
	return err
}

// fits: n more may be built.
func (l *limits) fits(n int64, at Path, line, col int) error {
	if l.built+n <= sizeAllowance || l.built+n <= l.size().built {
		return nil
	}
	return sizeError(fmt.Sprintf("more than %d weight units built", l.size().built), at, line, col)
}

// size is only asked for past sizeAllowance, so an ordinary document is never
// measured.
func (l *limits) size() sizeLimit {
	if l.sizes == nil {
		written := l.written
		if written == nil {
			written = []Object{l.document}
		}
		var d, v int64
		for _, o := range written {
			d += documentSize(o)
			v += documentValues(o)
		}
		l.sizes = &sizeLimit{result: sizeAllowance + d, built: sizeAllowance + d + v*v/8}
	}
	return *l.sizes
}

// joinWeight is what joining pieces builds: a scalar weighs its text, a list
// itself and its items, anything else 1. Whitespace that the join drops, after
// a list or an object (§1.3 rule 3), weighs nothing.
func joinWeight(pieces []Val) int64 {
	var n int64
	dropsSpace := false // the piece before is a list or an object
	for _, p := range pieces {
		if dropsSpace && isWhitespaceString(p) {
			continue
		}
		dropsSpace = false
		switch x := p.(type) {
		case *Lst:
			n += 1 + int64(len(x.Items))
			dropsSpace = true
		case Object:
			n++
			dropsSpace = true
		default:
			n += ownWeight(p)
		}
	}
	return n
}

func (l *limits) charge(n int64, at Path, line, col int) error {
	if l.budget == 0 {
		l.budget = weightPerValue * documentValues(l.document)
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

func sizeError(what string, at Path, line, col int) *Error {
	return &Error{Kind: KindLimit, Path: pathText(at), Line: line, Col: col,
		Message: "resolved value too large: " + what}
}

// documentValues is V for one root: every scalar, substitution, list and
// object of the tree a resolve starts from, once per place. An object adds
// every entry of every field; a concatenation counts only its pieces; keys
// count nothing.
func documentValues(root Object) int64 {
	return countDocument(root, func(Val) int64 { return 1 }, func(string) int64 { return 0 })
}

// documentSize is D for one root (§10.4): the same count, each value with its
// own weight and each key with its text.
func documentSize(root Object) int64 {
	return countDocument(root, ownWeight, textWeight)
}

func countDocument(root Object, value func(Val) int64, key func(string) int64) int64 {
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
				n += key(k)
				todo = append(todo, x.GetField(k).Stack.E()...)
			}
		}
		n += value(v)
	}
	return n
}

// Weigher computes written-out weights (resolution-model §10.3). It keeps the
// weight of every value it has weighed: resolved values share what they
// splice, so the written-out form can theoretically be exponential in the
// values, and weighing it is linear in them. A weight stops at maxWeight,
// which is above any budget.
type Weigher struct {
	memo map[uint64]int64
	keys bool // each key adds its text too: the size of §10.4
	// limit, when not 0, ends the weighing once sum is past it. sum is what has
	// been weighed so far, a value that is met again included.
	limit, sum int64
}

// exceeds: the size of v (§10.4) is more than limit.
func exceeds(v Val, limit int64) bool {
	w := Weigher{keys: true, limit: limit}
	w.Weight(v)
	return w.sum > limit
}

// count adds n to what has been weighed, and returns it.
func (w *Weigher) count(n int64) int64 {
	w.sum = AddWeight(w.sum, n)
	return n
}

// done: the weight so far is past the limit, and what is left does not matter.
func (w *Weigher) done() bool { return w.limit > 0 && w.sum > w.limit }

const maxWeight = 1 << 61

// AddWeight adds two written-out weights and stops at maxWeight, so that a sum
// of any number of them does not overflow.
func AddWeight(a, b int64) int64 { return min(a+b, maxWeight) }

// scalarWeight is 1, plus 1 per 16 bytes of the text. A Go string is the
// UTF-8 of the decoded text; it cannot hold an unpaired surrogate (the lexer
// rejects one).
func scalarWeight(s *Scalar) int64 { return 1 + textWeight(s.Raw) }

func textWeight(text string) int64 { return int64(len(text) / 16) }

func ownWeight(v Val) int64 {
	if s, ok := v.(*Scalar); ok {
		return scalarWeight(s)
	}
	return 1
}

// Weight is the written-out weight of v: a scalar's own weight, a list 1 + its
// items, an object 1 + every entry of every field (a field that keeps several
// entries adds them all), a value kept unresolved 1 + each piece or entry it
// keeps, a kept substitution 1. A §5.5 result is weighed as its base wherever
// the weigher reaches it directly. It recurses as deep as v nests, which the
// guard bounds.
func (w *Weigher) Weight(v Val) int64 {
	switch x := v.(type) {
	case *Scalar:
		return w.count(scalarWeight(x))
	case *Substituted:
		return w.Weight(x.Inner)
	case *Copied:
		return w.Weight(x.Inner)
	case *Flagged:
		return w.Weight(x.Inner)
	case *Lst:
		v = x.Source()
	}
	if n, ok := w.memo[v.ID()]; ok {
		return w.count(n)
	}
	n := w.count(1)
	switch x := v.(type) {
	case *Lst:
		n = AddWeight(n, w.Sum(x.Items))
	case Object:
		for _, k := range x.FieldKeys() {
			if w.done() {
				break
			}
			if w.keys {
				n += w.count(textWeight(k))
			}
			n = AddWeight(n, w.Sum(x.GetField(k).Stack.E()))
		}
	case *Concat:
		n = AddWeight(n, w.Sum(x.Pieces))
	case *Unresolved:
		n = AddWeight(n, AddWeight(w.Sum(x.Pieces), w.Sum(x.Stack)))
	case *Partial:
		n = AddWeight(n, w.Sum(x.Stack))
	}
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
		if w.done() {
			break
		}
		n = AddWeight(n, w.Weight(v))
	}
	return n
}

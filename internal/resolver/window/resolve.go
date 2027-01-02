// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

// Phase 2: resolve the model tree, top down and lazily.
//
// resolution-model §3 (walking stacks, lookup, restricted resolution), §6
// (cycles, with E23 rule 1 in §6.3) and §7.2 (lookup order and the
// environment). Views are in views.go, the memo in memo.go, and the merge
// rules in merge.go; this file only decides where each of them is consulted
// and what is done with the answer.
//
// A ${} is resolved only when a value is taken out: the root object is
// resolved field by field (§3.1), and a substitution resolves only the
// ancestors on its path, each restricted to the next key (§3.3, §3.4).
//
// Work is bounded in two places: limits.go counts what runs after a cycle
// break (§10.3), and guard.go holds nesting against host stack exhaustion
// (go.hocon#233).

import (
	"errors"
	"fmt"
	"strings"
)

// Options of one resolve.
type Options struct {
	// LookupEnv reads an environment variable (§7.2 step 3); nil when the
	// environment is not consulted (UseSystemEnvironment=false).
	LookupEnv func(string) (string, bool)
	// AllowUnresolved keeps what cannot be resolved (§8.2).
	AllowUnresolved bool
	// OriginDescription prefixes error messages.
	OriginDescription string
	// Written is what the caller wrote, when that is not the root: for
	// ResolveWith, the receiver before Replace, and the source (§10.4).
	Written []Object
}

// reEntry is §6.2: a re-entry, on its way out through the cycle's active
// substitution frames (§6.3, E23 rule 1). kind is reMarker for an active
// (Subst, View) needed again (case a) and reEmpty for a lookup that reached
// EMPTY (case b). marker is, in case (a), the pair needed again; empty is, in
// case (b), the EMPTY reached (its owned substitutions are the frames that
// end the cycle). closing is the innermost frame, the first to see it, and
// hops the frames it has passed outward.
type reEntry struct {
	kind    int
	marker  activeKey
	empty   *Empty
	closing *Subst
	hops    int
}

const (
	reMarker = iota
	reEmpty
)

func (e *reEntry) Error() string { return "re-entry" }

// errPeekGaveUp: child() found that Lightbend's peek gives up on the key
// (§11 J1): the key is not found, and the path stays not found in that view.
var errPeekGaveUp = errors.New("peek gave up")

// keptValueHides: child() reached a value kept unresolved that may hold or
// hide the key (§8.2, J7); path is the key's slot path.
type keptValueHides struct{ path Path }

func (e *keptValueHides) Error() string { return "kept value hides" }

// activeKey is a cycle marker (§6.1): the substitution's marker identity and
// the view's document-slot mappings.
type activeKey struct {
	m    markerKey
	view string
}

type resolver struct {
	root  Object
	opts  Options
	env   *environment
	memo  *memo
	subs  *substitutes
	rests *suffixes
	// §3.5: a merged leaf rebuilt by another lookup is the same stack,
	// interned by its entry instances.
	interned map[string]*Stack
	// §5.5: one Substituted per (value, substitution).
	substituted map[[2]uint64]*Substituted
	// §6.1: the active (Subst, View) pairs.
	active map[activeKey]bool
	// §5.3 / §11 J7: > 0 while find walks a kept stack again; no full result
	// answers a restricted request then.
	raw    int
	guard  guard
	limits limits
}

// Resolve resolves root (§3.1). Under AllowUnresolved the result may hold
// Unresolved values.
func Resolve(root Object, opts Options) (Object, error) {
	r := newResolver(root, opts)
	out, err := r.resolveObj(root, RootView, nil)
	if over := r.limits.past(); over != nil { // whatever else the values cut there led to
		return nil, over
	}
	if err != nil {
		return nil, err
	}
	if err := r.limits.finished(out); err != nil {
		return nil, err
	}
	return out, nil
}

func newResolver(root Object, opts Options) *resolver {
	r := &resolver{
		root:        root,
		opts:        opts,
		env:         newEnvironment(opts.LookupEnv),
		memo:        newMemo(),
		rests:       newSuffixes(),
		interned:    map[string]*Stack{},
		substituted: map[[2]uint64]*Substituted{},
		active:      map[activeKey]bool{},
		limits:      limits{document: root, written: opts.Written},
	}
	r.subs = newSubstitutes(&r.limits)
	return r
}

// leave ends a substitution's frame.
func (r *resolver) leave(marker activeKey) {
	delete(r.active, marker)
	r.limits.left(len(r.active))
}

// ---------------------------------------------------------- §3.2 stacks

// stackOf is §4.1: a slot's stack is its substitute when the view maps it.
func (r *resolver) stackOf(s *Slot, v *View) (*Stack, *Empty) {
	if sub := v.Get(s); sub != nil {
		return sub.st, sub.empty
	}
	return s.Stack, nil
}

// valueOf is §3.2 valueOf(slot, view, restrict), one level of the walks
// (guard): the slot's value, held to the stack bound through its lazy chain.
// The caller has checked that the slot is not EMPTY in the view.
func (r *resolver) valueOf(slot *Slot, view *View, restrict *Rest) (Val, error) {
	if err := r.guard.enter(slot.Path); err != nil {
		return nil, err
	}
	defer r.guard.leave(slot.Path)
	v, err := r.walk(slot, view, restrict)
	if err == nil {
		err = r.limits.past()
	}
	if err == nil {
		err = r.guard.returned(v)
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

// walk is the slot's value, from the stack memo of §5.3 or by the walk
// W1–W5.
func (r *resolver) walk(slot *Slot, view *View, restrict *Rest) (Val, error) {
	st, _ := r.stackOf(slot, view)
	below := view.below(slot.Path, false)
	full := r.memo.getStack(stackKey{slot.id, st.id, below, 0})
	if full != nil {
		if restrict == nil {
			return full, nil
		}
		// A full result answers a restricted request, except for presence: a
		// path the full result lacks (at any depth) is decided by the
		// restricted walk, on the raw value (J2); and never while a kept stack
		// is walked again (J7).
		if r.raw == 0 && HasPath(full, restrict.Keys()) {
			return full, nil
		}
	}
	key := stackKey{slot.id, st.id, below, restrict.key()}
	// A restricted request during the second descent (J7) reads that
	// descent's own memo only, and writes to it.
	raw := r.raw > 0 && restrict != nil
	if restrict != nil {
		var hit Val
		if raw {
			hit = r.memo.getRawStack(key)
		} else {
			hit = r.memo.getStack(key)
		}
		if hit != nil {
			return hit, nil
		}
	}
	// The walk (W1–W5): the entries top first, each folded under the result
	// so far, until the result ignores fallbacks.
	es := st.E()
	if slot.Synth && len(es) > 1 {
		ik := entryIDs(es)
		if in, ok := r.interned[ik]; ok {
			st = in
		} else {
			r.interned[ik] = st
		}
		es = st.E()
	}
	var merged []Val
	// §10.2 item 9: every entry folded so far, by identity (a map, so each
	// step stays O(1)), and whether a value kept unresolved was met.
	var seen entrySet
	kept := false
	owned := false   // merged is a slice of this walk's own
	var own *Overlay // the walk's own merge overlay (§10.2)
	for i, e := range es {
		if merged != nil && StackIgnoresFallbacks(merged) { // W1 cut
			break
		}
		var res Val
		var err error
		switch x := e.(type) {
		case *Subst, *Concat:
			// W3 look-back: below this entry, the slot shows the rest of its
			// stack (a merged leaf by its path and entries, §3.5). A single
			// entry makes no view.
			inner := view
			if len(es) > 1 {
				inner = view.with(slot, r.subs.get(st, i+1))
			}
			if s, ok := x.(*Subst); ok {
				res, err = r.resolveSubst(s, inner, restrict)
			} else {
				res, err = r.resolveConcat(x.(*Concat), inner)
			}
		default:
			if merged != nil && shadowed(merged, e, kept) { // W2 shadow skip
				continue
			}
			if o, ok := e.(Object); ok { // W4 forward
				res, err = r.resolveObj(o, view, restrict)
			} else {
				res, err = r.resolve(e, view, restrict)
			}
		}
		if err != nil {
			return nil, err
		}
		if IsMissing(res) { // W5: a missing entry contributes nothing
			continue
		}
		rs := entriesOf(res)
		if merged != nil && !kept {
			// §10.2 item 9 (normative): an inert entry already folded in this
			// walk, the same written occurrence under the same memo key (the
			// memo hands out the same instance, so identity implements it),
			// adds nothing. A value that is not inert is folded again: a
			// look-back below it sees that copy (rv159, rv160). Once a value
			// kept unresolved (§8.2) is met, nothing after it is skipped.
			var keep []Val
			for _, x := range rs {
				if seen.has(x) && IsInert(x) {
					continue
				}
				keep = append(keep, x)
			}
			if len(keep) == 0 {
				continue
			}
			rs = keep
		}
		kept = kept || hasUnresolved(rs)
		if !kept { // seen is not asked any more
			seen.add(rs)
		}
		if n := len(merged) + len(rs); n > 2 && merged != nil {
			if err := r.limits.stackGrows(slot.Path, n); err != nil {
				return nil, err
			}
		}
		mo, mObj := firstObj(merged)
		ro, rObj := firstObj(rs)
		switch {
		case merged == nil:
			merged, owned = rs, false
		case len(merged) == 1 && len(rs) == 1 && mObj && rObj && !mo.Flag():
			// F5 object over object: one overlay per walk, extended in place.
			if own == nil || Val(own) != merged[0] {
				own = newOverlay([]Object{mo}, nil, &r.limits)
				merged, owned = []Val{own}, true
			}
			own.appendLayer(ro)
		case len(merged) > 1 || len(rs) > 1 || isUnresolved(rs[0]) || isUnresolved(merged[0]):
			// F3 / F4 / F7 append (F2 cannot apply: W1 cut above), into a
			// slice of the walk's own, so a long stack is not copied per entry
			// (§10.2).
			if !owned {
				merged, owned = append([]Val(nil), merged...), true
			}
			merged = append(merged, rs...)
		default:
			merged, owned = fallback(merged, rs, &r.limits, false), false
		}
	}
	if merged == nil {
		return Missing, nil
	}
	if len(merged) > 1 {
		if err := r.limits.stack(slot.Path, len(merged)); err != nil {
			return nil, err
		}
	}
	var result Val
	switch {
	case len(merged) == 1:
		result = merged[0]
	case restrict != nil:
		result = NewPartial(merged)
	default:
		// Unrestricted, entries stay apart only when one is unresolved
		// (allowUnresolved): the stack stays unresolved, with every entry it
		// kept.
		var top Val
		for _, x := range merged {
			if u, ok := x.(*Unresolved); ok {
				top = u.Value
				break
			}
		}
		result = NewUnresolved(top, nil, merged)
	}
	if raw {
		r.memo.putRawStack(key, result)
	} else {
		r.memo.putStack(key, result)
	}
	return result, nil
}

func firstObj(st []Val) (Object, bool) {
	if len(st) == 0 {
		return nil, false
	}
	o, ok := st[0].(Object)
	return o, ok
}

func isUnresolved(v Val) bool { _, ok := v.(*Unresolved); return ok }

// ---------------------------------------------------------- §3.4 / §3.6 values

func (r *resolver) resolve(v Val, view *View, restrict *Rest) (Val, error) {
	switch x := v.(type) {
	case *Scalar:
		return x, nil
	case *Lst:
		if restrict != nil { // §3.4: a list is returned unchanged
			return x, nil
		}
		if (x.Built || r.opts.Written != nil) && IsResolved(x) { // again would only copy it
			return x, nil
		}
		if err := r.guard.enter(nil); err != nil {
			return nil, err
		}
		defer r.guard.leave(nil)
		items := make([]Val, 0, len(x.Items))
		for _, it := range x.Items {
			res, err := r.resolve(it, view, nil)
			if err != nil {
				return nil, err
			}
			if !IsMissing(res) { // §7.3: a missing item is dropped
				items = append(items, res)
			}
		}
		return NewLst(items, true), nil
	case Object:
		return r.resolveObj(x, view, restrict)
	case *Subst:
		return r.resolveSubst(x, view, restrict)
	case *Concat:
		return r.resolveConcat(x, view)
	case *Unresolved:
		// allowUnresolved: a memoized object can hold one as a leaf; reading
		// it again leaves it unresolved.
		return x, nil
	}
	return nil, fmt.Errorf("internal: cannot resolve %T", v)
}

// resolvedAlready: o holds what resolving it would give. That is asked of a
// document's object only for ResolveWith, where Replace puts one object of the
// source in many places.
func (r *resolver) resolvedAlready(o Object) bool {
	if x, ok := o.(*Obj); ok && !x.final && r.opts.Written == nil {
		return false
	}
	return o.IsResolved()
}

func (r *resolver) resolveObj(o Object, view *View, restrict *Rest) (Object, error) {
	if restrict == nil {
		// §3.6: every key in order; an EMPTY slot is absent (§4.3), a missing
		// value is omitted.
		if r.resolvedAlready(o) { // its fields are shared, not copied again
			return newFinal(o.Fields(), o.Flag()), nil
		}
		if err := r.guard.enter(nil); err != nil {
			return nil, err
		}
		defer r.guard.leave(nil)
		out := newFieldMap()
		for _, k := range o.FieldKeys() {
			s := o.GetField(k)
			if _, empty := r.stackOf(s, view); empty != nil {
				continue
			}
			res, err := r.valueOf(s, view, nil)
			if err != nil {
				return nil, err
			}
			if !IsMissing(res) {
				out.Set(k, NewSlot(k, NewStack(entriesOf(res)...), s.Path, false, nil))
			}
		}
		return newFinal(out, o.Flag()), nil
	}
	k := restrict.Head()
	res, err := r.resolveObjRestricted(o, view, k, restrict.Tail())
	if err != nil {
		return nil, err
	}
	return r.dropEmpty(res, view, k), nil
}

// dropEmpty is §4.3: in a restricted result, a key other than the
// restriction's own that the view maps to EMPTY is absent, as in an
// unrestricted one. Only the view's EMPTY mappings are looked at, never the
// object's keys (§10.2): a key goes when the result's field for the
// mapping's last segment is the very slot the view maps.
func (r *resolver) dropEmpty(res Object, view *View, k string) Object {
	for _, mp := range view.empties {
		key := mp.at[len(mp.at)-1]
		if key == k {
			continue
		}
		if f := res.GetField(key); f != nil && view.substituteOf(f) == mp.sub {
			res = NewPatch(res, key, nil)
		}
	}
	return res
}

func (r *resolver) resolveObjRestricted(o Object, view *View, k string, rest *Rest) (Object, error) {
	// §3.4: only key k changes, as a patch of the original (§10.2). An EMPTY
	// slot stays, so that find reaches it.
	child := o.GetField(k)
	if child == nil {
		return o, nil
	}
	st, empty := r.stackOf(child, view)
	if empty != nil {
		return o, nil
	}
	if rest.Len() == 0 {
		// The leaf stays raw. If the view maps it, it carries the mapped
		// stack but is still the same slot (its origin; a merged leaf stays a
		// merged leaf, §10.1), so a merge sees the look-back and a further
		// look-back advances it. Slots below it that the view maps carry
		// their mapped stacks too, as in Lightbend's replaced tree, so the raw
		// leaf resolves later as the look-back saw it (#158).
		if below := view.pathsBelow(child.Path); len(below) > 0 {
			bound := r.bind(st.E(), view, below, len(child.Path))
			if !sameSlice(bound, st.E()) {
				return NewPatch(o, k, NewSlot(k, NewStack(bound...), child.Path, child.Synth, child.Origin)), nil
			}
		}
		if st == child.Stack {
			return o, nil
		}
		return NewPatch(o, k, NewSlot(k, st, child.Path, child.Synth, child.Origin)), nil
	}
	res, err := r.valueOf(child, view, rest)
	if err != nil {
		return nil, err
	}
	if IsMissing(res) {
		return NewPatch(o, k, nil), nil
	}
	slot := NewSlot(k, NewStack(entriesOf(res)...), child.Path, true, nil)
	// §10.2 item 10: this slot already holds the value restricted to rest,
	// and find (§3.3) descends into it and asks exactly that next. Record it
	// where valueOf looks (the second descent's own memo during J7's). Only a
	// single-entry result is recorded: a multi-entry one is walked again,
	// because handing a second descent the entries a merged leaf was built
	// from changes which look-back view applies (rv161, §3.5).
	if _, partial := res.(*Partial); !partial {
		if sst, _ := r.stackOf(slot, view); sst == slot.Stack {
			key := stackKey{slot.id, slot.Stack.id, view.below(slot.Path, false), rest.key()}
			if r.raw > 0 {
				r.memo.putRawStack(key, res)
			} else {
				r.memo.putStack(key, res)
			}
		}
	}
	return NewPatch(o, k, slot), nil
}

// bind is §3.4: the stack of a raw restricted leaf with each slot below it
// that the view maps (paths) replaced, inside a patch, by an alias of that
// slot carrying the mapped stack. An EMPTY mapping is left as it is, for
// find (§4.3). The same slice when nothing is mapped. Only the mapped paths'
// next segments are looked at (§10.2).
func (r *resolver) bind(st []Val, view *View, paths []Path, depth int) []Val {
	var out []Val
	for i, e := range st {
		ne := e
		if o, ok := e.(Object); ok {
			ne = r.bindObj(o, view, paths, depth)
		}
		if out == nil && ne != e {
			out = append(make([]Val, 0, len(st)), st[:i]...)
		}
		if out != nil {
			out = append(out, ne)
		}
	}
	if out == nil {
		return st
	}
	return out
}

func (r *resolver) bindObj(o Object, view *View, paths []Path, depth int) Object {
	res := o
	seenKey := map[string]bool{}
	for _, p := range paths {
		if len(p) <= depth || seenKey[p[depth]] {
			continue
		}
		key := p[depth]
		seenKey[key] = true
		g := o.GetField(key)
		if g == nil {
			continue
		}
		n := len(g.Path)
		under := false
		deeper := false
		for _, q := range paths {
			if hasPrefix(q, g.Path) {
				under = true
				if len(q) > n {
					deeper = true
				}
			}
		}
		if !under {
			continue
		}
		var nst []Val
		if mapped := view.Get(g); mapped == nil {
			nst = g.Stack.E()
		} else if mapped.empty != nil {
			continue
		} else {
			nst = mapped.st.E()
		}
		if deeper {
			nst = r.bind(nst, view, paths, n)
		}
		if !sameSlice(nst, g.Stack.E()) {
			res = NewPatch(res, key, NewSlot(key, NewStack(nst...), g.Path, g.Synth, g.Origin))
		}
	}
	return res
}

// resolveConcat is §1.3 with the concatenation memo of §5.2. Pieces resolve
// unrestricted, even under a restriction (§3.4).
func (r *resolver) resolveConcat(c *Concat, view *View) (Val, error) {
	key := concatKey{c.id, view.below(c.FPath, true)}
	if hit := r.memo.getConcat(key); hit != nil {
		return hit, nil
	}
	var pieces []Val
	kept := false
	for _, p := range c.Pieces {
		var res Val
		var err error
		if s, ok := p.(*Subst); ok {
			res, err = r.resolveSubst(s, view, nil)
		} else {
			res, err = r.resolve(p, view, nil)
		}
		if err != nil {
			return nil, err
		}
		if IsMissing(res) { // §1.3: an omitted optional piece
			continue
		}
		if u, ok := res.(*Unresolved); ok {
			// allowUnresolved (§8.2): a piece kept unresolved keeps the
			// concatenation. A kept concatenation is flattened into this one,
			// as Lightbend flattens nested concatenations: its known pieces
			// meet their new neighbours.
			kept = true
			if u.Pieces != nil {
				if err := r.limits.keptGrows(c, len(pieces)+len(u.Pieces)); err != nil {
					return nil, err
				}
				pieces = append(pieces, u.Pieces...)
				continue
			}
		}
		pieces = append(pieces, res)
	}
	result := Missing // every piece omitted
	if len(pieces) > 0 {
		if kept {
			// Kept, not joined; the joins Lightbend still makes are checked,
			// left to right, and counted before that.
			if err := r.limits.kept(c, pieces); err != nil {
				return nil, err
			}
			if err := r.checkKeptJoins(pieces, c); err != nil {
				return nil, err
			}
			result = NewUnresolved(c, pieces, nil)
		} else {
			if err := r.limits.join(c, pieces); err != nil {
				return nil, err
			}
			// No piece is kept unresolved, and at resolve time every pair of
			// resolved pieces joins or raises (§1.3), so one remains.
			joined, err := consolidate(pieces, &r.limits, c.Line, c.Col)
			if err != nil {
				return nil, r.joinErr(err, c)
			}
			result = joined[0]
		}
	}
	if hit := r.memo.getConcat(key); hit != nil { // first completed result wins
		return hit, nil
	}
	if !IsMissing(result) { // MISSING is not stored
		r.memo.putConcat(key, result)
	}
	return result, nil
}

func (r *resolver) joinErr(err error, c *Concat) error {
	var je *JoinError
	if errors.As(err, &je) {
		return &Error{Kind: KindType, Message: je.Message, Path: pathText(c.FPath), Line: je.Line, Col: je.Col}
	}
	return err
}

// checkKeptJoins is §8.2: the joins of a kept concatenation's pieces that
// Lightbend still makes, left to right as §1.3 joins them; the joined values
// are dropped.
//
//   - Adjacent joinable pieces are joined: a type error among them is raised
//     (E12).
//   - A kept stack with an object on top that does not carry ignored
//     fallbacks joins like an object that stays pending: an object after it
//     merges into it, the whitespace after it is dropped, and next to a list
//     it is NotResolved.
func (r *resolver) checkKeptJoins(pieces []Val, c *Concat) error {
	var run []Val
	var last Val // the last kept piece, while run is empty
	pending := false
	for _, x := range pieces {
		if u, ok := x.(*Unresolved); ok {
			prev := last
			if len(run) > 0 {
				joined, err := consolidate(run, &r.limits, c.Line, c.Col)
				if err != nil {
					return r.joinErr(err, c)
				}
				prev = joined[len(joined)-1]
			}
			xp := pendingObject(u)
			if _, isLst := prev.(*Lst); xp && isLst {
				return r.pendingNextToList(c)
			}
			run, last, pending = nil, x, xp
			continue
		}
		if pending {
			if _, isLst := x.(*Lst); isLst {
				return r.pendingNextToList(c)
			}
			if _, isObj := x.(Object); isObj || isWhitespaceString(x) {
				continue
			}
		}
		run = append(run, x)
		pending = false
	}
	if len(run) > 0 {
		if _, err := consolidate(run, &r.limits, c.Line, c.Col); err != nil {
			return r.joinErr(err, c)
		}
	}
	return nil
}

func (r *resolver) origin() string {
	if r.opts.OriginDescription != "" {
		return r.opts.OriginDescription + ": "
	}
	return ""
}

func (r *resolver) pendingNextToList(c *Concat) error {
	at := pathText(c.FPath)
	return &Error{Kind: KindNotResolved, Path: at, Line: c.Line, Col: c.Col,
		Message: fmt.Sprintf("%sconcatenation in %s at line %d: an unresolved merge with an object on top is next to a list (allowUnresolved)",
			r.origin(), at, c.Line)}
}

// child is §3.4 child(v, key): descend one key of an object, or of the
// object layers on top of a partial stack (§11 J1).
//
// Through a partial stack the key's stacks are folded top first, and the
// walk stops once the fold ignores fallbacks (W1). Reaching a value kept
// unresolved (§8.2) below an object first is keptValueHides: it may still
// hold or hide the key (§11 J7). The fold is judged on the stacks as the
// restriction left them, never on a memoized result (§5.3).
func child(v Val, key string, parent Path, lim *limits) (*Slot, error) {
	switch x := v.(type) {
	case Object:
		return x.GetField(key), nil
	case *Partial:
		var st []Val
		merged := false
		for i, layer := range x.Stack {
			lo, isObj := layer.(Object)
			if !isObj {
				if _, isU := layer.(*Unresolved); isU && i > 0 {
					return nil, &keptValueHides{joinPath(parent, key)}
				}
				// J1: a resolved non-object ends the objects; a non-object on
				// top is not an object (§3.3). When the key's stack collected
				// so far holds a non-object entry and does not ignore
				// fallbacks, Lightbend's peek gives up: not found (§11 J1).
				if st != nil && !StackIgnoresFallbacks(st) && !allObjects(st) {
					return nil, errPeekGaveUp
				}
				break
			}
			s := lo.GetField(key)
			if s == nil {
				continue
			}
			if st == nil {
				st = s.Stack.E()
			} else {
				if !lim.room(len(st), s.Stack.Len()) {
					break
				}
				st, merged = fallback(st, s.Stack.E(), lim, false), true
			}
			if StackIgnoresFallbacks(st) {
				break
			}
		}
		if st == nil {
			return nil, nil
		}
		if merged {
			lim.mergedField(len(st))
		}
		return NewSlot(key, NewStack(st...), joinPath(parent, key), true, nil), nil
	}
	return nil, nil
}

func allObjects(st []Val) bool {
	for _, x := range st {
		if _, ok := x.(Object); !ok {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------- §3.3 lookup

// find is find(path, view): the leaf slot, or nil, and the EMPTY the walk
// reached when it counts as a re-entry (§4.4), or nil.
//
// §11 J1: a path that Lightbend's peek gave up on stays not found in that
// view (Lightbend's MemoKey(root, path)): keyed by (path, view, inside J7's
// second descent or not), never a value, journalled with the other memos
// (§5.3, §5.4).
func (r *resolver) find(path Path, view *View, s *Subst) (*Slot, *Empty, error) {
	key := notFoundKey{pathKey(path), view.key, r.raw > 0}
	if r.memo.isNotFound(key) {
		return nil, nil, nil
	}
	slot, empty, gaveUp, err := r.descend(path, view, s)
	if err != nil {
		return nil, nil, err
	}
	if slot == nil && gaveUp {
		r.memo.putNotFound(key)
	}
	return slot, empty, nil
}

// descend is the walk of find; gaveUp is true when the peek gave up (§11 J1).
func (r *resolver) descend(path Path, view *View, s *Subst) (*Slot, *Empty, bool, error) {
	slot := r.root.GetField(path[0])
	if slot == nil {
		return nil, nil, false, nil
	}
	rests := r.rests.of(path, 0) // each level's restriction, sharing the path
	for j := range path {
		_, empty := r.stackOf(slot, view)
		if empty != nil {
			// §4.4 own-path exception: the slot's own reference, written in
			// the bottom entry, is simply not found.
			if pathEq(s.Path, slot.Path) && empty.owned[s.id] {
				return nil, nil, false, nil
			}
			// §4.4 / §8.2 (§11 J5): under allowUnresolved a lookup that finds
			// nothing here is the undefined case §8.2 keeps, not a re-entry.
			if r.opts.AllowUnresolved {
				return nil, nil, false, nil
			}
			return nil, empty, false, nil
		}
		if j == len(path)-1 {
			break
		}
		// Only the ancestors are resolved, each restricted to the rest.
		rests = rests.Tail()
		v, err := r.valueOf(slot, view, rests)
		if err != nil {
			return nil, nil, false, err
		}
		if r.raw == 0 && keptUnresolvedPartial(v) {
			// §5.3 / J7: a kept stack is judged on the stacks as the
			// restriction leaves them, so descend again from the root with no
			// full result answering at any level.
			r.raw++
			sl, em, gu, err := r.descend(path, view, s)
			r.raw--
			return sl, em, gu, err
		}
		if IsMissing(v) {
			return nil, nil, false, nil
		}
		next, err := child(v, path[j+1], slot.Path, &r.limits)
		if err != nil {
			var kh *keptValueHides
			if errors.As(err, &kh) {
				return nil, nil, false, r.notResolved(s, path, path[:j+2], kh.path)
			}
			if errors.Is(err, errPeekGaveUp) {
				return nil, nil, true, nil
			}
			return nil, nil, false, err
		}
		if next == nil {
			return nil, nil, false, nil
		}
		slot = next
	}
	return slot, nil, false, nil
}

// ---------------------------------------------------------- §6 substitutions

// resolveSubst is the substitution's value, held to the stack bound where
// it is spliced in (guard).
func (r *resolver) resolveSubst(s *Subst, view *View, restrict *Rest) (Val, error) {
	v, err := r.substitute(s, view, restrict)
	if err == nil {
		err = r.guard.splice(v)
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

// substitute is §6.1 (with the substitution memo of §5.1) around the lookup
// of §7.2.
func (r *resolver) substitute(s *Subst, view *View, restrict *Rest) (Val, error) {
	if s.Undefined {
		return r.undefined(s)
	}
	if hit, ok := r.memo.getSubst(s); ok {
		if restrict == nil || restrict.Len() == 0 {
			return hit.result, nil
		}
		// The memoized result answers, unless the second descent must not
		// take it (J7) or it lacks the restricted path (§5.3).
		ho, isObj := hit.result.(Object)
		secondDescent := r.raw > 0 && keyedResult(hit.result)
		lacksPath := isObj && !HasPath(ho, restrict.Keys())
		if !secondDescent && !lacksPath {
			return hit.result, nil
		}
		// §5.3 presence: decided by a restricted resolution in the view that
		// produced the memoized result. While find descends again through a
		// kept stack, an object, a list or a kept stack never answers (§11
		// J7); a scalar or a value kept unresolved still does.
		view = hit.view
	}
	var rawKey rawSubstKey
	useRaw := r.raw > 0 && restrict != nil && restrict.Len() > 0
	if useRaw {
		// J7: computed earlier in a second descent, in this view
		rawKey = rawSubstKey{s.id, view.key, restrict.key()}
		if hit := r.memo.getRawSubst(rawKey); hit != nil {
			return hit, nil
		}
	}
	// §6.1: only document-slot mappings make a marker fresh (§3.5); a
	// substitution §5.5 created is marked by its root and path (J8).
	marker := activeKey{s.marker, view.slotKey}
	if r.active[marker] {
		return nil, &reEntry{kind: reMarker, marker: marker} // §6.2 (a)
	}
	if err := r.limits.lookup(s); err != nil {
		return nil, err
	}
	r.active[marker] = true
	mark := r.memo.mark()
	cycleBreak := false
	res, err := r.lookup(s, view, restrict, &mark)
	if err == nil && restrict == nil {
		err = r.limits.found(s, res)
	}
	if err != nil {
		var re *reEntry
		if !errors.As(err, &re) {
			r.leave(marker)
			return nil, err
		}
		// Work done since the frame's mark is abandoned (§5.4), whether this
		// frame catches the re-entry or passes it on.
		r.memo.rollback(mark)
		if re.closing == nil {
			re.closing = s
		}
		// §6.3, E23 rule 1: the re-entry goes out through the cycle's frames,
		// from the closing one, and the first optional one that is not a
		// self-reference answered by rule 0 gives MISSING. A self re-entry
		// (its own marker, no frame between) is caught by its own optional
		// frame, whether or not rule 0 answered it.
		own := re.kind == reMarker && re.marker == marker
		selfReentry := own && re.hops == 0
		if !s.Optional || (!selfReentry && rule0Answered(s, view)) {
			// The cycle ends at the frame that left the re-entered field:
			// case (a) the re-entered substitution's own frame, case (b) one
			// written in the entry the EMPTY stands under, else the outermost
			// frame. No member caught it: an error.
			if own || (re.empty != nil && re.empty.owned[s.id]) || len(r.active) == 1 {
				r.leave(marker)
				return nil, r.cycleError(re.closing)
			}
			re.hops++
			r.leave(marker)
			return nil, re
		}
		res = Missing
		cycleBreak = re.kind == reMarker
		if !selfReentry {
			r.limits.broke()
		}
	}
	r.leave(marker)
	if useRaw && (!IsMissing(res) || cycleBreak) {
		r.memo.putRawSubst(rawKey, res)
	}
	if restrict == nil || IsMissing(res) || IsResolved(res) {
		if stored, ok := r.memo.getSubst(s); ok { // first completed result wins
			if restrict == nil {
				return stored.result, nil
			}
			return res, nil
		}
		// MISSING is remembered only when it broke a cycle (§5.1).
		if !IsMissing(res) || cycleBreak {
			r.memo.putSubst(s, res, view)
		}
	}
	return res, nil
}

// lookup is §7.2 for an active frame. mark is moved past find's own memo
// writes (§5.4: what find memoized is kept if the leaf's resolution
// re-enters).
func (r *resolver) lookup(s *Subst, view *View, restrict *Rest, mark *int) (Val, error) {
	// §7.2 steps 1–2: the full path, then (only if not found) the path as
	// written in an included file. When both reach an EMPTY, the full path's
	// is the one §6.3 uses.
	slot, empty, err := r.find(s.Path, view, s)
	if err != nil {
		return nil, err
	}
	if slot == nil && s.PrefixLen > 0 {
		var empty2 *Empty
		slot, empty2, err = r.find(s.Path[s.PrefixLen:], view, s)
		if err != nil {
			return nil, err
		}
		if empty == nil {
			empty = empty2
		}
	}
	*mark = r.memo.mark()
	if slot == nil {
		if env := r.env.value(s); env != nil { // step 3
			return env, nil
		}
		if empty != nil {
			return nil, &reEntry{kind: reEmpty, empty: empty} // §6.2 (b)
		}
		return r.undefined(s) // step 4
	}
	// The leaf resolves under the caller's restriction (§3.3). Found means
	// present: a found leaf that is MISSING never falls back to the original
	// path or the environment (#123).
	res, err := r.valueOf(slot, view, restrict)
	if err != nil {
		return nil, err
	}
	if r.opts.AllowUnresolved && keptCarrying(res) {
		// §8.2 (Lightbend ConfigReference.java:113-118): a kept stack that
		// carries ignored fallbacks (§5.5) is not substituted: the
		// substitution stays itself.
		res = NewUnresolved(s, nil, nil)
	}
	if o, ok := res.(Object); ok {
		res = r.substitutedOf(o, s)
	}
	if IsMissing(res) && !s.Optional {
		if !r.opts.AllowUnresolved {
			return nil, r.undefinedError(s)
		}
		res = NewUnresolved(s, nil, nil)
	}
	return res, nil
}

// rule0Answered is §6.3: s is a self-reference answered by rule 0, which E23
// rule 1 never drops: the view maps a field whose path is s's own, an
// ancestor's or one inside it, to the non-EMPTY substitute below the very
// entry s is written in.
func rule0Answered(s *Subst, view *View) bool {
	for _, mp := range view.mappings() {
		m := len(s.Path)
		if len(mp.at) < m {
			m = len(mp.at)
		}
		if pathEq(s.Path[:m], mp.at[:m]) && !mp.sub.IsEmpty() && mp.sub.Owned()[s.id] {
			return true
		}
	}
	return false
}

// substitutedOf is §5.5, once per (value, substitution): a rebuilt merged
// leaf then has the same entries (§3.5).
func (r *resolver) substitutedOf(o Object, s *Subst) Object {
	if sub, ok := o.(*Substituted); ok {
		return sub // already rewritten (see Substituted)
	}
	k := [2]uint64{o.ID(), s.id}
	held := r.substituted[k]
	if held == nil {
		held = newSubstituted(o, s, s.Path)
		r.substituted[k] = held
	}
	return held
}

// undefined is §7.2 step 4: nothing found anywhere.
func (r *resolver) undefined(s *Subst) (Val, error) {
	if s.Optional {
		return Missing, nil
	}
	if s.ListSuffix && r.opts.LookupEnv != nil {
		base := strings.Join(s.Path, ".")
		return nil, &Error{Kind: KindUndefined, Path: base, Line: s.Line, Col: s.Col,
			Message: fmt.Sprintf("%srequired env-var list ${%s[]} has no %s_0 element in the environment", r.origin(), base, base)}
	}
	if r.opts.AllowUnresolved {
		return NewUnresolved(s, nil, nil), nil
	}
	return nil, r.undefinedError(s)
}

func (r *resolver) undefinedError(s *Subst) error {
	key := pathText(s.Path)
	if s.ListSuffix && r.opts.LookupEnv == nil {
		base := strings.Join(s.Path, ".")
		return &Error{Kind: KindUndefined, Path: base, Line: s.Line, Col: s.Col,
			Message: fmt.Sprintf("%srequired env-var list ${%s[]} cannot be resolved (UseSystemEnvironment=false)", r.origin(), base)}
	}
	return &Error{Kind: KindUndefined, Path: key, Line: s.Line, Col: s.Col,
		Message: r.origin() + "unresolved substitution"}
}

func (r *resolver) cycleError(s *Subst) error {
	return &Error{Kind: KindCycle, Path: pathText(s.Path), Line: s.Line, Col: s.Col,
		Message: r.origin() + "circular reference detected"}
}

// notResolved is §8.2 / J7: the lookup of s for requested met a value kept
// unresolved below an object before the prefix blocked (whose slot is
// slotPath) was decided. Path is the requested path, as in Lightbend's
// NotResolved.
func (r *resolver) notResolved(s *Subst, requested, blocked, slotPath Path) error {
	key := pathText(s.Path)
	if s.ListSuffix {
		key += "[]"
	}
	at := pathText(requested)
	where := ""
	if !pathEq(slotPath, blocked) {
		where = fmt.Sprintf(" (the value at %q)", pathText(slotPath))
	}
	why := fmt.Sprintf("its prefix %q%s may be held or hidden", pathText(blocked), where)
	if pathEq(blocked, requested) {
		why = "it" + where + " may be held or hidden"
	}
	q := ""
	if s.Optional {
		q = "?"
	}
	return &Error{Kind: KindNotResolved, Path: at, Line: s.Line, Col: s.Col,
		Message: fmt.Sprintf("%scannot resolve ${%s%s} at line %d: %q is not resolved, because %s by a value kept unresolved (allowUnresolved)",
			r.origin(), q, key, s.Line, at, why)}
}

// entriesOf is a walk's result as stack entries: a multi-entry result (a
// partial stack, or an unresolved one) gives its entries.
func entriesOf(v Val) []Val {
	switch x := v.(type) {
	case *Partial:
		return x.Stack
	case *Unresolved:
		if x.Stack != nil {
			return x.Stack
		}
	}
	return []Val{v}
}

// keyedResult is a memoized result that must not answer the second descent
// (§5.3, J7): an object, a multi-entry stack, or a list. A scalar or a value
// kept unresolved still answers.
func keyedResult(v Val) bool {
	switch x := v.(type) {
	case Object, *Partial, *Lst:
		return true
	case *Unresolved:
		return x.Stack != nil
	}
	return false
}

// keptUnresolvedPartial is §8.2: a partial stack with an object on top that
// keeps an unresolved value below it (a kept stack).
func keptUnresolvedPartial(v Val) bool {
	p, ok := v.(*Partial)
	if !ok {
		return false
	}
	if _, top := p.Stack[0].(Object); !top {
		return false
	}
	return hasUnresolved(p.Stack[1:])
}

// keptCarrying is §8.2: a kept stack (a multi-entry result with an entry kept
// unresolved) that carries ignored fallbacks (§5.5).
func keptCarrying(v Val) bool {
	if m, ok := v.(multi); ok {
		return StackKeeps(m) && StackCarries(m)
	}
	return false
}

// pendingObject is §8.2: a kept stack with an object on top that does not
// carry ignored fallbacks (Lightbend's ConfigDelayedMergeObject that its
// reference substitutes).
func pendingObject(u *Unresolved) bool {
	st := u.Stack
	if len(st) <= 1 {
		return false
	}
	if _, ok := st[0].(Object); !ok {
		return false
	}
	return !StackCarries(u)
}

// peekIgnores is §3.2 W2: key k of the merged value st (top first) ignores
// fallbacks: walking the entries from the top, an object entry has k with a
// stack that ignores fallbacks before an entry that is not an object.
func peekIgnores(st []Val, k string) bool {
	for _, layer := range st {
		o, ok := layer.(Object)
		if !ok {
			return false
		}
		if f := o.GetField(k); f != nil && StackIgnoresFallbacks(f.Stack.E()) {
			return true
		}
	}
	return false
}

// shadowed is §3.2 W2: e is a non-empty object every key of which merged
// already has with a stack that ignores fallbacks. merged is a single
// object, or a kept stack (§8.2) with an object on top, whose keys are
// judged by the peek. kept is the walk's own flag: an entry kept unresolved
// was folded, which is what makes merged a kept stack.
func shadowed(merged []Val, e Val, kept bool) bool {
	if _, ok := merged[0].(Object); !ok {
		return false
	}
	eo, ok := e.(Object)
	if !ok {
		return false
	}
	if len(merged) > 1 && !kept {
		return false
	}
	keys := eo.FieldKeys() // e is a document entry: a plain object
	if len(keys) == 0 {
		return false
	}
	for _, k := range keys {
		if !peekIgnores(merged, k) {
			return false
		}
	}
	return true
}

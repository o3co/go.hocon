// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

// The two ways values combine (resolution-model).
//
//   - fallback (§2.1) puts one stack on top of another. Repeated assignment,
//     dotted paths, includes, the stack walk (§3.2 W5), object concatenation
//     and withFallback (§8.3) all use it. While resolving, an object merge is
//     the lazy Overlay of §10.2; at parse time (and in withFallback) it is a
//     plain merged Obj.
//   - join / consolidate (§1.3) join the pieces of a value concatenation, at
//     parse time (§1.4) and when a concatenation resolves.
//
// They never mutate their inputs, and they keep slot identity wherever the
// spec says a slot is kept. The exceptions are the private slices of foldInto
// and the parse-time writes, write and MergeIncluded: the parser owns every
// object and stack it builds, so it applies fallback in place (§10.2 item 8).

import (
	"iter"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

func isPending(v Val) bool {
	switch v.(type) {
	case *Subst, *Concat, *Unresolved:
		return true
	}
	return false
}

// fallback is §2.1 fallback(top, existing): the first rule that matches.
//
// lim is the resolve's limits, nil outside one (at parse time, in
// withFallback). While resolving, an object merge is an Overlay (§10.2) whose
// merged keys are synthesized slots (§3.5). receiverFirst is the key
// order of withFallback (§8.3): the top's keys first at every level merged by
// the call. Otherwise the order is the parse-time document order (the
// existing keys first). existing nil is "nothing".
func fallback(top, existing []Val, lim *limits, receiverFirst bool) []Val {
	if existing == nil { // F1
		return top
	}
	if StackIgnoresFallbacks(top) { // F2: everything below is dropped, never evaluated
		return top
	}
	if len(top) > 1 { // F3
		return concatVals(top, existing)
	}
	t := top[0]
	if len(existing) > 1 || isPending(existing[0]) { // F4
		return concatVals([]Val{t}, existing)
	}
	e := existing[0]
	to, tObj := t.(Object)
	eo, eObj := e.(Object)
	if tObj && eObj { // F5
		if lim != nil {
			return []Val{newOverlay([]Object{to, eo}, nil, lim)}
		}
		return []Val{mergeObj(to, eo, receiverFirst)}
	}
	if tObj { // F6 (t is not flagged here: F2 caught that)
		if to.IsResolved() {
			return []Val{flagged(to)}
		}
		return concatVals([]Val{t}, existing)
	}
	return concatVals([]Val{t}, existing) // F7
}

func concatVals(a, b []Val) []Val {
	out := make([]Val, 0, len(a)+len(b))
	out = append(out, a...)
	return append(out, b...)
}

// flagged is t with the flag set (F6).
func flagged(t Object) Object {
	if ov, ok := t.(*Overlay); ok {
		f := true
		cp := newOverlay(ov.layerSlice(), &f, ov.lim)
		cp.chain = ov.chain // the same fields, the per-join merges (F6)
		return cp
	}
	if o, ok := t.(*Obj); ok {
		cp := NewObj(o.fields, true, o.frz)
		cp.final = o.final
		return cp
	}
	return newFlagged(t)
}

// foldInto is fallback(st, nxt) for a private slice st (§10.2): F3 / F4
// extend it in place, or leave it when that would take it past lim (§10.4).
func foldInto(st, nxt []Val, lim *limits) []Val {
	if StackIgnoresFallbacks(st) {
		return st
	}
	if len(st) > 1 || len(nxt) > 1 || isPending(nxt[0]) || isPending(st[0]) {
		if !lim.room(len(st), len(nxt)) {
			return st
		}
		return append(st, nxt...)
	}
	return append([]Val(nil), fallback(st, nxt, lim, false)...)
}

// foldEntries is the left fold m := [e0]; m := fallback(m, [e]) over entries
// (§4.2 substitute), extending m in place (§10.2). Entries are only read. An
// unresolved top entry merges with nothing (F3 / F4), so the fold is then
// entries up to the first that ignores fallbacks, as a part of the same slice:
// the look-backs of `a += 1` written n times share one stack's entries instead
// of holding n²/2.
func foldEntries(entries []Val, lim *limits) []Val {
	if isPending(entries[0]) {
		n := 1
		for n < len(entries) && !StackIgnoresFallbacks(entries[:n]) {
			n++
		}
		return entries[:n:n]
	}
	m := []Val{entries[0]}
	for _, v := range entries[1:] {
		if StackIgnoresFallbacks(m) { // F2: nothing below is kept
			break
		}
		if len(m) > 1 || isPending(m[0]) { // F3 / F4
			m = append(m, v)
		} else {
			m = append([]Val(nil), fallback(m, []Val{v}, lim, false)...)
		}
	}
	return m
}

// mergeObj is merge(t, e) at parse time or in withFallback: a key in both
// gets a new slot holding fallback(t.k, e.k); a key in one keeps that same
// slot, and so does a key whose top stack ignores fallbacks (F2 returns it
// unchanged). The flag is e's. The result is not frozen yet: the builder (or
// withFallback) freezes the finished tree.
func mergeObj(t, e Object, receiverFirst bool) *Obj {
	out := newFieldMap()
	first, second := e, t
	if receiverFirst {
		first, second = t, e
	}
	for _, k := range first.FieldKeys() {
		s := first.GetField(k)
		other := second.GetField(k)
		if other == nil {
			out.Set(k, s)
			continue
		}
		ts, es := other, s
		if receiverFirst {
			ts, es = s, other
		}
		st := fallback(ts.Stack.E(), es.Stack.E(), nil, receiverFirst)
		if sameSlice(st, ts.Stack.E()) {
			out.Set(k, ts)
		} else {
			out.Set(k, NewSlot(k, NewStack(st...), es.Path, false, nil))
		}
	}
	for _, k := range second.FieldKeys() {
		if out.Get(k) == nil {
			out.Set(k, second.GetField(k))
		}
	}
	return NewObj(out, e.Flag(), false)
}

// sameSlice reports whether a and b are the same slice (same backing array,
// same bounds): fallback returned its input unchanged.
func sameSlice(a, b []Val) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// keyList is an append-only key list shared by nested overlays (§10.2 item 6).
type keyList struct{ k []string }

// Overlay is the §10.2 lazy merge of objects built while resolving: layers,
// top first, merged with the §2.1 rules only on demand.
//
// GetField folds one key's stacks top-down and stops at the first stack that
// ignores fallbacks (F2). A key that one layer alone supplies keeps that
// layer's slot; any other key is a synthesized slot (§3.5). The key set and
// the field map are built only when the object is iterated. The flag is the
// bottom layer's (F5), unless set (F6).
type Overlay struct {
	id uint64
	// The layers as a deque, top first: front holds the layers pushed on top
	// (reversed: its last element is the top), back the rest in order.
	front, back []Object
	setFlag     *bool
	// chain is true for the overlay one concatenation's object joins build
	// (§1.3 rule 1, consolidate): its fields are folded join by join.
	chain  bool
	cache  map[string]*Slot
	keys   []string
	kref   *keyList
	krefN  int
	fields *FieldMap
	c      objCache
	lazy   int
	final  bool    // every layer is finished
	lim    *limits // the resolve's, which bounds what a field folds to (§10.4)
}

func newOverlay(layers []Object, flag *bool, lim *limits) *Overlay {
	o := &Overlay{id: nextID(), back: append([]Object(nil), layers...), setFlag: flag,
		cache: map[string]*Slot{}, final: true, lim: lim}
	for _, l := range layers {
		o.lazy = max(o.lazy, l.lazyDepth()+1)
		o.final = o.final && l.finished()
	}
	return o
}

func (o *Overlay) lazyDepth() int { return o.lazy }
func (o *Overlay) finished() bool { return o.final }

func (o *Overlay) ID() uint64   { return o.id }
func (o *Overlay) frozen() bool { return true }

// layerSlice is the layers, top first.
func (o *Overlay) layerSlice() []Object {
	out := make([]Object, 0, len(o.front)+len(o.back))
	for i := len(o.front) - 1; i >= 0; i-- {
		out = append(out, o.front[i])
	}
	return append(out, o.back...)
}

// layers iterates the layers, top first.
func (o *Overlay) layers(yield func(Object) bool) {
	for i := len(o.front) - 1; i >= 0; i-- {
		if !yield(o.front[i]) {
			return
		}
	}
	for _, l := range o.back {
		if !yield(l) {
			return
		}
	}
}

func (o *Overlay) bottom() Object {
	if len(o.back) > 0 {
		return o.back[len(o.back)-1]
	}
	return o.front[0]
}

func (o *Overlay) changed() {
	o.cache = map[string]*Slot{}
	o.fields = nil
	o.c.reset()
	o.keys = nil
	o.kref = nil
}

func (o *Overlay) Flag() bool {
	if o.setFlag != nil {
		return *o.setFlag
	}
	return o.bottom().Flag()
}

// appendLayer adds a bottom layer. Only while the walk that made this
// overlay still owns it (§3.2 W5: one overlay per walk).
func (o *Overlay) appendLayer(l Object) {
	o.back = append(o.back, l)
	o.added(l)
}

// pushTop adds a top layer. Only while the concatenation that made this
// overlay still owns it (consolidate).
func (o *Overlay) pushTop(l Object) {
	o.front = append(o.front, l)
	o.added(l)
}

func (o *Overlay) added(l Object) {
	o.lazy = max(o.lazy, l.lazyDepth()+1)
	o.final = o.final && l.finished()
	o.changed()
}

func (o *Overlay) GetField(k string) *Slot {
	if o.fields != nil {
		return o.fields.M[k]
	}
	if s, ok := o.cache[k]; ok {
		return s
	}
	var got *Slot
	if o.chain {
		// §1.3 rule 1, §10.2 item 1: the layers are the objects one
		// concatenation joined, top first, and each join folds the new object
		// over the result so far: the slots down to the first layer whose own
		// stack ignores fallbacks (F2), then folded bottom up, item 9's skip
		// judged against the joining object's own entries only.
		var found []*Slot
		for l := range o.layers {
			f := l.GetField(k)
			if f == nil {
				continue
			}
			found = append(found, f)
			if StackIgnoresFallbacks(f.Stack.E()) {
				break
			}
		}
		got = chainFold(k, found, o.lim)
	} else {
		fl := fold{lim: o.lim}
		for l := range o.layers {
			f := l.GetField(k)
			if f == nil {
				continue
			}
			if fl.add(f) {
				break
			}
		}
		got = fl.result(k)
	}
	o.cache[k] = got
	return got
}

// chainFold is a concatenation's overlay's fold of k from its slots, top
// first, down to the first whose stack ignores fallbacks: the joins bottom
// up, item 9's skip judged against the joining object's entries only.
func chainFold(k string, found []*Slot, lim *limits) *Slot {
	var got *Slot
	for i := len(found) - 1; i >= 0; i-- {
		f := found[i]
		if got == nil {
			got = f
			continue
		}
		fs := f.Stack.E()
		if !hasUnresolved(fs) {
			var mine entrySet
			mine.add(fs)
			if foldedAlready(got.Stack.E(), &mine) {
				got = f // §10.2 item 9: an inert value folded under itself
				continue
			}
		}
		below := got.Stack.E()
		if !lim.room(len(fs), len(below)) { // before fs is copied
			break
		}
		st := append(make([]Val, 0, len(fs)+len(below)), fs...)
		got = NewSlot(k, NewStack(foldInto(st, below, lim)...), f.Path, true, nil)
	}
	if got != nil && got != found[0] {
		lim.mergedField(got.Stack.Len())
	}
	return got
}

func hasUnresolved(st []Val) bool {
	for _, x := range st {
		if _, ok := x.(*Unresolved); ok {
			return true
		}
	}
	return false
}

// fold is one key's fold down an overlay's layers, top first (§2.1): a key
// that one layer alone supplies keeps that layer's slot; any other key is a
// synthesized slot (§3.5).
type fold struct {
	first *Slot
	st    []Val
	// §10.2 item 9: every entry folded so far, by identity, and whether a
	// value kept unresolved was met.
	seen  entrySet
	kept  bool
	owned bool
	lim   *limits
}

// add folds f (the next layer's slot) below what is folded so far. True
// once the folded stack ignores fallbacks (F2): nothing below it is kept, so
// no further layer is asked.
func (x *fold) add(f *Slot) bool {
	fs := f.Stack.E()
	if x.first == nil {
		x.first, x.st = f, fs
	} else if !x.kept && foldedAlready(fs, &x.seen) {
		// §10.2 item 9: a layer whose stack holds only inert entries already
		// in the fold adds nothing.
		return false
	} else {
		if !x.lim.room(len(x.st), len(fs)) { // before the first layer's stack is copied
			return true
		}
		if !x.owned {
			x.st, x.owned = append([]Val(nil), x.st...), true
		}
		x.st = foldInto(x.st, fs, x.lim)
	}
	x.kept = x.kept || hasUnresolved(fs)
	if !x.kept { // seen is not asked any more
		x.seen.add(fs)
	}
	return StackIgnoresFallbacks(x.st)
}

func (x *fold) result(k string) *Slot {
	if x.first == nil {
		return nil
	}
	if !x.owned {
		return x.first
	}
	x.lim.mergedField(len(x.st))
	return NewSlot(k, NewStack(x.st...), x.first.Path, true, nil)
}

// foldedAlready: every entry of st is inert and already in the fold, the same
// instance (§10.2 item 9).
func foldedAlready(st []Val, seen *entrySet) bool {
	for _, x := range st {
		if !seen.has(x) || !IsInert(x) {
			return false
		}
	}
	return true
}

// entrySet holds the entries folded so far, by identity: mostly one or two, so
// a map is made only for more.
type entrySet struct {
	few  []Val
	many map[uint64]Val
}

func (e *entrySet) add(vs []Val) {
	if e.many == nil && len(e.few)+len(vs) <= 8 {
		e.few = append(e.few, vs...)
		return
	}
	if e.many == nil {
		e.many = make(map[uint64]Val, len(e.few)+len(vs))
		for _, v := range e.few {
			e.many[v.ID()] = v
		}
	}
	for _, v := range vs {
		e.many[v.ID()] = v
	}
}

func (e *entrySet) has(v Val) bool {
	if e.many != nil {
		return e.many[v.ID()] == v
	}
	return slices.Contains(e.few, v)
}

// FieldKeys is bottom layer first, so existing keys keep their position (F5).
//
// §10.2 item 6: one walk through the layers, kept. A §5.5 wrapper is walked
// through to its base (it has exactly its base's keys), so no wrapper builds
// a field map; a layer met twice is walked once; a nested overlay whose keys
// are known is not walked again. A nested overlay walked first (nothing
// listed before it) leaves its keys as a prefix of this list.
func (o *Overlay) FieldKeys() []string {
	if o.keys != nil {
		return o.keys
	}
	if o.kref != nil {
		o.keys = append([]string(nil), o.kref.k[:o.krefN]...)
		return o.keys
	}
	out := &keyList{}
	seen := map[string]bool{}
	done := map[uint64]bool{}
	add := func(keys []string) {
		for _, k := range keys {
			if !seen[k] {
				seen[k] = true
				out.k = append(out.k, k)
			}
		}
	}
	var walk func(Object)
	walk = func(l Object) {
		l = inner(l)
		if done[l.ID()] {
			return
		}
		done[l.ID()] = true
		ov, isOv := l.(*Overlay)
		if !isOv {
			add(l.FieldKeys())
			return
		}
		if ov != o && (ov.keys != nil || ov.kref != nil) {
			add(ov.FieldKeys())
			return
		}
		first := len(out.k) == 0
		ls := ov.layerSlice()
		for i := len(ls) - 1; i >= 0; i-- {
			walk(ls[i])
		}
		if first && ov != o {
			ov.kref, ov.krefN = out, len(out.k)
		}
	}
	walk(o)
	if out.k == nil {
		out.k = []string{}
	}
	o.keys = out.k
	return o.keys
}

func (o *Overlay) NKeys() int { return len(o.FieldKeys()) }

func (o *Overlay) Fields() *FieldMap {
	if o.fields == nil {
		keys := o.FieldKeys()
		fm := &FieldMap{M: make(map[string]*Slot, len(keys))}
		for _, k := range keys {
			s := o.GetField(k)
			fm.Set(k, s)
		}
		o.fields = fm
	}
	return o.fields
}

// UnresolvedKeys (§10.2 item 5): a key resolved in every layer that has it is
// resolved in the merge, so only the keys some layer has unresolved are
// merged and looked at. A resolved layer has nothing to give, and a layer met
// twice is looked at once.
func (o *Overlay) UnresolvedKeys() iter.Seq[string] {
	return func(yield func(string) bool) {
		seen := map[string]bool{}
		met := map[uint64]bool{}
		for l := range o.layers {
			if met[l.ID()] || l.IsResolved() {
				continue
			}
			met[l.ID()] = true
			for k := range l.UnresolvedKeys() {
				if seen[k] {
					continue
				}
				seen[k] = true
				if s := o.GetField(k); s != nil && !FieldResolved(s) {
					if !yield(k) {
						return
					}
				}
			}
		}
	}
}

func (o *Overlay) IsResolved() bool {
	if o.c.res.get() == unknown {
		all := true
		for l := range o.layers {
			if !l.IsResolved() {
				all = false
				break
			}
		}
		o.c.res.set(triOf(all || !hasAny(o.UnresolvedKeys())))
	}
	return o.c.res.get() == yes
}

func (o *Overlay) Carries() bool {
	if o.c.car.get() == unknown {
		o.c.car.set(triOf(o.Flag() || hasAny(o.Carrying())))
	}
	return o.c.car.get() == yes
}

// Carrying (§10.2 item 7), without a field map. A key that only the widest
// layer holds keeps that layer's slot, so it carries exactly when it carries
// there; the candidates are that layer's carrying keys and every key of the
// other layers. Once per overlay.
func (o *Overlay) Carrying() iter.Seq[string] {
	out, ok := o.c.carl.get()
	if !ok {
		var widest Object
		for l := range o.layers {
			if widest == nil || l.NKeys() > widest.NKeys() {
				widest = l
			}
		}
		var cand []string
		seen := map[string]bool{}
		for l := range o.layers {
			var keys []string
			if l == widest {
				for k := range l.Carrying() {
					keys = append(keys, k)
				}
			} else {
				keys = l.FieldKeys()
			}
			for _, k := range keys {
				if !seen[k] {
					seen[k] = true
					cand = append(cand, k)
				}
			}
		}
		for _, k := range cand {
			if s := o.GetField(k); s != nil && CarriesStack(s.Stack.E()) {
				out = append(out, k)
			}
		}
		o.c.carl.set(out)
	}
	return slices.Values(out)
}

func (o *Overlay) knownInert() tri { return o.c.inert.get() }
func (o *Overlay) setInert(b bool) { o.c.inert.set(triOf(b)) }
func (o *Overlay) Inert() bool     { return objectInert(o) }

// MergeIncluded is §2.2 include: each key of the included root, in its
// order, goes on top of the including object's stack for that key; new keys
// are appended.
func MergeIncluded(obj *Obj, included Object, path Path) {
	for _, k := range included.FieldKeys() {
		write(obj, k, included.GetField(k).Stack.E(), path)
	}
}

// write is §2.2 at parse time: stack(k) := fallback(top, stack(k)) in obj,
// the object being built at path, without copying (§10.2 item 8). The rules
// are fallback's, and so is the result.
//
//   - F3 / F4 (and F6 with an unresolved object, F7) put top on top of the
//     existing stack in place.
//   - F5 merges the new object into the existing one, key by key, through
//     this same function.
//
// Only what the parser built is written in place: an object that is not the
// parser's (frozen: an included file's tree, a .properties value) is copied
// once, shallowly, before a write merges into it.
func write(obj *Obj, k string, top []Val, path Path) {
	ex := obj.fields.Get(k)
	if ex == nil {
		obj.fields.Set(k, NewSlot(k, NewStack(top...), joinPath(path, k), false, nil))
		return
	}
	st := ex.Stack
	if StackIgnoresFallbacks(top) { // F2: everything below is dropped
		ex.Stack = NewStack(top...)
		return
	}
	if len(top) > 1 || st.Len() > 1 || isPending(st.Top()) { // F3 / F4
		pushOnTop(ex, top)
		return
	}
	t, e := top[0], st.Top()
	to, tObj := t.(Object)
	eo, eObj := e.(*Obj)
	if tObj && eObj { // F5, into e
		if eo.frz { // not the parser's: copied once
			cp := newFieldMap()
			for _, kk := range eo.fields.Keys {
				s := eo.fields.M[kk]
				// Its own stacks too: pushOnTop writes one in place.
				cp.Set(kk, NewSlot(kk, NewStack(s.Stack.E()...), s.Path, s.Synth, nil))
			}
			eo = NewObj(cp, eo.flag, false)
			ex.Stack = NewStack(eo)
		}
		for _, kk := range to.FieldKeys() {
			write(eo, kk, to.GetField(kk).Stack.E(), ex.Path)
		}
		return
	}
	if _, isLazyObj := e.(Object); tObj && isLazyObj {
		// F5 with an existing lazy object: never the parser's, merged as a copy.
		ex.Stack = NewStack(fallback(top, st.E(), nil, false)...)
		return
	}
	if tObj && to.IsResolved() { // F6
		ex.Stack = NewStack(flagged(to))
		return
	}
	pushOnTop(ex, top) // F6 with an unresolved object, F7
}

// pushOnTop puts top (top first) on top of slot's stack, in place. A stack
// the parser did not make (an included file's) is copied the first time.
func pushOnTop(slot *Slot, top []Val) {
	slot.Stack.pushTop(top)
}

// §1.3 join

// isWhitespace is Lightbend's ConfigImplUtil.isWhitespace (§1.3, the 29 code
// points): Java's Character.isWhitespace, plus U+00A0, U+2007, U+202F and
// U+FEFF.
func isWhitespace(c rune) bool {
	switch c {
	case '\t', '\n', '\v', '\f', '\r', 0x1c, 0x1d, 0x1e, 0x1f, 0xfeff:
		return true
	}
	return unicode.In(c, unicode.Zs, unicode.Zl, unicode.Zp)
}

// isWhitespaceString: an unquoted string of whitespace only, what §1.3 rule
// 3 drops after a list or an object.
func isWhitespaceString(v Val) bool {
	s, ok := v.(*Scalar)
	if !ok || !s.IsUnquotedString() {
		return false
	}
	for _, c := range s.Raw {
		if !isWhitespace(c) {
			return false
		}
	}
	return true
}

// IndexKey parses an S15 index key: a canonical non-negative decimal integer
// of ASCII digits within Java's int range (§1.3 rule 0; E2-E4: no 00, +1 or
// -0).
func IndexKey(k string) (int, bool) {
	if k == "" || len(k) > 10 {
		return 0, false
	}
	if len(k) > 1 && k[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(k, 10, 64)
	if err != nil || n > 2147483647 {
		return 0, false
	}
	return int(n), true
}

// indexKeyWithStack reports whether an index key of o has several assignments
// left (`{ 0 = 1, 0 = ${?x} }`). While parsing, a list item cannot hold them
// (the reference model refuses the case), so such an object waits as its own
// piece and converts once resolved; an object next to it merges with it first.
func indexKeyWithStack(o Object) bool {
	for _, k := range o.FieldKeys() {
		if _, ok := IndexKey(k); ok && o.GetField(k).Stack.Len() > 1 {
			return true
		}
	}
	return false
}

// numericObjToList is the S15.3–S15.5 numeric-key conversion of an object:
// the values of the index keys, in key order. nil
// when no key is eligible (an empty object included). Under allowUnresolved
// a value may be kept unresolved (§8.2); it stays so as the item, and a field
// that kept several entries becomes one unresolved item holding them.
func numericObjToList(o Object, built bool) *Lst {
	type kv struct {
		n int
		v Val
	}
	var eligible []kv
	for _, k := range o.FieldKeys() {
		n, ok := IndexKey(k)
		if !ok {
			continue
		}
		st := o.GetField(k).Stack.E()
		var item Val
		if len(st) == 1 {
			item = st[0]
		} else {
			var top Val
			for _, x := range st {
				if u, ok := x.(*Unresolved); ok {
					top = u.Value
					break
				}
			}
			item = NewUnresolved(top, nil, append([]Val(nil), st...))
		}
		eligible = append(eligible, kv{n, item})
	}
	if len(eligible) == 0 {
		return nil
	}
	sort.SliceStable(eligible, func(i, j int) bool { return eligible[i].n < eligible[j].n })
	items := make([]Val, len(eligible))
	for i, e := range eligible {
		items[i] = e.v
	}
	l := NewLst(items, built)
	l.final = built && allFinished(items)
	return l
}

// kindName is a value's type in a join error, as go.hocon names it.
func kindName(v Val) string {
	switch x := v.(type) {
	case Object:
		return "object"
	case *Lst:
		return "array"
	case *Scalar:
		switch x.Type {
		case ScalarNull:
			return "null"
		case ScalarBoolean:
			return "boolean"
		case ScalarNumber:
			return "number"
		}
		return "string"
	}
	return "scalar"
}

// JoinError is a §1.3 join that fails: a WrongType error (rule 0 or rule 4).
type JoinError struct {
	Message   string
	Line, Col int
}

func (e *JoinError) Error() string { return e.Message }

func stringConcatError(l, r Val, line, col int) *JoinError {
	return &JoinError{"cannot concatenate " + kindName(l) + " with " + kindName(r) +
		": arrays and objects may not appear in string value concatenation (spec L373)", line, col}
}

func sameKindError(l, r Val, line, col int) *JoinError {
	return &JoinError{"cannot concatenate " + kindName(l) + " with " + kindName(r) +
		": value concatenation requires same-kind operands (spec L385)", line, col}
}

// join is §1.3: join the last built piece with right, in place.
//
// lim is nil for the parse-time consolidation of §1.4. A side that is
// still a substitution is then left as a separate piece, and the
// concatenation joins it once resolved; when resolving, a value kept
// unresolved (§8.2) is. An object or a list that merely holds one is joined
// as any other (rule 0 first), so an object without an index key next to
// a list is a type error under allowUnresolved too (dr49).
func join(builder []Val, right Val, lim *limits, line, col int) ([]Val, error) {
	atParse := lim == nil
	left := builder[len(builder)-1]
	if isPending(left) || isPending(right) {
		return append(builder, right), nil // not joinable yet: kept as its own piece
	}
	lo, lObj := left.(Object)
	ro, rObj := right.(Object)
	ll, lLst := left.(*Lst)
	rl, rLst := right.(*Lst)
	// Rule 0: an object next to a list is first converted to a list.
	if lObj && rLst {
		if atParse && indexKeyWithStack(lo) {
			return append(builder, right), nil
		}
		conv := numericObjToList(lo, !atParse)
		if conv == nil {
			return nil, sameKindError(left, right, line, col)
		}
		if !atParse {
			conv.grown = &grownItems{items: conv.Items} // only this join has it: extended, not copied
		}
		left, ll, lLst, lObj = conv, conv, true, false
	} else if lLst && rObj {
		if atParse && indexKeyWithStack(ro) {
			return append(builder, right), nil
		}
		conv := numericObjToList(ro, !atParse)
		if conv == nil {
			return nil, sameKindError(left, right, line, col)
		}
		right, rl, rLst, rObj = conv, conv, true, false
	}
	if lObj && rObj && atParse && len(builder) > 1 && !isPending(builder[len(builder)-2]) {
		// left waits to be converted (rule 0), as does any object before it:
		// right will meet a list too, so it does not merge into left.
		if indexKeyWithStack(ro) {
			return append(builder, right), nil
		}
		conv := numericObjToList(ro, false)
		if conv == nil {
			return nil, sameKindError(builder[len(builder)-2], right, line, col)
		}
		return append(builder, conv), nil
	}
	if lObj && rObj { // rule 1: the right piece on top
		st := fallback([]Val{right}, []Val{left}, lim, false)
		builder[len(builder)-1] = st[0]
		return builder, nil
	}
	if lLst && rLst { // rule 2
		builder[len(builder)-1] = joinLists(ll, rl, !atParse)
		return builder, nil
	}
	// Rule 3: only unquoted whitespace after a list or an object is dropped.
	if (lLst || lObj) && isWhitespaceString(right) {
		return builder, nil
	}
	// Rule 4: a list or an object does not join with a text. Two texts do not
	// get here: consolidate joins them (joinedText).
	return nil, stringConcatError(left, right, line, col)
}

// consolidate is §1.3 / §1.4: join pieces left to right (nested
// concatenations are flattened first). One value remains unless a piece is
// still unresolved. lim is the resolve's limits, nil at parse time.
func consolidate(pieces []Val, lim *limits, line, col int) ([]Val, error) {
	var out []Val
	var own *Overlay // an overlay this call made (resolve time)
	pieces = flattened(pieces)
	for i := 0; i < len(pieces); i++ {
		q := pieces[i]
		if len(out) == 0 || isPending(out[len(out)-1]) {
			// Rule 4 for a whole run of scalars: one new text, not one per piece.
			n := 0
			q, n = joinedText(pieces[i:])
			i += n - 1
			out = append(out, q)
			continue
		}
		if qo, ok := q.(Object); ok && own != nil && out[len(out)-1] == Val(own) && !qo.Flag() {
			// Rule 1 again on an overlay this call built: put the right
			// piece on top of the same overlay instead of nesting one
			// overlay per piece (§10.2).
			own.pushTop(qo)
			continue
		}
		left := out[len(out)-1]
		var err error
		out, err = join(out, q, lim, line, col)
		if err != nil {
			return nil, err
		}
		made := out[len(out)-1]
		if made != left { // unchanged (whitespace dropped): still ours
			fresh := made != q
			own = nil
			if ov, ok := made.(*Overlay); ok && lim != nil && fresh {
				own = ov
				own.chain = true
			}
		}
	}
	return out, nil
}

// flattened is pieces with the pieces of each Concat in its place.
func flattened(pieces []Val) []Val {
	isConcat := func(p Val) bool { _, ok := p.(*Concat); return ok }
	if !slices.ContainsFunc(pieces, isConcat) {
		return pieces
	}
	var out []Val
	for _, p := range pieces {
		if c, ok := p.(*Concat); ok {
			out = append(out, c.Pieces...)
		} else {
			out = append(out, p)
		}
	}
	return out
}

// joinedText is the scalars that pieces starts with as one text, and how many
// they are. With fewer than two it is the first piece as it is.
func joinedText(pieces []Val) (Val, int) {
	n, size := 0, 0
	for _, p := range pieces {
		s, ok := p.(*Scalar)
		if !ok {
			break
		}
		n++
		size += len(s.Raw)
	}
	if n < 2 {
		return pieces[0], 1
	}
	var text strings.Builder
	text.Grow(size)
	for _, p := range pieces[:n] {
		text.WriteString(p.(*Scalar).Raw)
	}
	return NewScalar(text.String(), ScalarString, true), n
}

// joinObjects is consolidate at parse time for the concatenation at path when
// it is objects that merge (and the whitespace rule 3 drops), or nil when it is
// not.
// Each piece is written into one object, so N pieces join in O(N).
func joinObjects(pieces []Val, path Path) Object {
	for i, p := range pieces {
		o, ok := p.(Object)
		if ok && o.Flag() || !ok && (i == 0 || !isWhitespaceString(p)) {
			return nil
		}
	}
	out := NewObj(nil, false, false)
	for _, p := range pieces {
		o, ok := p.(Object)
		if !ok {
			continue
		}
		for _, k := range o.FieldKeys() {
			write(out, k, o.GetField(k).Stack.E(), path)
		}
	}
	return out
}

// WithFallback is §8.3 withFallback: the receiver's root on top of the
// fallback's, by the §2.1 rules, with the receiver's keys first at every
// merged level (§11 J4). The result is frozen.
func WithFallback(receiver, fb Object) Object {
	m := fallback([]Val{receiver}, []Val{fb}, nil, true)
	out := m[0].(Object)
	Freeze(out)
	return out
}

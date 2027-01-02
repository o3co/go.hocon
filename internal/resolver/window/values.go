// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// Package window is go.hocon's resolver: the o3co resolution model of
// xx.hocon docs/resolution-model.md (the #67 window), behind the
// internal/resolver boundary. Its vocabulary (values, slots, stacks, views,
// memos) stays inside it; internal/resolver translates to and from the public
// value types.
//
// The values of the model (§1):
//
//   - Scalar, Lst, Object (Obj and the lazy objects built while resolving:
//     Patch, Overlay, Substituted), Subst, Concat are the five value kinds of
//     §1.1.
//   - A Slot is the pair (object, key) that holds a Stack: every assignment of
//     the key that was not dropped, top (latest) first. A stack never contains
//     a stack.
//   - Partial is a multi-entry merged value, made only by a walk under a
//     restriction (§3.4).
//   - Unresolved is what stays unresolved under allowUnresolved (§8.2).
//   - Missing is "no value".
//
// Identity matters: a Subst occurrence, a Concat, a Slot and a Stack are
// memoized by instance (§5), and a document Subst is marked by instance
// (§6.1). Every value has a serial id, which memo keys use; nothing compares
// values structurally.
package window

import (
	"iter"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
)

var serial atomic.Uint64

func nextID() uint64 { return serial.Add(1) }

// Val is a value of the model.
type Val interface {
	ID() uint64
}

// Path is a key path from the document root.
type Path []string

// pathKey is a path as a map key: each segment after its length, since a
// quoted key may hold any character.
func pathKey(p Path) string {
	var b strings.Builder
	for _, k := range p {
		b.WriteString(strconv.Itoa(len(k)))
		b.WriteByte(':')
		b.WriteString(k)
	}
	return b.String()
}

func pathEq(a, b Path) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// hasPrefix reports whether p starts with prefix.
func hasPrefix(p, prefix Path) bool {
	if len(p) < len(prefix) {
		return false
	}
	for i := range prefix {
		if p[i] != prefix[i] {
			return false
		}
	}
	return true
}

func joinPath(p Path, more ...string) Path {
	out := make(Path, 0, len(p)+len(more))
	out = append(out, p...)
	return append(out, more...)
}

// ScalarType is the kind of a scalar.
type ScalarType int

const (
	ScalarString ScalarType = iota
	ScalarNumber
	ScalarBoolean
	ScalarNull
)

// Scalar is a string, number, boolean or null. Raw is the source text (or the
// joined text of a concatenation). Quoted records whether a string was
// written quoted: only an unquoted whitespace string after a list or an
// object is dropped by a concatenation (§1.3 rule 3).
type Scalar struct {
	id     uint64
	Raw    string
	Type   ScalarType
	Quoted bool
}

// NewScalar is a new scalar.
func NewScalar(raw string, t ScalarType, quoted bool) *Scalar {
	return &Scalar{id: nextID(), Raw: raw, Type: t, Quoted: quoted}
}

func (s *Scalar) ID() uint64 { return s.id }

// IsUnquotedString reports an unquoted string.
func (s *Scalar) IsUnquotedString() bool { return s.Type == ScalarString && !s.Quoted }

// Lst is a list. Each item is one value; items are not stacks. Built is true
// for a list made while resolving (§10.2 item 9: such a list is inert only
// when it is resolved), false for one written in the document.
type Lst struct {
	id    uint64
	Items []Val
	Built bool
	// grown is, for a list a join built, the array its items are a prefix of
	// (joinLists); nil otherwise.
	grown *grownItems
	// res caches IsResolved: a list's items never change once it is made.
	res   triCell
	frz   bool // Freeze has been through the items
	final bool // finished(items)
	of    *Lst // the list it is a copy of (copiedList), or nil
}

// NewLst is a new list.
func NewLst(items []Val, built bool) *Lst { return &Lst{id: nextID(), Items: items, Built: built} }

func (l *Lst) ID() uint64 { return l.id }

// Source is the list l is a copy of, or l: both have the same items.
func (l *Lst) Source() *Lst {
	if l.of != nil {
		return l.of
	}
	return l
}

// grownItems is an append-only array that the lists of a chain of joins
// share: each is a prefix of it.
type grownItems struct{ items []Val }

// joinLists is a list join (§1.3 rule 2), built when resolving. `a += v` written N
// times joins each value to the list so far, and every list of the chain stays
// in the memo, so copying the left list at each join would theoretically keep
// O(N²) items. A left list that ends where its array ends is extended in that
// array instead: O(N) items for the chain. Its own items are never changed.
func joinLists(l, r *Lst, built bool) *Lst {
	g := l.grown
	if g == nil || len(g.items) != len(l.Items) {
		g = &grownItems{items: append(make([]Val, 0, len(l.Items)+len(r.Items)), l.Items...)}
	}
	g.items = append(g.items, r.Items...)
	out := NewLst(g.items[:len(g.items):len(g.items)], built)
	out.grown = g
	out.final = l.final && r.final
	if built {
		// Resolved exactly when both are; asked here, where both answers are
		// kept, instead of walking the joined items.
		out.res.set(triOf(IsResolved(l) && IsResolved(r)))
	}
	return out
}

// Stack is a stack: entries top first. It has an identity (memo keys use it,
// §5.3) and grows on top in place at parse time (§10.2 item 8) without
// copying: the live entries are a suffix of a buffer with room at its front.
type Stack struct {
	id  uint64
	buf []Val
	off int
}

// NewStack is a stack of the given entries, top first. The slice is owned by
// the stack from then on.
func NewStack(entries ...Val) *Stack {
	return &Stack{id: nextID(), buf: entries}
}

// E is the entries, top first. The caller must not change them.
func (s *Stack) E() []Val { return s.buf[s.off:] }

// Len is the number of entries.
func (s *Stack) Len() int { return len(s.buf) - s.off }

// Top is the top entry.
func (s *Stack) Top() Val { return s.buf[s.off] }

// Last is the bottom entry.
func (s *Stack) Last() Val { return s.buf[len(s.buf)-1] }

// ID is the stack's identity.
func (s *Stack) ID() uint64 { return s.id }

// pushTop puts top (top first) on top of the stack, in place. Only the
// parser does this, on stacks it owns (§10.2 item 8); the first push copies
// the entries into a buffer with room at its front, so a shared stack (an
// included file's) is never changed.
func (s *Stack) pushTop(top []Val) {
	n := len(top)
	if s.off < n {
		live := s.E()
		room := len(live) + n
		if room < 4 {
			room = 4
		}
		buf := make([]Val, room+n+len(live))
		off := len(buf) - len(live)
		copy(buf[off:], live)
		s.buf, s.off = buf, off
	}
	s.off -= n
	copy(s.buf[s.off:], top)
}

// Slot is the pair (object, key) holding a stack (§1.1).
//
// Path is the key's full path from the document root. Synth is true for a
// slot created while resolving (§3.5, a merged leaf): a view maps it by its
// path and its entries (content), not by identity. Origin is the slot this
// slot stands for: itself, or the slot whose view-mapped stack it carries
// through a restricted lookup (§3.4), or that a §5.5 rewrite derives from. A
// derived slot keeps Synth: an alias of a merged leaf is that merged leaf,
// never a document slot (§10.1). A view maps a document slot through its
// origin.
type Slot struct {
	id      uint64
	Key     string
	Stack   *Stack
	Path    Path
	Synth   bool
	Origin  *Slot
	content string
}

// NewSlot is a new slot. origin nil means the slot itself.
func NewSlot(key string, st *Stack, path Path, synth bool, origin *Slot) *Slot {
	s := &Slot{id: nextID(), Key: key, Stack: st, Path: path, Synth: synth}
	if origin == nil {
		s.Origin = s
	} else {
		s.Origin = origin
	}
	return s
}

func (s *Slot) ID() uint64 { return s.id }

// Content is a merged leaf's identity besides its path (§3.5): the entry
// instances it is built from. A slot derived from another (an alias of §3.4,
// a §5.5 rewrite) answers with its origin's, so it has the same identity.
// Only asked for while resolving, when stacks no longer change.
func (s *Slot) Content() string {
	if s.Origin != s {
		return s.Origin.Content()
	}
	if s.content == "" {
		s.content = entryIDs(s.Stack.E())
	}
	return s.content
}

func entryIDs(es []Val) string {
	var b strings.Builder
	b.WriteByte('#')
	for _, e := range es {
		b.WriteString(strconv.FormatUint(e.ID(), 36))
		b.WriteByte(',')
	}
	return b.String()
}

// tri is an answer not computed yet, or computed.
type tri int8

const (
	unknown tri = iota
	yes
	no
)

func triOf(b bool) tri {
	if b {
		return yes
	}
	return no
}

// Object is an object: Obj (written in the document or built by a merge at
// parse time) or a lazy object built while resolving (Patch, Overlay,
// Substituted). Objects built while resolving compute a field only when it
// is asked for, and the full field map only when the object is iterated
// (§10.2).
type Object interface {
	Val
	// Flag is ignoresFallbacks (§1.2), set only by the F6 rule of §2.1.
	Flag() bool
	// Fields is the full field map; a lazy object builds it on first use.
	Fields() *FieldMap
	// GetField is one key's slot, or nil.
	GetField(k string) *Slot
	// FieldKeys is the keys in order. The caller must not change the slice:
	// a lazy object hands out the one it keeps (§10.2 item 6).
	FieldKeys() []string
	// NKeys is the number of keys, without listing them (§10.2 item 7).
	NKeys() int
	// IsResolved: every field holds one resolved entry (§1.2).
	IsResolved() bool
	// UnresolvedKeys are the keys whose field is not a single resolved
	// value (§10.2 item 5).
	UnresolvedKeys() iter.Seq[string]
	// Carries: flagged, or a child stack carries ignored fallbacks (§5.5).
	Carries() bool
	// Carrying are the keys whose stack carries ignored fallbacks (§5.5).
	Carrying() iter.Seq[string]
	// Inert: every entry of every field is inert (§10.2 item 9).
	Inert() bool

	// finished: the result of an unrestricted resolve, and made of nothing else
	// (§10.2 item 11). If it is resolved too, resolving it again only copies it,
	// in every view. A restricted object is never finished: the field a lookup
	// put in stands for the document's, which a view may map. Known when the
	// object is made, as layers can nest without end.
	finished() bool
	knownInert() tri
	// lazyDepth is how many lazy objects an accessor reads through below
	// this one (guard): 0 for a plain object.
	lazyDepth() int
	setInert(bool)
	frozen() bool
}

// FieldMap is an insertion-ordered map from key to slot.
type FieldMap struct {
	Keys []string
	M    map[string]*Slot
}

func newFieldMap() *FieldMap { return &FieldMap{M: map[string]*Slot{}} }

// Get is the slot of k, or nil.
func (f *FieldMap) Get(k string) *Slot { return f.M[k] }

// Set adds or replaces k, keeping a replaced key's position.
func (f *FieldMap) Set(k string, s *Slot) {
	if _, ok := f.M[k]; !ok {
		f.Keys = append(f.Keys, k)
	}
	f.M[k] = s
}

// Len is the number of keys.
func (f *FieldMap) Len() int { return len(f.Keys) }

// triCell and keysCell hold an answer computed once. They are atomic because
// a document's tree is shared: a Config may be resolved, or used as a
// fallback, by several goroutines at once, and each then asks the same frozen
// objects and lists. Two that ask first both compute the same answer.
type triCell struct{ v atomic.Int32 }

func (c *triCell) get() tri  { return tri(c.v.Load()) }
func (c *triCell) set(t tri) { c.v.Store(int32(t)) }

type keysCell struct{ v atomic.Pointer[[]string] }

func (c *keysCell) get() (keys []string, ok bool) {
	if p := c.v.Load(); p != nil {
		return *p, true
	}
	return nil, false
}

func (c *keysCell) set(keys []string) { c.v.Store(&keys) }

// objCache holds what an object computes once, when it is frozen (§10.2).
type objCache struct {
	res, car, inert triCell
	unres, carl     keysCell
}

func (c *objCache) reset() {
	c.res.set(unknown)
	c.car.set(unknown)
	c.inert.set(unknown)
	c.unres.v.Store(nil)
	c.carl.v.Store(nil)
}

// Obj is a plain object: an insertion-ordered map from key to Slot. Flag is
// ignoresFallbacks (§1.2), set only by the F6 rule of §2.1.
//
// A frozen object never changes again, so "resolved" and "carries ignored
// fallbacks" are computed once (§10.2). The structure builder makes its
// objects unfrozen and freezes the tree when it is done (Freeze); everything
// made while resolving is frozen from the start.
type Obj struct {
	id     uint64
	fields *FieldMap
	flag   bool
	frz    bool
	final  bool // see finished
	c      objCache
}

// NewObj is a new plain object over fields (nil for none).
func NewObj(fields *FieldMap, flag, frozen bool) *Obj {
	if fields == nil {
		fields = newFieldMap()
	}
	return &Obj{id: nextID(), fields: fields, flag: flag, frz: frozen}
}

func (o *Obj) finished() bool { return o.final }

// allFinished: every value is a scalar, or a list or an object that is finished.
func allFinished(vs []Val) bool {
	for _, v := range vs {
		switch x := v.(type) {
		case *Scalar:
		case *Lst:
			if !x.final {
				return false
			}
		case Object:
			if !x.finished() {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (o *Obj) ID() uint64              { return o.id }
func (o *Obj) Flag() bool              { return o.flag }
func (o *Obj) Fields() *FieldMap       { return o.fields }
func (o *Obj) GetField(k string) *Slot { return o.fields.M[k] }
func (o *Obj) FieldKeys() []string     { return o.fields.Keys }
func (o *Obj) NKeys() int              { return len(o.fields.Keys) }
func (o *Obj) frozen() bool            { return o.frz }

func (o *Obj) IsResolved() bool {
	res := o.c.res.get()
	if res == unknown || !o.frz {
		res = triOf(resolvedTree(o))
		o.c.res.set(res)
	}
	return res == yes
}

// keysWhere is the keys whose slot answers yes, kept in cell once the object
// is frozen.
func (o *Obj) keysWhere(cell *keysCell, test func(*Slot) bool) []string {
	if keys, ok := cell.get(); ok && o.frz {
		return keys
	}
	var keys []string
	for _, k := range o.fields.Keys {
		if test(o.fields.M[k]) {
			keys = append(keys, k)
		}
	}
	cell.set(keys)
	return keys
}

func (o *Obj) UnresolvedKeys() iter.Seq[string] {
	return slices.Values(o.keysWhere(&o.c.unres, func(s *Slot) bool { return !FieldResolved(s) }))
}

func (o *Obj) Carries() bool {
	car := o.c.car.get()
	if car == unknown || !o.frz {
		car = triOf(o.flag || hasAny(o.Carrying()))
		o.c.car.set(car)
	}
	return car == yes
}

func (o *Obj) Carrying() iter.Seq[string] {
	return slices.Values(o.keysWhere(&o.c.carl, func(s *Slot) bool { return CarriesStack(s.Stack.E()) }))
}

func (o *Obj) lazyDepth() int { return 0 }

func (o *Obj) knownInert() tri {
	if o.frz {
		return o.c.inert.get()
	}
	return unknown
}

func (o *Obj) setInert(b bool) {
	if o.frz {
		o.c.inert.set(triOf(b))
	}
}

func (o *Obj) Inert() bool { return objectInert(o) }

func hasAny(seq iter.Seq[string]) bool {
	for range seq {
		return true
	}
	return false
}

// objectInert is Object.Inert for every object kind (§10.2 item 9): every
// entry of every field is inert. Walked without recursion, so a deeply
// nested value does not grow the goroutine stack here; an answer is kept
// once the object is frozen.
func objectInert(self Object) bool {
	if k := self.knownInert(); k != unknown {
		return k == yes
	}
	type frame struct {
		o       Object
		entries []Val
		next    int
		waited  Object
	}
	entriesOf := func(o Object) []Val {
		var out []Val
		for _, k := range o.FieldKeys() {
			if s := o.GetField(k); s != nil {
				out = append(out, s.Stack.E()...)
			}
		}
		return out
	}
	done := map[uint64]bool{}
	frames := []*frame{{o: self, entries: entriesOf(self)}}
	verdict := true
	for len(frames) > 0 {
		f := frames[len(frames)-1]
		frames = frames[:len(frames)-1]
		ok := true
		if f.waited != nil {
			ok = done[f.waited.ID()]
			f.waited = nil
		}
		var descend Object
		if ok {
			for f.next < len(f.entries) {
				e := f.entries[f.next]
				f.next++
				if eo, isObj := e.(Object); isObj {
					sub := eo.knownInert()
					if sub == unknown {
						if d, seen := done[eo.ID()]; seen {
							sub = triOf(d)
						}
					}
					if sub == unknown {
						descend = eo
						break
					}
					if sub == no {
						ok = false
						break
					}
				} else if !IsInert(e) {
					ok = false
					break
				}
			}
		}
		if descend != nil {
			f.waited = descend
			frames = append(frames, f, &frame{o: descend, entries: entriesOf(descend)})
			continue
		}
		done[f.o.ID()] = ok
		f.o.setInert(ok)
		verdict = ok
	}
	return verdict
}

// Patch is a §3.4 restricted object: Base with one key replaced (Field) or
// removed (Field nil), without copying the other keys (§10.2).
type Patch struct {
	id     uint64
	Base   Object
	Key    string
	Field  *Slot
	fields *FieldMap
	keys   []string
	c      objCache
	lazy   int
}

// NewPatch is a new patch.
func NewPatch(base Object, key string, field *Slot) *Patch {
	return &Patch{id: nextID(), Base: base, Key: key, Field: field, lazy: base.lazyDepth() + 1}
}

func (p *Patch) lazyDepth() int { return p.lazy }
func (p *Patch) finished() bool { return false }

func (p *Patch) ID() uint64   { return p.id }
func (p *Patch) Flag() bool   { return p.Base.Flag() }
func (p *Patch) frozen() bool { return true }

func (p *Patch) Fields() *FieldMap {
	if p.fields == nil {
		base := p.Base.Fields()
		out := &FieldMap{M: make(map[string]*Slot, len(base.Keys))}
		for _, k := range base.Keys {
			if k == p.Key {
				if p.Field != nil {
					out.Set(k, p.Field)
				}
				continue
			}
			out.Set(k, base.M[k])
		}
		if p.Field != nil {
			out.Set(p.Key, p.Field)
		}
		p.fields = out
	}
	return p.fields
}

func (p *Patch) GetField(k string) *Slot {
	if k == p.Key {
		return p.Field
	}
	return p.Base.GetField(k)
}

// UnresolvedKeys: only the replaced key can differ from the base, so no
// field map is built (§10.2 item 5).
func (p *Patch) UnresolvedKeys() iter.Seq[string] {
	return func(yield func(string) bool) {
		for k := range p.Base.UnresolvedKeys() {
			if k != p.Key && !yield(k) {
				return
			}
		}
		if p.Field != nil && !FieldResolved(p.Field) {
			yield(p.Key)
		}
	}
}

func (p *Patch) IsResolved() bool {
	if p.c.res.get() == unknown {
		p.c.res.set(triOf(!hasAny(p.UnresolvedKeys())))
	}
	return p.c.res.get() == yes
}

// FieldKeys: the base's keys, the removed one left out (once, §10.2 item 6).
func (p *Patch) FieldKeys() []string {
	if p.keys == nil {
		if p.Field == nil {
			for _, k := range p.Base.FieldKeys() {
				if k != p.Key {
					p.keys = append(p.keys, k)
				}
			}
			if p.keys == nil {
				p.keys = []string{}
			}
		} else {
			base := p.Base.FieldKeys()
			if p.Base.GetField(p.Key) == nil {
				p.keys = append(append([]string{}, base...), p.Key)
			} else {
				p.keys = base
			}
		}
	}
	return p.keys
}

func (p *Patch) NKeys() int {
	had := p.Base.GetField(p.Key) != nil
	switch {
	case p.Field == nil && had:
		return p.Base.NKeys() - 1
	case p.Field != nil && !had:
		return p.Base.NKeys() + 1
	}
	return p.Base.NKeys()
}

// Carrying: only the replaced key can differ from the base (§10.2 item 7).
func (p *Patch) Carrying() iter.Seq[string] {
	return func(yield func(string) bool) {
		for k := range p.Base.Carrying() {
			if k != p.Key && !yield(k) {
				return
			}
		}
		if p.Field != nil && CarriesStack(p.Field.Stack.E()) {
			yield(p.Key)
		}
	}
}

func (p *Patch) Carries() bool {
	if p.c.car.get() == unknown {
		p.c.car.set(triOf(p.Flag() || hasAny(p.Carrying())))
	}
	return p.c.car.get() == yes
}

func (p *Patch) knownInert() tri { return p.c.inert.get() }
func (p *Patch) setInert(b bool) { p.c.inert.set(triOf(b)) }
func (p *Patch) Inert() bool     { return objectInert(p) }

// markerKey is a substitution's cycle-marker identity (§6.1): a document
// substitution is its own instance; one that §5.5 creates is (its root, its
// path), the same marker however often §5.5 creates it (§10.1, §11 J8).
type markerKey struct {
	id   uint64
	path string
}

// Subst is one ${…} / ${?…} occurrence.
//
// Path is the full path, relativized by an include (§7.1); PrefixLen is the
// number of segments the include added, so Path[PrefixLen:] is the path as
// written. ListSuffix marks ${X[]} (S13c). Line / Col locate it for error
// messages.
//
// Root is nil for a substitution written in the document (including the
// relativized copies of §7.1). For one that §5.5 creates, it is the document
// substitution at the root of the chain of lookups that produced the object
// it was created in.
type Subst struct {
	id         uint64
	Path       Path
	Optional   bool
	PrefixLen  int
	ListSuffix bool
	Line, Col  int
	Root       *Subst
	// Undefined is set by Replace, never by a parse: nothing defines the
	// substitution, whatever the document holds at its path, so it is not
	// looked up.
	Undefined bool
	marker    markerKey
}

// NewSubst is a new substitution. root is nil for a document one.
func NewSubst(path Path, optional bool, prefixLen int, listSuffix bool, line, col int, root *Subst) *Subst {
	s := &Subst{id: nextID(), Path: path, Optional: optional, PrefixLen: prefixLen,
		ListSuffix: listSuffix, Line: line, Col: col, Root: root}
	if root == nil {
		s.marker = markerKey{id: s.id}
	} else {
		s.marker = markerKey{id: root.id, path: "\x01" + pathKey(path)}
	}
	return s
}

func (s *Subst) ID() uint64 { return s.id }

// Concat is a value concatenation that still has a Subst among its pieces
// after parse-time consolidation (§1.4). FPath is the path of the field the
// concatenation is written in; the concatenation memo keys on the view's
// mappings strictly below it (§5.2).
type Concat struct {
	id        uint64
	Pieces    []Val
	FPath     Path
	Line, Col int
}

// NewConcat is a new concatenation.
func NewConcat(pieces []Val, fpath Path, line, col int) *Concat {
	return &Concat{id: nextID(), Pieces: pieces, FPath: fpath, Line: line, Col: col}
}

func (c *Concat) ID() uint64 { return c.id }

// Partial is a merged value with several entries, top first (§3.2, §3.4).
// Produced only by a stack walk under a restriction.
type Partial struct {
	id      uint64
	Stack   []Val
	carries tri
	keeps   tri
}

// NewPartial is a new partial stack.
func NewPartial(st []Val) *Partial { return &Partial{id: nextID(), Stack: st} }

func (p *Partial) ID() uint64 { return p.id }

// Unresolved is what stays unresolved under allowUnresolved (§8.2): an
// undefined required substitution, a concatenation holding one, or a merge
// stack holding one. Value is the model value that could not be resolved
// (nil for a merge stack whose unresolved part is nested in an entry). For a
// kept concatenation, Pieces are its pieces, not joined, a kept concatenation
// among them flattened into them. For a merge stack, Stack is every entry an
// unrestricted walk kept, top first.
type Unresolved struct {
	id      uint64
	Value   Val
	Pieces  []Val
	Stack   []Val
	carries tri
	keeps   tri
}

// NewUnresolved is a new kept value.
func NewUnresolved(value Val, pieces, stack []Val) *Unresolved {
	return &Unresolved{id: nextID(), Value: value, Pieces: pieces, Stack: stack}
}

func (u *Unresolved) ID() uint64 { return u.id }

// multi is a multi-entry result: Partial or Unresolved.
type multi interface {
	Val
	entries() []Val
	keepsCache() *tri
	carriesCache() *tri
}

func (p *Partial) entries() []Val        { return p.Stack }
func (p *Partial) keepsCache() *tri      { return &p.keeps }
func (p *Partial) carriesCache() *tri    { return &p.carries }
func (u *Unresolved) entries() []Val     { return u.Stack }
func (u *Unresolved) keepsCache() *tri   { return &u.keeps }
func (u *Unresolved) carriesCache() *tri { return &u.carries }

// StackKeeps reports a multi-entry result with an entry that is itself kept
// unresolved (§8.2: a kept stack), computed once per result (§10.2).
func StackKeeps(v multi) bool {
	c := v.keepsCache()
	if *c == unknown {
		st := v.entries()
		k := false
		if len(st) > 1 {
			for _, x := range st {
				if _, ok := x.(*Unresolved); ok {
					k = true
					break
				}
			}
		}
		*c = triOf(k)
	}
	return *c == yes
}

// StackCarries is CarriesStack of a multi-entry result's entries, computed
// once per result (§10.2).
func StackCarries(v multi) bool {
	c := v.carriesCache()
	if *c == unknown {
		*c = triOf(CarriesStack(v.entries()))
	}
	return *c == yes
}

type missingT struct{}

func (missingT) ID() uint64 { return 0 }

// Missing is "no value" (an undefined optional, an empty concatenation, a
// stack where nothing contributed).
var Missing Val = missingT{}

// IsMissing reports Missing.
func IsMissing(v Val) bool { _, ok := v.(missingT); return ok }

// FieldResolved: a field holds a single resolved value.
func FieldResolved(s *Slot) bool {
	return s.Stack.Len() == 1 && IsResolved(s.Stack.Top())
}

// IsResolved (§1.2): no Subst and no stack with more than one entry anywhere
// inside.
func IsResolved(v Val) bool {
	switch x := v.(type) {
	case *Scalar:
		return true
	case *Lst:
		res := x.res.get()
		if res == unknown {
			return resolvedWalk(x.Items, x)
		}
		return res == yes
	case Object:
		return x.IsResolved()
	}
	return false
}

// resolvedTree reports root resolved, walked without recursion through plain
// objects and lists. A lazy object answers for itself. When the answer is
// yes, every frozen plain object on the way is resolved too and remembers it.
func resolvedTree(root *Obj) bool {
	var todo []Val
	for _, k := range root.fields.Keys {
		s := root.fields.M[k]
		if s.Stack.Len() != 1 {
			return false
		}
		todo = append(todo, s.Stack.Top())
	}
	return resolvedWalk(todo, nil)
}

// resolvedWalk reports whether every value in todo is resolved, walking
// iteratively. When every value is, each frozen object and each list it
// walked is recorded as resolved; otherwise only owner (the list whose items
// todo are) is recorded as not.
func resolvedWalk(start []Val, owner *Lst) bool {
	// A private stack: start may be a list's own items.
	todo := append([]Val(nil), start...)
	var seen []*Obj
	var lists []*Lst
	// A container that is large or holds others may stand in many places: it is
	// walked once.
	met := map[uint64]bool{}
	meet := func(id uint64, kids []Val) {
		if len(kids) > 8 || slices.ContainsFunc(kids, func(v Val) bool { _, ok := v.(*Scalar); return !ok }) {
			met[id] = true
		}
	}
	verdict := func(ok bool) bool {
		if !ok {
			if owner != nil {
				owner.res.set(no)
			}
			return false
		}
		for _, o := range seen {
			if o.frz {
				o.c.res.set(yes)
			}
		}
		for _, l := range lists {
			l.res.set(yes)
		}
		if owner != nil {
			owner.res.set(yes)
		}
		return true
	}
	for len(todo) > 0 {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		switch x := v.(type) {
		case *Scalar:
			continue
		case *Lst:
			switch x.res.get() {
			case yes:
				continue
			case no:
				return verdict(false)
			}
			if met[x.id] {
				continue
			}
			meet(x.id, x.Items)
			lists = append(lists, x)
			todo = append(todo, x.Items...)
			continue
		case *Obj:
			if res := x.c.res.get(); x.frz && res != unknown {
				if res == no {
					return verdict(false)
				}
				continue
			}
			if met[x.id] {
				continue
			}
			kids := make([]Val, 0, len(x.fields.Keys))
			for _, k := range x.fields.Keys {
				s := x.fields.M[k]
				if s.Stack.Len() != 1 {
					return verdict(false)
				}
				kids = append(kids, s.Stack.Top())
			}
			meet(x.id, kids)
			seen = append(seen, x)
			todo = append(todo, kids...)
			continue
		case Object:
			if !x.IsResolved() {
				return verdict(false)
			}
			continue
		}
		return verdict(false) // a substitution, a concatenation, a partial stack
	}
	return verdict(true)
}

// IsInert (§10.2 item 9): a value that folding under itself cannot change,
// because no substitution or concatenation in it can be reached by a
// look-back through the stack that holds it: a scalar; a list written in the
// document; a list built while resolving, when it is resolved; an object
// whose every field holds only inert entries.
func IsInert(v Val) bool {
	switch x := v.(type) {
	case *Scalar:
		return true
	case *Lst:
		return !x.Built || IsResolved(x)
	case Object:
		return x.Inert()
	}
	return false
}

// IgnoresFallbacks (§1.2): a scalar always; a list when it is resolved; an
// object by its flag; a substitution, a concatenation (and anything else)
// never.
func IgnoresFallbacks(v Val) bool {
	switch x := v.(type) {
	case *Scalar:
		return true
	case *Lst:
		return IsResolved(x)
	case Object:
		return x.Flag()
	}
	return false
}

// StackIgnoresFallbacks (§1.2): a stack ignores fallbacks exactly when its
// last entry does.
func StackIgnoresFallbacks(st []Val) bool { return IgnoresFallbacks(st[len(st)-1]) }

// CarriesStack is §5.5 "carries ignored fallbacks" for a stack: one entry
// carries it, or a multi-entry stack ignores fallbacks or has an entry that
// carries it.
func CarriesStack(st []Val) bool {
	if len(st) == 1 {
		o, ok := st[0].(Object)
		return ok && o.Carries()
	}
	if StackIgnoresFallbacks(st) {
		return true
	}
	for _, e := range st {
		if o, ok := e.(Object); ok && o.Carries() {
			return true
		}
	}
	return false
}

// HasPath (§5.3 presence) reports whether a resolved value has the whole
// path.
func HasPath(v Val, path []string) bool {
	for _, k := range path {
		o, ok := v.(Object)
		if !ok {
			return false
		}
		s := o.GetField(k)
		if s == nil || s.Stack.Len() != 1 {
			return false
		}
		v = s.Stack.Top()
	}
	return true
}

// Finish marks a resolved tree as finished, as if its resolve had made it: the
// source of a ResolveWith, which is made from public values.
func Finish(v Val) {
	todo := []Val{v}
	for len(todo) > 0 {
		x := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		switch o := x.(type) {
		case *Obj:
			if !o.final {
				o.final = true
				for _, k := range o.fields.Keys {
					todo = append(todo, o.fields.M[k].Stack.E()...)
				}
			}
		case *Lst:
			if !o.final {
				o.final = true
				todo = append(todo, o.Items...)
			}
		}
	}
}

// Freeze marks every object of a finished tree frozen (§10.2). A frozen
// object's subtree is frozen already, so the walk stops there.
func Freeze(v Val) {
	todo := []Val{v}
	for len(todo) > 0 {
		x := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		switch o := x.(type) {
		case *Obj:
			if o.frz {
				continue
			}
			o.frz = true
			o.c.reset()
			for _, k := range o.fields.Keys {
				todo = append(todo, o.fields.M[k].Stack.E()...)
			}
		case *Lst:
			if o.frz {
				continue
			}
			o.frz = true
			todo = append(todo, o.Items...)
		case *Concat:
			todo = append(todo, o.Pieces...)
		}
	}
}

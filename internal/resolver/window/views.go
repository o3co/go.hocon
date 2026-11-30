// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

// Look-back views (resolution-model §4), and the restriction cursor (§3.4).
//
// A View maps slots to a substitute: the part of the slot's stack below the
// entry being resolved, or Empty when there is nothing below. A ${} written in
// a stack entry is resolved in a view where its own slot shows only what is
// below it; that is the whole of "look-back".
//
// A view maps a document slot by identity (through its Origin, §3.4), and a
// synthesized slot, a merged leaf, by its path and the entry instances it is
// built from (§3.5). Only the document-slot mappings count for the cycle
// markers (View.slotKey, §6.1), which keeps resolution finite (§10.1).
// Substitutes hands out one substitute per (stack, index) (§4.2), folded only
// when a lookup reads it (§10.2).

import (
	"sort"
	"strconv"
	"strings"
)

// Rest is a restriction (§3.4): the suffix path[start:] of a lookup's path,
// sharing the path instead of copying it (§10.2 item 10). Its key is the
// suffix's interned id, so two lookups of the same suffix written in
// different places share memo entries; the ids of a path's suffixes are
// computed once, right to left, and shared by every cursor into it.
type Rest struct {
	path  Path
	start int
	ids   []uint64
}

// suffixes interns path suffixes by content: a suffix is (its head, the id of
// its tail), so equal suffixes get equal ids.
type suffixes struct {
	m map[suffixKey]uint64
}

type suffixKey struct {
	head string
	tail uint64
}

func newSuffixes() *suffixes { return &suffixes{m: map[suffixKey]uint64{}} }

// of is path[start:] as a restriction; start is below len(path).
func (x *suffixes) of(path Path, start int) *Rest {
	ids := make([]uint64, len(path)+1)
	var tail uint64
	for i := len(path) - 1; i >= 0; i-- {
		k := suffixKey{path[i], tail}
		id, ok := x.m[k]
		if !ok {
			id = uint64(len(x.m) + 1)
			x.m[k] = id
		}
		ids[i] = id
		tail = id
	}
	return &Rest{path: path, start: start, ids: ids}
}

// Head is the first key.
func (r *Rest) Head() string { return r.path[r.start] }

// Tail is the suffix after the first key (empty when this has one key).
func (r *Rest) Tail() *Rest { return &Rest{path: r.path, start: r.start + 1, ids: r.ids} }

// Len is the number of keys.
func (r *Rest) Len() int { return len(r.path) - r.start }

// Keys is the keys.
func (r *Rest) Keys() []string { return r.path[r.start:] }

// key is the restriction as a memo key: 0 for none.
func (r *Rest) key() uint64 {
	if r == nil {
		return 0
	}
	return r.ids[r.start]
}

// restLen is r's length, 0 for no restriction.
func restLen(r *Rest) int {
	if r == nil {
		return 0
	}
	return r.Len()
}

// Empty is the EMPTY substitute (§4.2): nothing below the entry bottom.
// owned is the set of Subst occurrences written inside that bottom entry:
// they are the only ones the own-path exception of §4.4 applies to.
type Empty struct {
	owned map[uint64]bool
}

func newEmpty(bottom Val) *Empty { return &Empty{owned: substsIn(bottom)} }

// substitute is what a view maps a slot to: a stack, or Empty.
type substitute struct {
	st    *Stack
	empty *Empty
}

// Below is substitute(st, start) (§4.2) as a reference: the entries
// st[start:] as one substitute, folded only when a lookup first reads them
// (§10.2). Its identity is the substitute's identity.
type Below struct {
	id    uint64
	st    *Stack
	start int
	fold  func([]Val) []Val
	value *substitute
	owned map[uint64]bool
}

// IsEmpty is EMPTY (nothing below the entry), without folding anything.
func (b *Below) IsEmpty() bool { return b.start >= b.st.Len() }

// Owned are the Subst occurrences (by id) written inside the entry this
// substitute stands under: the ones its look-back answers (§6.3, a
// self-reference answered by rule 0).
func (b *Below) Owned() map[uint64]bool {
	if b.owned == nil {
		b.owned = substsIn(b.st.E()[b.start-1])
	}
	return b.owned
}

// Value is EMPTY when there are no entries, the entry itself when there is
// one, else their fold (computed once).
func (b *Below) Value() *substitute {
	if b.value == nil {
		e := b.st.E()
		rest := e[b.start:]
		switch {
		case len(rest) == 0:
			b.value = &substitute{empty: newEmpty(e[b.start-1])}
		case len(rest) == 1:
			b.value = &substitute{st: NewStack(rest[0])}
		default:
			b.value = &substitute{st: NewStack(b.fold(append([]Val(nil), rest...))...)}
		}
	}
	return b.value
}

// mapping is one entry of a view: its substitute, the slot's path, and
// whether it is a document slot.
type mapping struct {
	sub *Below
	at  Path
	doc bool
}

// View is an immutable map to substitutes (§4.1). Two views are equal when
// they map the same slots and paths to the same substitute instances, which
// is what key captures; slotKey is the document-slot part.
type View struct {
	m       map[string]mapping
	key     string
	slotKey string
	empties []mapping
	emptyOK bool
}

// RootView maps nothing.
var RootView = &View{}

func mappingKey(s *Slot) string {
	if s.Synth {
		return "p" + pathKey(s.Path) + "\x02" + s.Content()
	}
	return "d" + strconv.FormatUint(s.Origin.id, 36)
}

func newView(m map[string]mapping) *View {
	v := &View{m: m}
	if len(m) > 0 {
		var all, docs []string
		for k, mp := range m {
			e := k + "=" + strconv.FormatUint(mp.sub.id, 36)
			all = append(all, e)
			if mp.doc {
				docs = append(docs, e)
			}
		}
		sort.Strings(all)
		sort.Strings(docs)
		v.key = strings.Join(all, ";")
		v.slotKey = strings.Join(docs, ";")
	}
	return v
}

// Get is the slot's substitute, or nil when the view does not map it.
func (v *View) Get(s *Slot) *substitute {
	if len(v.m) == 0 {
		return nil
	}
	mp, ok := v.m[mappingKey(s)]
	if !ok {
		return nil
	}
	return mp.sub.Value()
}

// mappings is every mapping, without folding any.
func (v *View) mappings() []mapping {
	out := make([]mapping, 0, len(v.m))
	for _, mp := range v.m {
		out = append(out, mp)
	}
	return out
}

// substituteOf is the slot's substitute as a reference, without folding it.
func (v *View) substituteOf(s *Slot) *Below {
	if len(v.m) == 0 {
		return nil
	}
	mp, ok := v.m[mappingKey(s)]
	if !ok {
		return nil
	}
	return mp.sub
}

// with is the view with slot mapped to sub.
func (v *View) with(s *Slot, sub *Below) *View {
	m := make(map[string]mapping, len(v.m)+1)
	for k, mp := range v.m {
		m[k] = mp
	}
	m[mappingKey(s)] = mapping{sub: sub, at: s.Path, doc: !s.Synth}
	return newView(m)
}

// emptyMappings are the mappings to EMPTY, listed once per view (§4.3: a
// restricted result drops such keys, §10.2: by the view's mappings, never by
// the object's keys).
func (v *View) emptyMappings() []mapping {
	if !v.emptyOK {
		for _, mp := range v.m {
			if mp.sub.IsEmpty() {
				v.empties = append(v.empties, mp)
			}
		}
		v.emptyOK = true
	}
	return v.empties
}

// pathsBelow are the slot paths this view maps strictly below path (§3.4).
func (v *View) pathsBelow(path Path) []Path {
	var out []Path
	for _, mp := range v.m {
		if len(mp.at) > len(path) && hasPrefix(mp.at, path) {
			out = append(out, mp.at)
		}
	}
	return out
}

// below is the mappings of slots at (or, with strict, strictly) below path:
// the part of the view a memo entry depends on (§5.2, §5.3).
func (v *View) below(path Path, strict bool) string {
	if len(v.m) == 0 {
		return ""
	}
	var parts []string
	for k, mp := range v.m {
		if hasPrefix(mp.at, path) && (len(mp.at) > len(path) || !strict) {
			parts = append(parts, k+"="+strconv.FormatUint(mp.sub.id, 36))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	sort.Strings(parts)
	return strings.Join(parts, ";")
}

// substitutes hands out one Below per (stack, start) (§4.2: the same (st, i)
// always gives the same substitute instance).
type substitutes struct {
	fold  func([]Val) []Val
	cache map[[2]uint64]*Below
}

func newSubstitutes(fold func([]Val) []Val) *substitutes {
	return &substitutes{fold: fold, cache: map[[2]uint64]*Below{}}
}

func (x *substitutes) get(st *Stack, start int) *Below {
	k := [2]uint64{st.id, uint64(start)}
	b := x.cache[k]
	if b == nil {
		b = &Below{id: nextID(), st: st, start: start, fold: x.fold}
		x.cache[k] = b
	}
	return b
}

// substsIn are the Subst occurrences (by id) written inside v.
func substsIn(v Val) map[uint64]bool {
	out := map[uint64]bool{}
	todo := []Val{v}
	for len(todo) > 0 {
		x := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		switch y := x.(type) {
		case *Subst:
			out[y.id] = true
		case *Concat:
			todo = append(todo, y.Pieces...)
		case *Lst:
			todo = append(todo, y.Items...)
		case Object:
			for _, k := range y.FieldKeys() {
				if s := y.GetField(k); s != nil {
					todo = append(todo, s.Stack.E()...)
				}
			}
		}
	}
	return out
}

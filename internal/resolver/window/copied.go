// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

import "iter"

// Copied is a finished object resolved again without a restriction (§10.2
// item 11). That gives a copy of it, and here each slot of the copy is made when
// it is read: most copies are only weighed and written out, which the base does
// as well. The slots have to be the copy's own. What a view maps, which lookup
// meets itself and which entry was folded before go by identity, so a slot that
// two places share can change a result.
type Copied struct {
	id     uint64
	base   Object
	Inner  Object // see inner
	Clear  bool   // below a §5.5 wrapper: no object reached through fields has its flag
	view   *View  // it was resolved in
	memo   *memo  // the resolve's
	cache  map[string]*Slot
	fields *FieldMap
	inert  tri
	lazy   int
}

func newCopied(base Object, view *View, m *memo) *Copied {
	if c, ok := base.(*Copied); ok {
		base = c.base
	}
	_, clear := base.(*Substituted)
	return &Copied{id: nextID(), base: base, Inner: inner(base), Clear: clear, view: view, memo: m,
		inert: yes, // it holds nothing but scalars, resolved lists and such objects
		lazy:  base.lazyDepth() + 1}
}

func (x *Copied) ID() uint64     { return x.id }
func (x *Copied) Flag() bool     { return x.base.Flag() }
func (x *Copied) frozen() bool   { return true }
func (x *Copied) finished() bool { return true }

func (x *Copied) GetField(k string) *Slot {
	if x.fields != nil {
		return x.fields.M[k]
	}
	if f, ok := x.cache[k]; ok {
		return f
	}
	own := x.base.GetField(k)
	if own == nil {
		return nil // not recorded: the base answers it again
	}
	v := own.Stack.Top()
	if _, ok := v.(*Scalar); !ok { // a walk of the slot, which the memo knows or learns (§5.3)
		key := stackKey{own.id, own.Stack.id, x.view.below(own.Path, false), 0}
		v = x.memo.getStack(key)
		if v == nil {
			if l, ok := own.Stack.Top().(*Lst); ok {
				v = copiedList(l)
			} else {
				v = newCopied(own.Stack.Top().(Object), x.view, x.memo)
			}
			x.memo.putStack(key, v)
		}
	}
	f := NewSlot(k, NewStack(v), own.Path, false, nil)
	if x.cache == nil {
		x.cache = map[string]*Slot{}
	}
	x.cache[k] = f
	return f
}

func (x *Copied) Fields() *FieldMap {
	if x.fields == nil {
		keys := x.FieldKeys()
		fm := &FieldMap{M: make(map[string]*Slot, len(keys))}
		for _, k := range keys {
			fm.Set(k, x.GetField(k))
		}
		x.fields = fm
	}
	return x.fields
}

func (x *Copied) FieldKeys() []string              { return x.Inner.FieldKeys() }
func (x *Copied) NKeys() int                       { return x.Inner.NKeys() }
func (x *Copied) IsResolved() bool                 { return true }
func (x *Copied) UnresolvedKeys() iter.Seq[string] { return func(func(string) bool) {} }
func (x *Copied) Carries() bool                    { return x.base.Carries() }
func (x *Copied) Carrying() iter.Seq[string]       { return x.base.Carrying() }
func (x *Copied) lazyDepth() int                   { return x.lazy }
func (x *Copied) knownInert() tri                  { return x.inert }
func (x *Copied) setInert(b bool)                  { x.inert = triOf(b) }
func (x *Copied) Inert() bool                      { return objectInert(x) }

// copiedList is a finished, resolved list resolved again: a list of its own with
// the same items, which no lookup goes into.
func copiedList(l *Lst) *Lst {
	out := NewLst(l.Items, true)
	out.final, out.frz = true, l.frz
	out.res.set(yes)
	out.of = l.Source()
	return out
}

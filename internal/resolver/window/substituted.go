// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

import "iter"

// Substituted is §5.5: a substituted object does not carry ignored fallbacks
// (resolution-model §5.5; Lightbend 1.4.10 ConfigReference.java:113-122,
// SimpleConfigObject.java:75-91, 244-284).
//
// The ignoresFallbacks flag is a merge instruction for the key whose history
// held a non-object. It is not part of the value a substitution copies, so
// when a ${} resolves to an object, the result is Base as the substitution
// Subst returns it, at Path: the same object with every flag cleared, and, in
// an object that is not resolved yet (a partial result under a restriction),
// every child that carries ignored fallbacks replaced by a new reference to
// the same path. Fields are rewritten only when asked for, so a lookup
// through the result touches only its path (§10.2).
//
// A value that is already Substituted carries no flag and no child that
// carries one, so rewriting it again would change nothing but object
// identity; it is used as it is (py.hocon does the same; the reference model
// wraps again, which no result can observe).
type Substituted struct {
	id     uint64
	Base   Object
	Inner  Object // see inner
	Subst  *Subst
	Path   Path
	cache  map[string]*Slot
	fields *FieldMap
	res    tri
	inert  tri
	lazy   int
}

func newSubstituted(base Object, s *Subst, path Path) *Substituted {
	return &Substituted{id: nextID(), Base: base, Inner: inner(base), Subst: s, Path: path,
		cache: map[string]*Slot{}, lazy: base.lazyDepth() + 1}
}

func (x *Substituted) ID() uint64   { return x.id }
func (x *Substituted) Flag() bool   { return false }
func (x *Substituted) frozen() bool { return true }

func (x *Substituted) GetField(k string) *Slot {
	if x.fields != nil {
		return x.fields.M[k]
	}
	if f, ok := x.cache[k]; ok {
		return f
	}
	f := x.Base.GetField(k)
	if f == nil {
		// A miss is not recorded: the base answers it again, from its own
		// cache (py.hocon#88).
		return nil
	}
	own := f
	top := f.Stack.Top()
	if to, isObj := top.(Object); f.Stack.Len() == 1 && isObj {
		// A child object goes through the same rule (flags cleared, or
		// deferred below it), unless it is unresolved and clean.
		if _, already := to.(*Substituted); !already {
			if to.IsResolved() || CarriesStack(f.Stack.E()) {
				var path Path // only a reference needs it, and a resolved object gets none
				if !to.IsResolved() {
					path = joinPath(x.Path, k)
				}
				inner := newSubstituted(to, x.Subst, path)
				f = NewSlot(k, NewStack(inner), f.Path, f.Synth, f.Origin)
			}
		}
	} else if CarriesStack(f.Stack.E()) {
		// Any other child that carries ignored fallbacks is replaced by a
		// reference to the same path, resolved later like any other. Its
		// marker is the document reference at the root of the creation
		// chain with its path, not the new instance (§6.1, J8).
		s := x.Subst
		root := s.Root
		if root == nil {
			root = s
		}
		ref := NewSubst(joinPath(x.Path, k), s.Optional, s.PrefixLen, false, s.Line, s.Col, root)
		f = NewSlot(k, NewStack(ref), f.Path, true, nil)
	}
	if f != own { // the base answers again for a field that is its own
		x.cache[k] = f
	}
	return f
}

// FieldKeys is exactly the base's keys (§10.2 item 6).
func (x *Substituted) FieldKeys() []string { return x.Inner.FieldKeys() }
func (x *Substituted) NKeys() int          { return x.Inner.NKeys() }

func (x *Substituted) Fields() *FieldMap {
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

func (x *Substituted) IsResolved() bool {
	if x.res == unknown {
		x.res = triOf(x.Base.IsResolved())
	}
	return x.res == yes
}

// UnresolvedKeys: the rewrite keeps each child resolved or not.
func (x *Substituted) UnresolvedKeys() iter.Seq[string] { return x.Base.UnresolvedKeys() }
func (x *Substituted) Carries() bool                    { return false }
func (x *Substituted) Carrying() iter.Seq[string]       { return func(func(string) bool) {} }
func (x *Substituted) lazyDepth() int                   { return x.lazy }
func (x *Substituted) knownInert() tri                  { return x.inert }
func (x *Substituted) setInert(b bool)                  { x.inert = triOf(b) }
func (x *Substituted) Inert() bool                      { return objectInert(x) }

func (x *Substituted) finished() bool { return x.Base.finished() }

// inner is what o is a wrapper of (Substituted, Copied, Flagged), or o. It has the same
// keys in the same order, and the same values once o is resolved, so it is asked
// for what does not go by slots. Kept on each wrapper: a chain of references
// wraps an object once per link.
func inner(o Object) Object {
	switch x := o.(type) {
	case *Substituted:
		return x.Inner
	case *Copied:
		return x.Inner
	case *Flagged:
		return x.Inner
	}
	return o
}

// clears: o is, or is a wrapper of, a §5.5 result, so no object reached
// through its fields has its flag.
func clears(o Object) bool {
	switch x := o.(type) {
	case *Substituted:
		return true
	case *Copied:
		return x.Clear
	case *Flagged:
		return x.Clear
	}
	return false
}

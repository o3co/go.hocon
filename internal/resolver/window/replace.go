// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

import "slices"

// ResolveWith (§8.4): the substitutions of a document replaced by the values
// of a source.
//
// Replace copies a document with the source's value (or the environment's) in
// the place of each substitution. What comes out is a document of its own,
// which Resolve resolves as any other; the source is no part of it, so none of
// its keys can reach the result.
//
// One kind of substitution is not replaced: a look-back (`a = [1]`, then
// `a = ${a} [2]` or `a += 2`) reads the document's own earlier assignments of
// the field. A substitution is one when it is assigned to a field, alone or in
// a concatenation; its path is that field or inside it; and something assigned
// earlier may define the field (`x = ${o}`, then `x.a += 2`, too). Inside an
// object it is not one for the field that holds the object, and inside a list
// nothing is, however deep (`a = [1]`, then `a = [${a}]`, or
// `a = [{ b = 1, b = ${a.b} }]`): Lightbend reads the source there.

// ReplaceMode is what Replace makes the copy for.
type ReplaceMode int

const (
	// ForResolving: to be resolved now. A required substitution that nothing
	// defines is marked so (Subst.Undefined), for the resolver not to look it
	// up in the document.
	ForResolving ReplaceMode = iota
	// ForKeeping: kept as what this resolve left (AllowUnresolved). Such a
	// substitution stays as written, and the values are written and joined as
	// a parse writes and joins them.
	ForKeeping
)

// Replace is document with its substitutions replaced from source, then from
// lookupEnv (nil: no environment lookup). source is a resolved tree whose
// objects ignore no fallbacks (§5.5). An optional substitution that neither
// defines is left out, as §1.3 and §3 leave out what is missing. The result
// is frozen.
func Replace(document, source Object, lookupEnv func(string) (string, bool), mode ReplaceMode) Object {
	r := &replacer{
		source: source, lookupEnv: lookupEnv, mode: mode,
		limits: limits{document: document, written: []Object{document, source}},
	}
	out := r.object(document, nil, earlier{})
	Freeze(out)
	return out
}

type replacer struct {
	source    Object
	lookupEnv func(string) (string, bool)
	mode      ReplaceMode
	limits    limits
}

// earlier is what is assigned to a field before the assignment the walk is
// in.
type earlier struct {
	any bool
	// object: the last one is an object, or may become one. A scalar or a list
	// hides what is assigned before it.
	object bool
	// inList: the field is inside a list, where nothing is looked back to.
	inList bool
}

// inside is for the fields of an object assigned here.
func (e earlier) inside() earlier {
	return earlier{any: e.object, object: e.object, inList: e.inList}
}

// then is for the next assignment, v being this one's value.
func (e earlier) then(v Val) earlier {
	return earlier{any: true, object: mayBeAnObject(v), inList: e.inList}
}

// mayBeAnObject reports that v is an object, or may become one.
func mayBeAnObject(v Val) bool {
	switch x := v.(type) {
	case *Scalar, *Lst:
		return false
	case *Concat:
		// Judged by what the pieces join to (§1.3): a list makes it a list.
		isList := func(p Val) bool { _, ok := p.(*Lst); return ok }
		return !slices.ContainsFunc(x.Pieces, isList) && slices.ContainsFunc(x.Pieces, mayBeAnObject)
	}
	return true
}

// object is o, assigned where before is what came earlier, with its fields
// replaced.
func (r *replacer) object(o Object, path Path, before earlier) *Obj {
	out := NewObj(nil, o.Flag(), false)
	for _, k := range o.FieldKeys() {
		p := joinPath(path, k)
		es := o.GetField(k).Stack.E()
		before := before.inside()
		for i := len(es) - 1; i >= 0; i-- {
			// An assignment left out is none to look back to.
			v := r.value(es[i], p, before)
			if v == nil {
				continue
			}
			before = before.then(v)
			slot := out.fields.Get(k)
			if slot == nil || r.mode == ForKeeping || objectOnObject(v, slot.Stack) {
				write(out, k, []Val{v}, path) // §2.2
			} else {
				pushOnTop(slot, []Val{v})
			}
		}
	}
	return out
}

// objectOnObject reports an object assigned over a single object, which a
// parse merges too.
func objectOnObject(v Val, st *Stack) bool {
	_, obj := v.(Object)
	_, on := st.Top().(Object)
	return obj && on && st.Len() == 1
}

// value is v, assigned to the field at path alone or as a piece, replaced; or
// nil when it is left out.
func (r *replacer) value(v Val, path Path, before earlier) Val {
	switch x := v.(type) {
	case *Lst:
		return NewLst(r.each(x.Items, path, earlier{inList: true}), x.Built)
	case Object:
		return r.object(x, path, before)
	case *Concat:
		pieces := r.each(x.Pieces, path, before)
		if len(pieces) == 0 {
			return nil
		}
		if r.mode == ForKeeping {
			if joined := r.joinedNow(pieces, x, path); joined != nil {
				return joined
			}
		}
		return NewConcat(pieces, x.FPath, x.Line, x.Col)
	case *Subst:
		if before.any && !before.inList && hasPrefix(x.Path, path) {
			return x
		}
		return r.subst(x)
	}
	return v
}

func (r *replacer) each(vs []Val, path Path, before earlier) []Val {
	out := make([]Val, 0, len(vs))
	for _, v := range vs {
		if n := r.value(v, path, before); n != nil {
			out = append(out, n)
		}
	}
	return out
}

// subst is §7.2 on the source: the full path, the path as written in an
// included file, the environment. nil when s is left out.
func (r *replacer) subst(s *Subst) Val {
	v := r.find(s.Path)
	if v == nil && s.PrefixLen > 0 {
		v = r.find(s.Path[s.PrefixLen:])
	}
	if v == nil {
		v = fromEnv(r.lookupEnv, s)
	}
	if v != nil || s.Optional {
		return v
	}
	if r.mode == ForKeeping {
		return s
	}
	u := NewSubst(s.Path, false, s.PrefixLen, s.ListSuffix, s.Line, s.Col, nil)
	u.Undefined = true
	return u
}

func (r *replacer) find(path Path) Val {
	var v Val = r.source
	for _, k := range path {
		o, ok := v.(Object)
		if !ok {
			return nil
		}
		s := o.GetField(k)
		if s == nil {
			return nil
		}
		v = s.Stack.Top()
	}
	return v
}

// joinedNow is the value pieces join to (§1.4), or nil: a piece is still a
// substitution, or the pieces do not join, an error for the resolver to raise
// if it gets there. Nor are they joined to more than a result may weigh
// (§10.4): the resolve that came first did not fail, so a later assignment
// hides them.
func (r *replacer) joinedNow(pieces []Val, c *Concat, path Path) Val {
	for _, p := range pieces {
		if _, ok := p.(*Subst); ok {
			return nil
		}
	}
	if o := joinObjects(pieces, path); o != nil {
		return o
	}
	if !r.limits.fitsResult(pieces) {
		return nil
	}
	joined, err := consolidate(pieces, nil, c.Line, c.Col)
	if err != nil || len(joined) != 1 {
		return nil
	}
	// A join shares slots with its pieces, here the source's: frozen, a write
	// on top copies them first.
	Freeze(joined[0])
	return joined[0]
}

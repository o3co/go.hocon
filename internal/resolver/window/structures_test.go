// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

import (
	"errors"
	"strings"
	"testing"

	"github.com/o3co/go.hocon/internal/parser"
)

func num(s string) *Scalar { return NewScalar(s, ScalarNumber, false) }

func obj(kv ...any) *Obj {
	fm := newFieldMap()
	for i := 0; i < len(kv); i += 2 {
		k := kv[i].(string)
		fm.Set(k, NewSlot(k, NewStack(kv[i+1].(Val)), Path{k}, false, nil))
	}
	return NewObj(fm, false, true)
}

// §2.1: the first rule that matches.
func TestFallbackRules(t *testing.T) {
	s := NewSubst(Path{"x"}, false, 0, false, 1, 1, nil)
	one, two := num("1"), num("2")
	o1, o2 := obj("a", one), obj("b", two)
	cases := []struct {
		name          string
		top, existing []Val
		want          string // "top", or the entries' kinds
	}{
		{"F1 nothing below", []Val{one}, nil, "top"},
		{"F2 top ignores fallbacks", []Val{one}, []Val{o1}, "top"},
		{"F3 multi-entry top", []Val{s, o1}, []Val{two}, "subst,obj,scalar"},
		{"F4 existing is a subst", []Val{o1}, []Val{s}, "obj,subst"},
		{"F5 object over object", []Val{o1}, []Val{o2}, "obj"},
		{"F6 resolved object over scalar", []Val{o1}, []Val{one}, "flagged"},
		{"F7 subst over scalar", []Val{s}, []Val{one}, "subst,scalar"},
	}
	for _, tc := range cases {
		got := fallback(tc.top, tc.existing, nil, false)
		if tc.want == "top" {
			if !sameSlice(got, tc.top) {
				t.Errorf("%s: want top unchanged, got %v", tc.name, got)
			}
			continue
		}
		var kinds []string
		for _, v := range got {
			switch x := v.(type) {
			case *Subst:
				kinds = append(kinds, "subst")
			case *Scalar:
				kinds = append(kinds, "scalar")
			case Object:
				if x.Flag() {
					kinds = append(kinds, "flagged")
				} else {
					kinds = append(kinds, "obj")
				}
			}
		}
		if strings.Join(kinds, ",") != tc.want {
			t.Errorf("%s: got %v, want %s", tc.name, kinds, tc.want)
		}
	}
	// F5 at parse time keeps e's keys first, then t's, and a key in one
	// keeps its slot.
	m := fallback([]Val{o1}, []Val{o2}, nil, false)[0].(Object)
	if got := strings.Join(m.FieldKeys(), ","); got != "b,a" {
		t.Errorf("F5 key order = %s, want b,a", got)
	}
	if m.GetField("a") != o1.GetField("a") {
		t.Error("F5: a key in one object keeps its slot")
	}
	// While resolving, F5 is a lazy overlay.
	if _, ok := fallback([]Val{o1}, []Val{o2}, &limits{document: o1}, false)[0].(*Overlay); !ok {
		t.Error("F5 while resolving is an overlay")
	}
}

// §1.3: the joins, and the whitespace that rule 3 drops.
func TestJoin(t *testing.T) {
	lst := func(items ...Val) *Lst { return NewLst(items, false) }
	ws := NewScalar(" \t", ScalarString, false)
	quotedWS := NewScalar(" ", ScalarString, true)
	j := func(pieces ...Val) (Val, error) {
		out, err := consolidate(pieces, &limits{document: NewObj(nil, false, true)}, 1, 1)
		if err != nil {
			return nil, err
		}
		return out[0], nil
	}
	if v, err := j(lst(num("1")), lst(num("2"))); err != nil || len(v.(*Lst).Items) != 2 {
		t.Errorf("list ++ list: %v %v", v, err)
	}
	if v, err := j(lst(num("1")), ws); err != nil || len(v.(*Lst).Items) != 1 {
		t.Errorf("rule 3 drops unquoted whitespace after a list: %v %v", v, err)
	}
	if _, err := j(lst(num("1")), quotedWS); err == nil {
		t.Error("rule 3: quoted whitespace after a list is a type error")
	}
	if v, err := j(obj("0", num("x")), lst(num("y"))); err != nil || len(v.(*Lst).Items) != 2 {
		t.Errorf("rule 0 converts an index-keyed object: %v %v", v, err)
	}
	var je *JoinError
	if _, err := j(obj("a", num("1")), lst(num("2"))); !errors.As(err, &je) || !strings.Contains(je.Message, "same-kind") {
		t.Errorf("rule 0 without an index key: %v", err)
	}
	if v, err := j(NewScalar("a", ScalarString, false), NewScalar("b", ScalarString, true)); err != nil || v.(*Scalar).Raw != "ab" {
		t.Errorf("rule 4 strings: %v %v", v, err)
	}
	for k, want := range map[string]bool{"0": true, "12": true, "00": false, "+1": false, "-0": false, "2147483648": false, "a": false} {
		if _, ok := IndexKey(k); ok != want {
			t.Errorf("IndexKey(%q) = %v", k, ok)
		}
	}
	for c, want := range map[rune]bool{' ': true, 0x1c: true, 0xfeff: true, 0x00a0: true, 0x0085: false, 0x200b: false} {
		if isWhitespace(c) != want {
			t.Errorf("isWhitespace(%U) = %v", c, !want)
		}
	}
}

// Equal path suffixes intern to one id; views key their mappings; the memo
// rolls back to a mark.
func TestRestViewsMemo(t *testing.T) {
	x := newSuffixes()
	a := x.of(Path{"p", "k", "v"}, 0).Tail()
	b := x.of(Path{"q", "k", "v"}, 0).Tail()
	if a.key() != b.key() || a.Head() != "k" || a.Len() != 2 || restLen(nil) != 0 {
		t.Error("equal suffixes share an id")
	}
	s := NewSlot("a", NewStack(num("1"), num("2")), Path{"a"}, false, nil)
	subs := newSubstitutes(nil)
	below := subs.get(s.Stack, 1)
	if subs.get(s.Stack, 1) != below {
		t.Error("one substitute per (stack, index)")
	}
	v := RootView.with(s, below)
	if v.Get(s).st.Top() != s.Stack.E()[1] || v.slotKey == "" || v.below(Path{"a"}, false) == "" {
		t.Error("a document slot is mapped by identity")
	}
	if len(v.pathsBelow(Path{})) != 1 || len(v.empties) != 0 || v.substituteOf(s) != below || len(v.mappings()) != 1 {
		t.Error("view mappings")
	}
	if e := subs.get(s.Stack, 2); !e.IsEmpty() || e.Value().empty == nil {
		t.Error("nothing below the last entry is EMPTY")
	}
	m := newMemo()
	mark := m.mark()
	m.putConcat(concatKey{1, ""}, num("1"))
	m.putNotFound(notFoundKey{"a", "", false})
	m.rollback(mark)
	if m.getConcat(concatKey{1, ""}) != nil || m.isNotFound(notFoundKey{"a", "", false}) {
		t.Error("rollback discards what was written since the mark")
	}
	sub := NewSubst(Path{"a"}, false, 0, false, 1, 1, nil)
	sk := stackKey{slot: s.id, stack: s.Stack.id, below: "", rest: 0}
	rk := rawSubstKey{subst: sub.id, view: v.key, rest: a.key()}
	mark = m.mark()
	m.putSubst(sub, one(), v)
	m.putStack(sk, one())
	m.putRawStack(sk, one())
	m.putRawSubst(rk, one())
	if h, ok := m.getSubst(sub); !ok || h.view != v || h.result == nil || m.getStack(sk) == nil ||
		m.getRawStack(sk) == nil || m.getRawSubst(rk) == nil {
		t.Error("memo tables")
	}
	m.rollback(mark)
	if _, ok := m.getSubst(sub); ok || m.getStack(sk) != nil || m.getRawStack(sk) != nil || m.getRawSubst(rk) != nil {
		t.Error("rollback of every table")
	}
	if !pathEq(Path{"a", "b"}, Path{"a", "b"}) || pathEq(Path{"a"}, Path{"b"}) || pathEq(Path{"a"}, Path{"a", "b"}) {
		t.Error("pathEq")
	}
}

func one() Val { return num("1") }

// IsResolved on a list walks its items without touching them, and caches
// the verdict.
func TestListResolvedLeavesItems(t *testing.T) {
	inner := NewLst([]Val{one()}, true)
	l := NewLst([]Val{one(), inner, NewLst([]Val{inner}, true)}, true)
	if !IsResolved(l) || l.res.get() != yes || inner.res.get() != yes {
		t.Fatalf("resolved list: %v %v %v", IsResolved(l), l.res.get(), inner.res.get())
	}
	if len(l.Items) != 3 || l.Items[1] != inner {
		t.Fatalf("the walk changed the list's items: %v", l.Items)
	}
	open := NewLst([]Val{one(), NewSubst(Path{"a"}, false, 0, false, 0, 0, nil)}, false)
	if IsResolved(open) || open.res.get() != no {
		t.Fatalf("a list holding a substitution: %v %v", IsResolved(open), open.res.get())
	}
}

// The depth guard: the walks' nesting, what a substitution splices in, and
// the lazy chain of what is returned.
func TestGuard(t *testing.T) {
	var g guard
	for i := 0; i < stackBound; i++ {
		if err := g.enter(nil); err != nil {
			t.Fatalf("level %d: %v", i, err)
		}
	}
	var e *Error
	if err := g.enter(Path{"a"}); !errors.As(err, &e) || e.Kind != KindDepth {
		t.Fatalf("past stackBound: %v", err)
	}
	g.leave(nil)
	if err := g.enter(Path{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	// Three lists, one of them inside a concatenation, which joins at its
	// own level: height 3, and 4 with the object around them.
	var v Val = NewLst([]Val{NewLst([]Val{one()}, true)}, true)
	v = NewLst([]Val{NewConcat([]Val{v, NewLst(nil, true)}, nil, 0, 0)}, true)
	if h := g.height(v); h != 3 {
		t.Fatalf("height %d, want 3", h)
	}
	if h := g.height(obj("x", v)); h != 4 {
		t.Fatalf("height %d, want 4", h)
	}
	// A patch is no level of its own: its base is one, and its field is below.
	base := obj("x", v) // height 4
	for _, tc := range []struct {
		field *Slot
		want  int
	}{{nil, 4}, {obj("z", one()).GetField("z"), 4}, {obj("z", obj("y", v)).GetField("z"), 5}} {
		if h := g.height(NewPatch(base, "z", tc.field)); h != tc.want {
			t.Fatalf("height %d of a patch, want %d", h, tc.want)
		}
	}
	g.depth = stackBound - 3
	if err := g.splice(v); err != nil {
		t.Fatalf("a splice that reaches the bound: %v", err)
	}
	g.depth = stackBound - 2
	if err := g.splice(v); !errors.As(err, &e) || e.Kind != KindDepth || e.Path != "a.b" {
		t.Fatalf("a splice past the bound, at the innermost slot: %v", err)
	}
	// A patch of a patch of an overlay: an accessor reads through three.
	var o Object = NewPatch(NewPatch(newOverlay([]Object{obj("a", one())}, nil, nil), "b", nil), "c", nil)
	if d := o.lazyDepth(); d != 3 {
		t.Fatalf("lazy depth %d, want 3", d)
	}
	g.depth = stackBound - 3
	if err := g.returned(o); err != nil {
		t.Fatalf("a chain that reaches the bound: %v", err)
	}
	g.depth = stackBound - 2
	if err := g.returned(o); !errors.As(err, &e) || e.Kind != KindDepth {
		t.Fatalf("a chain past the bound: %v", err)
	}
}

// A list's items nest the walk as an object's fields do: the lists between
// two substitutions count.
func TestGuardCountsLists(t *testing.T) {
	r := &resolver{}
	r.guard.depth = stackBound - 1
	list := NewLst([]Val{one()}, false)
	if _, err := r.resolve(list, RootView, nil); err != nil {
		t.Fatalf("one list at the bound: %v", err)
	}
	var e *Error
	if _, err := r.resolve(NewLst([]Val{list}, false), RootView, nil); !errors.As(err, &e) || e.Kind != KindDepth {
		t.Fatalf("a list in a list past the bound: %v", err)
	}
}

type fakeIncluder struct{ tree Object }

func (f fakeIncluder) Include(*parser.IncludeNode, int) (Object, error) { return f.tree, nil }

func buildText(t *testing.T, src string, inc Includer) (*Obj, error) {
	t.Helper()
	ast, err := parser.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	return Build(ast, inc, 0)
}

// §2.2 writes, += and includes; §2.3 parse errors.
func TestBuilder(t *testing.T) {
	root, err := buildText(t, "a = 1\na = ${a}\nb += 2\nc { d = 1 }\nc.e = 2\ns = x y", nil)
	if err != nil {
		t.Fatal(err)
	}
	Freeze(root)
	if n := root.GetField("a").Stack.Len(); n != 2 {
		t.Errorf("a keeps both assignments: %d", n)
	}
	c, ok := root.GetField("b").Stack.Top().(*Concat)
	if !ok || !c.Pieces[0].(*Subst).Optional || pathText(c.FPath) != "b" {
		t.Errorf("b += 2 is ${?b} [2]: %#v", root.GetField("b").Stack.Top())
	}
	if keys := root.GetField("c").Stack.Top().(Object).FieldKeys(); strings.Join(keys, ",") != "d,e" {
		t.Errorf("c merges in place: %v", keys)
	}
	if s := root.GetField("s").Stack.Top().(*Scalar); s.Raw != "x y" {
		t.Errorf("parse-time consolidation: %q", s.Raw)
	}
	if _, err := buildText(t, "a = [ { b += 1 } ]", nil); err == nil {
		t.Error("+= inside a list is a parse error")
	}
	inc := obj("x", NewSubst(Path{"y"}, false, 0, false, 1, 1, nil))
	root, err = buildText(t, "p { include \"f\" }", fakeIncluder{inc})
	if err != nil {
		t.Fatal(err)
	}
	sub := root.GetField("p").Stack.Top().(Object).GetField("x").Stack.Top().(*Subst)
	if pathText(sub.Path) != "p.y" || sub.PrefixLen != 1 {
		t.Errorf("an include is relativized: %v %d", sub.Path, sub.PrefixLen)
	}
	if _, err := buildText(t, "a = [ { include \"f\" } ]", fakeIncluder{inc}); err == nil {
		t.Error("an include with substitutions inside a list is a parse error")
	}
}

// §5.5: a child carrying ignored fallbacks becomes a reference with the
// root's marker; a resolved child object is rewritten (flags cleared).
func TestSubstituted(t *testing.T) {
	flaggedChild := NewObj(obj("k", num("1")).Fields(), true, true)
	carry := NewSlot("c", NewStack(num("1"), flaggedChild), Path{"o", "c"}, false, nil)
	fm := newFieldMap()
	fm.Set("c", carry)
	fm.Set("r", NewSlot("r", NewStack(obj("z", num("2"))), Path{"o", "r"}, false, nil))
	base := NewObj(fm, true, true)
	root := NewSubst(Path{"o"}, true, 0, false, 1, 1, nil)
	w := newSubstituted(base, root, Path{"o"})
	ref, ok := w.GetField("c").Stack.Top().(*Subst)
	if !ok || ref.marker != (markerKey{root.id, "\x01" + pathKey(Path{"o", "c"})}) {
		t.Errorf("a carrying child is a created reference: %#v", w.GetField("c").Stack.Top())
	}
	if _, ok := w.GetField("r").Stack.Top().(*Substituted); !ok || w.Flag() || w.Carries() {
		t.Error("a resolved child object is rewritten; the wrapper carries nothing")
	}
	if len(w.Fields().Keys) != 2 || w.NKeys() != 2 || hasAny(w.Carrying()) || w.IsResolved() {
		t.Error("the wrapper has its base's keys")
	}
	ov := newOverlay([]Object{obj("a", num("1"))}, nil, nil)
	ov.appendLayer(obj("a", num("2"), "b", num("3")))
	if got := strings.Join(ov.FieldKeys(), ","); got != "a,b" || ov.GetField("a").Stack.Top().(*Scalar).Raw != "1" {
		t.Errorf("overlay: %s", got)
	}
	if !ov.IsResolved() || ov.Carries() || !ov.Inert() || ov.Fields().Len() != 2 || ov.NKeys() != 2 {
		t.Error("overlay answers")
	}
	p := NewPatch(ov, "a", nil)
	if strings.Join(p.FieldKeys(), ",") != "b" || p.NKeys() != 1 || !p.IsResolved() || p.Carries() || p.Fields().Len() != 1 || !p.Inert() {
		t.Error("patch removes a key")
	}
}

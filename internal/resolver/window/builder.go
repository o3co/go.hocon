// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

// Phase 1: AST -> model tree, with every assignment kept on its key's stack
// (resolution-model §1.4 consolidation, §2.2 where fallback is called, §2.3
// parse errors, §7.1 include relativization). Nothing here resolves a
// substitution: the tree holds the whole history of every field, and the
// resolver decides what is looked at.

import (
	"github.com/o3co/go.hocon/internal/parser"
)

// Includer loads what an include directive names, as a finished tree (built
// and frozen with Build and Freeze). internal/resolver implements it: the
// files, the packages and .properties are its business, not the model's.
// level is how many objects and lists hold the include site (not counting
// the root): the included tree nests from there (go.hocon#233), so its
// builder starts at level.
type Includer interface {
	Include(inc *parser.IncludeNode, level int) (Object, error)
}

type builder struct {
	inc Includer
}

// Build is the tree of one document (an included file is built on its own,
// from its own root, at the level of its include site; a document at 0). The
// tree is not frozen yet: the caller freezes it (Freeze) once it is complete.
func Build(ast *parser.ObjectNode, inc Includer, level int) (*Obj, error) {
	b := &builder{inc: inc}
	return b.body(ast, nil, 0, level)
}

// depth counts the lists the parser is inside; the value of a += counts as
// one (§2.3, Lightbend ConfigParser.java:275 arrayCount). level counts the
// objects and lists that hold the value being built, from the document's
// root through every include site: a container past MaxDepth is an error
// (go.hocon#233). Within one document the parser has already held it to
// the same bound; an include site adds its level to the included file's.

func (b *builder) body(ast *parser.ObjectNode, path Path, depth, level int) (*Obj, error) {
	obj := NewObj(nil, false, false)
	for i := range ast.Fields {
		if err := b.applyField(obj, &ast.Fields[i], path, depth, level); err != nil {
			return nil, err
		}
	}
	return obj, nil
}

func (b *builder) applyField(obj *Obj, f *parser.FieldNode, path Path, depth, level int) error {
	if len(f.Key) == 0 {
		if inc, ok := f.Value.(*parser.IncludeNode); ok {
			return b.include(obj, inc, path, depth, level)
		}
		return nil
	}
	keys := Path(f.Key)
	full := joinPath(path, keys...)
	line, col := f.Pos()
	// Each key before the last implies an object.
	level += len(keys) - 1
	if level > MaxDepth {
		return tooDeep(line, col)
	}
	var v Val
	if f.Append {
		if depth > 0 { // §2.3 [LB ConfigParser.java:262-276]
			return &Error{Kind: KindParse, Line: line, Col: col,
				Message: "'+=' is not supported inside a list value (Lightbend: += does not work nested inside a list)"}
		}
		// §2.2: `k += v` is `k = ${?k} [v]`, with k's full path in this file.
		if level+1 > MaxDepth {
			return tooDeep(line, col)
		}
		item, err := b.value(f.Value, full, depth+1, level+1)
		if err != nil {
			return err
		}
		v = NewConcat([]Val{NewSubst(full, true, 0, false, line, col, nil), NewLst([]Val{item}, false)},
			full, line, col)
	} else {
		var err error
		v, err = b.value(f.Value, full, depth, level)
		if err != nil {
			return err
		}
	}
	put(obj, keys, v, path)
	return nil
}

func (b *builder) include(obj *Obj, inc *parser.IncludeNode, path Path, depth, level int) error {
	included, err := b.inc.Include(inc, level)
	if err != nil {
		return err
	}
	if depth > 0 && !included.IsResolved() { // §2.3 [LB ConfigParser.java:211-214]
		line, col := inc.Pos()
		return &Error{Kind: KindParse, Line: line, Col: col,
			Message: "an include with substitutions is not supported inside a list value"}
	}
	if len(path) > 0 {
		included = Relativize(included, path)
	}
	MergeIncluded(obj, included, path)
	return nil
}

func scalarType(t string) ScalarType {
	switch t {
	case "number":
		return ScalarNumber
	case "boolean":
		return ScalarBoolean
	case "null":
		return ScalarNull
	}
	return ScalarString
}

func (b *builder) value(n parser.Node, path Path, depth, level int) (Val, error) {
	switch x := n.(type) {
	case *parser.ScalarNode:
		// A parser-inserted separator is unquoted whitespace (§1.3 rule 3).
		return NewScalar(x.Raw, scalarType(x.ValueType), x.Quoted && !x.Separator), nil
	case *parser.ArrayNode:
		if level+1 > MaxDepth {
			return nil, tooDeep(x.Pos())
		}
		items := make([]Val, 0, len(x.Elements))
		for _, e := range x.Elements {
			v, err := b.value(e, path, depth+1, level+1)
			if err != nil {
				return nil, err
			}
			items = append(items, v)
		}
		return NewLst(items, false), nil
	case *parser.ObjectNode:
		if level+1 > MaxDepth {
			return nil, tooDeep(x.Pos())
		}
		return b.body(x, path, depth, level+1)
	case *parser.SubstNode:
		segs := x.Segments.Segments
		p := make(Path, len(segs))
		for i, s := range segs {
			p[i] = s.Text
		}
		return NewSubst(p, x.Optional, 0, x.Segments.ListSuffix, x.Line(), x.Col(), nil), nil
	case *parser.ConcatNode:
		return b.concat(x, path, depth, level)
	}
	line, col := 0, 0
	if p, ok := n.(interface{ Pos() (int, int) }); ok {
		line, col = p.Pos()
	}
	return nil, &Error{Kind: KindParse, Line: line, Col: col, Message: "internal: an include is not a value"}
}

// concat is §1.4: whitespace between two pieces is kept only when neither
// neighbour is an object or a list; adjacent pieces that are neither a
// substitution nor a concatenation are joined now.
func (b *builder) concat(n *parser.ConcatNode, path Path, depth, level int) (Val, error) {
	var pieces []Val
	for i, node := range n.Nodes {
		if s, ok := node.(*parser.ScalarNode); ok && s.Separator {
			var next parser.Node
			if i+1 < len(n.Nodes) {
				next = n.Nodes[i+1]
			}
			prevStructured := false
			if len(pieces) > 0 {
				switch pieces[len(pieces)-1].(type) {
				case Object, *Lst:
					prevStructured = true
				}
			}
			nextStructured := false
			switch next.(type) {
			case *parser.ObjectNode, *parser.ArrayNode:
				nextStructured = true
			}
			if prevStructured || nextStructured {
				continue
			}
		}
		v, err := b.value(node, path, depth, level)
		if err != nil {
			return nil, err
		}
		pieces = append(pieces, v)
	}
	if len(pieces) == 1 {
		return pieces[0], nil
	}
	joined, err := consolidate(pieces, true, n.Line(), n.Col())
	if err != nil {
		je := err.(*JoinError)
		return nil, &Error{Kind: KindType, Message: je.Message, Path: pathText(path), Line: je.Line, Col: je.Col}
	}
	if len(joined) == 1 {
		return joined[0], nil
	}
	return NewConcat(joined, path, n.Line(), n.Col()), nil
}

// put is §2.2: a.b.c = v is a = {b: {c: v}}; a repeated key stacks the new
// value on top with fallback, in place (write).
func put(obj *Obj, keys Path, v Val, path Path) {
	for j := len(keys) - 1; j > 0; j-- {
		fm := newFieldMap()
		fm.Set(keys[j], NewSlot(keys[j], NewStack(v), joinPath(path, keys[:j+1]...), false, nil))
		v = NewObj(fm, false, false)
	}
	write(obj, keys[0], []Val{v}, path)
}

// Relativize is §7.1: an included file mounted at prefix. Every substitution
// path gets the prefix (and remembers its length, for the original-path
// lookup of §7.2); slot and concatenation paths move under the prefix.
func Relativize(v Object, prefix Path) *Obj {
	return relativize(v, prefix).(*Obj)
}

func relativize(v Val, prefix Path) Val {
	switch x := v.(type) {
	case *Subst:
		return NewSubst(joinPath(prefix, x.Path...), x.Optional, x.PrefixLen+len(prefix), x.ListSuffix, x.Line, x.Col, nil)
	case *Concat:
		pieces := make([]Val, len(x.Pieces))
		for i, p := range x.Pieces {
			pieces[i] = relativize(p, prefix)
		}
		return NewConcat(pieces, joinPath(prefix, x.FPath...), x.Line, x.Col)
	case *Lst:
		items := make([]Val, len(x.Items))
		for i, it := range x.Items {
			items[i] = relativize(it, prefix)
		}
		return NewLst(items, x.Built)
	case Object:
		fm := newFieldMap()
		for _, k := range x.FieldKeys() {
			s := x.GetField(k)
			es := s.Stack.E()
			out := make([]Val, len(es))
			for i, e := range es {
				out[i] = relativize(e, prefix)
			}
			fm.Set(k, NewSlot(k, NewStack(out...), joinPath(prefix, s.Path...), false, nil))
		}
		return NewObj(fm, x.Flag(), false)
	}
	return v
}

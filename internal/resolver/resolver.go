// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// Package resolver is go.hocon's resolver boundary: the public value types
// (ObjectVal, ArrayVal, ScalarVal, Kept) and the entry points the hocon
// package calls (BuildTree, ResolveTree, Resolve, MergeTrees, TreeFromObject;
// bridge.go). The algorithm is xx.hocon docs/resolution-model.md, in
// internal/resolver/window.
package resolver

import (
	"fmt"
	"sort"
	"strings"

	"github.com/o3co/go.hocon/internal/resolver/window"
)

// Val is a resolved value.
type Val interface{ val() }

// ObjectVal is a resolved object with ordered keys.
type ObjectVal struct {
	keys        []string
	values      map[string]Val
	priorValues map[string]Val
	// flag is ignoresFallbacks (resolution-model §1.2) of the object a resolve
	// made this from, kept so that a resolved Config merged again (§8.3) gives
	// what one resolve of the same text gives.
	flag bool
	// weight is the §10.3 written-out weight of a §5.5 result's base, when
	// this object is one (KeptWeight); 0 otherwise.
	weight int
}

func (o *ObjectVal) val() {}

func newObjectVal() *ObjectVal {
	return &ObjectVal{values: make(map[string]Val), priorValues: make(map[string]Val)}
}

func (o *ObjectVal) set(key string, v Val) {
	if _, exists := o.values[key]; !exists {
		o.keys = append(o.keys, key)
	}
	o.values[key] = v
}

func (o *ObjectVal) Get(key string) (Val, bool) {
	v, ok := o.values[key]
	return v, ok
}

func (o *ObjectVal) Keys() []string {
	r := make([]string, len(o.keys))
	copy(r, o.keys)
	return r
}

// NewObjectVal creates an empty ObjectVal (exported for use by hocon package).
func NewObjectVal() *ObjectVal { return newObjectVal() }

// Set adds or replaces a key (exported).
func (o *ObjectVal) Set(key string, v Val) { o.set(key, v) }

// GetVal returns the value for key (exported).
func (o *ObjectVal) GetVal(key string) (Val, bool) { return o.Get(key) }

// SetPrior records a "prior value" for key. Nothing reads it since the
// resolver window; removed with the old fold code.
func (o *ObjectVal) SetPrior(key string, v Val) {
	o.priorValues[key] = v
}

// GetPrior returns the prior value associated with key, if any.
func (o *ObjectVal) GetPrior(key string) (Val, bool) {
	v, ok := o.priorValues[key]
	return v, ok
}

// ArrayVal is a resolved array.
type ArrayVal struct{ Elements []Val }

func (a *ArrayVal) val() {}

// ScalarType discriminates the kind of scalar value.
type ScalarType int

const (
	ScalarString ScalarType = iota
	ScalarNumber
	ScalarBoolean
	ScalarNull
)

// ScalarVal holds a resolved primitive as its raw string representation
// plus a type discriminant. The raw string is what appeared in the source
// (or was produced by concatenation / env var lookup).
type ScalarVal struct {
	// Raw is the scalar's string representation. For unquoted tokens this is
	// the literal source text. For quoted strings the lexer has already
	// decoded escape sequences, so Raw contains the decoded value.
	Raw  string
	Type ScalarType
	// Separator is no longer set by the resolver; kept until the old resolver
	// is removed.
	Separator bool
	// unquoted marks a string a resolve made from an unquoted one (§1.3 rule 3
	// drops only unquoted whitespace after a list or an object), kept so that
	// a resolved Config merged again gives what one resolve gives.
	unquoted bool
}

func (s *ScalarVal) val() {}

// Result is the output of Resolve.
type Result struct {
	Root *ObjectVal
}

// CheckDepth holds root, the result or the part of it the caller keeps, to
// the nesting-depth limit (go.hocon#233): no value of the config nests more
// than window.MaxDepth objects and lists. It runs after resolution for every
// caller (Options.DeferDepthCheck only lets ResolveWith run it on what it
// keeps).
//
// Values are shared (a substitution's result is reused wherever it is
// spliced), so heights are memoized per value and the walk is linear in the
// values, not in the tree they unfold to; it is iterative, so neither a deep
// value nor its own check can exhaust the stack.
func (res *Result) CheckDepth(root *ObjectVal) error {
	heights := map[Val]int{}
	kids := func(v Val) ([]Val, int) {
		switch t := v.(type) {
		case *ObjectVal:
			out := make([]Val, 0, len(t.keys))
			for _, k := range t.keys {
				out = append(out, t.values[k])
			}
			return out, 1
		case *ArrayVal:
			return t.Elements, 1
		case *Kept:
			return t.Parts, 0 // joined at its own level
		}
		return nil, 0
	}
	height := func(v Val) int {
		if _, ok := heights[v]; !ok {
			type frame struct {
				v       Val
				kids    []Val
				next    int
				level   int
				tallest int
			}
			open := func(x Val) frame { k, l := kids(x); return frame{v: x, kids: k, level: l} }
			stack := []frame{open(v)}
			for len(stack) > 0 {
				top := &stack[len(stack)-1]
				if top.next < len(top.kids) {
					kid := top.kids[top.next]
					top.next++
					if n, ok := heights[kid]; ok {
						top.tallest = max(top.tallest, n)
					} else if _, isScalar := kid.(*ScalarVal); isScalar {
						continue
					} else {
						stack = append(stack, open(kid))
					}
					continue
				}
				n := top.level + top.tallest
				heights[top.v] = n
				stack = stack[:len(stack)-1]
				if len(stack) > 0 {
					stack[len(stack)-1].tallest = max(stack[len(stack)-1].tallest, n)
				}
			}
		}
		return heights[v]
	}
	// The root's values may be MaxDepth tall: the root itself is level 0.
	if height(root) <= window.MaxDepth+1 {
		return nil
	}
	// Name the path to the first container past the limit: down the tallest
	// child from the root (level 0), counting the objects and lists entered.
	var path []string
	v, depth := Val(root), 0
	for depth <= window.MaxDepth {
		ks, _ := kids(v)
		best := 0
		for i := range ks {
			if height(ks[i]) > height(ks[best]) {
				best = i
			}
		}
		if o, ok := v.(*ObjectVal); ok {
			path = append(path, o.keys[best])
		}
		v = ks[best]
		if _, level := kids(v); level == 1 {
			depth++
		}
	}
	return &ResolveError{Path: strings.Join(path, "."), Message: fmt.Sprintf(
		"nesting too deep: the resolved value would be nested more than %d levels of objects and arrays (go.hocon#233)", window.MaxDepth)}
}

// Options controls resolution behavior.
type Options struct {
	// BaseDir is the directory for resolving relative include paths.
	// Defaults to os.Getwd().
	BaseDir string
	// Fallback is unused since the resolver window; removed with the old
	// resolver.
	Fallback *ObjectVal
	// PackageLookup, if non-nil, is called for package(...) includes. It
	// receives the identifier and file and returns the registered HOCON
	// source bytes, or (nil, non-nil error) on miss. The error says why (a
	// registry miss carries its import hint) and must not repeat the
	// package(...) context: the resolver adds it. When nil, a package include
	// is a ResolveError.
	PackageLookup func(identifier, file string) ([]byte, error)
	// UseSystemEnvironment, when false, disables the environment lookup of
	// resolution-model §7.2 step 3 (E12 ResolveOptions.UseSystemEnvironment).
	UseSystemEnvironment bool
	// AllowUnresolved keeps what cannot be resolved in place as Kept values
	// instead of returning a ResolveError (resolution-model §8.2).
	AllowUnresolved bool
	// DeferDepthCheck leaves the nesting-depth check of the result to the
	// caller (Result.CheckDepth), for a caller that drops part of the result
	// first (ResolveWith keeps only the receiver's paths).
	DeferDepthCheck bool
}

// ResolveError wraps resolution failures.
type ResolveError struct {
	Message  string
	Path     string
	Line     int
	Col      int
	FilePath string
	// Cause is the underlying error that triggered this resolve error, if any.
	// Callers can use errors.Is/As to inspect the root cause.
	Cause error
	// Kind is what kind of failure this is (the hocon package maps a parse
	// kind to a ParseError and a NotResolved kind to ErrNotResolved).
	Kind ErrorKind
}

func (e *ResolveError) Error() string {
	if e.Path != "" {
		return fmt.Sprintf("resolve error at path %q: %s", e.Path, e.Message)
	}
	return "resolve error: " + e.Message
}

// Unwrap returns the underlying cause, enabling errors.Is/As traversal.
func (e *ResolveError) Unwrap() error {
	return e.Cause
}

// ContainsPlaceholders reports whether tree holds a Kept value anywhere.
func ContainsPlaceholders(tree *ObjectVal) bool {
	return valContainsPlaceholders(tree)
}

func valContainsPlaceholders(v Val) bool {
	switch t := v.(type) {
	case *Kept:
		return true
	case *ObjectVal:
		for _, k := range t.keys {
			if valContainsPlaceholders(t.values[k]) {
				return true
			}
		}
	case *ArrayVal:
		for _, e := range t.Elements {
			if valContainsPlaceholders(e) {
				return true
			}
		}
	}
	return false
}

// propsToObjectVal converts a flat map[string]string (from a .properties file)
// into a nested *ObjectVal applying the HOCON.md L1485 "object wins" rule.
//
// Keys are processed in sorted order (sort.Strings) so conflict resolution is
// deterministic regardless of the input line order in the .properties file
// (per HOCON.md L1476–1479: Java properties do not preserve file order). The
// sort guarantees parent paths (e.g. "a") are processed before child paths
// (e.g. "a.b"), so the only conflict shape that surfaces at iteration time is
// non-leaf-meets-existing-scalar — handled by replacing the scalar with a new
// object and descending (the string is discarded per L1487 "object wins throws
// out at most one value, the string"). The reverse case (leaf scalar meets
// existing object) cannot occur under this ordering.
func propsToObjectVal(props map[string]string) *ObjectVal {
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	root := newObjectVal()
	for _, key := range keys {
		value := props[key]
		parts := strings.Split(key, ".")
		cur := root
		for i, part := range parts {
			if i == len(parts)-1 {
				// Leaf: sort.Strings above guarantees parent paths process
				// before child paths, so an existing object at this slot
				// cannot occur — object-wins (HOCON.md L1485) is enforced
				// by the non-leaf scalar-replace branch below.
				cur.set(part, &ScalarVal{Raw: value, Type: ScalarString})
				break
			}
			existing, has := cur.values[part]
			if !has {
				child := newObjectVal()
				cur.set(part, child)
				cur = child
				continue
			}
			if child, isObj := existing.(*ObjectVal); isObj {
				cur = child
				continue
			}
			// Existing value is a scalar but we need to descend: replace the
			// scalar with a new object (object wins, scalar discarded per
			// HOCON.md L1487).
			child := newObjectVal()
			cur.set(part, child)
			cur = child
		}
	}
	return root
}

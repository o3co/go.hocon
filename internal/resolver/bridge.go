// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package resolver

// The boundary between go.hocon's public value types and the resolver
// (internal/resolver/window, the o3co resolution model). Phase 1, BuildTree,
// turns an AST into a window tree that keeps every assignment (includes
// expanded). Phase 2, ResolveTree, resolves it and returns public values.
// Between the two a Tree is opaque to callers: Config combines trees with
// MergeTrees and looks into one only through PendingView, where every value
// not resolved yet is a Kept value.
//
// Vocabulary is translated here and nowhere else: window values become
// ObjectVal / ArrayVal / ScalarVal / Kept, window errors become ResolveError,
// and the files, packages and .properties an include names are loaded here
// (includer), so the window package does no IO.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/o3co/go.hocon/internal/parser"
	"github.com/o3co/go.hocon/internal/properties"
	"github.com/o3co/go.hocon/internal/resolver/window"
)

// ErrorKind is what kind of failure a ResolveError reports.
type ErrorKind int

const (
	// KindResolve is a substitution that cannot be resolved (undefined, a
	// cycle), an include failure, or a depth guard.
	KindResolve ErrorKind = iota
	// KindParse is a parse error found while building the tree (a += or an
	// include with substitutions inside a list value, resolution-model §2.3).
	KindParse
	// KindType is a concatenation of values of the wrong kinds (WrongType).
	KindType
	// KindNotResolved is a lookup that met a value kept unresolved under
	// AllowUnresolved (resolution-model §8.2).
	KindNotResolved
	// KindLimit is a limit after a cycle break, or on the size of a value
	// (resolution-model §10.3, §10.4).
	KindLimit
)

// Tree is an unresolved document: every assignment kept (includes expanded),
// no substitution resolved. Opaque outside this package.
type Tree struct{ root window.Object }

// IsResolved reports whether the tree needs no resolving.
func (t *Tree) IsResolved() bool { return t.root.IsResolved() }

// KeptKind is what a Kept value stands for.
type KeptKind int

const (
	// KeptSubstitution is a substitution kept unresolved (Path, Optional).
	KeptSubstitution KeptKind = iota
	// KeptConcatenation is a concatenation kept unresolved (Parts: its pieces).
	KeptConcatenation
	// KeptMerge is a merge stack kept as a value of its own (Parts: its
	// entries, top first).
	KeptMerge
	// KeptStack is a field that keeps several entries (Parts: top first).
	KeptStack
)

// Kept is a value not resolved yet, in a pending view or in a result
// resolved with AllowUnresolved.
type Kept struct {
	Kind     KeptKind
	Path     []string
	Optional bool
	Parts    []Val
	// weight is the §10.3 written-out weight of the kept form, computed on the
	// resolver's values (a §5.5 result weighed as its base).
	weight int64
}

func (k *Kept) val() {}

// KeptWeight is the written-out weight of v (resolution-model §10.3): a
// scalar 1 + ⌊UTF-8 bytes / 16⌋, a list 1 + its items, an object 1 + its
// fields, a kept value 1 + its parts. An object a substitution returned
// (§5.5) is weighed as the object it wraps. It stops where window.Weigher does.
func KeptWeight(v Val) int64 {
	switch t := v.(type) {
	case *Kept:
		return t.weight
	case *ObjectVal:
		if t.weight > 0 {
			return t.weight
		}
		n := int64(1)
		for _, k := range t.keys {
			n = window.AddWeight(n, KeptWeight(t.values[k]))
		}
		return n
	case *ArrayVal:
		n := int64(1)
		for _, e := range t.Elements {
			n = window.AddWeight(n, KeptWeight(e))
		}
		return n
	case *ScalarVal:
		return 1 + int64(len(t.Raw)/16)
	}
	return 1
}

// lookupEnv is the environment of a resolve (§7.2 step 3), nil when it is
// not consulted.
func lookupEnv(use bool) func(string) (string, bool) {
	if use {
		return os.LookupEnv
	}
	return nil
}

// BuildTree is phase 1: the document's tree, substitutions unresolved,
// includes expanded (each included file built on its own).
func BuildTree(root *parser.ObjectNode, opts Options) (*Tree, error) {
	inc := &includer{opts: opts, stack: &[]string{}}
	obj, err := window.Build(root, inc, 0)
	if err != nil {
		return nil, translate(err, "")
	}
	window.Freeze(obj)
	return &Tree{root: obj}, nil
}

// ResolveTree is phase 2: the resolved document. Under AllowUnresolved the
// result may hold Kept values.
func ResolveTree(t *Tree, opts Options) (*Result, error) {
	return resolveWritten(t, nil, opts)
}

// resolveWritten is ResolveTree with what the caller wrote, when that is not t.
func resolveWritten(t *Tree, written []window.Object, opts Options) (*Result, error) {
	out, err := window.Resolve(t.root, window.Options{
		LookupEnv:       lookupEnv(opts.UseSystemEnvironment),
		AllowUnresolved: opts.AllowUnresolved,
		Written:         written,
	})
	if err != nil {
		return nil, translate(err, "")
	}
	res := &Result{Root: toObjectVal(out)}
	if err := res.checkDepth(); err != nil {
		return nil, err
	}
	return res, nil
}

// ResolveTreeWith resolves receiver with each substitution looked up in
// source instead of receiver (§8.4). nil is an empty source. If something is
// left unresolved (AllowUnresolved), left is the tree of the result, in which
// what was found is in place; else it is nil.
func ResolveTreeWith(receiver *Tree, source *ObjectVal, opts Options) (res *Result, left *Tree, err error) {
	if source == nil {
		source = newObjectVal()
	}
	src := treeFromObject(source, nil, true)
	window.Freeze(src)
	window.Finish(src)
	replaced := func(mode window.ReplaceMode) *Tree {
		return &Tree{root: window.Replace(receiver.root, src, lookupEnv(opts.UseSystemEnvironment), mode)}
	}
	res, err = resolveWritten(replaced(window.ForResolving), []window.Object{receiver.root, src}, opts)
	if err != nil {
		return nil, nil, err
	}
	if ContainsPlaceholders(res.Root) {
		left = replaced(window.ForKeeping)
	}
	return res, left, nil
}

// Resolve is both phases, as the default parse does: the environment
// consulted, nothing kept unresolved.
func Resolve(root *parser.ObjectNode, opts Options) (*Result, error) {
	t, err := BuildTree(root, opts)
	if err != nil {
		return nil, err
	}
	opts.UseSystemEnvironment = true
	opts.AllowUnresolved = false
	return ResolveTree(t, opts)
}

// MergeTrees is §8.3 withFallback: the receiver's root on top of the
// fallback's, by the §2.1 rules, with the receiver's keys first at every
// merged level.
func MergeTrees(receiver, fallback *Tree) *Tree {
	return &Tree{root: window.WithFallback(receiver.root, fallback.root)}
}

// MergeResolved is MergeTrees for two resolved objects, on the public values:
// neither holds a substitution, so the merge is F2, F5 and F6 of §2.1 only.
// Values are shared (ObjectVal), and so is the result: only objects that both
// sides hold are made anew, each pair once, where a tree would hold every
// shared value once per place. nil is an empty object (the zero Config).
func MergeResolved(receiver, fallback *ObjectVal) *ObjectVal {
	if receiver == nil {
		receiver = newObjectVal()
	}
	if fallback == nil {
		return receiver
	}
	m := resolvedMerge{}
	return m.merge(receiver, fallback).(*ObjectVal)
}

type resolvedMerge map[[2]*ObjectVal]*ObjectVal

func (m resolvedMerge) merge(top, below Val) Val {
	t, ok := top.(*ObjectVal)
	if !ok || t.flag { // F2
		return top
	}
	b, ok := below.(*ObjectVal)
	if !ok { // F6
		out := *t
		out.flag = true
		return &out
	}
	pair := [2]*ObjectVal{t, b}
	if out := m[pair]; out != nil {
		return out
	}
	out := newObjectVal() // F5
	out.flag = b.flag
	for _, k := range t.keys {
		v := t.values[k]
		if other, both := b.values[k]; both {
			v = m.merge(v, other)
		}
		out.set(k, v)
	}
	for _, k := range b.keys {
		if _, both := t.values[k]; !both {
			out.set(k, b.values[k])
		}
	}
	m[pair] = out
	return out
}

// TreeFromObject is a resolved object as a tree (a .properties include, a
// resolved Config handed to WithFallback). A string counts as
// quoted, as in Lightbend's fromAnyRef and .properties parsing, unless a
// resolve made it from an unquoted one; an object ignores fallbacks when a
// resolve made it from one that does. nil is an empty object (the zero
// Config).
//
// A field knows its path, so a value shared by several places is converted
// once per place.
func TreeFromObject(o *ObjectVal) *Tree {
	if o == nil {
		o = newObjectVal()
	}
	obj := treeFromObject(o, nil, false)
	window.Freeze(obj)
	return &Tree{root: obj}
}

// treeFromObject converts o at path. copied: a source whose values
// substitutions copy, so none of its objects ignores fallbacks (§5.5).
func treeFromObject(o *ObjectVal, path window.Path, copied bool) *window.Obj {
	fm := &window.FieldMap{M: map[string]*window.Slot{}}
	for _, k := range o.keys {
		p := append(append(window.Path(nil), path...), k)
		fm.Set(k, window.NewSlot(k, window.NewStack(fromPublic(o.values[k], p, copied)), p, false, nil))
	}
	return window.NewObj(fm, o.flag && !copied, false)
}

func fromPublic(v Val, path window.Path, copied bool) window.Val {
	switch t := v.(type) {
	case *ObjectVal:
		return treeFromObject(t, path, copied)
	case *ArrayVal:
		items := make([]window.Val, len(t.Elements))
		for i, e := range t.Elements {
			items[i] = fromPublic(e, path, false)
		}
		return window.NewLst(items, false)
	case *ScalarVal:
		return window.NewScalar(t.Raw, window.ScalarType(t.Type), !t.unquoted)
	}
	// A Kept value is never handed back: TreeFromObject takes resolved
	// objects only.
	return window.NewScalar("", window.ScalarNull, true)
}

// PendingView is a tree as public values: an object with a single assignment
// is walked into, a resolved value is converted, and anything else (a
// substitution, a concatenation, a field with several assignments left) is a
// Kept value, also inside a list.
func (t *Tree) PendingView() *ObjectVal {
	return pendingView(t.root)
}

func pendingView(o window.Object) *ObjectVal {
	out := newObjectVal()
	out.flag = o.Flag()
	for _, k := range o.FieldKeys() {
		st := o.GetField(k).Stack.E()
		if len(st) == 1 {
			if child, ok := st[0].(window.Object); ok {
				out.set(k, pendingView(child))
				continue
			}
			if window.IsResolved(st[0]) {
				out.set(k, toVal(st[0]))
				continue
			}
		}
		out.set(k, keptField(st))
	}
	return out
}

// toObjectVal is a resolve result as public values.
func toObjectVal(o window.Object) *ObjectVal {
	return toVal(o).(*ObjectVal)
}

// toVal is a resolver value as a public value; what stays unresolved is a
// Kept value.
func toVal(v window.Val) Val {
	return (&converter{}).val(v, false)
}

// converter converts each value once: the resolver shares values (a
// substitution's result is reused wherever it is spliced), and so does the
// result, so converting it is linear in the values, not in the tree they
// unfold to.
type converter struct {
	memo    map[uint64]Val
	cleared map[uint64]Val
	weigher window.Weigher
}

// val converts v. With clear, every object reached through fields has its
// flag cleared: v is the base of a resolved §5.5 result, which is that base
// with every flag cleared at every level (window.Substituted), converted
// once per base.
func (c *converter) val(v window.Val, clear bool) Val {
	if l, ok := v.(*window.Lst); ok {
		v = l.Source()
	}
	memo := &c.memo
	if clear {
		memo = &c.cleared
	}
	switch v.(type) {
	case window.Object, *window.Lst:
		if out, ok := (*memo)[v.ID()]; ok {
			return out
		}
	}
	out := c.convert(v, clear)
	switch v.(type) {
	case window.Object, *window.Lst:
		if *memo == nil {
			*memo = map[uint64]Val{}
		}
		(*memo)[v.ID()] = out
	}
	return out
}

// flagged is the converted object v with flag, and the same fields. A wrapper has
// a flag of its own (F6), whatever that of the object under it is.
func (c *converter) flagged(v Val, flag bool) Val {
	o := v.(*ObjectVal)
	if o.flag == flag {
		return o
	}
	cp := *o
	cp.flag = flag
	return &cp
}

func (c *converter) convert(v window.Val, clear bool) Val {
	switch t := v.(type) {
	case *window.Scalar:
		return &ScalarVal{Raw: t.Raw, Type: ScalarType(t.Type), unquoted: t.IsUnquotedString()}
	case *window.Lst:
		els := make([]Val, len(t.Items))
		for i, it := range t.Items {
			els[i] = c.val(it, false)
		}
		return &ArrayVal{Elements: els}
	case window.Object:
		if sub, ok := t.(*window.Substituted); ok && window.IsResolved(sub) {
			return c.val(sub.Inner, true)
		}
		if cp, ok := t.(*window.Copied); ok {
			return c.flagged(c.val(cp.Inner, clear || cp.Clear), t.Flag() && !clear)
		}
		if f, ok := t.(*window.Flagged); ok {
			return c.flagged(c.val(f.Inner, clear || f.Clear), !clear)
		}
		out := newObjectVal()
		out.flag = t.Flag() && !clear
		for _, k := range t.FieldKeys() {
			st := t.GetField(k).Stack.E()
			if len(st) == 1 {
				out.set(k, c.val(st[0], clear))
			} else {
				out.set(k, c.field(st))
			}
		}
		if sub, ok := t.(*window.Substituted); ok {
			// §10.3: a §5.5 result met directly is weighed as its base.
			out.weight = c.weigher.Weight(sub.Base)
		}
		return out
	case *window.Subst:
		return &Kept{Kind: KeptSubstitution, Path: append([]string(nil), t.Path...), Optional: t.Optional, weight: 1}
	case *window.Concat:
		return c.pieces(t.Pieces, v)
	case *window.Unresolved:
		switch {
		case t.Pieces != nil:
			return c.pieces(t.Pieces, v)
		case t.Stack != nil:
			parts := make([]Val, len(t.Stack))
			for i, e := range t.Stack {
				parts[i] = c.val(e, false)
			}
			return &Kept{Kind: KeptMerge, Parts: parts, weight: c.weigher.Weight(v)}
		default:
			return c.val(t.Value, false)
		}
	}
	return &Kept{Kind: KeptMerge, weight: 1}
}

func (c *converter) pieces(pieces []window.Val, v window.Val) *Kept {
	parts := make([]Val, len(pieces))
	for i, p := range pieces {
		parts[i] = c.val(p, false)
	}
	return &Kept{Kind: KeptConcatenation, Parts: parts, weight: c.weigher.Weight(v)}
}

// keptField is a field's stack: one kept entry is that entry, several are a
// KeptStack.
func keptField(st []window.Val) Val {
	if len(st) == 1 {
		return toVal(st[0])
	}
	return (&converter{}).field(st)
}

// field is a field that keeps several entries: a KeptStack. Its entries
// weigh as they are; the object holding the field counts its own 1
// (resolution-model §10.3).
func (c *converter) field(st []window.Val) Val {
	parts := make([]Val, len(st))
	for i, e := range st {
		parts[i] = c.val(e, false)
	}
	return &Kept{Kind: KeptStack, Parts: parts, weight: c.weigher.Sum(st)}
}

// translate is a window (or include) error as a ResolveError; filePath names
// the included file it came from, "" for the document itself.
func translate(err error, filePath string) error {
	var we *window.Error
	if !errors.As(err, &we) {
		return err
	}
	kind := KindResolve
	switch we.Kind {
	case window.KindParse:
		kind = KindParse
	case window.KindType:
		kind = KindType
	case window.KindNotResolved:
		kind = KindNotResolved
	case window.KindLimit:
		kind = KindLimit
	}
	return &ResolveError{Message: we.Message, Path: we.Path, Line: we.Line, Col: we.Col, FilePath: filePath, Kind: kind}
}

// includer loads what an include names (window.Includer): files relative to
// BaseDir (file() ones relative to the working directory), packages through
// PackageLookup, and .properties files. Each included HOCON document is
// built on its own, with its own directory, and the include stack is shared
// to find a circular include.
type includer struct {
	opts  Options
	stack *[]string
}

// includeExtensions is the order an extension-less include probes, each
// file merged on top of the ones before (.conf highest).
var includeExtensions = []string{".properties", ".json", ".conf"}

// Include loads an include directive's tree; level is how deep its site is
// (window.Includer).
func (in *includer) Include(inc *parser.IncludeNode, level int) (window.Object, error) {
	if inc.IsPackage {
		return in.loadPackage(inc.PkgID, inc.PkgFile, level)
	}
	path := inc.Path
	if !filepath.IsAbs(path) {
		if inc.IsFile {
			// file() includes resolve relative to the process working
			// directory, not to the including file's directory.
			wd, err := os.Getwd()
			if err != nil {
				return nil, &ResolveError{Message: "cannot determine working directory: " + err.Error()}
			}
			path = filepath.Join(wd, path)
		} else {
			path = filepath.Join(in.opts.BaseDir, path)
		}
	}
	if filepath.Ext(path) != "" {
		return in.loadFile(path, inc.Required, level)
	}
	// No extension: probe every known extension and merge all found files.
	merged := window.NewObj(nil, false, false)
	found := false
	for _, ext := range includeExtensions {
		p := path + ext
		if _, err := os.Stat(p); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, &ResolveError{Message: "cannot stat include file: " + err.Error(), FilePath: p}
		}
		obj, err := in.loadFile(p, true, level)
		if err != nil {
			return nil, err
		}
		found = true
		window.MergeIncluded(merged, obj, nil)
	}
	if !found && inc.Required {
		return nil, &ResolveError{
			Message:  fmt.Sprintf("cannot read include file: no file found for %q (tried %v)", inc.Path, includeExtensions),
			FilePath: path,
		}
	}
	window.Freeze(merged)
	return merged, nil
}

func emptyTree() window.Object {
	o := window.NewObj(nil, false, false)
	window.Freeze(o)
	return o
}

// loadFile reads, parses and builds one included file, at the level of its
// include site. When required is false a missing file is an empty object.
func (in *includer) loadFile(path string, required bool, level int) (window.Object, error) {
	canonical := filepath.Clean(path)
	if abs, err := filepath.Abs(canonical); err == nil {
		canonical = abs
	}
	for _, p := range *in.stack {
		if p == canonical {
			return nil, &ResolveError{Message: fmt.Sprintf("circular include: %s", path), FilePath: path}
		}
	}
	*in.stack = append(*in.stack, canonical)
	defer func() { *in.stack = (*in.stack)[:len(*in.stack)-1] }()

	data, err := os.ReadFile(path)
	if err != nil {
		if !required && os.IsNotExist(err) {
			return emptyTree(), nil
		}
		return nil, &ResolveError{Message: "cannot read include file: " + err.Error(), FilePath: path}
	}
	if filepath.Ext(path) == ".properties" {
		props, err := properties.Parse(string(data))
		if err != nil {
			return nil, &ResolveError{Message: "cannot parse include file: " + err.Error(), FilePath: path, Kind: KindParse}
		}
		for key := range props {
			// Each segment before the last implies an object.
			if level+strings.Count(key, ".") > window.MaxDepth {
				return nil, &ResolveError{FilePath: path, Path: key, Message: fmt.Sprintf(
					"nesting too deep: the resolved value would be nested more than %d levels of objects and arrays (go.hocon#233)", window.MaxDepth)}
			}
		}
		return TreeFromObject(propsToObjectVal(props)).root, nil
	}
	ast, err := parseIncluded(data, path)
	if err != nil {
		return nil, err
	}
	child := &includer{opts: in.opts, stack: in.stack}
	child.opts.BaseDir = filepath.Dir(path)
	obj, err := window.Build(ast, child, level)
	if err != nil {
		return nil, translate(err, path)
	}
	window.Freeze(obj)
	return obj, nil
}

// parseIncluded parses an included document. An error names the document it is
// in and keeps its position there; the parser's own type stays inside.
func parseIncluded(data []byte, path string) (*parser.ObjectNode, error) {
	ast, err := parser.ParseBytes(data)
	if err == nil {
		return ast, nil
	}
	if errors.Is(err, parser.ErrArrayAtRoot) {
		return nil, &ResolveError{
			Message:  "included file has array at file root — an included file must contain an object, not an array (HOCON.md L993-994)",
			FilePath: path,
			Cause:    err,
		}
	}
	out := &ResolveError{Message: err.Error(), FilePath: path, Kind: KindParse}
	var pe *parser.Error
	if errors.As(err, &pe) {
		out.Message, out.Line, out.Col = pe.Message, pe.Line, pe.Col
	}
	return nil, out
}

// loadPackage resolves a package(...) include (E11) through PackageLookup. A
// lookup miss is always a hard error (E11 decision 4).
func (in *includer) loadPackage(identifier, file string, level int) (window.Object, error) {
	cycleKey := fmt.Sprintf("package:%d:%s:%s", len(identifier), identifier, file)
	for _, p := range *in.stack {
		if p == cycleKey {
			return nil, &ResolveError{Message: fmt.Sprintf("circular include: package(%q, %q)", identifier, file)}
		}
	}
	*in.stack = append(*in.stack, cycleKey)
	defer func() { *in.stack = (*in.stack)[:len(*in.stack)-1] }()

	if in.opts.PackageLookup == nil {
		return nil, &ResolveError{Message: fmt.Sprintf("package(%q, %q): no package lookup configured", identifier, file)}
	}
	content, err := in.opts.PackageLookup(identifier, file)
	if err != nil {
		return nil, &ResolveError{Message: fmt.Sprintf("package(%q, %q): %s", identifier, file, err.Error()), Cause: err}
	}
	virtualPath := fmt.Sprintf("package:%s:%s", identifier, file)
	ast, err := parseIncluded(content, virtualPath)
	if err != nil {
		return nil, err
	}
	// Nested file includes in package content resolve against the parent's
	// BaseDir.
	child := &includer{opts: in.opts, stack: in.stack}
	obj, err := window.Build(ast, child, level)
	if err != nil {
		var re *ResolveError
		if errors.As(err, &re) {
			// From a nested include: its kind, position and file stay.
			out := *re
			out.Message = fmt.Sprintf("in %s: %s", virtualPath, re.Message)
			if out.FilePath == "" {
				out.FilePath = virtualPath
			}
			return nil, &out
		}
		werr := translate(err, virtualPath)
		if wre, ok := werr.(*ResolveError); ok {
			wre.Message = fmt.Sprintf("in %s: %s", virtualPath, wre.Message)
		}
		return nil, werr
	}
	window.Freeze(obj)
	return obj, nil
}

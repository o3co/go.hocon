// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package resolver

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/o3co/go.hocon/internal/lexer"
	"github.com/o3co/go.hocon/internal/parser"
	"github.com/o3co/go.hocon/internal/properties"
)

// segTexts extracts the Text field from a slice of lexer.Segment into a []string.
// Used wherever the resolver needs plain string path segments.
func segTexts(segs []lexer.Segment) []string {
	out := make([]string, len(segs))
	for i, s := range segs {
		out[i] = s.Text
	}
	return out
}

// strSegs converts a []string into []lexer.Segment with zero positions.
// Used when constructing substPlaceholder from field keys (which are []string).
func strSegs(texts []string) []lexer.Segment {
	out := make([]lexer.Segment, len(texts))
	for i, t := range texts {
		out[i] = lexer.Segment{Text: t}
	}
	return out
}

// Val is a resolved value.
type Val interface{ val() }

// ObjectVal is a resolved object with ordered keys.
type ObjectVal struct {
	keys        []string
	values      map[string]Val
	priorValues map[string]Val // prior non-object values for optional-substitution fallback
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

// SetPrior records a "prior value" for key (used by E12 WithFallback to
// propagate fallback values as priors for self-reference lookback in phase 2).
func (o *ObjectVal) SetPrior(key string, v Val) {
	o.priorValues[key] = v
}

// GetPrior returns the prior value associated with key, if any.
func (o *ObjectVal) GetPrior(key string) (Val, bool) {
	v, ok := o.priorValues[key]
	return v, ok
}

// MergeUnresolved performs the E12 WithFallback merge of two unresolved trees.
// Receiver's keys win; on non-object collision (or when receiver is non-object),
// the fallback's value is recorded as a prior on the result for cross-layer
// self-reference lookback in phase 2. Both-object collisions recurse — unless
// a composition barrier is active at the key.
//
// Composition barrier (HOCON.md §Object Merge L1485, dr10): when the receiver
// has a non-object priorValues[k] from an earlier merge layer (e.g. the
// scalar in `obj.WithFallback(scalar).WithFallback(otherObj)`), the recursion
// into both-object collision is suppressed at that key and the fallback's
// object is discarded.  The barrier is signalled by receiver.priorValues[k]
// being non-object — no external bookkeeping required from callers.
// A substitution or concatenation there is no barrier: it may still give an
// object (`b = ${x}`, `b.c = 1`).
func MergeUnresolved(receiver, fallback *ObjectVal) *ObjectVal {
	if receiver == nil {
		return fallback
	}
	if fallback == nil {
		return receiver
	}
	result := newObjectVal()
	// 1. Seed with fallback keys (so receiver-only / new fallback-only keys
	//    co-exist).
	for _, k := range fallback.Keys() {
		v, _ := fallback.Get(k)
		result.set(k, v)
	}
	// Carry fallback's priorValues.
	for k, v := range fallback.priorValues {
		result.priorValues[k] = v
	}
	// 2. Apply receiver: receiver wins; on non-object collision capture
	//    fallback's value (existing) as prior for cross-layer self-ref lookback.
	for _, k := range receiver.Keys() {
		rv, _ := receiver.Get(k)
		if existing, hasExisting := result.values[k]; hasExisting {
			// both objects → recurse, but only when no composition barrier is in effect.
			// A composition barrier exists when the receiver already has a non-object
			// priorValues[k] from a previous merge (e.g. r.WithFallback(scalar).WithFallback(obj)):
			// the scalar in the middle layer bars subsequent object layers from contributing.
			// HOCON.md §Object Merge L1485 / dr10.
			if recObj, recOk := rv.(*ObjectVal); recOk {
				if existObj, existOk := existing.(*ObjectVal); existOk {
					// Check composition barrier: receiver's own prior for k is non-object.
					barrierActive := false
					if recPrior, hasPrior := receiver.priorValues[k]; hasPrior {
						if _, priorIsObj := recPrior.(*ObjectVal); !priorIsObj && !mayBeUndefined(recPrior) {
							barrierActive = true
						}
					}
					if !barrierActive {
						result.set(k, MergeUnresolved(recObj, existObj))
						continue
					}
					// Barrier active: receiver's object wins; discard fallback's object.
					// Do NOT update result.priorValues[k] — the existing prior (the scalar)
					// already represents the barrier and must not be overwritten by the object.
					_ = existObj // fallback's object is intentionally discarded
					result.set(k, rv)
					continue
				}
			}
			// non-object collision: receiver wins; capture fallback's
			// value (existing) as prior for cross-layer self-ref lookback.
			//
			// go.hocon#134: fold `existing` self-ref-free first. After the `+=`
			// desugar, a fallback's `+=` value is a `${?k} [...]` self-ref concat;
			// recording it raw makes the receiver's `${?k}` follow a prior that
			// still contains `${?k}`, recursing forever (stack overflow on
			// `items += "r"`.WithFallback(`items += "f"`)). foldOrSkipPrior with no
			// old prior folds the self-ref to a knownAbsent bottom (resolves to the
			// fallback's own base), so the receiver accumulates onto it →
			// ["f","r"]. Mirrors the fold discipline the include-merge applies.
			if folded, ok := foldOrSkipPrior(existing, k, nil); ok {
				result.priorValues[k] = folded
			}
		}
		result.set(k, rv)
	}
	// 3. Receiver's own priorValues take precedence over any priors propagated
	//    from fallback. This preserves the receiver's full self-reference
	//    history across iterated WithFallback calls — including priors that
	//    were installed by an earlier merge where the receiver itself was a
	//    merged result and a key came from that earlier fallback.
	//
	//    Exception: if the receiver's prior CONTAINS a knownAbsent sentinel
	//    anywhere in its value tree (detected by containsKnownAbsentSentinel,
	//    not a root-only check — sentinels produced by foldOptionalSelfRefAbsent
	//    can sit inside substPlaceholder, concatPlaceholder, ArrayVal, or
	//    ObjectVal containers), AND the result already has a real (non-absent)
	//    prior from the fallback, rehydrate the sentinel positions against the
	//    fallback prior. This ensures that
	//    `r = parse("a=${?a}1\na=${?a}2", deferred); f = parse("a=base", deferred);
	//    r.WithFallback(f).Resolve(...)` correctly feeds "base" as the prior
	//    seed for the double-self-ref fold, yielding "base12" rather than "12".
	for k, v := range receiver.priorValues {
		if containsKnownAbsentSentinel(v) {
			if fallbackPrior, hasExisting := result.priorValues[k]; hasExisting && !containsKnownAbsentSentinel(fallbackPrior) {
				// Receiver prior is a knownAbsent sentinel (produced by
				// foldOptionalSelfRefAbsent when no local prior existed at
				// BuildTree time). The fallback already supplied a real prior
				// for this key; rehydrate the sentinel against the fallback
				// prior so that deferred resolution chains the fallback value
				// through all assignments (xx.hocon#27 sr15).
				//
				// Example: receiver prior = concat(knownAbsent,"1"),
				// fallback prior = "base" → rehydrate → concat("base","1")
				// which resolves to "base1". That value becomes the effective
				// prior for the outer a=${?a}2, yielding "base12" overall.
				result.priorValues[k] = rehydrateSentinel(v, fallbackPrior)
				continue
			}
		}
		result.priorValues[k] = v
	}
	return result
}

// deepMerge merges src into dst (dst values take precedence for non-objects).
func deepMerge(dst, src *ObjectVal) *ObjectVal {
	return deepMergeAt(dst, src, nil, false)
}

// deepMergeAt is deepMerge with optional path-aware prior bookkeeping
// (S13a.12; ts/rs parity — their deep merges have been path-aware since
// v1.5.1). When savePriors is true, a non-object collision records the
// shadowed older (src) value as the prior for the child key, folded against
// the running prior with the child's FULL dotted key — so self-references in
// the newer value (exact or prefix, e.g. `${srv.foo.a}` inside srv's second
// definition) can look back at it. Phase-2 merges of resolved values and
// MergeUnresolved (which does its own prior bookkeeping) pass false and are
// byte-for-byte unchanged.
func deepMergeAt(dst, src *ObjectVal, pathPrefix []string, savePriors bool) *ObjectVal {
	return deepMergeTracked(dst, src, pathPrefix, savePriors, nil)
}

// deepMergeTracked is deepMergeAt; when composed is not nil it is set if the
// merge folded a prior or filled a sentinel. Without that, the result is no
// taller than its operands (depth.go).
func deepMergeTracked(dst, src *ObjectVal, pathPrefix []string, savePriors bool, composed *bool) *ObjectVal {
	note := func(changed bool) {
		if changed && composed != nil {
			*composed = true
		}
	}
	result := newObjectVal()
	// add all dst keys first
	for _, k := range dst.keys {
		result.set(k, dst.values[k])
	}
	// carry over priorValues from dst
	for k, v := range dst.priorValues {
		result.priorValues[k] = v
	}
	// merge src keys
	for _, k := range src.keys {
		sv := src.values[k]
		if dv, ok := result.values[k]; ok {
			// both object → merge
			if do, dok := dv.(*ObjectVal); dok {
				if so, sok := sv.(*ObjectVal); sok {
					result.values[k] = deepMergeTracked(do, so, append(append([]string{}, pathPrefix...), k), savePriors, composed)
					continue
				}
			}
			if savePriors {
				childKey := segmentsToKey(append(append([]string{}, pathPrefix...), k))
				if folded, doSave := foldOrSkipPrior(sv, childKey, result.priorValues[k]); doSave {
					note(folded != sv)
					result.priorValues[k] = folded
				}
			}
			// #134: dst's value chains off an outer `${?k}` (a desugared `+=`
			// folded to a knownAbsent sentinel in an include child). deepMerge is
			// called as deepMerge(included, existing) — "included on top" — so the
			// sentinel lives on dst (the later include) and must be filled with src
			// (the earlier value) to preserve document order: earlier elements
			// first, then the later include's appended elements.
			if containsKnownAbsentSentinel(dv) {
				result.values[k] = rehydrateSentinel(dv, sv)
				note(result.values[k] != dv)
				continue
			}
			// #135: dst's value is a deferred `+=` chain that still carries a LIVE
			// self-ref `${?…k}` (the include child no longer resolves it). deepMerge
			// is "included(dst) on top", so dst is the later include and src the
			// earlier one. Keep dst's live value and record src's FULL contribution
			// as the self-ref prior — mirroring the top-level include-merge stitch:
			//   - foldedSrc folds src's value self-ref-free against src's OWN
			//     within-file prior (src.priorValues[k]), so a multi-`+=` block in
			//     the earlier include keeps its chain bottom (e.g. both a1 AND a2),
			//     not just its last assignment.
			//   - if dst carries its own within-file chain (dst.priorValues[k],
			//     bottomed at ⊥), stitch it onto foldedSrc so the later include's
			//     elements append after the earlier ones.
			// The live ${?…k} then resolves against this prior on the single
			// top-level pass. (The eager model handled this via the sentinel branch
			// above.)
			if fullKey, isSelfRef := selfRefFullKey(dv, k); isSelfRef {
				if foldedSrc, ok := foldOrSkipPrior(sv, fullKey, src.priorValues[k]); ok {
					if dstPrior, has := dst.priorValues[k]; has {
						result.priorValues[k] = rehydrateSentinel(dstPrior, foldedSrc)
						note(true)
					} else {
						result.priorValues[k] = foldedSrc
						note(foldedSrc != sv)
					}
				}
				continue
			}
			// dst wins — skip
			continue
		}
		result.set(k, sv)
	}
	// carry over priorValues from src (dst's take precedence)
	for k, v := range src.priorValues {
		if _, exists := result.priorValues[k]; !exists {
			result.priorValues[k] = v
		}
	}
	return result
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
	// Separator is true when this scalar is a parser-synthesized whitespace
	// run between concatenated value tokens (carried from ScalarNode.Separator).
	// isSeparator uses it to strip the run for object/array concat (S10.14)
	// while preserving it verbatim for string concat (S10.5, go.hocon#132).
	Separator bool
}

func (s *ScalarVal) val() {}

// Result is the output of Resolve.
type Result struct {
	Root *ObjectVal
	// mayBeTooDeep is set when the result could be deeper than maxDepth, so
	// a deferred check has to walk it (CheckDepth).
	mayBeTooDeep bool
}

// CheckDepth holds root, the result or the part of it the caller keeps, to
// the nesting-depth limit; for a caller that set Options.DeferDepthCheck.
func (res *Result) CheckDepth(root *ObjectVal) error {
	if !res.mayBeTooDeep {
		return nil
	}
	if k, deep := tooDeepKey(root, maxDepth, false); deep {
		return errNestingTooDeep(k, 0, 0)
	}
	return nil
}

// Options controls resolution behavior.
type Options struct {
	// BaseDir is the directory for resolving relative include paths.
	// Defaults to os.Getwd().
	BaseDir string
	// Fallback is a previously resolved tree used for self-referential substitutions.
	Fallback *ObjectVal
	// PackageLookup, if non-nil, is called by resolveInclude for package(...) includes.
	// It receives the identifier and file and returns the registered HOCON source bytes,
	// or (nil, non-nil error) on miss. The error says why (a registry miss carries its
	// import hint) and must not repeat the package(...) context: the resolver adds it.
	// When nil, the resolver returns a ResolveError for any package include encountered.
	// E11: child resolvers created during include resolution MUST copy this field from the
	// parent so that package includes within included files are resolved correctly.
	PackageLookup func(identifier, file string) ([]byte, error)
	// UseSystemEnvironment, when false, disables fallback to os.LookupEnv for
	// unresolved substitution paths (E12 ResolveOptions.UseSystemEnvironment).
	// Default zero-value is false; the public Config layer must pass true to
	// preserve current behaviour for fused parseAndResolve.
	UseSystemEnvironment bool
	// AllowUnresolved, when true, leaves unresolved (non-optional) substitution
	// placeholders in place instead of returning a ResolveError (E12 ResolveOptions.AllowUnresolved).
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

// Resolve transforms an AST into a fully resolved Result. Preserved for
// backward compatibility — equivalent to BuildTree(...) followed by
// ResolveTree(...) with UseSystemEnvironment=true (current behaviour).
func Resolve(root *parser.ObjectNode, opts Options) (*Result, error) {
	// Phase 1: build tree.
	tree, err := BuildTree(root, opts)
	if err != nil {
		return nil, err
	}
	// Phase 2: resolve substitutions. Preserve current behaviour: env is
	// always consulted for fused parseAndResolve; AllowUnresolved=false.
	phase2Opts := opts
	phase2Opts.UseSystemEnvironment = true
	phase2Opts.AllowUnresolved = false
	return ResolveTree(tree, phase2Opts)
}

// BuildTree runs phase 1 — parsing AST into an ObjectVal tree containing
// substitution/concat placeholders for any unresolved values. Includes are
// fully expanded (file/url/package). Phase 2 (ResolveTree) replaces the
// placeholders.
func BuildTree(root *parser.ObjectNode, opts Options) (*ObjectVal, error) {
	if opts.BaseDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, &ResolveError{Message: "cannot determine working directory: " + err.Error()}
		}
		opts.BaseDir = wd
	}
	stack := make([]string, 0, 8)
	r := &resolver{
		opts:          opts,
		resolving:     make(map[string]bool),
		resolvedCache: make(map[string]Val),
		priorValues:   make(map[string]Val),
		includeStack:  &stack,
	}
	return r.resolveObject(root, opts.Fallback, nil)
}

// ResolveTree runs phase 2 — replacing substitution and concat placeholders
// in tree with their resolved values. tree may have been merged from multiple
// BuildTree results via MergeUnresolved (E12 WithFallback). The opts'
// UseSystemEnvironment and AllowUnresolved fields control phase-2 behaviour;
// BaseDir / Fallback / PackageLookup are not consulted (those are phase-1 inputs).
func ResolveTree(tree *ObjectVal, opts Options) (*Result, error) {
	r := &resolver{
		opts:          opts,
		resolving:     make(map[string]bool),
		resolvedCache: make(map[string]Val),
		priorValues:   make(map[string]Val),
		includeStack:  nil, // not used in phase 2
		lenient:       opts.AllowUnresolved,
	}
	// Re-populate top-level priorValues from the tree (phase 1 stored them on
	// each ObjectVal; phase 2's self-reference lookback consults both the
	// per-object map AND the resolver's top-level map).
	for k, v := range tree.priorValues {
		r.priorValues[k] = v
	}
	// The recursive walks below (maxSubstLenOf, sourceNodes, resolution
	// itself) must not meet a tree deeper than stackBound. Phase 1 keeps its
	// tree within it; a tree merged by WithFallback was not built as one, and
	// merging can stack a fallback's prior under a receiver's.
	if k, deep := tooDeepKey(tree, stackBound, true); deep {
		return nil, errTooDeepToResolve(k, 0, 0)
	}
	out, err := r.resolveSubstitutions(tree, tree)
	if err != nil {
		return nil, err
	}
	// The result is held to maxDepth exactly; the root object is depth 0.
	// r.deepest bounds it from above, so the walk is only needed past that.
	// In lenient mode a required substitution can be left as a sentinel that
	// a later merge fills with another value, below containers r.deepest did
	// not see, so the walk always runs.
	res := &Result{Root: out, mayBeTooDeep: r.deepest > maxDepth || r.lenient}
	if !opts.DeferDepthCheck {
		if err := res.CheckDepth(out); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// ContainsPlaceholders reports whether any value in the tree is an unresolved
// substitution or concat placeholder. Used by Config.IsResolved.
func ContainsPlaceholders(tree *ObjectVal) bool {
	if tree == nil {
		return false
	}
	for _, k := range tree.Keys() {
		v, _ := tree.Get(k)
		if valContainsPlaceholders(v) {
			return true
		}
	}
	return false
}

func valContainsPlaceholders(v Val) bool {
	switch vv := v.(type) {
	case *substPlaceholder, *concatPlaceholder:
		return true
	case *ObjectVal:
		return ContainsPlaceholders(vv)
	case *ArrayVal:
		for _, e := range vv.Elements {
			if valContainsPlaceholders(e) {
				return true
			}
		}
	}
	return false
}

type resolver struct {
	opts Options
	// depth is the nesting depth of the value being built (phase 1) or the
	// number of containers being resolved (phase 2); see depth.go.
	depth int
	// heights memoizes the heights of phase-2 results and composed those of
	// the values phase 1 composes; deepest is the deepest a phase-2 container
	// may sit (depth.go).
	heights     *heights
	composed    *heights
	composedErr error // the first value phase 1 composed too deep (depth.go)
	// filePath is the included file this child resolver builds, for errors.
	filePath      string
	deepest       int
	resolving     map[string]bool // cycle detection
	resolvedCache map[string]Val  // previously resolved values for self-reference
	priorValues   map[string]Val  // previous value before self-referential overwrite (first pass)
	includeStack  *[]string       // shared stack for circular include detection (normalized paths)
	lenient       bool            // when true, unresolved substitutions are left as placeholders instead of erroring

	// resolvingFieldPath is the full dotted path of the field currently being
	// resolved in phase 2 (S13a.12 prefix-self-ref owner gate). The push/pop
	// span in resolveSubstitutions covers both the value and the prior-chain
	// resolution of each field.
	resolvingFieldPath []string
	// resolvingPrefixPriors guards the S13a.12 prefix-self-ref branch against
	// re-entry: saved priors are prefix-self-ref-free by the fold invariant,
	// so re-entry only happens on a shape the fold could not see through — it
	// is reported as unresolvable instead of recursing forever. Lazily
	// initialized at first use.
	resolvingPrefixPriors map[string]bool
	// resolvingPriors guards the in-progress branch of resolveSubst, which
	// resolves a key's saved prior while the key itself is being resolved
	// (go.hocon#218). See priorReentry. Lazily initialized at first use.
	resolvingPriors map[string]priorReentry
	// cutCycles memoizes, per key, the states (cycleState) in which a
	// substitution to the key resolved to nothing because a cycle was cut
	// inside it. Without it, cutting a cycle was exponential: a key whose
	// value resolves to nothing falls back to its saved prior, which is the
	// same lookup in the same state, so a ring of n optional keys written
	// twice walked both branches at every level (go.hocon#218 review).
	//
	// Why it cannot change a config that loads: it only records after a cut,
	// and a cut only happens where the resolver would otherwise never have
	// terminated (priorReentry). Its key is a fingerprint, not a proof of
	// equal computations; any gap in it can only affect what an input that
	// used to crash now produces. Lazily initialized; ordinary configs never
	// record anything, so they never build a fingerprint.
	cutCycles map[string]map[string]bool
	// cuts counts the times priorReentry refused a re-entry. cutCycles only
	// records a result whose computation included a cut.
	cuts int
	// valueBudget bounds what substitutions may produce once a cycle has been
	// cut (see chargeValue); valueBudgetSet records that it was initialized.
	valueBudget    int
	valueBudgetSet bool
	// postCutCalls counts resolveSubst calls after the first cut (see
	// maxPostCutCalls).
	postCutCalls int
	// maxSubstLen is the longest substitution path (in segments) in the tree,
	// computed on first use by the priorReentry guard (maxSubstLenKnown).
	maxSubstLen      int
	maxSubstLenKnown bool
}

// priorReentry records the resolver state when a key's saved prior started
// resolving in the in-progress branch of resolveSubst.
//
// A prior can reach another in-progress key and resolve that key's prior,
// which can come back to the first key. Re-entering a key's prior is legal
// and usually terminates, because the keys entered in between are now
// in progress too and take a different branch. But `a = ${?b}` / `b = ${?a}`
// written twice re-entered with nothing new in progress and walked
// a → b → a … until the stack overflowed.
//
// Along one call path the in-progress set only grows and the resolved cache
// only grows, so a re-entry that sees neither grown is the same computation
// again and cannot terminate: that cycle cannot be broken, so the optional
// form is nonexistent and the required form is an error, as in Lightbend.
// Any other re-entry proceeds as before. The prefix-prior guard set counts
// as progress too: once a prefix prior is being resolved, the S13a.12 branch
// takes its other path the second time. So does a deeper field path, up to
// the longest substitution path: the S13a.12 branch and the self-ref owner
// check compare the field path against a substitution's segments, so deeper
// elements never matter (and an unbounded field path would never repeat).
// Along one call path the field path is a stack. All four counts are
// bounded, so the nesting is finite.
//
// Interim guard; the full fix is the resolver redesign in o3co/xx.hocon#67 /
// #125.
type priorReentry struct {
	resolving, cached, prefixPriors, fieldPath int
}

// maxSubstLenOf returns the longest substitution path (in segments) in v,
// saved priors included. Current values and saved priors share children, so
// each container is visited once (go.hocon#223 review: without that, nested
// prefix overrides made the walk exponential).
func maxSubstLenOf(v Val) int {
	return maxSubstLenWalk(v, map[any]struct{}{})
}

func maxSubstLenWalk(v Val, seen map[any]struct{}) int {
	m := 0
	switch t := v.(type) {
	case *substPlaceholder:
		return len(t.segments)
	case *concatPlaceholder:
		if _, ok := seen[t]; ok {
			return 0
		}
		seen[t] = struct{}{}
		for _, e := range t.vals {
			m = max(m, maxSubstLenWalk(e, seen))
		}
	case *ArrayVal:
		if _, ok := seen[t]; ok {
			return 0
		}
		seen[t] = struct{}{}
		for _, e := range t.Elements {
			m = max(m, maxSubstLenWalk(e, seen))
		}
	case *ObjectVal:
		if _, ok := seen[t]; ok {
			return 0
		}
		seen[t] = struct{}{}
		for _, e := range t.values {
			m = max(m, maxSubstLenWalk(e, seen))
		}
		for _, e := range t.priorValues {
			m = max(m, maxSubstLenWalk(e, seen))
		}
	}
	return m
}

// valueNodesPerSourceNode is the value budget per node of the document, once
// a cycle has been cut. A ring of array or string substitutions written twice
// doubles its value on every lap (go.hocon#223 review: a 12-key array ring
// reached 3 GB before the process was killed). A cut only happens on an input
// that never terminated before the guard, so no config that loads is ever
// charged.
const valueNodesPerSourceNode = 10_000

// maxValueBudget caps the value budget: valueNodesPerSourceNode × n alone let
// a padded document reach hundreds of megabytes after a cut.
const maxValueBudget = 2_000_000

// maxPostCutCalls bounds resolveSubst calls once a cycle has been cut. A cut
// substitution resolves to nothing, so dense cycles (10 keys each
// referencing all 10, written twice) could re-explore subtrees without any
// value growth for minutes (go.hocon#223 review). Every input with a cut
// crashed before the guard; the most calls any of ~97,000 corpus inputs
// made after a cut is far below this.
const maxPostCutCalls = 2_000_000

// valueWeight counts the distinct containers and scalars in a resolved value,
// plus one per 16 bytes of scalar text. Shared subtrees count once, so the
// count follows the memory actually held.
func valueWeight(v Val, seen map[Val]struct{}) int {
	switch t := v.(type) {
	case *ObjectVal:
		if _, ok := seen[t]; ok {
			return 0
		}
		seen[t] = struct{}{}
		n := 1
		for k, e := range t.values {
			n += len(k)/16 + valueWeight(e, seen)
		}
		return n
	case *ArrayVal:
		if _, ok := seen[t]; ok {
			return 0
		}
		seen[t] = struct{}{}
		n := 1
		for _, e := range t.Elements {
			n += valueWeight(e, seen)
		}
		return n
	case *ScalarVal:
		return 1 + len(t.Raw)/16
	}
	return 1
}

// sourceNodes counts the nodes of the unresolved tree, saved priors included.
func sourceNodes(v Val, seen map[Val]struct{}) int {
	switch t := v.(type) {
	case *ObjectVal:
		if _, ok := seen[t]; ok {
			return 0
		}
		seen[t] = struct{}{}
		n := 1
		for _, e := range t.values {
			n += sourceNodes(e, seen)
		}
		for _, e := range t.priorValues {
			n += sourceNodes(e, seen)
		}
		return n
	case *ArrayVal:
		if _, ok := seen[t]; ok {
			return 0
		}
		seen[t] = struct{}{}
		n := 1
		for _, e := range t.Elements {
			n += sourceNodes(e, seen)
		}
		return n
	case *concatPlaceholder:
		if _, ok := seen[t]; ok {
			return 0
		}
		seen[t] = struct{}{}
		n := 1
		for _, e := range t.vals {
			n += sourceNodes(e, seen)
		}
		return n
	}
	return 1
}

// valueBudgetFor is the value budget for a document of n source nodes:
// valueNodesPerSourceNode × n, capped at maxValueBudget. n is clamped before
// multiplying so the product cannot overflow a 32-bit int.
func valueBudgetFor(n int) int {
	if n >= maxValueBudget/valueNodesPerSourceNode {
		return maxValueBudget
	}
	return n * valueNodesPerSourceNode
}

// chargeValue deducts a substitution result from the value budget once a
// cycle has been cut, and reports an error when the budget is exhausted.
func (r *resolver) chargeValue(v Val, root *ObjectVal, key string, line, col int) error {
	if r.cuts == 0 || v == nil {
		return nil
	}
	if !r.valueBudgetSet {
		r.valueBudget = valueBudgetFor(sourceNodes(root, map[Val]struct{}{}))
		r.valueBudgetSet = true
	}
	w := valueWeight(v, map[Val]struct{}{})
	if w > r.valueBudget {
		return &ResolveError{Message: "resolved value too large: substitution keeps growing (a cycle through nested values?)", Path: key, Line: line, Col: col}
	}
	r.valueBudget -= w
	return nil
}

// cycleState fingerprints the resolver state that decides how a substitution
// resolves, for cutCycles (see there for why it is safe).
func (r *resolver) cycleState(optional bool) string {
	var b strings.Builder
	if optional {
		b.WriteByte('?')
	}
	writeSet := func(m map[string]bool) {
		ks := make([]string, 0, len(m))
		for k := range m {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		for _, k := range ks {
			b.WriteByte(0)
			b.WriteString(k)
		}
		b.WriteByte(1)
	}
	writeSet(r.resolving)
	writeSet(r.resolvingPrefixPriors)
	pks := make([]string, 0, len(r.resolvingPriors))
	for k := range r.resolvingPriors {
		pks = append(pks, k)
	}
	sort.Strings(pks)
	for _, k := range pks {
		e := r.resolvingPriors[k]
		fmt.Fprintf(&b, "\x00%s=%d,%d,%d,%d", k, e.resolving, e.cached, e.prefixPriors, e.fieldPath)
	}
	fmt.Fprintf(&b, "\x01%d\x01%s", len(r.resolvedCache), segmentsToKey(r.resolvingFieldPath))
	return b.String()
}

func (r *resolver) resolveObject(node *parser.ObjectNode, fallback *ObjectVal, pathPrefix []string) (*ObjectVal, error) {
	obj := newObjectVal()
	if fallback != nil {
		// seed with fallback
		for _, k := range fallback.Keys() {
			v, _ := fallback.Get(k)
			obj.set(k, v)
		}
	}

	for _, field := range node.Fields {
		// A value composed for the previous field was too deep (depth.go).
		if err := r.checkNoted(); err != nil {
			return nil, err
		}
		// include directive
		if inc, ok := field.Value.(*parser.IncludeNode); ok {
			included, err := r.resolveInclude(inc, pathPrefix)
			if err != nil {
				return nil, err
			}
			// The included object merges into obj: its keys sit where obj's
			// do. Merging an extensionless include's variants can compose
			// priors below the top level, so the whole tree is checked.
			r.noteComposed(included, r.depth-1, segmentsToKey(pathPrefix), inc)
			// Apply the included object's fields as if they had been written
			// inline at the include's position: included assignments override
			// earlier parent assignments, and for non-object collisions the
			// parent's prior value is recorded so a self-referential ${k}
			// inside the include resolves to the parent's value (#106).
			for _, k := range included.keys {
				iv := included.values[k]
				// Full path key for self-ref detection: substPlaceholder.segments
				// are already relativized to pathPrefix+k by relativizeVals at
				// resolveInclude's end (see L1376-1378), so fold comparisons
				// must use the same fully-qualified path.
				fullKey := segmentsToKey(append(append([]string{}, pathPrefix...), k))
				if existing, exists := obj.Get(k); exists {
					if eo, eok := existing.(*ObjectVal); eok {
						if io, iok := iv.(*ObjectVal); iok {
							// both objects → deep merge with included on top
							var composed bool
							merged := deepMergeTracked(io, eo, append(append([]string{}, pathPrefix...), k), true, &composed)
							if composed {
								r.noteComposed(merged, r.depth, fullKey, inc)
							}
							obj.set(k, merged)
							// #120: save existing as prior even on object+object
							// merge, so a self-referential `${k}` in the included
							// file's body (e.g. `o = { history = ${o}, v = 2 }`
							// inside an included file shadowing parent's `o`)
							// can resolve to the parent's prior value. Without
							// this save the merged val retains `${k}` but no
							// prior is recorded → "unresolved self-ref" error.
							prior, doSave := foldOrSkipPrior(existing, fullKey, obj.priorValues[k])
							if doSave {
								r.notePrior(prior, existing, r.depth, fullKey, inc, obj.priorValues[k], r.priorValues[fullKey])
								if len(pathPrefix) == 0 {
									r.priorValues[fullKey] = prior
								}
								obj.priorValues[k] = prior
							}
							continue
						}
					}
					// Non-object override: build the self-reference prior for
					// lookback. #118 chain invariant: fold any self-ref in
					// `existing` against the running prior so the saved value is
					// self-ref-free (else resolveSubst loops on a `+=` concat
					// carried unresolved from an earlier include).
					foldedExisting, doSave := foldOrSkipPrior(existing, fullKey, obj.priorValues[k])
					prior := foldedExisting
					if inclPrior, hasInclPrior := included.priorValues[k]; hasInclPrior {
						// The include carries its own within-file dup-key chain
						// (e.g. a multi-`+=` block). #135 deferred-include: the
						// child no longer runs phase-2, so that chain is still
						// unresolved — `inclPrior` is it, bottomed at a knownAbsent
						// sentinel ⊥ meaning "whatever precedes the include".
						// Stitch the include's chain onto the parent's accumulated
						// value by rehydrating ⊥ with foldedExisting, so the saved
						// prior is `existing ++ include-within-file-prefix` (still
						// self-ref-free). `iv` keeps its live ${?k}, which resolves
						// against this prior on the single top-level pass and
						// accumulates across the boundary. A reset inside the
						// include (`k = [...]` before `k += ...`) leaves inclPrior
						// with no ⊥, so rehydrate is a no-op and foldedExisting is
						// correctly discarded — matching reset semantics.
						if doSave {
							prior = rehydrateSentinel(inclPrior, foldedExisting)
						} else {
							// existing had a required self-ref with no usable prior
							// — fall back to the include's own chain (pre-#135).
							prior, doSave = foldOrSkipPrior(inclPrior, fullKey, obj.priorValues[k])
						}
					}
					if doSave {
						r.notePrior(prior, existing, r.depth, fullKey, inc, obj.priorValues[k], r.priorValues[fullKey])
						// Write r.priorValues ONLY at top of the current resolver's
						// scope. When the include is nested (pathPrefix != []), `k`
						// is just a leaf name and would collide with an unrelated
						// top-level key of the same name; see setPath L1239-1247
						// for the same rule applied to regular field overwrite.
						if len(pathPrefix) == 0 {
							r.priorValues[fullKey] = prior
						}
						obj.priorValues[k] = prior
					}
					// #134 (eager-model residue): an included VALUE that itself
					// carries a ⊥ sentinel rehydrates against existing. In the
					// deferred model included values are unresolved and never carry
					// a ⊥ (only saved priors do), so this is normally inert; kept
					// as a guard for any value-borne sentinel.
					if containsKnownAbsentSentinel(iv) {
						iv = rehydrateSentinel(iv, existing)
						// iv is a value, but no sentinel reaches a value in the
						// deferred model, so this is only bounded for the stack.
						r.noteComposed(iv, r.depth, fullKey, inc)
					}
				} else if inclPrior, hasInclPrior := included.priorValues[k]; hasInclPrior {
					// No collision in parent, but include's own dup-key chain
					// produced a prior. Preserve it (with the same scope rule).
					// #118: same fold-or-skip treatment as the collision branch.
					// obj.priorValues[k] may carry an older prior from a prior
					// include-merge or direct overwrite even though obj.values[k]
					// is unset (priors survive subsequent shadowing).
					prior, doSave := foldOrSkipPrior(inclPrior, fullKey, obj.priorValues[k])
					if doSave {
						r.notePrior(prior, nil, r.depth, fullKey, inc, obj.priorValues[k], r.priorValues[fullKey])
						if len(pathPrefix) == 0 {
							r.priorValues[fullKey] = prior
						}
						obj.priorValues[k] = prior
					}
				}
				obj.set(k, iv)
			}
			continue
		}

		if len(field.Key) == 0 {
			continue
		}

		// S13b.2: desugar `key += value` → `key = ${?key} [value]` (HOCON.md
		// L732) so it flows through the chained-self-ref machinery that already
		// accumulates duplicate-key self-ref concats across include boundaries.
		// The previous eager lookup-and-append snapshotted the existing array in
		// each included file's isolated scope, so the cross-include merge then
		// overwrote it, dropping earlier includes' appended elements
		// (go.hocon#134). After desugaring, `+=` is an ordinary self-ref
		// assignment and needs no special-casing here or in the merge.
		if field.Append {
			field = *field.AppendToConcat(pathPrefix)
		}

		// Extend pathPrefix with the field key for child resolution.
		// For multi-segment keys like a.b, all segments form the path
		// prefix for includes nested within the value.
		childPrefix := append(append([]string{}, pathPrefix...), field.Key...)
		// Each key segment before the last implies an object one level
		// deeper (the parser counts them the same way; an include starts a
		// child resolver below its site, so the sum is checked here too).
		implied := max(len(field.Key)-1, 0)
		if r.depth+implied > maxDepth {
			line, col := field.Pos()
			return nil, r.inFile(errNestingTooDeep(segmentsToKey(childPrefix), line, col))
		}
		r.depth += implied
		val, err := r.resolveNode(field.Value, obj, childPrefix)
		r.depth -= implied
		if err != nil {
			return nil, err
		}

		// normal assignment — handle duplicate key merging
		if len(field.Key) == 1 {
			key := field.Key[0]
			// fullKey is the fully-qualified path for self-ref detection and
			// r.priorValues bookkeeping. Includes pathPrefix so the
			// nested-object form `r { x = ${r.x} [...] }` (where the inner
			// resolveObject runs with pathPrefix=[r]) detects self-references
			// to "r.x" instead of the bare leaf "x". Surfaced by Copilot
			// review on PR #121.
			fullKey := segmentsToKey(append(append([]string{}, pathPrefix...), key))
			if existing, ok := obj.Get(key); ok {
				keep := keepsSavedBelow(obj.priorValues[key], existing, val)
				if eo, eok := existing.(*ObjectVal); eok {
					if nv, nok := val.(*ObjectVal); nok {
						childPath := append(append([]string{}, pathPrefix...), key)
						var composed bool
						val = deepMergeTracked(nv, eo, childPath, true, &composed) // new over existing: nv=dst wins
						if composed {
							r.noteComposed(val, r.depth, fullKey, &field)
						}
					}
				}
				// Always save existing as prior (whether or not val deep-merged
				// with it) so a self-referential `${key}` in val — wrapped in
				// concat, embedded as an array element, or as an object field
				// value — can refer back. Pre-#120 the save was gated on
				// !merged, which silently dropped the object-merge case
				// (`o = {v:1}; o = {history: ${o}, v:2}`) where the merged val
				// retained `${o}` but no prior was recorded. The unconditional
				// save costs one map write per overwrite — negligible vs the
				// correctness gain. foldOrSkipPrior folds an existing that
				// itself contains `${key}` against the OLD prior so the saved
				// value is always self-ref-free (#118 chain invariant).
				priorToSave, doSave := foldOrSkipPrior(existing, fullKey, r.priorValues[fullKey])
				if doSave && !keep {
					r.notePrior(priorToSave, existing, r.depth, fullKey, &field, r.priorValues[fullKey], obj.priorValues[key])
					r.priorValues[fullKey] = priorToSave
					obj.priorValues[key] = priorToSave // per-object scope for optional-substitution fallback
				}
				// non-object: last value wins (fall through to obj.set below)
			}
			obj.set(key, val)
		} else {
			r.saveReplacedPlaceholder(obj, field.Key, pathPrefix, &field)
			r.setPath(obj, field.Key, val, field.Key, &field)
		}
	}
	if err := r.checkNoted(); err != nil {
		return nil, err
	}
	return obj, nil
}

func (r *resolver) resolveNode(node parser.Node, ctx *ObjectVal, pathPrefix []string) (Val, error) {
	switch n := node.(type) {
	case *parser.ScalarNode:
		st := ScalarString
		switch n.ValueType {
		case "number":
			st = ScalarNumber
		case "boolean":
			st = ScalarBoolean
		case "null":
			st = ScalarNull
		}
		return &ScalarVal{Raw: n.Raw, Type: st, Separator: n.Separator}, nil
	case *parser.ObjectNode:
		if err := r.descend(n, pathPrefix); err != nil {
			return nil, err
		}
		defer r.ascend()
		return r.resolveObject(n, nil, pathPrefix)
	case *parser.ArrayNode:
		if err := r.descend(n, pathPrefix); err != nil {
			return nil, err
		}
		defer r.ascend()
		arr := &ArrayVal{}
		for _, elem := range n.Elements {
			v, err := r.resolveNode(elem, ctx, pathPrefix)
			if err != nil {
				return nil, err
			}
			arr.Elements = append(arr.Elements, v)
		}
		return arr, nil
	case *parser.SubstNode:
		// leave substitution nodes for second pass — consume pre-parsed lexer segments directly
		return &substPlaceholder{node: n, segments: n.Segments.Segments, listSuffix: n.Segments.ListSuffix}, nil
	case *parser.ConcatNode:
		return r.resolveConcatPartial(n, ctx, pathPrefix)
	case *parser.IncludeNode:
		return r.resolveInclude(n, pathPrefix)
	default:
		return nil, fmt.Errorf("unknown node type %T", node)
	}
}

// substPlaceholder is a temporary stand-in for unresolved substitutions.
type substPlaceholder struct {
	node       *parser.SubstNode
	segments   []lexer.Segment // path segments — source of truth
	prefixLen  int             // 0 for normal, >0 for relativized (number of prefix segments)
	listSuffix bool            // true when '[]' suffix present — triggers resolveEnvList (S13c)
	// knownAbsent is an internal sentinel for a folded optional self-ref with
	// no prior value. It resolves to undefined without performing a lookup.
	knownAbsent bool
}

func (s *substPlaceholder) val() {}

func (r *resolver) resolveConcatPartial(n *parser.ConcatNode, ctx *ObjectVal, pathPrefix []string) (Val, error) {
	var vals []Val
	for _, child := range n.Nodes {
		v, err := r.resolveNode(child, ctx, pathPrefix)
		if err != nil {
			return nil, err
		}
		vals = append(vals, v)
	}
	return &concatPlaceholder{vals: vals, line: n.Line(), col: n.Col()}, nil
}

type concatPlaceholder struct {
	vals []Val
	line int // 1-based source line of the concat value (from first AST node)
	col  int // 1-based source column of the concat value (from first AST node)
}

func (c *concatPlaceholder) val() {}

// resolveSubstitutions performs the second pass, replacing placeholders.
func (r *resolver) resolveSubstitutions(obj *ObjectVal, root *ObjectVal) (*ObjectVal, error) {
	result := newObjectVal()
	for _, k := range obj.Keys() {
		v, _ := obj.Get(k)
		// The push/pop span covers BOTH the value resolution and the
		// prior-chain resolution below: a prior belongs to this field's value
		// stack, so a substitution inside it must see the full field path
		// (S13a.12). With the field popped, a prior's reference into a
		// sibling of this field would satisfy the prefix-self-ref test
		// against the truncated path and mis-route to the parent's prior.
		r.resolvingFieldPath = append(r.resolvingFieldPath, k)
		err := func() error {
			resolved, err := r.resolveVal(v, root, k)
			if err != nil {
				return err
			}
			return r.finishField(result, obj, root, k, resolved)
		}()
		r.resolvingFieldPath = r.resolvingFieldPath[:len(r.resolvingFieldPath)-1]
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

// finishField applies the delayed-merge / prior-fallback tail of one field's
// phase-2 resolution (split from resolveSubstitutions so the whole tail stays
// inside the resolvingFieldPath span).
func (r *resolver) finishField(result, obj, root *ObjectVal, k string, resolved Val) error {
	{
		if resolved != nil {
			// Delayed merge (site 1): if both current and prior resolve to objects,
			// deep-merge them (prior as base, current on top).
			if resolvedObj, rOk := resolved.(*ObjectVal); rOk {
				if prior, hasPrior := obj.priorValues[k]; hasPrior {
					priorResolved, perr := r.resolveVal(prior, root, k)
					if perr != nil {
						return perr
					}
					if priorResolved != nil {
						if priorObj, pOk := priorResolved.(*ObjectVal); pOk {
							resolved = deepMerge(resolvedObj, priorObj)
						}
					}
				}
			}
			result.set(k, resolved)
			// cache top-level resolved values to support self-referential substitutions
			if obj == root {
				r.resolvedCache[segmentsToKey([]string{k})] = resolved
			}
		} else if prior, ok := obj.priorValues[k]; ok {
			// optional substitution resolved to nothing — fall back to prior value (per-object scope)
			fallback, ferr := r.resolveVal(prior, root, k)
			if ferr != nil {
				return ferr
			}
			if fallback != nil {
				result.set(k, fallback)
				if obj == root {
					r.resolvedCache[segmentsToKey([]string{k})] = fallback
				}
			}
		}
		// nil means the field was dropped (optional substitution resolved to nothing)
	}
	return nil
}

func (r *resolver) resolveVal(v Val, root *ObjectVal, path string) (Val, error) {
	switch vv := v.(type) {
	case *substPlaceholder:
		return r.resolveSubst(vv, root)
	case *concatPlaceholder:
		return r.resolveConcat(vv.vals, root, path, vv.line, vv.col)
	case *ObjectVal:
		if r.depth+1 > stackBound {
			return nil, errTooDeepToResolve(segmentsToKey(r.resolvingFieldPath), 0, 0)
		}
		r.depth++
		r.deepest = max(r.deepest, r.depth)
		defer func() { r.depth-- }()
		return r.resolveSubstitutions(vv, root)
	case *ArrayVal:
		if r.depth+1 > stackBound {
			return nil, errTooDeepToResolve(segmentsToKey(r.resolvingFieldPath), 0, 0)
		}
		r.depth++
		r.deepest = max(r.deepest, r.depth)
		defer func() { r.depth-- }()
		arr := &ArrayVal{}
		for _, elem := range vv.Elements {
			rv, err := r.resolveVal(elem, root, path)
			if err != nil {
				return nil, err
			}
			if rv != nil {
				arr.Elements = append(arr.Elements, rv)
			}
		}
		return arr, nil
	default:
		return v, nil
	}
}

func (r *resolver) resolveSubst(s *substPlaceholder, root *ObjectVal) (out Val, err error) {
	if s.knownAbsent {
		// A knownAbsent sentinel (produced by foldOptionalSelfRefAbsent at a
		// phase-1 prior-save site, #134) that reached resolution unfilled means
		// the `+=` chain bottom had nothing preceding it — collapse to absent.
		// Rehydration (deepMerge / the include-merge stitch) replaces sentinels
		// that DO have a predecessor before they ever reach here.
		//
		// S13a.12: a REQUIRED substitution folded to knownAbsent (prefix fold
		// with no below value at the navigated path) is the spec's "undefined"
		// classification — an error, not a silent disappearance. The `+=`
		// sentinel is always `${?…}` and keeps the silent path.
		if !s.node.Optional {
			if r.lenient {
				return s, nil
			}
			k := segmentsToKey(segTexts(s.segments))
			return nil, &ResolveError{Message: "unresolved substitution", Path: k, Line: s.node.Line(), Col: s.node.Col()}
		}
		return nil, nil
	}

	n := s.node
	segStrs := segTexts(s.segments)
	key := segmentsToKey(segStrs)
	if r.cuts > 0 {
		r.postCutCalls++
		if r.postCutCalls > maxPostCutCalls {
			return nil, &ResolveError{Message: "substitution cycle too complex to resolve", Path: key, Line: n.Line(), Col: n.Col()}
		}
	}
	// go.hocon#223 review: after a cut, charge every substitution result as
	// it is produced (see valueNodesPerSourceNode).
	defer func() {
		if err == nil {
			if cerr := r.chargeValue(out, root, key, n.Line(), n.Col()); cerr != nil {
				out, err = nil, cerr
			}
		}
	}()

	// S13a.12 (HOCON.md L791): a substitution whose target lies INSIDE the
	// field currently being resolved (the field path is a proper prefix of
	// the target path, e.g. `foo : ${foo.a}` while resolving `foo`) is
	// self-referential and resolves against the field's "below" value — its
	// saved prior — never the final tree, which would see the layers ABOVE
	// the substitution. Runs before the resolvedCache fast path: the cache
	// holds final-tree values.
	if rfp := r.resolvingFieldPath; len(rfp) > 0 && len(rfp) < len(segStrs) &&
		segmentsToKey(segStrs[:len(rfp)]) == segmentsToKey(rfp) {
		guardKey := segmentsToKey(rfp)
		if !r.resolvingPrefixPriors[guardKey] {
			if prior := r.findPrior(root, rfp, guardKey); prior != nil {
				if r.resolvingPrefixPriors == nil {
					r.resolvingPrefixPriors = make(map[string]bool)
				}
				r.resolvingPrefixPriors[guardKey] = true
				priorResolved, perr := r.resolveVal(prior, root, guardKey)
				delete(r.resolvingPrefixPriors, guardKey)
				if perr != nil {
					return nil, perr
				}
				if priorResolved != nil {
					if nav := navigateResolvedVal(priorResolved, segStrs[len(rfp):]); nav != nil {
						return nav, nil
					}
				}
			}
		}
		if n.Optional {
			return nil, nil
		}
		if r.lenient {
			return s, nil
		}
		return nil, &ResolveError{Message: "unresolved substitution", Path: key, Line: n.Line(), Col: n.Col()}
	}

	// Fast path: if this key is already fully resolved (e.g. `b = ${a}` where
	// `a` was processed first), return the cached value immediately.  This
	// avoids re-entering the placeholder resolution loop and prevents the
	// "foofoo" double-expansion that would otherwise occur when the cached
	// value gets returned by the inner ${?a} re-entrant call.
	if !r.resolving[key] {
		if cached, ok := r.resolvedCache[key]; ok {
			return r.spliceCached(cached, key, n)
		}
	}

	if r.resolving[key] {
		// Check if a previously resolved value exists (self-referential substitution).
		// e.g. path=${path}["/extra"] — the ${path} should resolve to the prior value.
		if cached, ok := r.resolvedCache[key]; ok {
			return r.spliceCached(cached, key, n)
		}
		// Check for prior (pre-overwrite) value saved during first pass. Nested
		// paths keep their immediate prior on the parent object, so use the same
		// lookup policy as the pointer-identity self-ref branch below.
		//
		// findPrior checks r.priorValues[key] first (top-level priors), then falls
		// back to parentObj.priorValues[lastKey] for nested paths.  For a nested
		// path like "foo.a", phase 2 does NOT populate r.priorValues["foo.a"]
		// (only root-level priors are re-seeded from tree.priorValues).  The prior
		// for "foo.a" therefore lives exclusively on the foo object's priorValues.
		//
		// The case where r.priorValues[key] is empty but parentObj.priorValues has
		// the prior is exercised by TestSpecS13a_13_SelfRefLookback/nested_optional_with_prior
		// ("foo.a = \"x\"\nfoo.a = ${?foo.a}bar" → "xbar").  Adding a redundant
		// test here would not improve coverage (same code path, same branch).
		if prior := r.findPrior(root, segStrs, key); prior != nil {
			if !r.maxSubstLenKnown {
				r.maxSubstLen, r.maxSubstLenKnown = maxSubstLenOf(root), true
			}
			now := priorReentry{
				resolving:    len(r.resolving),
				cached:       len(r.resolvedCache),
				prefixPriors: len(r.resolvingPrefixPriors),
				fieldPath:    min(len(r.resolvingFieldPath), r.maxSubstLen),
			}
			outer, reentry := r.resolvingPriors[key]
			if !reentry || outer != now {
				// Resolve the prior value (it may itself contain placeholders).
				if r.resolvingPriors == nil {
					r.resolvingPriors = make(map[string]priorReentry)
				}
				r.resolvingPriors[key] = now
				defer func() {
					if reentry {
						r.resolvingPriors[key] = outer
					} else {
						delete(r.resolvingPriors, key)
					}
				}()
				return r.resolveVal(prior, root, key)
			}
			// Same state as the outer resolution of this prior: an
			// unbreakable cycle (see priorReentry). Fall through.
			r.cuts++
		}
		if !n.Optional {
			return nil, &ResolveError{Message: "circular reference detected", Path: key, Line: n.Line(), Col: n.Col()}
		}
		return nil, nil
	}
	// A substitution that already resolved to nothing in this exact state,
	// because a cycle was cut inside it, resolves to nothing again (see
	// cutCycles). The defer runs after `delete(r.resolving, key)` below, so
	// cycleState sees the same state as on entry.
	if seen := r.cutCycles[key]; len(seen) > 0 && seen[r.cycleState(n.Optional)] {
		return nil, nil
	}
	cutsBefore := r.cuts
	defer func() {
		if out == nil && err == nil && r.cuts != cutsBefore {
			if r.cutCycles == nil {
				r.cutCycles = make(map[string]map[string]bool)
			}
			if r.cutCycles[key] == nil {
				r.cutCycles[key] = make(map[string]bool)
			}
			r.cutCycles[key][r.cycleState(n.Optional)] = true
		}
	}()
	r.resolving[key] = true
	defer delete(r.resolving, key)

	val, ok := r.lookupPath(root, segStrs)
	if ok {
		// If the found value is still a placeholder that IS (or contains) this
		// same substitution node s, we have a genuine self-referential definition
		// (e.g. `a = ${?a}foo`).  We must NOT recursively resolve that value or
		// it would double-expand ("foofoo").  Instead, use the prior value or
		// short-circuit.
		//
		// Crucially, only fire when val contains s itself (pointer equality).
		// If val is a different concat that merely *mentions* the same path name
		// (e.g. `b = ${a}` where `a = ${?a}foo`), the lookup returns a/a's
		// definition which contains a *different* substPlaceholder node — the
		// isSelfRef branch must NOT fire, and the normal resolveVal path at the
		// bottom of this block will resolve a's value correctly (the inner
		// ${?a} hit r.resolving["a"]==true and returns nil, giving "foo").
		//
		// Spec deviation: the S13a.13 spec ★1 decision #1 specified path-equality
		// preservation for self-ref detection. Round-2 multi-agent-review surfaced
		// a false-positive on external lookups; the criterion was tightened to
		// AST-node pointer-identity (sp == s) — strictly narrower than path-
		// equality. Spec amendment deferred to a follow-up xx.hocon PR (see
		// Phase 6 #3f close-out notes).
		// #120 extension: walk ArrayVal / ObjectVal interiors so self-references
		// embedded as array elements or object field values also trigger the
		// prior-resolution branch. Original pointer-identity criterion preserved
		// throughout — only the search scope widens. containsSubstByIdentity
		// (foldselfref.go) does the recursive walk.
		isSelfRef := containsSubstByIdentity(val, s)
		if isSelfRef {
			if prior := r.findPrior(root, segStrs, key); prior != nil {
				return r.resolveVal(prior, root, key)
			}
			// Spec HOCON.md L841: no prior + self-ref → short-circuit.
			// Do NOT resolve the found current value (which is the concat-in-progress);
			// that would produce "foofoo" for `a = ${?a}foo` with no prior `a`.
			if n.Optional {
				return nil, nil
			}
			// Lenient mode: defer the placeholder so a later resolution pass
			// (with prior values supplied by a parent or fallback) can complete
			// it. Used by include resolution (#106): the included file's own
			// `${k}` against a parent-only `k` reaches this branch because the
			// child resolver has no prior; the parent's include-merge step
			// installs the prior and a subsequent ResolveTree pass succeeds.
			if r.lenient {
				return s, nil
			}
			return nil, &ResolveError{Message: "unresolved self-referential substitution", Path: key, Line: n.Line(), Col: n.Col()}
		}
		resolved, err := r.resolveVal(val, root, key)
		if err != nil {
			return nil, err
		}
		if resolved == nil {
			// The looked-up value resolved to nil (e.g. optional substitution with
			// missing env var). Check the target path's per-object priorValues for a
			// fallback — this mirrors the fallback logic in resolveSubstitutions but
			// applies when accessing the value via a substitution lookup.
			if len(segStrs) > 0 {
				var parentObj *ObjectVal
				if len(segStrs) == 1 {
					parentObj = root
				} else {
					parentObj, _ = r.lookupPathObj(root, segStrs[:len(segStrs)-1])
				}
				if parentObj != nil {
					lastKey := segStrs[len(segStrs)-1]
					if prior, pOk := parentObj.priorValues[lastKey]; pOk {
						return r.resolveVal(prior, root, key)
					}
				}
			}
		}
		// Delayed merge (site 2): after resolving a substitution lookup, if the
		// result is an object and there is a prior value that also resolves to an
		// object, deep-merge them (prior as base, current on top).
		//
		// Applies to multi-segment (nested) paths too: findPrior resolves the
		// prior from the parent object's priorValues[lastKey], so a relativized
		// `${foo.a}` (an `include`d `${a}` mounted under `foo`, #135) sees the
		// same delayed-merge `a` (= ${x} ⊕ {c:3}) that a top-level `${a}` would.
		// Before #135 deferred resolution, included files resolved at their own
		// root, so cross-references were single-segment and this was gated to
		// len==1; deferral relativizes them, so the gate is lifted.
		if resolvedObj, rOk := resolved.(*ObjectVal); rOk {
			prior := r.findPrior(root, segStrs, key)
			if prior != nil {
				priorResolved, perr := r.resolveVal(prior, root, key)
				if perr != nil {
					return nil, perr
				}
				if priorResolved != nil {
					if priorObj, poOk := priorResolved.(*ObjectVal); poOk {
						resolved = deepMerge(resolvedObj, priorObj)
					}
				}
			}
		}
		return resolved, nil
	}

	// Relativized path not found — fall back to original (non-relativized) path.
	// This implements S14c.2: when a substitution originates from an included file
	// and the relativized lookup misses, try the original (non-prefixed) path in
	// the merged root config. Per Lightbend 1.4.6 (ResolveSource.java:100-130),
	// config exhaustion (prefixed + original-path) runs BEFORE any env-var fallback,
	// including the listSuffix env-var list expansion (E6 cross-source, xx.hocon#22).
	if s.prefixLen > 0 && len(segStrs) > s.prefixLen {
		originalStrs := segStrs[s.prefixLen:]
		originalKey := segmentsToKey(originalStrs)
		origVal, origOk := r.lookupPath(root, originalStrs)
		if origOk {
			resolved, err := r.resolveVal(origVal, root, originalKey)
			if err != nil {
				return nil, err
			}
			return resolved, nil
		}
		// The env-var lookup for this bare base does NOT happen here — see the
		// scalar env fallback below. Keeping it in this block put bare before
		// full for `${X}` while resolveEnvList put full before bare for
		// `${X[]}`, so the two forms disagreed with each other and with the
		// three sibling impls (xx.hocon#55, E17).
	}

	// S13c: env-var list expansion — when '[]' suffix is present, delegate to
	// resolveEnvList. This branch runs AFTER the original-path config fallback
	// (S14c.2) and BEFORE scalar env fallback (S13c.5: when listSuffix=true, the
	// bare scalar env var must NOT be consulted as fallback). Placing listSuffix
	// here matches Lightbend 1.4.6 ResolveSource.java ordering and implements E6
	// cross-source: config-defined X wins over env-var list X_0/X_1/... even when
	// X is in the parent config and ${X[]} is in an included file.
	//
	// E12: also gated on UseSystemEnvironment. When env access is disabled,
	// the list substitution behaves like any other unresolved substitution:
	// leave the placeholder if lenient; required-substitution error otherwise.
	if s.listSuffix {
		if !r.opts.UseSystemEnvironment {
			if n.Optional {
				return nil, nil // optional ${?X[]} → drop the field
			}
			if r.lenient {
				return s, nil // leave placeholder for re-resolution
			}
			return nil, &ResolveError{
				Message: fmt.Sprintf("required env-var list ${%s[]} cannot be resolved (UseSystemEnvironment=false)", strings.Join(segStrs, ".")),
				Path:    strings.Join(segStrs, "."),
				Line:    n.Line(),
				Col:     n.Col(),
			}
		}
		// An env list is an array of scalars, built here, one level below.
		r.deepest = max(r.deepest, r.depth+1)
		return r.resolveEnvList(s, segStrs, n)
	}

	// env var fallback — use raw dot-join (no quoting) to match Lightbend behavior.
	//
	// Candidate order for a relativized substitution (prefixLen > 0) is the full
	// base first, then the bare one — xx.hocon E17. Lightbend consults only the
	// bare base; consulting the full one as well is the accepted o3co divergence,
	// but the ORDER is cross-impl normative and must match ts/rs/py and this
	// resolver's own `${X[]}` handling in resolveEnvList. Config exhaustion
	// (prefixed + original-path, S14c.2) has already run above, so this stage is
	// reached only when both config lookups missed.
	if r.opts.UseSystemEnvironment {
		if ev, ok := os.LookupEnv(strings.Join(segStrs, ".")); ok {
			return &ScalarVal{Raw: ev, Type: ScalarString}, nil
		}
		if s.prefixLen > 0 && len(segStrs) > s.prefixLen {
			if ev, ok := os.LookupEnv(strings.Join(segStrs[s.prefixLen:], ".")); ok {
				return &ScalarVal{Raw: ev, Type: ScalarString}, nil
			}
		}
	}
	if n.Optional {
		return nil, nil // field will be dropped (user-facing default + AllowUnresolved=true mode)
	}
	if r.lenient {
		return s, nil
	}
	return nil, &ResolveError{Message: "unresolved substitution", Path: key, Line: n.Line(), Col: n.Col()}
}

// resolveEnvList implements S13c env-var list expansion for ${X[]} / ${?X[]}.
//
// Algorithm (spec HOCON.md L900-L917, extra-spec conventions E6/E7):
//  1. Build candidate bases: if prefixLen > 0, try fully-qualified segments
//     first, then bare (stripped of prefix). Otherwise just the full name.
//  2. For each candidate base, peek X_0. If present, scan X_0, X_1, … to
//     first absent index and return ArrayVal of ScalarString elements.
//     Empty-string element value is preserved (stop = key absent, not empty).
//  3. If no candidate base has _0: optional → nil (key dropped); required →
//     ResolveError. S13c.5: does NOT fall through to scalar env fallback.
func (r *resolver) resolveEnvList(s *substPlaceholder, segStrs []string, n *parser.SubstNode) (Val, error) {
	// Build candidate bases in order: relativized-full first (if applicable), then bare.
	var bases []string
	full := strings.Join(segStrs, ".")
	if s.prefixLen > 0 && len(segStrs) > s.prefixLen {
		bareStrs := segStrs[s.prefixLen:]
		bare := strings.Join(bareStrs, ".")
		bases = []string{full, bare}
	} else {
		bases = []string{full}
	}

	for _, base := range bases {
		key0 := base + "_0"
		if _, ok := os.LookupEnv(key0); ok {
			// First base with _0 wins entirely — scan to first missing index.
			var elems []Val
			for i := 0; ; i++ {
				k := fmt.Sprintf("%s_%d", base, i)
				v, present := os.LookupEnv(k)
				if !present {
					break
				}
				elems = append(elems, &ScalarVal{Raw: v, Type: ScalarString})
			}
			return &ArrayVal{Elements: elems}, nil
		}
	}

	// No candidate base had _0 — required/optional handling (S13c.3/S13c.4).
	// S13c.5: do NOT fall through to scalar env var fallback.
	if n.Optional {
		return nil, nil // field will be dropped
	}
	return nil, &ResolveError{
		Message: fmt.Sprintf("required env-var list ${%s[]} has no %s_0 element in the environment", strings.Join(segStrs, "."), strings.Join(segStrs, ".")),
		Path:    strings.Join(segStrs, "."),
		Line:    n.Line(),
		Col:     n.Col(),
	}
}

// navigateResolvedVal walks resolved ObjectVal fields by segment text
// (S13a.12). A missing segment or a walk into a scalar/array is path-absent →
// nil.
func navigateResolvedVal(v Val, remainder []string) Val {
	cur := v
	for _, seg := range remainder {
		obj, ok := cur.(*ObjectVal)
		if !ok {
			return nil
		}
		next, found := obj.Get(seg)
		if !found {
			return nil
		}
		cur = next
	}
	return cur
}

// findPrior looks up the per-object priorValues for a given path in the tree.
func (r *resolver) findPrior(root *ObjectVal, segments []string, pathStr string) Val {
	// Check resolver-level priorValues first (top-level keys).
	if prior, ok := r.priorValues[pathStr]; ok {
		return prior
	}
	// Check the parent object's per-object priorValues for nested paths.
	if len(segments) > 0 {
		var parentObj *ObjectVal
		if len(segments) == 1 {
			parentObj = root
		} else {
			parentObj, _ = r.lookupPathObj(root, segments[:len(segments)-1])
		}
		if parentObj != nil {
			lastKey := segments[len(segments)-1]
			if prior, ok2 := parentObj.priorValues[lastKey]; ok2 {
				return prior
			}
		}
	}
	return nil
}

func isSeparator(v Val) bool {
	if s, ok := v.(*ScalarVal); ok {
		return s.Separator
	}
	return false
}

func (r *resolver) resolveConcat(vals []Val, root *ObjectVal, path string, line, col int) (Val, error) {
	// resolve each val
	var resolved []Val
	for _, v := range vals {
		rv, err := r.resolveVal(v, root, path)
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, rv)
	}

	// Lenient guard (E12 § "s10 × AllowUnresolved"): if any operand could not be
	// resolved (the lenient path returned the placeholder unchanged), defer the
	// entire concat as a concatPlaceholder. The deferred placeholder carries a
	// mix of fully-resolved values (scalars/objects/arrays) and residual sub-
	// placeholders; a subsequent ResolveTree call will re-pass each through
	// resolveVal — safe because resolveVal is idempotent for concrete values.
	// In lenient (AllowUnresolved) mode, if any resolved element is still a
	// placeholder, defer the whole concat rather than error or produce a broken
	// string. The placeholder will be resolved by a subsequent ResolveTree call
	// (e.g. after WithFallback merges the missing value).
	if r.lenient {
		for _, rv := range resolved {
			if _, isSP := rv.(*substPlaceholder); isSP {
				return &concatPlaceholder{vals: resolved, line: line, col: col}, nil
			}
			if _, isCP := rv.(*concatPlaceholder); isCP {
				return &concatPlaceholder{vals: resolved, line: line, col: col}, nil
			}
		}
	}

	// Classify non-nil, non-separator elements to detect array/object involvement
	// and whether any concrete (non-nil, non-separator) value is present.
	hasArrayOrObject := false
	hasConcreteValue := false
	for _, rv := range resolved {
		if rv == nil || isSeparator(rv) {
			continue
		}
		hasConcreteValue = true
		switch rv.(type) {
		case *ArrayVal, *ObjectVal:
			hasArrayOrObject = true
		}
	}

	// When the entire concat consists only of undefined optional substitutions
	// (all operands resolved to nil, no real scalar/array/object content), the
	// outcome depends on whether separator whitespace sits between them
	// (issue #158, HOCON.md §Substitutions):
	//   - `${?a}${?b}`  → no separators → the field is omitted (the spec's own
	//     field-drop example) — return nil so the parent drops this key.
	//   - `${?a} ${?b}` → each undefined operand becomes an empty string in the
	//     concatenation and the separator whitespace survives, yielding " "
	//     (reference behaviour) — return the concatStrings result, which skips
	//     nils and keeps separator tokens.
	if !hasConcreteValue {
		hasSeparator := false
		for _, rv := range resolved {
			if rv != nil && isSeparator(rv) {
				hasSeparator = true
				break
			}
		}
		if !hasSeparator {
			return nil, nil
		}
		return r.concatStrings(resolved), nil
	}

	// Pure-scalar concat: pass the full resolved slice (including whitespace-separator
	// tokens) to concatStrings so that spaces between tokens are preserved.
	if !hasArrayOrObject {
		return r.concatStrings(resolved), nil
	}

	// Build the meaningful (non-nil, non-separator) slice for the pairwise fold.
	// When any array or object is present in the concat, ALL parser-inserted
	// separator tokens are stripped — including those between scalar tokens in
	// a mixed concat. This matches Lightbend's behaviour: in array/object
	// context, separator whitespace has no semantic role. Pure scalar concat
	// (handled above when !hasArrayOrObject) keeps separators so string concat
	// can preserve `"foo bar"` style whitespace.
	var meaningful []Val
	for _, rv := range resolved {
		if rv == nil || isSeparator(rv) {
			continue
		}
		meaningful = append(meaningful, rv)
	}

	if len(meaningful) == 0 {
		return r.concatStrings(resolved), nil
	}

	// True left-to-right pairwise fold per spec §"Multi-piece concat is
	// left-to-right pairwise (NORMATIVE)" and Lightbend ConfigConcatenation.consolidate.
	//
	// joinPair accumulates left-to-right so that adjacent objects are merged
	// (S10.3) before a list partner triggers numericObjectToArray.  A prior
	// single-pass classify-then-bulk approach produced wrong results when
	// adjacent objects had overlapping numeric keys (na03e regression).
	acc := meaningful[0]
	for _, v := range meaningful[1:] {
		next, err := r.joinPair(acc, v, line, col)
		if err != nil {
			return nil, err
		}
		acc = next
	}
	return acc, nil
}

// joinPair combines two adjacent resolved values per the HOCON concat rules.
// It is the inner step of the left-to-right pairwise fold in resolveConcat.
// All whitespace-separator tokens have already been stripped from the input.
//
// Spec §Value concatenation (L373/L385): type mismatches raise *ResolveError.
// Phase 6 #3b replaces all permissive-coercion fallbacks with errors.
func (r *resolver) joinPair(left, right Val, line, col int) (Val, error) {
	lArr, lIsArr := left.(*ArrayVal)
	rArr, rIsArr := right.(*ArrayVal)
	lObj, lIsObj := left.(*ObjectVal)
	rObj, rIsObj := right.(*ObjectVal)

	switch {
	case lIsObj && rIsObj:
		// S10.3: object + object → deep merge (right wins on key conflict).
		return mergeObjectConcat(lObj, rObj), nil

	case lIsArr && rIsObj:
		// Array + Object: S15 numeric conversion first; error if not convertible.
		if converted, ok := numericObjectToArray(rObj); ok {
			return concatTwoArrays(lArr, converted), nil
		}
		// S10.4/S10.19: non-numeric object cannot concat with array.
		return nil, &ResolveError{Message: fmt.Sprintf(
			"cannot concatenate %s with %s: value concatenation requires same-kind operands (spec L385)",
			valTypeName(left), valTypeName(right),
		), Line: line, Col: col}

	case lIsObj && rIsArr:
		// Object + Array: S15 numeric conversion first; error if not convertible.
		if converted, ok := numericObjectToArray(lObj); ok {
			return concatTwoArrays(converted, rArr), nil
		}
		// S10.4/S10.19: non-numeric object cannot concat with array.
		return nil, &ResolveError{Message: fmt.Sprintf(
			"cannot concatenate %s with %s: value concatenation requires same-kind operands (spec L385)",
			valTypeName(left), valTypeName(right),
		), Line: line, Col: col}

	case lIsArr && rIsArr:
		// Array + Array → plain concatenation.
		return concatTwoArrays(lArr, rArr), nil

	case lIsArr:
		// S10.13: array + scalar is not a string concat (spec L373).
		return nil, &ResolveError{Message: fmt.Sprintf(
			"cannot concatenate %s with %s: arrays and objects may not appear in string value concatenation (spec L373)",
			valTypeName(left), valTypeName(right),
		), Line: line, Col: col}

	case rIsArr:
		// S10.13: scalar + array is not a string concat (spec L373).
		return nil, &ResolveError{Message: fmt.Sprintf(
			"cannot concatenate %s with %s: arrays and objects may not appear in string value concatenation (spec L373)",
			valTypeName(left), valTypeName(right),
		), Line: line, Col: col}

	default:
		// Remaining cases: Scalar+Scalar (valid string-concat), or Object+Scalar /
		// Scalar+Object (both invalid per S10.13).
		_, lIsObjD := left.(*ObjectVal)
		_, rIsObjD := right.(*ObjectVal)
		if lIsObjD || rIsObjD {
			// S10.13: object may not appear in string value concatenation.
			return nil, &ResolveError{Message: fmt.Sprintf(
				"cannot concatenate %s with %s: arrays and objects may not appear in string value concatenation (spec L373)",
				valTypeName(left), valTypeName(right),
			), Line: line, Col: col}
		}
		// Pure scalar+scalar → string concat per S10 string-concat rules.
		return r.concatStrings([]Val{left, right}), nil
	}
}

// valTypeName returns a human-readable type name for a Val, used in error messages.
// For scalars the precise subtype (null/boolean/number/string) is returned so that
// error messages satisfy the spec requirement to name left/right types.
func valTypeName(v Val) string {
	switch vv := v.(type) {
	case *ArrayVal:
		return "array"
	case *ObjectVal:
		return "object"
	case *ScalarVal:
		switch vv.Type {
		case ScalarNull:
			return "null"
		case ScalarBoolean:
			return "boolean"
		case ScalarNumber:
			return "number"
		default:
			return "string"
		}
	default:
		return "scalar"
	}
}

// mergeObjectConcat merges two objects for object concatenation.
// Key order follows left (earlier), new keys from right are appended.
// For duplicate keys, right (later) values win.
func mergeObjectConcat(left, right *ObjectVal) *ObjectVal {
	result := newObjectVal()
	// seed with left keys in order
	for _, k := range left.keys {
		result.set(k, left.values[k])
	}
	// merge right keys: override existing values, append new keys
	for _, k := range right.keys {
		rv := right.values[k]
		if lv, ok := result.values[k]; ok {
			// both object → recursive merge preserving order
			if lo, lok := lv.(*ObjectVal); lok {
				if ro, rok := rv.(*ObjectVal); rok {
					result.values[k] = mergeObjectConcat(lo, ro)
					continue
				}
			}
			// right wins for value
			result.values[k] = rv
		} else {
			result.set(k, rv)
		}
	}
	return result
}

// concatTwoArrays concatenates two ArrayVals into a new ArrayVal.
func concatTwoArrays(left, right *ArrayVal) *ArrayVal {
	result := &ArrayVal{Elements: make([]Val, 0, len(left.Elements)+len(right.Elements))}
	result.Elements = append(result.Elements, left.Elements...)
	result.Elements = append(result.Elements, right.Elements...)
	return result
}

func (r *resolver) concatStrings(vals []Val) Val {
	var sb strings.Builder
	for _, v := range vals {
		if v == nil {
			continue
		}
		sb.WriteString(valToString(v))
	}
	return &ScalarVal{Raw: sb.String(), Type: ScalarString}
}

func valToString(v Val) string {
	switch vv := v.(type) {
	case *ScalarVal:
		return vv.Raw
	default:
		return fmt.Sprintf("%v", v)
	}
}

func (r *resolver) lookupPath(obj *ObjectVal, segments []string) (Val, bool) {
	if obj == nil || len(segments) == 0 {
		return nil, false
	}
	v, ok := obj.Get(segments[0])
	if !ok {
		return nil, false
	}
	if len(segments) == 1 {
		return v, true
	}
	child, ok2 := v.(*ObjectVal)
	if !ok2 {
		return nil, false
	}
	return r.lookupPath(child, segments[1:])
}

func (r *resolver) lookupPathObj(obj *ObjectVal, segments []string) (*ObjectVal, bool) {
	v, ok := r.lookupPath(obj, segments)
	if !ok {
		return nil, false
	}
	ov, ok := v.(*ObjectVal)
	return ov, ok
}

// saveReplacedPlaceholder saves the substitution or concatenation that setPath
// is about to replace with an object on the way to key's last segment
// (`b = ${x}`, then `b.c = 1`): it may resolve to an object, which then merges
// below the new one. A value already saved below it stays instead: there is
// room for one, and the placeholder may turn out undefined (`a.x = 1`,
// `a = ${?U}`, `a.y = 2`).
func (r *resolver) saveReplacedPlaceholder(obj *ObjectVal, key, pathPrefix []string, field *parser.FieldNode) {
	for i, seg := range key[:len(key)-1] {
		existing, ok := obj.Get(seg)
		if !ok {
			return
		}
		if child, isObj := existing.(*ObjectVal); isObj {
			obj = child
			continue
		}
		if _, saved := obj.priorValues[seg]; !saved && mayBeUndefined(existing) {
			fullKey := segmentsToKey(append(append([]string{}, pathPrefix...), key[:i+1]...))
			if prior, doSave := foldOrSkipPrior(existing, fullKey, nil); doSave {
				r.notePrior(prior, existing, r.depth+i, fullKey, field)
				obj.priorValues[seg] = prior
			}
		}
		return
	}
}

// keepsSavedBelow reports whether saved, the value saved below the object
// existing, must stay when the object val merges over existing: saved is a
// substitution or concatenation that may still give an object to merge with,
// and neither object looks back at the other.
func keepsSavedBelow(saved, existing, val Val) bool {
	if saved == nil || !mayBeUndefined(saved) {
		return false
	}
	eo, eok := existing.(*ObjectVal)
	nv, nok := val.(*ObjectVal)
	return eok && nok && isPlain(eo) && isPlain(nv)
}

// mayBeUndefined reports whether only resolving tells if v gives a value (and
// of what kind).
func mayBeUndefined(v Val) bool {
	switch v.(type) {
	case *substPlaceholder, *concatPlaceholder:
		return !isPlain(v)
	}
	return false
}

// isPlain reports whether v, saved previous values included, holds no
// substitution, and no concatenation other than text (`10 s`).
func isPlain(v Val) bool {
	switch t := v.(type) {
	case *substPlaceholder:
		return false
	case *concatPlaceholder:
		for _, e := range t.vals {
			if _, ok := e.(*ScalarVal); !ok {
				return false
			}
		}
	case *ArrayVal:
		for _, e := range t.Elements {
			if !isPlain(e) {
				return false
			}
		}
	case *ObjectVal:
		for _, e := range t.values {
			if !isPlain(e) {
				return false
			}
		}
		for _, e := range t.priorValues {
			if !isPlain(e) {
				return false
			}
		}
	}
	return true
}

func (r *resolver) setPath(obj *ObjectVal, segments []string, val Val, fullPath []string, field *parser.FieldNode) {
	if len(segments) == 1 {
		key := segments[0]
		fullKey := segmentsToKey(fullPath)
		// Deep merge if both existing and new values are objects
		if existing, ok := obj.Get(key); ok {
			keep := keepsSavedBelow(obj.priorValues[key], existing, val)
			if eo, eok := existing.(*ObjectVal); eok {
				if nv, nok := val.(*ObjectVal); nok {
					var composed bool
					val = deepMergeTracked(nv, eo, fullPath, true, &composed) // new over existing: nv=dst wins
					if composed {
						r.noteComposed(val, r.depth+len(fullPath)-1, fullKey, field)
					}
				}
			}
			// #120: always save existing as prior (mirror of the top-level
			// resolveObject duplicate-key change). The previous !merged gate
			// silently dropped the multi-segment object-merge case
			// (`r.s = {v=1}; r.s = {history = ${r.s}, v=2}`) where the merged
			// val retained `${r.s}` but no prior was recorded.
			// See foldOrSkipPrior for the three-way decision (save / fold / skip).
			//
			// #135: prefer r.priorValues[fullKey] as the running prior, but fall
			// back to the object-scoped prior obj.priorValues[key]. A nested
			// include `+=` chain (e.g. `srv { items += ... }` across includes)
			// records its accumulated prior on the merged object (deepMerge's
			// selfRefFullKey stitch) rather than r.priorValues, so without this
			// fallback `srv.items += "main"` folds against nil and drops the
			// earlier includes' elements.
			old := r.priorValues[fullKey]
			if old == nil {
				old = obj.priorValues[key]
			}
			priorToSave, doSave := foldOrSkipPrior(existing, fullKey, old)
			if doSave && !keep {
				r.notePrior(priorToSave, existing, r.depth+len(fullPath)-1, fullKey, field, r.priorValues[fullKey], obj.priorValues[key])
				// Write r.priorValues keyed by the FULL dotted path. The previous
				// implementation deliberately avoided r.priorValues because it
				// used the bare leaf key (which would collide with an unrelated
				// top-level key of the same name). The full-path key has no
				// collision risk: "foo.a" never matches a top-level "a".
				// resolveSubst at L685 looks up r.priorValues[key] where key is
				// already the full dotted path of the placeholder, so the entry
				// is reachable from the self-ref branch with resolving=true.
				r.priorValues[fullKey] = priorToSave
				obj.priorValues[key] = priorToSave
			}
		}
		obj.set(key, val)
		return
	}
	child, ok := obj.Get(segments[0])
	var childObj *ObjectVal
	if ok {
		childObj, _ = child.(*ObjectVal)
	}
	if childObj == nil {
		childObj = newObjectVal()
	} else {
		r.objectChanged() // an existing object, about to change in place
	}
	r.setPath(childObj, segments[1:], val, fullPath, field)
	obj.set(segments[0], childObj)
}

// includeExtensions is the list of extensions to probe when an include path
// has no extension, per the HOCON spec (properties first, then JSON, then HOCON).
var includeExtensions = []string{".properties", ".json", ".conf"}

func (r *resolver) resolveInclude(inc *parser.IncludeNode, pathPrefix []string) (*ObjectVal, error) {
	// E11: dispatch package includes to loadPackageInclude.
	if inc.IsPackage {
		obj, err := r.loadPackageInclude(inc.PkgID, inc.PkgFile)
		if err != nil {
			return nil, err
		}
		if len(pathPrefix) > 0 {
			relativizeVals(obj, pathPrefix)
		}
		return obj, nil
	}

	path := inc.Path
	if !filepath.IsAbs(path) {
		if inc.IsFile {
			// file() includes resolve relative to the process working directory,
			// NOT relative to the including file's directory (BaseDir).
			wd, err := os.Getwd()
			if err != nil {
				return nil, &ResolveError{Message: "cannot determine working directory: " + err.Error()}
			}
			path = filepath.Join(wd, path)
		} else {
			path = filepath.Join(r.opts.BaseDir, path)
		}
	}

	var included *ObjectVal

	// Single file with explicit extension.
	if filepath.Ext(path) != "" {
		obj, err := r.loadIncludeFile(path, inc.Required)
		if err != nil {
			return nil, err
		}
		included = obj
	} else {
		// No extension: probe all known extensions and merge all found files.
		// Per HOCON spec, .properties first, then .json, then .conf (HOCON last).
		merged := newObjectVal()
		found := false
		for _, ext := range includeExtensions {
			p := path + ext
			if _, err := os.Stat(p); err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return nil, &ResolveError{
					Message:  "cannot stat include file: " + err.Error(),
					FilePath: p,
				}
			}
			obj, err := r.loadIncludeFile(p, true)
			if err != nil {
				return nil, err
			}
			found = true
			merged = deepMerge(obj, merged)
		}
		if !found {
			if inc.Required {
				return nil, &ResolveError{
					Message:  fmt.Sprintf("cannot read include file: no file found for %q (tried %v)", inc.Path, includeExtensions),
					FilePath: path,
				}
			}
			return newObjectVal(), nil
		}
		included = merged
	}

	// Relativize substitution placeholders in the included object so that
	// paths like ${x} become ${prefix.x} when included under a nested scope.
	if len(pathPrefix) > 0 {
		relativizeVals(included, pathPrefix)
	}

	return included, nil
}

// relativizeVals recursively walks all values in obj and prepends prefix segments to
// any substPlaceholder paths, recording prefixLen so the resolver can fall
// back to the original (non-relativized) path if the relativized one is not found.
func relativizeVals(obj *ObjectVal, prefixSegments []string) {
	relativizeObject(obj, prefixSegments, make(map[Val]bool))
}

// relativizeObject does the work of relativizeVals. Objects and arrays are
// rewritten in place, and a prior value used twice (`a = ${a}${a}`) is one
// array reached by two ways, so done holds those already rewritten: a second
// visit would put the prefix before their paths again.
func relativizeObject(obj *ObjectVal, prefixSegments []string, done map[Val]bool) {
	if done[obj] {
		return
	}
	done[obj] = true
	for _, k := range obj.keys {
		obj.values[k] = relativizeVal(obj.values[k], prefixSegments, done)
	}
	for k, v := range obj.priorValues {
		obj.priorValues[k] = relativizeVal(v, prefixSegments, done)
	}
}

func relativizeVal(v Val, prefixSegments []string, done map[Val]bool) Val {
	switch vv := v.(type) {
	case *substPlaceholder:
		// Create a new SubstNode with the relativized path.
		// Accumulate prefixLen so multi-layer includes compose correctly.
		newNode := &parser.SubstNode{}
		*newNode = *vv.node
		newSegments := make([]lexer.Segment, 0, len(prefixSegments)+len(vv.segments))
		newSegments = append(newSegments, strSegs(prefixSegments)...)
		newSegments = append(newSegments, vv.segments...)
		newNode.Path = segmentsToKey(segTexts(newSegments))
		return &substPlaceholder{
			node:        newNode,
			segments:    newSegments,
			prefixLen:   vv.prefixLen + len(prefixSegments),
			listSuffix:  vv.listSuffix,
			knownAbsent: vv.knownAbsent,
		}
	case *concatPlaceholder:
		newVals := make([]Val, len(vv.vals))
		for i, cv := range vv.vals {
			newVals[i] = relativizeVal(cv, prefixSegments, done)
		}
		return &concatPlaceholder{vals: newVals}
	case *ObjectVal:
		relativizeObject(vv, prefixSegments, done)
		return vv
	case *ArrayVal:
		if done[vv] {
			return vv
		}
		done[vv] = true
		for i, elem := range vv.Elements {
			vv.Elements[i] = relativizeVal(elem, prefixSegments, done)
		}
		return vv
	default:
		return v
	}
}

// loadIncludeFile reads, parses, and resolves a single include file.
// When required=false a missing file is silently ignored (returns empty object).
func (r *resolver) loadIncludeFile(path string, required bool) (*ObjectVal, error) {
	// Normalize path for reliable circular detection.
	// Clean removes ".." / "." segments; Abs makes relative paths absolute.
	canonicalPath := filepath.Clean(path)
	if abs, err := filepath.Abs(canonicalPath); err == nil {
		canonicalPath = abs
	}

	// Circular include detection using shared stack.
	for _, p := range *r.includeStack {
		if p == canonicalPath {
			return nil, &ResolveError{
				Message:  fmt.Sprintf("circular include: %s", path),
				FilePath: path,
			}
		}
	}
	*r.includeStack = append(*r.includeStack, canonicalPath)
	defer func() {
		*r.includeStack = (*r.includeStack)[:len(*r.includeStack)-1]
	}()

	data, err := os.ReadFile(path)
	if err != nil {
		if !required && os.IsNotExist(err) {
			// Non-required include: silently ignore missing file per HOCON spec.
			return newObjectVal(), nil
		}
		// For required includes, or non-ENOENT errors on optional includes,
		// always propagate (permission errors etc. should not be silently swallowed).
		return nil, &ResolveError{
			Message:  "cannot read include file: " + err.Error(),
			FilePath: path,
		}
	}

	// .properties files: use dedicated parser instead of HOCON lexer.
	// Standard .properties syntax (e.g. ! comments, URL values) is not valid HOCON.
	if filepath.Ext(path) == ".properties" {
		props, err := properties.Parse(string(data))
		if err != nil {
			return nil, &ResolveError{
				Message:  "cannot parse include file: " + err.Error(),
				FilePath: path,
			}
		}
		for key := range props {
			// Each key segment before the last implies an object.
			if r.depth+strings.Count(key, ".") > maxDepth {
				e := errNestingTooDeep(key, 0, 0)
				e.FilePath = path
				return nil, e
			}
		}
		return propsToObjectVal(props), nil
	}

	// S3.1 (corrected, xx.hocon E10): an empty / whitespace-only / comment-only
	// include file parses to the empty object naturally — the former #105
	// Lightbend-compat carve-out is now simply the rule, enforced by the parser
	// itself (parseRoot returns an empty ObjectNode for an EOF-only stream).
	obj, err := r.parseAndResolve(data, path)
	if err != nil {
		return nil, err
	}

	return obj, nil
}

// parseAndResolve parses raw HOCON/JSON data and builds it into an UNRESOLVED
// ObjectVal (#135). Substitutions are deliberately left as placeholders: the
// parent relativizes them and resolves them once over the fully-merged
// document, so a ref like `computed = ${base}` picks up a `base` overridden by
// a later include rather than freezing to the include-local value.
func (r *resolver) parseAndResolve(data []byte, filePath string) (*ObjectVal, error) {
	ast, err := parser.ParseBytes(data)
	if err != nil {
		// S14b.1 (HOCON.md L993-994): an included file must contain an object,
		// not an array. The document is valid syntax (S3.5) — surface the type
		// constraint as a ResolveError naming THIS file. The conversion lives
		// at the ParseBytes site (not in loadIncludeFile) so nested include
		// chains name the innermost file that actually has the array root.
		if errors.Is(err, parser.ErrArrayAtRoot) {
			// The included-source identity lives in FilePath (the public
			// Error() prefixes it); keeping it out of Message avoids the
			// path rendering twice.
			return nil, &ResolveError{
				Message:  "included file has array at file root — an included file must contain an object, not an array (HOCON.md L993-994)",
				FilePath: filePath,
				Cause:    err,
			}
		}
		return nil, err
	}
	childResolver := &resolver{
		opts: Options{
			BaseDir:       filepath.Dir(filePath),
			PackageLookup: r.opts.PackageLookup, // E11: propagate so nested package includes resolve (Codex must-fix #1)
		},
		resolving:     make(map[string]bool),
		resolvedCache: make(map[string]Val),
		priorValues:   make(map[string]Val),
		includeStack:  r.includeStack,
		lenient:       true,    // don't error on unresolved substitutions; leave as placeholders
		depth:         r.depth, // the included object merges at the include site
		filePath:      filePath,
	}
	// Phase 1 only: build the tree, leave substitutions unresolved.
	return childResolver.resolveObject(ast, nil, nil)
}

// loadPackageInclude resolves a package(...) include directive (E11).
// It looks up (identifier, file) via opts.PackageLookup, performs cycle detection
// using a length-prefixed key in the shared includeStack, then parses and resolves
// the registered content.
//
// Per E11 decision 4: lookup miss is always a hard error, regardless of inc.Required.
func (r *resolver) loadPackageInclude(identifier, file string) (*ObjectVal, error) {
	// Build cycle-detection key: length-prefixed to avoid ambiguity (E11 decision 8 / design Decision 10).
	// Format: "package:<len(identifier)>:<identifier>:<file>"
	cycleKey := fmt.Sprintf("package:%d:%s:%s", len(identifier), identifier, file)
	for _, p := range *r.includeStack {
		if p == cycleKey {
			return nil, &ResolveError{
				Message: fmt.Sprintf("circular include: package(%q, %q)", identifier, file),
			}
		}
	}
	*r.includeStack = append(*r.includeStack, cycleKey)
	defer func() {
		*r.includeStack = (*r.includeStack)[:len(*r.includeStack)-1]
	}()

	// Lookup content from registry (via injected callback).
	var content []byte
	if r.opts.PackageLookup != nil {
		var lookupErr error
		content, lookupErr = r.opts.PackageLookup(identifier, file)
		if lookupErr != nil {
			// Preserve the original error cause so callers can distinguish a registry miss
			// from other lookup failures (I/O error, permission denied, etc.) via errors.Is/As.
			// The lookup's own error says why (a registry miss carries its import hint),
			// so only the package(...) context is added here.
			return nil, &ResolveError{
				Message: fmt.Sprintf("package(%q, %q): %s", identifier, file, lookupErr.Error()),
				Cause:   lookupErr,
			}
		}
	} else {
		return nil, &ResolveError{
			Message: fmt.Sprintf("package(%q, %q): no package lookup configured", identifier, file),
		}
	}

	// S3.1 (corrected, xx.hocon E10): empty / whitespace-only / comment-only
	// content parses to the empty object naturally and contributes {} (E11
	// decision 4 note) — no zero-byte special-case needed.

	// Build a synthetic virtual path used as a descriptive label in error messages.
	// parseAndResolvePackage inherits r.opts.BaseDir for any nested file includes
	// within the package content (unusual but valid); BaseDir is not derived from
	// virtualPath — it comes from the resolver options already set on r.
	virtualPath := fmt.Sprintf("package:%s:%s", identifier, file)
	obj, err := r.parseAndResolvePackage(content, virtualPath)
	if err != nil {
		return nil, err
	}
	return obj, nil
}

// parseAndResolvePackage is like parseAndResolve but for package content (no BaseDir from filePath).
// virtualPath is a descriptive label of the form "package:<identifier>:<file>" used in error messages.
// Uses opts.BaseDir as the base for any nested file includes.
func (r *resolver) parseAndResolvePackage(data []byte, virtualPath string) (*ObjectVal, error) {
	ast, err := parser.ParseBytes(data)
	if err != nil {
		// S14b.1: registered package content with an array root — same type
		// constraint as file includes, naming the virtual package path.
		// Converted here (the ParseBytes site) so nested chains name the
		// innermost source.
		if errors.Is(err, parser.ErrArrayAtRoot) {
			// Same as the file-include variant: identity in FilePath only.
			return nil, &ResolveError{
				Message:  "included file has array at file root — an included file must contain an object, not an array (HOCON.md L993-994)",
				FilePath: virtualPath,
				Cause:    err,
			}
		}
		// Wrap raw parser error with package context so the user knows which
		// package failed. Cause preserves the chain for errors.Is/As.
		return nil, &ResolveError{
			Message:  fmt.Sprintf("in %s: %s", virtualPath, err.Error()),
			FilePath: virtualPath,
			Cause:    err,
		}
	}
	childResolver := &resolver{
		opts: Options{
			BaseDir:       r.opts.BaseDir, // inherit parent BaseDir for nested file includes
			PackageLookup: r.opts.PackageLookup,
		},
		resolving:     make(map[string]bool),
		resolvedCache: make(map[string]Val),
		priorValues:   make(map[string]Val),
		includeStack:  r.includeStack,
		lenient:       true,
		depth:         r.depth, // the included object merges at the include site
	}
	// Phase 1 only: build the tree, leave substitutions unresolved (#135).
	obj, err := childResolver.resolveObject(ast, nil, nil)
	if err != nil {
		// Wrap build error with package context.
		return nil, &ResolveError{
			Message:  fmt.Sprintf("in %s: %s", virtualPath, err.Error()),
			FilePath: virtualPath,
		}
	}
	return obj, nil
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

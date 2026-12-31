// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package resolver

// What a getter finds in a tree that may hold Kept values (E12 decision 12,
// xx.hocon docs/fixture-conventions.md "Getter assertions").

// Found is what At finds at a path.
type Found int

const (
	// FoundValue is a value at the path: a Kept one too.
	FoundValue Found = iota
	// FoundMissing is no value there, also below a null (Lightbend's
	// ConfigException.Null, a Missing).
	FoundMissing
	// FoundNonObject is a path that continues below a scalar or a list
	// (Lightbend's WrongType).
	FoundNonObject
	// FoundNotResolved is a path that continues below a Kept value which may
	// still hold or hide the key.
	FoundNotResolved
)

// At is what is at path below o: the value when found is FoundValue, else the
// value the path could not continue through and how many segments lead to it.
//
// A path passes through an object, and through the top object of a kept merge
// stack where the key's own value there ignores fallbacks: whatever the kept
// entries below resolve to cannot change it (Lightbend's peek,
// resolution-model §8.2, §11 J7).
func (o *ObjectVal) At(path []string) (v Val, depth int, found Found) {
	if o == nil { // the zero Config
		return nil, 0, FoundMissing
	}
	v = o
	for i, k := range path {
		var next Val
		var ok bool
		switch t := v.(type) {
		case *ObjectVal:
			if next, ok = t.values[k]; !ok {
				return v, i, FoundMissing
			}
		case *Kept:
			top := t.TopObject()
			if top == nil {
				return v, i, FoundNotResolved
			}
			if next, ok = top.values[k]; !ok || !ignoresFallbacks(next) {
				return v, i, FoundNotResolved
			}
		case *ScalarVal:
			if t.Type == ScalarNull {
				return v, i, FoundMissing
			}
			return v, i, FoundNonObject
		default:
			return v, i, FoundNonObject
		}
		v = next
	}
	return v, len(path), FoundValue
}

// TopObject is the object on top of a kept merge stack, or nil: the stack is
// then an object, whatever its lower entries resolve to.
func (k *Kept) TopObject() *ObjectVal {
	if k.Kind != KeptStack && k.Kind != KeptMerge || len(k.Parts) == 0 {
		return nil
	}
	top, _ := k.Parts[0].(*ObjectVal)
	return top
}

// ignoresFallbacks is resolution-model §1.2 on a field's public value: what a
// field's stack ignores is decided by its last entry.
func ignoresFallbacks(v Val) bool {
	switch t := v.(type) {
	case *ScalarVal:
		return true
	case *ArrayVal:
		return !ContainsPlaceholders(t)
	case *ObjectVal:
		return t.flag
	case *Kept:
		if t.Kind == KeptStack {
			return ignoresFallbacks(t.Parts[len(t.Parts)-1])
		}
	}
	return false
}

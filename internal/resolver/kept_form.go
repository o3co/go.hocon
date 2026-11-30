// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package resolver

// What a value resolved with AllowUnresolved keeps in place of a value it
// could not resolve, for a caller that walks the result (the model-corpora
// runner writes it in the corpora's encoding). ObjectVal, ArrayVal and
// ScalarVal are walked through their own exported methods and fields.

// KeptSubst reports v as a substitution kept unresolved: its path segments
// and whether it is optional. ok is false for any other value, and for the
// internal stand-in of an optional self-reference with no prior value.
func KeptSubst(v Val) (path []string, optional, ok bool) {
	s, isSubst := v.(*substPlaceholder)
	if !isSubst || s.knownAbsent {
		return nil, false, false
	}
	path = make([]string, len(s.segments))
	for i, seg := range s.segments {
		path[i] = seg.Text
	}
	return path, s.node.Optional, true
}

// KeptConcat reports v as a concatenation kept unresolved: its pieces, in
// order. ok is false for any other value.
func KeptConcat(v Val) (pieces []Val, ok bool) {
	c, isConcat := v.(*concatPlaceholder)
	if !isConcat {
		return nil, false
	}
	return c.vals, true
}

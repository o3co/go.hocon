// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package resolver

// What a value resolved with AllowUnresolved keeps in place of a value it
// could not resolve, for a caller that walks the result. Shims over Kept,
// removed with the old resolver's surface.

// KeptSubst reports v as a substitution kept unresolved: its path segments
// and whether it is optional.
func KeptSubst(v Val) (path []string, optional, ok bool) {
	k, isKept := v.(*Kept)
	if !isKept || k.Kind != KeptSubstitution {
		return nil, false, false
	}
	return k.Path, k.Optional, true
}

// KeptConcat reports v as a concatenation kept unresolved: its pieces, in
// order.
func KeptConcat(v Val) (pieces []Val, ok bool) {
	k, isKept := v.(*Kept)
	if !isKept || k.Kind != KeptConcatenation {
		return nil, false
	}
	return k.Parts, true
}

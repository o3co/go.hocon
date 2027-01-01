// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package resolver

import "testing"

// Weights that stopped at the ceiling are added without an overflow, in a list
// and in an object.
func TestKeptWeightStopsAtTheCeiling(t *testing.T) {
	top := &Kept{weight: 1 << 61}
	list := &ArrayVal{Elements: []Val{top, top, top, top}}
	obj := &ObjectVal{
		keys:   []string{"a", "b", "c", "d"},
		values: map[string]Val{"a": top, "b": top, "c": top, "d": top},
	}
	for name, v := range map[string]Val{"list": list, "object": obj} {
		if got := KeptWeight(v); got != 1<<61 {
			t.Errorf("%s: KeptWeight = %d, want %d", name, got, int64(1)<<61)
		}
	}
}

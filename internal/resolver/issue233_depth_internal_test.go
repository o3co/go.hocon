// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package resolver

import (
	"strings"
	"testing"
)

// nestedArrayVal is n arrays around a scalar.
func nestedArrayVal(n int) Val {
	var v Val = &ScalarVal{Raw: "1", Type: ScalarNumber}
	for i := 0; i < n; i++ {
		v = &ArrayVal{Elements: []Val{v}}
	}
	return v
}

// ResolveTree takes trees that did not come from one BuildTree (WithFallback
// merges them), so it checks its input, priors included: the recursive walks
// over the tree visit priors whether or not resolution uses them.
func TestIssue233_ResolveTreeChecksItsInput(t *testing.T) {
	tree := NewObjectVal()
	tree.Set("a", &ScalarVal{Raw: "1", Type: ScalarNumber})
	tree.SetPrior("a", nestedArrayVal(stackBound+1))
	_, err := ResolveTree(tree, Options{})
	if err == nil || !strings.Contains(err.Error(), "nesting too deep") {
		t.Fatalf("want a nesting-depth error, got %v", err)
	}
	ok := NewObjectVal()
	ok.Set("a", &ScalarVal{Raw: "1", Type: ScalarNumber})
	ok.SetPrior("a", nestedArrayVal(stackBound-1))
	if _, err := ResolveTree(ok, Options{}); err != nil {
		t.Fatalf("an unused prior within the bound must resolve: %v", err)
	}
}

// heights is linear in distinct containers: a value that doubles on every
// level by sharing is checked without expanding it.
func TestIssue233_HeightsSharesWork(t *testing.T) {
	var v Val = &ScalarVal{Raw: "1", Type: ScalarNumber}
	for i := 0; i < 200; i++ {
		v = &ArrayVal{Elements: []Val{v, v}}
	}
	h := newHeights(true)
	if h.exceeds(v, 200) {
		t.Fatal("height 200 must not exceed 200")
	}
	if !h.exceeds(v, 199) {
		t.Fatal("height 200 must exceed 199")
	}
	if len(h.memo) != 200 {
		t.Fatalf("memo has %d entries, want 200 (one per distinct container)", len(h.memo))
	}
}

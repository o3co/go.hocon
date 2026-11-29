// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package resolver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/o3co/go.hocon/internal/parser"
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

// Priors an include saves are forgotten by the depth memo once superseded.
// Below the top level an include saves its prior in the object's slot only;
// a later field supersedes both slots, and both must be forgotten (round 3
// forgot only the resolver's, which kept each superseded merge result alive:
// 572 MB peak instead of 6 MB). Here every save folds a self-reference, so
// each prior is composed, holds objects (so its height is kept only until
// it is superseded), and the memo must hold the live ones only.
// Checked on the live resolver, since its memo goes with it.
func TestIssue233_SupersededIncludePriorsAreNotKept(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	b.WriteString("x {\n")
	for i := 0; i < 1000; i++ {
		b.WriteString("k = { v = ${?x.k} }\ninclude \"f.conf\"\n")
	}
	b.WriteString("}\n")
	if err := os.WriteFile(filepath.Join(dir, "f.conf"), []byte("k = { v = ${?k} }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ast, err := parser.Parse(b.String())
	if err != nil {
		t.Fatal(err)
	}
	stack := make([]string, 0, 8)
	r := &resolver{
		opts:          Options{BaseDir: dir},
		resolving:     make(map[string]bool),
		resolvedCache: make(map[string]Val),
		priorValues:   make(map[string]Val),
		includeStack:  &stack,
	}
	if _, err := r.resolveObject(ast, nil, nil); err != nil {
		t.Fatal(err)
	}
	if r.composed == nil {
		t.Fatal("no composed value was checked")
	}
	kept := 0
	for _, e := range r.composed.memo {
		if !e.permanent {
			kept++
		}
	}
	if kept > 10 {
		t.Fatalf("the memo keeps %d prior heights after 2,000 superseded priors", kept)
	}
}

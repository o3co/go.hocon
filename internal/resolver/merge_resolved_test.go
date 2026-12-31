// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package resolver

import (
	"fmt"
	"strings"
	"testing"

	"github.com/o3co/go.hocon/internal/parser"
)

// dumpVal is v with everything a later merge or read can see: key order, flags,
// and whether a string was unquoted.
func dumpVal(v Val) string {
	switch t := v.(type) {
	case *ObjectVal:
		parts := make([]string, len(t.keys))
		for i, k := range t.keys {
			parts[i] = k + "=" + dumpVal(t.values[k])
		}
		return fmt.Sprintf("{flag=%v %s}", t.flag, strings.Join(parts, ","))
	case *ArrayVal:
		parts := make([]string, len(t.Elements))
		for i, e := range t.Elements {
			parts[i] = dumpVal(e)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case *ScalarVal:
		return fmt.Sprintf("%q/%v/%v", t.Raw, t.Type, t.unquoted)
	}
	return fmt.Sprintf("%T", v)
}

// MergeResolved gives what the merge of the two trees gives, for every pair.
func TestMergeResolvedIsTheTreeMerge(t *testing.T) {
	docs := []string{
		``,
		`a = 1, b = x`,
		`b = "x", a = null, c = [1, {d = 1}]`,
		`a { x = 1, y { z = 1 } }`,
		`a { y { w = 2 }, x { q = 1 } }`,
		`a { y = 5, n = 1 }`,
		`a = 5, a { x = 2, y { v = 3 } }`, // a ignores fallbacks
		`a { y = 5, y { u = 1 } }`,        // a.y does
		`a = [1], b { a = 1 }`,
		`o { p = 1 }, a = ${o}, b = ${o}`,
		`o { p { q = 1 } }, a = ${o} { p { r = 2 } }, b = [${o}]`,
	}
	objs := make([]*ObjectVal, len(docs))
	for i, d := range docs {
		ast, err := parser.ParseBytes([]byte(d))
		if err != nil {
			t.Fatal(err)
		}
		res, err := Resolve(ast, Options{})
		if err != nil {
			t.Fatalf("%s: %v", d, err)
		}
		objs[i] = res.Root
	}
	same := func(name string, x, y *ObjectVal) *ObjectVal {
		t.Helper()
		before := dumpVal(x) + dumpVal(y)
		got := MergeResolved(x, y)
		want := MergeTrees(TreeFromObject(x), TreeFromObject(y)).PendingView()
		if dumpVal(got) != dumpVal(want) {
			t.Errorf("%s:\n got %s\nwant %s", name, dumpVal(got), dumpVal(want))
		}
		if dumpVal(x)+dumpVal(y) != before {
			t.Errorf("%s: an operand changed", name)
		}
		return got
	}
	for i, x := range objs {
		for j, y := range objs {
			got := same(docs[i]+" over "+docs[j], x, y)
			for k, z := range objs {
				same(docs[i]+" over "+docs[j]+" over "+docs[k], got, z)
			}
		}
	}
}

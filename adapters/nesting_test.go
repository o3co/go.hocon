// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package adapters_test

import (
	"strings"
	"testing"

	"github.com/o3co/go.hocon"
	"github.com/o3co/go.hocon/adapters/json5"
	"github.com/o3co/go.hocon/adapters/toml"
	"github.com/o3co/go.hocon/adapters/yaml"
)

// maxNesting is the limit the core and the adapters share.
const maxNesting = 5000

// A document nested past the limit is an error from the adapter, not a crash
// (go.hocon#234). The largest inputs here ended the process, or took gigabytes,
// before the limit was in place.
func TestNestingLimit(t *testing.T) {
	arrays := func(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }
	for _, tc := range []struct {
		name  string
		parse func([]byte, string) (*hocon.Config, error)
		// doc is a document whose deepest object or array is at depth n.
		doc func(n int) string
	}{
		{"json5 arrays", json5.Parse, func(n int) string { return "{a:" + arrays(n) + "}" }},
		{"json5 objects", json5.Parse, func(n int) string {
			return strings.Repeat("{a:", n+1) + "1" + strings.Repeat("}", n+1)
		}},
		{"toml dotted key", toml.Parse, func(n int) string { return strings.Repeat("a.", n) + "a = 1" }},
		{"toml table header", toml.Parse, func(n int) string { return "[" + strings.Repeat("a.", n-1) + "a]" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.parse([]byte(tc.doc(maxNesting)), "app.conf"); err != nil {
				t.Errorf("at the limit: %v", err)
			}
			for _, n := range []int{maxNesting + 1, 1_000_000} {
				_, err := tc.parse([]byte(tc.doc(n)), "app.conf")
				if err == nil || !strings.Contains(err.Error(), "nesting too deep") || !strings.Contains(err.Error(), "app.conf: ") {
					t.Errorf("depth %d: err = %v, want the nesting error naming the source", n, err)
				}
			}
		})
	}
}

// The depth is that of the value, not a running total: siblings do not add up.
func TestNestingLimitSiblings(t *testing.T) {
	deep := strings.Repeat("[", maxNesting-1) + strings.Repeat("]", maxNesting-1)
	if _, err := json5.Parse([]byte("{a:["+deep+","+deep+"],b:"+deep+"}"), ""); err != nil {
		t.Errorf("Parse: %v", err)
	}
}

// yaml.FromValue takes a tree the caller built, which can even contain itself.
func TestNestingLimitYAMLFromValue(t *testing.T) {
	nested := func(n int) any {
		var v any = "leaf"
		for i := 0; i < n; i++ {
			v = []any{v}
		}
		return map[string]any{"a": v}
	}
	if _, err := yaml.FromValue(nested(maxNesting), "injected"); err != nil {
		t.Errorf("at the limit: %v", err)
	}
	self := map[any]any{}
	self["a"], self["b"] = self, []any{self}
	// Copying a level at a time would take 5,000 times this.
	wide := make([]any, 100_000)
	wide[len(wide)-1] = wide
	for name, doc := range map[string]any{
		"over the limit":         nested(maxNesting + 1),
		"contains itself":        self,
		"contains a wide itself": map[string]any{"a": wide},
	} {
		_, err := yaml.FromValue(doc, "injected")
		if err == nil || !strings.Contains(err.Error(), "nesting too deep") {
			t.Errorf("%s: err = %v, want the nesting error", name, err)
		}
	}
}

// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

import (
	"fmt"
	"testing"

	"github.com/o3co/go.hocon"
	"github.com/o3co/go.hocon/internal/yamlscenario"
)

// getterRecorder is a scenarioT that records failures, so the runner's own
// getter checks can be tested.
type getterRecorder struct{ failures []string }

func (r *getterRecorder) Helper()             {}
func (r *getterRecorder) Logf(string, ...any) {}
func (r *getterRecorder) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}
func (r *getterRecorder) Fatalf(format string, args ...any) { r.Errorf(format, args...) }

// The getter assertions fail when they should and pass when they should; an
// assertion the runner does not know fails instead of passing unchecked.
func TestDeferredResolutionGetterAssertions(t *testing.T) {
	cfg, err := hocon.ParseString("obj { x = 1 }\nnul { y = null }\nn = 1\ns = hi\nz = null\nlist = [1, 2]\n")
	if err != nil {
		t.Fatal(err)
	}
	str := func(s string) *string { return &s }
	i64 := func(i int64) *int64 { return &i }
	for _, tc := range []struct {
		name string
		g    yamlscenario.GetterAssert
		fail bool
	}{
		{"TypeError on an object", yamlscenario.GetterAssert{Path: "obj", ExpectError: "TypeError"}, false},
		{"TypeError on a list", yamlscenario.GetterAssert{Path: "list", ExpectError: "TypeError"}, false},
		{"TypeError on a string", yamlscenario.GetterAssert{Path: "s", ExpectError: "TypeError"}, true},
		{"TypeError on a missing key", yamlscenario.GetterAssert{Path: "nope", ExpectError: "TypeError"}, true},
		{"TypeError on null", yamlscenario.GetterAssert{Path: "z", ExpectError: "TypeError"}, true},
		{"unknown expectError", yamlscenario.GetterAssert{Path: "n", ExpectError: "Weird"}, true},
		{"no expectation", yamlscenario.GetterAssert{Path: "n"}, true},
		{"two expectations", yamlscenario.GetterAssert{Path: "n", ExpectInt: i64(1), ExpectString: str("1")}, true},
		{"expectObject matches", yamlscenario.GetterAssert{Path: "obj", ExpectObject: map[string]any{"x": 1}}, false},
		{"expectObject differs", yamlscenario.GetterAssert{Path: "obj", ExpectObject: map[string]any{"x": 2}}, true},
		{"expectObject with a string for a number", yamlscenario.GetterAssert{Path: "obj", ExpectObject: map[string]any{"x": "1"}}, true},
		{"expectObject null under another key", yamlscenario.GetterAssert{Path: "nul", ExpectObject: map[string]any{"x": nil}}, true},
		{"expectObject null matches", yamlscenario.GetterAssert{Path: "nul", ExpectObject: map[string]any{"y": nil}}, false},
		{"expectInt matches", yamlscenario.GetterAssert{Path: "n", ExpectInt: i64(1)}, false},
		{"expectInt on a missing key", yamlscenario.GetterAssert{Path: "nope", ExpectInt: i64(1)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &getterRecorder{}
			runGetter(rec, "unit", cfg, tc.g)
			if got := len(rec.failures) > 0; got != tc.fail {
				t.Fatalf("failed=%v, want %v (%v)", got, tc.fail, rec.failures)
			}
		})
	}
}

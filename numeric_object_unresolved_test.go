// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

import (
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// Each join next to a list converts its object on its own (resolution-model
// §1.3 rule 0, §1.4), also while parsing and with substitutions still in it:
// two such objects never merge.
func TestNumericObjectWithSubstitutionNextToAList(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"v = 1\na = [0] {0 = ${v}} {0 = 2}", `{"a":[0,1,2],"v":1}`},
		{"v = 1\na = [] {0 = ${v}} {0 = 2}", `{"a":[1,2],"v":1}`},
		{"v = 1\na = {0 = ${v}} [2]", `{"a":[1,2],"v":1}`},
		// The conversion comes before the optional is found missing.
		{"a = {0 = ${?missing}} [2]", `{"a":[2]}`},
		// Several assignments of an index key, too; the ignored key is not
		// evaluated.
		{"v = 3\na = [] {0 = 1, 0 = ${v}} {0 = 2}", `{"a":[3,2],"v":3}`},
		{"v = 2\na = {0 = 1, 0 = ${v}, other = ${missing}} []", `{"a":[2],"v":2}`},
		{"a = [1]\na = ${a} {0 = ${?a}} {0 = 3}", `{"a":[1,3]}`},
	} {
		cfg, err := hocon.ParseString(tc.src)
		if err != nil {
			t.Errorf("%s: %v", tc.src, err)
			continue
		}
		if got, err := cfg.RenderJSONForTest(); err != nil || got != tc.want {
			t.Errorf("%s: got %s (%v), want %s", tc.src, got, err, tc.want)
		}
	}
	if _, err := hocon.ParseString("a = [0] {k = ${?x}}"); err == nil {
		t.Error("an object without an index key next to a list: want an error")
	}
}

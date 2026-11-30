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

// go.hocon#250: a substitution path into a concatenated object reads the
// field, as the resolution model does (§1.3 joins, §3.4 restricted lookup).
func TestIssue250_PathIntoConcatenatedObject(t *testing.T) {
	for _, tc := range []struct{ name, src, path string }{
		{"joined", "x = {u = 2} {v = 3}\nr = ${x.u}\n", "r"},
		{"extended", "x = {u = 2}\nx = ${x} {v = 3}\nr = ${x.u}\n", "r"},
		{"joined, optional", "x = {u = 2} {v = 3}\nr = ${?x.u}\n", "r"},
		{"extended, optional", "x = {u = 2}\nx = ${x} {v = 3}\nr = ${?x.u}\n", "r"},
		{"joined, nested", "x = {a = {u = 2}} {a = {v = 3}}\nr = ${x.a.u}\n", "r"},
		{"extended, nested", "x = {a = {u = 2}}\nx = ${x} {a = {v = 3}}\nr = ${x.a.u}\n", "r"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := hocon.ParseString(tc.src)
			if err != nil {
				t.Fatalf("ParseString: %v", err)
			}
			if got, err := cfg.GetInt64E(tc.path); err != nil || got != 2 {
				t.Fatalf("%s = %d (%v), want 2", tc.path, got, err)
			}
		})
	}
}

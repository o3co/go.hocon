// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

import (
	"encoding/json"
	"errors"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// resolution-model §1.3 rule 0: an object next to a list is converted at that
// join, also when it holds a substitution, so the next object does not merge
// into it. Every value is Lightbend 1.4.10's.
func TestNumericObjectJoins(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"[0] {0 = ${v}} {0 = 2}", `[0,1,2]`},
		{"[0] {0 = ${v}} {1 = 2} {0 = 3}", `[0,1,2,3]`},
		{"[0] {0 = ${?no}} {0 = 2}", `[0,2]`},
		{"[0] {0 = {k = ${v}}} {0 = {j = 2}}", `[0,{"k":1},{"j":2}]`},
		{"{0 = ${v}} [0] {0 = 2}", `[1,0,2]`},
		{"{0 = ${v}} {0 = 2} [0]", `[2,0]`},
		{"${l} {0 = ${v}} {0 = 2}", `[7,2]`},
		// an index key assigned twice: its value is known only when it is resolved
		{"[0] {0 = 1, 0 = ${?no}} {0 = 2}", `[0,1,2]`},
		{"[0] {0 = 1, 0 = ${?no}} {0 = 2} {0 = 3}", `[0,1,2,3]`},
		{"[0] {0 = 1, 0 = ${?no}} {0 = ${?no}}", `[0,1]`},
		{"[0] {0 = 1, 0 = ${?no}} {0 = 2, 0 = ${?no}} {0 = 3} {0 = 4}", `[0,1,2,3,4]`},
		{"{0 = 1, 0 = ${?no}} [0] {0 = 2}", `[1,0,2]`},
		{"[0] {0 = 1, 0 = ${?no}} [5] {0 = 2}", `[0,1,5,2]`},
	} {
		cfg, err := hocon.ParseString("v = 1\nl = [7]\na = " + c.text + "\n")
		if err != nil {
			t.Errorf("%s: %v", c.text, err)
			continue
		}
		var got map[string]any
		if err := cfg.Unmarshal(&got); err != nil {
			t.Fatal(err)
		}
		if j, _ := json.Marshal(got["a"]); string(j) != c.want {
			t.Errorf("%s: got %s, want %s", c.text, j, c.want)
		}
	}
	for _, text := range []string{
		"[0] {k = ${v}} {0 = 2}",
		"{k = ${v}} [0]",
		"[0] {0 = 1, 0 = ${?no}} {k = 1}",
	} {
		_, err := hocon.ParseString("v = 1\na = " + text + "\n")
		var re *hocon.ResolveError
		if !errors.As(err, &re) {
			t.Errorf("%s: want a ResolveError, got %v", text, err)
		}
	}
}

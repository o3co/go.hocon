// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

import (
	"sync"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// Configs that share one unresolved tree can be resolved and merged at the
// same time: a Config is safe for concurrent reads, and Resolve and
// WithFallback only read their receiver. The race detector (CI runs the tests
// with -race) checks what the tree memoizes on itself.
func TestConcurrentResolveOfOneDeferredConfig(t *testing.T) {
	deferred := func(src string) *hocon.Config {
		t.Helper()
		cfg, err := hocon.ParseStringWithOptions(src, hocon.DefaultParseOptions().WithResolveSubstitutions(false))
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	cfg := deferred(`
x = { k = 1, l = [1] }
x = { m = { n = 2 } }
b = ${x} { c = ${?x.k} }
b.m.o = ${fromFallback}
b { l += 2, l += 3 }
o = ${b.m} { p = ${b.l} }
o = { q = 1 }
`)
	fallback := deferred("fromFallback = f\nx = { z = ${x.k} }\no.r = ${o.q}")
	const want = `{"b":{"c":1,"k":1,"l":[1,2,3],"m":{"n":2,"o":"f"},"z":1},"fromFallback":"f",` +
		`"o":{"n":2,"o":"f","p":[1,2,3],"q":1,"r":1},"x":{"k":1,"l":[1],"m":{"n":2},"z":1}}`

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := cfg.Resolve(hocon.DefaultResolveOptions().WithAllowUnresolved(true)); err != nil {
				t.Errorf("Resolve: %v", err)
			}
			resolved, err := cfg.WithFallback(fallback).Resolve(hocon.DefaultResolveOptions())
			if err != nil {
				t.Errorf("WithFallback.Resolve: %v", err)
				return
			}
			got, err := hocon.RenderJSON_ForTest(resolved)
			if err != nil {
				t.Errorf("render: %v", err)
				return
			}
			if got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		}()
	}
	wg.Wait()
}

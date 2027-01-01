// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// objectRing is a 16-key ring of objects, each reading the next key twice,
// written twice: 81 values, 2,490,250 weight units when nothing stops it.
func objectRing() string {
	var b strings.Builder
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&b, "a%d = { x = ${?a%d}, y = ${?a%d} }\n", i, (i+1)%16, (i+1)%16)
	}
	return b.String() + b.String()
}

// A document that brings values values with it, its root and its list included.
func padding(values int) string {
	return "pad = [1" + strings.Repeat(", 1", values-3) + "]\n"
}

// The error of a resolution limit (xx.hocon resolution-model §10.3).
func TestResolutionLimitError(t *testing.T) {
	_, err := hocon.ParseString(objectRing())
	var re *hocon.ResolveError
	if !errors.As(err, &re) || !errors.Is(err, hocon.ErrResolutionLimit) {
		t.Fatalf("err = %T %v, want a ResolveError caused by ErrResolutionLimit", err, err)
	}
	if !strings.Contains(re.Message, "resolution limit exceeded after a cycle break") || re.Path == "" || re.Line == 0 {
		t.Errorf("message %q at %q line %d", re.Message, re.Path, re.Line)
	}
	if errors.Is(err, hocon.ErrNotResolved) {
		t.Error("it is not ErrNotResolved")
	}
	// No optional substitution catches it, and it is the only cycle error so named.
	if _, err := hocon.ParseString("first = ${?a0}\n" + objectRing()); !errors.Is(err, hocon.ErrResolutionLimit) {
		t.Errorf("read through ${?a0}: %v", err)
	}
	if _, err := hocon.ParseString("a = ${b}\nb = ${a}"); err == nil || errors.Is(err, hocon.ErrResolutionLimit) {
		t.Errorf("a required cycle: %v", err)
	}
}

// The weight limit grows by 10,000 for each document value. 2,490,250 units
// need 250 values: ResolveWith counts the receiver and the source each with
// its root (§10.3), WithFallback the merged document with one.
func TestResolutionLimitCountsTheDocuments(t *testing.T) {
	deferred, err := hocon.ParseStringWithOptions(objectRing(), hocon.DefaultParseOptions().WithResolveSubstitutions(false))
	if err != nil {
		t.Fatal(err)
	}
	opts := hocon.DefaultResolveOptions()
	with := func(c *hocon.Config) error { _, err := deferred.ResolveWith(c, opts); return err }
	merged := func(c *hocon.Config) error { _, err := deferred.WithFallback(c).Resolve(opts); return err }
	for _, tc := range []struct {
		name    string
		resolve func(*hocon.Config) error
		values  int // of the other document
		loads   bool
	}{
		{"ResolveWith, 81 + 168", with, 168, false},
		{"ResolveWith, 81 + 169", with, 169, true},
		{"WithFallback, 81 + 169 - 1", merged, 169, false},
		{"WithFallback, 81 + 170 - 1", merged, 170, true},
	} {
		other, err := hocon.ParseString(padding(tc.values))
		if err != nil {
			t.Fatal(err)
		}
		if err := tc.resolve(other); tc.loads && err != nil || !tc.loads && !errors.Is(err, hocon.ErrResolutionLimit) {
			t.Errorf("%s: err = %v, want it to load: %v", tc.name, err, tc.loads)
		}
	}
	if err := with(nil); !errors.Is(err, hocon.ErrResolutionLimit) {
		t.Errorf("ResolveWith(nil): %v", err)
	}
}

// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// The error record carries the error category (xx.hocon resolution-model §0,
// internal/errcategory), or null when the error has none.
func TestEmitErrorCategory(t *testing.T) {
	_, cycle := hocon.ParseString("a = ${b}\nb = ${a}")
	for _, tc := range []struct {
		name string
		err  error
		want any
	}{
		{"cycle", cycle, "CycleError"},
		{"no category", errors.New("something else"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			stdout := os.Stdout
			os.Stdout = w
			emitError(tc.err)
			os.Stdout = stdout
			_ = w.Close()
			out, _ := io.ReadAll(r)
			var rec struct {
				Error map[string]any `json:"__error__"`
			}
			if err := json.Unmarshal(out, &rec); err != nil {
				t.Fatalf("%s: %v", out, err)
			}
			if got, ok := rec.Error["category"]; !ok || got != tc.want {
				t.Errorf("category = %v (present %v), want %v: %s", got, ok, tc.want, out)
			}
		})
	}
}

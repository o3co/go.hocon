// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// Package testfixtures lists the xx.hocon conformance fixtures for the tests.
//
// `make testdata` fetches them from xx.hocon, the only source: nothing under
// testdata/hocon/ or testdata/expected/ is committed. A fixture runner lists
// its group's directory with Stems instead of naming fixtures, so a fixture
// xx.hocon adds is run as soon as it is fetched, and a missing or empty
// directory is an error instead of a silent pass.
//
// The package holds no library code; only tests import it.
package testfixtures

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// Stems returns the sorted stems of the files named <stem><ext> directly in
// dir. It fails when dir is missing or holds no such file: a broken fetch
// must fail the runner, not leave it with nothing to run.
func Stems(dir, ext string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("fixture directory %s is missing (%w) — run `make testdata` to fetch it from xx.hocon", dir, err)
	}
	var stems []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ext) {
			stems = append(stems, strings.TrimSuffix(e.Name(), ext))
		}
	}
	if len(stems) == 0 {
		return nil, fmt.Errorf("fixture directory %s holds no *%s file — the fetch is broken; run `make testdata`", dir, ext)
	}
	slices.Sort(stems)
	return stems, nil
}

// NonEmptyDir fails when dir is missing or empty.
func NonEmptyDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("fixture directory %s is missing (%w) — run `make testdata` to fetch it from xx.hocon", dir, err)
	}
	if len(entries) == 0 {
		return fmt.Errorf("fixture directory %s is empty — the fetch is broken; run `make testdata`", dir)
	}
	return nil
}

// ID is a fixture's ID: its stem up to the first '-' ("na03a-concat-left-list"
// is na03a). A stem without '-' is its own ID.
func ID(stem string) string {
	if i := strings.IndexByte(stem, '-'); i > 0 {
		return stem[:i]
	}
	return stem
}

// IsIncludeTarget reports whether stem is the xx.hocon name of an include
// target, `<id>-inner` (or `-inner-inner`): a file another fixture includes,
// not a fixture of its own.
func IsIncludeTarget(stem string) bool {
	return strings.HasSuffix(stem, "-inner")
}

// Unknown returns, sorted, the keys that name neither a stem in stems nor the
// ID of one. A runner fails on them: an override or skip for a fixture that is
// not on disk would otherwise be dead and unnoticed.
func Unknown(stems []string, keys []string) []string {
	known := map[string]bool{}
	for _, s := range stems {
		known[s] = true
		known[ID(s)] = true
	}
	var unknown []string
	for _, k := range keys {
		if !known[k] {
			unknown = append(unknown, k)
		}
	}
	slices.Sort(unknown)
	return unknown
}

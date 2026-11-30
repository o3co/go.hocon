// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package testfixtures_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/o3co/go.hocon/internal/testfixtures"
)

func write(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStems(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"b02-x.conf", "a01-y.conf", "a01-y.error", "notes.md"} {
		write(t, dir, n)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub.conf"), 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := testfixtures.Stems(dir, ".conf")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a01-y", "b02-x"}; !slices.Equal(got, want) {
		t.Fatalf("Stems = %v, want %v (sorted, files only, extension stripped)", got, want)
	}
}

// A broken fetch fails the runner: a missing directory, or one with no
// fixture of the extension.
func TestStemsBrokenFetch(t *testing.T) {
	dir := t.TempDir()
	if _, err := testfixtures.Stems(filepath.Join(dir, "absent"), ".conf"); err == nil || !strings.Contains(err.Error(), "is missing") {
		t.Fatalf("missing dir: err = %v, want \"is missing\"", err)
	}
	write(t, dir, "x.json")
	if _, err := testfixtures.Stems(dir, ".conf"); err == nil || !strings.Contains(err.Error(), "holds no *.conf") {
		t.Fatalf("no .conf: err = %v, want \"holds no *.conf\"", err)
	}
}

func TestNonEmptyDir(t *testing.T) {
	dir := t.TempDir()
	if err := testfixtures.NonEmptyDir(filepath.Join(dir, "absent")); err == nil || !strings.Contains(err.Error(), "is missing") {
		t.Fatalf("missing dir: err = %v", err)
	}
	if err := testfixtures.NonEmptyDir(dir); err == nil || !strings.Contains(err.Error(), "is empty") {
		t.Fatalf("empty dir: err = %v", err)
	}
	write(t, dir, "x")
	if err := testfixtures.NonEmptyDir(dir); err != nil {
		t.Fatalf("non-empty dir: %v", err)
	}
}

func TestID(t *testing.T) {
	for stem, want := range map[string]string{
		"na03a-concat-left-list": "na03a",
		"st-err01-invalid":       "st",
		"bom":                    "bom",
		"-x":                     "-x",
	} {
		if got := testfixtures.ID(stem); got != want {
			t.Errorf("ID(%q) = %q, want %q", stem, got, want)
		}
	}
}

func TestIsIncludeTarget(t *testing.T) {
	for stem, want := range map[string]bool{
		"ev11-inner":                      true,
		"io07-nested-include-inner-inner": true,
		"ev11-include-context":            false,
		"inner-ev11":                      false,
	} {
		if got := testfixtures.IsIncludeTarget(stem); got != want {
			t.Errorf("IsIncludeTarget(%q) = %v, want %v", stem, got, want)
		}
	}
}

func TestUnknown(t *testing.T) {
	stems := []string{"na01-basic", "test13-reference"}
	got := testfixtures.Unknown(stems, []string{"zz09", "na01", "test13-reference", "na01-basic", "aa01"})
	if want := []string{"aa01", "zz09"}; !slices.Equal(got, want) {
		t.Fatalf("Unknown = %v, want %v (an ID or a whole stem is known)", got, want)
	}
}

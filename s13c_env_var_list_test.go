// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// S13c — env-var list expansion: ${X[]} / ${?X[]} HOCON syntax.
// Spec authority: HOCON.md L893–L917 (list values from environment variables).
// Extra-spec conventions: E6 (config-defined wins), E7 (whitespace before []).
// Fixtures: testdata/hocon/env-var-list/ (conf + env sidecars, every fixture
// fetched). Expected: testdata/expected/env-var-list/.
//
// NOTE: no t.Parallel() in this file — t.Setenv mutates the process environment,
// which is incompatible with parallel test execution.

package hocon_test

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// parseEnvSidecar reads a KEY=VALUE sidecar file and returns the key-value pairs.
// Rules:
//   - Lines are trimmed of leading/trailing whitespace.
//   - Empty lines and lines starting with '#' are skipped.
//   - Each line must contain '=' (else: error); the key is everything before the
//     first '=', the value is everything after (may be empty, may contain '=').
//   - Keys and values are used verbatim (no shell quoting / expansion).
func parseEnvSidecar(path string) (result map[string]string, err error) {
	f, err := os.Open(path)
	if err != nil {
		// A missing .env sidecar means "no env vars for this fixture" — treat as empty.
		if os.IsNotExist(err) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	result = make(map[string]string)
	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx < 0 {
			return nil, fmt.Errorf("malformed env sidecar %s line %d: missing '=': %q", path, lineNo, line)
		}
		key := line[:idx]
		val := line[idx+1:]
		result[key] = val
	}
	if scanErr := scanner.Err(); scanErr != nil {
		return nil, scanErr
	}
	return result, nil
}

// injectEnvSidecar loads and injects the .env sidecar for a fixture via t.Setenv.
// t.Setenv automatically restores each variable after the test completes.
func injectEnvSidecar(t *testing.T, name string) {
	t.Helper()
	sidecarPath := filepath.Join("testdata", "hocon", "env-var-list", name+".env")
	pairs, err := parseEnvSidecar(sidecarPath)
	if err != nil {
		t.Fatalf("parseEnvSidecar(%s): %v", sidecarPath, err)
	}
	for k, v := range pairs {
		t.Setenv(k, v)
	}
}

// TestS13c_Fixtures drives every env-var-list fixture, with its .env sidecar
// in the environment: a success fixture must resolve to its expected JSON,
// an error fixture (ev03-required-no-elements, ev12a) must fail.
//
// ev08-self-append (`x = ["x"]; x = ${?x} ${?LIST[]}`) has a prior value for
// x, so it does not exercise the S13a.13 "no prior value" look-back gap.
// ev12c-include-config-defined-wins is the E6 cross-source fixture
// (xx.hocon#22): ${S13C_EV12C_X[]} in an included file, S13C_EV12C_X defined
// in the parent config, and no .env sidecar — the config value wins before
// the env-var list expansion is consulted.
func TestS13c_Fixtures(t *testing.T) {
	runFixtureGroup(t, fixtureGroup{
		name:    "env-var-list",
		prepare: func(t *testing.T, c fixtureCase) { injectEnvSidecar(t, c.stem) },
	})
}

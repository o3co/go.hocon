// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// E13 path-expression whitespace preservation (xx.hocon#42) — pw01–pw07.
//
// Lightbend preserves literal whitespace adjacent to dots in path expressions:
//   a b. c = 1   →  {"a b":{" c":1}}     // leading space on " c" preserved
//   a b.\tc = 1  →  {"a b":{"\tc":1}}    // tab preserved (HOCON_WS includes tab)
// go.hocon previously stripped leading whitespace from post-dot segments.
// See xx.hocon docs/extra-spec-conventions.md E13.
//
// 6 success fixtures + 1 error fixture (pw06: trailing-dot still BadPath —
// loosening does NOT cascade into empty path segments).
//
// Fixtures: testdata/hocon/path-expr-whitespace/ (every fixture fetched)
// Expected: testdata/expected/path-expr-whitespace/{pw*-expected.json, pw06-*.error}

package hocon_test

import (
	"strings"
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// TestE13_PathExprWhitespace drives every path-expr-whitespace fixture:
// go.hocon must preserve literal whitespace adjacent to dots per E13
// (xx.hocon#42).
func TestE13_PathExprWhitespace(t *testing.T) {
	runFixtureGroup(t, fixtureGroup{name: "path-expr-whitespace"})
}

// TestE13_TrailingDot_TriggersBadPath_NotConsumeSeparator pins the fix for
// Copilot review G1 on PR #125: pre-fix, the trailing-dot continuation
// branch unconditionally `continue`d after `raw` ended with '.', allowing
// the loop to consume non-key tokens (=, :, {, newline, EOF) as key
// segments. The post-loop trailingDot guard never fired, so inputs like
// `foo. = 1` errored later with "expected ':', '=' or '{' after key"
// instead of the correct "path has a trailing period" BadPath.
//
// Post-fix: the trailing-dot branch checks p.current.Type before continue;
// if the next token is not key-eligible (TokenString/Int/Float/Bool/Null/
// Include), it breaks so the trailingDot guard fires with the right
// message.
func TestE13_TrailingDot_TriggersBadPath_NotConsumeSeparator(t *testing.T) {
	cases := []string{
		"foo. = 1",
		"a. = 1",
		`a. = "x"`,
		"a. {b=2}",
		"a.b. = 1",
		"a. \n",
	}
	for _, in := range cases {
		t.Run(in, func(t *testing.T) {
			_, err := hocon.ParseString(in)
			if err == nil {
				t.Fatalf("expected ParseError, got nil for input %q", in)
			}
			msg := err.Error()
			if !strings.Contains(msg, "trailing period") {
				t.Errorf("input %q: expected 'trailing period' BadPath error, got: %v", in, err)
			}
		})
	}
}

// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// S8.1 / S8.8 — parens `(` `)` are not in HOCON.md L274 forbidden set and
// must be accepted as ordinary unquoted-string content outside include
// resource syntax (`file(...)` / `required(...)` / `classpath(...)` /
// `url(...)`). ts.hocon and rs.hocon already match this reading; go.hocon
// previously emitted `TokenLParen`/`TokenRParen` as standalone tokens
// unconditionally and rejected `a = hello (world)` style values.
//
// Fixtures: testdata/hocon/unquoted-parens/ (every fixture fetched).
// Expected: testdata/expected/unquoted-parens/up0N-expected.json (Lightbend
// typesafe-config 1.4.3 ground truth).
//
// Background: xx.hocon#34 external report from @cgordon; impl tracking
// go.hocon#100. Cross-impl spec PR: xx.hocon#35.

package hocon_test

import (
	"testing"
)

// TestS8_UnquotedParens drives every unquoted-parens fixture: each must load,
// to the Lightbend-faithful expected JSON (parens in unquoted strings are
// accepted per HOCON.md L274 — `(` and `)` are not in the forbidden set).
func TestS8_UnquotedParens(t *testing.T) {
	runFixtureGroup(t, fixtureGroup{name: "unquoted-parens"})
}

// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// E13 key-position S8.6 conformance (xx.hocon#42) — kh01–kh08 fixtures.
//
// HOCON.md L270-276 (S8.6) forbids unquoted strings from BEGINNING with `-`
// (unless followed by a digit). That rule is value-position only: Lightbend's
// path parser accepts hyphen-start segments verbatim in field-key position.
// go.hocon previously over-enforced S8.6 on every dot-split key segment.
// See xx.hocon docs/extra-spec-conventions.md E13.
//
// Fixtures: testdata/hocon/key-hyphen-position/ (every fixture fetched)
// Expected: testdata/expected/key-hyphen-position/kh*-expected.json

package hocon_test

import (
	"testing"
)

// TestE13_KeyHyphenPosition drives every key-hyphen-position fixture:
// go.hocon must accept hyphen-start segments in key position per E13
// (xx.hocon#42). HOCON.md L270-276 S8.6 is value-position only.
func TestE13_KeyHyphenPosition(t *testing.T) {
	runFixtureGroup(t, fixtureGroup{name: "key-hyphen-position"})
}

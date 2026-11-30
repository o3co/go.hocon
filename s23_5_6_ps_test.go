// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// S23.5 / S23.6 — .properties full syntax: backslash continuations and unicode
// escapes, plus the separator and value-whitespace rules that come with them.
// Both items were globally out-of-scope until 2026-07-24.
//
// Fixtures: testdata/hocon/properties-syntax/*.properties (every fixture fetched from xx.hocon).
// Expected: testdata/expected/properties-syntax/<stem>-expected.json, generated
// from Lightbend, which reads the file with java.util.Properties.
//
// The fixtures are loaded through a temporary inline include so that the real
// resolver path is what gets checked, matching s23_4_pc_test.go.

package hocon_test

import (
	"testing"
)

// TestS23_5_6_PropertiesSyntax drives every properties-syntax fixture against
// the Lightbend oracle's expected JSON.
func TestS23_5_6_PropertiesSyntax(t *testing.T) {
	runFixtureGroup(t, fixtureGroup{name: "properties-syntax", ext: ".properties", load: loadPropertiesViaInclude})
}

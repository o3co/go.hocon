// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package resolver_test

import "testing"

// skipUntilRepin skips a test whose expectation the resolver window changes:
// the reference model (xx.hocon docs/resolution-model.md) resolves its input
// otherwise. Temporary: go-B's re-pins commit re-pins each such test to the
// model's result and removes this helper, and the gate's grep for it proves
// none survives.
func skipUntilRepin(t *testing.T, why string) {
	t.Helper()
	t.Skipf("re-pinned in go-B's re-pins commit (the resolution model gives %s)", why)
}

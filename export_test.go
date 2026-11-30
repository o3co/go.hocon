// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon

import "github.com/o3co/go.hocon/internal/resolver"

// TestRenderJSON exposes the private renderJSON method for use by external
// test files (deferred_resolution_test.go, deferred_resolution_fixture_test.go).
// Lives in *_test.go so it is not compiled into the public binary.
func RenderJSON_ForTest(c *Config) (string, error) {
	return c.renderJSON()
}

// Root_ForTest is c's value tree, for model_corpora_test.go, which writes it
// in the xx.hocon model corpora's encoding.
func Root_ForTest(c *Config) *resolver.ObjectVal {
	return c.root
}

// ScalarAt_ForTest is the scalar GetStringE reads at path, for
// model_corpora_test.go.
func ScalarAt_ForTest(c *Config, path string) (*resolver.ScalarVal, error) {
	return c.getScalarE(path)
}

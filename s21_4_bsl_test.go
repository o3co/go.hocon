// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// S21.4 — single-letter byte abbreviations (K/k/M/m/G/g/T/t/P/p/E/e) must map
// to powers of two, following the java -Xmx convention (HOCON.md L1385).
// Fixtures: testdata/hocon/byte-single-letter/ (every fixture fetched from xx.hocon).
// Expected: testdata/expected/byte-single-letter/bsl0N-expected.json (raw string,
// e.g. {"b": "1K"}). Per-fixture GetBytes() assertions use spec'd byte counts.
//
// Note: expected JSON sidecars contain the raw string (b = "1K"), not the
// integer. GetBytes() is the impl-side assertion for the byte count.

package hocon_test

import (
	"testing"

	hocon "github.com/o3co/go.hocon"
)

// bslWantBytes is GetBytes("b") of each byte-single-letter fixture, per
// HOCON.md L1385: an override on top of the expected-JSON sidecar.
var bslWantBytes = map[string]int64{
	"bsl01": 1024,
	"bsl02": 1024,
	"bsl03": 1 << 20,
	"bsl04": 1 << 30,
	"bsl05": 1 << 40,
	"bsl06": 1 << 50,
	"bsl07": 1 << 60,
	"bsl08": 1024 * 1024,
	"bsl09": 512,
}

// TestS21_4_BSL_GetBytes drives every byte-single-letter fixture: each must
// match its expected-JSON sidecar, and GetBytes("b") must return the binary
// byte count of bslWantBytes.
func TestS21_4_BSL_GetBytes(t *testing.T) {
	overrides := map[string]func(*testing.T, fixtureCase){}
	for id, want := range bslWantBytes {
		overrides[id] = func(t *testing.T, c fixtureCase) {
			cfg, err := hocon.ParseFile(c.path)
			if err != nil {
				t.Fatalf("ParseFile(%s): %v", c.path, err)
			}
			if got := cfg.GetBytes("b"); got != want {
				t.Errorf("GetBytes(\"b\") = %d, want %d", got, want)
			}
		}
	}
	runFixtureGroup(t, fixtureGroup{name: "byte-single-letter", overrides: overrides})
}

// TestS21_4_Overflow asserts that values exceeding int64 max produce an error
// via GetBytesOption (returns None) rather than a corrupted positive value.
//
// Boundary cases for the float64 precision fix (go-I1 / go-T1 convergent):
//   - "8E"  = 8×2^60 = 2^63 exactly  → overflow (boundary, must error)
//   - "8.0E"= 8.0×2^60 = 2^63 exactly → overflow (exact path, must error)
//   - "8.001E"                         → overflow (above boundary)
//   - "10.0E"                          → overflow
//   - "9E"  = 9×2^60 ≈ 1.04e19        → overflow
//
// Non-overflow cases for the same boundary:
//   - "7E"  = 7×2^60 = 8070450532247928832 → success
//   - "7.999E"                              → success (just below 2^63)
func TestS21_4_Overflow(t *testing.T) {
	t.Run("overflow_cases", func(t *testing.T) {
		overflowCases := []string{
			`v: "8E"`,
			`v: "8.0E"`,
			`v: "8.001E"`,
			`v: "10.0E"`,
			`v: "9E"`,
		}
		for _, src := range overflowCases {
			src := src
			t.Run(src, func(t *testing.T) {
				cfg, err := hocon.ParseString(src)
				if err != nil {
					// parse error is acceptable
					return
				}
				opt := cfg.GetBytesOption("v")
				if opt.IsSome() {
					got, _ := opt.Get()
					// Strictly: any integer value here is a bug — overflow must not
					// produce a positive or wrapped result.
					t.Errorf("GetBytesOption with overflow input %q: expected None, got %d", src, got)
				}
			})
		}
	})

	t.Run("non_overflow_cases", func(t *testing.T) {
		type tc struct {
			src  string
			want int64
		}
		// 7E = 7 * 2^60
		const exp2_60 = int64(1) << 60
		cases := []tc{
			{`v: "7E"`, 7 * exp2_60}, // = 8070450532247928832
			// below 2^63; exact (E20): 7.999 × 2^60 = 9222219115350168961.024 → truncate.
			// The float64 product gave 9222219115350168576.
			{`v: "7.999E"`, 9222219115350168961},
		}
		for _, c := range cases {
			c := c
			t.Run(c.src, func(t *testing.T) {
				cfg, err := hocon.ParseString(c.src)
				if err != nil {
					t.Fatalf("ParseString(%q): unexpected error %v", c.src, err)
				}
				opt := cfg.GetBytesOption("v")
				if !opt.IsSome() {
					t.Errorf("GetBytesOption(%q): expected Some, got None", c.src)
					return
				}
				got, _ := opt.Get()
				if got != c.want {
					t.Errorf("GetBytesOption(%q) = %d, want %d", c.src, got, c.want)
				}
			})
		}
	})
}

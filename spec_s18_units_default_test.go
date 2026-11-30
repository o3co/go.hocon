// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// Package hocon_test — S18.4 units-default conformance tests (Phase 6 #3d).
// Drives xx.hocon fixtures from testdata/hocon/units-default/ against
// GetDurationOption / GetBytesOption and asserts accessor-output values.
//
// No expected sidecars are used — per-impl tests carry assertion burden
// (xx.hocon accessor-time output capture deferred to S13c generator extension).
//
// Fixture families:
//   - ud01-ud18: duration fixtures — asserts GetDurationOption("t")
//   - ub01-ub13: bytes fixtures — asserts GetBytesOption("b")
//   - ud09-ud11, ub07-ub08: E20 exact-decimal unit arithmetic
//   - ud14-ud20, ub09-ub13: E20 exponent forms (xx.hocon#111)
//   - un01-un03: negative-case fixtures — asserts IsNone()
//   - ud12-ud13, ud19-ud20: E21 overflow / invalid number — asserts IsNone()
//   - up01-up05: period fixtures — asserts GetPeriodE("p")
package hocon_test

import (
	"os"
	"testing"
	"time"

	hocon "github.com/o3co/go.hocon"
	"github.com/o3co/go.hocon/internal/testfixtures"
)

// udDurationCase is a duration fixture (ud01–ud11, ud14–ud18):
// GetDurationOption(key) must be Some(want).
type udDurationCase struct {
	stem string
	key  string
	want time.Duration
}

var udDurationCases = []udDurationCase{
	// ud01: bare number string — default ms
	{"ud01-duration-bare", "t", 500 * time.Millisecond},
	// ud02: leading whitespace
	{"ud02-duration-leading-ws", "t", 500 * time.Millisecond},
	// ud03: trailing whitespace
	{"ud03-duration-trailing-ws", "t", 500 * time.Millisecond},
	// ud04: leading + trailing whitespace
	{"ud04-duration-both-ws", "t", 500 * time.Millisecond},
	// ud05: fractional — Lightbend double*nanos, 500.5ms = 500_500_000 ns
	{"ud05-duration-fractional", "t", time.Duration(500_500_000)},
	// ud06: negative bare number — -500ms
	{"ud06-duration-negative", "t", -500 * time.Millisecond},
	// ud07: explicit "ms" unit (regression guard — S18.2 still works)
	{"ud07-duration-with-unit", "t", 500 * time.Millisecond},
	// ud08: whitespace between number and unit (regression guard — S18.2)
	{"ud08-duration-ws-between", "t", 500 * time.Millisecond},
	// ud09–ud11 (E20): exact decimal × unit, then truncate at the ns.
	// Lightbend's double path gives 1000999999 ns / 8279999999999 ns /
	// 1000999 ns — a deliberate divergence.
	{"ud09-duration-fractional-exact", "t", 1001 * time.Millisecond},
	{"ud10-duration-fractional-exact-hours", "t", 8280000 * time.Millisecond},
	{"ud11-duration-fractional-exact-no-unit", "t", 1001000 * time.Nanosecond},
	// ud14–ud18 (E20 exponent forms, xx.hocon#111): the number part is a
	// full number, exponent included.
	{"ud14-duration-exponent-unit", "t", 100000 * time.Millisecond},
	{"ud15-duration-exponent-fraction", "t", 150000 * time.Millisecond},
	{"ud16-duration-exponent-no-unit", "t", 1000 * time.Millisecond},
	{"ud17-duration-exponent-number-value", "t", 1000 * time.Millisecond},
	{"ud18-duration-negative-exponent", "t", time.Millisecond},
}

// udBytesCase is a bytes fixture (ub01–ub13): GetBytesOption(key) must be
// Some(wantValue), or None when !wantSome.
type udBytesCase struct {
	stem      string
	key       string
	wantSome  bool
	wantValue int64
}

var udBytesCases = []udBytesCase{
	// ub01: bare number string — default bytes
	{"ub01-bytes-bare", "b", true, 1024},
	// ub02: leading + trailing whitespace
	{"ub02-bytes-leading-trailing-ws", "b", true, 1024},
	// ub03: fractional — Lightbend truncate toward zero
	{"ub03-bytes-fractional-truncated", "b", true, 1024},
	// ub04: negative — accessor rejects (returns None)
	{"ub04-bytes-negative-accessor-rejects", "b", false, 0},
	// ub05: "1024K" — single-letter alias. S21.4 fixed in cluster 3h.
	// 1024K = 1024 × 2^10 = 2^20 = 1048576 (Lightbend-verified, HOCON.md L1385).
	{"ub05-bytes-with-unit", "b", true, 1024 * 1024},
	// ub06: empty string — parse error → None
	{"ub06-bytes-empty-rejected", "b", false, 0},
	// ub07 (E20): 1.0009kB = 1000.9 bytes → truncate (not round) → 1000
	{"ub07-bytes-fractional-unit-truncated", "b", true, 1000},
	// ub08 (E20): 1.001kB exact = 1001 (float64 gives 1000.9999999999999 → 1000)
	{"ub08-bytes-fractional-unit-exact", "b", true, 1001},
	// ub09–ub13 (E20 exponent forms, xx.hocon#111).
	{"ub09-bytes-exponent-unit", "b", true, 1000000},
	{"ub10-bytes-exponent-no-unit", "b", true, 1000},
	{"ub11-bytes-exponent-binary", "b", true, 204800},
	{"ub12-bytes-negative-exponent-truncated", "b", true, 1},
	{"ub12-bytes-negative-exponent-truncated", "b2", true, 1000},
	{"ub13-bytes-exponent-overflow", "b", false, 0},
}

// udNegativeCases must return None from GetDurationOption("t"): un01–un03
// have no valid number; ud12–ud13 and ud19 are E21 overflows, ud20 a number
// part that is not a number (E20 exponent forms, xx.hocon#111).
var udNegativeCases = []string{
	"un01-empty-duration",
	"un02-ws-only-duration",
	"un03-unit-only-duration",
	// E21: a duration past int64 ns is an error — integer form (ud12,
	// Lightbend parity) and fractional form (ud13, Lightbend saturates).
	"ud12-duration-overflow-rejected",
	"ud13-duration-overflow-fractional-rejected",
	// E20 exponent forms (xx.hocon#111): past int64 ns (E21), and a
	// number part that is not a number.
	"ud19-duration-exponent-overflow",
	"ud20-duration-exponent-bad-mantissa",
}

// udPeriodCase is a period fixture (up01–up05). Period is integer-only, so
// the fractional up03 is an error (unlike duration/bytes), and weeks fold
// into days (up05: 7w = 49 days).
type udPeriodCase struct {
	stem    string
	want    hocon.Period
	wantErr bool
}

var udPeriodCases = []udPeriodCase{
	{"up01-period-bare", hocon.Period{Days: 7}, false},
	{"up02-period-leading-trailing-ws", hocon.Period{Days: 7}, false},
	{"up03-period-fractional-rejected", hocon.Period{}, true},
	{"up04-period-negative", hocon.Period{Days: -7}, false},
	{"up05-period-with-unit", hocon.Period{Days: 49}, false},
}

// parseUnitsDefault parses a units-default fixture from its text.
func parseUnitsDefault(t *testing.T, c fixtureCase) *hocon.Config {
	t.Helper()
	src, err := os.ReadFile(c.path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	cfg, err := hocon.ParseString(string(src))
	if err != nil {
		t.Fatalf("ParseString: %v", err)
	}
	return cfg
}

// udOverrides is every units-default assertion, keyed by fixture ID. xx.hocon
// ships no sidecar for the group, so a fixture without an entry fails.
func udOverrides(t *testing.T) map[string]func(*testing.T, fixtureCase) {
	t.Helper()
	checks := map[string][]func(*testing.T, *hocon.Config){}
	add := func(stem string, check func(*testing.T, *hocon.Config)) {
		id := testfixtures.ID(stem)
		checks[id] = append(checks[id], check)
	}
	for _, tc := range udDurationCases {
		add(tc.stem, func(t *testing.T, cfg *hocon.Config) {
			got, ok := cfg.GetDurationOption(tc.key).Get()
			if !ok || got != tc.want {
				t.Errorf("%s: GetDurationOption(%q) = ok=%v val=%v; want %v", tc.stem, tc.key, ok, got, tc.want)
			}
		})
	}
	for _, tc := range udBytesCases {
		add(tc.stem, func(t *testing.T, cfg *hocon.Config) {
			opt := cfg.GetBytesOption(tc.key)
			if !tc.wantSome {
				if got, ok := opt.Get(); ok {
					t.Errorf("%s: GetBytesOption(%q) = Some(%d); want None", tc.stem, tc.key, got)
				}
				return
			}
			if got, ok := opt.Get(); !ok || got != tc.wantValue {
				t.Errorf("%s: GetBytesOption(%q) = ok=%v val=%d; want %d", tc.stem, tc.key, ok, got, tc.wantValue)
			}
		})
	}
	for _, stem := range udNegativeCases {
		add(stem, func(t *testing.T, cfg *hocon.Config) {
			if cfg.GetDurationOption("t").IsSome() {
				t.Errorf("%s: GetDurationOption(\"t\") = Some; want None (parse error)", stem)
			}
		})
	}
	for _, tc := range udPeriodCases {
		add(tc.stem, func(t *testing.T, cfg *hocon.Config) {
			got, err := cfg.GetPeriodE("p")
			if tc.wantErr {
				if err == nil {
					t.Errorf("%s: GetPeriodE(\"p\") = %+v; want error", tc.stem, got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("%s: GetPeriodE(\"p\") = %+v, %v; want %+v", tc.stem, got, err, tc.want)
			}
		})
	}
	overrides := map[string]func(*testing.T, fixtureCase){}
	for id, cs := range checks {
		overrides[id] = func(t *testing.T, c fixtureCase) {
			cfg := parseUnitsDefault(t, c)
			for _, check := range cs {
				check(t, cfg)
			}
		}
	}
	return overrides
}

// TestUnitsDefault_Fixtures drives every units-default fixture through its
// udOverrides assertions.
func TestUnitsDefault_Fixtures(t *testing.T) {
	runFixtureGroup(t, fixtureGroup{name: "units-default", noExpected: true, overrides: udOverrides(t)})
}

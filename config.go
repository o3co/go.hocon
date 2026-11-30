// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/o3co/go.hocon/internal/resolver"
)

// integerRegex matches optional sign followed by one or more decimal digits.
// Compiled once at package scope per the Lightbend isWholeNumber pattern.
var integerRegex = regexp.MustCompile(`^[+-]?[0-9]+$`)

// jsonNumberRegex is the RFC 8259 number grammar, used when rendering JSON.
var jsonNumberRegex = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// isHoconWS reports whether r is a HOCON whitespace character.
// This is an inlined copy of internal/lexer.isHoconWhitespace (unexported).
// Keep in sync with internal/lexer/lexer.go:isHoconWhitespace.
// Note: Go's unicode.IsSpace includes U+0085 (NEL) which HOCON does not, and
// excludes U+001C-U+001F which HOCON does include. Do not substitute IsSpace.
func isHoconWS(r rune) bool {
	switch {
	case r == '\t', r == '\n', r == '\v', r == '\f', r == '\r':
		return true
	case r >= 0x1C && r <= 0x1F:
		return true
	case r == ' ', r == 0xA0, r == 0xFEFF:
		return true
	case r == 0x1680:
		return true
	case r >= 0x2000 && r <= 0x200A:
		return true
	case r == 0x2028, r == 0x2029, r == 0x202F, r == 0x205F:
		return true
	case r == 0x3000:
		return true
	}
	return false
}

// Config wraps a HOCON value tree.  When resolved is true, the tree contains
// no substitution/concat placeholders and all getters succeed (modulo
// type-mismatch panics per existing semantics).  When resolved is false, the
// tree contains placeholders for unresolved substitutions; panicking getters on
// paths touching a placeholder panic with a *ConfigError that wraps
// ErrNotResolved (Get*E return it; Get*Option return None).
// All *Config values are safe for concurrent read access.
type Config struct {
	root     *resolver.ObjectVal
	resolved bool
	// tree is the unresolved source tree, kept while the Config is not
	// resolved, so a later Resolve / WithFallback / ResolveWith starts over
	// from it (root is its values as they stand now, each unresolved one a
	// resolver.Kept).
	tree              *resolver.Tree
	parseBaseDir      string // base directory for relative include re-runs (unused in v1)
	originDescription string // E12 ParseOptions.OriginDescription
}

// newConfig wraps an ObjectVal as a fully resolved Config.
func newConfig(obj *resolver.ObjectVal) *Config {
	return &Config{root: obj, resolved: true}
}

// newTreeConfig wraps an unresolved tree: its values as they stand, and the
// tree itself while anything in it is not resolved.
func newTreeConfig(tree *resolver.Tree, baseDir, originDescription string) *Config {
	c := &Config{
		root:              tree.PendingView(),
		resolved:          tree.IsResolved(),
		parseBaseDir:      baseDir,
		originDescription: originDescription,
	}
	if !c.resolved {
		c.tree = tree
	}
	return c
}

// sourceTree is the tree a merge or a resolve starts from: the unresolved
// source while there is one, else the resolved values.
func (c *Config) sourceTree() *resolver.Tree {
	if c.tree != nil {
		return c.tree
	}
	return resolver.TreeFromObject(c.root)
}

// ── path resolution ──────────────────────────────────────────────

func (c *Config) lookup(path string) (resolver.Val, bool) {
	if path == "" {
		panicConfig(path, "empty path")
	}
	segments := splitPath(path)
	v, ok := lookupSegments(c.root, segments)
	if !c.resolved && ok && isUnresolvedPlaceholder(v) {
		panicNotResolved(path)
	}
	return v, ok
}

// lookupSoft is like lookup but returns (nil, false) for unresolved placeholders
// instead of panicking.  Used by GetXxxOption getters which must not panic
// on unresolved paths.
func (c *Config) lookupSoft(path string) (resolver.Val, bool) {
	if path == "" {
		panicConfig(path, "empty path")
	}
	segments := splitPath(path)
	v, ok := lookupSegments(c.root, segments)
	if !c.resolved && ok && isUnresolvedPlaceholder(v) {
		return nil, false
	}
	return v, ok
}

// isUnresolvedPlaceholder reports whether v is (or directly contains) an
// unresolved substitution / concat placeholder.  Used by lookup() to convert
// getter access into an ErrNotResolved-wrapped panic.
func isUnresolvedPlaceholder(v resolver.Val) bool {
	if v == nil {
		return false
	}
	switch vv := v.(type) {
	case *resolver.ObjectVal:
		return resolver.ContainsPlaceholders(vv)
	default:
		// Wrap as a single-key object to reuse the existing recursive walker.
		// Synthetic key "$" is invisible to the caller.
		wrap := resolver.NewObjectVal()
		wrap.Set("$", vv)
		return resolver.ContainsPlaceholders(wrap)
	}
}

// panicNotResolved panics with a *ConfigError whose error chain includes
// ErrNotResolved (for errors.Is matching).
func panicNotResolved(path string) {
	panic(&ConfigError{
		Path:    path,
		Message: "value is not resolved (call Resolve() first)",
		cause:   ErrNotResolved,
	})
}

func splitPath(path string) []string {
	var segments []string
	i := 0
	for i < len(path) {
		if path[i] == '"' {
			i++ // skip opening quote
			var seg []byte
			closed := false
			for i < len(path) {
				if path[i] == '\\' && i+1 < len(path) {
					seg = append(seg, path[i+1])
					i += 2
					continue
				}
				if path[i] == '"' {
					closed = true
					i++
					break
				}
				seg = append(seg, path[i])
				i++
			}
			segments = append(segments, string(seg))
			if !closed {
				break
			}
			if i < len(path) && path[i] == '.' {
				i++
			}
		} else {
			dot := strings.IndexByte(path[i:], '.')
			if dot == -1 {
				segments = append(segments, path[i:])
				break
			}
			segments = append(segments, path[i:i+dot])
			i = i + dot + 1
		}
	}
	return segments
}

func lookupSegments(obj *resolver.ObjectVal, segments []string) (resolver.Val, bool) {
	if obj == nil || len(segments) == 0 {
		return nil, false
	}
	v, ok := obj.Get(segments[0])
	if !ok {
		return nil, false
	}
	if len(segments) == 1 {
		return v, true
	}
	child, ok2 := v.(*resolver.ObjectVal)
	if !ok2 {
		return nil, false
	}
	return lookupSegments(child, segments[1:])
}

// ── Has / Keys ────────────────────────────────────────────────────

// IsResolved reports whether the Config's value tree contains any unresolved
// substitution placeholders.  Returns true if the tree is fully resolved.
// Whole-config granularity (no per-value isResolved).  Matches Lightbend
// Config.isResolved(). Per E12 decision 11.
func (c *Config) IsResolved() bool {
	if c.resolved {
		return true
	}
	// re-check (defensive) in case priorValues mutation outpaced the flag.
	return !resolver.ContainsPlaceholders(c.root)
}

// Has returns true if the path exists, including when the value is null.
// Unresolved-but-present keys return true (the key exists, value just isn't
// resolved yet).  Bypasses lookup() / lookupSoft() to avoid placeholder panic.
func (c *Config) Has(path string) bool {
	if path == "" {
		return false
	}
	segments := splitPath(path)
	_, ok := lookupSegments(c.root, segments)
	return ok
}

// Keys returns the direct child key names of the current object.
func (c *Config) Keys() []string {
	if c.root == nil {
		return nil
	}
	return c.root.Keys()
}

// ── scalar getters ────────────────────────────────────────────────

func (c *Config) getScalar(path string) *resolver.ScalarVal {
	v, ok := c.lookup(path)
	if !ok {
		panicConfig(path, "key not found")
	}
	sv, ok := v.(*resolver.ScalarVal)
	if !ok {
		panicConfig(path, fmt.Sprintf("expected scalar, got %T", v))
	}
	if sv.Type == resolver.ScalarNull {
		panicConfig(path, "value is null")
	}
	return sv
}

// GetString returns the scalar at path as its string form. It panics with
// *ConfigError on a missing, null, non-scalar or unresolved value; see
// GetStringE for the error-returning form.
func (c *Config) GetString(path string) string {
	sv := c.getScalar(path)
	return sv.Raw
}

// GetStringOption is like GetString but returns None instead of panicking.
func (c *Config) GetStringOption(path string) Option[string] {
	v, ok := c.lookupSoft(path)
	if !ok {
		return None[string]()
	}
	sv, ok := v.(*resolver.ScalarVal)
	if !ok || sv.Type == resolver.ScalarNull {
		return None[string]()
	}
	return Some(sv.Raw)
}

// GetInt64 returns the value at path as an int64. It panics with *ConfigError
// on a missing, null, non-scalar, unresolved or non-integer value; see
// GetInt64E.
func (c *Config) GetInt64(path string) int64 {
	sv := c.getScalar(path)
	parsed, err := strconv.ParseInt(sv.Raw, 10, 64)
	if err != nil {
		panicConfig(path, fmt.Sprintf("expected int64, got %q", sv.Raw))
	}
	return parsed
}

// GetInt64Option is like GetInt64 but returns None instead of panicking.
func (c *Config) GetInt64Option(path string) Option[int64] {
	v, ok := c.lookupSoft(path)
	if !ok {
		return None[int64]()
	}
	sv, ok2 := v.(*resolver.ScalarVal)
	if !ok2 || sv.Type == resolver.ScalarNull {
		return None[int64]()
	}
	if parsed, err := strconv.ParseInt(sv.Raw, 10, 64); err == nil {
		return Some(parsed)
	}
	return None[int64]()
}

// GetInt is GetInt64 narrowed to int.
func (c *Config) GetInt(path string) int { return int(c.GetInt64(path)) }

// GetIntOption is like GetInt but returns None instead of panicking.
func (c *Config) GetIntOption(path string) Option[int] {
	o := c.GetInt64Option(path)
	if o.IsNone() {
		return None[int]()
	}
	v, _ := o.Get()
	return Some(int(v))
}

// GetFloat64 returns the value at path as a float64. It panics with
// *ConfigError on a missing, null, non-scalar, unresolved or non-numeric
// value; see GetFloat64E.
func (c *Config) GetFloat64(path string) float64 {
	sv := c.getScalar(path)
	parsed, err := strconv.ParseFloat(sv.Raw, 64)
	if err != nil {
		panicConfig(path, fmt.Sprintf("expected float64, got %q", sv.Raw))
	}
	return parsed
}

// GetFloat64Option is like GetFloat64 but returns None instead of panicking.
func (c *Config) GetFloat64Option(path string) Option[float64] {
	v, ok := c.lookupSoft(path)
	if !ok {
		return None[float64]()
	}
	sv, ok2 := v.(*resolver.ScalarVal)
	if !ok2 || sv.Type == resolver.ScalarNull {
		return None[float64]()
	}
	if parsed, err := strconv.ParseFloat(sv.Raw, 64); err == nil {
		return Some(parsed)
	}
	return None[float64]()
}

// GetFloat32 is GetFloat64 narrowed to float32.
func (c *Config) GetFloat32(path string) float32 { return float32(c.GetFloat64(path)) }

// GetFloat32Option is like GetFloat32 but returns None instead of panicking.
func (c *Config) GetFloat32Option(path string) Option[float32] {
	o := c.GetFloat64Option(path)
	if o.IsNone() {
		return None[float32]()
	}
	v, _ := o.Get()
	return Some(float32(v))
}

// GetBool returns the value at path as a bool (true/false, yes/no, on/off).
// It panics with *ConfigError otherwise; see GetBoolE.
func (c *Config) GetBool(path string) bool {
	sv := c.getScalar(path)
	parsed, ok := parseBool(sv.Raw)
	if !ok {
		panicConfig(path, fmt.Sprintf("expected bool, got %q", sv.Raw))
	}
	return parsed
}

// GetBoolOption is like GetBool but returns None instead of panicking.
func (c *Config) GetBoolOption(path string) Option[bool] {
	v, ok := c.lookupSoft(path)
	if !ok {
		return None[bool]()
	}
	sv, ok2 := v.(*resolver.ScalarVal)
	if !ok2 || sv.Type == resolver.ScalarNull {
		return None[bool]()
	}
	if parsed, ok3 := parseBool(sv.Raw); ok3 {
		return Some(parsed)
	}
	return None[bool]()
}

// parseBool parses a boolean string per the HOCON spec.
// Accepted values (case-insensitive): true, yes, on → true; false, no, off → false.
// Falls back to strconv.ParseBool for 1/0/t/f/T/F compatibility.
func parseBool(s string) (bool, bool) {
	switch strings.ToLower(s) {
	case "true", "yes", "on":
		return true, true
	case "false", "no", "off":
		return false, true
	}
	if v, err := strconv.ParseBool(s); err == nil {
		return v, true
	}
	return false, false
}

// ── duration ──────────────────────────────────────────────────────

// errDurationOverflow marks a duration that parses but does not fit
// time.Duration (E21).
var errDurationOverflow = errors.New("duration overflows int64 nanoseconds")

// readDuration is the one reader for HOCON duration values. GetDuration,
// GetDurationE, GetDurationOption and Unmarshal into time.Duration all read
// through it, so the accepted forms and the error reasons cannot drift
// between the getters and Unmarshal. A value that does not parse reads
// "invalid duration: <s> (<reason>)"; one past time.Duration reads
// "duration overflows int64 nanoseconds: <s>" (E21).
func readDuration(s string) (time.Duration, error) {
	d, err := parseDuration(s)
	if errors.Is(err, errDurationOverflow) {
		return 0, fmt.Errorf("%w: %s", errDurationOverflow, s)
	}
	if err != nil {
		return 0, fmt.Errorf("invalid duration: %s (%w)", s, err)
	}
	return d, nil
}

// GetDuration returns the value at path as a HOCON duration ("30s"; a bare
// number is milliseconds). It panics with *ConfigError on a missing, null,
// non-scalar, unresolved or invalid value, or one past time.Duration (E21);
// see GetDurationE.
func (c *Config) GetDuration(path string) time.Duration {
	d, err := readDuration(c.GetString(path))
	if err != nil {
		panic(&ConfigError{Path: path, Message: err.Error(), cause: err})
	}
	return d
}

// GetDurationOption is like GetDuration but returns None instead of panicking.
func (c *Config) GetDurationOption(path string) Option[time.Duration] {
	opt := c.GetStringOption(path)
	if opt.IsNone() {
		return None[time.Duration]()
	}
	s, _ := opt.Get()
	d, err := readDuration(s)
	if err != nil {
		return None[time.Duration]()
	}
	return Some(d)
}

func parseDuration(s string) (time.Duration, error) {
	numStr, unit, err := splitUnitValue(s)
	if err != nil {
		return 0, err
	}

	// Resolve multiplier.
	var mult time.Duration
	switch unit {
	case "": // S18.4 / S18.1: no unit → default milliseconds (HOCON.md L1301)
		mult = time.Millisecond
	case "ns", "nanosecond", "nanoseconds", "nano", "nanos": // S19.1
		mult = time.Nanosecond
	case "us", "micro", "micros", "microsecond", "microseconds": // S19.2
		mult = time.Microsecond
	case "ms", "millisecond", "milliseconds":
		mult = time.Millisecond
	case "s", "second", "seconds":
		mult = time.Second
	case "m", "minute", "minutes":
		mult = time.Minute
	case "h", "hour", "hours":
		mult = time.Hour
	case "d", "day", "days":
		mult = 24 * time.Hour
	default:
		return 0, fmt.Errorf("unknown unit %q", unit)
	}

	// integer-form → int64 * mult (already exact); fractional → exact decimal
	// product truncated at the nanosecond (E20 — a deliberate divergence from
	// Lightbend, whose double product turns 1.001s into 1000999999 ns).
	// Either way a result past int64 ns is an error, never wrapped or
	// saturated (E21 — Lightbend saturates, a deliberate divergence).
	overflow := func() error { return errDurationOverflow }
	if integerRegex.MatchString(numStr) {
		n, err := strconv.ParseInt(numStr, 10, 64)
		if err != nil {
			if errors.Is(err, strconv.ErrRange) {
				return 0, overflow()
			}
			return 0, err
		}
		// Go's / truncates toward zero, so these are the exact bounds on n.
		if n > math.MaxInt64/int64(mult) || n < math.MinInt64/int64(mult) {
			return 0, overflow()
		}
		return time.Duration(n) * mult, nil
	}
	ns, ok := truncProduct(numStr, big.NewInt(int64(mult)))
	if !ok {
		return 0, overflow()
	}
	return time.Duration(ns), nil
}

// ── bytes ─────────────────────────────────────────────────────────

// ByteSize is a byte count read from a HOCON size-in-bytes value ("512MiB",
// "64k", or a bare number of bytes). Use it as a field type to have Unmarshal
// read the value with the same rules as GetBytes: non-negative, a fractional
// count truncated, unit names case-sensitive.
type ByteSize int64

// readBytes is the one reader for HOCON byte-size values. GetBytes,
// GetBytesE, GetBytesOption and Unmarshal into ByteSize all read through it,
// so the accepted forms cannot drift between the getters and Unmarshal.
func readBytes(s string) (int64, error) {
	n, err := parseBytes(s)
	if err != nil {
		return 0, fmt.Errorf("invalid byte size: %s", s)
	}
	// S18.4 accessor invariant: byte sizes must be non-negative (Lightbend getBytesBigInteger).
	if n < 0 {
		return 0, errors.New("byte size must not be negative")
	}
	return n, nil
}

// GetBytes returns the value at path as a HOCON byte size ("512MiB"; a bare
// number is bytes). It panics with *ConfigError on a missing, null,
// non-scalar, unresolved, invalid, overflowing or negative value; see
// GetBytesE.
func (c *Config) GetBytes(path string) int64 {
	n, err := readBytes(c.GetString(path))
	if err != nil {
		panicConfig(path, err.Error())
	}
	return n
}

// GetBytesOption is like GetBytes but returns None instead of panicking.
func (c *Config) GetBytesOption(path string) Option[int64] {
	opt := c.GetStringOption(path)
	if opt.IsNone() {
		return None[int64]()
	}
	s, _ := opt.Get()
	n, err := readBytes(s)
	// S18.4 accessor invariant: negative byte sizes return None (not panic).
	if err != nil {
		return None[int64]()
	}
	return Some(n)
}

func parseBytes(s string) (int64, error) {
	numStr, unit, err := splitUnitValue(s)
	if err != nil {
		return 0, err
	}

	// S21.1–S21.4 — the EXACT Lightbend unit set (typesafe-config 1.4.6 probe,
	// 2026-08-18). Multi-letter units are case-sensitive: the kilo-decimal
	// spelling is "kB" (KB/kb are errors), binary prefixes are capital-first
	// ("Ki", never "ki"), long forms are lowercase only. Only the bare byte
	// unit (B/b) and the single-letter -Xmx forms accept both cases.
	multipliers := map[string]int64{
		"":  1, // S18.4: no unit → bytes (HOCON.md L1341)
		"B": 1, "b": 1, "byte": 1, "bytes": 1,
		// S21.4: single-letter abbreviations → powers of two (HOCON.md L1385,
		// java -Xmx convention). Z/z/Y/y live in bigByteMultipliers.
		"K": 1 << 10, "k": 1 << 10,
		"M": 1 << 20, "m": 1 << 20,
		"G": 1 << 30, "g": 1 << 30,
		"T": 1 << 40, "t": 1 << 40,
		"P": 1 << 50, "p": 1 << 50,
		"E": 1 << 60, "e": 1 << 60,
		"kB": 1000, "kilobyte": 1000, "kilobytes": 1000,
		"Ki": 1024, "KiB": 1024, "kibibyte": 1024, "kibibytes": 1024,
		"MB": 1_000_000, "megabyte": 1_000_000, "megabytes": 1_000_000,
		"Mi": 1024 * 1024, "MiB": 1024 * 1024, "mebibyte": 1024 * 1024, "mebibytes": 1024 * 1024,
		"GB": 1_000_000_000, "gigabyte": 1_000_000_000, "gigabytes": 1_000_000_000,
		"Gi": 1 << 30, "GiB": 1 << 30, "gibibyte": 1 << 30, "gibibytes": 1 << 30,
		"TB": 1_000_000_000_000, "terabyte": 1_000_000_000_000, "terabytes": 1_000_000_000_000,
		"Ti": 1 << 40, "TiB": 1 << 40, "tebibyte": 1 << 40, "tebibytes": 1 << 40,
		"PB": 1_000_000_000_000_000, "petabyte": 1_000_000_000_000_000, "petabytes": 1_000_000_000_000_000,
		"Pi": 1 << 50, "PiB": 1 << 50, "pebibyte": 1 << 50, "pebibytes": 1 << 50,
		"EB": 1_000_000_000_000_000_000, "exabyte": 1_000_000_000_000_000_000, "exabytes": 1_000_000_000_000_000_000,
		"Ei": 1 << 60, "EiB": 1 << 60, "exbibyte": 1 << 60, "exbibytes": 1 << 60,
	}
	mult, ok := multipliers[unit]
	if !ok {
		bigMult, bigOK := bigByteMultipliers[unit]
		if !bigOK {
			return 0, fmt.Errorf("unknown byte unit %q", unit)
		}
		n, fits := truncProduct(numStr, bigMult)
		if !fits {
			return 0, fmt.Errorf("byte size %q overflows int64 representable range", s)
		}
		return n, nil
	}

	// integer-form → int64 * mult (exact, overflow-checked); fractional →
	// exact decimal product, then truncate toward zero (E20, Lightbend
	// BigDecimal.toBigInteger parity: 1.001kB is 1001, 1.0009kB is 1000).
	if integerRegex.MatchString(numStr) {
		n, err := strconv.ParseInt(numStr, 10, 64)
		if err != nil {
			return 0, err
		}
		// Overflow check: detect int64 multiplication overflow (e.g. 8E = 8×2^60 > MaxInt64).
		if mult != 0 && n != 0 {
			result := n * mult
			if result/mult != n {
				return 0, fmt.Errorf("byte size %q overflows int64 representable range", s)
			}
			return result, nil
		}
		return n * mult, nil
	}
	n, fits := truncProduct(numStr, big.NewInt(mult))
	if !fits {
		return 0, fmt.Errorf("byte size %q overflows int64 representable range", s)
	}
	return n, nil
}

// bigByteMultipliers holds the byte units whose multiplier exceeds int64
// (ZB=10^21, YB=10^24, Zi=2^70, Yi=2^80). Lightbend recognises them and
// range-errors on any result past the long ceiling, so an integer count ≥1
// never survives — every valid use is fractional, and goes through the exact
// path like every other unit (E20).
var bigByteMultipliers = func() map[string]*big.Int {
	zb := new(big.Int).Exp(big.NewInt(10), big.NewInt(21), nil)
	yb := new(big.Int).Exp(big.NewInt(10), big.NewInt(24), nil)
	zi := new(big.Int).Lsh(big.NewInt(1), 70)
	yi := new(big.Int).Lsh(big.NewInt(1), 80)
	return map[string]*big.Int{
		"ZB": zb, "zettabyte": zb, "zettabytes": zb,
		"Zi": zi, "ZiB": zi, "zebibyte": zi, "zebibytes": zi,
		"Z": zi, "z": zi,
		"YB": yb, "yottabyte": yb, "yottabytes": yb,
		"Yi": yi, "YiB": yi, "yobibyte": yi, "yobibytes": yi,
		"Y": yi, "y": yi,
	}
}()

// unitNumberRegex is the number part of a unit value: Java's double grammar
// (E20 exponent forms, xx.hocon#111) — `1e+5`, `1.e3`, `.5` are numbers.
var unitNumberRegex = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$`)

// splitUnitValue splits a duration or byte-size value into its number and
// unit, as Lightbend's getUnits does: the unit is the trailing run of
// letters, the number is everything before it with HOCON whitespace
// trimmed. The duration and byte-size readers both go through it, so the
// number grammar has one owner. Its errors are reasons, without the value.
func splitUnitValue(s string) (num, unit string, err error) {
	s = strings.TrimFunc(s, isHoconWS)
	i := len(s)
	for i > 0 && (s[i-1] >= 'a' && s[i-1] <= 'z' || s[i-1] >= 'A' && s[i-1] <= 'Z') {
		i--
	}
	num, unit = strings.TrimRightFunc(s[:i], isHoconWS), s[i:]
	if num == "" {
		return "", "", errors.New("no number")
	}
	if !unitNumberRegex.MatchString(num) {
		return "", "", errors.New("unexpected characters")
	}
	return num, unit, nil
}

// namesMagnitudeUnit reports whether a duration or byte-size value names its
// unit ("30s", "64 KiB", "1E"), as splitUnitValue splits it: a bare number
// ("30", "1e3") does not, and reads in the default unit. Only meaningful for
// a value the reader accepts.
func namesMagnitudeUnit(s string) bool {
	_, unit, err := splitUnitValue(s)
	return err == nil && unit != ""
}

// truncProduct returns num × mult truncated toward zero, computed exactly from
// the decimal numeral num (unitNumberRegex: sign, digits, fraction,
// exponent) — never through float64, whose binary rounding turns
// 1.001 × 1000 into 1000.9999999999999 (E20). fits is false when the result
// does not fit in int64.
//
// A huge exponent never builds 10^N: once the magnitude of num is known to
// be at least 10^20 the product cannot fit int64 (mult >= 1), and below
// 10^-25 it truncates to 0 even for the largest unit (Yi = 2^80 < 1.3e24).
// Only exponents between those bounds reach big.Rat.
func truncProduct(num string, mult *big.Int) (n int64, fits bool) {
	neg := false
	switch {
	case strings.HasPrefix(num, "-"):
		neg, num = true, num[1:]
	case strings.HasPrefix(num, "+"):
		num = num[1:]
	}
	mantissa, expPart := num, ""
	if i := strings.IndexAny(num, "eE"); i >= 0 {
		mantissa, expPart = num[:i], num[i+1:]
	}
	intPart, fracPart := mantissa, ""
	if i := strings.IndexByte(mantissa, '.'); i >= 0 {
		intPart, fracPart = mantissa[:i], mantissa[i+1:]
	}
	digits := strings.TrimLeft(intPart+fracPart, "0")
	if digits == "" {
		return 0, true // zero, whatever the exponent
	}
	var exp int64
	if expPart != "" {
		expNeg := strings.HasPrefix(expPart, "-")
		expDigits := strings.TrimLeft(strings.TrimLeft(expPart, "+-"), "0")
		if len(expDigits) > 18 {
			// Saturate: |exp| >= 10^18 dwarfs any mantissa length a string
			// can hold, and keeps the top computation inside int64.
			expDigits = "1000000000000000000"
		}
		if expDigits != "" {
			e, err := strconv.ParseInt(expDigits, 10, 64)
			if err != nil {
				return 0, false
			}
			exp = e
		}
		if expNeg {
			exp = -exp
		}
	}
	// |num| lies in [10^(top-1), 10^top).
	top := int64(len(digits)) + exp - int64(len(fracPart))
	switch {
	case top > 20:
		return 0, false
	case top < -25:
		return 0, true
	}
	d, ok := new(big.Int).SetString(digits, 10)
	if !ok {
		return 0, false
	}
	r := new(big.Rat).SetInt(d)
	if scale := exp - int64(len(fracPart)); scale >= 0 {
		r.Mul(r, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(scale), nil)))
	} else {
		r.Quo(r, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(-scale), nil)))
	}
	r.Mul(r, new(big.Rat).SetInt(mult))
	if neg {
		r.Neg(r)
	}
	q := new(big.Int).Quo(r.Num(), r.Denom()) // Quo truncates toward zero
	if !q.IsInt64() {
		return 0, false
	}
	return q.Int64(), true
}

// ── period ────────────────────────────────────────────────────────

// Period is a calendar period read from a HOCON period value (S20) — HOCON's
// counterpart of java.time.Period, matching rs.hocon's and py.hocon's Period.
// Weeks fold into Days (1w = 7 days). Any field may be negative.
//
// Apply it to a date with t.AddDate(p.Years, p.Months, p.Days).
type Period struct {
	Years, Months, Days int
}

// GetPeriod returns the value at path as a calendar Period. It accepts a
// period string ("7d", "2w", "3mo", "1y") or a bare integer, which is taken as
// days (HOCON.md L1321). Panics with *ConfigError on missing / non-scalar /
// null / unresolved / invalid format.
func (c *Config) GetPeriod(path string) Period {
	p, err := readPeriod(c.GetString(path))
	if err != nil {
		panicConfig(path, err.Error())
	}
	return p
}

// GetPeriodOption is like GetPeriod but returns None instead of panicking.
func (c *Config) GetPeriodOption(path string) Option[Period] {
	opt := c.GetStringOption(path)
	if opt.IsNone() {
		return None[Period]()
	}
	s, _ := opt.Get()
	p, err := readPeriod(s)
	if err != nil {
		return None[Period]()
	}
	return Some(p)
}

// readPeriod is the one reader for HOCON period values. GetPeriod,
// GetPeriodE, GetPeriodOption and Unmarshal into Period all read through it.
//
// Accepts `[ws] integer [ws] [unit] [ws]`, byte-identical to rs.hocon's
// parse_period and py.hocon's parse_period:
//   - integer only (Lightbend Integer.parseInt): "7.5" is an error (up03);
//   - values bounded to int32 like Lightbend and the siblings, so a period
//     that overflows there is an error here too, not silently widened;
//   - unit names case-sensitive, lowercase (the S19.8 rule, HOCON.md L1304);
//   - no unit → days (S20.1, HOCON.md L1321).
func readPeriod(s string) (Period, error) {
	digits, unit := splitPeriod(s)
	if digits == "" {
		return Period{}, invalidPeriod(s)
	}
	n, err := strconv.ParseInt(digits, 10, 32)
	if err != nil {
		return Period{}, invalidPeriod(s)
	}
	switch unit {
	case "", "d", "day", "days": // S20.1
		return Period{Days: int(n)}, nil
	case "w", "week", "weeks": // S20.2
		days := n * 7
		if days < math.MinInt32 || days > math.MaxInt32 {
			return Period{}, invalidPeriod(s)
		}
		return Period{Days: int(days)}, nil
	case "m", "mo", "month", "months": // S20.3
		return Period{Months: int(n)}, nil
	case "y", "year", "years": // S20.4
		return Period{Years: int(n)}, nil
	default:
		return Period{}, invalidPeriod(s)
	}
}

// splitPeriod splits a period value into its leading sign-and-digit run and
// its unit text, both with HOCON whitespace trimmed. readPeriod and
// namesPeriodUnit both go through it, so the split has one owner.
func splitPeriod(s string) (digits, unit string) {
	t := strings.TrimFunc(s, isHoconWS)
	i := 0
	for i < len(t) && (t[i] >= '0' && t[i] <= '9' || t[i] == '+' || t[i] == '-') {
		i++
	}
	return t[:i], strings.TrimFunc(t[i:], isHoconWS)
}

// namesPeriodUnit reports whether a period value names its unit ("7d",
// "2 w"): a bare integer, which is days, does not. Only meaningful for a
// value readPeriod accepts.
func namesPeriodUnit(s string) bool {
	_, unit := splitPeriod(s)
	return unit != ""
}

func invalidPeriod(s string) error {
	return fmt.Errorf("invalid period: %s", s)
}

// ── slices ────────────────────────────────────────────────────────

// lookupArray resolves path and returns an *ArrayVal, applying S15 numeric-object
// conversion when the value is an ObjectVal.  Returns (arr, true) on success,
// (nil, false) when the path is missing or the value cannot be converted.
// The caller must NOT call this when the path is expected to panic (use getArray).
func (c *Config) lookupArray(path string) (*resolver.ArrayVal, bool) {
	v, ok := c.lookupSoft(path)
	if !ok {
		return nil, false
	}
	// S15: try numeric-object → array conversion before the type check.
	if obj, isObj := v.(*resolver.ObjectVal); isObj {
		if converted, convOK := resolver.NumericObjectToArray(obj); convOK {
			return converted, true
		}
		// Non-eligible object (empty or no int keys) → not an array.
		return nil, false
	}
	arr, isArr := v.(*resolver.ArrayVal)
	if !isArr {
		return nil, false
	}
	return arr, true
}

func (c *Config) getArray(path string) *resolver.ArrayVal {
	v, ok := c.lookup(path)
	if !ok {
		panicConfig(path, "key not found")
	}
	// S15: if the value is a numerically-indexed object, attempt conversion to
	// an array before the type check.  Non-eligible objects (empty, no int keys)
	// fall through to the panic below — preserving existing error semantics.
	if obj, isObj := v.(*resolver.ObjectVal); isObj {
		if converted, convOK := resolver.NumericObjectToArray(obj); convOK {
			return converted
		}
	}
	arr, ok := v.(*resolver.ArrayVal)
	if !ok {
		panicConfig(path, fmt.Sprintf("expected array, got %T", v))
	}
	return arr
}

// GetStringSlice returns the array at path as a []string. It panics with
// *ConfigError on a missing or non-array value or a non-scalar element; see
// GetStringSliceE.
func (c *Config) GetStringSlice(path string) []string {
	arr := c.getArray(path)
	result := make([]string, len(arr.Elements))
	for i, elem := range arr.Elements {
		sv, ok := elem.(*resolver.ScalarVal)
		if !ok || sv.Type == resolver.ScalarNull {
			panicConfig(path, fmt.Sprintf("element %d is not a non-null scalar", i))
		}
		result[i] = sv.Raw
	}
	return result
}

// GetStringSliceOption is like GetStringSlice but returns None instead of
// panicking.
func (c *Config) GetStringSliceOption(path string) Option[[]string] {
	arr, ok := c.lookupArray(path)
	if !ok {
		return None[[]string]()
	}
	result := make([]string, len(arr.Elements))
	for i, elem := range arr.Elements {
		sv, ok := elem.(*resolver.ScalarVal)
		if !ok || sv.Type == resolver.ScalarNull {
			return None[[]string]()
		}
		result[i] = sv.Raw
	}
	return Some(result)
}

// GetInt64Slice returns the array at path as a []int64. It panics with
// *ConfigError on a missing or non-array value or a non-integer element; see
// GetInt64SliceE.
func (c *Config) GetInt64Slice(path string) []int64 {
	arr := c.getArray(path)
	result := make([]int64, len(arr.Elements))
	for i, elem := range arr.Elements {
		sv, ok := elem.(*resolver.ScalarVal)
		if !ok || sv.Type == resolver.ScalarNull {
			panicConfig(path, fmt.Sprintf("element %d is not an int", i))
		}
		parsed, err := strconv.ParseInt(sv.Raw, 10, 64)
		if err != nil {
			panicConfig(path, fmt.Sprintf("element %d: expected int64, got %q", i, sv.Raw))
		}
		result[i] = parsed
	}
	return result
}

// GetInt64SliceOption is like GetInt64Slice but returns None instead of
// panicking.
func (c *Config) GetInt64SliceOption(path string) Option[[]int64] {
	arr, ok := c.lookupArray(path)
	if !ok {
		return None[[]int64]()
	}
	result := make([]int64, len(arr.Elements))
	for i, elem := range arr.Elements {
		sv, ok := elem.(*resolver.ScalarVal)
		if !ok || sv.Type == resolver.ScalarNull {
			return None[[]int64]()
		}
		parsed, err := strconv.ParseInt(sv.Raw, 10, 64)
		if err != nil {
			return None[[]int64]()
		}
		result[i] = parsed
	}
	return Some(result)
}

// GetIntSlice is GetInt64Slice narrowed to []int.
func (c *Config) GetIntSlice(path string) []int {
	s := c.GetInt64Slice(path)
	r := make([]int, len(s))
	for i, v := range s {
		r[i] = int(v)
	}
	return r
}

// GetIntSliceOption is like GetIntSlice but returns None instead of panicking.
func (c *Config) GetIntSliceOption(path string) Option[[]int] {
	arr, ok := c.lookupArray(path)
	if !ok {
		return None[[]int]()
	}
	result := make([]int, len(arr.Elements))
	for i, elem := range arr.Elements {
		sv, ok := elem.(*resolver.ScalarVal)
		if !ok || sv.Type == resolver.ScalarNull {
			return None[[]int]()
		}
		parsed, err := strconv.ParseInt(sv.Raw, 10, 64)
		if err != nil {
			return None[[]int]()
		}
		result[i] = int(parsed)
	}
	return Some(result)
}

// ── object getters ────────────────────────────────────────────────

// GetConfig returns the object at path as a *Config scoped to it. It panics
// with *ConfigError on a missing or non-object value; see GetConfigE.
func (c *Config) GetConfig(path string) *Config {
	v, ok := c.lookup(path)
	if !ok {
		panicConfig(path, "key not found")
	}
	obj, ok := v.(*resolver.ObjectVal)
	if !ok {
		panicConfig(path, fmt.Sprintf("expected object, got %T", v))
	}
	return newConfig(obj)
}

// GetConfigOption is like GetConfig but returns None instead of panicking,
// including for a null value.
func (c *Config) GetConfigOption(path string) Option[*Config] {
	v, ok := c.lookupSoft(path)
	if !ok {
		return None[*Config]()
	}
	sv, isSc := v.(*resolver.ScalarVal)
	if isSc && sv.Type == resolver.ScalarNull {
		return None[*Config]()
	}
	obj, ok2 := v.(*resolver.ObjectVal)
	if !ok2 {
		return None[*Config]()
	}
	return Some(newConfig(obj))
}

// GetConfigSlice returns the array at path as a []*Config. It panics with
// *ConfigError on a missing or non-array value or a non-object element; see
// GetConfigSliceE.
func (c *Config) GetConfigSlice(path string) []*Config {
	arr := c.getArray(path)
	result := make([]*Config, len(arr.Elements))
	for i, elem := range arr.Elements {
		obj, ok := elem.(*resolver.ObjectVal)
		if !ok {
			panicConfig(path, fmt.Sprintf("element %d is not an object", i))
		}
		result[i] = newConfig(obj)
	}
	return result
}

// GetConfigSliceOption is like GetConfigSlice but returns None instead of
// panicking.
func (c *Config) GetConfigSliceOption(path string) Option[[]*Config] {
	arr, ok := c.lookupArray(path)
	if !ok {
		return None[[]*Config]()
	}
	result := make([]*Config, len(arr.Elements))
	for i, elem := range arr.Elements {
		obj, ok := elem.(*resolver.ObjectVal)
		if !ok {
			return None[[]*Config]()
		}
		result[i] = newConfig(obj)
	}
	return Some(result)
}

// ── merge ─────────────────────────────────────────────────────────

// Resolve performs substitution resolution over the value tree, producing a
// fully resolved Config.  Per E12 § "Resolution":
//   - On an already-resolved Config: returns an equivalent Config (idempotent
//     no-op equivalent to Lightbend's documented behaviour).
//   - On an unresolved Config: performs a single top-level resolve operation
//     over the entire tree (including merged fallback layers), with transitive
//     recursive substitution evaluation.
//
// opts.WithUseSystemEnvironment(false) makes resolution hermetic (no
// os.Environ lookup for substitutions not satisfied in-tree).
// opts.WithAllowUnresolved(true) leaves required-but-unsatisfied placeholders
// in place; getters on those paths report an error wrapping ErrNotResolved.
func (c *Config) Resolve(opts ResolveOptions) (*Config, error) {
	if !opts.initialized {
		opts = DefaultResolveOptions()
	}
	if c.IsResolved() {
		// Idempotent: return a fresh wrapper (or the receiver) — both
		// satisfy the spec.  Returning a copy avoids aliasing surprises.
		return &Config{
			root:              c.root,
			resolved:          true,
			parseBaseDir:      c.parseBaseDir,
			originDescription: c.originDescription,
		}, nil
	}
	tree := c.sourceTree()
	res, err := resolver.ResolveTree(tree, resolver.Options{
		BaseDir:              c.parseBaseDir,
		UseSystemEnvironment: opts.UseSystemEnvironment(),
		AllowUnresolved:      opts.AllowUnresolved(),
	})
	if err != nil {
		wrapped := wrapResolveError(err)
		if re, ok := wrapped.(*ResolveError); ok && re.FilePath == "" {
			re.OriginDescription = c.originDescription
		}
		return nil, wrapped
	}
	out := &Config{
		root:              res.Root,
		resolved:          !resolver.ContainsPlaceholders(res.Root),
		parseBaseDir:      c.parseBaseDir,
		originDescription: c.originDescription,
	}
	if !out.resolved {
		out.tree = tree
	}
	return out, nil
}

// filterByReceiverShape walks `resolved` and keeps only keys/paths that
// existed in `shape` (the receiver's pre-merge tree).  At any node where
// `shape` had a scalar/array (non-object), the resolved value at that path
// is kept verbatim (the substitution resolved against source's lookup
// context, but the path "belonged to" the receiver).  Where `shape` had
// an object, recurse: keep only keys present in shape's object.
func filterByReceiverShape(resolved, shape *resolver.ObjectVal) *resolver.ObjectVal {
	out := resolver.NewObjectVal()
	if shape == nil {
		return out
	}
	for _, k := range shape.Keys() {
		rv, has := resolved.Get(k)
		if !has {
			continue
		}
		shapeVal, _ := shape.Get(k)
		// If shape had an object, recurse into the resolved object (if it is one).
		if shapeObj, shapeIsObj := shapeVal.(*resolver.ObjectVal); shapeIsObj {
			if resolvedObj, resOk := rv.(*resolver.ObjectVal); resOk {
				out.Set(k, filterByReceiverShape(resolvedObj, shapeObj))
				continue
			}
			// Shape was object, resolved is non-object — composition barrier
			// replaced receiver's object with source's scalar.  Take resolved
			// verbatim (receiver's type lost at merge, source's value kept).
		}
		// Shape was non-object (scalar/array/placeholder) → keep the resolved
		// value at this path verbatim.
		out.Set(k, rv)
	}
	return out
}

// ResolveWith resolves substitutions in c by looking them up in source.
// Source's keys are NOT merged into the result — differs from
// c.WithFallback(source).Resolve(opts) which DOES include source keys.
//
// Per E12 decision 10 (intentional Lightbend divergence): the source
// argument MUST be resolved.  If source.IsResolved() is false, ResolveWith
// returns ErrNotResolved BEFORE attempting to resolve the receiver.
//
// On an already-resolved receiver, ResolveWith is a no-op (returns an
// equivalent Config) — matches the idempotency of Resolve.
func (c *Config) ResolveWith(source *Config, opts ResolveOptions) (*Config, error) {
	if !opts.initialized {
		opts = DefaultResolveOptions()
	}
	if source != nil && !source.IsResolved() {
		return nil, fmt.Errorf("ResolveWith source: %w", ErrNotResolved)
	}
	if c.IsResolved() {
		return &Config{
			root:              c.root,
			resolved:          true,
			parseBaseDir:      c.parseBaseDir,
			originDescription: c.originDescription,
		}, nil
	}
	// Capture receiver's shape (the pre-merge tree) for recursive filtering.
	receiver := c.sourceTree()
	shape := receiver.KeyShape()
	// Merge source as fallback (lookup-only effect) then resolve.
	merged := receiver
	if source != nil {
		merged = resolver.MergeTrees(receiver, resolver.TreeFromObject(source.root))
	}
	res, err := resolver.ResolveTree(merged, resolver.Options{
		BaseDir:              c.parseBaseDir,
		UseSystemEnvironment: opts.UseSystemEnvironment(),
		AllowUnresolved:      opts.AllowUnresolved(),
		DeferDepthCheck:      true, // checked below, on what the caller receives
	})
	if err != nil {
		wrapped := wrapResolveError(err)
		if re, ok := wrapped.(*ResolveError); ok && re.FilePath == "" {
			re.OriginDescription = c.originDescription
		}
		return nil, wrapped
	}
	// Filter recursively by receiver's pre-merge shape — keeps only paths that
	// existed in the receiver, at any nesting depth.
	filtered := filterByReceiverShape(res.Root, shape)
	if err := res.CheckDepth(filtered); err != nil {
		wrapped := wrapResolveError(err)
		if re, ok := wrapped.(*ResolveError); ok && re.FilePath == "" {
			re.OriginDescription = c.originDescription
		}
		return nil, wrapped
	}
	out := &Config{
		root:              filtered,
		resolved:          !resolver.ContainsPlaceholders(filtered),
		parseBaseDir:      c.parseBaseDir,
		originDescription: c.originDescription,
	}
	if !out.resolved {
		out.tree = receiver
	}
	return out, nil
}

// ── renderJSON ────────────────────────────────────────────────────

// renderJSON walks the resolved value tree and emits canonical JSON
// (sorted-key objects, no whitespace).  Errors on unresolved placeholders.
// Used by Layer-2 fixture tests to compare against Lightbend ground truth.
func (c *Config) renderJSON() (string, error) {
	var sb strings.Builder
	if err := writeValJSON(&sb, c.root); err != nil {
		return "", err
	}
	return sb.String(), nil
}

// RenderJSONForTest serializes the resolved config tree to canonical JSON
// (object keys sorted). Numeric values render from their stored lexeme with
// redundant leading zeros stripped (xx.hocon#50), so "023"->23 / "08.53"->8.53
// are valid, canonical JSON. Other lexeme forms (exponent "1e3", trailing-zero
// "1.50", "-0") are currently emitted verbatim and still differ from Lightbend's
// fully-canonical rendering — tracked by xx.hocon#53. It errors if the config
// still holds unresolved substitution placeholders.
//
// This is NOT part of the stable public API (the library's contract is
// parse() + typed getters) and may change without notice; the name encodes
// that it exists only for the cross-impl conformance / differential tooling,
// mirroring rs.hocon's _render_json_for_test and ts.hocon's _renderJSONForTest.
func (c *Config) RenderJSONForTest() (string, error) {
	return c.renderJSON()
}

// normalizeLeadingZeroNumber strips redundant leading zeros from the integer
// part of a numeric lexeme so it renders as a valid JSON number (xx.hocon#50):
// "023"->"23", "-08.53"->"-8.53", "007"->"7", while "0", "0.5", "1.0" are
// unchanged. The fractional/exponent portion is left verbatim — this only
// removes the leading-zero divergence that produced invalid JSON, and is scoped
// to the rendering path (the source lexeme is still preserved for S10.11
// string coercion via GetString/concat).
func normalizeLeadingZeroNumber(raw string) string {
	s := raw
	sign := ""
	if len(s) > 0 && (s[0] == '+' || s[0] == '-') {
		sign = s[:1]
		s = s[1:]
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	intPart, rest := s[:i], s[i:]
	j := 0
	for j < len(intPart)-1 && intPart[j] == '0' {
		j++
	}
	return sign + intPart[j:] + rest
}

// completeJSONFraction adds the zero digit JSON requires around a decimal
// point that HOCON allows bare: `.5` → `0.5`, `1.` → `1.0`, `1.e5` → `1.0e5`.
// Render-only, like normalizeLeadingZeroNumber.
func completeJSONFraction(s string) string {
	dot := strings.IndexByte(s, '.')
	if dot < 0 {
		return s
	}
	head, tail := s[:dot], s[dot+1:]
	if head == "" || head == "-" || head == "+" {
		head += "0"
	}
	if tail == "" || tail[0] == 'e' || tail[0] == 'E' {
		tail = "0" + tail
	}
	return head + "." + tail
}

// writeJSONString writes s as a JSON string literal (RFC 8259 §7): `"` and
// `\` are escaped, control characters U+0000–U+001F become `\b`, `\f`, `\n`,
// `\r`, `\t` or `\u00XX`, and every other rune is written as-is.
//
// A string that is not valid UTF-8 is an error, not U+FFFD as encoding/json
// writes: silently replacing it is the plausible-but-wrong output F3.5 rules
// out, and for keys it would merge two distinct keys into one JSON member.
// The parser rejects invalid UTF-8 in source (S1.1), but values from
// environment substitution and FromMap can still carry it.
//
// strconv.Quote is not a substitute: it writes Go syntax (`\x01`,
// `\U000e0001`), which is not JSON (go.hocon#215).
//
// On error, part of the string may already be in sb; renderJSON discards sb.
func writeJSONString(sb *strings.Builder, s string) error {
	const hex = "0123456789abcdef"
	sb.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			// The value itself stays out of the message: it may come from the
			// environment and hold a secret (see xx.hocon#119).
			return fmt.Errorf("renderJSON: string is not valid UTF-8 (first invalid byte at offset %d)", i)
		}
		i += size
		switch {
		case r == '"':
			sb.WriteString(`\"`)
		case r == '\\':
			sb.WriteString(`\\`)
		case r == '\b':
			sb.WriteString(`\b`)
		case r == '\f':
			sb.WriteString(`\f`)
		case r == '\n':
			sb.WriteString(`\n`)
		case r == '\r':
			sb.WriteString(`\r`)
		case r == '\t':
			sb.WriteString(`\t`)
		case r < 0x20:
			sb.WriteString(`\u00`)
			sb.WriteByte(hex[r>>4])
			sb.WriteByte(hex[r&0xf])
		default:
			sb.WriteRune(r)
		}
	}
	sb.WriteByte('"')
	return nil
}

func writeValJSON(sb *strings.Builder, v resolver.Val) error {
	switch vv := v.(type) {
	case nil:
		sb.WriteString("null")
	case *resolver.ObjectVal:
		sb.WriteByte('{')
		keys := vv.Keys()
		sort.Strings(keys)
		for i, k := range keys {
			if i > 0 {
				sb.WriteByte(',')
			}
			if err := writeJSONString(sb, k); err != nil {
				return err
			}
			sb.WriteByte(':')
			sub, _ := vv.Get(k)
			if err := writeValJSON(sb, sub); err != nil {
				return err
			}
		}
		sb.WriteByte('}')
	case *resolver.ArrayVal:
		sb.WriteByte('[')
		for i, e := range vv.Elements {
			if i > 0 {
				sb.WriteByte(',')
			}
			if err := writeValJSON(sb, e); err != nil {
				return err
			}
		}
		sb.WriteByte(']')
	case *resolver.ScalarVal:
		switch vv.Type {
		case resolver.ScalarNull:
			sb.WriteString("null")
			return nil
		case resolver.ScalarBoolean:
			sb.WriteString(vv.Raw)
			return nil
		case resolver.ScalarNumber:
			// Canonicalize leading zeros so the lexeme renders as a valid JSON
			// number matching Lightbend/rs.hocon (e.g. "023"->23, "-08.5"->-8.5);
			// xx.hocon#50. Render-only: GetString/concat still see the verbatim
			// lexeme (S10.11), so this does not affect string coercion.
			// Number lexemes that HOCON reads but JSON does not spell (`1.`,
			// `-1.`, `1.e5` — numbers under the Lightbend number-run rule)
			// get the missing zero digit; quoting is only a last resort, so
			// the output never contains a malformed JSON number.
			norm := completeJSONFraction(normalizeLeadingZeroNumber(vv.Raw))
			if jsonNumberRegex.MatchString(norm) {
				sb.WriteString(norm)
				return nil
			}
		}
		// A string, or a number lexeme that JSON cannot spell: quote it.
		return writeJSONString(sb, vv.Raw)
	default:
		return fmt.Errorf("renderJSON: unsupported value type %T (contains unresolved placeholder?)", v)
	}
	return nil
}

// WithFallback returns a new Config that deep-merges receiver over fallback.
// Neither receiver nor fallback is mutated. If fallback is nil, returns receiver.
//
// Per E12 § "Composition" (decision 5):
//   - Receiver's keys win.
//   - Accepts resolved AND unresolved operands. Result is unresolved iff
//     either operand is unresolved.
//   - Substitution placeholders survive merge unchanged. Substitution
//     lookup at Resolve() time uses the merged tree.
//   - Non-object collision captures fallback's value as a prior for cross-
//     layer self-reference lookback (S13a × WithFallback, dr04-dr06).
//
// Composition barrier (HOCON.md §Object Merge L1485, dr10):
//
//	obj.WithFallback(nonObj).WithFallback(otherObj) ignores otherObj because
//	nonObj is non-object and bars the merge.  Once a key holds a non-object
//	scalar, any object at the same key in a subsequent fallback simply does
//	not replace the scalar (receiver wins; the fallback object is captured
//	as prior but does not contribute keys to the result).
func (c *Config) WithFallback(fallback *Config) *Config {
	if fallback == nil || fallback.root == nil {
		return c
	}
	// Merges the source trees (§8.3): after a partial resolve, the result
	// starts over from the source, so a path that had resolved reads as
	// unresolved again until the next Resolve, which gives the same final
	// values.
	merged := resolver.MergeTrees(c.sourceTree(), fallback.sourceTree())
	return newTreeConfig(merged, c.parseBaseDir, c.originDescription)
}

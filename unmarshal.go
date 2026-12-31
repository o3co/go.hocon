// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/o3co/go.hocon/internal/resolver"
)

var (
	durationType = reflect.TypeOf(time.Duration(0))
	byteSizeType = reflect.TypeOf(ByteSize(0))
	periodType   = reflect.TypeOf(Period{})
)

// unitField describes a field type the requireunit tag option applies to: the
// noun its errors use, and the unit module's check whether a value names its
// unit.
type unitField struct {
	noun      string
	namesUnit func(string) bool
}

var unitFields = map[reflect.Type]unitField{
	durationType: {"duration", namesMagnitudeUnit},
	byteSizeType: {"byte size", namesMagnitudeUnit},
	periodType:   {"period", namesPeriodUnit},
}

// checkNamesUnit returns an error when val, which the field's reader has
// already accepted, does not name its unit: a number never does, and a
// string does as the reader splits it. The message leaves the value out,
// since a value can be a secret set under the wrong key. null, which leaves
// the field unchanged, is not checked.
func (u unitField) checkNamesUnit(val resolver.Val) error {
	sv, ok := val.(*resolver.ScalarVal)
	if !ok || sv.Type == resolver.ScalarNull {
		return nil
	}
	if sv.Type == resolver.ScalarNumber || !u.namesUnit(sv.Raw) {
		return fmt.Errorf("%s must name its unit", u.noun)
	}
	return nil
}

// Unmarshal maps the config into v using `hocon` struct tags.
// v must be a non-nil pointer to a struct or map[string]any.
func (c *Config) Unmarshal(v any) error {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return fmt.Errorf("hocon: Unmarshal requires a non-nil pointer")
	}
	return unmarshalVal(c.root, rv.Elem())
}

// UnmarshalPath maps the value at path into v using `hocon` struct tags.
// v must be a non-nil pointer. Unlike GetConfig(path).Unmarshal (which accepts
// only objects), path may reference any node — object, array, or scalar — so
// e.g. UnmarshalPath("servers", &[]Server{}) deserializes a list directly.
//
// Returns an error if the path is missing, if the value cannot be unmarshalled
// into v, or if the value (or any nested value) is an unresolved substitution
// (the error wraps ErrNotResolved, detectable via errors.Is; an object or a
// list for a scalar v is a mismatch first).
func (c *Config) UnmarshalPath(path string, v any) error {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return fmt.Errorf("hocon: UnmarshalPath requires a non-nil pointer")
	}
	if path == "" {
		return fmt.Errorf("hocon: UnmarshalPath requires a non-empty path")
	}
	segments := splitPath(path)
	node, depth, found := c.root.At(segments)
	switch found {
	case resolver.FoundMissing:
		return fmt.Errorf("hocon: path %q: key not found", path)
	case resolver.FoundNonObject:
		return fmt.Errorf("hocon: path %q: hocon: expected object at %q, got %T", path, strings.Join(segments[:depth], "."), node)
	case resolver.FoundNotResolved:
		return fmt.Errorf("hocon: path %q is not resolved: %w", path, ErrNotResolved)
	}
	mismatch := isContainer(node) && isScalarTarget(rv.Elem().Type())
	if !mismatch && !c.isResolvedValue(node) {
		return fmt.Errorf("hocon: path %q is not resolved: %w", path, ErrNotResolved)
	}
	// Name the requested path: nested failures already name their field /
	// key / index, but a scalar target (int, Duration, ByteSize) has none.
	if err := unmarshalVal(node, rv.Elem()); err != nil {
		return fmt.Errorf("hocon: path %q: %w", path, err)
	}
	return nil
}

// isContainer reports an object, a list, or a merge kept unresolved with an
// object on top: whatever is unresolved in it, it is not a scalar, so
// decoding it into one is a type mismatch, as for the scalar getters.
func isContainer(v resolver.Val) bool {
	switch t := v.(type) {
	case *resolver.ObjectVal, *resolver.ArrayVal:
		return true
	case *resolver.Kept:
		return t.TopObject() != nil
	}
	return false
}

// isScalarTarget reports a type unmarshalVal reads from a scalar.
func isScalarTarget(t reflect.Type) bool {
	t = derefType(t)
	if t == periodType {
		return true
	}
	switch t.Kind() {
	case reflect.Struct, reflect.Map, reflect.Slice, reflect.Interface, reflect.Pointer:
		return false // a pointer is left only by a type that points to itself
	}
	return true
}

func unmarshalVal(val resolver.Val, target reflect.Value) error {
	// dereference pointer
	if target.Kind() == reflect.Pointer {
		if val == nil {
			return nil
		}
		if sv, ok := val.(*resolver.ScalarVal); ok && sv.Type == resolver.ScalarNull {
			return nil
		}
		if target.IsNil() {
			target.Set(reflect.New(target.Type().Elem()))
		}
		return unmarshalVal(val, target.Elem())
	}

	switch target.Kind() {
	case reflect.Struct:
		return unmarshalStruct(val, target)
	case reflect.Map:
		return unmarshalMap(val, target)
	case reflect.Slice:
		return unmarshalSlice(val, target)
	case reflect.Interface:
		// Generic target (`any`): decode the node into the natural Go value
		// (map[string]any / []any / string / float64 / bool / nil). Only the
		// empty interface is supported; a non-empty interface (e.g. error,
		// fmt.Stringer) can't hold an arbitrary decoded value.
		if target.NumMethod() != 0 {
			return fmt.Errorf("hocon: cannot unmarshal into non-empty interface %s", target.Type())
		}
		a, err := valToAny(val)
		if err != nil {
			return err
		}
		if a == nil {
			// null / nil node → reset the interface to its typed zero (nil),
			// so an explicit null overwrites any pre-populated value.
			target.Set(reflect.Zero(target.Type()))
			return nil
		}
		// target is the empty interface here (non-empty rejected above), so any
		// concrete value from valToAny is assignable.
		target.Set(reflect.ValueOf(a))
		return nil
	default:
		return unmarshalScalar(val, target)
	}
}

func unmarshalStruct(val resolver.Val, target reflect.Value) error {
	t := target.Type()

	// Period is a struct but reads from a scalar, through the same reader as
	// GetPeriod.
	if t == periodType {
		sv, err := scalarNode(val, t)
		if err != nil {
			return err
		}
		if sv.Type == resolver.ScalarNull {
			return nil // null → field left unchanged, like other scalars
		}
		p, err := readPeriod(sv.Raw)
		if err != nil {
			return fmt.Errorf("hocon: %w", err)
		}
		target.Set(reflect.ValueOf(p))
		return nil
	}

	obj, ok := val.(*resolver.ObjectVal)
	if !ok {
		if err := errIfUnresolved(val); err != nil {
			return err
		}
		return fmt.Errorf("hocon: expected object for struct, got %T", val)
	}

	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		fval := target.Field(i)
		if !fval.CanSet() {
			continue
		}
		key, opts, skip := parseTag(field)
		if skip {
			continue
		}
		// requireunit is checked against the field type before the key is
		// looked up, so a misplaced option is reported even when the key is
		// absent rather than silently ignored.
		var unit unitField
		if opts.requireUnit {
			var isUnit bool
			if unit, isUnit = unitFields[derefType(field.Type)]; !isUnit {
				return fmt.Errorf("hocon: field %q: requireunit applies to a duration, byte size or period field", key)
			}
		}
		v, ok2 := obj.Get(key)
		if !ok2 {
			if opts.omitempty {
				continue // preserve pre-populated value
			}
			// slices and maps default to nil when absent (not an error)
			if fval.Kind() == reflect.Slice || fval.Kind() == reflect.Map {
				continue
			}
			return fmt.Errorf("hocon: missing required field %q", key)
		}
		// null + omitempty: preserve
		if sv, isSc := v.(*resolver.ScalarVal); isSc && sv.Type == resolver.ScalarNull && opts.omitempty {
			continue
		}
		if err := unmarshalVal(v, fval); err != nil {
			return fmt.Errorf("hocon: field %q: %w", key, err)
		}
		// The reader ran first: a value that does not read keeps its own
		// error, and only one that reads is checked for its unit.
		if opts.requireUnit {
			if err := unit.checkNamesUnit(v); err != nil {
				return fmt.Errorf("hocon: field %q: %w", key, err)
			}
		}
	}
	return nil
}

// derefType strips pointer levels from t, as unmarshalVal does from a target.
// A recursive pointer type (`type Loop *Loop`) stops at the first repeat and
// comes back as a pointer, which no unit check accepts.
func derefType(t reflect.Type) reflect.Type {
	seen := map[reflect.Type]bool{}
	for t.Kind() == reflect.Pointer && !seen[t] {
		seen[t] = true
		t = t.Elem()
	}
	return t
}

// tagOptions are the options of a hocon struct tag, after the key.
type tagOptions struct {
	omitempty   bool // absent key or null keeps the pre-populated value
	requireUnit bool // a unit value must name its unit
}

// parseTag reads a field's hocon tag: `hocon:"key,opt,opt"`. The options
// (omitempty, requireunit) may come in any order; an unknown option is
// ignored, as encoding/json does.
func parseTag(f reflect.StructField) (key string, opts tagOptions, skip bool) {
	tag := f.Tag.Get("hocon")
	if tag == "" {
		return strings.ToLower(f.Name), opts, false
	}
	if tag == "-" {
		return "", opts, true
	}
	key, rest, _ := strings.Cut(tag, ",")
	if key == "" {
		key = strings.ToLower(f.Name)
	}
	for rest != "" {
		var opt string
		opt, rest, _ = strings.Cut(rest, ",")
		switch opt {
		case "omitempty":
			opts.omitempty = true
		case "requireunit":
			opts.requireUnit = true
		}
	}
	return key, opts, false
}

func unmarshalMap(val resolver.Val, target reflect.Value) error {
	obj, ok := val.(*resolver.ObjectVal)
	if !ok {
		if err := errIfUnresolved(val); err != nil {
			return err
		}
		return fmt.Errorf("hocon: expected object for map, got %T", val)
	}
	if target.IsNil() {
		target.Set(reflect.MakeMap(target.Type()))
	}
	keyType := target.Type().Key()
	elemType := target.Type().Elem()
	// anyType is true for map[string]any (and any other map with an interface element type).
	// In that case we bypass reflection-based unmarshalling and use valToAny, which preserves
	// the native Go value (int64, float64, bool, string, slice, map) without needing a
	// concrete reflect.Value to set into.
	anyType := elemType.Kind() == reflect.Interface
	for _, k := range obj.Keys() {
		v, _ := obj.Get(k)
		kv, kerr := mapKey(k, keyType)
		if kerr != nil {
			return kerr
		}
		if anyType {
			// valToAny returns an untyped nil for an explicit null; reflect.ValueOf(nil)
			// is an invalid Value, and SetMapIndex with an invalid value deletes the
			// entry rather than storing key→nil. Use a typed zero of the interface
			// element so explicit nulls remain visible keys (go.hocon#131).
			av, err := valToAny(v)
			if err != nil {
				return fmt.Errorf("hocon: map key %q: %w", k, err)
			}
			rval := reflect.Zero(elemType)
			if av != nil {
				rval = reflect.ValueOf(av)
			}
			target.SetMapIndex(kv, rval)
		} else {
			ev := reflect.New(elemType).Elem()
			if err := unmarshalVal(v, ev); err != nil {
				return fmt.Errorf("hocon: map key %q: %w", k, err)
			}
			target.SetMapIndex(kv, ev)
		}
	}
	return nil
}

// mapKey converts an object key, which HOCON always spells as a string, to the
// map's key type. A key type that a string is assignable to (string itself, or
// an empty interface as in map[any]T) takes the key unchanged. A string kind
// (e.g. `type Key string`) converts. An integer kind parses the key as a
// base-10 integer of the type's size, strictly as encoding/json does: "1" is a
// map[int] key, "1.0" and "x" are errors. A bool kind accepts the spellings a
// bool value accepts (true/false, yes/no, on/off). Any other key type is an
// error naming the key.
func mapKey(k string, keyType reflect.Type) (reflect.Value, error) {
	kv := reflect.ValueOf(k)
	if kv.Type().AssignableTo(keyType) {
		return kv, nil
	}
	switch keyType.Kind() {
	case reflect.String:
		return kv.Convert(keyType), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(k, 10, keyType.Bits())
		if err != nil {
			return reflect.Value{}, fmt.Errorf("hocon: map key %q: cannot parse as %v", k, keyType)
		}
		return reflect.ValueOf(n).Convert(keyType), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		u, err := strconv.ParseUint(k, 10, keyType.Bits())
		if err != nil {
			return reflect.Value{}, fmt.Errorf("hocon: map key %q: cannot parse as %v", k, keyType)
		}
		return reflect.ValueOf(u).Convert(keyType), nil
	case reflect.Bool:
		b, ok := parseBool(k)
		if !ok {
			return reflect.Value{}, fmt.Errorf("hocon: map key %q: cannot parse as %v", k, keyType)
		}
		return reflect.ValueOf(b).Convert(keyType), nil
	}
	return reflect.Value{}, fmt.Errorf("hocon: map key %q: unsupported map key type %v", k, keyType)
}

// valToAny decodes a node into its natural Go value. An unresolved
// substitution is an error wrapping ErrNotResolved, never a silent nil.
func valToAny(v resolver.Val) (any, error) {
	switch vv := v.(type) {
	case *resolver.ScalarVal:
		switch vv.Type {
		case resolver.ScalarNull:
			return nil, nil
		case resolver.ScalarBoolean:
			return vv.Raw == "true", nil
		case resolver.ScalarNumber:
			// Try int first (no dot/exponent), then float
			if !strings.ContainsAny(vv.Raw, ".eE") {
				if n, err := strconv.ParseInt(vv.Raw, 10, 64); err == nil {
					return n, nil
				}
			}
			if f, err := strconv.ParseFloat(vv.Raw, 64); err == nil {
				return f, nil
			}
			return vv.Raw, nil
		default:
			return vv.Raw, nil
		}
	case *resolver.ArrayVal:
		r := make([]any, len(vv.Elements))
		for i, e := range vv.Elements {
			a, err := valToAny(e)
			if err != nil {
				return nil, fmt.Errorf("hocon: slice element %d: %w", i, err)
			}
			r[i] = a
		}
		return r, nil
	case *resolver.ObjectVal:
		m := make(map[string]any)
		for _, k := range vv.Keys() {
			cv, _ := vv.Get(k)
			a, err := valToAny(cv)
			if err != nil {
				return nil, fmt.Errorf("hocon: map key %q: %w", k, err)
			}
			m[k] = a
		}
		return m, nil
	default:
		if err := errIfUnresolved(v); err != nil {
			return nil, err
		}
		return nil, nil
	}
}

// errIfUnresolved returns ErrNotResolved when val itself is an unresolved
// value — a deferred parse, or a Resolve with AllowUnresolved, leaves these
// in the tree — and nil otherwise. It is called only where a value is not of
// the expected kind. The check is shallow: an object or array that merely
// contains an unresolved value is a real type mismatch here, and what it
// contains is reported when the decoder reaches it inside a matching target.
func errIfUnresolved(val resolver.Val) error {
	if _, kept := val.(*resolver.Kept); kept {
		return ErrNotResolved
	}
	return nil
}

func unmarshalSlice(val resolver.Val, target reflect.Value) error {
	arr, ok := val.(*resolver.ArrayVal)
	if !ok {
		// S15 parity: a numeric-keyed object converts to an array in slice
		// context (matching the typed slice getters and rs serde sequences).
		if obj, isObj := val.(*resolver.ObjectVal); isObj {
			if converted, convOK := resolver.NumericObjectToArray(obj); convOK {
				arr = converted
			} else {
				return fmt.Errorf("hocon: expected array for slice, got %T", val)
			}
		} else {
			if err := errIfUnresolved(val); err != nil {
				return err
			}
			return fmt.Errorf("hocon: expected array for slice, got %T", val)
		}
	}
	elemType := target.Type().Elem()
	slice := reflect.MakeSlice(target.Type(), len(arr.Elements), len(arr.Elements))
	for i, elem := range arr.Elements {
		ev := reflect.New(elemType).Elem()
		if err := unmarshalVal(elem, ev); err != nil {
			return fmt.Errorf("hocon: slice element %d: %w", i, err)
		}
		slice.Index(i).Set(ev)
	}
	target.Set(slice)
	return nil
}

// scalarNode is val as the scalar a target of type t reads.
func scalarNode(val resolver.Val, t reflect.Type) (*resolver.ScalarVal, error) {
	sv, ok := val.(*resolver.ScalarVal)
	if ok {
		return sv, nil
	}
	if !isContainer(val) {
		if err := errIfUnresolved(val); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("hocon: expected scalar for %v, got %T", t, val)
}

func unmarshalScalar(val resolver.Val, target reflect.Value) error {
	sv, err := scalarNode(val, target.Type())
	if err != nil {
		return err
	}
	if sv.Type == resolver.ScalarNull {
		return nil // null leaves the target as it is
	}

	// time.Duration (underlying kind is int64): same reader as GetDuration.
	if target.Type() == durationType {
		d, err := readDuration(sv.Raw)
		if err != nil {
			return fmt.Errorf("hocon: %w", err)
		}
		target.Set(reflect.ValueOf(d))
		return nil
	}

	// ByteSize (underlying kind is int64): same reader as GetBytes.
	if target.Type() == byteSizeType {
		n, err := readBytes(sv.Raw)
		if err != nil {
			return fmt.Errorf("hocon: %w", err)
		}
		target.SetInt(n)
		return nil
	}

	switch target.Kind() {
	case reflect.String:
		target.SetString(sv.Raw)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(sv.Raw, 10, 64)
		if err != nil {
			// Whole-number float/exponent fallback, matching rs.hocon. Wholeness
			// and the value are derived from the raw decimal text, never via
			// float64 (xx.hocon#56): above 2^52 a float64 cannot represent
			// fractional parts, so a non-whole literal like "9007199254740992.5"
			// would round to a whole float64 and a would-be-whole one like
			// "9007199254740993.0" would round to the wrong integer.
			var ok bool
			n, ok = wholeFloatToInt64(sv.Raw)
			if !ok {
				return fmt.Errorf("hocon: expected int, got %q", sv.Raw)
			}
		}
		if target.OverflowInt(n) {
			return fmt.Errorf("hocon: int %d overflows %s", n, target.Type())
		}
		target.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		// ParseUint takes no sign; a leading "+" is stripped so "+N" keeps the
		// whole uint64 range rather than stopping at the int64 fallback's.
		u, err := strconv.ParseUint(strings.TrimPrefix(sv.Raw, "+"), 10, 64)
		if err != nil {
			// Otherwise read it exactly as the int case does — ParseInt, then
			// the whole-number float/exponent fallback — and refuse a negative
			// result. This is what reads "-0" (as 0), matching rs.hocon's
			// parse_int_from_scalar.
			n, ierr := strconv.ParseInt(sv.Raw, 10, 64)
			if ierr != nil {
				var ok bool
				n, ok = wholeFloatToInt64(sv.Raw)
				if !ok {
					return fmt.Errorf("hocon: expected uint, got %q", sv.Raw)
				}
			}
			if n < 0 {
				return fmt.Errorf("hocon: int %d overflows %s", n, target.Type())
			}
			u = uint64(n)
		}
		if target.OverflowUint(u) {
			return fmt.Errorf("hocon: uint %d overflows %s", u, target.Type())
		}
		target.SetUint(u)
	case reflect.Float32, reflect.Float64:
		parsed, err := strconv.ParseFloat(sv.Raw, 64)
		if err != nil {
			return fmt.Errorf("hocon: expected float, got %q", sv.Raw)
		}
		target.SetFloat(parsed)
	case reflect.Bool:
		parsed, ok := parseBool(sv.Raw)
		if !ok {
			return fmt.Errorf("hocon: expected bool, got %q", sv.Raw)
		}
		target.SetBool(parsed)
	default:
		return fmt.Errorf("hocon: unsupported target type %v", target.Type())
	}
	return nil
}

// wholeFloatToInt64 coerces a whole-number float/exponent raw string to an exact
// int64, deriving both wholeness and the value from the decimal text rather than
// an intermediate float64 (xx.hocon#56, byte-identical to rs.hocon's
// whole_float_to_i64). Above 2^52 a float64 cannot represent fractional parts, so
// a float64-based check both false-accepts non-whole values (e.g.
// "9007199254740992.5") and off-by-one's would-be-whole ones (e.g.
// "9007199254740993.0"). Returns ok=false for non-float-like, non-whole, or
// out-of-int64-range input. Plain integers are handled by the caller's
// strconv.ParseInt fast path.
func wholeFloatToInt64(raw string) (int64, bool) {
	// Plain integers are handled by the caller's strconv.ParseInt.
	if !strings.ContainsAny(raw, ".eE") {
		return 0, false
	}
	s := strings.TrimSpace(raw)
	neg := false
	switch {
	case strings.HasPrefix(s, "-"):
		neg = true
		s = s[1:]
	case strings.HasPrefix(s, "+"):
		s = s[1:]
	}
	// Mantissa and base-10 exponent (default 0). The exponent is parsed into the
	// int32 range (matching rs.hocon's `e.parse::<i32>()`) and all of `r`/`zeros`
	// is computed in int64, so the arithmetic cannot overflow on any platform
	// (including 32-bit `int`) — a value like "1e-2147483648" would otherwise
	// wrap and panic strings.Repeat with a negative count.
	mantissa := s
	var exp int64
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		mantissa = s[:i]
		e, err := strconv.ParseInt(s[i+1:], 10, 32)
		if err != nil {
			return 0, false
		}
		exp = e
	}
	// Integer and fractional digit runs.
	intPart, fracPart := mantissa, ""
	if i := strings.IndexByte(mantissa, '.'); i >= 0 {
		intPart, fracPart = mantissa[:i], mantissa[i+1:]
	}
	if intPart == "" && fracPart == "" {
		return 0, false
	}
	if !allDigits(intPart) || !allDigits(fracPart) {
		return 0, false
	}
	// Significant digits; leading zeros never affect the value. An all-zero
	// mantissa is exactly 0 for any exponent — handle before the append-zeros
	// guard, which is keyed off the exponent.
	digits := strings.TrimLeft(intPart+fracPart, "0")
	if digits == "" {
		return 0, true
	}
	r := int64(len(fracPart)) - exp // digits to the right of the decimal point
	var magStr string
	if r <= 0 {
		zeros := -r
		// int64 has at most 19 digits; bound BEFORE building the string so a huge
		// exponent like "1e2147483647" can't allocate gigabytes. (zeros fits int
		// once we know it is <= 19.)
		if zeros > 19 || int64(len(digits))+zeros > 19 {
			return 0, false
		}
		magStr = digits + strings.Repeat("0", int(zeros))
	} else {
		// digits is non-empty with a non-zero leading byte, so if every digit is
		// fractional the value is < 1 and not whole.
		if r >= int64(len(digits)) {
			return 0, false
		}
		rr := int(r) // safe: r < len(digits), which fits int
		head, tail := digits[:len(digits)-rr], digits[len(digits)-rr:]
		if !allZero(tail) {
			return 0, false
		}
		magStr = head
	}
	// Parse the unsigned magnitude, then apply the sign with an explicit range
	// check so that math.MinInt64 (magnitude 2^63, which does not fit int64) is
	// preserved for float-like spellings like "-9223372036854775808.0".
	mag, err := strconv.ParseUint(magStr, 10, 64)
	if err != nil {
		return 0, false
	}
	if neg {
		switch {
		case mag < uint64(math.MaxInt64)+1:
			return -int64(mag), true
		case mag == uint64(math.MaxInt64)+1:
			return math.MinInt64, true
		default:
			return 0, false
		}
	}
	if mag > uint64(math.MaxInt64) {
		return 0, false
	}
	return int64(mag), true
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func allZero(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return false
		}
	}
	return true
}

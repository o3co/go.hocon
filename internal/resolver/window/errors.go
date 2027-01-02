// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

// ErrorKind is the kind of a resolve error, in the model's terms
// (resolution-model §0: the categories of the deferred-resolution fixtures).
// internal/resolver maps each onto go.hocon's public errors.
type ErrorKind int

const (
	// KindParse is a parse error the structure builder finds (§2.3).
	KindParse ErrorKind = iota
	// KindUndefined is an undefined required substitution (§7.2 step 4).
	KindUndefined
	// KindCycle is a re-entry no member of the cycle caught (§6.3).
	KindCycle
	// KindType is a join of values of the wrong kinds (§1.3, WrongType).
	KindType
	// KindNotResolved is a lookup that met a value kept unresolved (§8.2,
	// J7), or a pending merge next to a list (§8.2).
	KindNotResolved
	// KindDepth is the depth guard (guard.go): nesting the resolver will not
	// follow. Not a §10.3 limit.
	KindDepth
	// KindLimit is a limit after a cycle break (§10.3) or on the size of a
	// value (§10.4) (limits.go).
	KindLimit
)

// Error is an error the resolver or the structure builder raises.
type Error struct {
	Kind      ErrorKind
	Message   string
	Path      string // the substitution or field path, as HOCON path text
	Line, Col int
}

func (e *Error) Error() string { return e.Message }

// pathText is a path as HOCON path text, for error messages: a segment that
// is empty or not a bare key is quoted.
func pathText(p []string) string {
	out := make([]byte, 0, 16)
	for i, t := range p {
		if i > 0 {
			out = append(out, '.')
		}
		bare := t != ""
		for _, c := range t {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '_' {
				bare = false
				break
			}
		}
		if bare {
			out = append(out, t...)
			continue
		}
		out = append(out, '"')
		for _, c := range t {
			if c == '"' || c == '\\' {
				out = append(out, '\\')
			}
			out = append(out, string(c)...)
		}
		out = append(out, '"')
	}
	return string(out)
}

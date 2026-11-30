// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package resolver

import (
	"fmt"
	"strconv"
	"strings"
)

// KeptField is one key of a KeptObject, in order.
type KeptField struct {
	Key   string
	Value any
}

// KeptObject is an object of a kept form, its keys in order.
type KeptObject []KeptField

// KeptForm is v, a value resolved with AllowUnresolved, as the xx.hocon model
// corpora encode a kept value (testdata/model-corpora/*/README.md "keptForm"):
// an object is a KeptObject, a list a []any, a scalar its string, int64,
// float64, bool or nil; a substitution kept unresolved is {"$subst":
// "${a.b}"} ("${?a.b}" when optional), a kept concatenation {"$concat":
// [pieces]}; a key that starts with "$" is written with one more "$". This
// resolver keeps one entry per key, so it never writes the corpora's "$stack"
// or "$merge". Anything else is {"$other": its type}. The model-corpora runner
// compares it; the resolver itself never calls it.
func KeptForm(v Val) any {
	switch t := v.(type) {
	case *ObjectVal:
		out := make(KeptObject, 0, len(t.keys))
		for _, k := range t.keys {
			key := k
			if strings.HasPrefix(k, "$") {
				key = "$" + k
			}
			out = append(out, KeptField{key, KeptForm(t.values[k])})
		}
		return out
	case *ArrayVal:
		out := make([]any, len(t.Elements))
		for i, e := range t.Elements {
			out[i] = KeptForm(e)
		}
		return out
	case *ScalarVal:
		return ScalarJSON(t)
	case *substPlaceholder:
		if t.knownAbsent {
			break
		}
		segs := make([]string, len(t.segments))
		for i, s := range t.segments {
			segs[i] = s.Text
		}
		opt := ""
		if t.node.Optional {
			opt = "?"
		}
		return KeptObject{{"$subst", "${" + opt + strings.Join(segs, ".") + "}"}}
	case *concatPlaceholder:
		pieces := make([]any, len(t.vals))
		for i, p := range t.vals {
			pieces[i] = KeptForm(p)
		}
		return KeptObject{{"$concat", pieces}}
	}
	return KeptObject{{"$other", fmt.Sprintf("%T", v)}}
}

// ScalarJSON is a scalar as JSON writes it: a number as an int64 or a float64
// (its text when it is neither), a boolean, nil, or the string.
func ScalarJSON(s *ScalarVal) any {
	switch s.Type {
	case ScalarNumber:
		if i, err := strconv.ParseInt(s.Raw, 10, 64); err == nil {
			return i
		}
		if f, err := strconv.ParseFloat(s.Raw, 64); err == nil {
			return f
		}
		return s.Raw
	case ScalarBoolean:
		return s.Raw == "true"
	case ScalarNull:
		return nil
	}
	return s.Raw
}

// KeptWeight is the written-out weight of v's kept form, by the rule of the
// xx.hocon model corpora (README "keptWeight", resolution-model §10.3): a
// scalar 1 + ⌊UTF-8 bytes of its text / 16⌋, a list 1 + its items, an object
// 1 + its fields, a kept concatenation 1 + its pieces, a kept substitution 1.
// This resolver has no §10.3 weigher of its own; the model-corpora runner
// weighs its kept form with this.
func KeptWeight(v Val) int {
	switch t := v.(type) {
	case *ObjectVal:
		n := 1
		for _, k := range t.keys {
			n += KeptWeight(t.values[k])
		}
		return n
	case *ArrayVal:
		n := 1
		for _, e := range t.Elements {
			n += KeptWeight(e)
		}
		return n
	case *ScalarVal:
		return 1 + len(t.Raw)/16
	case *concatPlaceholder:
		n := 1
		for _, p := range t.vals {
			n += KeptWeight(p)
		}
		return n
	}
	return 1
}

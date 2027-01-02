// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

import (
	"fmt"
	"strings"
)

// environment is the environment as one resolve reads it.
type environment struct {
	lookup func(string) (string, bool) // nil: it is not consulted
	// lists holds the list of each NAME read as ${NAME[]}, or nil: made once,
	// as many places may hold it.
	lists map[string]*Lst
}

func newEnvironment(lookup func(string) (string, bool)) *environment {
	return &environment{lookup: lookup, lists: map[string]*Lst{}}
}

// value is the environment lookup of §7.2 step 3 (E17): what the environment
// holds for s, the full dotted path first, then the path as written in an
// included file. nil when it holds nothing.
func (e *environment) value(s *Subst) Val {
	if e.lookup == nil {
		return nil
	}
	names := []string{strings.Join(s.Path, ".")}
	if s.PrefixLen > 0 {
		names = append(names, strings.Join(s.Path[s.PrefixLen:], "."))
	}
	for _, name := range names {
		if s.ListSuffix {
			if l := e.list(name); l != nil {
				return l
			}
		} else if v, ok := e.lookup(name); ok {
			return NewScalar(v, ScalarString, true)
		}
	}
	return nil
}

// list is S13c: NAME_0, NAME_1, … as a list; nil when NAME_0 is not set.
func (e *environment) list(name string) *Lst {
	if l, ok := e.lists[name]; ok {
		return l
	}
	var items []Val
	for {
		v, ok := e.lookup(fmt.Sprintf("%s_%d", name, len(items)))
		if !ok {
			break
		}
		items = append(items, NewScalar(v, ScalarString, true))
	}
	var l *Lst
	if len(items) > 0 {
		l = NewLst(items, true)
		l.final = true // only scalars
	}
	e.lists[name] = l
	return l
}

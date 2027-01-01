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

// fromEnv is the environment lookup of §7.2 step 3 (E17): what lookup holds
// for s, the full dotted path first, then the path as written in an included
// file. nil when it holds nothing, or when lookup is nil (the environment is
// not consulted).
func fromEnv(lookup func(string) (string, bool), s *Subst) Val {
	if lookup == nil {
		return nil
	}
	names := []string{strings.Join(s.Path, ".")}
	if s.PrefixLen > 0 {
		names = append(names, strings.Join(s.Path[s.PrefixLen:], "."))
	}
	if s.ListSuffix {
		// S13c: NAME_0, NAME_1, … as a list; the first name whose _0 is set
		// wins entirely.
		for _, base := range names {
			if _, ok := lookup(base + "_0"); !ok {
				continue
			}
			var items []Val
			for i := 0; ; i++ {
				v, ok := lookup(fmt.Sprintf("%s_%d", base, i))
				if !ok {
					break
				}
				items = append(items, NewScalar(v, ScalarString, true))
			}
			return NewLst(items, true)
		}
		return nil
	}
	for _, name := range names {
		if v, ok := lookup(name); ok {
			return NewScalar(v, ScalarString, true)
		}
	}
	return nil
}

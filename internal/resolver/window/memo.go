// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

// The resolve memo (resolution-model §5).
//
// Three tables, all per resolve and none keyed by path (§5.3 "never cache by
// path"):
//
//   - subst: Subst occurrence -> result of its unrestricted resolution (§5.1),
//     with the view it was computed in;
//   - concat: (Concat, mappings strictly below its field) -> result (§5.2);
//   - stack: (slot, stack in the view, mappings at or below the slot,
//     restriction) -> result of the stack walk (§5.3).
//
// Two more hold the restricted results computed while find looks a path
// through a kept stack up again (§5.3, §11 J7). Only that second descent
// reads them, and it reads nothing else for a restricted request:
//
//   - rawStack: the same keys as stack;
//   - rawSubst: (substitution, view, restriction) -> result.
//
// Abandoned work (§5.4) is discarded by rolling back to a mark: every write
// records how to undo it in a journal, so a rollback costs only the entries
// written since the mark.

type substHit struct {
	result Val
	view   *View
}

type concatKey struct {
	concat uint64
	below  string
}

type stackKey struct {
	slot  uint64
	stack uint64
	below string
	rest  uint64
}

type rawSubstKey struct {
	subst uint64
	view  string
	rest  uint64
}

type notFoundKey struct {
	path string
	view string
	raw  bool
}

type memo struct {
	subst    map[uint64]substHit
	concat   map[concatKey]Val
	stack    map[stackKey]Val
	rawStack map[stackKey]Val
	rawSubst map[rawSubstKey]Val
	notFound map[notFoundKey]bool
	journal  []func()
}

func newMemo() *memo {
	return &memo{
		subst:    map[uint64]substHit{},
		concat:   map[concatKey]Val{},
		stack:    map[stackKey]Val{},
		rawStack: map[stackKey]Val{},
		rawSubst: map[rawSubstKey]Val{},
		notFound: map[notFoundKey]bool{},
	}
}

// mark is a §5.4 snapshot: the journal length.
func (m *memo) mark() int { return len(m.journal) }

// rollback discards every entry written since mark.
func (m *memo) rollback(mark int) {
	for len(m.journal) > mark {
		undo := m.journal[len(m.journal)-1]
		m.journal = m.journal[:len(m.journal)-1]
		undo()
	}
}

func journalPut[K comparable, V any](m *memo, table map[K]V, k K, v V) {
	if _, ok := table[k]; !ok {
		m.journal = append(m.journal, func() { delete(table, k) })
	}
	table[k] = v
}

// §5.1 substitutions

func (m *memo) getSubst(s *Subst) (substHit, bool) {
	h, ok := m.subst[s.id]
	return h, ok
}

func (m *memo) putSubst(s *Subst, r Val, v *View) {
	journalPut(m, m.subst, s.id, substHit{r, v})
}

// §5.2 concatenations

func (m *memo) getConcat(k concatKey) Val { return m.concat[k] }

func (m *memo) putConcat(k concatKey, r Val) { journalPut(m, m.concat, k, r) }

// §5.3 stacks

func (m *memo) getStack(k stackKey) Val { return m.stack[k] }

func (m *memo) putStack(k stackKey, r Val) { journalPut(m, m.stack, k, r) }

// §5.3 / J7: the second descent through a kept stack

func (m *memo) getRawStack(k stackKey) Val { return m.rawStack[k] }

func (m *memo) putRawStack(k stackKey, r Val) { journalPut(m, m.rawStack, k, r) }

func (m *memo) getRawSubst(k rawSubstKey) Val { return m.rawSubst[k] }

func (m *memo) putRawSubst(k rawSubstKey, r Val) { journalPut(m, m.rawSubst, k, r) }

// §3.4 / J1: a path the peek gave up on stays not found, per view

func (m *memo) isNotFound(k notFoundKey) bool { return m.notFound[k] }

func (m *memo) putNotFound(k notFoundKey) { journalPut(m, m.notFound, k, true) }

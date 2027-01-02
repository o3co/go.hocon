// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package window

// Flagged is a resolved object with the flag set (F6) over a wrapper: the same
// slots and everything that goes by them, without asking for all of them. An
// object of many keys can get the flag in many places.
type Flagged struct {
	Object // what it is made over
	id     uint64
	Inner  Object // see inner
	Clear  bool   // see Copied
}

func newFlagged(t Object) *Flagged {
	return &Flagged{Object: t, id: nextID(), Inner: inner(t), Clear: clears(t)}
}

func (x *Flagged) ID() uint64     { return x.id }
func (x *Flagged) Flag() bool     { return true }
func (x *Flagged) Carries() bool  { return true }
func (x *Flagged) lazyDepth() int { return x.Object.lazyDepth() + 1 }

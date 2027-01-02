# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed

- **BREAKING: a config whose substitutions build a very large value is now an
  error** ([xx.hocon#156](https://github.com/o3co/xx.hocon/issues/156),
  [#227](https://github.com/o3co/go.hocon/issues/227)). References that copy a
  value many times (`b = [${a}, ${a}]`, `c = [${b}, ${b}]`, …) could turn a few
  lines into gigabytes. Substitutions may now add at most 5,000,000 units to
  what the document itself holds: each value is one unit, and a string or a key
  adds one unit per 16 bytes. Past that, parsing or `Resolve` fails with a
  `*ResolveError` ("resolved value too large") for which `errors.Is(err,
  hocon.ErrResolutionLimit)` holds. An ordinary config stays far below the
  limit, and what the document and its includes write out themselves does not
  count. What is put together on the way is limited too, such as the merges of
  objects that references copied. If a config is affected, write the repeated
  value out, or load its parts as separate configs.

### Fixed

- **A long concatenation no longer copies its text once per piece.** 50,000
  references to a short string in one value took several seconds.
- **A reference to a large object that replaces a list no longer copies all its
  keys.** A few thousand such references (`p = [1]`, then `p = ${s}`) could take
  gigabytes before the size limit above stopped them.

## [1.15.0] - 2027-01-01

**Minor, with breaking changes.** go.hocon now reads substitutions,
self-references and merges as Lightbend 1.4.10 does, through a new resolution
layer that the four o3co implementations (go, rs, ts and py) share. Most
configs read the same; some that loaded before are now an error, and a few give
another value. Start with "Upgrading from 1.14", just below. "Before" means
1.14.5, the last 1.14 release.

The adapters module is released with it, as `adapters/v1.15.0`.

Parsing takes longer than in 1.14: up to about 1.6 times as long in our
benchmarks, old and new on the same machine.

### Upgrading from 1.14

**Values that change without an error.** Look for these first, or load your
configs with both versions and compare the results.

| In a config | 1.14 | 1.15.0 | To keep the old value |
| --- | --- | --- | --- |
| `a = -.5` | the number -0.5 | the text `"-.5"` | `a = -0.5` |
| `c = ${d}`, then `c.x += 1` and `c.x += 2` on two lines (with `d { x = [] }`) | `[1, 2]` | `[2]`: the first append is lost | `c { x += 1, x += 2 }` |
| `a = [init]`, `a = [${?a}, x]` | `[[init], x]` | `[x]` | `a0 = [init]`, `a = [${a0}, x]`; to extend the list, `a = ${?a} [x]` |
| `a = { x = 1 }`, `a = ${?UNSET}`, `a = { y = 2 }` | `{ y = 2 }` | `{ x = 1, y = 2 }` | To drop `x`, `a = null` before the last line |
| `a = 1`, `a = ${?UNSET1}`, `a = ${?UNSET2}` | `a` is missing | `1` | Remove `a = 1` |
| `${?a . b}` | finds what `a.b = 1` sets | finds what `a . b = 1` sets, or nothing | `${?a.b}` |

**Configs that no longer load:**

| In a config | Write instead |
| --- | --- |
| A tab or another control character inside `"…"` | An escape, `"a\tb"` |
| `a = -.5e+3` | `a = -0.5e+3` |
| `b = ${a}`, where `a = ${?UNSET}` has no value | `b = ${?a}`, or a default for `a` |
| `a = ${?UNSET} ${x}`, where `x` is a list or an object | No space: `a = ${?UNSET}${x}` |
| `o = { old = ${o}, v = 2 }` or `a = [${a}, x]`: a required reference to the key it is written in | Give the earlier value its own key: `o0 { v = 1 }`, `o = { old = ${o0}, v = 2 }` |
| `a = ${b.k}` on a line before `b = 5` and `b = { k = ${c} }`: an object with a substitution, over a value that is not an object | Move `a` below `b`, or remove `b = 5` |
| `a = [1] text` or `a = [1] { x = 1 }`, even if a later line sets `a` again | Remove the line |
| `+=` inside a list: `l = [{ k += 1 }]` | `l = [{ k = [1] }]` |
| `include "x.conf" b = 2` on one line | A newline or a comma before `b` |
| `${x//y}`, `${?x//y}` | `${"x//y"}`, `${?"x//y"}` |
| `${a . b}` | `${a.b}` |

**Code that calls the library:**

- `ResolveWith` looks substitutions up in the source only, no longer in the
  receiver first.
- A syntax error in an included file is a `*ParseError`, no longer a
  `*ResolveError` or an unexported type.
- Getters: a path below a scalar or a list is a type error, no longer
  `key not found`; on an unresolved `Config`, a value of the wrong type is a
  type error, no longer `ErrNotResolved`.
- `ErrResolutionLimit` is new: a config with a large web of optional cycles
  fails with a `*ResolveError` that wraps it.

Rarer cases, and the reasons, are in the entries below.

### Changed

- **BREAKING: `//` outside quotes inside `${…}` is a parse error
  ([xx.hocon#200](https://github.com/o3co/xx.hocon/issues/200)),** as in
  Lightbend: it starts a comment, so nothing closes the substitution. It used
  to be read as part of the path, so `${?x//y}` was silently undefined.
  **Workaround**: quote the path element, `${?"x//y"}`.
- **BREAKING: whitespace next to a dot inside `${…}` is part of the path
  ([xx.hocon#199](https://github.com/o3co/xx.hocon/issues/199)),** as in
  Lightbend and as in a key: `${a . b}` is `"a "." b"`, which finds what
  `a . b = 1` sets. It used to be dropped, so the reference read `a.b`. What
  follows the `${` and precedes the `}` is still dropped. **Workaround**: write
  `${a.b}`.
- **BREAKING: `"""…"""` inside `${…}` is a triple-quoted string
  ([xx.hocon#204](https://github.com/o3co/xx.hocon/issues/204)),** as in
  Lightbend and as anywhere else. It used to be read as the empty string `""`
  followed by another quoted string, so `${"""a\nb"""}` named the key with a
  newline; now it names the one with a backslash and an `n`. A newline and a
  `"` may now be written in it, and `${"""a"}`, which used to be `${a}`, is a
  parse error. `${"""a"""}` is still `${a}`. **Workaround**: write one pair of
  quotes, `${"a\nb"}`.
- **An unquoted path element inside `${…}` may start with `-`
  ([xx.hocon#204](https://github.com/o3co/xx.hocon/issues/204)),** as in
  Lightbend and as in a key: `${-b}` finds what `-b = 1` sets. It used to be a
  parse error unless a digit followed the `-`.
- **BREAKING: `ResolveWith` looks substitutions up in the source only
  ([xx.hocon#202](https://github.com/o3co/xx.hocon/issues/202)),** as
  Lightbend does. It used to look in the receiver first: with the receiver
  `x = ${a}`, `a = 1`, a source `a = 2` gave `x = 1`, and a source without `a`
  too. Now `x` is 2, and without `a` in the source it is a `*ResolveError`
  (for `${?a}`, `x` is left out).
  - The source's own value at a key of the receiver is never merged in:
    `a.x = ${?m}` with a source `a.x = 2` and no `m` gives `a = {}`.
  - A look-back still reads the receiver's own earlier value: `a = [1]`,
    `a += 2` is `[1, 2]` whatever the source holds.
  - After a partial `ResolveWith` (`WithAllowUnresolved(true)`) the values
    found are in place, and optional substitutions not found are left out. A
    later resolve looks up what is left in the result and its fallbacks.
  - A nil source is an empty one. It used to resolve the receiver on its own.

  **Workaround**: to look up in the receiver too, pass both as the source:
  `both, err := c.WithFallback(source).Resolve(opts)`, then
  `c.ResolveWith(both, opts)`.
- **BREAKING: an include that is not closed, or that is followed by
  something else on its line, is a `*ParseError`
  ([xx.hocon#129](https://github.com/o3co/xx.hocon/issues/129)).** Most of
  these used to load; Lightbend rejects them.
  - Each `(` needs its `)`, and no more: `include required("x.conf"` and
    `include required("x.conf"))` are errors.
  - A newline, a `,`, a `}` or the end of the document must follow:
    `include "x.conf" b = 2` is an error. **Workaround**: a comma or a newline
    before `b`.

### Fixed — `adapters`: a deeply nested document ended the process ([#234](https://github.com/o3co/go.hocon/issues/234))

- **`adapters/json5` had no nesting limit of its own.** Its decoder recursed
  once per level, so enough nesting exhausted Go's 1 GB goroutine stack before
  `FromMap` saw the tree, and no `recover` catches that. A document nested more
  than 5,000 levels deep, the limit the parser and `FromMap` already have, is
  now an error with the line and column.
- `adapters/toml`: one dotted key or table header of 200,000 segments took
  more than 4 GB while the decoded document was being converted. The
  conversion now stops at the same limit.
- `adapters/yaml`: `FromValue` returns the same error for a tree nested deeper,
  including a map that contains itself, which used to recurse until the process
  died.
- `FromMap` already refused such documents when the decoder got that far. The
  one that used to load is a JSON5 document whose too deep value is replaced by
  a later duplicate key.
- `adapters/yaml`'s `Parse` still leaves the limit on YAML text to
  goccy/go-yaml, which refuses nesting past 10,000 levels, but only after it has
  parsed the text; that takes memory quadratic in the depth (2.6 GB for 40,000
  nested arrays). Check the size of YAML you do not trust before parsing it.

### Changed — **BREAKING**: a new resolution layer

go.hocon now resolves by the model that py, rs and ts.hocon share
(xx.hocon `docs/resolution-model.md`; the window of
[xx.hocon#67](https://github.com/o3co/xx.hocon/issues/67) /
[#115](https://github.com/o3co/xx.hocon/issues/115) /
[#123](https://github.com/o3co/xx.hocon/issues/123) /
[#125](https://github.com/o3co/xx.hocon/issues/125)–[#128](https://github.com/o3co/xx.hocon/issues/128)).
Each key keeps the assignments that a later one does not hide, and a
self-reference looks back at the ones below it, where the old resolver kept
one saved value per key. Values are those of Lightbend 1.4.10, except where
xx.hocon's conventions depart from it, above all E23 (cycles, below). The
functions and types of the API are the same.

**Inputs that are now an error**, as in Lightbend, with what to write instead:

- A required reference to a key inside the list or the object that is that
  key's whole value: it reads the key's final value, which is a cycle. `a = [init]`,
  `a = [${a}, x]` was `[[init], x]`; `o = { v = 1 }`,
  `o = { history = ${o}, v = 2 }` kept the old `o` in `history`. With
  `${?a}` the element is left out: `a = [init]`, `a = [${?a}, x]` is now
  `[x]`. To extend a list, concatenate: `a = ${a} [x]`; to nest the earlier
  value, give it its own key: `a0 = [init]`, `a = [${a0}, x]`.
- A required substitution of a key whose own value has gone missing:
  `a = ${?UNSET}`, `b = ${a}` was `{}`. Write `${?a}`, or give `a` a default.
- An optional substitution with no value, then a space and a substitution of a
  list or an object: `a = ${?UNSET} ${x}` with `x = [1]` was `[1]`. The space
  is text, which cannot stand next to a list. Write `${?UNSET}${x}`.
- A reference to a key of an object that holds a substitution and is written
  over a value that is not an object, if the reference is resolved first:
  `a = ${b.k}`, `b = 5`, `b = { k = ${c} }`, `c = 2` was `a = 2`. Move `a`
  below `b`, or remove `b = 5`.
- A list or an object written next to text, or next to the other kind, in a
  value that a later line replaces: `a = [1] x`, `a = 2` was `{ a = 2 }`. Remove
  the line.
- A path into a value that a list replaces: `a = { x = 1 }`, `a = [${a.x}]`
  was `[1]`. Give the earlier value its own key.
- `+=` inside a list value: `x = [{ k += 1 }]` was `[{ k = [1] }]` and is a
  `*ParseError`. Write `k = [1]`. An `include` inside a list, of a file that
  leaves substitutions, is a `*ParseError` too: move the include out of the
  list.
- A required self-reference in a concatenation with nothing below it, though
  a later line replaces the value: `foo = "x "${foo.a}`, `foo = { a = 1 }`
  was `{ a = 1 }`. Write `${?foo.a}`.
- A required self-reference over a value that turns out to be missing: in
  `o = ${?k}z`, `o.y = ${?o.y}`, `k = ${?o.x}`, `k = ${k}z`, `k` was `z`.
  Write `${?k}z`.
- Under `WithAllowUnresolved(true)`, a required self-reference with nothing
  below it (`a = ${a} x`): it stayed unresolved. Merge the fallback that
  gives it a value before calling `Resolve`.

**Values that change:**

- A stack of three or more assignments no longer loses its lower ones:
  `a = { x = 1 }`, `a = ${?u}`, `a = { y = 2 }` was `{ y = 2 }` and is
  `{ x = 1, y = 2 }`.
- A path into a concatenation of objects is found: `x = { u = 2 } { v = 3 }`,
  `r = ${x.u}` was an error and gives `r = 2`
  ([#250](https://github.com/o3co/go.hocon/issues/250)).
- A self-reference through another key looks back: `a = 1`, `b = ${a}`,
  `a = ${b}2` was a cycle error and gives `a = "12"`, `b = 1`.
- Cycles of optional substitutions written twice give Lightbend's value:
  `a = ${?b}x`, `b = ${?a}y`, twice, gives `a = yxyx`, `b = yxy` (was `xyxyx`
  and `xyxyxy`). Longer cycles can change too: with `o = { y = ${?k} }`,
  `k = [${?o.y}, 1]`, `k = ${?m}`, `m = ${?k}`, `o = ${?k}`, `o` was
  `[[1], 1]` and is `[1]`.
- A self-reference that goes through a substitution of an object and meets
  another assignment of its key that is not resolved yet finds nothing, as in
  Lightbend: `x = { l = [1] }`, `b = ${x}`, `b.l += 2`, `b.l += 3` was
  `[2, 3]` and gives `b.l = [3]`. The result can depend on which key is
  resolved first (`z = ${b.l}` on the first line gives `[1, 2, 3]`). Write the
  appends in one object, `b { l += 2, l += 3 }`, which gives `[1, 2, 3]`.
- An object with index keys next to a list is converted on its own, while
  parsing: `a = { 0 = ${?missing} } [2]` was an error and gives `[2]`, and
  with `v = { 0 = 1 }`, `a = ${v} { 0 = 2 } [3]` was `[2, 3]` and gives
  `[1, 2, 3]`.
- Under `WithAllowUnresolved(true)`, a key with an undefined required
  substitution that no later assignment hides is unresolved as a whole:
  `foo = { a = 5 }`, `foo = ${foo.a.b}`, `foo = { c = 1 }` was `{ c = 1 }`. A
  lookup through such a key that meets the unresolved value before it is
  decided fails the `Resolve` with an error that wraps `ErrNotResolved`.

**Where a cycle ends** follows xx.hocon E23 rule 1, not Lightbend: the
re-entry goes out through the cycle's substitutions from the one that closed
it, and the first optional one that is not a self-reference answered by
look-back gives nothing. A cycle without one is an error. An optional
substitution that meets only itself gives nothing.

- An error becomes a value: `a = ${?b} { y = 1 }`, `b = ${a.y}` gives
  `{ a = { y = 1 }, b = 1 }`.
- A value changes: `d = yes${?c}`, `c = ${d}` gives `yes` for both (was
  `yesyes`), and `c.y.x = [${?a.x}]`, `a = ${c.y}`, `a.x += { y = 1 }` gives
  `c.y.x = []` (was `[[{ y = 1 }]]`).
- A value becomes an error: `a = ${c.y}`, `m.y = []`, `c.y { x = [${m}] }`,
  `c = ${?c}`, `c.y = ${?c}`, `c.y = ${c.y}` is a cycle. Take the
  self-reference off the cycle.

### Added — **BREAKING**: limits on the work after a cycle break (`ErrResolutionLimit`)

A dense web of optional cycles, or a ring of references that doubles its value
on each lap, can take work that theoretically has no useful bound. These
limits are the ones xx.hocon sets for py, rs, ts and go.hocon (E24,
resolution-model §10.3); Lightbend has none.

- They count only after a cycle was broken by an optional substitution, until
  the outermost substitution being resolved then is done: at most 100,000
  substitutions started, and at most 10,000 units of value built for each
  value of the document (a unit is a value, and a string adds one per 16
  bytes). A config without such a cycle is never limited, nor is one whose
  only cycles are substitutions that meet themselves (`x = ${?x}`).
- Past a limit, parsing or `Resolve` fails with a `*ResolveError` that wraps
  the new `ErrResolutionLimit`:
  `resolution limit exceeded after a cycle break: more than 100000 lookups`.
  No `${?…}` catches it, and there is no partial result.
- They replace the interim guard of
  [#218](https://github.com/o3co/go.hocon/issues/218), whose errors
  `resolved value too large` and `substitution cycle too complex to resolve`
  are gone with the old resolver.

**Inputs that are now an error:** large rings of optional references written
twice. `k0 = ${?k1}`, `k1 = ${?k2}`, …, `k39 = ${?k0}`, the 40 lines written
twice, was `{}`. Written once, it still loads; or take one reference out of the
ring, in both copies.

**Inputs that load again:** rings the interim guard stopped below these
limits, such as 16 keys `a0 = [${?a1}, ${?a1}]`, …, written twice.

The weight limit grows with the document and has no cap: a ring that doubles
a string theoretically builds up to about 160 KB per value of the document
before it stops.

### Changed — **BREAKING**: getters check the path and the type before whether a value is resolved

The rules are xx.hocon E12 decision 12, on every Config, for `GetX`, `GetXE`,
`GetXOption` and `Has`, and for `UnmarshalPath` into a scalar (where `GetXE`
gives an error, `GetXOption` gives none and `Has` is false for a path that
cannot be followed):

- A path below a missing key or a null is missing (`key not found`); a path
  below another scalar or a list is a type error: with `a = 1`,
  `GetStringE("a.b")` was `key not found` and is
  `expected object at "a", got …`.
- A value of the wrong type is a type error even if it holds unresolved
  parts: with `o = { x = ${m} }`, `GetStringE("o")` on an unresolved Config
  wrapped `ErrNotResolved` and is a type error. `GetConfigE("o")` still wraps
  `ErrNotResolved`.
- A path is read through the top object of a key kept unresolved, where a
  fallback cannot change it: with `k = ${m}`, `k = { x = 1 }`, `k.x` is `1`,
  and `k.y` wraps `ErrNotResolved`.

### Changed — **BREAKING**: a syntax error in an included document is a `*ParseError` ([#236](https://github.com/o3co/go.hocon/issues/236))

The error names the included file in `FilePath`, with the line and column
there (a `.properties` file: no position). For a file it was an internal type that `errors.As` could not match,
without the file name. For a `.properties` file and for a
`package(...)` include it was a `*ResolveError`; match `*ParseError` instead.

### Fixed — a surrogate-pair escape in a quoted string is one character ([xx.hocon#134](https://github.com/o3co/xx.hocon/issues/134))

- `"\uD83D\uDE00"` is now U+1F600, as in JSON and Lightbend, in values,
  keys, quoted substitution path elements and include names. It used to be a
  `*ParseError`.
- An unpaired surrogate escape is still a `*ParseError` (S1.2.6): a Go string
  cannot hold one. Its message now reads `invalid unicode escape: unpaired
  surrogate codepoint` (was `… surrogate codepoint`).

### Changed — `cmd/hocon-json` reports the error category ([o3co/xx.hocon#153](https://github.com/o3co/xx.hocon/issues/153))

- The differential adapter's `{"__error__": …}` record gains `"category"`: the error category of
  xx.hocon's resolution-model §0 (`CycleError`, `ResolveError`, `TypeError`, `NotResolved`,
  `ResolutionLimit`, `ParseError`), or `null` when the error has none. The library is unchanged.

### Fixed — **BREAKING (spec fix, E8)**: a value that starts with `-.` is text, not a number ([xx.hocon#140](https://github.com/o3co/xx.hocon/issues/140))

- **An unquoted run that starts with `-.` is no longer a number**, as in
  Lightbend 1.4.10 (lightbend/config#861), the same as a run that starts with
  `.`. Lightbend 1.4.9 and earlier, and every go 1.14.x release, read `-.5`
  as `-0.5` (before 1.14.0 go read it as the string, as now). This applies
  wherever a run starts with `-.`: values, keys, concatenations, arrays and
  unit values.
  - `a = -.5` is now the string `"-.5"` (was the number `-0.5`); so are
    `-.5e3` (was `-500`) and `-.5e999` (was an overflow error).
  - `a = -.5e+3` is now a parse error (was `-500`): the run is not a number
    and contains `+` (E8 step 4). So are `a = x -.5e+3` (was the string
    `"x -.5e+3"`), `a = -.5e+3ms` (was a -500 ms duration string) and the key
    `-.5e+3 = 1`.
  - `GetFloat64` (and its `E` / `Option` forms) still reads the string `"-.5"`
    as -0.5. The integer getters reject it, as they did when it was the
    number -0.5.
  - Every other number reads as before: `-0.5`, `-5.`, `-1.5e+3`, `.5` (text).
  - Quoted durations and byte sizes are unaffected: `"-.5s"` is still -500 ms.
- **Workaround**: write the leading zero, `a = -0.5`, to keep a number.

### Fixed — **BREAKING (spec fix, S1.2.4)**: a raw control character inside a quoted string is a parse error ([xx.hocon#130](https://github.com/o3co/xx.hocon/issues/130))

- **A raw C0 control character (U+0000–U+001F) inside a double-quoted string
  is now rejected**, as JSON and Lightbend reject it. Only a raw newline was
  rejected before; a tab, CR, U+0001, U+001F or NUL was accepted. This applies
  wherever a quoted string can appear: values, keys, `${"..."}` paths and
  `include "..."`. The error names the character and points at it:
  `unescaped control character U+0009 in quoted string; use a backslash
  escape (\u0009)`.
- **Workaround**: write the character as an escape (`\t`, `\r`, `\b`, `\f`
  or `\u0001`). For a value, a triple-quoted string (`"""..."""`) also works,
  because it keeps control characters verbatim. Unquoted strings, DEL (U+007F) and C1
  (U+0080–U+009F) are unchanged and still accepted.
- **A lexer error is now always reported as itself.** Some key and include
  paths in the parser read the next token without checking for an error, so
  the error came out as a different, misleading one: `include "x<tab>y"` gave
  "'include' is reserved as a key name", and an unterminated string in a key
  segment (`a."b = 1`) gave "path has a trailing period". These inputs were
  already rejected; they now report the lexer's error (`unterminated string`,
  or the control-character error above), as ts, rs and py already did.
- **`RenderHOCON` escapes every C0 control** (xx.hocon E18 decision 5), in values
  and keys, using the five short forms `\b \f \n \r \t` and lowercase `\u00xx`
  for every other U+0000–U+001F. LF, CR and TAB were already written as
  `\n \r \t`; the other C0 controls were written raw, which the parser now
  rejects. A
  multi-line string is triple-quoted only when its only C0
  characters are LF and TAB. DEL and C1 are still written verbatim. A key is
  never triple-quoted, even when it contains LF: the 1.14.x
  releases of ts, rs and py reject a triple-quoted key.

## [1.14.5] - 2027-01-01

**Patch.** Some configs silently got a wrong value: most notably, what `b =
${x}` gives was lost when a later line such as `b.c = 1` added to `b`. If
that `${x}` has no value, such a config now fails, as in Lightbend, instead
of loading without it. Not all such cases are fixed: other merges of three
or more values can still lose the lowest
([xx.hocon#125](https://github.com/o3co/xx.hocon/issues/125)). No API is
added. The adapters module is unchanged and stays at `adapters/v1.14.0`.

### Fixed — `b = ${x}` was lost when a later line added to `b`

- With `x = { k = 1 }`, the lines `b = ${x}` and `b.c = 1` gave `{ c = 1 }`:
  a dotted key replaced the substitution. `k` is now there too, as it already
  was for `b { c = 1 }`. It also stays when more lines without substitutions
  follow (`b.d = 2`, `b { d = 2 }`). Other merges of three or more values can
  still lose the lowest
  ([xx.hocon#125](https://github.com/o3co/xx.hocon/issues/125)).
- `WithFallback` on an unresolved receiver with `b = ${x}` and `b { c = 1 }`
  dropped the fallback's object `b`; its keys are now merged in.
- If that `${x}` has no value, resolving now fails with a `*ResolveError`,
  where the dotted key used to hide it.

### Fixed — a value could be missing when its file was included under a key

- With `b = 1`, `a = [${?b}]`, `a = ${a}${a}`, `a = ${a} [2]` in the included
  file, `a` was `[2]`; it is now `[1, 1, 2]`, as without the include. A
  previous value used twice had the include's key put before its paths twice
  (`${?w.w.b}`), so an optional substitution in it was dropped and a required
  one was an error.

## [1.14.4] - 2026-11-30

**Patch.** A value nested more than 5,000 levels deep now fails with a
`*ParseError` or `*ResolveError` instead of ending the process with a stack
overflow (#233; `FromMap` returns an error). About 860,000 nested arrays used
to exhaust the goroutine stack, which `recover` cannot catch. Every config
nested 5,000 levels or less reads as before, with two documented exceptions
that Lightbend cannot load either (key paths of 5,002–9,751 segments, and
values composed by overriding that nest past 100,000 levels). A differential
against 1.14.3 on 157,685 inputs changed only 6, each nested 8,000 levels or
more. No API is added. The adapters module is unchanged and stays at
`adapters/v1.14.0`.

### Fixed — deep nesting ended the process ([#233](https://github.com/o3co/go.hocon/issues/233))

- **A value nested more than 5,000 levels deep fails with an error instead
  of crashing.** go had no nesting limit. About 860,000 nested arrays
  exhausted Go's 1 GB goroutine stack, which the runtime reports as
  `fatal error: stack overflow`: the process exits, and `recover` cannot
  catch it. Depth counts objects and arrays from the root object; each
  key-path segment before the last counts as a level, since it implies an
  object (`a.b.c = 1` implies `a` and `b`), and `+=` counts its array.
  - A document nested deeper is a `*ParseError`.
  - A value that includes, substitutions or repeated self-referential
    assignments (`a = [${?a}]` written over and over) would nest deeper is a
    `*ResolveError`.
  - `FromMap` returns an error for maps and slices nested deeper. That
    includes a map that contains itself, which used to recurse until the
    process died.

  The limit is fixed. Lightbend 1.4.10 loads about 3,300 nested objects and
  4,200 nested arrays, so every config it loads still loads, except a key
  path of 5,002 to about 9,750 segments, which Lightbend parses but cannot
  render (its render overflows at about 4,370). Substitution chains
  (`b = ${a}`, `c = ${b}`, …) are not nesting and are not limited. A value
  as written, in a document or an included file, is held to 5,000 levels at
  the place it is written, even if a later assignment overrides it. Values
  that overriding composes and the config never returns (a self-reference
  folding a key's earlier value into a later one, which go resolves in some
  cases and Lightbend does not, and the recursion of resolving them) are held
  only to a bound twenty times deeper (100,000 levels), which keeps the stack
  safe. So the one other config that now fails although its returned values
  fit is one whose composed values, or whose resolution, nest more than
  100,000 levels: for example `a = [[…${?a}…]]` with 4,999 arrays written 21
  times and then `a = 1` (linear in size, quadratic to resolve). Lightbend
  cannot load these either; it overflows its stack at a few thousand. A
  differential
  against 1.14.3 on 157,685 generated and corpus inputs found 6 that read
  differently, each nested 8,000 levels or more; no other input changed
  result.

## [1.14.3] - 2026-11-28

**Patch.** A substitution cycle written twice (`a = ${?b}` / `b = ${?a}`,
twice) no longer crashes the process with a stack overflow (#218). Such a
cycle now resolves as Lightbend does (`{}` for the optional form, a
`ResolveError` for the required one), and resolution after a cut cycle is
bounded in work and value size. Every config that loaded before reads the
same; only inputs that crashed now load or fail with an error. Also:
`RenderJSONForTest` and `cmd/hocon-json` write RFC 8259 JSON instead of Go
string syntax (#215; conformance tooling only, parsing is unchanged). The
adapters module is unchanged and stays at `adapters/v1.14.0`.

### Fixed — a substitution cycle written twice crashed the process ([#218](https://github.com/o3co/go.hocon/issues/218))

- **`a = ${?b}` / `b = ${?a}` written twice overflowed the stack** and killed
  the process (`fatal error: stack overflow`, not a returned error); so did the
  required form, longer cycles, nested paths, and a repetition that came from
  an included file. Resolving a long ring of such optional substitutions is
  also no longer exponential. While a key was in progress, the resolver resolved its
  saved prior, and that prior could reach another in-progress key and resolve
  that key's prior in turn, forever. A re-entry in an unchanged state (nothing
  new in progress, the same prefix-prior guards, the same relevant field
  path) is now treated as an unbreakable cycle: an optional substitution is
  nonexistent and a required one is a `ResolveError`, as in Lightbend
  (`{}` and `UnresolvedSubstitution` for the input above). This is an interim
  guard; the resolver redesign in o3co/xx.hocon#67 / #125 replaces it.
- A ring of array or string substitutions written twice doubles its value on
  every lap; after the guard has cut a cycle, resolution now fails with
  `resolved value too large` once the values it produces exceed 10,000 nodes
  per node of the document, capped at 2,000,000 (string and key text count
  too), and with `substitution cycle too complex to resolve` after 2,000,000
  more substitution lookups, which bounds dense cycles that re-explore without
  growing any value. Only inputs that crashed before reach either limit.
- Every input that loaded before reads the same. Only inputs that crashed now
  load or fail with an error. Some of those still differ from Lightbend
  (cycles through string concatenation or nested objects); that is left to
  the redesign.

### Fixed — `RenderJSONForTest` writes RFC 8259 JSON ([#215](https://github.com/o3co/go.hocon/issues/215))

- `RenderJSONForTest` now writes keys and strings as RFC 8259 JSON. It used
  `strconv.Quote`, which writes Go syntax: a control character came out as
  `\x01`, which no JSON parser accepts. Control characters are now `\b`,
  `\f`, `\n`, `\r`, `\t` or `\u00XX`, and every other character is written
  as-is (#215). Parsing is unchanged; only this conformance-tooling renderer
  and the `cmd/hocon-json` adapter built on it are affected.
  - A string that is not valid UTF-8 (reachable through environment
    substitution or `FromMap`) is now a rendering error. It used to come out
    as `\xNN`; writing U+FFFD instead would change the value, and two keys
    could become one.
  - The output bytes change for some valid characters too, for example
    U+0085 and U+2028, which `strconv.Quote` wrote as `\uXXXX` and which are
    now written as-is. A JSON parser reads the same string either way.

## [1.14.2] - 2026-10-17

**Patch.** An opt-in `requireunit` struct tag option makes a `time.Duration`,
`hocon.ByteSize` or `hocon.Period` field refuse a value that does not name its
unit (xx.hocon E22). Without the option nothing decodes differently, except one
tag-parsing fix: an option after `omitempty` (`x,omitempty,foo`) no longer
disables it (see below). The adapters module is unchanged and stays at
`adapters/v1.14.0`.

### Added — the `requireunit` tag option for unit fields (ts.hocon#233 parity)

- **`hocon:"ttl,requireunit"` makes a `time.Duration`, `hocon.ByteSize` or
  `hocon.Period` field refuse a value that does not name its unit**: a number
  (`ttl = 30`), a string of the number alone (`"30"`, which is what an
  environment variable gives) or `"1e3"`. Without the option those read in the
  default unit (milliseconds, bytes, days), so a key migrated from
  `ttl-seconds = 30` to `ttl = 30` silently became 30 ms. The error names the
  field and leaves the value out: `hocon: field "ttl": duration must name its
  unit` (`byte size` / `period` for the others).
- A value with a unit (`30s`, `"30 s"`, `"1e3ms"`, `64KiB`, `2w`) reads as
  before. A value that does not read keeps its own error (invalid, negative,
  overflow): the reader runs first, then the unit check. `null` leaves the
  field unchanged, as before. A pointer to one of the three types takes the
  option too.
- `requireunit` on a field of any other type is an error, even when the key
  is absent: `hocon: field "x": requireunit applies to a duration, byte size
  or period field`.
- The options after the key may come in any order (`omitempty,requireunit`
  or `requireunit,omitempty`). An unknown option is ignored, as in
  `encoding/json`; before, any text after `omitempty` (`x,omitempty,foo`)
  turned `omitempty` off.
- The default is off: no existing field, config or getter reads differently.

## [1.14.1] - 2026-10-16

**Patch.** `Unmarshal` decodes maps keyed by a non-string type instead of
panicking, and decodes unsigned integer fields. No value that decoded on
1.14.0 changes; only panics and errors become results. The adapters module
is unchanged and stays at `adapters/v1.14.0`.

### Fixed

- **`Unmarshal` panicked on a map whose key type is not `string`**: any key
  type that a string is not assignable to, such as `map[int]string` or
  `map[Key]int` with `type Key string`, panicked with
  `reflect.Value.SetMapIndex: value of type string is not assignable to type …`.
  The key, which HOCON always spells as a string, now converts to the map's
  key type:
  - a string type, named or not, takes the key as written;
  - a signed or unsigned integer type parses it as a base-10 integer of the
    type's size, strictly, as `encoding/json` does: `80` is a
    `map[uint16]string` key, while `1.0`, `x` and `65536` are not;
  - `bool` accepts the spellings a bool value accepts (`true` / `false`,
    `yes` / `no`, `on` / `off`).

  A key that does not convert is an error that names it, with the usual path:
  `hocon: field "a": hocon: map key "x": cannot parse as int`. Any other key
  type (a struct, a float, a non-empty interface) is an error too,
  `hocon: map key "k": unsupported map key type main.Point`, and no longer a
  panic. Maps keyed by `string` or `any` decode as before, and an empty object
  still decodes to an empty map whatever the key type.
- **`Unmarshal` did not support unsigned integers**: a `uint`, `uint8`,
  `uint16`, `uint32`, `uint64` or `uintptr` field failed with
  `unsupported target type uint16` even for a literal `5`, and so did a
  pointer, slice element or map value of one. They now read exactly as the
  signed kinds do: a number or a numeric string (`"5"` from an environment
  variable works), a whole-number float or exponent spelling (`5.0`, `1e2`),
  and `-0` as `0`. A value past the type's range is an error naming the
  field, `hocon: field "a": hocon: uint 300 overflows uint8`, and so is a
  negative one, `hocon: int -1 overflows uint16`. A float or exponent
  spelling is read within the int64 range, as for the signed kinds and in
  rs.hocon; write a `uint64` value above it as a plain integer.

## [1.14.0] - 2026-10-16

### Fixed — **BREAKING (spec fix, E20)**: fractional durations and byte sizes are computed exactly ([xx.hocon#102](https://github.com/o3co/xx.hocon/issues/102))

- **A fractional unit value is now multiplied as an exact decimal, read from
  the digits as written**, then truncated toward zero: at the nanosecond for a
  duration, at the byte for a size. Before, the product went through `float64`,
  so `1.001s` read as `1.000999999s`, `2.3h` as `2h17m59.999999999s`, and
  `1.001kB` as `1000` bytes. They now read as `1.001s`, `2h18m0s` and `1001`.
  This covers strings with and without a unit (S18.2 / S18.4) and number
  values (S18.1), through `GetDuration*`, `GetBytes*` and `Unmarshal` alike.
  Integer values are unchanged; they were already exact.
- **Durations: a deliberate divergence from Lightbend (E20).** Lightbend
  1.4.6 computes `(long)(double × nanos)` and gives `1000999999` ns for
  `1.001s`. Byte sizes match Lightbend, whose `parseBytes` already multiplies
  with `BigDecimal`.
- The units past int64 (`ZB`, `YB`, `Zi`, `Yi`, `Z` / `z` / `Y` / `y`) take the
  exact path too (`0.001z` is `1180591620717411303`, was
  `1180591620717411328`), and a fractional duration past the int64 nanosecond
  range is now an error instead of an implementation-defined conversion.
- **Workaround**: no config change is needed — every value within range still
  parses, now to the exact result (an out-of-range fractional duration is the
  E21 entry below). Code or tests that pinned the old float result (for
  example `1.000999999s` for `1.001s`, or `1000` for `1.001kB`) must expect the
  exact value instead.

### Fixed — **BREAKING (spec fix, E21)**: a duration past int64 nanoseconds is an error, not a wrapped value ([xx.hocon#102](https://github.com/o3co/xx.hocon/issues/102))

- **A whole-number duration too large for `time.Duration` used to wrap
  silently**: `"200000d"` read as a negative duration and
  `"9223372036854775807"` (milliseconds) as `-1ms`. It is now an error, through
  `GetDuration*` and `Unmarshal` alike, as the fractional form already was
  since E20. `"106752d"` and `"106752.0d"` now give the same answer.
- The range is exactly that of `time.Duration` (about ±292 years):
  `"9223372036854775807ns"` and `"-9223372036854775808ns"` are accepted, one
  nanosecond further is an error.
- **A deliberate divergence from Lightbend (E21)**: Lightbend 1.4.6 saturates
  instead, to `Long.MAX_VALUE` / `Long.MIN_VALUE` nanoseconds
  (`TimeUnit.toNanos` clamps, and so does the `(long)` cast on the fractional
  path). Byte sizes already error on
  overflow; durations now match them.
- **Workaround**: such a value never produced the duration it named (it
  wrapped to a negative or unrelated one). Write a value within
  `time.Duration`'s range (about ±292 years), e.g. `106751d` at most.

### Fixed — **BREAKING (spec fix, S8.4 / E8)**: a token that starts like a number is read the way Lightbend reads it

- **The whole run of number characters `[0-9.eE+-]` decides what the token
  is**, as in Lightbend 1.4.6's tokenizer (measured 2026-10-16). Before, go
  took the longest JSON number prefix and let the rest concatenate as text.
  - A run that is not a number and contains `+` is now an error, not a number
    followed by text: `1e+5.5`, `1e+5.2`, `1e+5e5` and `1e+5-` were the strings
    `"1e+5.5"` etc. and are now parse errors.
  - A number may end in `.` (Java's grammar): `1.`, `-1.`, `1.e5` and `1.e+5`
    are now numbers (`1`, `-1`, `100000`, `100000`). The first three were
    strings, and `1.e+5` was an error.
  - `-` starts a number run like a digit does: `-.5` and `-.5e+3` are now the
    numbers `-0.5` and `-500` (the string `"-.5"` and an error before). A bare
    `-`, `-foo` or `-.` stays text.
  - Runs that are not numbers and have no `+` stay text, as before (`1.5.`,
    `1.e`, `1e-x`, `1e-5e5`, `.5`).
  - A numeric key written directly before `+=` is now an error, as in
    Lightbend: in `1+= 2` the run `1+` is not a number and contains `+`.
    `x.1+= 2` and `a+= 2` are unaffected.
  - A number run past float64 is an error by go's existing float-overflow
    rule: `1.e999` and `-.5e999` were strings and are now errors (Lightbend
    reads ±Infinity).
- `RenderJSONForTest` (and `hocon-json`) complete a number lexeme that JSON
  does not spell with its missing zero (`1.` → `1.0`, `-.5` → `-0.5`, `1.e5` →
  `1.0e5`) instead of emitting malformed JSON; quoting is only a last resort.
- **Workaround**: quote the value to keep it a string (`a = "1."`,
  `a = "-.5"`, `a = "1e+5.5"`); write a space before `+=` after a numeric key
  (`1 += 2`).
- Also: an element of a value concatenation that fails to parse is now an
  error instead of being dropped — `a = prefix 1e999` (and an out-of-range
  integer there) silently read as `"prefix"`.
- Also: in a key that starts with a number, whitespace after a trailing dot
  is now kept on the next segment, as on every other key path (E13):
  `123foo. bar = 1` is `{"123foo":{" bar":1}}` (was `{"123foo":{"bar":1}}`).

### Added — exponent forms in durations and byte sizes (E20, [xx.hocon#111](https://github.com/o3co/xx.hocon/pull/111))

- **The number part of a duration or byte size may now carry an exponent**,
  as in Lightbend: `"1e+5ms"` is 100000 ms, `"1.5e2s"` 150000 ms, `"1E3"`
  1000 ms (no unit = ms), a number value `t = 1e3` 1000 ms, `"1e3kB"`
  1000000 bytes, `"2E2KiB"` 204800. Before, each was an error. The grammar is
  Java's double — `1.e3`, `.5` and `-.5` are numbers too — and the unit is the
  trailing run of letters, so `"1E"` is still one exabyte.
- The value stays exact (E20) and truncates the same way: `"1e-3kB"` is 1
  byte, `"1.0005e3B"` 1000, `"1e-3s"` 1 ms.
- A huge exponent never builds 10^N: `"1e400s"` is an overflow error (E21),
  `"1e400B"` is an invalid (out-of-range, S21.4) byte size, and `"1e-400s"` is
  0, each decided before any big-number work.
- Some error reasons for input that was already an error read differently,
  because the number and unit are now split as Lightbend does: e.g. `"1e3B"`
  as a duration is `unknown unit "B"` (was `unexpected characters`), and
  `"-ms"` is `unexpected characters` (was `no number`).
- Periods are unchanged: integer-only, so `"1e2d"` is an error, as in
  Lightbend. An invalid number part stays an error (`"1e3.5ms"`).

### Added — `Unmarshal` reads byte sizes into `hocon.ByteSize` ([xx.hocon#102](https://github.com/o3co/xx.hocon/issues/102))

- **A new named type `hocon.ByteSize` (`int64`) lets `Unmarshal` /
  `UnmarshalPath` read HOCON size-in-bytes values** such as `"512MiB"` or
  `64k`. Before, only `time.Duration` had unit support, so a byte size had to be
  stored as a bare number or read separately with `GetBytes`. It works as a
  field, a pointer, a slice element and a map value.
- The rules are exactly those of `GetBytes`: a bare number is bytes, a
  fractional count is truncated, unit names are case-sensitive, and a negative
  value is an error. A `null` leaves the field unchanged, as for every scalar
  in `Unmarshal` (the getters return an error on `null`). `GetBytes`,
  `GetBytesE`, `GetBytesOption` and `Unmarshal`
  now read through one internal reader, so the two paths cannot drift. A
  failure names the key path, like `Unmarshal`'s other errors
  (`hocon: field "limits": hocon: field "max-body": hocon: byte size must not be negative`).
- `GetBytes` still returns `int64`; nothing existing changes.
- `UnmarshalPath` errors now name the requested path
  (`hocon: path "server.max-body": …`). A scalar target has no field or key of
  its own to name, so the path was missing before. The wrapped error is kept
  (`%w`), so `errors.Is` / `errors.As` still match.

### Added — `GetPeriod` and `hocon.Period`, the HOCON period format (S20, [xx.hocon#102](https://github.com/o3co/xx.hocon/issues/102))

- **Period values (`"7d"`, `"2w"`, `"3mo"`, `"1y"`) can now be read**, at
  parity with rs.hocon's `get_period` and py.hocon's `get_period`.
  `GetPeriod` / `GetPeriodE` / `GetPeriodOption` return
  `hocon.Period{Years, Months, Days int}`, the counterpart of
  `java.time.Period`; apply it with `t.AddDate(p.Years, p.Months, p.Days)`.
- Units: `d` / `day` / `days`, `w` / `week` / `weeks` (folded into `Days`
  ×7), `m` / `mo` / `month` / `months`, `y` / `year` / `years`. A bare number is
  days. Unit names are case-sensitive, values are integer-only (`"7.5"` is an
  error) and bounded to int32 like Lightbend and the siblings, and negative
  values are allowed.
- `Unmarshal` / `UnmarshalPath` read a `hocon.Period` field (also as a
  pointer, slice element or map value) through the same reader as
  `GetPeriod`. A failure names the key path, like `Unmarshal`'s other errors.
  A `null` leaves the field unchanged, as for every scalar in `Unmarshal` (the
  getters return an error on `null`).
- The S20.1–S20.4 rows in `docs/spec-compliance.md` move from ➖ to ✅, and the
  `units-default` `up01`–`up05` conformance fixtures, skipped until now, are
  asserted. The spec-total compliance rate goes from 90.5% to 92.4%.

### Fixed — durations read through one reader, so the getters and `Unmarshal` give the same reason ([xx.hocon#102](https://github.com/o3co/xx.hocon/issues/102))

- `GetDuration` / `GetDurationE` / `GetDurationOption` and `Unmarshal` into
  `time.Duration` now share one internal reader, as byte sizes already did.
  Before, the same value failed differently on the two paths: `"5 lightyears"`
  gave `invalid duration: 5 lightyears` from a getter and only
  `unknown duration unit "lightyears"` (without the `hocon:` prefix) from
  `Unmarshal`.
- **Error messages change on both paths**, so that both carry the value and
  the reason:
  - A value that does not parse now reads
    `invalid duration: 5 lightyears (unknown unit "lightyears")`. The getters
    keep their `invalid duration: <value>` prefix and gain the reason in
    parentheses. `Unmarshal` used to return only the reason
    (`unknown duration unit "lightyears"`, `no number in duration "s"`,
    `unexpected characters in duration "1x2"`) and now returns the same
    message as the getters.
  - A value past `time.Duration` (E21) reads
    `duration overflows int64 nanoseconds: 200000d` on both paths.
  - `Unmarshal` adds the key path as usual
    (`hocon: field "timeout": hocon: invalid duration: …`).

### Fixed — `Unmarshal` no longer turns an unresolved substitution into `nil`

- On a config that still holds unresolved substitutions (a deferred parse, or
  `Resolve` with `AllowUnresolved`), whole-config `Unmarshal` into
  `map[string]any` or `any` silently decoded each unresolved value as `nil`
  (`a = [1, ${y}]` → `[1 <nil>]`, `b = ${z}` → `b: nil`), and into a typed
  field it failed with an internal type name (`*resolver.substPlaceholder`).
  Reading an unresolved value is now an error wrapping `ErrNotResolved` that
  names the key, as `UnmarshalPath` and the getters already did. Keys the
  target does not read are unaffected, so a struct over the resolved part of
  the config still decodes.

### Fixed — the error for an unregistered `include package(...)` no longer repeats itself

- It named the package twice and gave the blank-import hint twice. It now
  reads `package("github.com/acme/auth", "reference.conf"): not found in
  registry; ensure the providing package is imported with _
  "github.com/acme/auth" in your application`. The registry owns the hint (it
  alone knows the lookup missed); the resolver adds only the `package(...)`
  context.

### Documentation — doc audit fixes, and a section on configuration that stays inside its module

- **New README section, "Configuration that stays inside its module"**: each
  module ships its defaults with `include package(...)`, reads only its own
  subtree through its own struct, and leaves wiring to the application. A new
  "Package includes" subsection documents `RegisterPackage`, `//go:embed` and
  the blank-import pattern.
- **Fixed statements that were no longer true**: `1KB` (spelled `kB` since
  1.13.0), "Go 1.21" in README.ja (go.mod says 1.23; the docs test now checks
  README.ja too), the adapters "no tag pushed yet" text (tags start at
  `adapters/v1.11.0`), the rs.hocon crates.io link (`hocon-parser`), the
  Lightbend exclusion wording, JSON5 missing from the adapter lists, the
  include base directory in Security Considerations, and the S21.5 note.
- README.ja.md is brought level with README.md (library stance, deferred
  resolution, Performance, Comparison, Known Limitations, Security, py.hocon).
- CONTRIBUTING says to run `make testdata` after cloning; without it the
  conformance tests skip silently. GoDoc: every getter has a doc comment, and
  the Config, Resolve, FromMap and GetDurationE docs are corrected. The
  CHANGELOG gains link references for `[Unreleased]` and 1.1.0–1.13.0.

## [1.13.0] - 2026-08-19

### Behavior

- **BREAKING (spec fix, S9.2): CR and CRLF inside triple-quoted strings are
  now preserved verbatim** (`"""a<CRLF>b"""` → `"a\r\nb"`, was `"a\nb"`).
  The lexer normalized them to LF; the Lightbend reference preserves every
  character between the quotes (probe 2026-08-19) — the same S9.2 family as
  the leading-newline strip the sibling ports carried.
- `RenderHOCON` now quotes an `include` key: unquoted `include` at the start
  of a key is reserved by the parser (and rejected by Lightbend), so the bare
  form broke the E18 round-trip contract for configs containing that key.

- **BREAKING (spec fix, S21.2–S21.3): byte units now match the Lightbend
  reference exactly.** The kilo-decimal spelling is `kB` — the old `KB` key
  (which Lightbend rejects) is now an error, and the case-sensitive table
  gains the missing units: two-letter binary `Ki`–`Yi`, `PB`–`YB`,
  `PiB`–`YiB` (+ long forms) and single-letter `Z`/`z`/`Y`/`y`. Multipliers
  past int64 (ZB, YB, Zi, Yi) route through the float path, where any count
  ≥ 1 overflows exactly as it does in Lightbend (probe 2026-08-18). Part of
  the four-impl units audit.

- **BREAKING (spec fix, S13a.12): a substitution whose target lies inside the
  field being defined (`foo : ${foo.a}`) now resolves against the field's
  "below" value — the merge of the stack beneath the substitution — instead of
  the final tree.** The spec example `foo:{a:{c:1}}; foo:${foo.a}; foo:{a:2}`
  now yields `{a:2, c:1}` (was `{a:2}`, dropping `c`), and the two-layer form
  now resolves instead of erroring. A required prefix self-ref with nothing
  below at the navigated path errors as an unresolved substitution; an
  optional one vanishes transparently, leaving the below layer as the
  surviving prior (#79). Found by a cross-impl probe — all four sibling
  implementations shared the gap and the fixes land in lockstep.

- **BREAKING (spec fix, S8.2): `//` now starts a comment inside an unquoted
  run.** `foo = bar//baz` used to produce the value `"bar//baz"`; per
  HOCON.md L248 `//` begins a comment anywhere outside a quoted string, so it
  now produces `"bar"` with `//baz` discarded to end of line — matching
  ts.hocon and rs.hocon (#76). A single `/` is unaffected (`/etc/x` paths
  still parse), and quoted strings remain opaque (`"bar//baz"` keeps the
  slashes). A value that needs a literal `//` must be quoted.
- **BREAKING (spec fix, S1.1): invalid UTF-8 input is now a parse error.** A
  Go `string` is not language-guaranteed UTF-8, so arbitrary bytes reach the
  parser via `ParseString` and file reads; they were silently decoded with
  U+FFFD substitution, so `key = "a<0xff>b"` yielded `"a�b"` and the
  corruption surfaced arbitrarily far from the parse that admitted it.
  `parser.Parse` — the single boundary every document (top-level and include)
  funnels through — now rejects the input with a parse error carrying the
  line/col of the first invalid sequence (HOCON.md L117). A properly encoded
  U+FFFD literal still parses. A caller that relied on the substitution can
  sanitize up front with `strings.ToValidUTF8(input, "�")`. This aligns
  go.hocon with rs.hocon (valid UTF-8 by language guarantee); ts.hocon / 
  py.hocon receive pre-decoded strings at their I/O boundaries.

- **Env-var fallback for a relativized substitution now tries the full base
  before the bare one, matching `${X[]}` and the three sibling implementations.**
  A substitution written in an included file is relativized, so `${a.b}` inside a
  file mounted at `foo` has two candidate env-var names: `foo.a.b` (full) and
  `a.b` (bare). This resolver consulted the bare one first for `${X}` — the
  lookup sat inside the S14c.2 original-path block, which runs before the
  env-var stage at the bottom of `resolveSubst` — while `${X[]}` went through
  `resolveEnvList` and tried full first. The two forms therefore disagreed with
  each other, and the scalar form disagreed with ts.hocon / rs.hocon / py.hocon,
  which all try full first. The bare lookup now sits after the full one; config
  exhaustion (prefixed + original-path, S14c.2) is unchanged and still runs
  before either.

  Reaching a behavior difference requires both names to be set, and neither can
  be set from a shell — POSIX env-var names cannot contain a dot — so this is
  observable only through a programmatic `os.Setenv` with a dotted name. Pinned
  by `issue55_env_base_order_test.go`.

  Consulting the full base at all remains a deliberate divergence from Lightbend
  1.4.6, which consults only the bare one; it is documented as
  [xx.hocon E17](https://github.com/o3co/xx.hocon/blob/main/docs/extra-spec-conventions.md)
  ([xx.hocon#55](https://github.com/o3co/xx.hocon/issues/55)). Only the ordering
  changed here.

## [1.12.0] - 2026-07-31

Cross-impl release, coordinated to land at v1.12.0 across go.hocon / ts.hocon /
rs.hocon / py.hocon so the ecosystem stays on one version line.

**Minor, not patch, and one change is BREAKING in both directions**: the `.env`
adapter now runs the prefix filter before validation (a file that used to fail
may now load) and refuses a variable name containing whitespace or `#` (a file
that used to load may now fail). Both follow from a spec amendment made after a
cross-check found all four implementations behaving identically *by accident*
— see [xx.hocon#78](https://github.com/o3co/xx.hocon/issues/78).

The rest is adapter hardening: a silent U+FFFD substitution stopped, a
depth limit that the siblings had and this one did not, a YAML stream whose
first document was empty discarding the whole file, and error-message paths
pinned to one rendering across the four implementations.

The F-item spec these errors cite is now public at
[`xx.hocon/docs/format-ingestion-mapping.md`](https://github.com/o3co/xx.hocon/blob/main/docs/format-ingestion-mapping.md);
it previously lived in a private working scope, so every `(spec F0.5)`-style
citation pointed at a document the reader could not open.

Go modules take the version from the tag; there is no version file to bump.

### Changed — `.env`: the prefix filter runs first, and names are validated (F1.7)

**BREAKING both ways**: a line the prefix discards is no longer validated (so a
`.env` that used to fail may now load), and a name containing whitespace or `#`
is now refused (so one that used to load may now fail).

Three things, all pinned by an amended spec F1.7 after cross-checking found all
four implementations behaving identically by accident
([xx.hocon#78](https://github.com/o3co/xx.hocon/issues/78)):

- **The prefix filter moves ahead of validation.** The value was parsed before
  the filter and the path mapped after it, so one check landed on each side —
  `BAD=x # y` failed even when the caller only wanted `APP_*`, while
  `OTHER__=x` was never checked at all. `load`'s contract already said which
  way this goes ("entries outside the prefix are never inspected", the F1.1
  principle); the two functions disagreeing was the actual inconsistency.
- **`export` may be followed by spaces or tabs.** Matching the literal
  `export ` missed a tab, so `export<TAB>FOO=bar` became the variable
  `export<TAB>foo` — a key nothing would ever look up, produced silently. Space
  and tab specifically, matching what this dialect already trims on the value
  side; anything else leaves `export` part of the name, where the rule below
  refuses it. A name that merely begins with `export` is still a name.
- **A name containing whitespace or `#` is an error.** F1.7's rule for values —
  an error naming the fix rather than a guess about the author's intent —
  applies to names too; both characters mean the line was mis-parsed.
  `FOO BAR=baz` and `FOO#x=1` used to become the keys `foo bar` and `foo#x`.
  Deliberately narrower than a POSIX name grammar, which would reject
  `APP_FOO.BAR` — a name F1.2 documents as valid.

### Fixed — `adapters/jsonc`: an unpaired surrogate became U+FFFD, silently

**BREAKING** (input previously accepted is now refused).

`jsonc.Parse` on `{"a":"\\ud800"}` returned a config whose value was U+FFFD, with
no error: `encoding/json` substitutes the replacement character for an escape a
Go string cannot hold. The config held a character the document never contained
and nothing failed — the plausible-but-wrong output this spec ranks as the worst
failure mode ([xx.hocon#75](https://github.com/o3co/xx.hocon/issues/75)).

Now an error citing spec F3.5, which mirrors F2.8 for `.properties` — the
reasoning transfers verbatim, and neither stdlib decoder does this for us. The
check runs before the decode, because afterwards the evidence is gone. Valid
surrogate **pairs** still combine into the astral codepoint, and keys are checked
as well as values.

For the record on the other three: rs.hocon already refused (serde_json does),
py.hocon refuses as of its sibling change, and **ts.hocon deliberately accepts** —
a JavaScript string is UTF-16 like Java's and holds one natively, the same
S1.2.6-class divergence F2.8 already records.

### Fixed — `adapters`: a path in an error message is now a JSON string literal

A path segment holding control characters was quoted with `%q`, which spells
them as **Go** escapes: NUL came out as `\x00`, where py.hocon rendered the same
segment as `\u0000`. Three implementations rendered the same key three ways, and
the cross-language fixtures compare that text
([xx.hocon#76](https://github.com/o3co/xx.hocon/issues/76)).

Quoted segments are JSON string literals now — which is also HOCON's own
quoted-string syntax — pinned as spec F0.10. Two departures from `%q`, both
deliberate: NUL is `\u0000`, and **U+2028 / U+2029 are escaped** although JSON
permits them raw, because they are line separators to enough log viewers that a
key could otherwise break the message reporting it. Printable non-ASCII stays
itself (`é`, `İ`), U+FFFD included. A byte that is not valid UTF-8 renders as
`\xNN` — the one departure from JSON, because JSON cannot express such a byte,
and deliberately *not* `\ufffd`, which a key really holding U+FFFD would also
produce.

The package doc's remaining paste-into-a-getter claim is dropped rather than
narrowed further: measured, **no** implementation's path parser decodes escapes
inside a quoted segment, so this was never true for such a segment in any of
them. The guarantee that matters for an error message — two different paths
never render alike — is now pinned by a test.

### Fixed — `adapters`: a mapped path had no depth limit, where the siblings cap it at 64

**BREAKING** (a name mapping to more than 64 path segments is now refused).

`env.Load` and `properties.Parse` accepted a name that mapped to a path of any
depth, so the same environment mounted here and errored in ts.hocon, py.hocon
and rs.hocon, which all cap at 64
([#175](https://github.com/o3co/go.hocon/issues/175)).

Go is the implementation least troubled by the underlying problem, which is why
it was the one left without a limit: the other three added the cap while fixing
a crash — rs.hocon aborted the process, py.hocon raised `RecursionError` from a
1493-byte variable name — and there was no crash here, goroutine stacks growing
on demand. The limit is added anyway, at the same number, because the input that
produces the divergence is one long variable name and that is reachable for
anything bulk-mounting a container environment.

Document nesting is deliberately not capped: ts.hocon and py.hocon catch their
runtime's own recursion error, rs.hocon has to cap because a Rust stack overflow
aborts, and this parser needs neither — 50 000 levels parse without incident.

### Fixed — `adapters/yaml`: a leading empty document discarded the whole file

**BREAKING** (input previously accepted is now refused; quote or remove the
extra `---` if the file really is one document).

`yaml.Parse("---\n---\na: 1\n")` returned an empty config with no error, and so
did every `---`-prefixed stream whose first document holds nothing but comments
— the shape generated YAML takes once a header block is stripped. The F5.7
guard against multi-document streams never ran: goccy answers `io.EOF` for
these, and the adapter read that as "empty input" (F5.9). Every document was
dropped, which is a worse outcome than the silent loss of document 2..n that
F5.7 exists to prevent. `parser.ParseBytes` cannot see it either — it reports
one body-less document — so the count is now taken from the library's token
stream, which still carries both `---` markers and knows that a `---` inside a
block scalar or a quoted string is text ([#166](https://github.com/o3co/go.hocon/issues/166)).

A trailing `---` (`a: 1\n---\n`) is a second, empty document and is now refused
for the same reason; ts.hocon, rs.hocon and py.hocon already refused it, so
this closes a four-way parity gap rather than opening one. A directive line
(`%YAML 1.2`) still belongs to the document that follows it, and a malformed
document is still reported as malformed by the decoder rather than as a stream.

### Fixed — README stated four things that were no longer true

The README's factual claims had drifted release by release, with nothing
checking them. All four are corrected, and the ones that can be recomputed from
a source of truth in this repository are now pinned by `docs_test.go`, which
runs on every pull request and on `develop`. That is where the gate has to be
for a Go module: pushing the tag *is* the publish, so nothing at release time
can hold a stale README back — only refusing to merge it can.

- **The stated minimum Go version was wrong.** The README said "Requires Go
  1.21+" while `go.mod` has declared `go 1.23.0` since v1.8.0, so a user on
  1.21 or 1.22 got a toolchain error on `go get`. Now 1.23+, and pinned against
  the `go` directive.
- **"Stricter than Lightbend — S8.6 leading-hyphen rejection" described behavior
  retracted in v1.3.0.** `a = -foo`, `a = -`, and (since v1.9.0) `a.-foo = 1`
  all parse; the section told readers to quote values that need no quoting. The
  E8 amendment and its retraction are already recorded in the [1.3.0] and
  [1.9.0] sections, so the section is removed rather than rewritten.
- **The compliance rates were a 2026-05-13 snapshot** (71.8% / 80.2%) against
  the current 89.0% / 98.4%. They are now recomputed from the status glyphs in
  `docs/spec-compliance.md` by `TestDocs_ReadmeComplianceRates` and compared
  against the table, so the two cannot diverge again.
- **Both comparison tables were stale in the reader's favour and against the
  other project's.** gurkankaymak/hocon v1.3.0 has deferred resolution
  (`ParseStringUnresolved` + `WithFallback` + `Resolve`), `include required(...)`,
  object/array concatenation and type coercion — all four were marked ❌ or ⚠️.
  Our own row was stale too: YAML and TOML were ❌ although `adapters/` has
  shipped both since v1.10.0. Both tables now name the version they were
  verified against and carry the date.

### Fixed — the F-item spec citations pointed at a document readers cannot open

Six doc comments, the `adapters/` README and the fixture manifest cited
`docs/specs/format-ingestion-mapping.md`, which is not in this repository — it
lived in a private working scope. Adapter errors name items from it (`(spec
F0.5)`, `(spec F1.6)`), so anyone following a citation reached nothing. The
spec is now published at
[`xx.hocon/docs/format-ingestion-mapping.md`](https://github.com/o3co/xx.hocon/blob/main/docs/format-ingestion-mapping.md)
and every citation points there
([xx.hocon#81](https://github.com/o3co/xx.hocon/issues/81)). Error text is
unchanged; only the pointers move.

## [1.11.0] - 2026-07-26

### Added — `Config.RenderHOCON()`, a HOCON text emitter

- **A resolved config can now be rendered back to HOCON text**, the missing
  reverse of parsing. `RenderHOCON()` walks the value tree (objects, arrays,
  string / number / boolean / null scalars — exactly what `FromMap` and the
  format adapters produce) and returns idiomatic HOCON: root fields without
  enclosing braces, nested objects as `key { … }`, arrays newline-separated,
  two-space indent.
- The contract is **round-trip**, not byte formatting: parsing the output
  yields the same tree. A scalar is quoted whenever leaving it bare would
  re-parse as a different type (a string `"8080"` stays a string, `no` stays a
  string, an empty or space-padded value is quoted); a multi-line value is
  triple-quoted when that is lossless and escaped in double quotes otherwise.
  An unresolved placeholder is an error — substitutions have no textual round
  trip through a value tree.
- This is the core half of the reverse-conversion work tracked in
  [xx.hocon#74](https://github.com/o3co/xx.hocon/issues/74); hocon2's
  `xxx2hocon` commands build on it.

### Fixed

- **`adapters/` did not build for consumers**: `adapters/go.mod` still required
  core `v1.9.0`, which predates the `internal/properties` syntax-layer API the
  module uses. The dev-only `replace => ../` hid it inside this repo —
  consumers ignore a dependency's `replace`. To see it as a consumer did:
  `go get github.com/o3co/go.hocon/adapters` (the module has no tag of its own
  yet, so this resolves a pseudo-version off the default branch, which carried
  `require v1.9.0`) then build — `assignment mismatch: 2 variables but
  syntax.Parse returns 1 value`. The requirement now names `v1.10.0`, and CI
  builds the adapters module with the `replace` dropped against the published
  core, on every PR and again at release, so a stale require cannot ship.
- **`adapters/yaml` silently dropped a value when two keys resolved alike**:
  `1.0:` and `"1":`, `0x10:` and `"16":`, `~:` and `"null":`, `true:` and
  `True:`, `8:` and `0o10:` — each pair becomes one object key, and the loser
  vanished without an error. (goccy's own duplicate detection compares key
  text, so it catches `1:` against `"1":` and no further.) Per spec F5.3 this
  is now an error naming both spellings, their line numbers and the path. Keys
  a tag resolves to something other than a scalar are covered too: `!!timestamp
  2002-12-14` and the string `"2002-12-14 00:00:00 +0000 UTC"` are one key in
  the decoded map.
  The check runs on the document, since a decoded map has already discarded
  the evidence; merge keys are exempt, as `<<:` legitimately supplies a key the
  mapping then overrides.
- **`adapters/yaml.FromValue` resolved colliding key forms nondeterministically**:
  in an injected `map[any]any`, the int key `1` and the string key `"1"` both
  normalize to `"1"`, and whichever the randomized map iteration visited last
  won. Now an error naming both — and the message itself no longer depends on
  iteration order, since all key problems are collected and sorted before one
  is reported.
- **`adapters/env` reported a collision that was not there, and missed the
  distinction between two that were**: the collision index joined path
  segments with NUL, so `APP_A<NUL>B` (one segment, reachable through
  `Options.Environ`) collided with `APP_A__B` (two); and the message joined the
  path on `.` unconditionally, so a literal-dot key and a `__` path read
  identically. Segments are now length-prefixed, and the path is rendered as a
  HOCON path expression (`a.b`, `"foo.bar"`) — the format py.hocon and
  rs.hocon use.
- **`adapters/env` admitted undecodable environment entries** (spec F1.9(b)):
  a bulk mount asks for a whole namespace, but a variable in it whose name or
  value was not valid UTF-8 was mounted anyway, its raw bytes becoming a key no
  lookup could reach. Such an entry is now an error naming the variable — the
  value is never echoed, since that is where credentials live. The check runs
  **after** the prefix filter, so an undecodable variable the caller never
  asked for still cannot break an unrelated mount.
- **`adapters/env` folded case beyond ASCII** (spec F1.3): `strings.ToLower`
  turns `İ` (U+0130) into `i`, so `APP_İ` and `APP_I` collided here while
  Python, JS and Rust kept them apart. Only `A`–`Z` is folded now.
- **A leading UTF-8 BOM is stripped** by every adapter (spec F0.9). A BOM used
  to become part of the first key in YAML and Properties — `a: 1` yielded a key
  that `GetString("a")` could not find, the plausible-but-wrong outcome this
  project treats as worse than an error — and made JSONC and TOML fail with a
  message about a stray character. The core parser already ignored it.

### Changed

- **`adapters/jsonc` is stricter about what follows the top-level value**
  (spec F3.2). `{"a":1} }`, `{"a":1} ]`, `{"a":1} }}]]` and `{"a":1} } {"b":2}`
  used to parse, silently dropping everything past the first value: the check
  was `Decoder.More`, a one-token peek that reports false on a closing bracket.
  A document now holds exactly one value; whitespace and comments may follow
  it, nothing else. Rejection costs a token rather than a decode, so a large
  trailing payload is not materialized just to be discarded.
- **`adapters/jsonc` comments now separate tokens** (spec F3.2). A block comment
  was removed outright, so `1/*x*/2` became the single number `12`; it is now
  replaced by whitespace and the input is a syntax error. A `//` comment also
  ends at a lone CR, not only at LF — previously a CR-terminated comment
  swallowed the rest of the file.

## [1.10.0] - 2026-07-25

### Added — `adapters/`, a nested module for reading foreign config formats

- **`include`-adjacent formats owned by other programs can now be mounted as
  config**: `adapters/properties`, `adapters/env`, `adapters/jsonc`,
  `adapters/toml` and `adapters/yaml` each return a fully resolved `*Config` you place under your own
  document with `WithFallback`, so a `${...}` can reach into it. Ingestion is
  AST-level — a document is decoded and built into a value tree, never rendered
  to HOCON text — so there is no emitter and no escaping to get wrong.
- `adapters/` is a **module of its own**, so `github.com/o3co/go.hocon` still has
  zero dependencies: importing the parser pulls in nothing. Only
  `adapters/toml` brings a dependency (`pelletier/go-toml/v2`), and only for
  those who import it.
- `adapters/yaml` uses `goccy/go-yaml` rather than `gopkg.in/yaml.v3`, whose
  last release is 2022 and whose upstream is archived. It follows the YAML 1.2
  core schema, so the "Norway problem" does not arise: `no`, `yes`, `on` and
  `off` stay strings. A multi-document stream is refused rather than decoded,
  because decoding one returns the first document and drops the rest silently.
- Plain JSON needs no adapter, since HOCON is a JSON superset; a conformance
  test now proves that rather than leaving it asserted. Reading a single
  environment variable needs none either — that is what `${?VAR}` is for. The
  `env` package is for mounting a whole prefixed namespace as a subtree.
- Note for callers: parse the host document with
  `WithResolveSubstitutions(false)` before attaching the fallback. `ParseFile`
  resolves as it parses, so a `${...}` aimed at the foreign layer would fail
  before the fallback is ever attached.

### Fixed — `include "x.properties"` now accepts the whole of java.util.Properties syntax

- **Backslash continuations, escapes, and whitespace separators in an included
  `.properties` file were mishandled**, and a continued line was silently
  dropped. Lightbend hands an included properties file to
  `java.util.Properties`; this parser implemented roughly the "key=value with #
  comments" subset. Concretely, with `a = one\` continued by `two`, `b\:c = 2`,
  `d = x\ty`, `e = é` and `f value = 3`, every one of the five produced a
  wrong key or a wrong value — `{"a":"one\\","b\\":"c = 2","d":"x\\ty",
  "e":"\\u00e9","f value":"3"}` instead of `{"a":"onetwo","b:c":"2","d":"x\ty",
  "e":"é","f":"value = 3"}`.
- Now handled: `\` line continuation, the `\t \n \r \f \uXXXX` escapes
  (including surrogate pairs), escaped separators (`\:` `\=` `\ `) belonging to
  the key, whitespace alone as a separator, `\r\n` and bare `\r` line endings,
  and UTF-8 validation.
- **Behavior change**: trailing whitespace in a value is now **preserved**.
  Java skips whitespace before a value but never after it, so `key = value  `
  yields `"value  "`. The previous parser trimmed both ends.
- A malformed escape (an unpaired `\uXXXX` surrogate, a truncated one) is now a
  `ResolveError` naming the file, rather than silently mangled text. Go strings
  cannot hold an unpaired surrogate, which would otherwise become U+FFFD.
- The syntax layer is shared with `adapters/properties`, so the include path and
  the adapter cannot drift apart.

### Fixed — empty path elements and backticks rejected in key/value position (S11.7 + S8.1, [xx.hocon#68](https://github.com/o3co/xx.hocon/issues/68))

- **`a..b: 3`, `.a: 3`, `a...c: 4` and `a...c."": 4` now error instead of silently
  collapsing to `{"a":{"b":3}}` / `{"a":3}` / `{"a":{"c":4}}`.** HOCON.md L515-519 is
  explicit that an empty path element must always be quoted: `a."".b` is a valid
  three-element path, but `a..b` — and any path starting or ending with `.` — is
  invalid. `parseKey` split each unquoted key token on `.` and dropped every empty
  piece as "leading/trailing dot noise", so genuine empty elements vanished. It now
  routes through `splitKeySegments`, which drops only the two structural pieces (a
  leading empty when the path already has segments — the token's `.` is the separator
  after `"a"` / `a. ` — and a trailing empty, the continuation marker the post-loop
  `trailingDot` guard still polices) and rejects the rest. The substitution-path
  position was already correct (the lexer's `parseSubstBody` state machine rejects
  `${?a..b}` / `${?.a}` / `${?a.}`); only the key position diverged. Quoted empty
  elements (`a."".b`, `"".b`) and E13 path-whitespace forms (`a . b`, `a. .b`,
  `a b. c`) are unaffected. Pinned by `path-empty-segment/pe01–pe08`.
- **Backtick is now forbidden in unquoted strings**, so ``a = `t` ``, ``` `k` = 1 ```
  and ``a = x`y`` error. HOCON.md L245-247 lists `` ` `` in the forbidden set; every
  other member was already rejected, and `isUnquotedSubstChar` already excluded it
  inside `${...}` — only the `unquotedForbidden` set for ordinary unquoted strings
  leaked. A backtick inside a quoted (or triple-quoted) string remains ordinary
  content, and `(` / `)` stay out of the forbidden set per
  [xx.hocon#34](https://github.com/o3co/xx.hocon/issues/34). Pinned by
  `unquoted-forbidden/uf01–uf04`.
- Both groups are driven by `issue68_path_empty_segment_test.go`; `make testdata` now
  fetches the two new fixture directories.

### Fixed — whitespace-separated undefined optionals materialize the separator ([#158](https://github.com/o3co/go.hocon/issues/158))

- **`cf = ${?vv} ${?vv}` (all operands undefined, whitespace between) now yields
  `cf = " "` instead of dropping the field**, matching the reference
  implementation and the ts/rs/py siblings. Per HOCON.md §Substitutions an
  undefined `${?foo}` becomes an empty string inside a value concatenation with
  another string — the inter-token whitespace is that string. The spec's
  field-drop example (`foo : ${?bar}${?baz}`, no whitespace) still drops the
  field. Found by the harvested ecosystem corpus
  ([xx.hocon#66](https://github.com/o3co/xx.hocon/pull/66),
  `mikai233-hocon-rs/concat3.conf`). Pinned by
  `issue158_ws_only_optional_concat_test.go`.

## [1.9.0] - 2026-07-23

Cross-impl release coordinated to land at v1.9.0 across ts.hocon / go.hocon / rs.hocon / py.hocon. Covers the two same-day spec corrections from [xx.hocon#62](https://github.com/o3co/xx.hocon/pull/62) (S3.1 — empty document parses to `{}`) and [xx.hocon#64](https://github.com/o3co/xx.hocon/pull/64) (S3.5 — array-root document rejected with a type error). MINOR (not PATCH): go adds public API surface (`ResolveError.Cause` field + `Unwrap()` method — additive, enables `errors.Is`/`errors.As` traversal), and the error-taxonomy / empty-document behavior changes are consumer-observable. The tag is the version (no version file).

### Fixed — array-root document rejected with a type error (S3.5, [xx.hocon#64](https://github.com/o3co/xx.hocon/pull/64))

- **`ParseString("[1,2]")` now returns `*ConfigError` ("document has type array rather
  than object at file root", HOCON.md L989-991, with origin + bracket position) instead
  of a `*ParseError` "expected key".** An array-root document is syntactically valid
  HOCON; the reference implementation parses it and rejects at the Config boundary
  (`Parseable.forceParsedToObject`, `ConfigException.WrongType`). `parseRoot` now
  parses the array fully — malformed arrays (`[1,2`) and trailing content remain
  `*ParseError`s — and returns the `parser.ErrArrayAtRoot` sentinel, mapped to
  `ConfigError` at the public boundary. Include paths (file + package) raise
  `*ResolveError` "included file has array at file root … (HOCON.md L993-994)" naming
  the included source, improving the S14b.1 diagnostic. The package-content error
  wrapper now preserves the cause chain (`ResolveError.Cause`), so `errors.Is` works
  through package parse errors. Net behavior is unchanged (array-root documents still
  error) — only the error class, layer, and message change. Pinned by
  `s3_5_array_root_test.go` (xx.hocon `array-root/ar01–ar03` `.error` sidecars).

### Fixed — empty document parses to `{}` (S3.1 corrected, [xx.hocon#62](https://github.com/o3co/xx.hocon/pull/62))

- **`ParseString("")` (and whitespace-only / comment-only / BOM-only input) returns an
  empty `Config` instead of erroring.** The S3.1 checklist item "Empty file is invalid
  (HOCON.md L130)" misread the L130-132 *JSON baseline* as HOCON-normative; the
  L134-136 brace-omission relaxation parses any document not beginning with `[` or `{`
  as if enclosed in `{}` — an empty document is therefore the empty object. Confirmed
  by the reference implementation (Lightbend's `"Empty document"` error is
  `ConfigSyntax.JSON`-only; `ConfigFactory.parseString("")` is a valid empty config in
  its own test suite). Restores pre-guard behavior — the cluster 3h `parseRoot` reject
  was a regression. The rule now applies uniformly: top-level parse, file includes
  (the former #105 `isEmptyOrCommentOnlyHocon` carve-out is removed — the parser
  handles it naturally), and package includes (whitespace-only / comment-only
  registered content now contributes `{}` like zero-byte content — the zero-byte-only
  special-case is gone). Pure loosening — no previously-valid input changes meaning;
  previously-rejected empty documents now succeed. Pinned by
  `TestS3_1_EmptyFile_ParsesToEmptyObject` (ef01–ef06 `{}` sidecars now normative),
  `TestSpec_S3_1_EmptyDocumentParsesToEmptyObject`,
  `TestIssue105_TopLevelEmptyParsesToEmptyObject`, and
  `TestPackageLookupWhitespaceOnlyContentSucceeds`.

## [1.8.0] - 2026-06-16

### Added

- `Config.UnmarshalPath(path string, v any) error` — unmarshal the value at a
  path into `v`, accepting **any** node (object, array, or scalar), e.g.
  `UnmarshalPath("servers", &[]Server{})`. Unlike `GetConfig(path).Unmarshal`
  (objects only) it returns an error (matching `Unmarshal`'s idiom, not the
  panicking getters): missing path, an unresolved substitution at/under `path`
  (the error wraps `ErrNotResolved`, detectable via `errors.Is`), or an
  unmarshal failure.
- `Unmarshal` / `UnmarshalPath` now support `any` (`interface{}`) targets,
  decoding a node into the natural Go value (`map[string]any` / `[]any` /
  `string` / `int64` for integer-shaped numbers or `float64` otherwise / `bool`
  / `nil`).

### Changed

- Integer unmarshalling is now consistent with the typed getters and with
  rs.hocon: a whole-number float/exponent (including quoted, e.g. `"1e3"`,
  `1.0`) coerces, but a **non-whole** float such as `1.5` is now **rejected**
  instead of silently truncated to `1`, and integer targets are overflow-checked
  (`int8`/`int16`/`int32` no longer silently wrap).
- A numeric-keyed object (`{ "0" = …, "1" = … }`) now unmarshals into a slice
  target, matching the typed slice getters and rs.hocon sequence deserialization.

Value introspection in Go remains served by the existing typed getters
(`GetString` / `GetInt64` / …); rs.hocon's `HoconValue` accessors have no Go
equivalent by design (Go exposes no public value handle).

### Fixed — integer coercion precision hole for float-like literals ≥ 2^52 ([xx.hocon#56](https://github.com/o3co/xx.hocon/issues/56))

- **Float-like integer unmarshalling now derives wholeness and the integer value
  from the raw decimal text instead of an intermediate `float64`.** The previous
  `f != math.Trunc(f)` check was unsound at high magnitudes: above 2^52 a
  `float64` cannot represent fractional parts, so a non-whole literal like
  `9007199254740992.5` rounded to a whole `float64` and was wrongly accepted, and
  a would-be-whole literal like `9007199254740993.0` rounded to the wrong integer
  (silent off-by-one). The text-based `wholeFloatToInt64` helper rejects genuinely
  non-whole values at any magnitude and yields the exact integer for whole ones
  (including `int64` boundaries and large whole literals such as `1e16`), with a
  guard so a huge exponent cannot trigger an unbounded allocation. Byte-identical
  to rs.hocon's `whole_float_to_i64`. ts.hocon is unaffected (no integer
  coercion). Pinned by `issue56_i64_coercion_test.go`.

## [1.7.1] - 2026-06-14

Cross-impl coordinated patch release (v1.7.1 across go.hocon / ts.hocon / rs.hocon). **No functional changes in go.hocon.** The substantive change in this patch is rs.hocon's false-positive `circular substitution` fix ([rs.hocon#136](https://github.com/o3co/rs.hocon/pull/136)); go.hocon already resolves the same self-ref-below-merge shapes as of v1.7.0 (its [#135](https://github.com/o3co/go.hocon/pull/135) defer-substitution-resolution work), so this release carries no go-side change and exists for cross-impl version parity (precedent: v1.7.0's coordinated sync). A cross-impl audit added [#148](https://github.com/o3co/go.hocon/pull/148) — test-only regression pins for that resolved behavior ([#147](https://github.com/o3co/go.hocon/issues/147)). No public API changes; safe drop-in upgrade from v1.7.0.

## [1.7.0] - 2026-05-30

Cross-impl release coordinated to land at v1.7.0 across go.hocon / ts.hocon / rs.hocon. Drives the version bump: a new public-API surface — the error-returning `(T, error)` accessor family `GetXxxE` ([#142](https://github.com/o3co/go.hocon/issues/142)) — that completes the accessor triad alongside the existing panic-getters and Option-getters, bringing go.hocon's surface in line with rs.hocon's `Result`-primary API. Also closes the last open item of the go.hocon#131–#135 audit ([#135](https://github.com/o3co/go.hocon/issues/135) — defer substitution resolution across includes, the Critical Lightbend-parity fix in the #128 family) and the cross-impl leading-zero JSON-render validity fix ([xx.hocon#50](https://github.com/o3co/xx.hocon/issues/50)) shipped byte-aligned with ts.hocon v1.7.0. No breaking changes; safe drop-in upgrade from v1.6.1.

### Added — error-returning `(T, error)` accessor family ([#142](https://github.com/o3co/go.hocon/issues/142))

- **New `GetXxxE` accessors** complete the triad alongside the existing panic-getters (`GetXxx`) and Option-getters (`GetXxxOption`), mirroring rs.hocon's `Result`-primary API (`get_string -> Result<String, ConfigError>`) and giving Go's `(T, error)` idiom for surfacing expected config-shape failures (previously only panic or lossy None were available). Members: `GetStringE`, `GetInt64E`, `GetIntE`, `GetFloat64E`, `GetFloat32E`, `GetBoolE`, `GetDurationE`, `GetBytesE`, `GetStringSliceE`, `GetInt64SliceE`, `GetIntSliceE`, `GetConfigE`, `GetConfigSliceE` (the full panic-getter set). Returns `*ConfigError` on missing path / non-scalar (or non-array / non-object for the matching variants) / null / type-conversion failure / unresolved placeholder; the unresolved-placeholder error wraps `ErrNotResolved` so callers can `errors.Is(err, hocon.ErrNotResolved)` (matching the existing panic-getter contract via `errors.As` on the recovered `*ConfigError`). The implementation is additive — existing panic-getters and Option-getters are unchanged — and shares three private helpers (`lookupE` / `getScalarE` / `getArrayE`) for the lookup-and-convert core. S15 numeric-object→array conversion applies on the slice E-accessors identically to the existing `GetXxxSlice` / `GetXxxSliceOption` contract. Pinned by `config_e_test.go` (100% coverage of `config_e.go`).

### Fixed — defer substitution resolution across includes ([#135](https://github.com/o3co/go.hocon/issues/135))

- **Substitutions in an included file now resolve against the fully-merged document, not the include-local scope** (Lightbend parity; the last open item of the go.hocon#131–#135 audit, in the #128 family). `include "common" (base = 11; computed = ${base}); include "override" (base = 17); value = ${computed}` now yields `base=17, computed=17, value=17` — previously `computed` froze to `11` because the include child resolved in isolation before `override`'s `base` merged. go.hocon now follows the deferred model rs.hocon / ts.hocon already use: `parseAndResolve` builds the included file into an **unresolved** tree, the parent merges it unresolved, and substitutions resolve once over the merged tree. The bespoke include-merge is kept (not routed through `MergeUnresolved`, which carries `WithFallback`-only composition-barrier semantics) and adapted for unresolved children. Three interactions were re-established for the deferred model: the `resolveSubst` delayed-merge is no longer gated to single-segment paths, so a relativized `${foo.a}` sees the same `ConfigDelayedMergeObject` a top-level `${a}` would (test09/test10 conformance); cross-include `+=` accumulation (#134) is stitched via `rehydrateSentinel(inclPrior, foldedExisting)` instead of the eager-model sentinel-in-value trick; `deepMerge` + `setPath` carry the self-ref prior for nested-object `+=` chains (`selfRefFullKey`). Pinned by `internal/resolver/issue135_deferred_include_test.go`; go/rs/ts agree on the repro. This supersedes the "#135 stays deferred" note in v1.6.0/v1.6.1.

### Fixed — leading-zero numeric values render as valid canonical JSON ([xx.hocon#50](https://github.com/o3co/xx.hocon/issues/50))

- **Leading-zero numeric *value* literals now render as canonical JSON numbers** (Lightbend / rs.hocon parity). The differential adapter (`RenderJSONForTest`) emitted numeric-value lexemes verbatim, so `b = 023` / `c = 08.53` produced `{"b":023,"c":08.53}` — not valid JSON, and divergent from Lightbend/rs (which emit `23` / `8.53`). `writeValJSON` now strips redundant leading zeros from the integer part of a number lexeme before emitting (`023`→`23`, `-08.53`→`-8.53`, `007`→`7`; `0`, `0.5`, `1.0` unchanged), matching the xx.hocon `lzv01` cross-impl fixture and the existing `us13` (`{"a":1}`). Render-only: `GetString`/concat still return the verbatim source lexeme (S10.11), so `GetString("023")`→`"023"` and `GetInt64("023")`→`23` are unchanged. The broader numeric-canonical family (exponent `1e3`→`1000.0`, trailing-zero `1.50`→`1.5`, `-0`→`0`) is a separate, untested convergence tracked as a follow-up. Pinned by `TestRenderJSONForTest_LeadingZeroNumberCanonicalized`.

## [1.6.1] - 2026-05-29

Bugfix release: S13b.2 `+=` accumulation across includes ([#134](https://github.com/o3co/go.hocon/issues/134)) — the follow-up deferred from v1.6.0 — plus an `Unmarshal`-into-map explicit-null preservation fix ([#131](https://github.com/o3co/go.hocon/issues/131)) from the go.hocon#131–#135 audit. No public API changes; safe drop-in upgrade from v1.6.0. (The remaining go-only audit item — [#135](https://github.com/o3co/go.hocon/issues/135), defer substitution resolution across includes — is a Critical include-child eager-vs-deferred resolution change in the same family as #128 and stays deferred to a follow-up.)

### Fixed — S13b.2 `+=` accumulation across includes ([#134](https://github.com/o3co/go.hocon/issues/134))

- **Repeated `+=` array appends across included files now accumulate in document order**, matching Lightbend's treat-includes-as-textual-inlining semantics (HOCON.md L732, `a += b` ≡ `a = ${?a} [b]`). `include "first" (items += "a"); include "second" (items += "b"); items += "main"` now yields `["a", "b", "main"]` instead of dropping earlier includes' elements. `+=` was an eager lookup-and-append that snapshotted the existing array in each included file's isolated scope, so the cross-include merge overwrote it. The fix desugars `+=` to the fully-qualified `${?key} [value]` self-ref concat at resolve time (`FieldNode.AppendToConcat`), so it flows through the chained-self-ref machinery (#118/#120). Optional self-refs with no in-child prior are now preserved as `knownAbsent` sentinels in an include child (rather than dropped to absent), and the include-merge / `deepMerge` rehydrate those sentinels against the parent's pre-merge value (`rehydrateSentinel`) — splicing the included chain onto the accumulated value across the boundary. Reset semantics (an explicit `k = [...]` before a `k +=`, in an included file or the parent) leave no sentinel and so correctly overwrite. Pinned by 12 tests in `internal/resolver/s13b2_plus_equals_include_test.go`, including within-file `+=` chains inside a later include merged onto a non-empty destination, multi-write includes, nested-path, and prefix-mounted includes.
- **Deferred `WithFallback` + `+=` no longer stack-overflows** (multi-agent-review, cross-impl with ts.hocon / rs.hocon). After the desugar, a fallback's `+=` value is a `${?k} [...]` self-ref concat; `MergeUnresolved` recorded it as the receiver's prior unfolded, so the receiver's `${?k}` followed a prior still containing `${?k}` → infinite recursion. `MergeUnresolved` now folds the displaced fallback value self-ref-free (`foldOrSkipPrior`) before recording it, so `ParseStringWithOptions("items += \"r\"", deferred).WithFallback(ParseStringWithOptions("items += \"f\"", deferred)).Resolve(...)` yields `["f","r"]`. Pinned by `TestS13b2_DeferredWithFallbackPlusEqualsAccumulates`.
- **Incidental fix from the desugar: `key += [array]` now nests the RHS instead of flattening it.** Because `a += b` ≡ `a = ${?a} [b]`, an array RHS is appended as a single element: `a = [1, 2]; a += [3]` now yields `[1, 2, [3]]` (spec-correct, matching ts.hocon / rs.hocon), where the old eager append spread the RHS array's elements to produce `[1, 2, 3]`. A bare scalar RHS (`a += 3`) is unchanged. Pinned by `TestResolver_ObjectPlusEqualsAppendsArray`.

### Fixed — explicit null fallback keys dropped by `Unmarshal` into a map ([#131](https://github.com/o3co/go.hocon/issues/131))

- **Explicit `null` values contributed by a fallback config now survive `Unmarshal` into a `map[string]any`** (Lightbend parity). Given `config.WithFallback(config.GetConfig("variables"))` where `variables` carries `value = null`, the resolved root correctly held a top-level `value = null` — `MergeUnresolved`, the resolver, and `renderJSON` all preserved it — but `Unmarshal` into a `map[string]any` dropped the key. The defect was `Unmarshal`-only: for an interface-valued map, `valToAny` returns an untyped Go `nil`, `reflect.ValueOf(nil)` is an *invalid* `reflect.Value`, and `SetMapIndex` with an invalid value *deletes* the entry instead of storing key→nil. Nested nulls were unaffected because `valToAny` builds nested maps via plain `m[k] = nil` assignment. The fix stores a typed zero of the map's element type for nils, so explicit nulls remain visible keys. Pinned by `TestIssue131_NullFallbackPreservedInUnmarshalMap` + `TestIssue131_PlainNullKeyPreservedInUnmarshalMap`.

## [1.6.0] - 2026-05-28

Cross-impl release coordinated to land at v1.6.0 across go.hocon / ts.hocon / rs.hocon. Two string-concat spec fixes from the go.hocon#131–#135 audit, plus an incidental S10.15 spec-compliance fix that fell out of the #132 refactor. No public API changes; safe drop-in upgrade from v1.5.3. (go.hocon#134 — `+=` accumulation across includes — and the go-only #131 / #135 are deferred to follow-ups: #134 needs the multi-agent-review treatment the chained-self-ref machinery already required, and #135 is a Critical include-child eager-vs-deferred resolution change in the same family as #128.)

### Fixed — S10.5 inner whitespace in value concatenation ([#132](https://github.com/o3co/go.hocon/issues/132))

- **Literal whitespace runs between simple values in a string concatenation are now preserved verbatim** (HOCON.md §String value concatenation L332). `parseValue` inserted a single hardcoded `" "` separator between concat pieces, collapsing every multi-space run to one space (`foo   bar` → `"foo bar"`, and `"left"  ${?UNSET}  "right"` → `"left  right"` instead of Lightbend's `"left    right"`). The fix carries the literal `Token.PrecedingWhitespace` run (the lexer field E13 added for key-position whitespace) into the value-position separator. To keep separator identity while preserving the literal run, `ScalarNode` / `ScalarVal` gain a `Separator bool` flag and `isSeparator` now reads the flag instead of detecting a single-space `Raw`. Single-space concatenations are unchanged. Pinned by `TestS10_5_ValueConcatWhitespace` + `TestS10_5_UndefinedOptionalKeepsBothRuns`.

### Fixed — S10.11 numeric lexeme preserved for stringification ([#133](https://github.com/o3co/go.hocon/issues/133))

- **Numbers now stringify "as written in the source file" when concatenated** (HOCON.md L366). `parseSingleValue` canonicalized integer lexemes via `strconv.FormatInt` (`05` → `"5"`, and `00_example` — lexed as `TokenInt("00")` + unquoted `_example` — → `"0_example"`), losing the source spelling. `version = ${major}.${minor}` with `minor = 05` produced `"26.5"` instead of `"26.05"`. The `ScalarNode.Raw` now retains the source lexeme; the numeric accessors (`GetInt64` etc. re-parse `Raw` via `strconv.ParseInt`) still drop leading zeros / negative-zero sign for the standalone value, so this refines — not reverses — the earlier E8/F3 canonicalization. The two E8 unit tests + the octal-like `GetString` test are updated to assert lexeme preservation plus a semantic-accessor check. Pinned by `TestS10_11_NumericLexemePreserved` + `TestS10_11_NumericPrefixUnquotedKeepsLexeme`.

### Fixed — S10.15 quoted whitespace between array substitutions now errors ([#83](https://github.com/o3co/go.hocon/issues/83))

- **`${a} " " ${b}` (a quoted whitespace string between two array substitutions) now raises the spec-required type error** (HOCON.md L442) instead of silently merging the arrays. This fell out of the #132 refactor: the old `isSeparator` matched on `Raw == " "`, which also classified a *quoted* `" "` as a parser separator and stripped it (merging `[1]` and `[2]` into `[1,2]`). With the explicit `Separator` flag, a quoted `" "` correctly carries `Separator=false` and is not stripped, so the array + string + array concat raises the S10.13 type error. The `_Pin` test documenting the merged-array bug was removed and the `_Spec` test un-skipped.

## [1.5.3] - 2026-05-26

Bugfix release: include-child env-with-default fallback ([#128](https://github.com/o3co/go.hocon/issues/128)), E6 cross-source list-suffix env-fallback ordering ([xx.hocon#22](https://github.com/o3co/xx.hocon/issues/22) + S13c.5), C3 cluster 3h cross-impl resolver bugs ([xx.hocon#27](https://github.com/o3co/xx.hocon/issues/27) — sr15 / sr13), and E13 key-position parsing alignment ([xx.hocon#42](https://github.com/o3co/xx.hocon/issues/42)). No public API changes; safe drop-in upgrade from v1.5.2.

### Fixed — include-child env-with-default fallback ([#128](https://github.com/o3co/go.hocon/issues/128))

- **`key = "default"; key = ${?ENV_VAR}` no longer erases the prior default when reached through an include and `ENV_VAR` is unset** ([#128](https://github.com/o3co/go.hocon/issues/128)). The canonical Lightbend reference.conf idiom — shipped via every per-package `reference.conf` and used by every consumer of `include package(...)` (E11) for HOCON-native config decentralization — was structurally broken in v1.4.1–v1.5.2: env unset → field vanishes (silent regression vs. Lightbend semantics where the prior duplicate-key assignment must be retained). Direct-parse path was unaffected — only the through-include path. Root cause: `resolveSubstitutions` constructed a fresh `result` object and copied `obj.values[k]` forward but dropped `obj.priorValues`; the include-child's lenient-pass placeholder then reached the parent's strict pass with an empty priorValues map, so the optional-`nil` return path dropped the field instead of falling back to the prior. Fix preserves `obj.priorValues` into `result.priorValues` at the top of `resolveSubstitutions`, scoped to `inIncludeChild` so already-resolved top-level Configs don't carry stale priorValues into later `WithFallback` composition (Codex review on PR [#129](https://github.com/o3co/go.hocon/pull/129)). Cross-impl regression coverage landed on ts.hocon (PR [#138](https://github.com/o3co/ts.hocon/pull/138)) and rs.hocon (PR [#126](https://github.com/o3co/rs.hocon/pull/126)) — both unaffected (single-pass substitution resolver over a merge-time-populated `priorValues`); these PRs pin that invariant so a future refactor to a multi-pass shape cannot silently regress to go.hocon's pre-fix shape.

### Fixed — E6 cross-source list-suffix env-fallback ordering ([xx.hocon#22](https://github.com/o3co/xx.hocon/issues/22))

- **`${X[]}` in an included file now resolves against the parent config tree before falling through to env-var list expansion** ([xx.hocon#22](https://github.com/o3co/xx.hocon/issues/22)). Per Lightbend 1.4.6 `ResolveSource.java:100-130`, config exhaustion (prefixed lookup + original-path S14c.2 fallback) runs BEFORE any env-var fallback including listSuffix expansion. Reorder in `resolveSubst`: (1) prefixed config lookup, (2) original-path config fallback (S14c.2 — moved BEFORE listSuffix), (3) listSuffix env-var list expansion, (4) scalar env fallback. Adds `TestLightbend_Test03_S14c2SubtreeFallback` (test03.conf cross-source) and the ev12c-include-config-defined-wins fixture to the S13c success suite.
- **S13c.5 invariant preserved across the reorder**: the new original-path scalar env lookup (S14c.2 step) is gated on `!listSuffix` so a host env `X=scalar` (without `X_0`) cannot return a `ScalarVal` for `${X[]}` substitutions — all env access for listSuffix is delegated exclusively to `resolveEnvList`. Pinned by `TestResolver_IncludeListSuffixNoScalarFallbackCrossSource` (Codex P2 review on PR [#127](https://github.com/o3co/go.hocon/pull/127)).

### Fixed — C3 cluster 3h cross-impl resolver bugs ([xx.hocon#27](https://github.com/o3co/xx.hocon/issues/27) E14)

- **sr15 — "drop first concat" universal cross-impl resolver bug** ([xx.hocon#27](https://github.com/o3co/xx.hocon/issues/27)). Optional self-references with no prior value at save time previously caused the prior-save to be skipped, so the first concat in chains like `a = ${?a} [...]; a = ${?a} [...]` dropped its element. Fix introduces an internal `knownAbsent` sentinel in `foldselfref.go`: optional no-prior self-refs fold to the sentinel instead of skipping the prior-save. The sentinel resolves to undefined in `resolveSubst` and is ignored by pointer-identity self-ref detection. Container-aware via `containsKnownAbsentSentinel` / `rehydrateSentinel` extended to recurse into `ArrayVal.Elements` + `ObjectVal` field values (sentinels can be embedded via `foldOptionalSelfRefAbsent`). Array rehydration uses single-element insertion (not splice-flatten) per HOCON spec — Lightbend immediate-resolve equivalence verified via probe. (sr12, sr14, sr16 already passed pre-fix via the existing pointer-identity `containsSubstByIdentity` mechanism.)
- **sr13 — nested prior-lookup regression from the sr15 fix**. The sr15 fix exposed a nested re-entrant path in `resolveSubst` where nested-scope prior lookup was lost. Both prior-lookup paths (re-entrant and pointer-identity self-ref) now route through a shared `findPrior(...)` helper, restoring the nested lookup. Pinned by `TestS13a13_NestedPriorDoesNotCollideWithTopLevel` plus 45 new unit tests in `internal/resolver/foldselfref_test.go`.

### Changed — E13 key-position parsing (xx.hocon [#42](https://github.com/o3co/xx.hocon/issues/42))

- **S8.6 is no longer enforced on key path segments** — `foo -bar = 1`, `foo.-bar = 1`, `-foo bar = 1`, `foo -1bar = 1` etc. now parse verbatim per Lightbend 1.4.3. The HOCON.md L270-276 "begin with `-` requires digit" rule is a value-position lexer-disambiguation rule (governed by E8 in [xx.hocon extra-spec-conventions](https://github.com/o3co/xx.hocon/blob/main/docs/extra-spec-conventions.md)); key-position is governed by path-element parsing rules where Lightbend takes characters verbatim. Pinned by 8 new fixtures (`key-hyphen-position/kh01–kh08`) in xx.hocon main. Pure loosening — no previously-valid input is now rejected. `validateKeySegment` removed from `internal/parser/parser.go` along with its two call sites.
- **Path-expression whitespace adjacent to dots is preserved verbatim** — `a b. c = 1` → `{"a b":{" c":1}}` (leading space on `" c"` preserved); `a b.\tc = 1` → `{"a b":{"\tc":1}}` (HOCON_WS tab uniformly preserved); `a .b = 1` → `{"a ":{"b":1}}` (trailing space on `"a "` preserved). Per Lightbend's char-by-char path parsing. Pinned by 6 new fixtures (`path-expr-whitespace/pw01–pw05, pw07`) + 1 error fixture (`pw06: a b. = 1` → BadPath). See [xx.hocon E13](https://github.com/o3co/xx.hocon/blob/main/docs/extra-spec-conventions.md#e13).
- **Behavior change — key string normalisation no longer fires for path-WS-adjacent-to-dot inputs**. Inputs like `a .b = X` previously produced path `["a", "b"]`; now produce `["a ", "b"]`. Tab between key tokens is now preserved (was normalised to single ASCII space) — `a\tb = 1` now yields key `["a\tb"]` instead of `["a b"]`. Narrow set of affected inputs.
- **Bundled fix — trailing-dot key paths now consistently reject**. `foo. = 1`, `a.b. = 1`, `a b. = 1`, `a. . = 1` now return parse error ("path has a trailing period — empty key segment not allowed"). Pre-E13 these silently parsed to the prefix segments. Aligned with Lightbend BadPath and E13 boundary fixture `pw06`. Leading-dot (`.foo = 1`) and double-dot (`a..b = 1`) in key paths are NOT addressed in this PR (pre-existing silent-accept gap, no xx.hocon fixture yet — tracked as a follow-up).
- **Bundled fix — dot-WS-dot in key paths produces a WS segment per Lightbend**. `a. .b = 1` now yields `["a", " ", "b"]` (`{"a":{" ":{"b":1}}}`); `a b. .c = 1` yields `["a b", " ", "c"]`. Cross-impl convergent fix with rs.hocon (where Codex multi-agent-review caught the original gap) and ts.hocon.

#### Implementation

- **Lexer** (`internal/lexer/lexer.go`): adds `Token.PrecedingWhitespace string` field (literal whitespace chars consumed since the previous token, accumulated in `Lexer.skippedWhitespace`). Token type lives in `internal/lexer/` (non-public per Go internal/ convention) so no source-break concern.
- **Parser** (`internal/parser/parser.go::parseKey`):
  - Removes `validateKeySegment` function and its two call sites (initial-split path and numeric-concat-resplit path).
  - Replaces literal `" "` joiner in space-concat path with the token's `PrecedingWhitespace`.
  - Adds `postDotPrefix` state for post-trailing-dot WS handling, with dot-WS-dot branch promoting the WS to its own segment.
  - Leading-dot branch now sets `spaceConcat=true` when the dot-leading token has `PrecedingSpace` (so WS-before-dot becomes trailing on prev segment in the next iteration).
  - Adds post-loop guard: trailing-dot at end of key path returns parse error.

#### Fixed (Copilot review on PR #125)

- **Trailing-dot guard now fires for all input shapes** (Copilot G1). Previously the trailing-dot continuation `continue`d unconditionally without checking that the next token could start a key segment, allowing `=` / `:` / `{` / newline / EOF to be silently absorbed as a key segment so the post-loop `trailingDot` guard never fired. Inputs like `foo. = 1` errored later with the misleading "expected ':', '=' or '{' after key" message instead of the correct "trailing period" BadPath. Fix: switch on `p.current.Type` before continue and break out when the next token is not key-eligible. Pinned by `TestE13_TrailingDot_TriggersBadPath_NotConsumeSeparator` (6 cases: `foo. = 1`, `a. = 1`, `a. = "x"`, `a. {b=2}`, `a.b. = 1`, `a. \n`).
- **`PrecedingSpace` / `PrecedingWhitespace` doc accuracy** (Copilot G2). Doc previously claimed `PrecedingSpace` becomes true for "whitespace OR a comment", but `skipWhitespaceAndComments` only sets `skippedSpace` on the HOCON_WS branch — comments alone never set it. Updated the doc to match the impl (`PrecedingSpace ⇔ PrecedingWhitespace != ""` in current grammar) and noted what a future grammar change introducing an inline comment would need to adjust.

## [1.5.2] - 2026-05-23

Bugfix release: value-interior self-referential substitution ([#120](https://github.com/o3co/go.hocon/issues/120)) — follow-up to v1.5.1's #118 chain fix. No public API changes; safe drop-in upgrade from v1.5.1. Cross-impl with rs.hocon v1.5.1 and ts.hocon v1.5.1 (which combine #118-equivalent and #120-equivalent fixes in a single release; see [rs.hocon#119](https://github.com/o3co/rs.hocon/issues/119) and [ts.hocon#131](https://github.com/o3co/ts.hocon/issues/131)).

### Fixed — value-interior self-referential substitution

- **Self-references embedded inside array elements or object field values no longer crash / error** ([#120](https://github.com/o3co/go.hocon/issues/120)). Patterns like `a = [${a}, "x"]` repeated, `a = [${a}]` repeated, `o = { history = ${o}, v = N }` (even at chain length 2), the nested-path variant (`r.s = {...}; r.s = { history = ${r.s}, ... }`), and the include-merge variant (parent `o = {v=1}`, included `o = { history = ${o}, v = 2 }`) were not covered by the v1.5.1 #118 fix because `foldSelfRef`'s walker only traversed `substPlaceholder` / `concatPlaceholder` trees AND the prior-save trigger at three sites was gated on `!merged`, silently skipping the object-deep-merge case where the merged value retained `${key}` but no prior was recorded. The walker is now extended to recurse through `ArrayVal.Elements` and `ObjectVal` field values; `resolveSubst`'s self-ref detection is extended via a new `containsSubstByIdentity` helper to recognise the resolved placeholder when it appears as an array element or object field value (pointer-identity, same criterion the existing concat case used); and the prior-save trigger is removed at all three duplicate-key save sites — top-level `resolveObject` direct assignment, `setPath` nested-path assignment, and include-merge object-merge — so the save fires regardless of whether the new value is deep-merged with the existing. The existing fold-or-skip logic handles the chain invariant (induction: every saved prior is self-ref-free). Surfaced during v1.5.1 cross-impl audit (cgordon-driven #118 follow-up); asymmetric application of the un-gating across the three save sites was caught by multi-agent code review on PR #123.

## [1.5.1] - 2026-05-23

Bugfix release: chained self-referential append crash fix ([#118](https://github.com/o3co/go.hocon/issues/118)), reported by [@cgordon](https://github.com/cgordon), and a lenient-mode include resolver follow-up ([#45](https://github.com/o3co/go.hocon/issues/45)). No public API changes; safe drop-in upgrade from v1.5.0. Cross-impl with rs.hocon v1.5.1 and ts.hocon v1.5.1 (same chain-class fix; see [rs.hocon#119](https://github.com/o3co/rs.hocon/issues/119) and [ts.hocon#131](https://github.com/o3co/ts.hocon/issues/131)).

### Fixed — chained self-referential substitution

- **Chained self-referential append no longer crashes the resolver** ([#118](https://github.com/o3co/go.hocon/issues/118)). When a key was self-referentially appended three or more times — either directly (`a = ${a} ["x"]` repeated), through chained `include` directives (each included file appending `branches = ${branches} [...]`), through object value-concat (`obj = ${obj} {key=val}` repeated), on a nested path (`r.x = ${r.x} [...]` repeated), or inside a nested object block (`r { x = ${r.x} [...] }` repeated) — the resolver entered infinite recursion and aborted the process with a Go runtime stack overflow. The deferred `Resolve` API path had the same failure mode. The fix folds self-referential `${key}` references in the prior value at save time so the recorded prior is always self-ref-free, restoring Lightbend Config's chain semantics where each `${key}` resolves to the value immediately prior to its current assignment. The nested-path and nested-object scoped variants previously errored with `circular reference detected`; those cases now also resolve correctly. Out-of-scope: self-references embedded inside array elements or object fields (e.g. `a = [${a}, 1]` chained), tracked separately in [#120](https://github.com/o3co/go.hocon/issues/120).

### Fixed — lenient optional substitution

- **Optional substitutions in included files now see parent-scope values** ([#45](https://github.com/o3co/go.hocon/issues/45)). Previously, in the lenient resolver pass used by include processing, unresolved optional substitutions (`${?path}`) were dropped immediately, so an included file referencing a parent's value (e.g. `result = ${?parent_val}`) lost the field before the parent's value could be supplied. The fix preserves the placeholder during the lenient pass; the final / strict pass still drops optional substitutions with no value. Found by Copilot review on the include-relativization PR.

## [1.5.0] - 2026-05-23

Cross-impl spec-compliance release with [rs.hocon v1.5.0](https://github.com/o3co/rs.hocon/releases/tag/v1.5.0) and [ts.hocon v1.5.0](https://github.com/o3co/ts.hocon/releases/tag/v1.5.0). Three spec-compliance bugfixes ([#83](https://github.com/o3co/go.hocon/issues/83) S8.6 multi-tail key concat, [#66](https://github.com/o3co/go.hocon/issues/66) S11.8 bool/null literal keys, [#65](https://github.com/o3co/go.hocon/issues/65) S10.8 unquoted space-concat in keys), one resolver fix ([#45](https://github.com/o3co/go.hocon/issues/45) lenient optional substitution through includes), and parser error-path coverage hardening ([#37](https://github.com/o3co/go.hocon/issues/37): 86.4% → 92.0% statement coverage on `internal/parser`). No public API changes; safe drop-in upgrade from v1.4.1.

### Fixed — S8.6 multi-tail key concat

- **Signed-numeric and chained adjacent-token keys now parse as a single key segment** ([#83](https://github.com/o3co/go.hocon/issues/83)). Follow-up to #65 / #81-followup: the parseKey concat branch was single-shot and only accepted `TokenString` / `TokenBool` / `TokenNull` / `TokenInclude` tails. This rejected signed-numeric chains because go.hocon's `readNumber` produces `TokenInt("-456")` when `-` is immediately followed by digits, so `123-456` arrives as two adjacent `TokenInt` tokens. The fix turns the concat branch into a loop that absorbs adjacent `TokenInt` / `TokenFloat` tails alongside the existing set, so chains like `123-456 = 1` → `{"123-456": 1}`, `123-456abc = 1` → `{"123-456abc": 1}`, and `123-456.foo = 1` → path `["123-456", "foo"]` all converge. Quoted-key gating preserved — `"a.b"-1 = 1` stays rejected so the literal `.` inside the quoted segment is never re-interpreted as a path separator. Cross-impl: ts.hocon and rs.hocon read `123-456` as a single unquoted token via their Option B lexer model, so they handle this naturally; this PR closes go.hocon's Option A divergence.

### Fixed — S11.8 spec compliance

- **Boolean (`true` / `false`) and null literal keys now accepted as stringified single-segment keys** ([#66](https://github.com/o3co/go.hocon/issues/66)). Per HOCON spec L504 ("if you have a path expression then it must always be converted to a string, so `true` becomes the string \"true\""), boolean and null literals appearing in key position must be stringified to their literal text. Previously `true = 42`, `false = 0`, and `null = 1` all errored at parse time with `expected key, got 4` (TokenBool) or `got 5` (TokenNull) because `parseKey` rejected anything that wasn't `TokenString` / `TokenInt` / `TokenFloat`. The fix extends the initial token-type check in `parseKey` to also accept `TokenBool` and `TokenNull`; the existing unquoted-branch produces the correct stringified single-segment key via `strings.Split(raw, ".")` on the literal text. `TokenInclude` remains rejected at the same site per S12.5 (the `include` directive is dispatched before `parseKey` runs). Composes cleanly with S10.8 (`true false = 1` → key `"true false"`) and pre-existing dotted-path semantics (`true.foo = 1` → path `["true", "foo"]` via the lexer's keyword-promotion-on-exact-match rule). rs.hocon and ts.hocon already conformed.

### Tests

- **Parser error path coverage** ([#37](https://github.com/o3co/go.hocon/issues/37)). Added `internal/parser/error_paths_test.go` with 24 focused tests exercising uncovered `newError()` call sites: `ParseBytes`, `Error.Error()` with no position, `include url(...)` / `classpath(...)` inside `file(...)` or `required(...)` qualifiers via `skipToIncludePath`, `include required(url(...))` / `include required(classpath(...))` same-token and whitespace-separated forms, missing `(` after `required` / `file` in include directives, missing inner `(` after `file` inside `required(file(...))`, `skipToIncludePath` EOF/newline before path string, invalid int/float literals in value position, unexpected token in value position, empty key, and `validateKeySegment` dash-only / dash-letter rejections. Statement coverage on `internal/parser` improved from **86.4% → 92.0%**.

### Fixed — S10.8 spec compliance

- **Unquoted space-concat in field keys now accepted as a single key** ([#65](https://github.com/o3co/go.hocon/issues/65)). Per HOCON spec L317 ("string value concatenation is allowed in field keys") and L553-560 (`a b c : 42` is equivalent to `"a b c" : 42`), space-separated unquoted tokens before the `:`/`=`/`{`/`+=` separator must merge into a single key. Previously `foo bar = 1` errored with `expected ':', '=' or '{' after key`; now it parses as key `"foo bar"`. The fix extends `parseKey` in `internal/parser/parser.go` with a space-concat continuation branch driven by a new `spaceConcat` flag: when the next key token has `PrecedingSpace`, the first dot-split piece of that token merges into the LAST existing segment with a literal space; any remaining dot-split pieces become new path segments. Quoted+unquoted mixed concat (`"foo bar" baz = 1`) and inline-object shorthand (`a b { x = 1 }`) work transitively. A leading `.` in the spaced-in token keeps path-separator semantics per S11.1 (via the pre-existing leading-dot continuation branch, which takes priority over space-concat): `a .b = 1` → `["a", "b"]`, `a.b .c = 1` → `["a", "b", "c"]`. Cross-impl with [ts.hocon PR #128](https://github.com/o3co/ts.hocon/pull/128) and [rs.hocon PR #115](https://github.com/o3co/rs.hocon/pull/115).

## [1.4.1] - 2026-05-22

Bugfix release: two cgordon-reported include-resolution divergences from Lightbend Config. Pure include-path behaviour; no public API changes; safe drop-in upgrade from v1.4.0.

### Fixed

- **Include ordering / self-referential append through include** ([#106](https://github.com/o3co/go.hocon/issues/106)). When an `include` directive appeared after an existing key in the parent file, the parent's value was incorrectly kept instead of being overridden by the included file's value. Lightbend Config treats included content as if it had been written inline at the include position; `go.hocon` now matches those semantics. Self-referential appends like `steps = ${steps} [{ name = child }]` placed inside an included file now resolve against the parent's prior value, matching Lightbend. Reported by [@cgordon](https://github.com/cgordon).

### Changed — resolver

- **Lenient self-referential substitution defer (E12 `AllowUnresolved`)**. Under `Resolve(opts.WithAllowUnresolved(true))`, a required self-referential `${k}` with no prior value used to error; it now defers the placeholder so a subsequent merge supplying a prior can complete resolution. This is required by the include-ordering fix above (the include child resolver runs in lenient mode); user-visible behaviour change is limited to `AllowUnresolved=true`, where the error is replaced by an unresolved placeholder.

### Changed — include path

- **Empty / comment-only / whitespace-only included files contribute an empty config** ([#105](https://github.com/o3co/go.hocon/issues/105), Lightbend compatibility). Previously, `include "empty.conf"` (or comment-only / whitespace-only / BOM-only content) errored with `empty file is not a valid HOCON document (HOCON.md L130)`. This blocked the common optional-override-file pattern. The carve-out is **narrow** — applies only to the file-include code path; top-level empty parses (`ParseString("")`, `ParseFile` on an empty file as the root) still error per S3.1. Reported by [@cgordon](https://github.com/cgordon).

## [1.4.0] - 2026-05-21

### Added — E11 `include package("<id>", "<file>")` qualifier

xx.hocon [#33](https://github.com/o3co/xx.hocon/issues/33), [#36](https://github.com/o3co/xx.hocon/pull/36). A new include qualifier with **service-locator semantics** — looks up `.conf` files registered under a stable name via a global registry. **Not a Java classpath equivalent** (no auto-discovery, no auto `reference.conf` merge, no transitive auto-resolution). Closest analog: JVM `ServiceLoader` / JNDI. New public surface:

- `include package("github.com/myorg/pkg", "reference.conf")` syntax — two-arg form mandatory; one-arg + missing-comma rejected at parse time.
- `RegisterPackage(identifier, file, content string) error` — global registry, parallel to `database/sql.Register`. Idempotent byte-equal re-registration allowed; different-content collision returns `*PackageCollisionError`. Call from a config-providing package's `init()` after `//go:embed`.
- `*RegistrationError` — input validation failures at registration time (empty identifier, file constraint violations including Windows-style `C:/` paths and trailing slash).
- `PackageLookup func(id, file string) (string, error)` parser option — overrides the global registry for test injection / custom resolution; correctly propagated to child resolvers across nested include chains.
- `ResetPackageRegistry()` — exported behind `//go:build testing` build tag (hidden from production builds). Use for test isolation.
- `IncludeNode.PkgID` / `IncludeNode.PkgFile` — new AST fields populated when the include qualifier is `package(...)`.
- `ResolveError.Cause` field + `Unwrap()` method — package lookup errors are now `errors.Is`/`errors.As`-discoverable.
- File argument validated **after HOCON string unescaping**: rejects empty, absolute, `..`, `./`, backslash, consecutive `/`, Windows drive prefix, trailing slash.
- Cycle detection: length-prefixed `"package:N:id:file"` cycle key integrated with existing include-cycle detection.
- `include required(package(...))` — registry miss is unconditional hard error regardless of `Required` flag state (per E11 decision 7).

### Added — E12 deferred substitution resolution (closes [#99](https://github.com/o3co/go.hocon/issues/99))

This release adds the Lightbend-aligned `parse → withFallback → resolve()`
lifecycle requested by [@cgordon in #99](https://github.com/o3co/go.hocon/issues/99).
Existing `ParseString` / `ParseFile` behaviour is unchanged (still
parse-and-resolve in one call); the new API surface is purely additive.

**New entry points:**

- `ParseStringWithOptions(input, opts ParseOptions)` and
  `ParseFileWithOptions(path, opts ParseOptions)` — `opts.ResolveSubstitutions()=false`
  produces an unresolved `Config` whose `IsResolved()` is `false` when the input
  contains any `${...}`.
- `FromMap(values map[string]any, originDescription string)` — construct a
  Config from an in-memory map.  Lightbend `ConfigValueFactory.fromMap`
  parallel.
- `Empty(originDescription string)` — empty Config.

**New methods on `*Config`:**

- `Resolve(opts ResolveOptions) (*Config, error)` — single top-level resolve
  over the entire merged fallback stack.  Idempotent on already-resolved
  configs.
- `ResolveWith(source *Config, opts ResolveOptions) (*Config, error)` —
  resolves receiver using source for substitution lookup; source's keys are
  NOT merged into the result.  Precondition: source must be resolved
  (otherwise returns `ErrNotResolved`).
- `IsResolved() bool` — reports whole-config resolution state.
- `WithFallback(other *Config) *Config` — now accepts unresolved operands;
  preserves substitution placeholders into the merged tree.  Receiver-wins
  semantics unchanged.  Result is resolved iff both inputs are resolved.

**New types:**

- `ParseOptions` — builder via `DefaultParseOptions().WithResolveSubstitutions(...)`
  and `.WithOriginDescription(...)`.  `ParseOptions{}` zero-value literal is
  NOT a valid invocation (documented).
- `ResolveOptions` — builder via `DefaultResolveOptions().WithUseSystemEnvironment(...)`
  and `.WithAllowUnresolved(...)`.

**New errors:**

- `ErrNotResolved` sentinel.  Getters on unresolved paths panic with
  `*ConfigError` whose `Unwrap()` returns `ErrNotResolved` — use
  `errors.Is(err, hocon.ErrNotResolved)`.

**Cross-spec amendments (no behavioural changes for callers using the existing
fused `ParseString`; only relevant when using the deferred-resolution lifecycle):**

- S13a × WithFallback: self-reference lookback walks across fallback
  layers.  Receiver `a = ${?a} extra` with fallback `a = base` resolves
  to `a = "base extra"`.
- S10 × AllowUnresolved: type-incompatible concat errors fire even under
  `AllowUnresolved=true`; only missing-value errors are deferred.
- Hidden substitutions in overridden values are not evaluated (HOCON.md
  §Substitutions L670-703 already-specified behaviour, now explicitly
  pinned for the deferred lifecycle).

### Fixed

- S13.15 multi-optional-undef concat materialisation: `a = ${?x}${?y}` with
  both `x` and `y` undefined now correctly omits the field (was producing
  `{"a":""}` empty string).  Per HOCON.md L640.  Bundled with E12 since
  the dr28 fixture surfaced the spec divergence.
- **parser: accept comma separator after newline** (closes [#104](https://github.com/o3co/go.hocon/issues/104), [@cgordon](https://github.com/cgordon) report). `skipSeparator()` previously consumed only `comma → newlines`, rejecting valid HOCON like `a: 1\n,\nb: 2` with `unexpected token 10`. Lightbend (1.4.6) accepts the pattern. Fix: consume newlines on both sides of the optional comma. Preserves rejection of leading commas (`,a: 1`) and repeated commas (`a: 1,, b: 2`).

**Spec source:** [xx.hocon#37](https://github.com/o3co/xx.hocon/issues/37) /
E12 in `docs/extra-spec-conventions.md`.

## [1.3.1] - 2026-05-21

### Fixed

- **S8.1/S8.8 — parens `(` `)` in unquoted strings** ([xx.hocon#34](https://github.com/o3co/xx.hocon/issues/34) external report by @cgordon, [go.hocon#100](https://github.com/o3co/go.hocon/issues/100), upstream spec PR [xx.hocon#35](https://github.com/o3co/xx.hocon/pull/35)). Real-world inputs like `description = Build API spec for X (internal)` and `a = hello (world)` previously parse-errored at `(`. They now parse to `{"description":"Build API spec for X (internal)"}` / `{"a":"hello (world)"}`, matching the spec (HOCON.md L274 forbidden set does NOT include `(` or `)`) and the established behavior of ts.hocon and rs.hocon.

  **Root cause** (pre-1.3.1): two layers rejected parens in value position:
  1. `internal/lexer/lexer.go` emitted `TokenLParen` / `TokenRParen` as standalone tokens unconditionally for every `(` / `)` it saw.
  2. The lexer's `unquotedForbidden` character set included `()`, breaking any unquoted run on a paren.

  **Fix** (Option C, mirrors `ts.hocon parseInclude` structure): parens become ordinary unquoted-continue chars at the lexer; the parser's `parseInclude` switches to **string-match on the unquoted token value** for the include resource forms — `file(...)`, `required(...)`, `classpath(...)`, `url(...)`. With no whitespace before `(`, the lexer produces a single unquoted token like `file(`, `required(file(`, etc. With whitespace, the next token starts with `(`; both forms are accepted. Trailing `)` is consumed by a "skip until end-of-statement" loop after the path string (newline / `}` / EOF / `,`). `TokenLParen` / `TokenRParen` constants removed from `internal/lexer/lexer.go` (no longer emitted; previously only consumed inside `parseInclude`). All references were `internal/`-scoped per Go's import-path rule — non-breaking.

  **Multi-agent review hardening** (Claude + Codex convergent finding on this PR's review cycle): path discovery is **stricter than the pure ts.hocon mirror** to avoid silent data loss. The new `skipToIncludePath` helper only advances over genuine include-syntax noise tokens (bare `(`, `file`/`url`/`classpath` with optional `(`-prefix). Encountering a statement-boundary token (`,` / `}` / `=` / `:` / `+=` / `{` / a bare identifier / a number) before the quoted path string raises a parse error rather than silently scanning forward. Pre-hardening, inputs like `include file() , b = "x"` would have silently turned into `include "x"` (dropping `b`). The same helper detects `file()` inside `required ( file("foo"))` (whitespace-separated nested form) and correctly sets `IsFile=true` on the include node — this is a divergence from ts.hocon (which misses this case, tracked upstream). Same-token resource-name detection inside `required(...)` is also tightened: `strings.HasPrefix("file")` / `"url"` / `"classpath"` (which false-matched `fileX(` / `urlencode(` / etc.) is replaced with exact `file(` / `url(` / `classpath(` prefix checks. Unknown resource names inside `required(...)` (e.g. `required(abc("..."))`) now raise an explicit error instead of being silently treated as bare-path includes. New regression test: `TestIncludeFile_DoesNotSilentlyMaskMalformedIncludes` (5 cases).

  **Behavior change — permissive close-paren**: `include file("foo"` (missing close `)`) and `include required(file("foo")` (missing outer `)`) now parse successfully instead of raising a parse error. This matches Lightbend's lenient handling and ts.hocon's behavior. Tests `TestIncludeFile_MissingClosingParen` and `TestIncludeRequired_MissingOuterClosingParen` were removed for this reason.

  **Behavior change — error message wording**: `include file(42)` / `include file()` / `include file({a:1})` still parse-error, but the error message changed from `"filename string"` to `"expected include path string in include file(...) directive"` (reflects the skip-until-quoted-string strategy). `TestIncludeFile_NonStringArgument` updated.

  Cross-impl pin: 6 new conformance fixtures `testdata/hocon/unquoted-parens/up01-up06` (mid-token, leading, real-world prose, nested, both unbalanced directions) wired in `s8_unquoted_parens_test.go`. Lightbend typesafe-config 1.4.3 ground truth.

  xx.hocon SHA pin bumped to `5b9c1ba`.

- **Testdata sync (free-rider)**: ev12a / ev12b / ev13 fixtures from xx.hocon's env-var-list suite (cluster 3g, pinned in xx.hocon SHA `5beedfa`) were not committed to this repo during the v1.3.0 cycle. The fresh `make testdata` run on this branch surfaced them; they are committed here so subsequent fetches do not present them as untracked. No behavior change — these fixtures already exercise existing pass paths.

## [1.3.0] - 2026-05-21

v1.3 is a spec-compliance bugfix release. The implementation has been corrected to match the HOCON spec and Lightbend typesafe-config reference behavior across several previously-divergent areas (E8 value-position lexing + leading-zero canonicalization + `+` reservation enforcement, concat type-checking, `include` key reservation, empty-file rejection, single-letter byte units, `.properties` object-wins, duration/bytes default unit, S13c env-var list). The spec did not change; the parser was simply wrong in places.

A subset of these fixes change observable runtime behavior. The most likely user-visible changes are **concat type-check tightening** (e.g. `[1, 2] 3` was permissively coerced to `[1, 2, 3]`; now returns `*ResolveError` per HOCON.md L373/L385) and the **`+` reservation** (`+foo` / `${a}+bar` / `+c = 1` were accepted as unquoted; now rejected per HOCON's `+=` operator reservation — matches ts.hocon/rs.hocon/Lightbend). If your `.conf` files use these patterns, audit them — mitigation is to rewrite as explicit arrays/objects or quote the affected keys/values. Other fixes have narrow practical impact — read `### BREAKING Changes` and `### Fixed` below if your CI fails to upgrade cleanly. We elected MINOR (not MAJOR) because no API or architectural changes occurred; v2.0 is reserved for parser/lexer rewrites or similar structural shifts.

### BREAKING Changes

- **E8 amendment — Lightbend reading of HOCON.md L270-276** ([xx.hocon#31](https://github.com/o3co/xx.hocon/issues/31), [xx.hocon#32](https://github.com/o3co/xx.hocon/pull/32) commit `dd102e8`).
  xx.hocon's extra-spec-conventions E8 was rewritten to adopt Lightbend's pragmatic reading of HOCON.md L270-276: "begin" = **value-position begin** (first component of a concatenation), not token-position begin at any lexer offset. go.hocon retracts the v1.2.0 strict-spec posture (see the v1.2.0 retraction note below) and now matches:

  - **Reverted BREAKING from v1.2.0** — `a = -foo`, `a = -bar`, `a = -` now lex as unquoted strings (`{"a":"-foo"}` / `{"a":"-"}`), matching Lightbend. The v1.2.0 reject was correct for the strict-spec reading at the time but is superseded by the E8 amendment. RFC 8259's JSON-number grammar requires a digit after `-`, so bare `-` / `-foo` fall outside L270's disallow scope. Implementation: `nextToken` now peeks `pos+1` when `ch == '-'` — digit → `readNumber`, else → `readUnquotedOrKeyword`.
  - **Concat-continuation now accepted** — `b = ${a}-bar` (and the symmetric `${a}.bar` / `${a}1bar` / `"foo"-bar` cases) resolves to the expected unquoted concat (e.g. `"foo-bar"`). Previously rejected by the strict `-` reject in `readNumber`. Driven by external issue [xx.hocon#31](https://github.com/o3co/xx.hocon/issues/31) — first issue from outside o3co (@cgordon).
  - **F3 BREAKING** — `a = 01` now resolves with `ScalarNode.Raw = "1"` (canonicalized via `strconv.ParseInt` → `FormatInt` in `parser.parseSingleValue`'s `TokenInt` case; was raw `"01"`). The canonicalization also handles negative zero: `a = -0` now resolves with `Raw = "0"`. **BREAKING surface**: `GetString("a")` returns `"1"` / `"0"` (was `"01"` / `"-0"`); the same normalization reaches **value-concat strings** that begin with an integer token (e.g. `a = 01s` was `GetString` `"01s"`, now `"1s"`; `a = 0123foo` was `"0123foo"`, now `"123foo"`). `GetInt64`, `GetFloat64`, JSON serialization, `Unmarshal`, `parseDuration`, `parseBytes` are unchanged — they all already produced the canonical integer or were identity on the canonical form. **Migration**: callers comparing `GetString` against literal `"01"` / `"-0"` / `"01s"` / `"0123foo"` text must update to compare the canonical form, or read the original `.conf` text themselves. Matches Lightbend's `parseLong` behavior. Note: normalization is **value-position only** — `parseKey` reads the same `TokenInt.Value` upstream, so the lexer keeps verbatim digit text. `01 = x` continues to parse under key `"01"` (NOT renamed to `"1"`); the same holds for numeric-key concat like `01abc = x` → key `"01abc"`.
  - **`+` reservation now enforced** at value-start (`a = +foo`), concat-continuation (`b = ${a}+bar`), and key position (`+c = 1`) per HOCON's `+=` operator reservation. **BREAKING**: pre-E8 go.hocon **accepted** these as unquoted strings or keys (a pre-existing gap vs. ts/rs/Lightbend — go.hocon's bare-`+` dispatch called `readUnquoted("+", ...)`). The E8 PR closes the gap by emitting `TokenError` from the bare-`+` dispatch. **Migration**: callers relying on `+foo` parsing as the string `"+foo"` must switch to a quoted form (`a = "+foo"`); same for keys (`"+c" = 1`). Side effect: us15 `a = 1e+x` is now caught by the same gate (the `+` left after exponent-backtrack hits the bare-`+` dispatch), so us15 moved from "known gap" to the regular error fixtures.
  - Path-element strict checks preserved (out of E8 scope): `parseSubstBody`'s segment-start `-` check (internal/lexer/lexer.go) and the per-segment check in `parseKey` (internal/parser/) — these police path-element composition, not value-position unquoted strings. Tests `${-foo}` and `a.-foo = 1` still throw a lex/parse error.

- **S10.4/S10.13/S10.19 concat type-check tightening (Phase 6 #3b)**: `joinPair` in the resolver now raises `*ResolveError` for every spec-disallowed type pair in value concatenation. Previously `[1, 2] 3` resolved to `[1, 2, 3]` (permissive scalar-append to array); it now returns a `*ResolveError`. The same applies to: array+object (`[1] {b:2}`), object+array (`{b:2} [1]`), object+scalar (`{b:1} x`), scalar+object (`x {b:1}`), and substitution-resolved equivalents (S10.19: `a = [1] ${obj}` where `obj` is a non-numerically-keyed object). Matches Lightbend semantics per HOCON.md L373 and L385. **Migration**: users who depended on permissive scalar-to-array concat must rewrite as explicit arrays (`[1, 2, 3]`) or use separate assignments. The Phase 6 #2 numeric-keyed object bridge (`obj = {"0":"x","1":"y"}; a = [1] ${obj}` → `[1, "x", "y"]`) is preserved unchanged. Fixtures: xx.hocon ce01–ce15. Closes #63.

### Fixed

- **S3.1 empty file rejection (Phase 6 #3h)**: `ParseString("")`, `ParseFile` on empty/whitespace/comment-only/BOM-only inputs now return a `*parser.Error` per HOCON.md L130 ("Empty files are invalid documents"). The check lives in `parseRoot` after `skipNewlines`: if the first non-newline token is EOF, the document is rejected. Explicit empty object `{}` and files with at least one field are unaffected. Fixtures: xx.hocon ef01–ef06 (SHA 5beedfa). Closes #75.

- **S21.4 single-letter byte abbreviations as powers of two (Phase 6 #3h)**: `K`/`k`, `M`/`m`, `G`/`g`, `T`/`t`, `P`/`p`, `E`/`e` added to the `parseBytes` multiplier map with their respective powers-of-two values per HOCON.md L1385 (java -Xmx convention). Previously these returned `unknown byte unit` errors. Overflow-checked multiplication added for both integer path (8E and above return `"byte size overflows int64 representable range"` error) and fractional path (result checked against `math.MaxInt64`/`math.MinInt64`). `Z`/`z`/`Y`/`y` deferred (overflow i64 — future cluster). Fixtures: xx.hocon bsl01–bsl09; ub05-bytes-with-unit expected updated to 1048576. Closes #73.

- **S23.4 .properties object-wins rule (Phase 6 #3h)**: `propsToObjectVal` in `internal/resolver/resolver.go` now correctly applies HOCON.md L1485: when a dotted key conflicts with a scalar key after sorted iteration, the object wins. Two bugs fixed: (1) non-leaf segment with existing scalar previously `break`ed (dropped the insertion); now replaces the scalar with a new object and descends. (2) leaf segment with existing object previously unconditionally wrote the scalar; now skips (object wins). Sort-based key processing (`sort.Strings`) was already in place; results are deterministic regardless of input line order. Fixtures: xx.hocon pc01–pc04. Closes #84.

- **S18.4 + S19.1 + S19.2 duration/bytes accessors (Phase 6 #3d)**: `GetDuration`/`GetBytes` now interpret bare numbers and strings-with-no-unit as default unit (ms / bytes per HOCON.md L1301/L1341). Adds `nano`/`nanos` aliases (S19.1) and microsecond units `us`/`micro`/`micros`/`microsecond`/`microseconds` (S19.2). `GetBytes` rejects negative byte sizes at accessor layer (panic); `GetBytesOption` returns None for negative. Whitespace trimming uses HOCON_WS predicate (not `unicode.IsSpace`). Lightbend-faithful per-family fractional: duration → float64*nanos; bytes → int64(f)*mult (truncate toward zero). Free rider: S18.1 number-value default-unit fixed in same `parseDuration` path. Fixtures: ud01-ud08, ub01-ub06, un01-un03. Closes #81, #82.

- **S12.5: reject `include` as start of key path expression (Phase 6 #3e)**: `include.foo = 1` now raises a `*parser.Error` (`'include' is reserved at the start of a key path; use "include" (quoted) or rename the key — HOCON.md L570`). Previously silently accepted, producing key `["include","foo"]`. Bare `include = x` was already rejected; the error message is now spec-aligned. Quoted `"include" = 1` and non-initial `foo.include = 1` continue to work. Side-fix: `include unquoted-file` (S14a.10, #80) — `parseInclude` now requires the argument to be a quoted `TokenString`; unquoted arguments raise *parser.Error. Also fixes `a = include` (value-position `include`) which previously caused "unexpected token" — now correctly parsed as unquoted string `"include"`. Fixtures: xx.hocon ir01–ir14. Closes #67. Side-closes #80.

### Added

- **S13c — env-var list expansion (`${X[]}` / `${?X[]}`)**: `${NAME[]}` now resolves by scanning `NAME_0`, `NAME_1`, … in the environment until the first absent index and returning a string array. `${?NAME[]}` with no `_0` element removes the key (optional); `${NAME[]}` with no `_0` element is a `ResolveError` (required). Config-defined values take precedence over the env-var list lookup (extra-spec convention E6: config wins). ASCII space or tab between the path expression and `[]` is accepted (extra-spec convention E7; e.g. `${NAME []}`). Empty-string element values are preserved as array elements — the stop condition is the environment key being *absent*, not the value being empty. `${NAME[]}` inside an included file under a nested scope falls back from the relativized `outer.NAME_*` form to the bare `NAME_*` form (matching existing scalar env-var fallback order). S13c.5: when `[]` suffix is present, the bare scalar env key is never consulted as fallback. Fixtures: `testdata/hocon/env-var-list/ev01–ev11` — all 10 success + 1 error fixture pass. (The cross-impl spec originally classified ev08-self-append as a tripwire pending cluster 3f / S13a.13, but a multi-impl probe — ts/rs/go all pass naturally — confirmed the assumption was wrong: ev08's `x = ["x"]; x = ${?x} ${?LIST[]}` has a clear prior value for `x` and does not exercise the S13a.13 "no prior value" lookback gap.)

## [1.2.0] - 2026-05-18

### Changed

- **BREAKING (S8.6)**: `a = -foo`, `a = -bar`, `a = -` and other `-`-not-followed-by-digit inputs are now lex errors. Per HOCON.md L270–276, a leading `-` must begin a number literal (i.e. be followed by a digit). Previously these were silently accepted (`-foo` tokenized as `TokenInt("-") + TokenString("foo")` and then value-coerced). The same rule is applied per-segment in `parseKey` after dot-split, so `a.-foo = 1` is now rejected. `readNumber` now implements **greedy-with-backtrack** per the HOCON.md number grammar (fractional/exponent productions backtrack to the last valid number end), so `1ex`/`1.x`/`0xff` etc. emit `TokenInt(1)` followed by `TokenString("ex")`/`TokenString(".x")`/`TokenString("xff")` respectively (the value-concat result matches Lightbend's output). Mitigation for the breaking case: quote the value (`a = "-foo"`). Note: this is intentionally stricter than Lightbend's reference implementation, which falls back to unquoted on number-parse failure. Digit-leading inputs that resolve to strings via value-concat are unaffected. See `docs/spec-compliance.md` §S8.6 for the remaining gaps tracked under #60 (digit-leading strict rejection: us13 `01`, us15 `1e+x`). The parser numeric-key support for us08 and us09 is delivered separately in the Fixed section below (#81-followup).

  > **⚠ Retracted by E8 amendment (2026-05-20)**: the value-position `-` reject described above was reverted in the [1.3.0] section. xx.hocon E8 was rewritten to adopt Lightbend's pragmatic reading of HOCON.md L270-276 ([xx.hocon#31](https://github.com/o3co/xx.hocon/issues/31), driven by external report @cgordon). The `parseSubstBody` and `parseKey` dotted-key-segment strict checks are NOT retracted — those remain in force as out-of-E8-scope path-element rules.
- Substitution body tokenization: `${...}` internals are now tokenized at lex time via `parseSubstBody`. `substPlaceholder.Segments` is now `[]lexer.Segment` (text + position). `TokenOptSubstitution` removed — unified into `TokenSubstitution` with `tok.Subst.Optional`.
- `readQuotedStringBody` extracted as a shared helper used by both top-level strings and substitution quoted segments, ensuring consistent escape handling in both contexts.
- `parseSubstPath` resolver re-parse removed — segments are consumed directly from the lexer token.

### Fixed

- **S8.6 / S11.3 / S11.4 (#81-followup)**: `parseKey` now accepts `TokenFloat` as a key start (dot-split into nested path segments) and concatenates an adjacent unquoted token (`TokenString`, `TokenBool`, `TokenNull`, `TokenInclude`) with no preceding whitespace into the last key segment. This unblocks the spec-correct success cases `123abc = 1` → `{"123abc": 1}` (us08), `3.14 = "v"` → `{"3":{"14":"v"}}` (us09), `1.2.3 = x` → path `["1","2","3"]` (S11.3), `10.0foo = x` → path `["10","0foo"]` (S11.4), and `123true = 1` → `{"123true": 1}` (consistent with `123true.foo = 1` which already worked). The concat is gated to numeric-leading keys only, so quoted segments like `"a.b"c = 1` remain rejected and their literal `.` is never re-interpreted as a path separator. Lex-time S8.6 enforcement and per-segment validation for `-`-leading segments are unchanged.
- Escape sequences (`\n`, `\t`, `\/`, `\b`, `\f`, `\uXXXX`) inside `${...}` substitution paths are now decoded correctly, matching Lightbend behavior.
- Whitespace concatenation between tokens inside `${...}` (e.g. `${"a" "b"}` → key `"a b"`) now works correctly.
- `\b` (backspace) and `\f` (form-feed) escape sequences in top-level quoted strings are now supported.
- Surrogate codepoints (`\uD800`–`\uDFFF`) in `\uXXXX` escapes are now rejected, matching rs.hocon behavior.

## [1.1.1] - 2026-04-10

### Fixed

- `Unmarshal`: `hocon:"-"` now skips the field, matching the Go ecosystem convention (`encoding/json`, `encoding/xml`, `yaml.v3`, `toml`). Previously it attempted to look up a literal key `"-"`.

## [1.1.0] - 2026-04-05

### Changed

- **Scalar internal representation**: `ScalarVal` changed from `{V any}` to `{Raw string, Type ScalarType}`. Scalars now store the original text and a type discriminant instead of converted Go values. This eliminates type erasure (e.g., `0100` → `100`) and preserves original text.
- `GetString()` now returns `Raw` for **all** scalar types (number, boolean, null), matching Lightbend behavior. Previously it required a `string` type assertion.
- `GetStringSlice()` now works on arrays containing non-string scalars (returns raw text).
- Env var lookup uses raw dot-join instead of `segmentsToKey` (no quoting), matching Lightbend behavior.

### Fixed

- `include file("path")` now resolves relative to the process working directory (CWD) instead of the including file's directory, matching the HOCON spec. Bare `include "path"` continues to resolve relative to the including file's directory. This fixes the Lightbend `file-include` conformance test.
- `GetBool()` now supports `yes`/`no`/`on`/`off` (case-insensitive) per HOCON spec. Previously only `true`/`false` were accepted.
- Quoted-key include relativization: `${"a.b".c}` inside included files now resolves correctly.
- Nested include prefix composition: multi-layer includes accumulate prefixes correctly.
- Duplicate env-var lookup removed in substitution resolver.
- `resolvedCache` key normalization: quoted keys now use canonical form consistently.

### Added

- `ScalarType` enum and `ScalarVal` struct exported from `resolver` package.
- Substitution path segments: `substPlaceholder` uses `segments []string` for correct quoted-key handling.

## [1.0.0] - 2026-04-04

### Added

- Object concatenation via deep merge (was previously an error)
- Circular include detection with path normalization
- Permissive array concatenation (non-array elements pushed as items)
- `include required()` and `include required(file())` directives
- Performance benchmarks in README
- Library comparison tables in README (vs gurkankaymak/hocon, vs viper)
- Security Considerations section in README
- Known Limitations section in README

### Fixed

- Include probe order: `.properties → .json → .conf` (`.conf` wins)
- `\uXXXX` unicode escape implementation in lexer
- Error on unknown escape sequences
- Dedicated `.properties` parser for includes
- Slice Option variants (`GetStringSliceOption`, etc.) now return `None` on type mismatch instead of panic
- Copyright standardized to "1o1 Co. Ltd." across all source files
- Removed dead `math.IsInf` import

### Changed

- `go.mod` minimum version lowered from Go 1.25 to Go 1.23
- Cross-language spec alignment with ts.hocon and rs.hocon

## [0.3.0] - 2026-03-20

### Fixed
- Extensionless `include` now loads **all** matching files (`.properties`, `.json`, `.conf`) and deep-merges them, instead of stopping at the first match. Later formats override earlier ones for conflicting keys. (Closes #4)
- `.properties` file values included via `include` are now treated as strings per the HOCON spec, instead of being type-inferred as bool/int/float. (Closes #5)

### Changed
- Lightbend conformance test suite: **13/13** groups pass (previously 12/13 — `equiv03` was skipped)

## [0.2.1] - 2026-03-20

### Fixed
- `include` without file extension now probes `.properties`, `.json`, and `.conf` in order per the HOCON spec. Previously, extensionless includes failed with "no such file or directory". (Closes #1)

## [0.2.0] - 2026-03-18

### Fixed
- Normalize `\r\n` → `\n` in triple-quoted strings (Windows CRLF compatibility)
- Strip UTF-8 BOM (`\uFEFF`) from input in lexer
- Remove trailing blank line in `parser.go` (gofmt compliance)

### Added
- **lefthook** pre-commit / pre-push / commit-msg hooks
  - pre-commit: gofmt autofix, go vet, go mod tidy
  - pre-push: go test -race, golangci-lint
  - commit-msg: Conventional Commits validation
- **Codecov** coverage reporting in CI
- **GitHub templates**: bug report, feature request, pull request
- **SECURITY.md**: vulnerability reporting policy
- **doc.go**: expanded package documentation with full API sections and spec link
- **.gitignore**: standard Go project ignore rules
- **Test coverage improvements**:
  - String concatenation: whitespace preservation, no-space subst concat, self-referential array concat
  - BOM handling: ParseFile and ParseString with UTF-8 BOM
  - Object assignment modes: brace-merge vs `=` vs `+=` per HOCON spec

### Changed
- golangci-lint: `gosimple` removed (merged into `staticcheck` in v2), `gofmt` moved to formatters section
- CI: coverage step runs only on ubuntu-latest/go1.25 to avoid Windows PowerShell flag parsing issue

## [0.1.8] - 2026-03-18

### Fixed
- Replace self-generated LICENSE text with canonical Apache 2.0 from apache.org — the previous text had different wording throughout and caused pkg.go.dev to fail SPDX license detection (showing UNKNOWN instead of Apache-2.0).

## [0.1.7] - 2026-03-18

### Fixed
- `GetInt64Slice`: array elements that came from env var substitution were stored as `string`, causing a panic on direct `int64` type assertion. Now falls back to `strconv.ParseInt`.
- `Unmarshal` into `int`, `float`, `bool` struct fields: same env-var-as-string issue; now falls back to `strconv` parsing for string values.

## [0.1.6] - 2026-03-18

### Fixed
- `GetInt64`, `GetFloat64`, `GetBool` (and their `Option` variants): environment variables are always strings at the OS level. When a `${?VAR}` substitution overrode an integer/float/bool key, the getter panicked with "expected int64, got string". Now coerces string values via `strconv` at the consumer boundary.

## [0.1.5] - 2026-03-18

### Fixed
- LICENSE file formatting for pkg.go.dev detection (intermediate step; superseded by v0.1.8).

## [0.1.4] - 2026-03-18

### Fixed
- Optional substitution fallback when the prior value is itself a substitution. Example: `permissionVerifier.timeout = ${clients.default.timeout}` followed by `permissionVerifier.timeout = ${?VAR}` (VAR unset) now correctly resolves through the chain instead of dropping the key.
- Root cause: `priorValues` was a flat map keyed by bare field name, causing collisions between same-named keys in different nested objects. Fixed by adding per-`ObjectVal` `priorValues` and a parent-object lookup in `resolveSubst`.

## [0.1.3] - 2026-03-18

### Fixed
- Optional substitution (`${?VAR}`) no longer drops the key when the variable is unset and a prior literal value exists. Example: `host = "0.0.0.0"` followed by `host = ${?HOST}` with `HOST` unset now correctly returns `"0.0.0.0"` instead of panicking with "key not found".

## [0.1.2] - 2026-03-18

### Changed
- Retracted v0.1.0 via `go.mod` `retract` directive (released before LICENSE was added).

## [0.1.1] - 2026-03-18

### Added
- Full HOCON parser: objects, arrays, scalars, substitutions (`${path}`, `${?path}`), self-referential substitutions, deep-merge for duplicate keys, `+=` operator, `include` directives, triple-quoted strings.
- Duration parsing (`10ms`, `2s`, `1h`, `1d`) and byte size parsing (`1KB`, `1KiB`, `1MB`, …).
- `Config` API: `GetString`, `GetInt`, `GetInt64`, `GetFloat32`, `GetFloat64`, `GetBool`, `GetDuration`, `GetBytes`, slice variants, `GetConfig`, `Has`, `Keys`, `WithFallback` — each with a non-panicking `Option[T]` variant.
- Generic `Option[T]` type with `Some`, `None`, `Get`, `IsSome`, `IsNone`, `OrElse`.
- `Unmarshal` into structs (with `hocon` struct tag) and `map[string]any`.
- Error types: `ParseError` (with `Line`, `Col`, `FilePath`), `ResolveError` (with `Path`), `ConfigError` (with `Path`).
- Lightbend official HOCON test suite: 12/13 groups pass (equiv03 skipped — requires `.properties` parsing, out of scope for v1).
- README in English and Japanese.
- Apache 2.0 LICENSE.

[Unreleased]: https://github.com/o3co/go.hocon/compare/v1.15.0...HEAD
[1.15.0]: https://github.com/o3co/go.hocon/compare/v1.14.5...v1.15.0
[1.14.5]: https://github.com/o3co/go.hocon/compare/v1.14.4...v1.14.5
[1.14.4]: https://github.com/o3co/go.hocon/compare/v1.14.3...v1.14.4
[1.14.3]: https://github.com/o3co/go.hocon/compare/v1.14.2...v1.14.3
[1.14.2]: https://github.com/o3co/go.hocon/compare/v1.14.1...v1.14.2
[1.14.1]: https://github.com/o3co/go.hocon/compare/v1.14.0...v1.14.1
[1.14.0]: https://github.com/o3co/go.hocon/compare/v1.13.0...v1.14.0
[1.13.0]: https://github.com/o3co/go.hocon/compare/v1.12.0...v1.13.0
[1.12.0]: https://github.com/o3co/go.hocon/compare/v1.11.0...v1.12.0
[1.11.0]: https://github.com/o3co/go.hocon/compare/v1.10.0...v1.11.0
[1.10.0]: https://github.com/o3co/go.hocon/compare/v1.9.0...v1.10.0
[1.9.0]: https://github.com/o3co/go.hocon/compare/v1.8.0...v1.9.0
[1.8.0]: https://github.com/o3co/go.hocon/compare/v1.7.1...v1.8.0
[1.7.1]: https://github.com/o3co/go.hocon/compare/v1.7.0...v1.7.1
[1.7.0]: https://github.com/o3co/go.hocon/compare/v1.6.1...v1.7.0
[1.6.1]: https://github.com/o3co/go.hocon/compare/v1.6.0...v1.6.1
[1.6.0]: https://github.com/o3co/go.hocon/compare/v1.5.3...v1.6.0
[1.5.3]: https://github.com/o3co/go.hocon/compare/v1.5.2...v1.5.3
[1.5.2]: https://github.com/o3co/go.hocon/compare/v1.5.1...v1.5.2
[1.5.1]: https://github.com/o3co/go.hocon/compare/v1.5.0...v1.5.1
[1.5.0]: https://github.com/o3co/go.hocon/compare/v1.4.1...v1.5.0
[1.4.1]: https://github.com/o3co/go.hocon/compare/v1.4.0...v1.4.1
[1.4.0]: https://github.com/o3co/go.hocon/compare/v1.3.1...v1.4.0
[1.3.1]: https://github.com/o3co/go.hocon/compare/v1.3.0...v1.3.1
[1.3.0]: https://github.com/o3co/go.hocon/compare/v1.2.0...v1.3.0
[1.2.0]: https://github.com/o3co/go.hocon/compare/v1.1.1...v1.2.0
[1.1.1]: https://github.com/o3co/go.hocon/compare/v1.1.0...v1.1.1
[1.1.0]: https://github.com/o3co/go.hocon/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/o3co/go.hocon/compare/v0.3.2...v1.0.0
[0.3.0]: https://github.com/o3co/go.hocon/compare/v0.2.1...v0.3.0
[0.2.1]: https://github.com/o3co/go.hocon/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/o3co/go.hocon/compare/v0.1.8...v0.2.0
[0.1.8]: https://github.com/o3co/go.hocon/compare/v0.1.7...v0.1.8
[0.1.7]: https://github.com/o3co/go.hocon/compare/v0.1.6...v0.1.7
[0.1.6]: https://github.com/o3co/go.hocon/compare/v0.1.5...v0.1.6
[0.1.5]: https://github.com/o3co/go.hocon/compare/v0.1.4...v0.1.5
[0.1.4]: https://github.com/o3co/go.hocon/compare/v0.1.3...v0.1.4
[0.1.3]: https://github.com/o3co/go.hocon/compare/v0.1.2...v0.1.3
[0.1.2]: https://github.com/o3co/go.hocon/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/o3co/go.hocon/releases/tag/v0.1.1

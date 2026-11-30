// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon_test

// xx.hocon's model corpora (testdata/model-corpora/, fetched by `make
// testdata`): every record of every shard of both sets, in strict and
// allowUnresolved mode, compared with the reference model's outcome as each
// set's README says. A record is one JSON line: a HOCON document and, per
// mode, `outcome`; an error's `category`; the strict `value`, keys in order;
// under allowUnresolved `isResolved`, `getters`, `keptForm` and `keptWeight`.
// `lbStatus` (sibling set only) is metadata, never compared. A field the
// runner does not know, or a category outside the corpora's list, fails the
// record. go.hocon's vocabulary (its errors, its value tree) is mapped to the
// corpora's here, at the boundary.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	hocon "github.com/o3co/go.hocon"
	"github.com/o3co/go.hocon/internal/resolver"
)

const modelCorporaDir = "testdata/model-corpora"

// corpusRecordFields are a set's record fields: lbStatus is metadata.
var corpusRecordFields = map[string][]string{
	"sibling-set":     {"name", "family", "document", "lbStatus", "strict", "allowUnresolved"},
	"concat-join-set": {"name", "family", "document", "strict", "allowUnresolved"},
}

// corpusCategories are the corpora's error categories (resolution-model §0).
var corpusCategories = map[string]bool{
	"parse": true, "ResolveError": true, "CycleError": true, "NotResolved": true, "TypeError": true, "ResolutionLimit": true,
}

var corpusModes = []string{"strict", "allowUnresolved"}

// corpusBudget is a mode's time budget per record: past it the record fails
// and the runner goes on (the resolve keeps its goroutine until the test
// binary ends; a Go goroutine cannot be stopped).
const corpusBudget = 5 * time.Second

// ── order-preserving JSON ─────────────────────────────────────────────

// jsonField is one key of a jsonObject, in order.
type jsonField struct {
	Key   string
	Value any
}

// jsonObject is a JSON object, its keys in order.
type jsonObject []jsonField

// readOrderedJSON reads one JSON value, each object a jsonObject
// with its keys in order (the order of a value's keys is an outcome,
// resolution-model §8.3), each number a json.Number. A duplicate key fails.
func readOrderedJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := readJSONValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing text after the JSON value")
	}
	return v, nil
}

func readJSONValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch d := tok.(type) {
	case json.Delim:
		if d == '[' {
			out := []any{}
			for dec.More() {
				v, err := readJSONValue(dec)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			}
			_, err := dec.Token()
			return out, err
		}
		out := jsonObject{}
		seen := map[string]bool{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			k := kt.(string)
			if seen[k] {
				return nil, fmt.Errorf("duplicate key %q", k)
			}
			seen[k] = true
			v, err := readJSONValue(dec)
			if err != nil {
				return nil, err
			}
			out = append(out, jsonField{Key: k, Value: v})
		}
		_, err := dec.Token()
		return out, err
	}
	return tok, nil
}

// showJSON writes v as JSON text, keys in their order: two values are equal
// when this is. A number is written as its value reads (2, 2.5).
func showJSON(v any) string {
	var b strings.Builder
	writeJSON(&b, v)
	return b.String()
}

func writeJSON(b *strings.Builder, v any) {
	switch t := v.(type) {
	case jsonObject:
		b.WriteByte('{')
		for i, f := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			k, _ := json.Marshal(f.Key)
			b.Write(k)
			b.WriteByte(':')
			writeJSON(b, f.Value)
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSON(b, e)
		}
		b.WriteByte(']')
	case json.Number:
		if i, err := t.Int64(); err == nil {
			b.WriteString(strconv.FormatInt(i, 10))
		} else if f, err := t.Float64(); err == nil {
			b.WriteString(strconv.FormatFloat(f, 'g', -1, 64))
		} else {
			b.WriteString(string(t))
		}
	case int64:
		b.WriteString(strconv.FormatInt(t, 10))
	case int:
		b.WriteString(strconv.Itoa(t))
	case float64:
		b.WriteString(strconv.FormatFloat(t, 'g', -1, 64))
	default: // string, bool, nil
		s, _ := json.Marshal(t)
		b.Write(s)
	}
}

func objGet(o jsonObject, k string) (any, bool) {
	for _, f := range o {
		if f.Key == k {
			return f.Value, true
		}
	}
	return nil, false
}

func objKeys(o jsonObject) []string {
	keys := make([]string, len(o))
	for i, f := range o {
		keys[i] = f.Key
	}
	return keys
}

func sameKeySet(o jsonObject, want ...string) bool {
	got := objKeys(o)
	sort.Strings(got)
	sort.Strings(want)
	return strings.Join(got, ",") == strings.Join(want, ",")
}

func clip(s string) string {
	if len(s) > 400 {
		return s[:400] + "…"
	}
	return s
}

// ── reading the sets ──────────────────────────────────────────────────

// corpusRecord is one record: its document and each mode's expected outcome.
type corpusRecord struct {
	name, family, document string
	modes                  map[string]jsonObject
}

// corpusModeProblems says what is wrong with a mode's expected outcome.
func corpusModeProblems(mode string, v any) []string {
	o, ok := v.(jsonObject)
	if !ok {
		return []string{mode + " is not an object"}
	}
	outcome, _ := objGet(o, "outcome")
	switch {
	case outcome == "error":
		if !sameKeySet(o, "outcome", "category") {
			return []string{fmt.Sprintf("%s: an error has fields %v, not outcome and category", mode, objKeys(o))}
		}
		c, _ := objGet(o, "category")
		if s, ok := c.(string); !ok || !corpusCategories[s] {
			return []string{fmt.Sprintf("%s: unknown category %s", mode, showJSON(c))}
		}
		return nil
	case outcome != "value":
		return []string{fmt.Sprintf("%s: unknown outcome %s", mode, showJSON(outcome))}
	case mode == "strict":
		if !sameKeySet(o, "outcome", "value") {
			return []string{fmt.Sprintf("strict: a value has fields %v, not outcome and value", objKeys(o))}
		}
		return nil
	}
	if !sameKeySet(o, "outcome", "isResolved", "getters", "keptForm", "keptWeight") {
		return []string{fmt.Sprintf("allowUnresolved: a value has fields %v, not outcome, isResolved, getters, keptForm and keptWeight", objKeys(o))}
	}
	var problems []string
	if r, _ := objGet(o, "isResolved"); r != true && r != false {
		problems = append(problems, "allowUnresolved: isResolved is not a boolean")
	}
	if w, _ := objGet(o, "keptWeight"); !isJSONInt(w) {
		problems = append(problems, "allowUnresolved: keptWeight is not an integer")
	}
	g, _ := objGet(o, "getters")
	getters, ok := g.(jsonObject)
	if !ok {
		return append(problems, "allowUnresolved: getters is not an object")
	}
	for _, f := range getters {
		e, isObj := f.Value.(jsonObject)
		ok := isObj && len(e) == 1
		if ok {
			switch e[0].Key {
			case "value":
			case "error":
				ok = e[0].Value == "TypeError" || e[0].Value == "NotResolved"
			case "missing":
				ok = e[0].Value == true
			default:
				ok = false
			}
		}
		if !ok {
			problems = append(problems, fmt.Sprintf("allowUnresolved: getter %s is %s, not {value}, {error: TypeError | NotResolved} or {missing: true}", f.Key, showJSON(f.Value)))
		}
	}
	return problems
}

func isJSONInt(v any) bool {
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	_, err := n.Int64()
	return err == nil
}

// readCorpusRecord reads one shard line, or says what is wrong with it.
func readCorpusRecord(set, family, line string) (corpusRecord, []string) {
	v, err := readOrderedJSON([]byte(line))
	if err != nil {
		return corpusRecord{}, []string{"not JSON: " + err.Error()}
	}
	r, ok := v.(jsonObject)
	if !ok {
		return corpusRecord{}, []string{"not a JSON object"}
	}
	fields, ok := corpusRecordFields[set]
	if !ok {
		return corpusRecord{}, []string{"unknown set " + set}
	}
	var problems []string
	known := map[string]bool{}
	for _, f := range fields {
		known[f] = true
	}
	for _, k := range objKeys(r) {
		if !known[k] {
			problems = append(problems, fmt.Sprintf("unknown field %q", k))
		}
	}
	for _, f := range fields {
		if _, ok := objGet(r, f); !ok {
			problems = append(problems, fmt.Sprintf("missing field %q", f))
		}
	}
	rec := corpusRecord{family: family, modes: map[string]jsonObject{}}
	name, _ := objGet(r, "name")
	if rec.name, ok = name.(string); !ok {
		problems = append(problems, "name is not a string")
	}
	doc, _ := objGet(r, "document")
	if rec.document, ok = doc.(string); !ok {
		problems = append(problems, "document is not a string")
	}
	if fam, _ := objGet(r, "family"); fam != family {
		problems = append(problems, fmt.Sprintf("family %s is not its shard's (%s)", showJSON(fam), family))
	}
	for _, mode := range corpusModes {
		if m, ok := objGet(r, mode); ok {
			problems = append(problems, corpusModeProblems(mode, m)...)
			rec.modes[mode], _ = m.(jsonObject)
		}
	}
	return rec, problems
}

var familiesInReadme = regexp.MustCompile(`\((\d+) families:`)

// corpusShards lists a set's shards: a missing or empty set, or a set short
// of the families its README names, is an error.
func corpusShards(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("%s is missing: run `make testdata` (%v)", dir, err)
	}
	var shards []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
			shards = append(shards, e.Name())
		}
	}
	if len(shards) == 0 {
		return nil, fmt.Errorf("%s has no <family>.jsonl shard: run `make testdata`", dir)
	}
	readme, err := os.ReadFile(filepath.Join(dir, "README.md"))
	if err != nil {
		return nil, fmt.Errorf("%s has no README.md: %v", dir, err)
	}
	m := familiesInReadme.FindSubmatch(readme)
	if m == nil {
		return nil, fmt.Errorf("%s/README.md does not say how many families the set has", dir)
	}
	if n, _ := strconv.Atoi(string(m[1])); n != len(shards) {
		return nil, fmt.Errorf("%s: its README says %d families, the directory has %d shards (%s)", dir, n, len(shards), strings.Join(shards, ", "))
	}
	sort.Strings(shards)
	return shards, nil
}

// corpusShardRecords reads a shard: an empty shard, a duplicate name or a
// record with any problem is an error naming the record.
func corpusShardRecords(set, dir, shard string) ([]corpusRecord, error) {
	data, err := os.ReadFile(filepath.Join(dir, shard))
	if err != nil {
		return nil, err
	}
	family := strings.TrimSuffix(shard, ".jsonl")
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(data) == 0 {
		return nil, fmt.Errorf("%s/%s is empty", set, shard)
	}
	var out []corpusRecord
	seen := map[string]bool{}
	for i, line := range lines {
		rec, problems := readCorpusRecord(set, family, line)
		at := fmt.Sprintf("%s/%s line %d", set, shard, i+1)
		if rec.name != "" {
			at += " (" + rec.name + ")"
		}
		if len(problems) > 0 {
			return nil, fmt.Errorf("%s: %s", at, strings.Join(problems, "; "))
		}
		if seen[rec.name] {
			return nil, fmt.Errorf("%s: duplicate record name", at)
		}
		seen[rec.name] = true
		out = append(out, rec)
	}
	return out, nil
}

// ── go.hocon at the boundary ──────────────────────────────────────────

// corpusCategory is a go.hocon error as a corpora category, or "" when it is
// none of them. go.hocon raises an undefined substitution, a cycle, a
// concatenation of mismatched kinds (Lightbend's WrongType) and its own
// resolution bounds all as a ResolveError, told apart by the message.
func corpusCategory(err error) string {
	var pe *hocon.ParseError
	var re *hocon.ResolveError
	switch {
	case errors.Is(err, hocon.ErrNotResolved):
		return "NotResolved"
	case errors.As(err, &pe):
		if strings.HasPrefix(pe.Message, "cannot concatenate ") {
			return "TypeError"
		}
		return "parse"
	case errors.As(err, &re):
		m := re.Message
		switch {
		case m == "unresolved substitution", m == "unresolved self-referential substitution":
			// a self-reference with no prior value is undefined, not a cycle
			return "ResolveError"
		case m == "circular reference detected":
			return "CycleError"
		case strings.HasPrefix(m, "cannot concatenate "):
			return "TypeError"
		case m == "substitution cycle too complex to resolve", strings.HasPrefix(m, "resolved value too large: "):
			// go.hocon's own bounds on a resolve: its resolution-limit class,
			// though they do not fire where the model's §10.3 limits do.
			return "ResolutionLimit"
		}
	}
	return ""
}

// corpusScalar is a scalar as JSON writes it: a number as an int64 or a
// float64 (its text when it is neither), a boolean, nil, or the string.
func corpusScalar(s *resolver.ScalarVal) any {
	switch s.Type {
	case resolver.ScalarNumber:
		if i, err := strconv.ParseInt(s.Raw, 10, 64); err == nil {
			return i
		}
		if f, err := strconv.ParseFloat(s.Raw, 64); err == nil {
			return f
		}
		return s.Raw
	case resolver.ScalarBoolean:
		return s.Raw == "true"
	case resolver.ScalarNull:
		return nil
	}
	return s.Raw
}

// corpusValue is a resolved value as JSON, keys in order and as written (the
// strict `value`).
func corpusValue(v resolver.Val) any {
	switch t := v.(type) {
	case *resolver.ObjectVal:
		out := jsonObject{}
		for _, k := range t.Keys() {
			e, _ := t.Get(k)
			out = append(out, jsonField{Key: k, Value: corpusValue(e)})
		}
		return out
	case *resolver.ArrayVal:
		out := make([]any, len(t.Elements))
		for i, e := range t.Elements {
			out[i] = corpusValue(e)
		}
		return out
	case *resolver.ScalarVal:
		return corpusScalar(t)
	}
	return jsonObject{{Key: "$other", Value: fmt.Sprintf("%T", v)}}
}

// corpusKeptForm is go.hocon's kept form of v in the corpora's encoding
// (README "keptForm"): a substitution kept unresolved is {"$subst":
// "${a.b}"} ("${?a.b}" when optional), a kept concatenation {"$concat":
// [pieces]}, and a key that starts with "$" gets one more. go.hocon keeps one
// entry per key, so it never writes "$stack" or "$merge". Anything else is
// {"$other": its type}.
func corpusKeptForm(v resolver.Val) any {
	if path, optional, ok := resolver.KeptSubst(v); ok {
		opt := ""
		if optional {
			opt = "?"
		}
		return jsonObject{{Key: "$subst", Value: "${" + opt + strings.Join(path, ".") + "}"}}
	}
	if pieces, ok := resolver.KeptConcat(v); ok {
		out := make([]any, len(pieces))
		for i, p := range pieces {
			out[i] = corpusKeptForm(p)
		}
		return jsonObject{{Key: "$concat", Value: out}}
	}
	switch t := v.(type) {
	case *resolver.ObjectVal:
		out := jsonObject{}
		for _, k := range t.Keys() {
			e, _ := t.Get(k)
			key := k
			if strings.HasPrefix(k, "$") {
				key = "$" + k
			}
			out = append(out, jsonField{Key: key, Value: corpusKeptForm(e)})
		}
		return out
	case *resolver.ArrayVal:
		out := make([]any, len(t.Elements))
		for i, e := range t.Elements {
			out[i] = corpusKeptForm(e)
		}
		return out
	case *resolver.ScalarVal:
		return corpusScalar(t)
	}
	return jsonObject{{Key: "$other", Value: fmt.Sprintf("%T", v)}}
}

// corpusKeptWeight is the written-out weight of go.hocon's kept form by the
// corpora's rule (README "keptWeight", resolution-model §10.3): a scalar 1 +
// ⌊UTF-8 bytes of its text / 16⌋, a list 1 + its items, an object 1 + its
// fields, a kept concatenation 1 + its pieces, a kept substitution 1.
// go.hocon has no §10.3 weigher of its own. The model also weighs an object
// a substitution returned (§5.5) as the object it wraps, where its kept form
// shows the substitution; go.hocon keeps no such wrapper, so there the
// weight differs and the record fails on it.
func corpusKeptWeight(v resolver.Val) int {
	if _, _, ok := resolver.KeptSubst(v); ok {
		return 1
	}
	if pieces, ok := resolver.KeptConcat(v); ok {
		n := 1
		for _, p := range pieces {
			n += corpusKeptWeight(p)
		}
		return n
	}
	switch t := v.(type) {
	case *resolver.ObjectVal:
		n := 1
		for _, k := range t.Keys() {
			e, _ := t.Get(k)
			n += corpusKeptWeight(e)
		}
		return n
	case *resolver.ArrayVal:
		n := 1
		for _, e := range t.Elements {
			n += corpusKeptWeight(e)
		}
		return n
	case *resolver.ScalarVal:
		return 1 + len(t.Raw)/16
	}
	return 1
}

// corpusGetter is the getter probe (docs/fixture-conventions.md "Getter
// assertions"), the string getter first.
func corpusGetter(cfg *hocon.Config, path string) (any, error) {
	s, err := cfg.GetStringE(path)
	if err != nil {
		var ce *hocon.ConfigError
		switch {
		case errors.Is(err, hocon.ErrNotResolved):
			return jsonObject{{Key: "error", Value: "NotResolved"}}, nil
		case errors.As(err, &ce) && ce.Message == "key not found":
			return jsonObject{{Key: "missing", Value: true}}, nil
		case errors.As(err, &ce) && strings.HasPrefix(ce.Message, "expected scalar, got "):
			return jsonObject{{Key: "error", Value: "TypeError"}}, nil
		}
		return nil, err
	}
	sv, err := hocon.ScalarAt_ForTest(cfg, path)
	if err != nil {
		return nil, err
	}
	if sv.Raw != s {
		return nil, fmt.Errorf("GetStringE read %q, the scalar there is %q", s, sv.Raw)
	}
	return jsonObject{{Key: "value", Value: corpusScalar(sv)}}, nil
}

type corpusFailure struct {
	kind   failureKind
	detail string
}

// corpusModeFailures resolves the document in one mode, the system
// environment off, and compares it with the mode's expected outcome.
func corpusModeFailures(mode string, want jsonObject, document string) []corpusFailure {
	var out []corpusFailure
	fail := func(k failureKind, format string, args ...any) {
		out = append(out, corpusFailure{k, mode + " " + fmt.Sprintf(format, args...)})
	}
	cfg, err := hocon.ParseStringWithOptions(document, hocon.DefaultParseOptions().WithResolveSubstitutions(false))
	if err == nil {
		cfg, err = cfg.Resolve(hocon.DefaultResolveOptions().
			WithUseSystemEnvironment(false).WithAllowUnresolved(mode == "allowUnresolved"))
	}
	outcome, _ := objGet(want, "outcome")
	if err != nil {
		got := corpusCategory(err)
		if outcome == "value" {
			fail(failStepError, "outcome: want a value, got %q (%s)", got, clip(err.Error()))
		} else if c, _ := objGet(want, "category"); c != got {
			fail(failErrorCategory, "category: want %v, got %q (%s)", c, got, clip(err.Error()))
		}
		return out
	}
	if outcome == "error" {
		c, _ := objGet(want, "category")
		fail(failErrorExpected, "outcome: want %v, got a value", c)
		return out
	}
	compare := func(k failureKind, what string, w, g any) {
		if showJSON(g) != showJSON(w) {
			fail(k, "%s: want %s, got %s", what, clip(showJSON(w)), clip(showJSON(g)))
		}
	}
	root := hocon.Root_ForTest(cfg)
	if mode == "strict" {
		v, _ := objGet(want, "value")
		compare(failJSON, "value", v, corpusValue(root))
		return out
	}
	r, _ := objGet(want, "isResolved")
	compare(failIsResolved, "isResolved", r, cfg.IsResolved())
	g, _ := objGet(want, "getters")
	for _, f := range g.(jsonObject) {
		got, err := corpusGetter(cfg, f.Key)
		if err != nil {
			fail(failGetter, "getter %s: want %s, got %v", f.Key, showJSON(f.Value), err)
			continue
		}
		compare(failGetter, "getter "+f.Key, f.Value, got)
	}
	kf, _ := objGet(want, "keptForm")
	compare(failKeptForm, "keptForm", kf, corpusKeptForm(root))
	kw, _ := objGet(want, "keptWeight")
	compare(failKeptWeight, "keptWeight", kw, int64(corpusKeptWeight(root)))
	return out
}

// corpusRecordFailures runs both modes, each within its budget: a mode
// still running at the budget fails and is left behind.
func corpusRecordFailures(rec corpusRecord, budget time.Duration) []corpusFailure {
	return corpusRecordFailuresBy(rec, budget, corpusModeFailures)
}

// corpusRecordFailuresBy is corpusRecordFailures with the mode's run given.
func corpusRecordFailuresBy(rec corpusRecord, budget time.Duration, run func(mode string, want jsonObject, document string) []corpusFailure) []corpusFailure {
	var out []corpusFailure
	for _, mode := range corpusModes {
		done := make(chan []corpusFailure, 1)
		go func() {
			defer func() {
				if p := recover(); p != nil {
					done <- []corpusFailure{{failOther, fmt.Sprintf("%s: panic: %v", mode, p)}}
				}
			}()
			done <- run(mode, rec.modes[mode], rec.document)
		}()
		select {
		case f := <-done:
			out = append(out, f...)
		case <-time.After(budget):
			out = append(out, corpusFailure{failTimeout, fmt.Sprintf("%s: still running after %v", mode, budget)})
		}
	}
	return out
}

// ── known gaps ────────────────────────────────────────────────────────

// corpusFamilyGap is a family whose failures are all of the listed kinds:
// `failing` records fail, each only with listed kinds, and every listed kind
// occurs. `digest` pins which records fail and with which kinds
// (corpusFailingDigest), so any record that starts or stops failing, or
// fails with another set of kinds, fails the run, even where the count stays
// the same: the table is the port checklist. `notRun` gaps the whole family
// without running it (too slow for CI before the port).
type corpusFamilyGap struct {
	knownGap
	failing int
	digest  string
	notRun  bool
}

// corpusFailingPin is a family's failing records on one xx.hocon tree: how
// many fail, and their corpusFailingDigest.
type corpusFailingPin struct {
	failing int
	digest  string
}

// corpusGappedRecords are the records a family gap covers (those without a
// record gap of their own), with their results.
func corpusGappedRecords(recordGaps map[string]knownGap, recs []corpusRecord, results [][]corpusFailure) ([]corpusRecord, [][]corpusFailure) {
	var gapped []corpusRecord
	var gappedResults [][]corpusFailure
	for i, rec := range recs {
		if _, ok := recordGaps[rec.name]; !ok {
			gapped = append(gapped, rec)
			gappedResults = append(gappedResults, results[i])
		}
	}
	return gapped, gappedResults
}

// corpusFailingLines are the family's failing records, each written
// "name: kinds", sorted: what corpusFailingDigest pins, and what a digest
// mismatch lists so the change can be read against the previous list.
func corpusFailingLines(recs []corpusRecord, results [][]corpusFailure) []string {
	var lines []string
	for i, r := range recs {
		if len(results[i]) > 0 {
			lines = append(lines, r.name+": "+kindNames(kindSet(results[i])))
		}
	}
	sort.Strings(lines)
	return lines
}

// corpusFailingDigest is a digest of corpusFailingLines.
func corpusFailingDigest(recs []corpusRecord, results [][]corpusFailure) string {
	sum := sha256.Sum256([]byte(strings.Join(corpusFailingLines(recs, results), "\n")))
	return hex.EncodeToString(sum[:8])
}

// corpusRecordGaps are records gapped one by one (a family whose failures are
// mixed), each with exactly its kinds (record gaps win over a family gap).
var corpusRecordGaps = map[string]knownGap{}

// corpusFamilyGaps, by set and family.
//
// The table is the port checklist of o3co/xx.hocon#67 for go.hocon: every
// family but dup-per-level has records go.hocon does not resolve as the
// reference model does, and every failure is of the window go.hocon has not
// ported yet (the stacks it keeps, its getters on a kept result, its cycle
// and undefined-substitution outcomes, its concatenation joins). Each entry:
// every kind the family's failing records fail with, how many fail, and the
// digest of which fail with which kinds (corpusFailingDigest). The counts
// and digests are those on the xx.hocon#188 tree (window step (b)); for the
// families #188 changes, corpusPreStepB pins the tree before it.
var corpusFamilyGaps = map[string]corpusFamilyGap{
	"concat-join-set/armed":             {knownGap{corpusSlowGap, []failureKind{failTimeout}}, 0, "", true},
	"concat-join-set/duplicate":         {knownGap{corpusSlowGap, []failureKind{failTimeout}}, 0, "", true},
	"concat-join-set/flagged":           {knownGap{corpusPortGap, []failureKind{failErrorExpected, failJSON, failGetter, failKeptForm, failKeptWeight}}, 991, "daece53307341621", false},
	"concat-join-set/kept":              {knownGap{corpusPortGap, []failureKind{failErrorExpected, failErrorCategory, failGetter, failKeptForm, failKeptWeight}}, 991, "33809206d87dd4fa", false},
	"concat-join-set/lookback":          {knownGap{corpusPortGap, []failureKind{failStepError, failErrorExpected, failErrorCategory, failJSON, failIsResolved, failGetter, failKeptForm, failKeptWeight}}, 859, "9540752955b70a4e", false},
	"concat-join-set/precedence":        {knownGap{corpusPortGap, []failureKind{failErrorExpected, failGetter, failKeptForm, failKeptWeight}}, 519, "aa900f3e0350d7fd", false},
	"concat-join-set/restriction":       {knownGap{corpusPortGap, []failureKind{failStepError, failErrorExpected, failJSON, failIsResolved, failGetter, failKeptForm, failKeptWeight}}, 888, "b39614852bcc88a7", false},
	"concat-join-set/rule0":             {knownGap{corpusPortGap, []failureKind{failErrorExpected, failJSON, failGetter, failKeptForm, failKeptWeight}}, 546, "c3485c0e1ad06d9b", false},
	"sibling-set/i1-lazy-merge":         {knownGap{corpusPortGap, []failureKind{failStepError, failErrorExpected, failErrorCategory, failJSON, failIsResolved, failGetter, failKeptForm, failKeptWeight}}, 319, "316b96e7b079256d", false},
	"sibling-set/i10-deep-path":         {knownGap{corpusPortGap, []failureKind{failStepError, failErrorExpected, failErrorCategory, failJSON, failIsResolved, failGetter, failKeptForm, failKeptWeight}}, 373, "891023ab9af1b4c1", false},
	"sibling-set/i2-restricted-overlay": {knownGap{corpusPortGap, []failureKind{failStepError, failErrorExpected, failErrorCategory, failJSON, failIsResolved, failGetter, failKeptForm, failKeptWeight}}, 432, "f56001053c00072c", false},
	"sibling-set/i3-look-back":          {knownGap{corpusPortGap, []failureKind{failStepError, failErrorExpected, failErrorCategory, failJSON, failIsResolved, failGetter, failKeptForm, failKeptWeight}}, 373, "26b958f3a422f7d9", false},
	"sibling-set/i4-memo-journal":       {knownGap{corpusPortGap, []failureKind{failStepError, failErrorExpected, failErrorCategory, failJSON, failIsResolved, failGetter, failKeptForm, failKeptWeight}}, 375, "282a20c4bd1cc911", false},
	"sibling-set/i5-patch":              {knownGap{corpusPortGap, []failureKind{failStepError, failErrorExpected, failErrorCategory, failJSON, failIsResolved, failGetter, failKeptForm, failKeptWeight}}, 408, "2e69690efd82f08b", false},
	"sibling-set/i6-overlay-keys":       {knownGap{corpusPortGap, []failureKind{failStepError, failErrorExpected, failErrorCategory, failJSON, failIsResolved, failGetter, failKeptForm, failKeptWeight}}, 355, "fcbbaa4be6a2226b", false},
	"sibling-set/i7-carries":            {knownGap{corpusPortGap, []failureKind{failStepError, failErrorExpected, failErrorCategory, failJSON, failIsResolved, failGetter, failKeptForm, failKeptWeight}}, 424, "d48dbbd11d2f63ca", false},
	"sibling-set/i8-parse-writes":       {knownGap{corpusPortGap, []failureKind{failStepError, failErrorExpected, failErrorCategory, failJSON, failIsResolved, failGetter, failKeptForm, failKeptWeight}}, 217, "8536ea480838b252", false},
	"sibling-set/i9-self-fold":          {knownGap{corpusPortGap, []failureKind{failStepError, failErrorExpected, failErrorCategory, failJSON, failIsResolved, failGetter, failKeptForm, failKeptWeight}}, 343, "64f0f54d2f2f551e", false},
	"sibling-set/j10-document-list":     {knownGap{corpusPortGap, []failureKind{failStepError, failErrorExpected, failErrorCategory, failJSON, failIsResolved, failGetter, failKeptForm, failKeptWeight}}, 765, "4eafc3112871c458", false},
	"sibling-set/ts249":                 {knownGap{corpusPortGap, []failureKind{failStepError, failErrorExpected, failErrorCategory, failJSON, failIsResolved, failGetter, failKeptForm, failKeptWeight}}, 3971, "5d2449731491aa2e", false},
}

// corpusPreStepB pins, by family, the failing records on an xx.hocon tree
// from before o3co/xx.hocon#188 (window step (b), E23 rule 1: 496 records of
// these families change their expected outcome), where corpusFamilyGaps pins
// them on the #188 tree. Until #188 merges, CI fetches either tree, so each
// of these families matches exactly one of its two pins, and all of them the
// same tree (TestModelCorpora); any other set of failing records fails the
// run. Remove this table once #188 merges.
var corpusPreStepB = map[string]corpusFailingPin{
	"sibling-set/i1-lazy-merge":         {343, "5dce7c5b3be55ecd"},
	"sibling-set/i10-deep-path":         {354, "587e5d1f9bf3b0dc"},
	"sibling-set/i2-restricted-overlay": {431, "7d39e7f189bd242a"},
	"sibling-set/i4-memo-journal":       {374, "9d76b4b2ebb9420c"},
	"sibling-set/i5-patch":              {408, "fa8f5f2cf3554076"},
	"sibling-set/i6-overlay-keys":       {367, "2121ae66510e7139"},
	"sibling-set/i7-carries":            {425, "9edba96a3037faef"},
	"sibling-set/i9-self-fold":          {343, "87025f3f28282e4c"},
	"sibling-set/j10-document-list":     {766, "7f57079d75feba92"},
	"sibling-set/ts249":                 {3932, "bcfeb33ed905f158"},
}

// The two trees a family with a corpusPreStepB pin can match.
const (
	corpusTreePreStepB = "pre-step-(b) (xx.hocon#188 not merged)"
	corpusTreeStepB    = "step (b) (xx.hocon#188)"
)

// corpusPortGap: the failures of a family go.hocon runs.
const corpusPortGap = "pending the o3co/xx.hocon#67 window port (docs/resolution-model.md): go.hocon resolves these " +
	"documents with its own resolver, not the reference model's"

// corpusSlowGap: families go.hocon resolves too slowly to run in CI.
const corpusSlowGap = "pending the o3co/xx.hocon#67 window port: without its §10.2 cost bounds and §10.3 limits, " +
	"go.hocon spends minutes on these families (duplicate-join rings, armed joins), too long for CI, so they are not run"

func kindSet(fs []corpusFailure) map[failureKind]bool {
	s := map[failureKind]bool{}
	for _, f := range fs {
		s[f.kind] = true
	}
	return s
}

func kindName(k failureKind) string { return k.String() }

func kindNames(s map[failureKind]bool) string {
	var names []string
	for k := range s {
		names = append(names, kindName(k))
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func showFailures(fs []corpusFailure) string {
	var b strings.Builder
	for _, f := range fs {
		fmt.Fprintf(&b, "\n    %s: %s", kindName(f.kind), f.detail)
	}
	return b.String()
}

// recordGapVerdict: "" when the record fails with exactly its gap's kinds.
func recordGapVerdict(name string, gap knownGap, fs []corpusFailure) string {
	if len(fs) == 0 {
		return fmt.Sprintf("%s: listed as a known gap but passes — remove the entry (%s)", name, gap.reason)
	}
	want := map[failureKind]bool{}
	for _, k := range gap.kinds {
		want[k] = true
	}
	got := kindSet(fs)
	if kindNames(got) != kindNames(want) {
		return fmt.Sprintf("%s: known gap lists %s, the record fails with %s (%s)%s", name, kindNames(want), kindNames(got), gap.reason, showFailures(fs))
	}
	return ""
}

// ── the corpus ────────────────────────────────────────────────────────

func TestModelCorpora(t *testing.T) {
	entries, err := os.ReadDir(modelCorporaDir)
	if err != nil {
		t.Fatalf("%s is missing: run `make testdata` (%v)", modelCorporaDir, err)
	}
	var sets []string
	for _, e := range entries {
		if e.IsDir() {
			sets = append(sets, e.Name())
		}
	}
	var want []string
	for s := range corpusRecordFields {
		want = append(want, s)
	}
	sort.Strings(sets)
	sort.Strings(want)
	if strings.Join(sets, ",") != strings.Join(want, ",") {
		t.Fatalf("%s holds the sets %v, not %v", modelCorporaDir, sets, want)
	}
	names := map[string]string{}
	families := map[string]bool{}
	trees := map[string][]string{} // tree → the families with a corpusPreStepB pin that match it
	for _, set := range want {
		dir := filepath.Join(modelCorporaDir, set)
		shards, err := corpusShards(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, shard := range shards {
			recs, err := corpusShardRecords(set, dir, shard)
			if err != nil {
				t.Fatal(err)
			}
			family := set + "/" + strings.TrimSuffix(shard, ".jsonl")
			families[family] = true
			for _, r := range recs {
				if prev, dup := names[r.name]; dup {
					t.Fatalf("record %s is in %s and %s/%s: a gap names one record", r.name, prev, set, shard)
				}
				names[r.name] = set + "/" + shard
			}
			t.Run(family, func(t *testing.T) {
				if tree := runCorpusFamily(t, family, recs); tree != "" {
					t.Logf("the failing records match the %s tree", tree)
					trees[tree] = append(trees[tree], family)
				}
			})
		}
	}
	if len(trees) > 1 {
		t.Errorf("the fetched corpora mix xx.hocon trees: %s match the %s tree, %s the %s tree — fetch one commit with `make testdata`",
			strings.Join(trees[corpusTreePreStepB], ", "), corpusTreePreStepB, strings.Join(trees[corpusTreeStepB], ", "), corpusTreeStepB)
	}
	for name := range corpusRecordGaps {
		if _, ok := names[name]; !ok {
			t.Errorf("known gap %s names no published record — fix or remove the entry", name)
		}
	}
	for family := range corpusFamilyGaps {
		if !families[family] {
			t.Errorf("known gap %s names no published family — fix or remove the entry", family)
		}
	}
	for family := range corpusPreStepB {
		if g, ok := corpusFamilyGaps[family]; !ok || g.notRun {
			t.Errorf("corpusPreStepB pins %s, which has no family gap that runs — fix or remove the entry", family)
		}
	}
}

// runCorpusFamily runs a family and judges it against its gaps. For a family
// with a corpusPreStepB pin that passes the judgement, it returns the tree
// the family matched; otherwise "".
func runCorpusFamily(t *testing.T, family string, recs []corpusRecord) string {
	fgap, gapped := corpusFamilyGaps[family]
	if gapped && fgap.notRun {
		if err := checkGapEntry(fgap.knownGap); err != nil {
			t.Fatalf("known gap %s: %v: fix the entry", family, err)
		}
		t.Skipf("known gap, not run: %d records (%s)", len(recs), fgap.reason)
	}
	results := make([][]corpusFailure, len(recs))
	for i, rec := range recs {
		results[i] = corpusRecordFailures(rec, corpusBudget)
	}
	var gap *corpusFamilyGap
	if gapped {
		gap = &fgap
	}
	var pre *corpusFailingPin
	if pin, ok := corpusPreStepB[family]; ok {
		pre = &pin
	}
	problems := corpusFamilyProblems(family, gap, pre, corpusRecordGaps, recs, results)
	for _, p := range problems {
		t.Error(p)
	}
	if gap == nil || pre == nil || len(problems) > 0 {
		return ""
	}
	return corpusFamilyTree(pre, corpusRecordGaps, recs, results)
}

// corpusFamilyTree is the tree a family's failing records match: the
// pre-step-(b) tree when their digest is the family's corpusPreStepB pin
// (pre), else the step (b) tree.
func corpusFamilyTree(pre *corpusFailingPin, recordGaps map[string]knownGap, recs []corpusRecord, results [][]corpusFailure) string {
	if pre != nil && corpusFailingDigest(corpusGappedRecords(recordGaps, recs, results)) == pre.digest {
		return corpusTreePreStepB
	}
	return corpusTreeStepB
}

// corpusFamilyProblems judges a family's results against its gaps: nil when
// every record passes or fails exactly as a gap says. pre is the family's
// corpusPreStepB pin, or nil: with it, the failing records may match either
// the family gap's pin or pre.
func corpusFamilyProblems(family string, fgap *corpusFamilyGap, pre *corpusFailingPin, recordGaps map[string]knownGap, recs []corpusRecord, results [][]corpusFailure) []string {
	var out []string
	if fgap != nil {
		if err := checkGapEntry(fgap.knownGap); err != nil {
			return []string{fmt.Sprintf("known gap %s: %v: fix the entry", family, err)}
		}
	}
	failing := 0
	seen := map[failureKind]bool{}
	listed := map[failureKind]bool{}
	if fgap != nil {
		for _, k := range fgap.kinds {
			listed[k] = true
		}
	}
	for i, rec := range recs {
		fs := results[i]
		if gap, ok := recordGaps[rec.name]; ok {
			if err := checkGapEntry(gap); err != nil {
				out = append(out, fmt.Sprintf("known gap %s: %v: fix the entry", rec.name, err))
			} else if v := recordGapVerdict(rec.name, gap, fs); v != "" {
				out = append(out, v)
			}
			continue
		}
		if len(fs) == 0 {
			continue
		}
		if fgap == nil {
			out = append(out, fmt.Sprintf("%s: failed checks:%s", rec.name, showFailures(fs)))
			continue
		}
		failing++
		for k := range kindSet(fs) {
			seen[k] = true
			if !listed[k] {
				out = append(out, fmt.Sprintf("%s: fails with %s, which the family's known gap does not list (%s)%s", rec.name, kindName(k), fgap.reason, showFailures(fs)))
			}
		}
	}
	if fgap == nil {
		return out
	}
	if failing == 0 {
		return append(out, fmt.Sprintf("%s: listed as a known gap but every record passes — remove the entry (%s)", family, fgap.reason))
	}
	gapped, gappedResults := corpusGappedRecords(recordGaps, recs, results)
	// The pin to match: the corpusPreStepB pin on the pre-step-(b) tree, else
	// the family gap's own.
	pin, pinned := corpusFailingPin{fgap.failing, fgap.digest}, fgap.digest
	d := corpusFailingDigest(gapped, gappedResults)
	if pre != nil {
		if d == pre.digest {
			pin = *pre
		}
		pinned = fmt.Sprintf("%s on the %s tree, %s on the %s tree", fgap.digest, corpusTreeStepB, pre.digest, corpusTreePreStepB)
	}
	if failing != pin.failing {
		out = append(out, fmt.Sprintf("%s: known gap says %d records fail, %d do — update the count (%s)", family, pin.failing, failing, fgap.reason))
	}
	if d != pin.digest {
		out = append(out, fmt.Sprintf("%s: the failing records changed (digest %s, now %s, %d records): a record started or stopped failing, or fails with other kinds — update the entry (%s); they are now:\n%s",
			family, pinned, d, failing, fgap.reason, strings.Join(corpusFailingLines(gapped, gappedResults), "\n")))
	}
	var closed []string
	for k := range listed {
		if !seen[k] {
			closed = append(closed, kindName(k))
		}
	}
	sort.Strings(closed)
	for _, k := range closed {
		out = append(out, fmt.Sprintf("%s: the known gap lists %s, which no record fails with any more — remove it (%s)", family, k, fgap.reason))
	}
	return out
}

// ── the runner's guards, on synthetic sets ────────────────────────────

func corpusTestRecord(fields string) string {
	return `{"name": "f_0001", "family": "f", "document": "a = 1\n", ` + fields +
		`"strict": {"outcome": "value", "value": {"a": 1}}, ` +
		`"allowUnresolved": {"outcome": "value", "isResolved": true, "getters": {"a": {"value": 1}}, "keptForm": {"a": 1}, "keptWeight": 2}}`
}

func TestModelCorporaGuards(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	wantErr := func(err error, want string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want one containing %q", err, want)
		}
	}
	_, err := corpusShards(filepath.Join(dir, "absent"))
	wantErr(err, "is missing: run `make testdata`")
	_, err = corpusShards(dir)
	wantErr(err, "has no <family>.jsonl shard")
	write("f.jsonl", corpusTestRecord("")+"\n")
	write("README.md", "(2 families: f, g)\n")
	_, err = corpusShards(dir)
	wantErr(err, "README says 2 families, the directory has 1 shards")
	write("README.md", "(1 families: f)\n")
	if shards, err := corpusShards(dir); err != nil || len(shards) != 1 {
		t.Errorf("corpusShards = %v, %v", shards, err)
	}
	write("f.jsonl", "")
	_, err = corpusShardRecords("concat-join-set", dir, "f.jsonl")
	wantErr(err, "is empty")
	write("f.jsonl", corpusTestRecord("")+"\n"+strings.Replace(corpusTestRecord(`"extra": 1, `), "f_0001", "f_0002", 1)+"\n")
	_, err = corpusShardRecords("concat-join-set", dir, "f.jsonl")
	wantErr(err, `f.jsonl line 2 (f_0002): unknown field "extra"`)

	problems := func(set, line string) string {
		_, p := readCorpusRecord(set, "f", line)
		return strings.Join(p, "; ")
	}
	for _, c := range []struct{ set, line, want string }{
		{"concat-join-set", corpusTestRecord(""), ""},
		{"concat-join-set", corpusTestRecord(`"lbStatus": {}, `), `unknown field "lbStatus"`},
		{"sibling-set", corpusTestRecord(""), `missing field "lbStatus"`},
		{"concat-join-set", strings.Replace(corpusTestRecord(""), `"outcome": "value", "value": {"a": 1}`, `"outcome": "error", "category": "Other"`, 1), `strict: unknown category "Other"`},
		{"concat-join-set", strings.Replace(corpusTestRecord(""), `"family": "f"`, `"family": "g"`, 1), `family "g" is not its shard's (f)`},
		{"concat-join-set", `{"a": 1, "a": 2}`, `duplicate key "a"`},
		{"concat-join-set", `[]`, "not a JSON object"},
	} {
		if got := problems(c.set, c.line); (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: problems = %q, want %q", c.line, got, c.want)
		}
	}

	rec := func(line string) corpusRecord {
		r, p := readCorpusRecord("concat-join-set", "f", line)
		if len(p) > 0 {
			t.Fatal(p)
		}
		return r
	}
	kinds := func(fs []corpusFailure) string { return kindNames(kindSet(fs)) }
	if fs := corpusRecordFailures(rec(corpusTestRecord("")), corpusBudget); len(fs) != 0 {
		t.Errorf("a record as the model gives it fails:%s", showFailures(fs))
	}
	// Key order is compared: {"b", "a"} is not {"a", "b"}.
	off := rec(strings.Replace(strings.Replace(corpusTestRecord(""), `a = 1\n`, `b = 2\na = 1\n`, 1), `"value": {"a": 1}`, `"value": {"a": 1, "b": 2}`, 1))
	if got := kinds(corpusRecordFailures(off, corpusBudget)); got != "JSON, kept form, kept weight" {
		t.Errorf("kinds = %q", got)
	}
	if got := kinds(corpusRecordFailures(rec(strings.Replace(corpusTestRecord(""), `a = 1\n`, `a = ${b}\n`, 1)), corpusBudget)); got != "getter, isResolved, kept form, step error" {
		t.Errorf("kinds = %q", got)
	}
	// A mode that does not return within the budget fails the record. The
	// stand-in blocks until the test ends, so nothing keeps running after it.
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	stuck := func(string, jsonObject, string) []corpusFailure { <-block; return nil }
	if fs := corpusRecordFailuresBy(rec(corpusTestRecord("")), time.Millisecond, stuck); len(fs) != 2 || fs[0].kind != failTimeout || fs[1].kind != failTimeout {
		t.Errorf("past the budget: failures =%s", showFailures(fs))
	}
	panics := func(string, jsonObject, string) []corpusFailure { panic("boom") }
	if fs := corpusRecordFailuresBy(rec(corpusTestRecord("")), corpusBudget, panics); len(fs) != 2 || fs[0].kind != failOther {
		t.Errorf("a panic: failures =%s", showFailures(fs))
	}

	// A family gap: the failing records (count and digest) and every listed kind are pinned.
	two := []corpusRecord{{name: "f_0001"}, {name: "f_0002"}}
	failed := [][]corpusFailure{{{failJSON, "d"}}, nil}
	fg := &corpusFamilyGap{knownGap: knownGap{"synthetic", []failureKind{failJSON}}, failing: 1, digest: corpusFailingDigest(two, failed)}
	if p := corpusFamilyProblems("f", fg, nil, nil, two, failed); len(p) != 0 {
		t.Errorf("problems = %q", p)
	}
	for _, c := range []struct {
		gap     *corpusFamilyGap
		results [][]corpusFailure
		want    string
	}{
		{nil, failed, "f_0001: failed checks:"},
		{fg, [][]corpusFailure{nil, nil}, "listed as a known gap but every record passes"},
		{fg, [][]corpusFailure{{{failJSON, "d"}}, {{failJSON, "d"}}}, "known gap says 1 records fail, 2 do"},
		{fg, [][]corpusFailure{{{failGetter, "d"}}, nil}, "fails with getter, which the family's known gap does not list"},
		{&corpusFamilyGap{knownGap: knownGap{"synthetic", []failureKind{failJSON, failGetter}}, failing: 1, digest: fg.digest}, failed, "lists getter, which no record fails with any more"},
		// The count stays, but another record fails: the digest tells.
		{fg, [][]corpusFailure{nil, {{failJSON, "d"}}}, "the failing records changed"},
		// The same record fails with another set of listed kinds.
		{&corpusFamilyGap{knownGap: knownGap{"synthetic", []failureKind{failJSON, failGetter}}, failing: 1, digest: fg.digest}, [][]corpusFailure{{{failJSON, "d"}, {failGetter, "d"}}, nil}, "the failing records changed"},
	} {
		if p := strings.Join(corpusFamilyProblems("f", c.gap, nil, nil, two, c.results), "\n"); !strings.Contains(p, c.want) {
			t.Errorf("problems = %q, want %q", p, c.want)
		}
	}
	// A family with a pre-step-(b) pin matches either pin, and nothing else.
	pre := [][]corpusFailure{nil, {{failJSON, "d"}}}
	pin := &corpusFailingPin{1, corpusFailingDigest(two, pre)}
	for _, c := range []struct {
		results [][]corpusFailure
		tree    string
	}{{failed, corpusTreeStepB}, {pre, corpusTreePreStepB}} {
		if p := corpusFamilyProblems("f", fg, pin, nil, two, c.results); len(p) != 0 {
			t.Errorf("%s tree: problems = %q", c.tree, p)
		}
		if got := corpusFamilyTree(pin, nil, two, c.results); got != c.tree {
			t.Errorf("tree = %q, want %q", got, c.tree)
		}
	}
	if p := strings.Join(corpusFamilyProblems("f", fg, pin, nil, two, [][]corpusFailure{{{failJSON, "d"}}, {{failJSON, "d"}}}), "\n"); !strings.Contains(p, "known gap says 1 records fail, 2 do") ||
		!strings.Contains(p, "the failing records changed (digest "+fg.digest+" on the "+corpusTreeStepB+" tree, "+pin.digest+" on the "+corpusTreePreStepB+" tree, now ") {
		t.Errorf("neither tree: problems = %q", p)
	}
	if p := corpusFamilyProblems("f", nil, nil, map[string]knownGap{"f_0002": {"synthetic", []failureKind{failJSON}}}, two, failed); len(p) != 2 || !strings.Contains(p[1], "f_0002: listed as a known gap but passes") {
		t.Errorf("problems = %q", p)
	}

	gap := knownGap{"synthetic", []failureKind{failJSON}}
	if v := recordGapVerdict("f_0001", gap, nil); !strings.Contains(v, "listed as a known gap but passes") {
		t.Errorf("verdict = %q", v)
	}
	if v := recordGapVerdict("f_0001", gap, []corpusFailure{{failJSON, "d"}}); v != "" {
		t.Errorf("verdict = %q", v)
	}
	if v := recordGapVerdict("f_0001", gap, []corpusFailure{{failJSON, "d"}, {failGetter, "d"}}); !strings.Contains(v, "the record fails with JSON, getter") {
		t.Errorf("verdict = %q", v)
	}
}

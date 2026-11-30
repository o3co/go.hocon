// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

// Package yamlscenario defines the Go-side types for the cross-impl E12
// scenario YAML schema (testdata/hocon/deferred-resolution/*.yaml).
//
// Schema reference:
//
//	testdata/hocon/deferred-resolution/README.md
package yamlscenario

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"
)

// Decode reads a scenario document and rejects any key the schema does not
// define, at every level (xx.hocon fixture-conventions, "Unknown keys"): a key
// a runner skips would pass without being checked.
//
// It also rejects an expect: key, or a getter key, whose value is null: yaml.v3
// leaves the field unset for a null without calling its unmarshaler, so the
// key would be present and unchecked. For the same reason it rejects a null
// getter entry (yaml.v3 drops it from the list), and a merge key (<<) anywhere
// in the document (a merge could bring in a null this check does not see).
//
// An expect: key whose value is empty ("" for json, errorCategory and
// errorContains, [] for getter) is rejected too: the decoded field reads as
// unset, so the key would be present and unchecked.
func Decode(data []byte) (Scenario, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return Scenario{}, fmt.Errorf("yamlscenario: %w", err)
	}
	if err := rejectNullExpectations(&root); err != nil {
		return Scenario{}, fmt.Errorf("yamlscenario: %w", err)
	}
	var sc Scenario
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&sc); err != nil {
		return Scenario{}, fmt.Errorf("yamlscenario: %w", err)
	}
	// A second document would go unread, and its keys unchecked.
	if err := dec.Decode(&yaml.Node{}); !errors.Is(err, io.EOF) {
		return Scenario{}, fmt.Errorf("yamlscenario: want one YAML document (%v)", err)
	}
	return sc, nil
}

// rejectNullExpectations fails on a null value directly under expect:, or
// directly in a getter entry (a null inside expectObject is a value), and on
// a null getter entry. It also fails on a merge key (<<) anywhere, since a
// merge could bring in a null this check does not see.
func rejectNullExpectations(root *yaml.Node) error {
	if len(root.Content) == 0 {
		return nil
	}
	if err := rejectMergeKeys(root); err != nil {
		return err
	}
	expect := mappingValue(root.Content[0], "expect")
	if expect == nil {
		return nil
	}
	if err := rejectNullValues(expect); err != nil {
		return err
	}
	if err := rejectEmptyExpectations(expect); err != nil {
		return err
	}
	if getter := mappingValue(expect, "getter"); getter != nil && getter.Kind == yaml.SequenceNode {
		for _, entry := range getter.Content {
			if e := deref(entry); isNull(e) {
				return fmt.Errorf("line %d: a getter entry is null", entry.Line)
			} else if err := rejectNullValues(e); err != nil {
				return err
			}
		}
	}
	return nil
}

// rejectEmptyExpectations fails on an expect: key whose empty value would
// decode as unset.
func rejectEmptyExpectations(expect *yaml.Node) error {
	for _, key := range []string{"json", "errorCategory", "errorContains"} {
		if v := mappingValue(expect, key); v != nil && v.Kind == yaml.ScalarNode && v.Value == "" {
			return fmt.Errorf("line %d: %s is empty", v.Line, key)
		}
	}
	if v := mappingValue(expect, "getter"); v != nil && v.Kind == yaml.SequenceNode && len(v.Content) == 0 {
		return fmt.Errorf("line %d: getter is empty", v.Line)
	}
	return nil
}

// mappingValue is the value of key in mapping m, or nil.
func mappingValue(m *yaml.Node, key string) *yaml.Node {
	m = deref(m)
	if m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if deref(m.Content[i]).Value == key {
			return deref(m.Content[i+1])
		}
	}
	return nil
}

// rejectNullValues fails on a key of mapping m whose value is null.
func rejectNullValues(m *yaml.Node) error {
	if m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if isNull(deref(m.Content[i+1])) {
			return fmt.Errorf("line %d: %s is null", m.Content[i].Line, deref(m.Content[i]).Value)
		}
	}
	return nil
}

// rejectMergeKeys fails on a merge key (<<) in any mapping under n.
func rejectMergeKeys(n *yaml.Node) error {
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].ShortTag() == "!!merge" {
				return fmt.Errorf("line %d: merge keys (<<) are not supported", n.Content[i].Line)
			}
		}
	}
	for _, c := range n.Content {
		if err := rejectMergeKeys(c); err != nil {
			return err
		}
	}
	return nil
}

func isNull(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" }

func deref(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

// Int is an integer written as a YAML integer. yaml.v3 would truncate 1.9
// into an int64; Int rejects anything but a plain !!int scalar (not quoted,
// not a block scalar), reached directly or through an alias.
type Int int64

// UnmarshalYAML implements yaml.Unmarshaler.
func (i *Int) UnmarshalYAML(node *yaml.Node) error {
	line := node.Line
	node = deref(node)
	notPlain := node.Style&^yaml.TaggedStyle != 0
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!int" || notPlain {
		return fmt.Errorf("line %d: want an integer, got %s %q", line, node.Tag, node.Value)
	}
	var v int64
	if err := node.Decode(&v); err != nil {
		return err
	}
	*i = Int(v)
	return nil
}

// IntList is a list of Int. yaml.v3 drops a null element of a []Int without
// calling Int's UnmarshalYAML; IntList decodes every element through Int.
type IntList []Int

// UnmarshalYAML implements yaml.Unmarshaler.
func (l *IntList) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.SequenceNode {
		return fmt.Errorf("line %d: want a list of integers, got %s", node.Line, node.ShortTag())
	}
	out := make(IntList, len(node.Content))
	for i, el := range node.Content {
		if err := out[i].UnmarshalYAML(el); err != nil {
			return err
		}
	}
	*l = out
	return nil
}

// Scenario is the top-level YAML document.
type Scenario struct {
	Description   string            `yaml:"description"`
	Xref          []string          `yaml:"xref,omitempty"`
	LightbendSkip bool              `yaml:"lightbendSkip,omitempty"`
	Sources       map[string]Source `yaml:"sources"`
	Build         []Step            `yaml:"build"`
	Expect        Expect            `yaml:"expect"`
}

type Source struct {
	ParseString       string         `yaml:"parseString,omitempty"`
	ParseOptions      *ParseOpts     `yaml:"parseOptions,omitempty"`
	FromMap           map[string]any `yaml:"fromMap,omitempty"`
	OriginDescription string         `yaml:"originDescription,omitempty"`
}

type ParseOpts struct {
	ResolveSubstitutions *bool  `yaml:"resolveSubstitutions,omitempty"`
	OriginDescription    string `yaml:"originDescription,omitempty"`
}

type Step struct {
	Op                   string `yaml:"op"`
	Source               string `yaml:"source,omitempty"` // for `take`, `resolveWith`
	This                 string `yaml:"this,omitempty"`
	Other                string `yaml:"other,omitempty"` // for `withFallback`
	Path                 string `yaml:"path,omitempty"`  // for `extract`
	AllowUnresolved      *bool  `yaml:"allowUnresolved,omitempty"`
	UseSystemEnvironment *bool  `yaml:"useSystemEnvironment,omitempty"`
	As                   string `yaml:"as"`
}

type Expect struct {
	Outcome       string         `yaml:"outcome"`
	JSON          string         `yaml:"json,omitempty"`
	IsResolved    *bool          `yaml:"isResolved,omitempty"`
	Getter        []GetterAssert `yaml:"getter,omitempty"`
	ErrorAt       *int           `yaml:"errorAt,omitempty"`
	ErrorCategory string         `yaml:"errorCategory,omitempty"`
	ErrorContains string         `yaml:"errorContains,omitempty"`
}

// GetterAssert is one getter expectation. Probe names the getter an
// ExpectError assertion probes with: "" (the string getter), "int" or "double".
type GetterAssert struct {
	Path         string         `yaml:"path"`
	Probe        string         `yaml:"probe,omitempty"`
	ExpectString *string        `yaml:"expectString,omitempty"`
	ExpectInt    *Int           `yaml:"expectInt,omitempty"`
	ExpectDouble *float64       `yaml:"expectDouble,omitempty"`
	ExpectObject map[string]any `yaml:"expectObject,omitempty"`
	ExpectArray  IntList        `yaml:"expectArray,omitempty"`
	ExpectError  string         `yaml:"expectError,omitempty"` // e.g. "NotResolved"
}

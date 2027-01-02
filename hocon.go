// Copyright 2026 1o1 Co. Ltd.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0

package hocon

import (
	"errors"
	"os"

	"github.com/o3co/go.hocon/internal/parser"
	"github.com/o3co/go.hocon/internal/resolver"
)

// ParseString parses a HOCON string and returns a fully resolved Config.
// Equivalent to ParseStringWithOptions(input, DefaultParseOptions()).
func ParseString(input string) (*Config, error) {
	return parseWithOptions(input, "", DefaultParseOptions())
}

// ParseFile parses a HOCON file and returns a fully resolved Config.
// Equivalent to ParseFileWithOptions(path, DefaultParseOptions()).
func ParseFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &ParseError{Message: err.Error(), FilePath: path}
	}
	return parseWithOptions(string(data), path, DefaultParseOptions())
}

// ParseStringWithOptions parses a HOCON string and returns a Config that is
// either fully resolved (opts.ResolveSubstitutions()=true, default) or possibly
// unresolved (opts.ResolveSubstitutions()=false).  See E12 for the deferred-
// resolution lifecycle.
func ParseStringWithOptions(input string, opts ParseOptions) (*Config, error) {
	return parseWithOptions(input, "", opts)
}

// ParseFileWithOptions parses a HOCON file and returns a Config per opts.
func ParseFileWithOptions(path string, opts ParseOptions) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &ParseError{Message: err.Error(), FilePath: path}
	}
	return parseWithOptions(string(data), path, opts)
}

func parseWithOptions(input, filePath string, opts ParseOptions) (*Config, error) {
	if !opts.initialized {
		opts = DefaultParseOptions()
	}
	ast, err := parser.Parse(input)
	if err != nil {
		// S3.5: an array-root document parsed successfully — the rejection is
		// a TYPE error at the Config boundary (Lightbend WrongType analog),
		// not a syntax error, so it maps to ConfigError rather than ParseError.
		if errors.Is(err, parser.ErrArrayAtRoot) {
			msg := err.Error()
			if filePath != "" {
				msg = filePath + ": " + msg
			} else if od := opts.OriginDescription(); od != "" {
				msg = od + ": " + msg
			}
			return nil, &ConfigError{Message: msg}
		}
		pe := &ParseError{FilePath: filePath}
		if filePath == "" {
			pe.OriginDescription = opts.OriginDescription()
		}
		var parserErr *parser.Error
		if errors.As(err, &parserErr) {
			pe.Message = parserErr.Message
			pe.Line = parserErr.Line
			pe.Col = parserErr.Col
		} else {
			pe.Message = err.Error()
		}
		return nil, pe
	}
	baseDir := ""
	if filePath != "" {
		baseDir = dirOf(filePath)
	}
	resolveOpts := resolver.Options{
		BaseDir:              baseDir,
		PackageLookup:        globalRegistry.lookup,
		UseSystemEnvironment: true, // fused path: env always available; ResolveOptions gates phase 2 separately when called.
	}
	if opts.ResolveSubstitutions() {
		// Existing fused path: phase 1 + phase 2 via resolver.Resolve.
		res, err := resolver.Resolve(ast, resolveOpts)
		if err != nil {
			return nil, wrapResolveError(err, filePath, opts.OriginDescription())
		}
		c := newConfig(res.Root)
		c.parseBaseDir = baseDir
		c.originDescription = opts.OriginDescription()
		return c, nil
	}
	// Deferred path: phase 1 only.  Includes are fully expanded; substitutions
	// remain as placeholders.
	tree, err := resolver.BuildTree(ast, resolveOpts)
	if err != nil {
		return nil, wrapResolveError(err, filePath, opts.OriginDescription())
	}
	return newTreeConfig(tree, baseDir, opts.OriginDescription()), nil
}

func dirOf(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' || path[i] == '\\' {
			return path[:i]
		}
	}
	return "."
}

// wrapResolveError is a resolver error as a public one. It names the file the
// resolver found it in, else origin; a parse error the resolver finds in the
// document itself names filePath first, as the parser's do.
func wrapResolveError(err error, filePath, origin string) error {
	re, ok := err.(*resolver.ResolveError)
	if !ok {
		return err
	}
	if re.FilePath != "" {
		origin = ""
	}
	if re.Kind == resolver.KindParse {
		out := &ParseError{Message: re.Message, Line: re.Line, Col: re.Col, FilePath: re.FilePath, OriginDescription: origin}
		if out.FilePath == "" && filePath != "" {
			out.FilePath, out.OriginDescription = filePath, ""
		}
		return out
	}
	cause := re.Cause
	switch re.Kind {
	case resolver.KindNotResolved:
		// resolution-model §8.2: a lookup that met a value kept unresolved;
		// errors.Is(err, ErrNotResolved) detects it.
		cause = ErrNotResolved
	case resolver.KindLimit:
		cause = ErrResolutionLimit // §10.3, §10.4
	}
	return &ResolveError{
		Message:           re.Message,
		Path:              re.Path,
		Line:              re.Line,
		Col:               re.Col,
		FilePath:          re.FilePath,
		OriginDescription: origin,
		Cause:             cause,
	}
}

// SPDX-License-Identifier: AGPL-3.0-or-later

// Command openapi checks the API definition and joins its files into one,
// which the code generators read.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

const problemType = "application/problem+json"

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: openapi DEFINITION OUTPUT")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "openapi:", err)
		os.Exit(1)
	}
}

func run(definition, output string) error {
	doc, err := load(definition)
	if err != nil {
		return err
	}
	if problems := lint(doc); len(problems) > 0 {
		return fmt.Errorf("the API definition breaks these rules:\n  %s", strings.Join(problems, "\n  "))
	}
	content, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		return err
	}
	return os.WriteFile(output, append(content, '\n'), 0o644)
}

// load reads the definition and moves everything it refers to in other files
// into its own components.
func load(definition string) (*openapi3.T, error) {
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = true
	doc, err := loader.LoadFromFile(definition)
	if err != nil {
		return nil, err
	}

	// Components take the last part of their reference as their name, so two
	// files that use the same name would otherwise overwrite each other.
	var clashes []error
	sources := map[string]string{}
	doc.InternalizeRefs(context.Background(), func(_ *openapi3.T, ref openapi3.ComponentRef) string {
		name, source := path.Base(ref.RefString()), ref.RefPath().String()
		key := ref.CollectionName() + "/" + name
		if first, ok := sources[key]; ok && first != source {
			clashes = append(clashes, fmt.Errorf("%s is defined by both %s and %s", key, first, source))
		}
		sources[key] = source
		return name
	})
	if len(clashes) > 0 {
		return nil, errors.Join(clashes...)
	}
	return doc, doc.Validate(context.Background())
}

// lint returns the project's own rules that the definition breaks.
func lint(doc *openapi3.T) []string {
	var problems []string
	for route, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			report := func(format string, args ...any) {
				problems = append(problems, method+" "+route+": "+fmt.Sprintf(format, args...))
			}
			if op.OperationID == "" {
				report("no operationId")
			}
			if op.Security == nil {
				report("no security rule; a public operation needs `security: []`")
			}
			lintErrors(op, report)
		}
	}
	slices.Sort(problems)
	return problems
}

func lintErrors(op *openapi3.Operation, report func(string, ...any)) {
	found := false
	for status, response := range op.Responses.Map() {
		if status != "default" && status[0] != '4' && status[0] != '5' {
			continue
		}
		found = true
		if response.Value.Content[problemType] == nil {
			report("error response %s is not %s", status, problemType)
		}
	}
	if !found {
		report("no error response")
	}
}

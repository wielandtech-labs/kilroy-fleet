// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	definition = "../../../api/openapi.yaml"
	contracts  = "../../../docs/CONTRACTS.md"
)

func TestLint(t *testing.T) {
	const (
		id       = "      operationId: getThing\n"
		security = "      security: []\n"
		success  = "        '200': {description: Done.}\n"
		failure  = "        '404': {description: Missing., content: {application/problem+json: {}}}\n"
	)
	tests := []struct {
		name, operation string
		want            []string
	}{
		{"complete", id + security + "      responses:\n" + success + failure, nil},
		{"default error", id + security + "      responses:\n        default: {description: Failed., content: {application/problem+json: {}}}\n", nil},
		{"no operationId", security + "      responses:\n" + success + failure, []string{"GET /things: no operationId"}},
		{"no security", id + "      responses:\n" + success + failure, []string{"GET /things: no security rule; a public operation needs `security: []`"}},
		{"no error response", id + security + "      responses:\n" + success, []string{"GET /things: no error response"}},
		{"plain error", id + security + "      responses:\n        '500': {description: Failed.}\n", []string{"GET /things: error response 500 is not application/problem+json"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A default for the whole file must not hide a missing rule.
			file := write(t, t.TempDir(), "openapi.yaml",
				"openapi: 3.0.3\ninfo: {title: Test, version: '1'}\nsecurity: []\npaths:\n  /things:\n    get:\n"+tt.operation)
			doc, err := load(file)
			if err != nil {
				t.Fatal(err)
			}
			if got := lint(doc); !slices.Equal(got, tt.want) {
				t.Errorf("lint() = %q, want %q", got, tt.want)
			}
			if err := run(file, filepath.Join(t.TempDir(), "out.json")); (err == nil) != (tt.want == nil) {
				t.Errorf("run() = %v, want an error: %v", err, tt.want != nil)
			}
		})
	}
}

func TestLoadRejectsNameClash(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a.yaml", "Thing: {type: string}\n")
	write(t, dir, "b.yaml", "Thing: {type: integer}\n")
	file := write(t, dir, "openapi.yaml", `openapi: 3.0.3
info: {title: Test, version: '1'}
paths: {}
components:
  schemas:
    Pair:
      type: object
      properties:
        a: {$ref: 'a.yaml#/Thing'}
        b: {$ref: 'b.yaml#/Thing'}
`)
	if _, err := load(file); err == nil || !strings.Contains(err.Error(), "schemas/Thing is defined by both") {
		t.Errorf("load() = %v, want a name clash", err)
	}
}

// TestEnumsMatchContracts compares each enum in docs/CONTRACTS.md with the
// schema of the same name, so that `scan_verdict` is checked as ScanVerdict.
func TestEnumsMatchContracts(t *testing.T) {
	doc, err := load(definition)
	if err != nil {
		t.Fatal(err)
	}
	want := contractEnums(t)
	got := map[string][]string{}
	for name := range want {
		schema := doc.Components.Schemas[name]
		if schema == nil {
			t.Errorf("%s is in the contracts but not in the API definition", name)
			continue
		}
		for _, value := range schema.Value.Enum {
			got[name] = append(got[name], fmt.Sprint(value))
		}
		if !slices.Equal(got[name], want[name]) {
			t.Errorf("%s = %q, want %q", name, got[name], want[name])
		}
	}
}

func contractEnums(t *testing.T) map[string][]string {
	t.Helper()
	content, err := os.ReadFile(contracts)
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(string(content), "\n## Enums\n")
	section, _, _ = strings.Cut(section, "\n## ")

	code := regexp.MustCompile("`([^`]+)`")
	enums := map[string][]string{}
	rows := 0
	for line := range strings.Lines(section) {
		cells := strings.Split(line, "|")
		if len(cells) != 4 {
			continue
		}
		rows++
		name := code.FindStringSubmatch(cells[1])
		if name == nil {
			continue // the heading and the line below it
		}
		var schema strings.Builder
		for word := range strings.SplitSeq(name[1], "_") {
			schema.WriteString(strings.ToUpper(word[:1]) + word[1:])
		}
		for _, value := range code.FindAllStringSubmatch(cells[2], -1) {
			enums[schema.String()] = append(enums[schema.String()], value[1])
		}
	}
	if len(enums) == 0 || len(enums) != rows-2 {
		t.Fatalf("read %d enums from %d table rows: %q", len(enums), rows, slices.Sorted(maps.Keys(enums)))
	}
	return enums
}

func write(t *testing.T, dir, name, content string) string {
	t.Helper()
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

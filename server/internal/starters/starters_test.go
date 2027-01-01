// SPDX-License-Identifier: AGPL-3.0-or-later

package starters

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/templates"
)

func schema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	compiled, err := jsonschema.NewCompiler().Compile("schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return compiled
}

func parsed(t *testing.T, file []byte) any {
	t.Helper()
	var value any
	if err := yaml.Unmarshal(file, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestFilesMatchTheSchema(t *testing.T) {
	s := schema(t)
	entries, err := fs.ReadDir(files, "files")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		file, err := files.ReadFile("files/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Validate(parsed(t, file)); err != nil {
			t.Errorf("%s: %v", entry.Name(), err)
		}
	}
}

func TestSchemaRefusesMistakes(t *testing.T) {
	s := schema(t)
	file, err := files.ReadFile("files/trailer.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{
		{"version: 2", "version: 0"},
		{"name: Trailer", "title: Trailer"},
		{"item: horn", "item: radio"},
		{"default_severity: minor", "default_severity: major"},
		{"defect_needs_photo: true", "needs_photo: true"},
		{"[pre_trip, post_trip]", "[weekly]"},
		{"can_be_towed: true\n", ""},
	} {
		if !strings.Contains(string(file), change[0]) {
			t.Fatalf("the file has no %q", change[0])
		}
		if s.Validate(parsed(t, []byte(strings.Replace(string(file), change[0], change[1], 1)))) == nil {
			t.Errorf("%q passes", change[1])
		}
	}
}

// Without this, a value added to the API definition could be missing from the schema, or a
// file could have no name to import it by.
func TestNamesMatchTheAPI(t *testing.T) {
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = true
	doc, err := loader.LoadFromFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	enum := func(name string) (values []string) {
		for _, value := range doc.Components.Schemas[name].Value.Enum {
			values = append(values, fmt.Sprint(value))
		}
		return values
	}
	content, err := os.ReadFile("schema.json")
	if err != nil {
		t.Fatal(err)
	}
	type list struct{ Enum []string }
	var s struct {
		Properties struct {
			RuleSet list `json:"rule_set"`
		}
		Defs struct {
			Component struct {
				Properties struct {
					Severity list `json:"default_severity"`
				}
			}
			InspectionTypes struct{ Items list } `json:"inspection_types"`
			Item            list                 `json:"fmcsa_item"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(content, &s); err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]list{
		"RuleSet": s.Properties.RuleSet, "DefectSeverity": s.Defs.Component.Properties.Severity,
		"InspectionType": s.Defs.InspectionTypes.Items, "FmcsaItem": s.Defs.Item,
	} {
		if want := enum(name); !slices.Equal(got.Enum, want) {
			t.Errorf("schema.json has %v for %s, want %v", got.Enum, name, want)
		}
	}

	op := doc.Paths.Find("/api/v1/starter-templates/import").Post
	var names, stored, listed []string
	for _, value := range op.RequestBody.Value.Content["application/json"].Schema.Value.Properties["starter"].Value.Enum {
		names = append(names, fmt.Sprint(value))
	}
	entries, err := fs.ReadDir(files, "files")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		stored = append(stored, strings.TrimSuffix(entry.Name(), ".yaml"))
	}
	for _, name := range all {
		listed = append(listed, string(name))
	}
	if !slices.Equal(names, listed) {
		t.Errorf("new orgs get %v, but the API has %v", listed, names)
	}
	slices.Sort(names)
	if !slices.Equal(names, stored) {
		t.Errorf("there are files for %v, but the API has %v", stored, names)
	}
}

func TestZonesAreTheOnesInTheSpec(t *testing.T) {
	want := map[api.StarterName][]string{
		"tractor":        {"Cab", "Front", "Driver side", "Rear and coupling", "Passenger side"},
		"trailer":        {"Nose and connections", "Left side", "Rear", "Right side"},
		"straight_truck": {"Cab", "Front", "Driver side", "Rear", "Passenger side"},
		"bus":            {"Driver area", "Front", "Left side", "Rear", "Right side", "Passenger interior"},
		"concrete_mixer": {"Cab", "Front", "Driver side", "Rear", "Passenger side", "Drum and hopper", "Chutes", "Rear controls and water system"},
	}
	got := map[api.StarterName][]string{}
	for _, name := range all {
		s, err := read(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, z := range s.Zones {
			got[name] = append(got[name], z.Name)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("zones = %v, want %v", got, want)
	}
}

func TestStartersPassTheCoverageCheck(t *testing.T) {
	for _, name := range all {
		s, err := read(name)
		if err != nil {
			t.Fatal(err)
		}
		if want := []api.InspectionType{"pre_trip", "post_trip"}; s.RuleSet != api.RuleSetFmcsa396 || !slices.Equal(s.InspectionTypes, want) {
			t.Errorf("%s: %s %v, want fmcsa_396 and %v", name, s.RuleSet, s.InspectionTypes, want)
		}
		for _, inspection := range s.InspectionTypes {
			c := s.content(inspection)
			if got := templates.Check(s.RuleSet, inspection, c); !got.Checked || len(got.Uncovered) > 0 {
				t.Errorf("%s, %s: %+v, want every item covered", name, inspection, got)
			}
			for _, z := range c.Zones {
				names := map[string]bool{}
				for _, part := range z.Components {
					where := fmt.Sprintf("%s, %s, %s, %s", name, inspection, z.Name, part.Name)
					if names[strings.ToLower(part.Name)] {
						t.Errorf("%s: the zone has two of them", where)
					}
					names[strings.ToLower(part.Name)] = true
					if len(part.FMCSAItems) > 0 && part.DefaultSeverity != api.DefectSeveritySafety {
						t.Errorf("%s: covers an FMCSA item, but is %s", where, part.DefaultSeverity)
					}
				}
			}
		}
	}
}

// The rules for road trucks say nothing about the parts that only a mixer has.
func TestMixerPartsCoverNoFMCSAItem(t *testing.T) {
	s, err := read(api.StarterNameConcreteMixer)
	if err != nil {
		t.Fatal(err)
	}
	for _, z := range s.Zones[5:] {
		for _, part := range z.Components {
			if len(part.FMCSAItems) > 0 {
				t.Errorf("%s, %s covers %v, want nothing", z.Name, part.Name, part.FMCSAItems)
			}
		}
	}
}

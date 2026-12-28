// SPDX-License-Identifier: AGPL-3.0-or-later

package templates

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

func component(name string, items ...string) Component {
	return Component{Name: name, AllowedAnswers: []string{"ok", "defect"}, DefaultSeverity: api.DefectSeveritySafety, FMCSAItems: items}
}

func content(components ...Component) Content {
	return Content{Zones: []Zone{{Name: "Front", Components: components}}}
}

// Without this, an item added to the API definition would never be checked.
func TestEveryFMCSAItemIsRequired(t *testing.T) {
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = true
	doc, err := loader.LoadFromFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var want []api.FmcsaItem
	for _, value := range doc.Components.Schemas["FmcsaItem"].Value.Enum {
		want = append(want, api.FmcsaItem(fmt.Sprint(value)))
	}
	if len(want) != 11 || !slices.Equal(fmcsaItems, want) {
		t.Errorf("checked items = %v, want the 11 in the API definition: %v", fmcsaItems, want)
	}
}

func TestCheck(t *testing.T) {
	all := make([]string, len(fmcsaItems))
	for i, item := range fmcsaItems {
		all[i] = string(item)
	}
	partly := content(component("Lights", "lights_reflectors", "horn"), component("Wheels", "tires", "wheels_rims"))
	partly.Zones = append(partly.Zones, Zone{Name: "Cab", Components: []Component{component("Brakes", "service_brakes", "parking_brake", "steering")}})
	partly.NotApplicable = []NotApplicable{{Item: api.FmcsaItemWipers, Reason: "No windshield"}}

	for _, tt := range []struct {
		name       string
		rules      api.RuleSet
		inspection api.InspectionType
		content    Content
		want       Coverage
	}{
		{"nothing covered", api.RuleSetFmcsa396, api.InspectionTypePreTrip, content(component("Paint")), Coverage{true, fmcsaItems}},
		{"some covered", api.RuleSetFmcsa396, api.InspectionTypePostTrip, partly, Coverage{true, []api.FmcsaItem{"mirrors", "coupling_devices", "emergency_equipment"}}},
		{"all covered", api.RuleSetFmcsa396, api.InspectionTypePreTrip, content(component("Truck", all...)), Coverage{true, []api.FmcsaItem{}}},
		{"pre-shift", api.RuleSetFmcsa396, api.InspectionTypePreShift, content(component("Paint")), Coverage{}},
		{"no rule set", api.RuleSetNone, api.InspectionTypePreTrip, content(component("Paint")), Coverage{}},
	} {
		if got := Check(tt.rules, tt.inspection, tt.content); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestContentIsCleaned(t *testing.T) {
	in := content(Component{
		Name: " Horn ", Instructions: " Press it.\nListen. ", AllowedAnswers: []string{"ok", "not_applicable", "defect", "ok"},
		DefaultSeverity: api.DefectSeverityMinor, FMCSAItems: []string{"horn", "horn"},
	})
	want := content(Component{
		Name: "Horn", Instructions: "Press it.\nListen.", AllowedAnswers: []string{"defect", "not_applicable", "ok"},
		DefaultSeverity: api.DefectSeverityMinor, FMCSAItems: []string{"horn"},
	})
	if got, err := in.cleaned(); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("cleaned to %+v, %v; want %+v", got, err, want)
	}
}

func TestInvalidContentIsRefused(t *testing.T) {
	id := uuid.Must(uuid.NewV7())
	with := func(change func(*Component)) Content {
		c := component("Horn", "horn")
		change(&c)
		return content(component("Paint"), c)
	}
	notApplicable := func(items ...NotApplicable) Content {
		c := content(component("Horn", "horn"))
		c.NotApplicable = items
		return c
	}
	for _, tt := range []struct {
		content Content
		want    string
	}{
		{Content{Zones: []Zone{{Name: " "}}}, "zone 1: the name must"},
		{Content{Zones: []Zone{{Name: "Front", ID: id}, {Name: "Rear", ID: id}}}, "zone 2: its ID is used twice"},
		{content(Component{ID: id, Name: "A", AllowedAnswers: []string{"ok", "defect"}, DefaultSeverity: "minor"}, Component{ID: id, Name: "B", AllowedAnswers: []string{"ok", "defect"}, DefaultSeverity: "minor"}), "zone 1: component 2: its ID is used twice"},
		{with(func(c *Component) { c.Name = "" }), "zone 1: component 2: the name must"},
		{with(func(c *Component) { c.Instructions = strings.Repeat("é", 2001) }), "up to 2000 characters"},
		{with(func(c *Component) { c.Instructions = "a\x00b" }), "the instructions can have"},
		{with(func(c *Component) { c.AllowedAnswers = []string{"ok"} }), "must include defect"},
		{with(func(c *Component) { c.AllowedAnswers = []string{"defect", "not_applicable"} }), "must include ok"},
		{with(func(c *Component) { c.AllowedAnswers = []string{"ok", "defect", "maybe"} }), `"maybe" is not a possible answer`},
		{with(func(c *Component) { c.DefaultSeverity = "" }), "is not a defect severity"},
		{with(func(c *Component) { c.FMCSAItems = []string{"radio"} }), `"radio" is not a known FMCSA item`},
		{notApplicable(NotApplicable{"radio", "None"}), `"radio" is not an FMCSA item`},
		{notApplicable(NotApplicable{"wipers", " "}), "reason why wipers is not applicable must"},
		{notApplicable(NotApplicable{"wipers", "None"}, NotApplicable{"wipers", "None"}), "twice"},
		{notApplicable(NotApplicable{"horn", "None"}), `the component "Horn" covers it`},
	} {
		if _, err := tt.content.cleaned(); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("error = %v, want one with %q", err, tt.want)
		}
	}
}

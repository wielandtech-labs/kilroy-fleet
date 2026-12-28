// SPDX-License-Identifier: AGPL-3.0-or-later

package templates

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

const maxInstructions = 2000

// Content is what a template says to inspect. Its JSON form is stored with each draft and
// version. Versions never change, so what they hold must stay readable.
type Content struct {
	Zones         []Zone          `json:"zones"`
	NotApplicable []NotApplicable `json:"not_applicable_items,omitempty"`
}

// Zone is a part of the vehicle that has its own tag.
type Zone struct {
	ID           uuid.UUID   `json:"id"`
	Name         string      `json:"name"`
	RequiresScan bool        `json:"requires_scan"`
	Components   []Component `json:"components"`
}

// Component is one thing to inspect in a zone. Its answers and items are sorted and have no
// repeats.
type Component struct {
	ID               uuid.UUID          `json:"id"`
	Name             string             `json:"name"`
	Instructions     string             `json:"instructions"`
	AllowedAnswers   []string           `json:"allowed_answers"`
	DefectNeedsPhoto bool               `json:"defect_needs_photo"`
	DefaultSeverity  api.DefectSeverity `json:"default_severity"`
	FMCSAItems       []string           `json:"fmcsa_items,omitempty"`
}

// NotApplicable is an FMCSA item that vehicles of the type do not have.
type NotApplicable struct {
	Item   api.FmcsaItem `json:"item"`
	Reason string        `json:"reason"`
}

// cleaned returns valid content, or an error that says where the problem is.
func (c Content) cleaned() (Content, error) {
	out := Content{Zones: make([]Zone, len(c.Zones))}
	covered := map[string]string{} // the component that covers each item
	seen := map[uuid.UUID]bool{}
	repeated := func(id uuid.UUID) bool {
		again := id != uuid.Nil && seen[id]
		seen[id] = true
		return again
	}
	for i, z := range c.Zones {
		fail := func(problem string) (Content, error) {
			return Content{}, users.InvalidError(fmt.Sprintf("zone %d: %s", i+1, problem))
		}
		var err error
		if z.Name, err = users.CleanName("name", z.Name); err != nil {
			return fail(err.Error())
		}
		if repeated(z.ID) {
			return fail("its ID is used twice")
		}
		components := make([]Component, len(z.Components))
		for j, component := range z.Components {
			if components[j], err = component.cleaned(); err != nil {
				return fail(fmt.Sprintf("component %d: %s", j+1, err))
			}
			if repeated(component.ID) {
				return fail(fmt.Sprintf("component %d: its ID is used twice", j+1))
			}
			for _, item := range components[j].FMCSAItems {
				covered[item] = components[j].Name
			}
		}
		z.Components = components
		out.Zones[i] = z
	}

	for _, n := range c.NotApplicable {
		if !n.Item.Valid() {
			return Content{}, users.InvalidError(fmt.Sprintf("%q is not an FMCSA item", string(n.Item)))
		}
		if component, ok := covered[string(n.Item)]; ok {
			return Content{}, users.InvalidError(fmt.Sprintf("%s is marked as not applicable, but the component %q covers it", n.Item, component))
		}
		if slices.ContainsFunc(out.NotApplicable, func(o NotApplicable) bool { return o.Item == n.Item }) {
			return Content{}, users.InvalidError(fmt.Sprintf("%s is marked as not applicable twice", n.Item))
		}
		var err error
		if n.Reason, err = users.CleanName(fmt.Sprintf("reason why %s is not applicable", n.Item), n.Reason); err != nil {
			return Content{}, err
		}
		out.NotApplicable = append(out.NotApplicable, n)
	}
	return out, nil
}

func (c Component) cleaned() (Component, error) {
	var err error
	if c.Name, err = users.CleanName("name", c.Name); err != nil {
		return Component{}, err
	}
	c.Instructions = strings.TrimSpace(c.Instructions)
	unprintable := func(r rune) bool { return unicode.IsControl(r) && !strings.ContainsRune("\r\n\t", r) }
	if utf8.RuneCountInString(c.Instructions) > maxInstructions || strings.ContainsFunc(c.Instructions, unprintable) {
		return Component{}, users.InvalidError(fmt.Sprintf("the instructions can have up to %d characters", maxInstructions))
	}
	if c.AllowedAnswers, err = users.CleanSet("possible answer", convert[api.AnswerResult](c.AllowedAnswers)); err != nil {
		return Component{}, err
	}
	for _, needed := range []api.AnswerResult{api.AnswerResultOk, api.AnswerResultDefect} {
		if !slices.Contains(c.AllowedAnswers, string(needed)) {
			return Component{}, users.InvalidError(fmt.Sprintf("the allowed answers must include %s", needed))
		}
	}
	if !c.DefaultSeverity.Valid() {
		return Component{}, users.InvalidError(fmt.Sprintf("%q is not a defect severity", string(c.DefaultSeverity)))
	}
	if c.FMCSAItems, err = users.CleanSet("known FMCSA item", convert[api.FmcsaItem](c.FMCSAItems)); err != nil {
		return Component{}, err
	}
	return c, nil
}

func convert[T ~string](values []string) []T {
	out := make([]T, len(values))
	for i, v := range values {
		out[i] = T(v)
	}
	return out
}

// complete reports whether there is something to inspect in every zone.
func (c Content) complete() bool {
	return len(c.Zones) > 0 && !slices.ContainsFunc(c.Zones, func(z Zone) bool { return len(z.Components) == 0 })
}

// withoutFMCSA returns the content without any mention of FMCSA items.
func (c Content) withoutFMCSA() Content {
	zones := slices.Clone(c.Zones)
	for i, z := range zones {
		components := slices.Clone(z.Components)
		for j := range components {
			components[j].FMCSAItems = nil
		}
		zones[i].Components = components
	}
	return Content{Zones: zones}
}

// takeIDs gives each zone and component the ID of the first one with the same name in the
// other templates of the vehicle type. Components must also be in a zone of the same name.
// An ID that was renamed or moved between those templates is left alone, because it must not
// mean two things.
func (c Content) takeIDs(others []Content) {
	type name struct{ zone, component string } // in lower case; the zone itself has no component
	ids := map[name]uuid.UUID{}
	names := map[uuid.UUID]name{}
	moved := map[uuid.UUID]bool{}
	note := func(n name, id uuid.UUID) {
		if _, ok := ids[n]; !ok {
			ids[n] = id
		}
		if known, ok := names[id]; ok && known != n {
			moved[id] = true
		}
		names[id] = n
	}
	for _, other := range others {
		for _, z := range other.Zones {
			zone := strings.ToLower(z.Name)
			note(name{zone, ""}, z.ID)
			for _, component := range z.Components {
				note(name{zone, strings.ToLower(component.Name)}, component.ID)
			}
		}
	}
	take := func(n name) uuid.UUID {
		if id := ids[n]; !moved[id] {
			return id
		}
		return uuid.Nil
	}
	for i := range c.Zones {
		zone := strings.ToLower(c.Zones[i].Name)
		c.Zones[i].ID = take(name{zone, ""})
		for j := range c.Zones[i].Components {
			component := &c.Zones[i].Components[j]
			component.ID = take(name{zone, strings.ToLower(component.Name)})
		}
	}
}

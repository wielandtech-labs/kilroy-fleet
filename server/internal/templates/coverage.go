// SPDX-License-Identifier: AGPL-3.0-or-later

package templates

import (
	"slices"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

// fmcsaItems are the 11 items of 49 CFR § 396.11, in its order.
var fmcsaItems = []api.FmcsaItem{
	api.FmcsaItemServiceBrakes,
	api.FmcsaItemParkingBrake,
	api.FmcsaItemSteering,
	api.FmcsaItemLightsReflectors,
	api.FmcsaItemTires,
	api.FmcsaItemHorn,
	api.FmcsaItemWipers,
	api.FmcsaItemMirrors,
	api.FmcsaItemCouplingDevices,
	api.FmcsaItemWheelsRims,
	api.FmcsaItemEmergencyEquipment,
}

// Coverage is the result of checking a template against a rule set.
type Coverage struct {
	Checked   bool // whether the rule set requires any items
	Uncovered []api.FmcsaItem
}

// Check lists the items that the rule set requires, no component covers, and are not marked
// as not applicable.
func Check(rules api.RuleSet, inspection api.InspectionType, c Content) Coverage {
	if rules != api.RuleSetFmcsa396 || inspection != api.InspectionTypePreTrip && inspection != api.InspectionTypePostTrip {
		return Coverage{}
	}
	handled := map[api.FmcsaItem]bool{}
	for _, n := range c.NotApplicable {
		handled[n.Item] = true
	}
	for _, z := range c.Zones {
		for _, component := range z.Components {
			for _, item := range component.FMCSAItems {
				handled[api.FmcsaItem(item)] = true
			}
		}
	}
	return Coverage{
		Checked:   true,
		Uncovered: slices.DeleteFunc(slices.Clone(fmcsaItems), func(item api.FmcsaItem) bool { return handled[item] }),
	}
}

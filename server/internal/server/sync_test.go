// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"reflect"
	"slices"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

// Every phone gets this answer. A field that is new to it fails here until someone has made
// sure that it holds no tag key, chip UID, public ID or other secret, and added it.
func TestSyncReferenceHoldsNoSecrets(t *testing.T) {
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = true
	doc, err := loader.LoadFromFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	answer := doc.Paths.Find("/api/v1/sync/reference").Get.Responses.Status(200).Value.Content["application/json"].Schema

	const hold, defect = "vehicles.hold.", "vehicles.pending_defects."
	const report, unreviewed = "vehicles.last_report.", "vehicles.unreviewed_defects"
	const version = "template_versions."
	const component = version + "zones.components."
	want := []string{
		"reset", "cursor", "more", "removed_ids",
		"sites", "sites.id", "sites.name", "sites.time_zone", "sites.status",
		"vehicle_types", "vehicle_types.id", "vehicle_types.name", "vehicle_types.inspection_types", "vehicle_types.rule_set",
		"vehicle_types.can_tow", "vehicle_types.can_be_towed",
		"vehicles", "vehicles.id", "vehicles.unit_number", "vehicles.type_id", "vehicles.site_id", "vehicles.vin",
		"vehicles.serial_number", "vehicles.plate", "vehicles.meter_unit", "vehicles.status", "vehicles.warnings",
		"vehicles.vehicle_status", "vehicles.hold", hold + "id", hold + "reason", hold + "placed_by", hold + "placed_at",
		hold + "released_by", hold + "released_at", hold + "release_reason",
		"vehicles.pending_defects", defect + "id", defect + "component_id", defect + "zone_name", defect + "component_name",
		defect + "status", defect + "severity", defect + "reported_at", defect + "note",
		"template_versions", version + "id", version + "vehicle_type_id", version + "inspection_type", version + "number",
		version + "rule_set", version + "published_at",
		version + "not_applicable_items", version + "not_applicable_items.item", version + "not_applicable_items.reason",
		version + "zones", version + "zones.id", version + "zones.name", version + "zones.requires_scan", version + "zones.components",
		component + "id", component + "name", component + "instructions", component + "allowed_answers",
		component + "defect_needs_photo", component + "default_severity", component + "fmcsa_items",
		"tags", "tags.id", "tags.public_id_sha256", "tags.vehicle_id", "tags.zone_id",
	}
	want = append(want, "vehicles.last_report", report+"inspection_id", report+"inspection_type", report+"driver_id", report+"completed_at",
		report+"defects", report+"amendments", report+"amendments.id", report+"amendments.author_id", report+"amendments.created_at",
		report+"amendments.text", unreviewed)
	for _, list := range []string{report + "defects.", unreviewed + "."} {
		for _, name := range []string{
			"id", "revision", "zone_name", "component_name", "status", "severity", "reported_at", "note", "certification", "certification.id",
			"certification.revision", "certification.kind", "certification.reason", "certification.statement", "certification.statement_version",
			"certification.signer_id", "certification.signed_at", "certification.record_sha256",
		} {
			want = append(want, list+name)
		}
	}
	got := fields(answer.Value, "")
	slices.Sort(want)
	slices.Sort(got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the answer has the fields\n%q\nwant\n%q", got, want)
	}
}

// fields returns the path of every field in a schema.
func fields(schema *openapi3.Schema, prefix string) []string {
	var found []string
	if schema.Items != nil {
		found = append(found, fields(schema.Items.Value, prefix)...)
	}
	for _, list := range []openapi3.SchemaRefs{schema.AllOf, schema.AnyOf, schema.OneOf} {
		for _, part := range list {
			found = append(found, fields(part.Value, prefix)...)
		}
	}
	for name, property := range schema.Properties {
		found = append(found, prefix+name)
		found = append(found, fields(property.Value, prefix+name+".")...)
	}
	return found
}

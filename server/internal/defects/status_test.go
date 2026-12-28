// SPDX-License-Identifier: AGPL-3.0-or-later

package defects

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

var statuses = []api.DefectStatus{"open", "in_progress", "waiting_parts", "resolved", "closed"}

// The table in the contracts file and the one in the code must say the same.
func TestStatusChangesMatchTheContracts(t *testing.T) {
	contracts, err := os.ReadFile("../../../docs/CONTRACTS.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(string(contracts), "\n## Defect status changes\n")
	section, _, _ = strings.Cut(section, "\n## ")
	who := map[string]needs{
		"mechanic, manager, admin":                                   needsNothing,
		"mechanic, manager, admin, with a reason":                    needsReason,
		"anyone with `certify_repairs`, with a signed certification": needsCertification,
		"system, when the next driver signs the review":              needsReview,
	}
	code := regexp.MustCompile("`([a-z_]+)`")
	documented := map[change]needs{}
	for line := range strings.Lines(section) {
		cells := strings.Split(line, "|")
		if len(cells) != 5 || !strings.Contains(cells[1], "`") {
			continue
		}
		n, ok := who[strings.TrimSpace(cells[3])]
		if !ok {
			t.Fatalf("this test does not know %q", cells[3])
		}
		for _, from := range code.FindAllStringSubmatch(cells[1], -1) {
			for _, to := range code.FindAllStringSubmatch(cells[2], -1) {
				documented[change{api.DefectStatus(from[1]), api.DefectStatus(to[1])}] = n
			}
		}
	}
	if len(documented) != 10 {
		t.Errorf("found %d changes in the contracts, want 10", len(documented))
	}
	for _, from := range statuses {
		for _, to := range statuses {
			c := change{from, to}
			if changes[c] != documented[c] {
				t.Errorf("%s to %s: %d in the code, but %d in the contracts", from, to, changes[c], documented[c])
			}
		}
	}
}

func TestCheckChange(t *testing.T) {
	for c, want := range map[change]error{
		{"open", "in_progress"}: nil,
		{"open", "resolved"}:    ErrNeedsCertification,
		{"resolved", "closed"}:  ErrNeedsReview,
		{"open", "closed"}:      ErrChangeNotAllowed,
		{"open", "open"}:        ErrChangeNotAllowed,
		{"closed", "open"}:      users.InvalidError("reopening a defect needs a reason"),
	} {
		if err := checkChange(c.from, c.to, ""); !errors.Is(err, want) {
			t.Errorf("%s to %s: %v, want %v", c.from, c.to, err, want)
		}
	}
	if err := checkChange("closed", "open", "Out again"); err != nil {
		t.Errorf("reopening with a reason: %v", err)
	}
}

func TestReplay(t *testing.T) {
	max := uuid.Must(uuid.NewV7())
	events := []Event{
		{Kind: "reported", Status: new(api.DefectStatusOpen), Severity: new(api.DefectSeveritySafety)},
		{Kind: "assigned", AssigneeID: &max},
		{Kind: "commented"},
		{Kind: "status_changed", Status: new(api.DefectStatusInProgress)},
		{Kind: "severity_changed", Severity: new(api.DefectSeverityMinor)},
	}
	if got, want := Replay(events), (State{"in_progress", "minor", &max}); got != want {
		t.Errorf("replayed to %+v, want %+v", got, want)
	}
	if got := Replay(append(events, Event{Kind: "assigned"})); got.AssigneeID != nil {
		t.Errorf("assigned to %v, want nobody", got.AssigneeID)
	}
}

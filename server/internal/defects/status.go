// SPDX-License-Identifier: AGPL-3.0-or-later

package defects

import (
	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// State is the part of a defect that events change.
type State struct {
	Status     api.DefectStatus
	Severity   api.DefectSeverity
	AssigneeID *uuid.UUID // nil if it is nobody's
}

// Replay returns the state after the events, which start with the first one.
func Replay(events []Event) State {
	var s State
	for _, e := range events {
		s = s.after(e)
	}
	return s
}

func (s State) after(e Event) State {
	if e.Status != nil {
		s.Status = *e.Status
	}
	if e.Severity != nil {
		s.Severity = *e.Severity
	}
	if e.Kind == api.DefectEventKindAssigned {
		s.AssigneeID = e.AssigneeID
	}
	return s
}

// pending reports whether the defect still has to be dealt with.
func (s State) pending() bool {
	return s.Status != api.DefectStatusResolved && s.Status != api.DefectStatusClosed
}

// needs is what a status change takes.
type needs int

const (
	notAllowed         needs = iota
	needsNothing             // a mechanic, manager or admin can do it
	needsReason              // so can they, but must say why
	needsCertification       // signed by someone with certify_repairs
	needsReview              // signed by the next driver
)

type change struct{ from, to api.DefectStatus }

// changes is the table "Defect status changes" in docs/CONTRACTS.md. Any change that is not
// here is not allowed. No other code decides this.
var changes = map[change]needs{
	{api.DefectStatusOpen, api.DefectStatusInProgress}:         needsNothing,
	{api.DefectStatusInProgress, api.DefectStatusWaitingParts}: needsNothing,
	{api.DefectStatusInProgress, api.DefectStatusOpen}:         needsNothing,
	{api.DefectStatusWaitingParts, api.DefectStatusInProgress}: needsNothing,
	{api.DefectStatusOpen, api.DefectStatusResolved}:           needsCertification,
	{api.DefectStatusInProgress, api.DefectStatusResolved}:     needsCertification,
	{api.DefectStatusWaitingParts, api.DefectStatusResolved}:   needsCertification,
	{api.DefectStatusResolved, api.DefectStatusClosed}:         needsReview,
	{api.DefectStatusResolved, api.DefectStatusOpen}:           needsReason,
	{api.DefectStatusClosed, api.DefectStatusOpen}:             needsReason,
}

// checkChange says whether a mechanic, manager or admin can make a status change by hand.
func checkChange(from, to api.DefectStatus, reason string) error {
	switch changes[change{from, to}] {
	case needsNothing:
		return nil
	case needsReason:
		if reason == "" {
			return users.InvalidError("reopening a defect needs a reason")
		}
		return nil
	case needsCertification:
		return ErrNeedsCertification
	case needsReview:
		return ErrNeedsReview
	default:
		return ErrChangeNotAllowed
	}
}

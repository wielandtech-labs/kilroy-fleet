// SPDX-License-Identifier: AGPL-3.0-or-later

package defects

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
)

// Review is a driver's signed review of the last report of a vehicle.
type Review struct {
	ID, OrgID, VehicleID, DriverID uuid.UUID
	ReceivedAt                     time.Time
	Seen                           []Seen
}

// Seen is a defect in a review.
type Seen struct {
	ID       uuid.UUID
	Revision *int32 // nil if the phone did not know it
}

// CloseReviewed closes the defects of a new review in its transaction, which must hold the org's
// lock. It leaves alone every defect whose present certification the driver cannot have seen: it
// was signed after the phone last synced, or the defect was reopened. That is no error, because
// a review is kept however old its data was.
func CloseReviewed(ctx context.Context, tx pgx.Tx, r Review) error {
	q := db.New(tx)
	for _, seen := range r.Seen {
		if seen.Revision == nil {
			continue
		}
		d, err := detail(ctx, q, r.OrgID, seen.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		} else if err != nil {
			return err
		}
		if d.VehicleID != r.VehicleID || !d.certifiedBy(*seen.Revision) {
			continue
		}
		err = addFor(ctx, tx, q, r.OrgID, r.DriverID, d.Defect, Event{
			Kind: api.DefectEventKindStatusChanged, At: r.ReceivedAt, Status: new(api.DefectStatusClosed), ReviewID: &r.ID,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// certifiedBy reports whether the defect waits for a review, and its present certification was
// already part of a revision. The event that resolves a defect has the number after the revision
// that its certification covers.
func (d Detail) certifiedBy(revision int32) bool {
	if changes[change{d.Status, api.DefectStatusClosed}] != needsReview || d.LastCertification == nil {
		return false
	}
	return d.LastCertification.Revision < revision && revision <= d.Revision
}

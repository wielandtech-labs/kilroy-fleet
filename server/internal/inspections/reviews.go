// SPDX-License-Identifier: AGPL-3.0-or-later

package inspections

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/defects"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/records"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// ErrReviewDiffers is the caller's doing.
var ErrReviewDiffers = errors.New("this review was already submitted with other content")

// VehicleReview is what a driver has to know before a pre-trip, apart from the pending defects.
type VehicleReview struct {
	Last *LastReport // nil if the vehicle was never inspected
	// Unreviewed has the resolved defects that are not in the last report.
	Unreviewed []ReviewDefect
}

// LastReport is the inspection of a vehicle that was completed last.
type LastReport struct {
	ID, DriverID   uuid.UUID
	InspectionType api.InspectionType
	CompletedAt    time.Time
	Defects        []ReviewDefect
	Amendments     []Amendment
}

// ReviewDefect is a defect as it is now, with what one report said about it.
type ReviewDefect struct {
	ID                      uuid.UUID
	Revision                int32
	Status                  api.DefectStatus
	Severity                api.DefectSeverity
	ReportedAt              time.Time
	ZoneName, ComponentName *string
	Note                    string
	Certification           *defects.Certification // nil if the defect is pending
}

// Reviews returns what there is to review of each vehicle that has something.
func Reviews(ctx context.Context, q *db.Queries, orgID uuid.UUID, vehicleIDs ...uuid.UUID) (map[uuid.UUID]VehicleReview, error) {
	reports, err := q.LastReports(ctx, db.LastReportsParams{OrgID: orgID, VehicleIds: vehicleIDs})
	if err != nil {
		return nil, err
	}
	reportIDs := make([]uuid.UUID, len(reports))
	for i, r := range reports {
		reportIDs[i] = r.ID
	}
	reported, err := q.ListReportedDefects(ctx, db.ListReportedDefectsParams{OrgID: orgID, InspectionIds: reportIDs})
	if err != nil {
		return nil, err
	}
	unreviewed, err := q.ListUnreviewedDefects(ctx, db.ListUnreviewedDefectsParams{OrgID: orgID, VehicleIds: vehicleIDs})
	if err != nil {
		return nil, err
	}
	amendments, err := q.ListReportAmendments(ctx, db.ListReportAmendmentsParams{OrgID: orgID, InspectionIds: reportIDs})
	if err != nil {
		return nil, err
	}

	var defectIDs []uuid.UUID
	inReport := map[uuid.UUID]bool{}
	for _, d := range reported {
		defectIDs = append(defectIDs, d.ID)
		inReport[d.ID] = true
	}
	for _, d := range unreviewed {
		defectIDs = append(defectIDs, d.ID)
	}
	signed, err := defects.Certifications(ctx, q, orgID, defectIDs...)
	if err != nil {
		return nil, err
	}
	// Earlier certifications do not count once a defect was reopened.
	certification := func(id uuid.UUID, status string) *defects.Certification {
		all, fixed := signed[id], status == string(api.DefectStatusResolved) || status == string(api.DefectStatusClosed)
		if !fixed || len(all) == 0 {
			return nil
		}
		return &all[len(all)-1]
	}

	last := make(map[uuid.UUID]*LastReport, len(reports)) // by the ID of the report
	found := map[uuid.UUID]VehicleReview{}
	for _, r := range reports {
		last[r.ID] = &LastReport{ID: r.ID, DriverID: r.SignerID, InspectionType: api.InspectionType(r.InspectionType), CompletedAt: r.CompletedAt}
		found[r.VehicleID] = VehicleReview{Last: last[r.ID]}
	}
	for _, d := range reported {
		r := last[d.InspectionID]
		r.Defects = append(r.Defects, ReviewDefect{
			ID: d.ID, Revision: d.Revision, Status: api.DefectStatus(d.Status), Severity: api.DefectSeverity(d.Severity),
			ReportedAt: d.ReportedAt, ZoneName: &d.ZoneName, ComponentName: &d.ComponentName, Note: d.Note,
			Certification: certification(d.ID, d.Status),
		})
	}
	for _, a := range amendments {
		r := last[a.InspectionID]
		r.Amendments = append(r.Amendments, Amendment{ID: a.ID, AuthorID: a.AuthorID, CreatedAt: a.CreatedAt, Text: a.Text})
	}
	for _, d := range unreviewed {
		if inReport[d.ID] {
			continue
		}
		r := found[d.VehicleID]
		r.Unreviewed = append(r.Unreviewed, ReviewDefect{
			ID: d.ID, Revision: d.Revision, Status: api.DefectStatus(d.Status), Severity: api.DefectSeverity(d.Severity),
			ReportedAt: d.ReportedAt, ZoneName: d.ZoneName, ComponentName: d.ComponentName, Note: *d.Note, // the first event always has a text
			Certification: certification(d.ID, d.Status),
		})
		found[d.VehicleID] = r
	}
	return found, nil
}

// LastReport returns what there is to review of a vehicle, and its pending defects.
func (s Store) LastReport(ctx context.Context, orgID, vehicleID uuid.UUID) (VehicleReview, []db.SyncPendingDefectsRow, error) {
	var found VehicleReview
	var pending []db.SyncPendingDefectsRow
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := db.New(tx)
		_, err := q.GetVehicle(ctx, db.GetVehicleParams{OrgID: orgID, ID: vehicleID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrVehicleNotFound
		} else if err != nil {
			return err
		}
		reviews, err := Reviews(ctx, q, orgID, vehicleID)
		if err != nil {
			return err
		}
		found = reviews[vehicleID]
		pending, err = q.SyncPendingDefects(ctx, db.SyncPendingDefectsParams{OrgID: orgID, VehicleIds: []uuid.UUID{vehicleID}})
		return err
	})
	return found, pending, err
}

// ReportReview is a signed review with what the server added to it.
type ReportReview struct {
	Record       api.ReportReviewRecord
	RecordSHA256 string    // in hex
	PhoneTime    time.Time // at sync
	ReceivedAt   time.Time
	ReviewedAt   time.Time // when it was signed, corrected for the phone's clock
}

// SubmitReview saves a review that the actor signed, and closes the defects whose certification
// they saw. It does not matter whether the report is still the last one, or known at all, because
// the phone may have been offline. Sending the same record again changes nothing.
func (s Store) SubmitReview(ctx context.Context, actor access.Actor, r api.ReportReviewRecord, phoneTime time.Time) (ReportReview, error) {
	r, err := normalReview(r)
	if err != nil {
		return ReportReview{}, err
	}
	if phoneTime, err = normalTime("phone_time_at_sync", phoneTime); err != nil {
		return ReportReview{}, err
	}
	if r.SignerId != actor.UserID {
		return ReportReview{}, ErrNotSigner
	}
	hash, err := records.Hash(r)
	if err != nil {
		return ReportReview{}, err
	}
	receivedAt := s.now()
	var saved ReportReview
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.LockOrg(ctx, actor.OrgID); err != nil {
			return err
		}
		saved, err = getReview(ctx, q, actor.OrgID, r.Id)
		if err == nil {
			if saved.RecordSHA256 != hex.EncodeToString(hash[:]) {
				return ErrReviewDiffers
			}
			return nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := insertReview(ctx, tx, q, actor, r, hash[:], arrival{phoneTime, receivedAt}); err != nil {
			return err
		}
		saved, err = getReview(ctx, q, actor.OrgID, r.Id)
		return err
	})
	return saved, err
}

func insertReview(ctx context.Context, tx pgx.Tx, q *db.Queries, actor access.Actor, r api.ReportReviewRecord, hash []byte, a arrival) error {
	_, err := q.GetVehicle(ctx, db.GetVehicleParams{OrgID: actor.OrgID, ID: r.VehicleId})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrVehicleNotFound
	} else if err != nil {
		return err
	}
	err = q.InsertReportReview(ctx, db.InsertReportReviewParams{
		ID: r.Id, OrgID: actor.OrgID, VehicleID: r.VehicleId, ReportID: r.ReportId, AmendmentIds: r.AmendmentIds,
		FleetSyncedAt: r.FleetSyncedAt, SignerID: r.SignerId, SignedAt: r.SignedAt, Statement: r.Statement,
		RecordSha256: hash, PhoneTimeAtSync: a.phoneTime, ReceivedAt: a.receivedAt, ReviewedAt: a.correct(r.SignedAt),
	})
	if err != nil {
		return err
	}
	rows, seen := make([]db.InsertReportReviewDefectParams, len(r.Defects)), make([]defects.Seen, len(r.Defects))
	for i, d := range r.Defects {
		rows[i] = db.InsertReportReviewDefectParams{OrgID: actor.OrgID, ReviewID: r.Id, DefectID: d.Id, Revision: narrow(d.Revision)}
		seen[i] = defects.Seen{ID: d.Id, Revision: rows[i].Revision}
	}
	if err := firstError(q.InsertReportReviewDefect(ctx, rows).Exec); err != nil {
		return err
	}
	err = audit.Write(ctx, tx, audit.Entry{
		OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "report.reviewed",
		Target: audit.Target{Kind: "report_review", ID: r.Id}, At: a.receivedAt, After: struct {
			VehicleID    uuid.UUID `json:"vehicle_id"`
			ReportID     uuid.UUID `json:"report_id"`
			RecordSHA256 string    `json:"record_sha256"`
		}{r.VehicleId, r.ReportId, hex.EncodeToString(hash)},
	})
	if err != nil {
		return err
	}
	return defects.CloseReviewed(ctx, tx, defects.Review{
		ID: r.Id, OrgID: actor.OrgID, VehicleID: r.VehicleId, DriverID: actor.UserID, ReceivedAt: a.receivedAt, Seen: seen,
	})
}

// getReview builds the record from its rows, so that its hash shows whether they are still what
// the driver signed.
func getReview(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (ReportReview, error) {
	row, err := q.GetReportReview(ctx, db.GetReportReviewParams{OrgID: orgID, ID: id})
	if err != nil {
		return ReportReview{}, err
	}
	seen, err := q.ListReportReviewDefects(ctx, db.ListReportReviewDefectsParams{OrgID: orgID, ReviewID: id})
	if err != nil {
		return ReportReview{}, err
	}
	r := api.ReportReviewRecord{
		Id: row.ID, VehicleId: row.VehicleID, ReportId: row.ReportID, AmendmentIds: row.AmendmentIds,
		Defects: make([]api.ReviewedDefect, len(seen)), FleetSyncedAt: row.FleetSyncedAt.UTC(),
		SignerId: row.SignerID, SignedAt: row.SignedAt.UTC(), Statement: row.Statement,
	}
	for i, d := range seen {
		r.Defects[i] = api.ReviewedDefect{Id: d.DefectID}
		if d.Revision != nil {
			r.Defects[i].Revision = new(int(*d.Revision))
		}
	}
	return ReportReview{
		Record: r, RecordSHA256: hex.EncodeToString(row.RecordSha256),
		PhoneTime: row.PhoneTimeAtSync, ReceivedAt: row.ReceivedAt, ReviewedAt: row.ReviewedAt,
	}, nil
}

// ReviewsOf returns the signed reviews of an inspection, the first one first.
func ReviewsOf(ctx context.Context, q *db.Queries, orgID uuid.UUID, i Inspection) ([]ReportReview, error) {
	ids, err := q.ListReviewsOfReport(ctx, db.ListReviewsOfReportParams{OrgID: orgID, ReportID: i.Record.Id, VehicleID: i.Record.VehicleId})
	if err != nil {
		return nil, err
	}
	found := make([]ReportReview, len(ids))
	for n, id := range ids {
		if found[n], err = getReview(ctx, q, orgID, id); err != nil {
			return nil, err
		}
	}
	return found, nil
}

// normalReview does for reviews what normal does for inspections.
func normalReview(r api.ReportReviewRecord) (api.ReportReviewRecord, error) {
	fail := func(text string) (api.ReportReviewRecord, error) {
		return api.ReportReviewRecord{}, users.InvalidError(text)
	}
	if !isPhoneID(r.Id) {
		return fail("id must be a UUIDv7")
	}
	r.AmendmentIds = append([]uuid.UUID{}, r.AmendmentIds...)
	slices.SortFunc(r.AmendmentIds, compareIDs)
	if repeats(r.AmendmentIds, func(id uuid.UUID) uuid.UUID { return id }) {
		return fail("an amendment is listed twice")
	}
	r.Defects = append([]api.ReviewedDefect{}, r.Defects...)
	slices.SortFunc(r.Defects, func(a, b api.ReviewedDefect) int { return compareIDs(a.Id, b.Id) })
	if repeats(r.Defects, func(d api.ReviewedDefect) uuid.UUID { return d.Id }) {
		return fail("a defect is listed twice")
	}
	if slices.ContainsFunc(r.Defects, func(d api.ReviewedDefect) bool {
		return d.Revision != nil && (*d.Revision < 1 || *d.Revision > maxRevision)
	}) {
		return fail("the revision of a defect must be a positive number")
	}
	var err error
	if r.SignedAt, err = normalTime("signed_at", r.SignedAt); err != nil {
		return api.ReportReviewRecord{}, err
	}
	if r.FleetSyncedAt, err = normalTime("fleet_synced_at", r.FleetSyncedAt); err != nil {
		return api.ReportReviewRecord{}, err
	}
	if isBlank(r.Statement) {
		return fail("the review needs the statement that the driver saw")
	}
	return r, checkText("statement", r.Statement)
}

const maxRevision = 1<<31 - 1

func narrow(revision *int) *int32 {
	if revision == nil {
		return nil
	}
	return new(int32(*revision)) //nolint:gosec // normalReview checked it
}

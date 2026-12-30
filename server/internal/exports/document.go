// SPDX-License-Identifier: AGPL-3.0-or-later

package exports

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"time"
	_ "time/tzdata" // for servers whose system has no time zone files

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/defects"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/inspections"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/records"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/templates"
)

// document is everything that a file shows. It has no time of its own making, so the same
// records always give the same file.
type document struct {
	Org     string
	Span    *span // nil for a single inspection
	Reports []report
	history history
}

// span says what an export of a vehicle covers. Both days are included, as midnight UTC.
type span struct {
	From, To time.Time
	Vehicle  values
}

// report is one inspection with everything that belongs to it.
type report struct {
	inspections.Inspection
	Template inspections.Template
	Vehicle  values // when the inspection was completed, like the next two
	Type     string
	Site     string
	Zone     *time.Location
	Matches  bool     // the stored record still has the hash that was signed
	Defects  []defect // in the order of the template
	Reviews  []review
}

// defect is one that the inspection reported.
type defect struct {
	Zone, Component string
	Report          api.ReportedDefect
	Tracked         defects.Detail // what became of it
	Matches         []bool         // for each certification
}

// review is a driver's signature that they saw the report.
type review struct {
	inspections.ReportReview
	Matches bool
}

// isFederal says whether the inspection is a report that relates to § 396.11, which asks for one
// after the day's work if there was a defect. Everything else is recorded by company policy.
func (r report) isFederal() bool {
	return r.InspectionType == api.InspectionTypePostTrip && r.Template.RuleSet == api.RuleSetFmcsa396 && len(r.Defects) > 0
}

// read puts a document together. All queries must see the same moment.
func read(ctx context.Context, q *db.Queries, orgID uuid.UUID, vehicle db.GetVehicleRow, ids []uuid.UUID) (document, error) {
	org, err := q.OrgName(ctx, orgID)
	if err != nil {
		return document{}, err
	}
	h, err := readHistory(ctx, q, orgID, vehicle)
	if err != nil {
		return document{}, err
	}
	d := document{Org: org, Reports: make([]report, len(ids)), history: h}
	for i, id := range ids {
		if d.Reports[i], err = readReport(ctx, q, orgID, h, id); err != nil {
			return document{}, err
		}
	}
	return d, nil
}

func readReport(ctx context.Context, q *db.Queries, orgID uuid.UUID, h history, id uuid.UUID) (report, error) {
	var r report
	var err error
	if r.Inspection, r.Template, err = inspections.Read(ctx, q, orgID, id); err != nil {
		return report{}, err
	}
	r.Vehicle = h.at(r.Record.VehicleId, r.CompletedAt)
	r.Type = h.name(r.Template.TypeID, r.CompletedAt)
	site := h.at(r.Vehicle.SiteID, r.CompletedAt)
	r.Site = site.Name
	if !r.WasExpected { // so the time zone follows from the site, which may be another one now
		r.TimeZone = site.TimeZone
	}
	if r.Zone, err = time.LoadLocation(r.TimeZone); err != nil {
		return report{}, err
	}
	if r.Matches, err = matches(r.Record, r.RecordSHA256); err != nil {
		return report{}, err
	}
	for _, found := range r.reported() {
		if found.Tracked, err = defects.Read(ctx, q, orgID, r.Tracked[found.Report.Id]); err != nil {
			return report{}, err
		}
		for _, c := range found.Tracked.Certifications {
			check, err := found.Tracked.Check(c)
			if err != nil {
				return report{}, err
			}
			found.Matches = append(found.Matches, check.Matches)
		}
		r.Defects = append(r.Defects, found)
	}
	reviews, err := inspections.ReviewsOf(ctx, q, orgID, r.Inspection)
	if err != nil {
		return report{}, err
	}
	for _, signed := range reviews {
		same, err := matches(signed.Record, signed.RecordSHA256)
		if err != nil {
			return report{}, err
		}
		r.Reviews = append(r.Reviews, review{signed, same})
	}
	return r, nil
}

func matches(record any, want string) (bool, error) {
	hash, err := records.Hash(record)
	return hex.EncodeToString(hash[:]) == want, err
}

// answer returns the answer for a component. There is always one.
func (r report) answer(c templates.Component) api.InspectionAnswer {
	i := slices.IndexFunc(r.Record.Answers, func(a api.InspectionAnswer) bool { return a.ComponentId == c.ID })
	if i < 0 {
		return api.InspectionAnswer{}
	}
	return r.Record.Answers[i]
}

// reported returns the defects in the record, without what became of them.
func (r report) reported() []defect {
	var found []defect
	for _, z := range r.Template.Content.Zones {
		for _, c := range z.Components {
			if d := r.answer(c).Defect; d != nil {
				found = append(found, defect{Zone: z.Name, Component: c.Name, Report: *d})
			}
		}
	}
	return found
}

// driver returns the ID of who did the inspection.
func (r report) driver() uuid.UUID { return r.Record.Signature.SignerId }

// latest returns the time of the last thing that a document shows.
func (d document) latest() time.Time {
	var last time.Time
	if d.Span != nil {
		last = d.Span.From // if there is nothing in it
	}
	see := func(t time.Time) {
		if t.After(last) {
			last = t
		}
	}
	for _, r := range d.Reports {
		see(r.ReceivedAt)
		for _, a := range r.Amendments {
			see(a.CreatedAt)
		}
		for _, found := range r.Defects {
			for _, e := range found.Tracked.Events {
				see(e.At)
			}
		}
		for _, signed := range r.Reviews {
			see(signed.ReceivedAt)
		}
	}
	return last
}

func getVehicle(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (db.GetVehicleRow, error) {
	vehicle, err := q.GetVehicle(ctx, db.GetVehicleParams{OrgID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return vehicle, ErrVehicleNotFound
	}
	return vehicle, err
}

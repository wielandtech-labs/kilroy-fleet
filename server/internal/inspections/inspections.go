// SPDX-License-Identifier: AGPL-3.0-or-later

// Package inspections accepts finished inspections and reads them back. It never changes one:
// corrections are separate records.
package inspections

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/defects"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/events"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/records"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/schedules"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/tagcrypto"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/templates"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/verdict"
)

// These errors, UnfinishedError and users.InvalidError are the caller's doing. Every other
// error is a fault.
var (
	ErrNotFound         = errors.New("no such inspection in this organization")
	ErrVehicleNotFound  = errors.New("there is no vehicle with this ID")
	ErrTemplateNotFound = errors.New("there is no template version with this ID")
	ErrNotSigner        = errors.New("only the person who signed an inspection can submit it")
	ErrDiffers          = errors.New("this inspection was already submitted with other content")
	ErrWalkaroundTaken  = errors.New("this walkaround belongs to another driver")
	ErrVehicleInspected = errors.New("this walkaround already has an inspection of this vehicle")
	ErrIDInUse          = errors.New("another record already uses the ID of a scan, answer, defect or signature")
)

// Inspection is a submitted record with what the server added to it.
type Inspection struct {
	Record         api.InspectionRecord
	RecordSHA256   string // in hex
	InspectionType api.InspectionType
	PhoneTime      time.Time // at sync
	ReceivedAt     time.Time
	CompletedAt    time.Time        // when it was signed, corrected for the phone's clock
	TimeZone       string           // which decides the day that it belongs to
	WasExpected    bool             // or else the time zone is that of the vehicle's site now
	Level          *api.ScanVerdict // nil if the template needs no scans
	Verdicts       []api.ScanVerdictDetail
	Unscanned      []uuid.UUID
	Amendments     []Amendment
	Tracked        map[uuid.UUID]uuid.UUID // the defect that each reported one became or was added to
}

// Amendment is a correction to an inspection.
type Amendment struct {
	ID, AuthorID uuid.UUID
	CreatedAt    time.Time
	Text         string
}

// Summary is an inspection in a list.
type Summary struct {
	ID, WalkaroundID, VehicleID, DriverID, TemplateVersionID uuid.UUID
	InspectionType                                           string
	CompletedAt, ReceivedAt                                  time.Time
}

// Filter limits a list. Nil lets everything through.
type Filter struct {
	VehicleID, DriverID, WalkaroundID *uuid.UUID
	InspectionType                    *api.InspectionType
	From, To                          *time.Time // From is included, To is not
}

// Store reads and adds inspections.
type Store struct {
	Pool    *pgxpool.Pool
	Clock   clock.Clock
	TagKeys tagcrypto.MasterKeys
	Logger  *slog.Logger
}

// Submit saves a finished inspection that the actor signed. Sending the same record again
// changes nothing and returns the inspection as it is.
func (s Store) Submit(ctx context.Context, actor access.Actor, r api.InspectionRecord, phoneTime time.Time) (Inspection, error) {
	r, err := normal(r)
	if err != nil {
		return Inspection{}, err
	}
	if phoneTime, err = normalTime("phone_time_at_sync", phoneTime); err != nil {
		return Inspection{}, err
	}
	if r.Signature.SignerId != actor.UserID {
		return Inspection{}, ErrNotSigner
	}
	hash, err := records.Hash(r)
	if err != nil {
		return Inspection{}, err
	}

	// Read before waiting for the lock, which would look like an error of the phone's clock.
	receivedAt := s.Clock.Now().Truncate(time.Microsecond)
	var saved Inspection
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		// Requests for one org run one at a time, so that a retry sees what the first one
		// saved, and tags do not move while their scans are judged.
		if err := q.LockOrg(ctx, actor.OrgID); err != nil {
			return err
		}
		saved, err = get(ctx, q, actor.OrgID, r.Id)
		if err == nil {
			if saved.RecordSHA256 != hex.EncodeToString(hash[:]) {
				return ErrDiffers
			}
			return nil
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		if err := s.insert(ctx, tx, q, actor, r, hash[:], phoneTime, receivedAt); err != nil {
			return err
		}
		saved, err = get(ctx, q, actor.OrgID, r.Id)
		return err
	})
	return saved, err
}

func (s Store) insert(ctx context.Context, tx pgx.Tx, q *db.Queries, actor access.Actor, r api.InspectionRecord, hash []byte, phoneTime, now time.Time) error {
	orgID, arrived := actor.OrgID, arrival{phoneTime, now}

	// The phone may have been offline while the vehicle was retired or a newer version was
	// published, so neither matters.
	vehicle, err := q.GetVehicle(ctx, db.GetVehicleParams{OrgID: orgID, ID: r.VehicleId})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrVehicleNotFound
	} else if err != nil {
		return err
	}
	version, content, err := getTemplate(ctx, q, orgID, r.TemplateVersionId)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrTemplateNotFound
	} else if err != nil {
		return err
	}
	if version.TypeID != vehicle.TypeID {
		had, err := q.VehicleHadType(ctx, db.VehicleHadTypeParams{OrgID: orgID, VehicleID: r.VehicleId, TypeID: version.TypeID})
		if err != nil {
			return err
		}
		if !had {
			return users.InvalidError("the template version is for a type that this vehicle never had")
		}
	}
	if err := checkAgainst(r, content); err != nil {
		return err
	}

	err = q.InsertWalkaround(ctx, db.InsertWalkaroundParams{ID: r.WalkaroundId, OrgID: orgID, DriverID: actor.UserID, CreatedAt: now})
	if err != nil {
		return err
	}
	driver, err := q.WalkaroundDriver(ctx, db.WalkaroundDriverParams{OrgID: orgID, ID: r.WalkaroundId})
	if err != nil {
		return err
	}
	if driver != actor.UserID {
		return ErrWalkaroundTaken
	}
	completedAt := arrived.correct(r.Signature.SignedAt)
	err = q.InsertInspection(ctx, db.InsertInspectionParams{
		ID: r.Id, OrgID: orgID, WalkaroundID: r.WalkaroundId, VehicleID: r.VehicleId, TemplateVersionID: r.TemplateVersionId,
		PhoneTimeAtSync: phoneTime, ReceivedAt: now, CompletedAt: completedAt,
	})
	if err != nil {
		return refused(err)
	}
	err = schedules.Match(ctx, q, orgID, schedules.Completed{
		InspectionID: r.Id, VehicleID: r.VehicleId, InspectionType: version.InspectionType, At: completedAt,
	}, now)
	if err != nil {
		return err
	}
	reported := defects.Inspection{
		ID: r.Id, OrgID: orgID, VehicleID: r.VehicleId, DriverID: actor.UserID, CompletedAt: completedAt, ReceivedAt: now,
	}
	tracked, err := defects.AddReports(ctx, tx, reported, reports(r, content))
	if err != nil {
		return refused(err)
	}
	if err := insertAnswers(ctx, q, orgID, r, tracked); err != nil {
		return err
	}
	if err := s.insertScans(ctx, q, orgID, r, arrived); err != nil {
		return err
	}
	if err := reportTags(ctx, q, orgID, r, arrived); err != nil {
		return err
	}
	err = q.InsertSignature(ctx, db.InsertSignatureParams{
		ID: r.Signature.Id, OrgID: orgID, InspectionID: r.Id, SignerID: r.Signature.SignerId,
		SignedAt: r.Signature.SignedAt, Statement: r.Signature.Statement, RecordSha256: hash,
	})
	if err != nil {
		return refused(err)
	}
	err = events.Write(ctx, tx, orgID, r.VehicleId, &actor.UserID, "", events.Payload{
		Type: api.EventTypeInspectionSubmitted, At: now, Inspection: &events.Inspection{
			ID: r.Id, InspectionType: api.InspectionType(version.InspectionType), CompletedAt: completedAt.UTC(), ReceivedAt: now.UTC(),
			DefectsFound: len(tracked),
		},
	})
	if err != nil {
		return err
	}
	return s.log(ctx, tx, actor, "submitted", r.Id, now, struct {
		VehicleID    uuid.UUID `json:"vehicle_id"`
		RecordSHA256 string    `json:"record_sha256"`
	}{r.VehicleId, hex.EncodeToString(hash)})
}

// insertAnswers saves the answers. Tracked has the defect that each reported one became or was
// added to.
func insertAnswers(ctx context.Context, q *db.Queries, orgID uuid.UUID, r api.InspectionRecord, tracked map[uuid.UUID]uuid.UUID) error {
	rows := make([]db.InsertAnswerParams, len(r.Answers))
	for i, a := range r.Answers {
		rows[i] = db.InsertAnswerParams{ID: a.Id, OrgID: orgID, InspectionID: r.Id, ComponentID: a.ComponentId, Result: string(a.Result)}
		if d := a.Defect; d != nil {
			rows[i].DefectID, rows[i].DefectNote, rows[i].DefectPhotoIds = &d.Id, &d.Note, d.PhotoIds
			rows[i].NoPhotoReason = (*string)(d.NoPhotoReason)
			rows[i].ExistingDefectID, rows[i].TrackedDefectID = d.ExistingDefectId, new(tracked[d.Id])
		}
	}
	return firstError(q.InsertAnswer(ctx, rows).Exec)
}

// reports returns the defects in a record that fits the template, in template order.
func reports(r api.InspectionRecord, c templates.Content) []defects.Report {
	found := map[uuid.UUID]*api.ReportedDefect{}
	for _, a := range r.Answers {
		found[a.ComponentId] = a.Defect
	}
	var out []defects.Report
	for _, z := range c.Zones {
		for _, component := range z.Components {
			if d := found[component.ID]; d != nil {
				out = append(out, defects.Report{
					ID: d.Id, Existing: d.ExistingDefectId, Severity: component.DefaultSeverity, Note: d.Note, PhotoIDs: d.PhotoIds, NoPhotoReason: d.NoPhotoReason,
					Component: defects.Component{ID: component.ID, ZoneName: z.Name, Name: component.Name},
				})
			}
		}
	}
	return out
}

// insertScans saves the scans, each with its first verdict.
func (s Store) insertScans(ctx context.Context, q *db.Queries, orgID uuid.UUID, r api.InspectionRecord, a arrival) error {
	scans := make([]db.InsertZoneScanParams, len(r.Scans))
	for i, scan := range r.Scans {
		scans[i] = db.InsertZoneScanParams{
			ID: scan.Id, OrgID: orgID, InspectionID: r.Id, ZoneID: scan.ZoneId, Method: string(scan.Method),
			NoScanReason: (*string)(scan.Reason), PhoneTime: scan.PhoneTime, PhotoIds: scan.PhotoIds,
		}
		if scan.Raw != nil {
			scans[i].Raw = []byte(*scan.Raw)
		}
	}
	if err := firstError(q.InsertZoneScan(ctx, scans).Exec); err != nil {
		return err
	}
	var verdicts []db.InsertScanVerdictParams
	for _, scan := range r.Scans {
		v, err := s.judge(ctx, q, orgID, r.VehicleId, scan, a)
		if errors.Is(err, tagcrypto.ErrNoMasterKey) {
			// The driver cannot help it. `kilroy verdicts recompute` judges the scan later.
			s.Logger.ErrorContext(ctx, "a scan stays pending because its code cannot be checked", "scan_id", scan.Id, "error", err)
			continue
		} else if err != nil {
			return err
		}
		verdicts = append(verdicts, verdictRow(orgID, scan.Id, 1, v, a.receivedAt))
	}
	return firstError(q.InsertScanVerdict(ctx, verdicts).Exec)
}

func verdictRow(orgID, scanID uuid.UUID, number int32, v verdict.Verdict, at time.Time) db.InsertScanVerdictParams {
	return db.InsertScanVerdictParams{
		OrgID: orgID, ScanID: scanID, Number: number, Verdict: string(v.Verdict), Reasons: v.Reasons, Flags: v.Flags, JudgedAt: at,
	}
}

// Get returns one inspection of an org. A driver ID limits it to those that the driver signed.
func (s Store) Get(ctx context.Context, orgID uuid.UUID, driverID *uuid.UUID, id uuid.UUID) (Inspection, error) {
	var found Inspection
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		found, err = get(ctx, db.New(tx), orgID, id)
		return err
	})
	if err == nil && driverID != nil && found.Record.Signature.SignerId != *driverID {
		return Inspection{}, ErrNotFound
	}
	return found, err
}

// get builds the record from its rows, so that its hash shows whether they are still what the
// driver signed.
func get(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (Inspection, error) {
	row, err := q.GetInspection(ctx, db.GetInspectionParams{OrgID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Inspection{}, ErrNotFound
	} else if err != nil {
		return Inspection{}, err
	}
	version, content, err := getTemplate(ctx, q, orgID, row.TemplateVersionID)
	if err != nil {
		return Inspection{}, err
	}
	scans, err := q.ListZoneScans(ctx, db.ListZoneScansParams{OrgID: orgID, InspectionID: id})
	if err != nil {
		return Inspection{}, err
	}
	answers, err := q.ListAnswers(ctx, db.ListAnswersParams{OrgID: orgID, InspectionID: id})
	if err != nil {
		return Inspection{}, err
	}
	timeZone, err := q.InspectionTimeZone(ctx, db.InspectionTimeZoneParams{OrgID: orgID, ID: id})
	if err != nil {
		return Inspection{}, err
	}
	amendments, err := q.ListAmendments(ctx, db.ListAmendmentsParams{OrgID: orgID, InspectionID: id})
	if err != nil {
		return Inspection{}, err
	}

	r := api.InspectionRecord{
		Id: row.ID, WalkaroundId: row.WalkaroundID, VehicleId: row.VehicleID, TemplateVersionId: row.TemplateVersionID,
		Scans: make([]api.ZoneScan, len(scans)), Answers: make([]api.InspectionAnswer, len(answers)),
		Signature: api.InspectionSignature{Id: row.SignatureID, SignerId: row.SignerID, SignedAt: row.SignedAt.UTC(), Statement: row.Statement},
	}
	verdicts, judged := make([]api.ScanVerdictDetail, len(scans)), make([]verdict.ZoneVerdict, len(scans))
	arrived := arrival{row.PhoneTimeAtSync, row.ReceivedAt}
	for i, scan := range scans {
		r.Scans[i] = apiScan(scan)
		verdicts[i] = api.ScanVerdictDetail{
			ScanId: scan.ID, ScannedAt: arrived.correct(scan.PhoneTime).UTC(),
			Verdict: api.ScanVerdict(scan.Verdict), Reasons: scan.Reasons, Flags: scan.Flags,
		}
		judged[i] = verdict.ZoneVerdict{ZoneID: scan.ZoneID, Verdict: verdicts[i].Verdict}
	}
	tracked := map[uuid.UUID]uuid.UUID{}
	for i, a := range answers {
		r.Answers[i] = api.InspectionAnswer{Id: a.ID, ComponentId: a.ComponentID, Result: api.AnswerResult(a.Result)}
		if a.DefectID != nil && a.DefectNote != nil {
			r.Answers[i].Defect = &api.ReportedDefect{
				Id: *a.DefectID, Note: *a.DefectNote, PhotoIds: a.DefectPhotoIds,
				NoPhotoReason: (*api.NoPhotoReason)(a.NoPhotoReason), ExistingDefectId: a.ExistingDefectID,
			}
			tracked[*a.DefectID] = *a.TrackedDefectID // a defect always has one
		}
	}
	found := Inspection{
		Record: r, RecordSHA256: hex.EncodeToString(row.RecordSha256), InspectionType: api.InspectionType(version.InspectionType),
		PhoneTime: row.PhoneTimeAtSync, ReceivedAt: row.ReceivedAt, CompletedAt: row.CompletedAt,
		TimeZone: timeZone.TimeZone, WasExpected: timeZone.IsExpected, Tracked: tracked,
		Level: verdict.Level(requiredZones(content), judged), Verdicts: verdicts, Unscanned: unscanned(r, content), Amendments: make([]Amendment, len(amendments)),
	}
	for i, a := range amendments {
		found.Amendments[i] = Amendment(a)
	}
	return found, nil
}

// Template is the version that an inspection used.
type Template struct {
	TypeID  uuid.UUID
	Number  int32
	RuleSet api.RuleSet
	Content templates.Content
}

// Read returns one inspection of an org with its template, for a caller with its own transaction.
func Read(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (Inspection, Template, error) {
	found, err := get(ctx, q, orgID, id)
	if err != nil {
		return Inspection{}, Template{}, err
	}
	version, content, err := getTemplate(ctx, q, orgID, found.Record.TemplateVersionId)
	return found, Template{version.TypeID, version.Number, api.RuleSet(version.RuleSet), content}, err
}

func apiScan(row db.ListZoneScansRow) api.ZoneScan {
	scan := api.ZoneScan{
		Id: row.ID, ZoneId: row.ZoneID, Method: api.ScanMethod(row.Method), Reason: (*api.NoScanReason)(row.NoScanReason),
		PhoneTime: row.PhoneTime.UTC(), PhotoIds: row.PhotoIds,
	}
	if row.Raw != nil {
		scan.Raw = new(string(row.Raw))
	}
	return scan
}

func getTemplate(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (db.GetTemplateVersionRow, templates.Content, error) {
	var content templates.Content
	row, err := q.GetTemplateVersion(ctx, db.GetTemplateVersionParams{OrgID: orgID, ID: id})
	if err != nil {
		return row, content, err
	}
	if err := json.Unmarshal(row.Content, &content); err != nil {
		return row, content, fmt.Errorf("read a template version: %w", err)
	}
	return row, content, nil
}

// List returns up to limit inspections of an org, the one completed last first. It starts
// after the inspection with the given ID, unless that is zero.
func (s Store) List(ctx context.Context, orgID uuid.UUID, f Filter, after uuid.UUID, limit int32) ([]Summary, error) {
	q := db.New(s.Pool)
	params := db.ListInspectionsParams{
		OrgID: orgID, VehicleID: f.VehicleID, DriverID: f.DriverID, WalkaroundID: f.WalkaroundID,
		InspectionType: (*string)(f.InspectionType), FromTime: f.From, ToTime: f.To, MaxRows: limit,
	}
	if after != uuid.Nil {
		last, err := q.GetInspection(ctx, db.GetInspectionParams{OrgID: orgID, ID: after})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && f.DriverID != nil && last.SignerID != *f.DriverID {
			return nil, users.InvalidError("the cursor does not belong to this list; start again from the first page")
		} else if err != nil {
			return nil, err
		}
		params.BeforeTime, params.BeforeID = &last.CompletedAt, &last.ID
	}
	rows, err := q.ListInspections(ctx, params)
	found := make([]Summary, len(rows))
	for i, row := range rows {
		found[i] = Summary(row)
	}
	return found, err
}

// Amend adds a correction to an inspection in the actor's org. A driver ID limits it to those
// that the driver signed.
func (s Store) Amend(ctx context.Context, actor access.Actor, driverID *uuid.UUID, id uuid.UUID, text string) (Amendment, error) {
	if isBlank(text) {
		return Amendment{}, users.InvalidError("the text is missing")
	}
	if err := checkText("text", text); err != nil {
		return Amendment{}, err
	}
	amendmentID, err := uuid.NewV7()
	if err != nil {
		return Amendment{}, err
	}
	a := Amendment{ID: amendmentID, AuthorID: actor.UserID, CreatedAt: s.now(), Text: text}
	return a, pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		// A trigger tells phones about it, which needs the lock too.
		if err := q.LockOrg(ctx, actor.OrgID); err != nil {
			return err
		}
		row, err := q.GetInspection(ctx, db.GetInspectionParams{OrgID: actor.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && driverID != nil && row.SignerID != *driverID {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		err = q.InsertAmendment(ctx, db.InsertAmendmentParams{
			ID: a.ID, OrgID: actor.OrgID, InspectionID: id, AuthorID: a.AuthorID, CreatedAt: a.CreatedAt, Text: a.Text,
		})
		if err != nil {
			return err
		}
		version, _, err := getTemplate(ctx, q, actor.OrgID, row.TemplateVersionID)
		if err != nil {
			return err
		}
		found, err := q.ListAnswers(ctx, db.ListAnswersParams{OrgID: actor.OrgID, InspectionID: id})
		if err != nil {
			return err
		}
		reported := 0
		for _, answer := range found {
			if answer.DefectID != nil {
				reported++
			}
		}
		err = events.Write(ctx, tx, actor.OrgID, row.VehicleID, &actor.UserID, "", events.Payload{
			Type: api.EventTypeInspectionAmended, At: a.CreatedAt, Amendment: &events.Amendment{ID: a.ID, Text: a.Text}, Inspection: &events.Inspection{
				ID: id, InspectionType: api.InspectionType(version.InspectionType), CompletedAt: row.CompletedAt.UTC(), ReceivedAt: row.ReceivedAt.UTC(),
				DefectsFound: reported,
			},
		})
		if err != nil {
			return err
		}
		return s.log(ctx, tx, actor, "amended", id, a.CreatedAt, struct {
			AmendmentID uuid.UUID `json:"amendment_id"`
		}{a.ID})
	})
}

// firstError runs a batch and returns its first error, if any.
func firstError(exec func(func(int, error))) error {
	var first error
	exec(func(_ int, err error) {
		if first == nil {
			first = err
		}
	})
	return refused(first)
}

// refused explains an ID that is already taken.
func refused(err error) error {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	if !ok || pgErr.Code != "23505" { // unique_violation
		return err
	}
	if pgErr.ConstraintName == "inspections_one_per_vehicle" {
		return ErrVehicleInspected
	}
	return ErrIDInUse
}

func (s Store) log(ctx context.Context, tx pgx.Tx, actor access.Actor, verb string, id uuid.UUID, at time.Time, after any) error {
	return audit.Write(ctx, tx, audit.Entry{
		OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "inspection." + verb,
		Target: audit.Target{Kind: "inspection", ID: id}, At: at, After: after,
	})
}

// now leaves out what Postgres does not store, so that a time reads the same later.
func (s Store) now() time.Time { return s.Clock.Now().Truncate(time.Microsecond) }

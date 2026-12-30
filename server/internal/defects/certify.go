// SPDX-License-Identifier: AGPL-3.0-or-later

package defects

import (
	"context"
	"encoding/hex"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/events"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/records"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// Statements has the latest text of each kind. To change a wording, change its text and raise
// its version. Each certification keeps the text that its signer saw.
var Statements = []api.CertificationStatement{
	{
		Kind: api.CertificationKindRepaired, Version: 1,
		Text: "I certify that the defect described in this record has been repaired.",
	},
	{
		Kind: api.CertificationKindRepairUnnecessary, Version: 1,
		Text: "I certify that repair of the defect described in this record is unnecessary, for the reason I gave.",
	},
}

// Certification is a signed statement that resolved a defect.
type Certification struct {
	ID               uuid.UUID
	Revision         int32 // of the defect, as the signer saw it
	Kind             api.CertificationKind
	Reason           *string
	Statement        string
	StatementVersion int32
	SignerID         uuid.UUID
	SignedAt         time.Time
	RecordSHA256     string // in hex
}

// NewCertification is what someone signs.
type NewCertification struct {
	Kind             api.CertificationKind
	StatementVersion int
	Reason           string
}

// Check says whether a signed record is still what it was.
type Check struct {
	Matches      bool
	RecordSHA256 string // from the time of signing, in hex
	Record       api.CertificationRecord
}

// Certify signs a statement about a defect and resolves it. No other code can do that, and the
// database makes sure of it.
func (s Store) Certify(ctx context.Context, actor access.Actor, id uuid.UUID, revision int, n NewCertification) (Detail, error) {
	if !n.Kind.Valid() {
		return Detail{}, users.InvalidError("there is no kind of certification with this name")
	}
	reason, err := optionalText("reason", n.Reason)
	if err != nil {
		return Detail{}, err
	}
	if n.Kind == api.CertificationKindRepairUnnecessary && reason == nil {
		return Detail{}, users.InvalidError("a certification that no repair is needed must have a reason")
	}
	if n.Kind == api.CertificationKindRepaired && reason != nil {
		return Detail{}, users.InvalidError("a certification of a repair cannot have a reason; record the work instead")
	}
	statement := Statements[slices.IndexFunc(Statements, func(s api.CertificationStatement) bool { return s.Kind == n.Kind })]
	if n.StatementVersion != statement.Version {
		return Detail{}, ErrStatementChanged
	}
	if !actor.ConfirmedRecently(s.Clock.Now()) {
		return Detail{}, ErrNotConfirmed
	}
	certificationID, err := uuid.NewV7()
	if err != nil {
		return Detail{}, err
	}
	var after Detail
	err = s.locked(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		d, err := detail(ctx, q, actor.OrgID, id)
		if err != nil {
			return err
		}
		if int(d.Revision) != revision {
			return ErrChanged
		}
		if changes[change{d.Status, api.DefectStatusResolved}] != needsCertification {
			return ErrNotPending
		}
		c := Certification{
			ID: certificationID, Revision: d.Revision, Kind: n.Kind, Reason: reason,
			Statement: statement.Text, StatementVersion: int32(statement.Version), //nolint:gosec // a small constant
			SignerID: actor.UserID, SignedAt: s.now(),
		}
		hash, err := records.Hash(d.signed(c))
		if err != nil {
			return err
		}
		err = q.InsertCertification(ctx, db.InsertCertificationParams{
			ID: c.ID, OrgID: actor.OrgID, DefectID: id, EventNumber: d.Revision + 1, Kind: string(c.Kind), Reason: c.Reason,
			Statement: c.Statement, StatementVersion: c.StatementVersion, SignerID: c.SignerID, SignedAt: c.SignedAt, RecordSha256: hash[:],
		})
		if err != nil {
			return err
		}
		err = add(ctx, tx, q, actor.OrgID, d.Defect, Event{
			Kind: api.DefectEventKindStatusChanged, ActorID: &actor.UserID, At: c.SignedAt,
			Status: new(api.DefectStatusResolved), CertificationID: &c.ID,
		})
		if err != nil {
			return err
		}
		err = audit.Write(ctx, tx, audit.Entry{
			OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "defect.certified",
			Target: audit.Target{Kind: "defect", ID: id}, At: c.SignedAt, After: struct {
				CertificationID uuid.UUID             `json:"certification_id"`
				Kind            api.CertificationKind `json:"kind"`
				RecordSHA256    string                `json:"record_sha256"`
			}{c.ID, c.Kind, hex.EncodeToString(hash[:])},
		})
		if err != nil {
			return err
		}
		if after, err = detail(ctx, q, actor.OrgID, id); err != nil {
			return err
		}
		return events.Write(ctx, tx, actor.OrgID, d.VehicleID, &actor.UserID, "", events.Payload{
			Type: api.EventTypeCertificationSigned, At: c.SignedAt, Defect: after.announced(), Certification: &events.Certification{
				ID: c.ID, Kind: c.Kind, Reason: c.Reason, Statement: c.Statement, RecordSHA256: hex.EncodeToString(hash[:]),
			},
		})
	})
	return after, err
}

// CheckCertification compares a signature with the record as it is stored now.
func (s Store) CheckCertification(ctx context.Context, orgID, defectID, id uuid.UUID) (Check, error) {
	d, err := s.Get(ctx, orgID, defectID)
	if err != nil {
		return Check{}, err
	}
	i := slices.IndexFunc(d.Certifications, func(c Certification) bool { return c.ID == id })
	if i < 0 {
		return Check{}, ErrNotFound
	}
	return d.Check(d.Certifications[i])
}

// Check compares the signature of one of the defect's certifications with the record.
func (d Detail) Check(c Certification) (Check, error) {
	record := d.signed(c)
	hash, err := records.Hash(record)
	return Check{hex.EncodeToString(hash[:]) == c.RecordSHA256, c.RecordSHA256, record}, err
}

// signed returns what the signer of a certification signed: the statement, and the defect with
// the events up to the revision that they saw. Its status, severity and assignee are not in it,
// because the events give those.
func (d Detail) signed(c Certification) api.CertificationRecord {
	r := api.CertificationRecord{
		Id: c.ID, DefectId: d.ID, VehicleId: d.VehicleID, ReportedAt: d.ReportedAt.UTC(), Events: []api.DefectEvent{},
		Kind: c.Kind, Reason: c.Reason, Statement: c.Statement, StatementVersion: int(c.StatementVersion),
		SignerId: c.SignerID, SignedAt: c.SignedAt.UTC(),
	}
	if d.Component != nil {
		r.ComponentId, r.ZoneName, r.ComponentName = &d.Component.ID, &d.Component.ZoneName, &d.Component.Name
	}
	for _, e := range d.Events {
		if e.Number <= c.Revision {
			r.Events = append(r.Events, e.API())
		}
	}
	return r
}

// Certifications returns those of each of the defects, the oldest first.
func Certifications(ctx context.Context, q *db.Queries, orgID uuid.UUID, defects ...uuid.UUID) (map[uuid.UUID][]Certification, error) {
	rows, err := q.ListCertifications(ctx, db.ListCertificationsParams{OrgID: orgID, DefectIds: defects})
	signed := map[uuid.UUID][]Certification{}
	for _, row := range rows {
		signed[row.DefectID] = append(signed[row.DefectID], certification(row))
	}
	return signed, err
}

func certification(row db.ListCertificationsRow) Certification {
	return Certification{
		ID: row.ID, Revision: row.EventNumber - 1, Kind: api.CertificationKind(row.Kind), Reason: row.Reason,
		Statement: row.Statement, StatementVersion: row.StatementVersion, SignerID: row.SignerID, SignedAt: row.SignedAt,
		RecordSHA256: hex.EncodeToString(row.RecordSha256),
	}
}

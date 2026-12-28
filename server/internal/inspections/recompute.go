// SPDX-License-Identifier: AGPL-3.0-or-later

package inspections

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/tagcrypto"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/verdict"
)

// Change is a scan whose verdict is no longer the one that the rules give.
type Change struct {
	InspectionID, ScanID uuid.UUID
	Old, New             verdict.Verdict
}

// Recomputed counts what Recompute did.
type Recomputed struct {
	Scans, Changed int
	Unchecked      int // for lack of a master key; these keep the verdict they have
}

var errNotSaved = errors.New("not saved")

// Recompute judges every scan of every org again from its raw data, and passes each change to
// report. Only if save is true does it add the new verdicts, one org at a time. Submissions
// to an org wait meanwhile.
func (s Store) Recompute(ctx context.Context, save bool, report func(Change) error) (Recomputed, error) {
	var total Recomputed
	orgs, err := db.New(s.Pool).ListOrgIDs(ctx)
	if err != nil {
		return total, err
	}
	for _, orgID := range orgs {
		err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
			if err := s.recomputeOrg(ctx, tx, orgID, &total, report); err != nil {
				return err
			}
			// Judging also records used counters, on which later scans depend. So without
			// saving, everything happens too, and is then undone.
			if !save {
				return errNotSaved
			}
			return nil
		})
		if err != nil && !errors.Is(err, errNotSaved) {
			return total, err
		}
	}
	return total, nil
}

func (s Store) recomputeOrg(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, total *Recomputed, report func(Change) error) error {
	q := db.New(tx)
	if err := q.LockOrg(ctx, orgID); err != nil {
		return err
	}
	ids, err := q.ListInspectionIDs(ctx, orgID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		inspection, err := q.GetInspection(ctx, db.GetInspectionParams{OrgID: orgID, ID: id})
		if err != nil {
			return err
		}
		scans, err := q.ListZoneScans(ctx, db.ListZoneScansParams{OrgID: orgID, InspectionID: id})
		if err != nil {
			return err
		}
		var changes []Change
		var rows []db.InsertScanVerdictParams
		now := s.now()
		for _, scan := range scans {
			total.Scans++
			v, err := s.judge(ctx, q, orgID, inspection.VehicleID, apiScan(scan), arrival{inspection.PhoneTimeAtSync, inspection.ReceivedAt})
			if errors.Is(err, tagcrypto.ErrNoMasterKey) {
				total.Unchecked++
				continue
			} else if err != nil {
				return err
			}
			old := verdict.Verdict{Verdict: api.ScanVerdict(scan.Verdict), Reasons: scan.Reasons, Flags: scan.Flags}
			if old.Verdict == v.Verdict && slices.Equal(old.Reasons, v.Reasons) && slices.Equal(old.Flags, v.Flags) {
				continue
			}
			changes = append(changes, Change{InspectionID: id, ScanID: scan.ID, Old: old, New: v})
			rows = append(rows, verdictRow(orgID, scan.ID, scan.VerdictNumber+1, v, now))
		}
		if len(changes) == 0 {
			continue
		}
		total.Changed += len(changes)
		for _, c := range changes {
			if err := report(c); err != nil {
				return err
			}
		}
		if err := firstError(q.InsertScanVerdict(ctx, rows).Exec); err != nil {
			return err
		}
		before, after := make([]auditedVerdict, len(changes)), make([]auditedVerdict, len(changes))
		for i, c := range changes {
			before[i], after[i] = audited(c.ScanID, c.Old), audited(c.ScanID, c.New)
		}
		err = audit.Write(ctx, tx, audit.Entry{
			OrgID: orgID, Actor: audit.CommandLine, Action: "inspection.verdicts_recomputed",
			Target: audit.Target{Kind: "inspection", ID: id}, At: now, Before: before, After: after,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// auditedVerdict is what the audit log keeps of a verdict.
type auditedVerdict struct {
	ScanID  uuid.UUID       `json:"scan_id"`
	Verdict api.ScanVerdict `json:"verdict"`
	Reasons []string        `json:"reasons"`
	Flags   []string        `json:"flags"`
}

func audited(scanID uuid.UUID, v verdict.Verdict) auditedVerdict {
	return auditedVerdict{ScanID: scanID, Verdict: v.Verdict, Reasons: v.Reasons, Flags: v.Flags}
}

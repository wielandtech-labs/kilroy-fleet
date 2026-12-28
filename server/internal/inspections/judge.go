// SPDX-License-Identifier: AGPL-3.0-or-later

package inspections

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/tagcrypto"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/verdict"
)

// arrival has the phone's clock and the server's, both read when an inspection arrived.
type arrival struct{ phoneTime, receivedAt time.Time }

func (a arrival) clockError() time.Duration { return a.receivedAt.Sub(a.phoneTime) }

// correct turns a time by the phone's clock into one by the server's. Nothing in an
// inspection happened after it arrived, even if someone set the phone's clock back before
// the sync.
func (a arrival) correct(t time.Time) time.Time {
	t = t.Add(a.clockError())
	if t.After(a.receivedAt) {
		return a.receivedAt
	}
	return t
}

// judge gives a saved scan its verdict, and records which read of a secure tag it used. The
// error is tagcrypto.ErrNoMasterKey if the server cannot check the code; the scan is then
// still pending.
func (s Store) judge(ctx context.Context, q *db.Queries, orgID, vehicleID uuid.UUID, scan api.ZoneScan, a arrival) (verdict.Verdict, error) {
	f := verdict.Facts{
		Method: scan.Method, At: a.correct(scan.PhoneTime), ClockError: a.clockError(),
		Place: verdict.Place{VehicleID: vehicleID, ZoneID: scan.ZoneId},
	}
	if scan.Raw == nil {
		f.NoScanReason = *scan.Reason
		return verdict.Judge(f), nil
	}
	// With bad tap values, the address still names the tag.
	address, err := tagcrypto.ParseAddress(*scan.Raw)
	if errors.Is(err, tagcrypto.ErrNotTagAddress) {
		return verdict.Judge(f), nil
	}
	tag, err := q.TagAt(ctx, db.TagAtParams{OrgID: orgID, PublicID: address.PublicID, At: f.At})
	if errors.Is(err, pgx.ErrNoRows) {
		return verdict.Judge(f), nil
	} else if err != nil {
		return verdict.Verdict{}, err
	}
	f.Tag = &verdict.Tag{RetiredAt: tag.RetiredAt, Secure: tag.Uid != nil}
	if tag.VehicleID != nil && tag.ZoneID != nil {
		f.Tag.Place = &verdict.Place{VehicleID: *tag.VehicleID, ZoneID: *tag.ZoneID}
	}
	if scan.Method == api.ScanMethodNfcSecure && f.Tag.Secure && address.Tap != nil {
		if f.Code, err = s.checkCode(ctx, q, orgID, scan.Id, f.At, tag, *address.Tap); err != nil {
			return verdict.Verdict{}, err
		}
	}
	return verdict.Judge(f), nil
}

// checkCode checks a tap against the UID recorded for the tag. The first scan with a genuine
// tap uses its counter for good.
func (s Store) checkCode(ctx context.Context, q *db.Queries, orgID, scanID uuid.UUID, at time.Time, tag db.TagAtRow, tap tagcrypto.Tap) (verdict.Code, error) {
	// The database limits all three values.
	key, err := s.TagKeys.DeriveTagKey(uint8(*tag.KeyVersion), orgID, tagcrypto.UID(tag.Uid), uint8(*tag.ReadKeyNumber)) //nolint:gosec
	if err != nil || !key.Verify(tap) {
		return verdict.Code{}, err
	}
	counter := int32(tap.Counter) //nolint:gosec // it has 3 bytes
	err = q.UseCounter(ctx, db.UseCounterParams{OrgID: orgID, TagID: tag.ID, Counter: counter, ScanID: scanID, ScannedAt: at})
	if err != nil {
		return verdict.Code{}, err
	}
	used, err := q.GetUsedCounter(ctx, db.GetUsedCounterParams{OrgID: orgID, TagID: tag.ID, Counter: counter})
	if err != nil {
		return verdict.Code{}, err
	}
	if used.ScanID != scanID {
		return verdict.Code{Valid: true, Used: true}, nil
	}
	return verdict.Code{Valid: true, OutOfOrder: used.OutOfOrder}, nil
}

// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/inspections"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/tagcrypto"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
)

func masterKeys(t *testing.T, version int) tagcrypto.MasterKeys {
	t.Helper()
	keys, err := tagcrypto.ParseMasterKeys(fmt.Sprintf("%d:%s", version, strings.Repeat("5a", 32)))
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

// newSecureLane is a lane whose tag on the front has a chip that signs its reads.
func newSecureLane(t *testing.T) lane {
	t.Helper()
	s := newUserServer(t)
	s.TagKeys = masterKeys(t, 1)
	l := newLane(t, s, newFleet(t, s))
	l.secure(l.tag, 1)
	return l
}

// secure records a chip for a tag, as tagctl will. The number is its UID.
func (l lane) secure(tag api.Tag, uid byte) {
	l.Helper()
	l.asOwner("UPDATE tags SET uid = $1, key_version = 1, read_key_number = 2 WHERE id = $2", []byte{4, 0, 0, 0, 0, 0, uid}, tag.Id)
}

func (l lane) asOwner(statement string, args ...any) {
	l.Helper()
	owner, err := pgx.Connect(l.Context(), testdb.URL(l.s.Pool))
	if err != nil {
		l.Fatal(err)
	}
	defer owner.Close(l.Context()) //nolint:errcheck // the database is dropped anyway
	if _, err := owner.Exec(l.Context(), statement, args...); err != nil {
		l.Fatal(err)
	}
}

// tap returns what a tag with this chip sends on a read.
func (l lane) tap(tag api.Tag, uid byte, counter uint32) *string {
	l.Helper()
	key, err := masterKeys(l.T, 1).DeriveTagKey(1, l.admin.OrgID, tagcrypto.UID{4, 0, 0, 0, 0, 0, uid}, 2)
	if err != nil {
		l.Fatal(err)
	}
	tap := key.Tap(counter)
	return text(fmt.Sprintf("%s?u=%X&n=%06X&c=%X", *l.address(tag), tap.UID, tap.Counter, tap.Code))
}

// tapped returns an inspection with one secure scan of the front.
func (l lane) tapped(raw *string, at time.Time) api.InspectionSubmission {
	sub := l.finished()
	sub.Record.Scans[0].Method, sub.Record.Scans[0].Raw, sub.Record.Scans[0].PhoneTime = "nfc_secure", raw, at
	return sub
}

func outcome(v api.ScanVerdictDetail) string {
	return fmt.Sprint(v.Verdict, " ", v.Reasons, " ", v.Flags)
}

func (l lane) wantVerdict(sub api.InspectionSubmission, want string) {
	l.Helper()
	if got := outcome(l.submit(sub).Verdicts[0]); got != want {
		l.Errorf("verdict %s, want %s", got, want)
	}
}

func (l lane) current(id uuid.UUID) api.Inspection {
	l.Helper()
	return decode[api.Inspection](l.T, send(l.T, l.s, l.admin, http.MethodGet, inspectionPath(id), ""), http.StatusOK)
}

func (l lane) recompute(save bool) ([]inspections.Change, inspections.Recomputed) {
	l.Helper()
	changes, done, err := l.s.inspections().Recompute(l.Context(), save)
	if err != nil {
		l.Fatal(err)
	}
	return changes, done
}

func (l lane) wantNoChanges() {
	l.Helper()
	if changes, _ := l.recompute(true); len(changes) != 0 {
		l.Errorf("judging unchanged data again changed %+v", changes)
	}
}

func TestSecureScans(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	now := l.clock.Now()
	plain := l.create(1)[0]
	other := l.create(1)[0]
	l.do(other, "assign", place(l.truck, l.rear, ""))
	l.secure(other, 2)
	genuine := *l.tap(l.tag, 1, 9)
	atRear := l.tapped(l.tap(l.tag, 1, 8), now)
	atRear.Record.Scans[0].ZoneId = l.rear

	for _, tt := range []struct {
		name string
		sub  api.InspectionSubmission
		want string
	}{
		{"no tap values", l.tapped(l.address(l.tag), now), "rejected [bad_code] []"},
		{"incomplete tap values", l.tapped(text(genuine[:len(genuine)-1]), now), "rejected [bad_code] []"},
		{"invented code", l.tapped(text(genuine[:len(genuine)-16]+strings.Repeat("0", 16)), now), "rejected [bad_code] []"},
		{"tag without a chip", l.tapped(l.tap(plain, 1, 9), now), "rejected [wrong_zone bad_code] []"},
		// The code is genuine, but of the tag on the rear.
		{"code of another tag", l.tapped(l.tap(l.tag, 2, 9), now), "rejected [bad_code] []"},
		{"not an address", l.tapped(text("WIFI:S:Yard;;"), now), "rejected [unknown_tag] []"},
		{"wrong zone", atRear, "rejected [wrong_zone] []"},
		// None of the scans above with this counter was genuine, so it is still free.
		{"genuine", l.tapped(&genuine, now), "strong [] []"},
		{"gap in the counter", l.tapped(l.tap(l.tag, 1, 5000), now), "strong [] []"},
		{"used in the wrong zone", l.tapped(l.tap(l.tag, 1, 8), now), "rejected [replay] []"},
	} {
		if got := outcome(l.submit(tt.sub).Verdicts[0]); got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
	}
	sub := l.finished()
	sub.Record.Scans[0].Raw = &genuine // by its method, a plain read
	l.wantVerdict(sub, "basic [] [secure_tag_basic_scan]")
	l.wantNoChanges()
}

// Two phones without signal scan one tag. The one that scanned last is the first to sync.
func TestPhonesSyncingInReverseOrder(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	now := l.clock.Now()
	l.wantVerdict(l.tapped(l.tap(l.tag, 1, 11), now.Add(-time.Hour)), "strong [] []")
	l.wantVerdict(l.tapped(l.tap(l.tag, 1, 10), now.Add(-2*time.Hour)), "strong [] []")
	l.wantNoChanges()
}

func TestCounterOrder(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	now := l.clock.Now()
	first := l.tapped(l.tap(l.tag, 1, 11), now.Add(-2*time.Hour))
	l.wantVerdict(first, "strong [] []")
	l.wantVerdict(l.tapped(l.tap(l.tag, 1, 10), now.Add(-time.Hour)), "strong [] [counter_order]")
	l.wantVerdict(l.tapped(l.tap(l.tag, 1, 12), now.Add(-3*time.Hour)), "strong [] [counter_order]")
	// At the same moment, there is no order to disagree with.
	l.wantVerdict(l.tapped(l.tap(l.tag, 1, 13), now.Add(-time.Hour)), "strong [] []")
	// Only corrected times count.
	ahead := l.tapped(l.tap(l.tag, 1, 14), now.Add(23*time.Hour))
	ahead.PhoneTimeAtSync = now.Add(24 * time.Hour)
	l.wantVerdict(ahead, "strong [] [clock_skew]")
	// Someone set the clock back after the scan. That must not put later scans out of order.
	l.wantVerdict(l.tapped(l.tap(l.tag, 1, 15), now.Add(48*time.Hour)), "strong [] []")
	l.setClock(now.Add(time.Hour))
	l.wantVerdict(l.tapped(l.tap(l.tag, 1, 16), now.Add(time.Minute)), "strong [] []")
	if got := outcome(l.current(first.Record.Id).Verdicts[0]); got != "strong [] []" {
		t.Errorf("the first scan is now %s", got)
	}
	l.wantNoChanges()
}

func TestReplay(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	now := l.clock.Now()
	raw := l.tap(l.tag, 1, 7)
	original := l.tapped(raw, now.Add(-time.Hour))
	l.wantVerdict(original, "strong [] []")
	l.wantVerdict(original, "strong [] []") // sent again, which is no replay of itself
	l.wantVerdict(l.tapped(raw, now), "rejected [replay] []")

	// Twice in one inspection. The best scan of a zone counts.
	twice := l.tapped(l.tap(l.tag, 1, 8), now)
	copied := twice.Record.Scans[0]
	copied.Id = newID()
	twice.Record.Scans = append(twice.Record.Scans, copied)
	twice.Record.Scans = append(twice.Record.Scans, api.ZoneScan{Id: newID(), ZoneId: l.rear, Method: "none", Reason: new(api.NoScanReasonOther), PhoneTime: now, PhotoIds: []uuid.UUID{}})
	got := l.submit(twice)
	if outcome(got.Verdicts[0]) != "strong [] []" || outcome(got.Verdicts[1]) != "rejected [replay] []" || *got.VerificationLevel != "unverified" {
		t.Errorf("a copy in one inspection: %+v, level %s", got.Verdicts, *got.VerificationLevel)
	}
	l.wantNoChanges()
}

func TestOneOfManyCopiesCounts(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	raw := l.tap(l.tag, 1, 7)
	replies := make(chan *httptest.ResponseRecorder, 10)
	for range cap(replies) {
		sub := l.tapped(raw, l.clock.Now())
		go func() { replies <- l.put(l.driver, sub) }()
	}
	var got []string
	for range cap(replies) {
		got = append(got, outcome(decode[api.Inspection](t, <-replies, http.StatusOK).Verdicts[0]))
	}
	slices.Sort(got)
	if want := append(slices.Repeat([]string{"rejected [replay] []"}, 9), "strong [] []"); !slices.Equal(got, want) {
		t.Errorf("verdicts = %q, want one strong", got)
	}
}

// The database decides, even for a program that takes no lock.
func TestCounterIsUsedOnce(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	l.submit(l.tapped(l.tap(l.tag, 1, 7), l.clock.Now()))
	copied := l.submit(l.tapped(l.tap(l.tag, 1, 7), l.clock.Now())).Verdicts[0].ScanId
	_, err := l.s.Pool.Exec(t.Context(), `INSERT INTO used_counters (org_id, tag_id, counter, scan_id, scanned_at) VALUES ($1, $2, 7, $3, $4)`,
		l.admin.OrgID, l.tag.Id, copied, l.clock.Now())
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != "23505" {
		t.Errorf("using a counter twice: %v, want a unique violation", err)
	}
	for _, statement := range []string{"UPDATE used_counters SET counter = 8", "DELETE FROM used_counters", "TRUNCATE used_counters"} {
		if _, err := l.s.Pool.Exec(t.Context(), statement); !isPermissionDenied(err) {
			t.Errorf("%s: %v, want permission denied", statement, err)
		}
	}
}

func TestVerificationLevel(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	rear := l.create(1)[0]
	l.do(rear, "assign", place(l.truck, l.rear, ""))
	l.secure(rear, 2)
	now := l.clock.Now()
	sub := l.tapped(l.tap(l.tag, 1, 1), now)
	if got := l.submit(sub); *got.VerificationLevel != "unverified" {
		t.Errorf("with a zone not scanned: %s", *got.VerificationLevel)
	}
	sub = l.tapped(l.tap(l.tag, 1, 2), now)
	second := l.scan(l.rear, l.tap(rear, 2, 1))
	second.Method, second.PhoneTime = "nfc_secure", now
	sub.Record.Scans = append(sub.Record.Scans, second)
	if got := l.submit(sub); *got.VerificationLevel != "strong" {
		t.Errorf("with both zones scanned: %s, %+v", *got.VerificationLevel, got.Verdicts)
	}
}

// A server without the master key cannot tell whether a code is genuine, so it says neither.
func TestMissingMasterKey(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	now := l.clock.Now()
	l.s.TagKeys = masterKeys(t, 2)
	subs := []api.InspectionSubmission{l.tapped(l.tap(l.tag, 1, 7), now), l.tapped(l.tap(l.tag, 1, 7), now)}
	for _, sub := range subs {
		l.wantVerdict(sub, "pending [] []")
	}
	if level := l.current(subs[0].Record.Id).VerificationLevel; *level != "pending" {
		t.Errorf("level = %s, want pending", *level)
	}
	if changes, done := l.recompute(true); len(changes) != 0 || done.Unchecked != 2 {
		t.Errorf("still without the key: %+v, %+v", changes, done)
	}

	l.s.TagKeys = masterKeys(t, 1)
	want := []string{"strong [] []", "rejected [replay] []"} // in the order of arrival, then of IDs
	slices.SortFunc(subs, func(a, b api.InspectionSubmission) int {
		return strings.Compare(a.Record.Id.String(), b.Record.Id.String())
	})
	for _, save := range []bool{false, false, true} {
		changes, done := l.recompute(save)
		if len(changes) != 2 || done != (inspections.Recomputed{Scans: 2, Changed: 2}) {
			t.Fatalf("with the key: %+v, %+v", changes, done)
		}
		for i, c := range changes {
			got := outcome(api.ScanVerdictDetail{Verdict: c.New.Verdict, Reasons: c.New.Reasons, Flags: c.New.Flags})
			if c.InspectionID != subs[i].Record.Id || got != want[i] || c.Old.Verdict != "pending" {
				t.Errorf("change %d = %+v, want %s", i, c, want[i])
			}
			if now := l.current(c.InspectionID).Verdicts[0]; (outcome(now) == want[i]) != save {
				t.Errorf("save is %t, and the verdict is %s", save, outcome(now))
			}
		}
	}
	l.wantNoChanges()

	// Without the key again, verdicts stay as they are.
	l.s.TagKeys = tagcrypto.MasterKeys{}
	l.wantNoChanges()
	if got := outcome(l.current(subs[0].Record.Id).Verdicts[0]); got != want[0] {
		t.Errorf("without the key again: %s", got)
	}
}

func TestRecompute(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	sub := l.tapped(l.tap(l.tag, 1, 7), l.clock.Now())
	scan := l.submit(sub).Verdicts[0].ScanId
	l.submit(l.finished())
	later := l.clock.Now().Add(time.Hour)
	l.setClock(later)
	l.do(l.tag, "retire", `{"reason":"Lost"}`) // which does not change where it was before
	l.wantNoChanges()

	// As if an older version had judged by other rules.
	l.asOwner("UPDATE scan_verdicts SET verdict = 'basic', flags = '{clock_skew}' WHERE scan_id = $1", scan)
	changes, done := l.recompute(false)
	if len(changes) != 1 || changes[0].ScanID != scan || done != (inspections.Recomputed{Scans: 2, Changed: 1}) {
		t.Fatalf("changes = %+v, %+v", changes, done)
	}
	if got := l.current(sub.Record.Id).Verdicts[0]; got.Verdict != "basic" {
		t.Errorf("reporting saved %+v", got)
	}
	l.recompute(true)
	l.wantNoChanges()
	if got := outcome(l.current(sub.Record.Id).Verdicts[0]); got != "strong [] []" {
		t.Errorf("after saving: %s", got)
	}

	var history, entry string
	err := l.s.Pool.QueryRow(t.Context(), "SELECT string_agg(number || ' ' || verdict, ', ' ORDER BY number) FROM scan_verdicts WHERE scan_id = $1", scan).Scan(&history)
	if err != nil || history != "1 basic, 2 strong" {
		t.Errorf("history = %s, %v", history, err)
	}
	err = l.s.Pool.QueryRow(t.Context(), `SELECT string_agg(concat_ws(' ', actor_kind, target_id, before->0->>'verdict', after->0->>'verdict', at = $1), ', ')
		FROM audit_entries WHERE action = 'inspection.verdicts_recomputed'`, later).Scan(&entry)
	if want := fmt.Sprintf("command_line %s basic strong t", sub.Record.Id); err != nil || entry != want {
		t.Errorf("audit entry = %s, %v, want %s", entry, err, want)
	}
}

// The org is part of every key, and a tag of another org is unknown.
func TestSecureTagOfAnotherOrg(t *testing.T) {
	t.Parallel()
	dana := newSecureLane(t)
	olga := newLane(t, dana.s, newOtherFleet(t, dana.s))
	olga.secure(olga.tag, 1) // the same UID is fine in another org
	olga.wantVerdict(olga.tapped(dana.tap(dana.tag, 1, 7), olga.clock.Now()), "rejected [unknown_tag] []")
	olga.wantVerdict(olga.tapped(text(strings.Replace(*dana.tap(dana.tag, 1, 7), dana.tag.PublicId, olga.tag.PublicId, 1)), olga.clock.Now()), "rejected [bad_code] []")
	olga.wantVerdict(olga.tapped(olga.tap(olga.tag, 1, 7), olga.clock.Now()), "strong [] []")
	dana.wantVerdict(dana.tapped(dana.tap(dana.tag, 1, 7), dana.clock.Now()), "strong [] []")
}

// The report can take long, so it must not make phones wait.
func TestReportNeedsNoLock(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	l.submit(l.tapped(l.tap(l.tag, 1, 7), l.clock.Now()))
	tx, err := l.s.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context()) //nolint:errcheck // it only holds the lock
	if _, err := tx.Exec(t.Context(), "SELECT id FROM orgs WHERE id = $1 FOR UPDATE", l.admin.OrgID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if _, done, err := l.s.inspections().Recompute(ctx, false); err != nil || done.Scans != 1 {
		t.Errorf("while the org is locked: %+v, %v", done, err)
	}
}

// Saving goes in batches, and each scan still sees what earlier ones used.
func TestRecomputeInBatches(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	l.s.TagKeys = tagcrypto.MasterKeys{}
	const count = 120
	for range count {
		l.submit(l.tapped(l.tap(l.tag, 1, 7), l.clock.Now()))
	}
	l.s.TagKeys = masterKeys(t, 1)
	report, _ := l.recompute(false)
	saved, done := l.recompute(true)
	if !reflect.DeepEqual(report, saved) || done != (inspections.Recomputed{Scans: count, Changed: count}) {
		t.Errorf("saved %+v, not what was reported", done)
	}
	strong := 0
	for _, c := range saved {
		if c.New.Verdict == "strong" {
			strong++
		}
	}
	if strong != 1 {
		t.Errorf("%d copies of one tap are strong, want 1", strong)
	}
	l.wantNoChanges()
}

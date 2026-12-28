// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/events"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/jobs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/logs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/notify"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/smtptest"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/webhooks"
)

const webhooksPath = "/api/v1/webhooks"

var localNetwork = webhooks.Network{Allowed: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}

func alertsPath(id uuid.UUID) string { return userPath(id) + "/alerts" }

func webhookPath(id uuid.UUID) string { return webhooksPath + "/" + id.String() }

// office is a garage whose server has a mail server, and an address that gets webhooks.
type office struct {
	garage
	mail     *smtptest.Server
	receiver *receiver
	log      *bytes.Buffer // what the workers log
	waiting  *[]queued     // jobs that failed and can be tried again
}

// queued is a job as the queue keeps it.
type queued struct {
	Kind        string
	Args        []byte
	MaxAttempts int
	Attempt     int
}

func newOffice(t *testing.T) office {
	t.Helper()
	s := newUserServer(t)
	s.Email, s.WebhookNetwork = true, localNetwork
	g := newGarage(t, s, newFleet(t, s))
	return office{g, smtptest.New(t, nil), newReceiver(t), &bytes.Buffer{}, &[]queued{}}
}

func mailer(server *smtptest.Server) *notify.Mailer {
	return &notify.Mailer{Addr: server.Addr, Security: notify.NoTLS, From: mail.Address{Name: "Kilroy Fleet", Address: "kilroy@example.com"}}
}

// work runs the jobs that wait, and those that they add, until none is left. Jobs that fail
// are tried again the next time. It returns how many failed.
func (o office) work() int {
	o.Helper()
	todo := *o.waiting
	*o.waiting = nil
	for {
		rows, _ := o.s.Pool.Query(o.Context(), "DELETE FROM river_job RETURNING kind, args, max_attempts::int, 1")
		added, err := pgx.CollectRows(rows, pgx.RowToStructByPos[queued])
		if err != nil {
			o.Fatal(err)
		}
		if todo = append(todo, added...); len(todo) == 0 {
			return len(*o.waiting)
		}
		for _, job := range todo {
			if err := o.try(job); err != nil {
				o.Logf("%s, try %d: %v", job.Kind, job.Attempt, err)
				job.Attempt++
				if job.Attempt <= job.MaxAttempts {
					*o.waiting = append(*o.waiting, job)
				}
			}
		}
		todo = nil
	}
}

func (o office) try(job queued) error {
	o.Helper()
	logger := logs.New(o.log, 0)
	switch job.Kind {
	case events.DispatchArgs{}.Kind():
		return work(o, notify.Dispatcher{Pool: o.s.Pool, Clock: o.s.Clock, Email: true}, job)
	case notify.EmailArgs{}.Kind():
		return work(o, notify.EmailWorker{Pool: o.s.Pool, Clock: o.s.Clock, Logger: logger, Mailer: mailer(o.mail), PublicURL: o.s.PublicURL}, job)
	case webhooks.Args{}.Kind():
		return work(o, webhooks.Worker{Pool: o.s.Pool, Clock: o.s.Clock, Network: localNetwork}, job)
	}
	o.Fatalf("there is no worker for %s", job.Kind)
	return nil
}

func work[T river.JobArgs](o office, w river.Worker[T], job queued) error {
	o.Helper()
	var args T
	if err := json.Unmarshal(job.Args, &args); err != nil {
		o.Fatal(err)
	}
	return w.Work(o.Context(), &river.Job[T]{JobRow: &rivertype.JobRow{Attempt: job.Attempt, MaxAttempts: job.MaxAttempts}, Args: args})
}

// want sets which emails a user gets from the yard.
func (o office) want(actor access.Actor, alerts string) {
	o.Helper()
	body := fmt.Sprintf(`{"sites":[{"site_id":%q,"alerts":[%s]}]}`, o.site.Id, alerts)
	decode[api.UserAlerts](o.T, send(o.T, o.s, o.admin, http.MethodPut, alertsPath(actor.UserID), body), http.StatusOK)
}

// sent returns the emails so far, as in "max: subject", sorted.
func (o office) sent() []string {
	out := []string{}
	for _, m := range o.mail.Messages() {
		name, _, _ := strings.Cut(m.To, "-")
		out = append(out, name+": "+m.Subject)
	}
	slices.Sort(out)
	return out
}

func (o office) wantSent(what string, want ...string) {
	o.Helper()
	if got := o.sent(); !slices.Equal(got, append([]string{}, want...)) {
		o.Errorf("%s: sent %q, want %q", what, got, want)
	}
}

// emails returns the states of all emails.
func (o office) emails() []string {
	o.Helper()
	rows, _ := o.s.Pool.Query(o.Context(), "SELECT status FROM email_deliveries ORDER BY status")
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		o.Fatal(err)
	}
	return got
}

func (o office) exec(statement string) {
	o.Helper()
	if _, err := o.s.Pool.Exec(o.Context(), statement); err != nil {
		o.Fatal(err)
	}
}

// receiver is another system that gets webhooks.
type receiver struct {
	url string

	mu       sync.Mutex
	requests []received
	answers  []int // the next ones; after them it accepts everything
}

type received struct {
	header http.Header
	body   []byte
}

func newReceiver(t *testing.T) *receiver {
	t.Helper()
	r := &receiver{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.requests = append(r.requests, received{req.Header, body})
		if len(r.answers) > 0 {
			w.WriteHeader(r.answers[0])
			r.answers = r.answers[1:]
		}
	}))
	t.Cleanup(server.Close)
	r.url = server.URL + "/hook?token=SECRET-TOKEN"
	return r
}

func (r *receiver) all() []received {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.requests)
}

func (r *receiver) next(answers ...int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answers = answers
}

var allEvents = []api.EventType{
	"defect.reported", "defect.changed", "certification.signed", "inspection.submitted", "inspection.amended", "inspection.missed", "hold.placed", "hold.released",
}

func webhookBody(url string, types ...api.EventType) string {
	body, _ := json.Marshal(api.NewWebhook{Url: url, EventTypes: types})
	return string(body)
}

func (o office) hook(types ...api.EventType) api.CreatedWebhook {
	o.Helper()
	return decode[api.CreatedWebhook](o.T, send(o.T, o.s, o.admin, http.MethodPost, webhooksPath, webhookBody(o.receiver.url, types...)), http.StatusCreated)
}

func (o office) deliveries(id uuid.UUID, query string) api.WebhookDeliveryList {
	o.Helper()
	return decode[api.WebhookDeliveryList](o.T, send(o.T, o.s, o.admin, http.MethodGet, webhookPath(id)+"/deliveries"+query, ""), http.StatusOK)
}

// Every place that writes events refuses or loses its transaction here.
func TestUndoneChangesSendNothing(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	o.want(o.mechanic, `"safety_defect","hold"`)
	hook := o.hook(allEvents...)
	first, _ := o.broken("Cracked")
	o.submit(first)
	o.work()
	emails, calls := len(o.sent()), len(o.receiver.all())
	if emails != 1 || calls != 2 {
		t.Fatalf("a saved inspection caused %d emails and %d webhook calls, want 1 and 2", emails, calls)
	}

	// This one is refused after its defect was saved, because its signature has the ID of another.
	refused, _ := o.broken("Cracked again")
	refused.Record.Signature.Id = first.Record.Signature.Id
	wantProblem(t, o.put(o.driver, refused), http.StatusConflict, "id_in_use")

	// The audit entry comes last, so without it these fail after their event was saved.
	owner, err := pgx.Connect(t.Context(), testdb.URL(o.s.Pool))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(t.Context()) //nolint:errcheck // the database is dropped anyway
	if _, err := owner.Exec(t.Context(), "REVOKE INSERT ON audit_entries FROM kilroy_app"); err != nil {
		t.Fatal(err)
	}
	wantProblem(t, o.hold(o.truck, "Insurance claim"), http.StatusInternalServerError, "internal")
	report := fmt.Sprintf(`{"vehicle_id":%q,"severity":"safety","note":"Oil leak"}`, o.truck.Id)
	wantProblem(t, send(t, o.s, o.manager, http.MethodPost, defectsPath, report), http.StatusInternalServerError, "internal")
	amend := send(t, o.s, o.driver, http.MethodPost, inspectionPath(first.Record.Id)+"/amendments", `{"text":"It was the left one"}`)
	wantProblem(t, amend, http.StatusInternalServerError, "internal")

	var left int
	err = o.s.Pool.QueryRow(t.Context(), "SELECT (SELECT count(*) FROM events) - 2 + (SELECT count(*) FROM river_job)").Scan(&left)
	if err != nil || left != 0 {
		t.Errorf("%d events or jobs are left of what was undone, %v", left, err)
	}
	o.work()
	if len(o.sent()) != emails || len(o.receiver.all()) != calls || len(o.deliveries(hook.Webhook.Id, "").Items) != 2 {
		t.Errorf("undone changes sent something: emails %q", o.sent())
	}
}

func TestOneEmailPerPerson(t *testing.T) {
	t.Parallel()
	const subject = "Safety-critical defect on T-1, North"
	want := func(o office, what string, states ...string) {
		o.Helper()
		o.wantSent(what, "max: "+subject, "mia: "+subject)
		if got := o.emails(); !slices.Equal(got, states) {
			o.Errorf("%s: the emails are %q, want %q", what, got, states)
		}
		if n := o.work(); n != 0 {
			o.Errorf("%s: %d jobs still fail", what, n)
		}
		o.wantSent(what+", later", "max: "+subject, "mia: "+subject)
	}
	setUp := func(t *testing.T) office {
		o := newOffice(t)
		o.want(o.mechanic, `"safety_defect"`)
		o.want(o.manager, `"safety_defect","hold"`)
		o.report(o.truck, "safety")
		return o
	}
	// again returns every job a second time, as after a crash that lost their results.
	again := func(o office) {
		rows, _ := o.s.Pool.Query(o.Context(), `
			SELECT 'dispatch_event', json_build_object('org_id', org_id, 'event_id', id), 9, 2 FROM events
			UNION ALL SELECT 'send_email', json_build_object('org_id', org_id, 'event_id', event_id, 'user_id', user_id), 9, 2 FROM email_deliveries`)
		found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (queued, error) {
			var q queued
			err := row.Scan(&q.Kind, &q.Args, &q.MaxAttempts, &q.Attempt)
			return q, err
		})
		if err != nil {
			o.Fatal(err)
		}
		*o.waiting = found
	}

	t.Run("jobs that run again", func(t *testing.T) {
		t.Parallel()
		o := setUp(t)
		o.work()
		again(o)
		o.work()
		want(o, "run twice", "sent", "sent")
	})
	t.Run("crash after the mail server took the email", func(t *testing.T) {
		t.Parallel()
		o := setUp(t)
		o.work()
		o.exec("UPDATE email_deliveries SET status = 'sending'") // what a crash leaves before the result is saved
		again(o)
		o.work()
		want(o, "crashed", "unknown", "unknown")
		if n := strings.Count(o.log.String(), "an email may not have been sent"); n != 2 {
			t.Errorf("the log names %d uncertain emails, want 2:\n%s", n, o.log)
		}
	})
	t.Run("answer lost", func(t *testing.T) {
		t.Parallel()
		o := setUp(t)
		o.mail.Next(smtptest.Lose)
		o.work()
		again(o)
		o.work()
		want(o, "answer lost", "sent", "unknown")
	})
	t.Run("refused at first", func(t *testing.T) {
		t.Parallel()
		o := setUp(t)
		o.mail.Next(smtptest.Refuse, smtptest.Refuse, smtptest.Refuse)
		if n := o.work(); n != 2 {
			t.Errorf("%d jobs failed, want 2", n)
		}
		o.wantSent("refused")
		if n := o.work(); n != 1 {
			t.Errorf("%d jobs failed, want 1", n)
		}
		o.work()
		want(o, "refused at first", "sent", "sent")
	})
	t.Run("two workers at once", func(t *testing.T) {
		t.Parallel()
		o := setUp(t)
		if err := o.dispatchAll(); err != nil {
			t.Fatal(err)
		}
		again(o)
		var group sync.WaitGroup
		for _, job := range slices.Repeat(*o.waiting, 4) {
			job.Attempt = 1
			group.Go(func() { _ = o.try(job) })
		}
		group.Wait()
		*o.waiting = nil
		// One that saw another at work reports it as uncertain, and that one then cannot save its result.
		o.wantSent("at once", "max: "+subject, "mia: "+subject)
	})
}

// dispatchAll runs only the jobs that dispatch events.
func (o office) dispatchAll() error {
	o.Helper()
	rows, _ := o.s.Pool.Query(o.Context(), "DELETE FROM river_job WHERE kind = 'dispatch_event' RETURNING kind, args, max_attempts::int, 1")
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[queued])
	for _, job := range found {
		if err == nil {
			err = o.try(job)
		}
	}
	return err
}

func TestWhoGetsEmails(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	south := addSite(t, o.s, o.admin, "South")
	o.want(o.mechanic, `"safety_defect","hold"`)
	o.want(o.manager, `"hold"`)
	olga := newOtherFleet(t, o.s)
	otherSite := decode[api.Site](t, send(t, o.s, olga, http.MethodPost, sitesPath, `{"name":"North","time_zone":"UTC"}`), http.StatusCreated)
	decode[api.UserAlerts](t, send(t, o.s, olga, http.MethodPut, alertsPath(olga.UserID),
		fmt.Sprintf(`{"sites":[{"site_id":%q,"alerts":["safety_defect","hold","missed_inspection"]}]}`, otherSite.Id)), http.StatusOK)

	minor := o.report(o.truck, "minor").Id
	o.apply(o.mechanic, minor, "comments", `,"text":"Seen"`)
	o.work()
	o.wantSent("a minor defect")

	defect := "max: Safety-critical defect on T-1, North"
	o.apply(o.mechanic, minor, "severity", `,"severity":"safety"`)
	o.work()
	o.wantSent("raised to safety", defect)
	if body := o.mail.Messages()[0].Body; !strings.HasPrefix(body, "Max raised a defect on T-1 to safety-critical.\n") {
		t.Errorf("the email says %q", body)
	}
	// None of these is a new problem.
	o.apply(o.certifier(), minor, "certifications", repaired)
	o.apply(o.mechanic, minor, "status", `,"status":"open","reason":"It is out again"`)
	o.work()
	o.wantSent("reopened", defect)

	placed := decode[api.VehicleHold](t, o.hold(o.truck, "Insurance claim"), http.StatusCreated)
	o.work()
	held := []string{"max: T-1 is on hold, North", defect, "mia: T-1 is on hold, North"}
	slices.Sort(held)
	o.wantSent("held", held...)
	decode[api.VehicleHold](t, o.release(o.truck, placed.Id), http.StatusOK)
	o.change(o.truck, fmt.Sprintf(`{"site_id":%q}`, south.Id))
	o.report(o.truck, "safety")
	o.work()
	o.wantSent("released, then a defect at another site", held...)

	// Someone who lost the role or the account gets nothing, even if the email waits already.
	o.change(o.truck, fmt.Sprintf(`{"site_id":%q}`, o.site.Id))
	decode[api.User](t, send(t, o.s, o.admin, http.MethodPatch, userPath(o.manager.UserID), `{"roles":["driver"]}`), http.StatusOK)
	decode[api.VehicleHold](t, o.hold(o.truck, "Again"), http.StatusCreated)
	if err := o.dispatchAll(); err != nil {
		t.Fatal(err)
	}
	decode[api.User](t, send(t, o.s, o.admin, http.MethodPatch, userPath(o.mechanic.UserID), `{"active":false}`), http.StatusOK)
	o.work()
	o.wantSent("without a role or account", held...)
	if states := o.emails(); states[0] != "cancelled" || states[1] != "sent" {
		t.Errorf("the emails are %q, want one cancelled", states)
	}
}

func TestEmailGivesUp(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	o.want(o.mechanic, `"hold"`)
	decode[api.VehicleHold](t, o.hold(o.truck, "Insurance claim"), http.StatusCreated)
	o.mail.Next(slices.Repeat([]smtptest.Answer{smtptest.Refuse}, 20)...)
	tries := 1
	for o.work() > 0 {
		tries++
	}
	if got := o.emails(); tries != events.Tries || !slices.Equal(got, []string{"failed"}) {
		t.Errorf("after %d tries the emails are %q, want failed after %d", tries, got, events.Tries)
	}
}

func TestMissedInspectionsShareOneMessage(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	w := watch{o.lane}
	hook := o.hook("inspection.missed")
	o.want(o.manager, `"missed_inspection"`)
	w.setSchedule(siteSchedulePath(o.site.Id), everyDay, preTrip8)
	second, slow := o.add("T-2", ""), o.add("T-10", "")
	w.setSchedule(vehicleSchedulePath(slow.Id), everyDay, `[{"inspection_type":"pre_trip","deadline":"08:00","grace_minutes":120}]`)

	w.at("28 15:00")
	w.markMissed(2)
	o.work()
	o.wantSent("while one vehicle has time left")
	w.at("28 16:00")
	w.markMissed(1)
	w.markMissed(0)
	o.work()
	const subject = "mia: 3 inspections missed at North"
	o.wantSent("after the last grace period", subject)
	if body := o.mail.Messages()[0].Body; !strings.Contains(body, "due at North by Dec 28, 2026, 8:00 AM CST:\n\n- T-1: pre-trip\n- T-10: pre-trip\n- T-2: pre-trip\n") {
		t.Errorf("the email says %q", body)
	}
	calls := o.receiver.all()
	if len(calls) != 1 || len(o.deliveries(hook.Webhook.Id, "").Items) != 1 {
		t.Fatalf("the webhook got %d calls, want 1", len(calls))
	}
	var p events.Payload
	if err := json.Unmarshal(calls[0].body, &p); err != nil || p.Missed == nil || len(p.Missed.Inspections) != 3 || p.Vehicle != nil || p.Actor != nil {
		t.Errorf("the webhook got %s, %v", calls[0].body, err)
	}

	// On the next day, one arrives before the others are missed, and one in the grace period of the last.
	signed := w.at("29 13:00")
	w.send(signed)
	w.at("29 15:00")
	w.markMissed(1)
	sub := w.finished()
	sub.Record.VehicleId, sub.Record.Scans = second.Id, []api.ZoneScan{}
	sub.Record.Signature.SignedAt = signed
	o.submit(sub)
	sub = w.finished()
	sub.Record.VehicleId, sub.Record.Scans = slow.Id, []api.ZoneScan{}
	o.submit(sub)
	w.at("29 16:00")
	w.markMissed(0)
	o.work()
	o.wantSent("once every inspection arrived", subject)

	// An undone excuse does not cause another message for the same deadline.
	w.at("30 16:00")
	w.markMissed(3)
	o.work()
	o.wantSent("on the third day", subject, subject)
	row := w.row("30").ExpectedInspection.Id
	decode[api.ExpectedInspectionDetail](t, w.excuse(row, "In the shop"), http.StatusOK)
	if rec := send(t, o.s, o.admin, http.MethodDelete, excusePath(row), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("undo = %d: %s", rec.Code, rec.Body)
	}
	w.markMissed(0)
	o.work()
	o.wantSent("after an undone excuse", subject, subject)
}

func TestWebhookEvents(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	hook := o.hook(allEvents...)
	reported := o.report(o.truck, "safety")
	o.apply(o.certifier(), reported.Id, "certifications", repaired)
	sub, _ := o.broken("Cracked")
	o.submit(sub)
	o.submit(sub) // a second time, which changes nothing
	decode[api.Amendment](t, send(t, o.s, o.driver, http.MethodPost, inspectionPath(sub.Record.Id)+"/amendments", `{"text":"It was the left one"}`), http.StatusCreated)
	placed := decode[api.VehicleHold](t, o.hold(o.truck, "Insurance claim"), http.StatusCreated)
	decode[api.VehicleHold](t, o.release(o.truck, placed.Id), http.StatusOK)
	o.work()

	calls := map[api.EventType]map[string]any{}
	var types []string
	for _, call := range o.receiver.all() {
		var p map[string]any
		if err := json.Unmarshal(call.body, &p); err != nil {
			t.Fatal(err)
		}
		kind, _ := p["type"].(string)
		types = append(types, kind)
		calls[api.EventType(kind)] = p

		// Checked as docs/WEBHOOKS.md says, without the code that signs.
		id, timestamp := call.header.Get("webhook-id"), call.header.Get("webhook-timestamp")
		secret, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(hook.Secret, "whsec_"))
		if err != nil || len(secret) != 32 {
			t.Fatalf("the secret is %q", hook.Secret)
		}
		mac := hmac.New(sha256.New, secret)
		_, _ = fmt.Fprintf(mac, "%s.%s.%s", id, timestamp, call.body)
		if want := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil)); call.header.Get("webhook-signature") != want {
			t.Errorf("%s: signature %q, want %q", kind, call.header.Get("webhook-signature"), want)
		}
		if id != p["id"] || timestamp != fmt.Sprint(o.clock.Now().Unix()) || call.header.Get("content-type") != "application/json" {
			t.Errorf("%s: headers %v", kind, call.header)
		}
	}
	slices.Sort(types)
	want := []string{
		"certification.signed", "defect.changed", "defect.reported", "defect.reported", "hold.placed", "hold.released", "inspection.amended", "inspection.submitted",
	}
	if !slices.Equal(types, want) {
		t.Fatalf("got the events %q, want %q", types, want)
	}

	// The exact fields, so that a change to what receivers get needs a change here.
	now := o.clock.Now().Format(time.RFC3339Nano)
	got := calls["hold.released"]
	delete(got, "id")
	wantHold := map[string]any{
		"type": "hold.released", "at": now, "actor": map[string]any{"id": o.manager.UserID.String(), "name": "Mia"},
		"site":    map[string]any{"id": o.site.Id.String(), "name": "North", "time_zone": "America/Chicago"},
		"vehicle": map[string]any{"id": o.truck.Id.String(), "unit_number": "T-1"},
		"hold":    map[string]any{"id": placed.Id.String(), "reason": "Insurance claim", "release_reason": "Inspected"},
	}
	if !reflect.DeepEqual(got, wantHold) {
		t.Errorf("hold.released is %v, want %v", got, wantHold)
	}
	inspection := map[string]any{
		"id": sub.Record.Id.String(), "inspection_type": "pre_trip", "received_at": now, "defects_found": 1.0,
		"completed_at": sub.Record.Signature.SignedAt.Format(time.RFC3339Nano),
	}
	for _, kind := range []api.EventType{"inspection.submitted", "inspection.amended"} {
		if got := calls[kind]["inspection"]; !reflect.DeepEqual(got, inspection) {
			t.Errorf("%s has the inspection %v, want %v", kind, got, inspection)
		}
	}
	defect := map[string]any{
		"id": reported.Id.String(), "status": "resolved", "severity": "safety", "revision": 2.0, "assignee_id": nil,
		"reported_at": now, "note": "Oil leak", "zone_name": nil, "component_name": nil,
	}
	for _, kind := range []api.EventType{"defect.changed", "certification.signed"} {
		if got := calls[kind]["defect"]; !reflect.DeepEqual(got, defect) {
			t.Errorf("%s has the defect %v, want %v", kind, got, defect)
		}
	}
	certification, _ := calls["certification.signed"]["certification"].(map[string]any)
	if certification["kind"] != "repaired" || certification["statement"] == "" || certification["record_sha256"] == "" {
		t.Errorf("certification.signed has %v", certification)
	}
}

func TestWebhookRetriesAndLog(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	hook := o.hook("hold.placed", "hold.released")
	o.receiver.next(http.StatusInternalServerError, http.StatusFound)
	placed := decode[api.VehicleHold](t, o.hold(o.truck, "Insurance claim"), http.StatusCreated)
	start := o.clock.Now()
	for i := range 2 {
		if n := o.work(); n != 1 {
			t.Fatalf("try %d: %d jobs failed, want 1", i+1, n)
		}
		o.clock.Advance(time.Minute)
	}
	if n := o.work(); n != 0 {
		t.Fatalf("%d jobs failed after the receiver works again", n)
	}
	calls := o.receiver.all()
	if len(calls) != 3 {
		t.Fatalf("the receiver got %d calls, want 3", len(calls))
	}
	for _, call := range calls[1:] {
		if call.header.Get("webhook-id") != calls[0].header.Get("webhook-id") || !bytes.Equal(call.body, calls[0].body) {
			t.Error("a later try has another ID or content")
		}
	}
	attempt := func(number, minutes, status int, err api.WebhookError) api.WebhookAttempt {
		a := api.WebhookAttempt{Number: number, At: start.Add(time.Duration(minutes) * time.Minute), ResponseStatus: &status}
		if err != "" {
			a.Error = &err
		}
		return a
	}
	got := o.deliveries(hook.Webhook.Id, "")
	want := api.WebhookDelivery{
		Id: got.Items[0].Id, EventId: uuid.MustParse(calls[0].header.Get("webhook-id")), EventType: "hold.placed", EventAt: start, Status: "delivered",
		Attempts: []api.WebhookAttempt{attempt(1, 0, 500, "bad_status"), attempt(2, 1, 302, "bad_status"), attempt(3, 2, 200, "")},
	}
	if len(got.Items) != 1 || !reflect.DeepEqual(got.Items[0], want) {
		t.Errorf("the log is %+v, want %+v", got.Items, want)
	}

	// The next one goes to an address where nobody answers, until the server gives up.
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	decode[api.Webhook](t, send(t, o.s, o.admin, http.MethodPatch, webhookPath(hook.Webhook.Id), fmt.Sprintf(`{"url":%q}`, closed.URL)), http.StatusOK)
	decode[api.VehicleHold](t, o.release(o.truck, placed.Id), http.StatusOK)
	for o.work() > 0 { //nolint:revive // each round tries again
	}
	page := o.deliveries(hook.Webhook.Id, "?limit=1")
	if d := page.Items[0]; d.EventType != "hold.released" || d.Status != "failed" || len(d.Attempts) != events.Tries ||
		d.Attempts[8].ResponseStatus != nil || *d.Attempts[8].Error != "connection_failed" || page.NextCursor == nil {
		t.Errorf("the first page is %+v", page)
	}
	page = o.deliveries(hook.Webhook.Id, "?limit=1&cursor="+*page.NextCursor)
	if len(page.Items) != 1 || page.Items[0].EventType != "hold.placed" || page.NextCursor != nil {
		t.Errorf("the second page is %+v", page)
	}

	// Without the webhook, what still waits goes nowhere.
	decode[api.VehicleHold](t, o.hold(o.truck, "Again"), http.StatusCreated)
	if err := o.dispatchAll(); err != nil {
		t.Fatal(err)
	}
	if rec := send(t, o.s, o.admin, http.MethodDelete, webhookPath(hook.Webhook.Id), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body)
	}
	if n := o.work(); n != 0 || len(o.receiver.all()) != 3 {
		t.Errorf("after deleting the webhook %d jobs fail, and the receiver has %d calls", n, len(o.receiver.all()))
	}
	wantProblem(t, send(t, o.s, o.admin, http.MethodGet, webhookPath(hook.Webhook.Id)+"/deliveries", ""), http.StatusNotFound, "not_found")
}

func TestWebhookAddresses(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	hook := o.hook("hold.placed")
	o.s.WebhookNetwork = webhooks.Network{}
	for url, code := range map[string]string{
		o.receiver.url: "address_not_allowed", "https://localhost/": "address_not_allowed", "https://10.0.0.1/": "address_not_allowed",
		"https://kilroy.invalid/": "address_not_found",
	} {
		wantProblem(t, send(t, o.s, o.admin, http.MethodPost, webhooksPath, webhookBody(url, "hold.placed")), http.StatusUnprocessableEntity, code)
		wantProblem(t, send(t, o.s, o.admin, http.MethodPatch, webhookPath(hook.Webhook.Id), fmt.Sprintf(`{"url":%q}`, url)), http.StatusUnprocessableEntity, code)
	}
	for _, body := range []string{
		`{}`, `{"url":"https://8.8.8.8/"}`, webhookBody("https://8.8.8.8/"), webhookBody("https://8.8.8.8/", "defect.fixed"),
		webhookBody("http://8.8.8.8/", "hold.placed"), webhookBody("", "hold.placed"),
	} {
		wantProblem(t, send(t, o.s, o.admin, http.MethodPost, webhooksPath, body), http.StatusBadRequest, "bad_request")
	}
	if got := decode[api.WebhookList](t, send(t, o.s, o.admin, http.MethodGet, webhooksPath, ""), http.StatusOK).Items; !reflect.DeepEqual(got, []api.Webhook{hook.Webhook}) {
		t.Errorf("the webhooks are %+v, want only %+v", got, hook.Webhook)
	}

	// The settings can change after a webhook was saved, and so can what its name leads to.
	decode[api.VehicleHold](t, o.hold(o.truck, "Insurance claim"), http.StatusCreated)
	if err := o.dispatchAll(); err != nil {
		t.Fatal(err)
	}
	var args []byte
	if err := o.s.Pool.QueryRow(t.Context(), "SELECT args FROM river_job WHERE kind = 'send_webhook'").Scan(&args); err != nil {
		t.Fatal(err)
	}
	strict := webhooks.Worker{Pool: o.s.Pool, Clock: o.s.Clock}
	if err := work(o, strict, queued{Args: args, Attempt: 1, MaxAttempts: 9}); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("sending to a private address gives %v", err)
	}
	if a := o.deliveries(hook.Webhook.Id, "").Items[0].Attempts; len(a) != 1 || *a[0].Error != "address_not_allowed" || len(o.receiver.all()) != 0 {
		t.Errorf("the log is %+v after %d calls", a, len(o.receiver.all()))
	}
}

func TestAlertsAndWebhooksAreAudited(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	o.want(o.mechanic, `"hold","safety_defect","hold"`)
	o.want(o.mechanic, `"safety_defect","hold"`) // the same again, which adds no entry
	hook := o.hook("hold.placed")
	path := webhookPath(hook.Webhook.Id)
	decode[api.Webhook](t, send(t, o.s, o.admin, http.MethodPatch, path, `{"event_types":["hold.released","hold.placed"]}`), http.StatusOK)
	decode[api.Webhook](t, send(t, o.s, o.admin, http.MethodPatch, path, `{}`), http.StatusOK)
	send(t, o.s, o.admin, http.MethodDelete, path, "")

	rows, _ := o.s.Pool.Query(t.Context(), `
		SELECT concat_ws(' ', action, before::text, '>', after::text) FROM audit_entries
		WHERE action LIKE 'webhook.%' OR action = 'user.alerts_changed' ORDER BY id`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	host := strings.TrimSuffix(o.receiver.url, "/hook?token=SECRET-TOKEN")
	webhook := func(types string) string { return fmt.Sprintf(`{"host": %q, "event_types": [%s]}`, host, types) }
	one, two := webhook(`"hold.placed"`), webhook(`"hold.placed", "hold.released"`)
	want := []string{
		fmt.Sprintf(`user.alerts_changed {"sites": []} > {"sites": [{"alerts": ["hold", "safety_defect"], "site_id": %q}]}`, o.site.Id),
		"webhook.created > " + one, "webhook.updated " + one + " > " + two, "webhook.deleted " + two + " >",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the log has\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestAlertChoices(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	south := addSite(t, o.s, o.admin, "South")
	body := func(sites string) string { return `{"sites":[` + sites + `]}` }
	site := func(id uuid.UUID, alerts string) string {
		return fmt.Sprintf(`{"site_id":%q,"alerts":[%s]}`, id, alerts)
	}
	put := func(actor access.Actor, user uuid.UUID, body string) *httptest.ResponseRecorder {
		return send(t, o.s, actor, http.MethodPut, alertsPath(user), body)
	}

	want := api.UserAlerts{EmailConfigured: true, Sites: []api.SiteAlerts{
		{SiteId: o.site.Id, Alerts: []api.AlertKind{"hold", "missed_inspection"}}, {SiteId: south.Id, Alerts: []api.AlertKind{"safety_defect"}},
	}}
	got := decode[api.UserAlerts](t, put(o.manager, o.manager.UserID, body(site(south.Id, `"safety_defect"`)+","+site(o.site.Id, `"missed_inspection","hold"`))), http.StatusOK)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("saved %+v, want %+v", got, want)
	}
	if got := decode[api.UserAlerts](t, send(t, o.s, o.admin, http.MethodGet, alertsPath(o.manager.UserID), ""), http.StatusOK); !reflect.DeepEqual(got, want) {
		t.Errorf("an admin sees %+v, want %+v", got, want)
	}
	o.s.Email = false
	none := decode[api.UserAlerts](t, put(o.manager, o.manager.UserID, body(site(o.site.Id, ""))), http.StatusOK)
	if len(none.Sites) != 0 || none.Sites == nil || none.EmailConfigured {
		t.Errorf("without any alert: %+v", none)
	}

	for what, bad := range map[string]string{
		"no list": `{}`, "unknown site": body(site(newID(), `"hold"`)), "unknown alert": body(site(o.site.Id, `"rain"`)),
		"twice":            body(site(o.site.Id, `"hold"`) + "," + site(o.site.Id, `"safety_defect"`)),
		"not for its role": body(site(o.site.Id, `"missed_inspection"`)),
	} {
		if rec := put(o.mechanic, o.mechanic.UserID, bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400: %s", what, rec.Code, rec.Body)
		}
	}
	wantProblem(t, put(o.admin, o.driver.UserID, body(site(o.site.Id, `"hold"`))), http.StatusBadRequest, "bad_request")

	// Others' choices are not theirs to see or change.
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		for _, actor := range []access.Actor{o.mechanic, newActor(o)} {
			wantProblem(t, send(t, o.s, actor, method, alertsPath(o.manager.UserID), body("")), http.StatusNotFound, "not_found")
		}
		wantProblem(t, send(t, o.s, o.driver, method, alertsPath(o.driver.UserID), body("")), http.StatusForbidden, "forbidden")
	}
}

// newActor returns the admin of another org.
func newActor(o office) access.Actor {
	return access.Actor{OrgID: newID(), UserID: newID(), Roles: []api.Role{api.RoleAdmin}}
}

func TestWebhookAccess(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	hook := o.hook("hold.placed")
	olga := newOtherFleet(t, o.s)
	path := webhookPath(hook.Webhook.Id)
	calls := [][3]string{
		{http.MethodPatch, path, `{"event_types":["hold.released"]}`}, {http.MethodGet, path + "/deliveries", ""}, {http.MethodDelete, path, ""},
	}
	for _, c := range calls {
		wantProblem(t, send(t, o.s, olga, c[0], c[1], c[2]), http.StatusNotFound, "not_found")
	}
	if got := decode[api.WebhookList](t, send(t, o.s, olga, http.MethodGet, webhooksPath, ""), http.StatusOK); len(got.Items) != 0 {
		t.Errorf("another org sees %+v", got.Items)
	}
	calls = append(calls, [3]string{http.MethodGet, webhooksPath, ""}, [3]string{http.MethodPost, webhooksPath, webhookBody(o.receiver.url, "hold.placed")})
	for _, actor := range []access.Actor{o.manager, o.mechanic, o.driver} {
		for _, c := range calls {
			wantProblem(t, send(t, o.s, actor, c[0], c[1], c[2]), http.StatusForbidden, "forbidden")
		}
	}
	decode[api.VehicleHold](t, send(t, o.s, olga, http.MethodPost, holdsPath(newLaneFor(t, o, olga)), `{"reason":"Theirs"}`), http.StatusCreated)
	o.work()
	if n := len(o.receiver.all()); n != 0 {
		t.Errorf("the webhook got %d events of another org", n)
	}
}

// newLaneFor adds a vehicle to another org.
func newLaneFor(t *testing.T, o office, admin access.Actor) api.Vehicle {
	t.Helper()
	return newLane(t, o.s, admin).truck
}

func TestOldEventsAreRemoved(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	o.want(o.mechanic, `"hold"`)
	hook := o.hook("hold.placed", "hold.released")
	placed := decode[api.VehicleHold](t, o.hold(o.truck, "Insurance claim"), http.StatusCreated)
	o.work()
	o.clock.Advance(2 * 24 * time.Hour)
	decode[api.VehicleHold](t, o.release(o.truck, placed.Id), http.StatusOK)
	o.work()
	o.clock.Advance(29 * 24 * time.Hour)
	cleaner := notify.Cleaner{Pool: o.s.Pool, Clock: o.s.Clock, Logger: o.s.Logger}
	if err := cleaner.Work(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if left := o.deliveries(hook.Webhook.Id, "").Items; len(left) != 1 || left[0].EventType != "hold.released" || len(o.emails()) != 0 {
		t.Errorf("deliveries %+v and emails %q are left, want one delivery", left, o.emails())
	}
}

// Runs the real queue with a job that was running when the server crashed.
func TestCrashedJobsRunAgain(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	o.want(o.mechanic, `"hold"`)
	hook := o.hook("hold.placed")
	decode[api.VehicleHold](t, o.hold(o.truck, "Insurance claim"), http.StatusCreated)
	o.exec("UPDATE river_job SET state = 'running', attempt = 1, attempted_at = now() - interval '3 minutes', attempted_by = '{crashed}'")

	pool, now := o.s.Pool, clock.System{}
	startServer(t, pool,
		jobs.Work(notify.Dispatcher{Pool: pool, Clock: now, Email: true}),
		jobs.Work(notify.EmailWorker{Pool: pool, Clock: now, Logger: o.s.Logger, Mailer: mailer(o.mail), PublicURL: o.s.PublicURL}),
		jobs.Work(webhooks.Worker{Pool: pool, Clock: now, Network: localNetwork}),
	)
	deadline := time.After(50 * time.Second)
	for !slices.Equal(o.emails(), []string{"sent"}) || len(o.deliveries(hook.Webhook.Id, "").Items) != 1 ||
		o.deliveries(hook.Webhook.Id, "").Items[0].Status != "delivered" {
		select {
		case <-deadline:
			t.Fatalf("emails %q, webhook calls %d", o.sent(), len(o.receiver.all()))
		case <-time.After(100 * time.Millisecond):
		}
	}
	o.wantSent("after a crash", "max: T-1 is on hold, North")
	if n := len(o.receiver.all()); n != 1 {
		t.Errorf("the webhook got %d calls, want 1", n)
	}
}

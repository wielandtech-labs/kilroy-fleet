// SPDX-License-Identifier: AGPL-3.0-or-later

package notify

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/events"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/smtptest"
)

var (
	at      = time.Date(2026, 12, 28, 14, 0, 0, 0, time.UTC)
	id      = uuid.MustParse("01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3")
	dallas  = events.Site{ID: id, Name: "Dallas", TimeZone: "America/Chicago"}
	truck   = events.Vehicle{ID: id, UnitNumber: "T-12"}
	dana    = events.Person{ID: id, Name: "Dana"}
	noCheck = func() error { return nil }
)

const footer = `
You get this email because it is chosen for you in Kilroy Fleet. Change it here:
https://kilroy.example.com/alerts
`

func TestEmails(t *testing.T) {
	front, lamp := "Front", "Low beam"
	defect := events.Defect{ID: id, Severity: "safety", ReportedAt: at, Note: "It is out", ZoneName: &front, ComponentName: &lamp}
	bare := defect
	bare.ZoneName, bare.ComponentName = nil, nil
	missed := func(units ...string) *events.MissedInspection {
		m := events.MissedInspection{DeadlineAt: at}
		for _, unit := range units {
			m.Inspections = append(m.Inspections, events.Missed{Vehicle: events.Vehicle{UnitNumber: unit}, InspectionType: "pre_trip"})
		}
		return &m
	}
	const doNotOperate = `
Everyone sees “Do not operate” on this vehicle until the defect has a signed certification.

Open the defect:
https://kilroy.example.com/defects/01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3
`
	for _, tt := range []struct {
		name          string
		alert         api.AlertKind
		payload       events.Payload
		subject, body string
	}{
		{
			"reported", "safety_defect", events.Payload{Defect: &defect, Change: &api.DefectEvent{Kind: "reported"}},
			"Safety-critical defect on T-12, Dallas", `Dana reported a safety-critical defect on T-12.

Site: Dallas
Component: Front: Low beam
Reported: Dec 28, 2026, 8:00 AM CST
Problem: It is out
` + doNotOperate,
		},
		{
			"raised", "safety_defect", events.Payload{Defect: &bare, Change: &api.DefectEvent{Kind: "severity_changed"}},
			"Safety-critical defect on T-12, Dallas", `Dana raised a defect on T-12 to safety-critical.

Site: Dallas
Reported: Dec 28, 2026, 8:00 AM CST
Problem: It is out
` + doNotOperate,
		},
		{
			"hold", "hold", events.Payload{Hold: &events.Hold{Reason: "Insurance <claim>"}},
			"T-12 is on hold, Dallas", `Dana placed a hold on T-12.

Site: Dallas
Placed: Dec 28, 2026, 8:00 AM CST
Reason: Insurance <claim>

Everyone sees “Do not operate” on this vehicle until a manager releases the hold.

Open the vehicle:
https://kilroy.example.com/vehicles/01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3
`,
		},
		{
			"one missed", "missed_inspection", events.Payload{Missed: missed("T-1")},
			"1 inspection missed at Dallas", `The server has not received this inspection, due at Dallas by Dec 28, 2026, 8:00 AM CST:

- T-1: pre-trip

If a phone had no signal, an inspection that was already done still counts once the phone sends it.

Open the dashboard:
https://kilroy.example.com/
`,
		},
		{
			"two missed", "missed_inspection", events.Payload{Missed: missed("T-1", "T-2")},
			"2 inspections missed at Dallas", `The server has not received these inspections, due at Dallas by Dec 28, 2026, 8:00 AM CST:

- T-1: pre-trip
- T-2: pre-trip

If a phone had no signal, an inspection that was already done still counts once the phone sends it.

Open the dashboard:
https://kilroy.example.com/
`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.payload.At, tt.payload.Site, tt.payload.Vehicle, tt.payload.Actor = at, dallas, &truck, &dana
			payload, err := json.Marshal(tt.payload)
			if err != nil {
				t.Fatal(err)
			}
			subject, body, err := compose(tt.alert, payload, "https://kilroy.example.com")
			if err != nil || subject != tt.subject {
				t.Errorf("subject = %q, %v; want %q", subject, err, tt.subject)
			}
			if want := tt.body + footer; body != want {
				t.Errorf("body:\n%s\nwant:\n%s", body, want)
			}
		})
	}
}

func TestSend(t *testing.T) {
	// Its certificate is for example.com and 127.0.0.1.
	https := httptest.NewUnstartedServer(http.NotFoundHandler())
	https.StartTLS()
	defer https.Close()
	roots := x509.NewCertPool()
	roots.AddCert(https.Certificate())

	server := smtptest.New(t, &tls.Config{Certificates: https.TLS.Certificates, MinVersion: tls.VersionTLS12})
	m := Mailer{Addr: server.Addr, Security: StartTLS, Username: "kilroy", Password: "hunter2", From: mail.Address{Name: "Kilroy", Address: "kilroy@example.com"}}
	message, err := email{
		id: "1", from: m.From, to: mail.Address{Name: "Zoë\r\nBcc: x@example.com", Address: "zoe@example.com"},
		subject: "Straße\r\nBcc: x@example.com", body: ".\nA line that starts the end\n" + strings.Repeat("ä", 500) + "\n", at: at,
	}.encode("https://kilroy.example.com")
	if err != nil {
		t.Fatal(err)
	}

	if err := m.send(t.Context(), "zoe@example.com", message, noCheck); err == nil || errors.Is(err, errUncertain) {
		t.Errorf("with an unknown certificate: %v, want a failure", err)
	}
	m.roots = roots
	if err := m.send(t.Context(), "zoe@example.com", message, noCheck); err != nil {
		t.Fatal(err)
	}
	got := server.Messages()
	if len(got) != 1 {
		t.Fatalf("the server got %d messages, want 1", len(got))
	}
	if g := got[0]; !g.Encrypted || g.SignedIn == "" || g.To != "zoe@example.com" || g.Header.Get("Bcc") != "" ||
		g.Header.Get("Message-ID") != "<1@kilroy.example.com>" || !strings.HasPrefix(g.Body, ".\nA line") || strings.Count(g.Body, "ä") != 500 {
		t.Errorf("the server got %+v", g)
	}

	plain := smtptest.New(t, nil)
	m.Addr = plain.Addr
	if err := m.send(t.Context(), "zoe@example.com", message, noCheck); err == nil {
		t.Error("the email went to a server without encryption")
	}
	m.Security, m.Username = NoTLS, ""
	stop := errors.New("stop")
	if err := m.send(t.Context(), "zoe@example.com", message, func() error { return stop }); !errors.Is(err, stop) {
		t.Errorf("a refused commit gives %v", err)
	}
	plain.Next(smtptest.Refuse, smtptest.Lose)
	if err := m.send(t.Context(), "zoe@example.com", message, noCheck); err == nil || errors.Is(err, errUncertain) {
		t.Errorf("a refused message gives %v", err)
	}
	if got := plain.Messages(); len(got) != 0 {
		t.Errorf("the server kept %d messages, want none", len(got))
	}
	if err := m.send(t.Context(), "zoe@example.com", message, noCheck); !errors.Is(err, errUncertain) {
		t.Errorf("a lost answer gives %v, want errUncertain", err)
	}
}

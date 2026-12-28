// SPDX-License-Identifier: AGPL-3.0-or-later

package notify

import (
	"bytes"
	_ "embed" // for the text
	"encoding/json"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"net/url"
	"strings"
	"sync"
	"text/template"
	"time"
	_ "time/tzdata" // for servers whose system has no time zone files

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/events"
)

//go:embed en.json
var english []byte

type text struct {
	Subject string
	Body    []string
}

type texts struct {
	Time             string
	Footer           []string
	InspectionType   map[api.InspectionType]string `json:"inspection_type"`
	SafetyDefect     text                          `json:"safety_defect"`
	Hold             text
	MissedInspection text `json:"missed_inspection"`
}

var emails = sync.OnceValue(func() texts {
	var t texts
	if err := json.Unmarshal(english, &t); err != nil {
		panic(err) // the file is part of the binary, and a test reads it
	}
	return t
})

// content is what the texts can use.
type content struct {
	events.Payload
	PublicURL string
	zone      *time.Location
}

// Raised reports whether the defect was reported earlier with a lower severity.
func (c content) Raised() bool { return c.Change.Kind == api.DefectEventKindSeverityChanged }

// AlertsURL is where people choose their emails.
func (c content) AlertsURL() string { return c.PublicURL + "/alerts" }

// Time writes a time as people at the site read it.
func (c content) Time(t time.Time) string { return t.In(c.zone).Format(emails().Time) }

// InspectionType is the name of a type of inspection.
func (c content) InspectionType(t api.InspectionType) string { return emails().InspectionType[t] }

// compose writes the subject and text of the email about an event.
func compose(alert api.AlertKind, payload []byte, publicURL string) (subject, body string, err error) {
	c := content{PublicURL: publicURL}
	if err := json.Unmarshal(payload, &c.Payload); err != nil {
		return "", "", fmt.Errorf("read an event: %w", err)
	}
	if c.zone, err = time.LoadLocation(c.Site.TimeZone); err != nil {
		return "", "", err
	}
	var t text
	switch alert {
	case api.AlertKindSafetyDefect:
		t = emails().SafetyDefect
	case api.AlertKindHold:
		t = emails().Hold
	case api.AlertKindMissedInspection:
		t = emails().MissedInspection
	default:
		return "", "", fmt.Errorf("there is no email for %q", alert)
	}
	if subject, err = fill(t.Subject, c); err != nil {
		return "", "", err
	}
	body, err = fill(strings.Join(append(append([]string{}, t.Body...), emails().Footer...), "\n")+"\n", c)
	return subject, body, err
}

func fill(text string, c content) (string, error) {
	t, err := template.New("email").Parse(text)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	err = t.Execute(&out, c)
	return out.String(), err
}

// email is a message to one person. Its ID is the same with every try.
type email struct {
	id            string
	from, to      mail.Address
	subject, body string
	at            time.Time
}

// encode returns the message as mail servers send it.
func (e email) encode(publicURL string) ([]byte, error) {
	host := "kilroy"
	if u, err := url.Parse(publicURL); err == nil {
		host = u.Hostname()
	}
	var out bytes.Buffer
	for _, header := range [][2]string{
		{"From", e.from.String()},
		{"To", e.to.String()},
		{"Subject", mime.QEncoding.Encode("utf-8", e.subject)},
		{"Date", e.at.Format(time.RFC1123Z)},
		{"Message-ID", "<" + e.id + "@" + host + ">"},
		{"Auto-Submitted", "auto-generated"}, // so that nobody's vacation notice answers it
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
	} {
		fmt.Fprintf(&out, "%s: %s\r\n", header[0], header[1])
	}
	out.WriteString("\r\n")
	w := quotedprintable.NewWriter(&out)
	if _, err := w.Write([]byte(e.body)); err != nil {
		return nil, err
	}
	err := w.Close()
	return out.Bytes(), err
}

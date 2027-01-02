// SPDX-License-Identifier: AGPL-3.0-or-later

package exports

import (
	_ "embed" // for the text
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/defects"
)

//go:embed en.json
var english []byte

var texts = sync.OnceValue(func() map[string]string {
	var t map[string]string
	if err := json.Unmarshal(english, &t); err != nil {
		panic(err) // the file is part of the binary, and a test reads it
	}
	return t
})

// text returns the text with a name. The other arguments are pairs of a placeholder's name and
// its value.
func text(name string, values ...string) string {
	found, ok := texts()[name]
	if !ok {
		return name // a test makes sure that every name has a text
	}
	pairs := make([]string, len(values))
	for i := 0; i+1 < len(values); i += 2 {
		pairs[i], pairs[i+1] = "{"+values[i]+"}", values[i+1]
	}
	return strings.NewReplacer(pairs...).Replace(found)
}

// counted returns the text for a number.
func counted(name string, count int) string {
	if count == 1 {
		return text(name + ".one")
	}
	return text(name+".other", "count", strconv.Itoa(count))
}

func localTime(t time.Time, zone *time.Location) string {
	return t.In(zone).Format(text("format.time"))
}

func utcTime(t time.Time) string { return t.UTC().Format(text("format.utc")) }

func day(t time.Time) string { return t.Format(text("format.day")) }

// both gives a time as people at the site read it, and in UTC.
func both(t time.Time, zone *time.Location) string {
	return text("format.both", "local", localTime(t, zone), "utc", utcTime(t))
}

func level(l *api.ScanVerdict) string {
	if l == nil {
		return text("verdict.none")
	}
	return text("verdict." + string(*l))
}

func number(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

// describe says what happened in an event of a defect.
func (d document) describe(e defects.Event) string {
	who := text("somebody")
	if e.ActorID != nil {
		who = d.history.name(*e.ActorID, e.At)
	}
	note := ""
	if e.Text != nil {
		note = *e.Text
	}
	var lines []string
	add := func(name string, values ...string) {
		lines = append(lines, text(name, append(values, "name", who)...))
	}
	switch e.Kind {
	case api.DefectEventKindReported, api.DefectEventKindStillPresent, api.DefectEventKindCommented, api.DefectEventKindWorkRecorded:
		add("event." + string(e.Kind))
	case api.DefectEventKindSeverityChanged:
		add("event.severity_changed", "severity", text("severity."+string(*e.Severity)))
	case api.DefectEventKindAssigned:
		if e.AssigneeID == nil {
			add("event.unassigned")
		} else {
			add("event.assigned", "assignee", d.history.name(*e.AssigneeID, e.At))
		}
	case api.DefectEventKindStatusChanged:
		switch *e.Status {
		case api.DefectStatusResolved:
			add("event.certified")
		case api.DefectStatusClosed:
			add("event.closed")
		default:
			add("event.status_changed", "status", text("status."+string(*e.Status)))
		}
	}
	if note != "" {
		lines = append(lines, note)
	}
	if w := e.Work; w != nil {
		for _, p := range w.Parts {
			lines = append(lines, text("work.part", "quantity", number(p.Quantity), "name", p.Name))
		}
		if w.LaborHours != nil {
			lines = append(lines, text("work.labor", "hours", number(*w.LaborHours)))
		}
		if w.MeterReading != nil && w.MeterUnit != nil {
			lines = append(lines, text("work.meter", "reading", number(*w.MeterReading), "unit", text("meter."+string(*w.MeterUnit))))
		}
	}
	if len(e.PhotoIDs) > 0 {
		lines = append(lines, counted("photos", len(e.PhotoIDs)))
	}
	if e.NoPhotoReason != nil {
		lines = append(lines, text("event.no_photo", "reason", text("no_photo."+string(*e.NoPhotoReason))))
	}
	return strings.Join(lines, "\n")
}

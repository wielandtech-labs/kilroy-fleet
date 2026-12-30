// SPDX-License-Identifier: AGPL-3.0-or-later

package exports

import (
	"bytes"
	"encoding/csv"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/spreadsheet"
)

// csvColumns are the headers. Whoever processes these files depends on them, so only add to them.
var csvColumns = []string{
	"inspection_id", "inspection_type", "basis", "completed_at", "time_zone", "completed_at_utc", "received_at_utc",
	"unit_number", "vehicle_type", "vin", "serial_number", "plate", "site", "driver", "template_version", "verification",
	"zone", "scans", "component", "answer",
	"defect_id", "defect_severity", "defect_note", "defect_photos", "defect_status", "certifications",
	"driver_reviews", "amendments", "signed_statement", "record_sha256", "record_matches_hash",
}

const (
	csvTime = "2006-01-02 15:04:05"
	between = " | " // several things in one cell
)

// writeCSV returns one row for each answer. The columns about the whole inspection are the same in
// each of its rows.
func writeCSV(d document) ([]byte, error) {
	var file bytes.Buffer
	file.WriteString(spreadsheet.ByteOrderMark)
	w := csv.NewWriter(&file)
	_ = w.Write(csvColumns) // Flush reports any error, and a buffer has none
	for _, r := range d.Reports {
		before, after := d.csvInspection(r)
		byComponent := map[string]defect{}
		for _, found := range r.Defects {
			byComponent[found.Report.Id.String()] = found
		}
		for _, z := range r.Template.Content.Zones {
			scans := r.csvScans(z.ID.String())
			for _, c := range z.Components {
				a := r.answer(c)
				row := append(append([]string{}, before...), z.Name, scans, c.Name, text("answer."+string(a.Result)))
				if a.Defect != nil {
					row = append(row, d.csvDefect(byComponent[a.Defect.Id.String()])...)
				} else {
					row = append(row, "", "", "", "", "", "")
				}
				row = append(row, after...)
				for i, cell := range row {
					row[i] = spreadsheet.Neutralize(cell)
				}
				_ = w.Write(row)
			}
		}
	}
	w.Flush()
	return file.Bytes(), w.Error()
}

func (d document) csvInspection(r report) (before, after []string) {
	basis := "part.policy"
	if r.isFederal() {
		basis = "part.federal"
	}
	before = []string{
		r.Record.Id.String(), text("inspection_type." + string(r.InspectionType)), text(basis),
		r.CompletedAt.In(r.Zone).Format(csvTime), r.TimeZone, r.CompletedAt.UTC().Format(csvTime), r.ReceivedAt.UTC().Format(csvTime),
		r.Vehicle.UnitNumber, r.Type, r.Vehicle.VIN, r.Vehicle.SerialNumber, r.Vehicle.Plate, r.Site,
		d.history.name(r.driver(), r.CompletedAt), strconv.Itoa(int(r.Template.Number)), level(r.Level),
	}
	var reviews, amendments []string
	for _, v := range r.Reviews {
		reviews = append(reviews, d.csvSigned(v.Record.SignerId, v.ReviewedAt, v.Record.Statement))
	}
	for _, a := range r.Amendments {
		amendments = append(amendments, d.csvSigned(a.AuthorID, a.CreatedAt, a.Text))
	}
	same := "csv.no"
	if r.Matches {
		same = "csv.yes"
	}
	after = []string{
		strings.Join(reviews, between), strings.Join(amendments, between), r.Record.Signature.Statement, r.RecordSHA256, text(same),
	}
	return before, after
}

// csvSigned says who wrote something and when.
func (d document) csvSigned(who uuid.UUID, at time.Time, what string) string {
	return d.history.name(who, at) + ", " + utcTime(at) + ": " + what
}

func (d document) csvDefect(f defect) []string {
	var signed []string
	for i, c := range f.Tracked.Certifications {
		kind := text("certification." + string(c.Kind))
		if c.Reason != nil {
			kind += " (" + *c.Reason + ")"
		}
		if !f.counts(i) {
			kind += ", " + text("csv.reopened")
		}
		signed = append(signed, kind+", "+d.csvSigned(c.SignerID, c.SignedAt, c.Statement))
	}
	return []string{
		f.Tracked.ID.String(), text("severity." + string(f.Tracked.Severity)), f.Report.Note, strconv.Itoa(len(f.Report.PhotoIds)),
		text("status." + string(f.Tracked.Status)), strings.Join(signed, between),
	}
}

func (r report) csvScans(zoneID string) string {
	var found []string
	for i, scan := range r.Record.Scans {
		if scan.ZoneId.String() == zoneID {
			found = append(found, text("method."+string(scan.Method))+": "+text("verdict."+string(r.Verdicts[i].Verdict)))
		}
	}
	return strings.Join(found, between)
}

// counts reports whether a certification still holds. Reopening the defect ends that.
func (f defect) counts(certification int) bool {
	fixed := f.Tracked.Status == api.DefectStatusResolved || f.Tracked.Status == api.DefectStatusClosed
	return fixed && certification == len(f.Tracked.Certifications)-1
}

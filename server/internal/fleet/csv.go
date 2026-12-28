// SPDX-License-Identifier: AGPL-3.0-or-later

package fleet

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/schedules"
)

// columns are the headers of a CSV file, in the order they are exported.
var columns = []string{"unit_number", "type", "site", "vin", "serial_number", "plate", "meter_unit"}

// byteOrderMark tells Excel that a file is UTF-8.
const byteOrderMark = "\ufeff"

// Import says what importing a file did, or would do.
type Import struct {
	Created, Updated, Unchanged int
	Warnings                    []RowIssue
}

// RowIssue is something wrong in a file. Rows are numbered as a spreadsheet does, so the
// headers are row 1. The column is empty if the whole row is at fault.
type RowIssue struct {
	Row             int
	Column, Message string
}

// RowErrors is every mistake that stopped an import.
type RowErrors []RowIssue

func (e RowErrors) Error() string {
	return fmt.Sprintf("the file has %d errors, the first in row %d, column %q: %s", len(e), e[0].Row, e[0].Column, e[0].Message)
}

// ExportVehicles returns the active vehicles of an org as a CSV file, sorted by unit number.
func (s Store) ExportVehicles(ctx context.Context, orgID uuid.UUID) ([]byte, error) {
	q := db.New(s.Pool)
	vehicles, err := listVehicles(ctx, q, orgID, uuid.Nil, allRows)
	if err != nil {
		return nil, err
	}
	// Read after the vehicles, so that these include every type and site they name.
	types, err := listTypes(ctx, q, orgID, uuid.Nil, allRows)
	if err != nil {
		return nil, err
	}
	sites, err := listSites(ctx, q, orgID, uuid.Nil, allRows)
	if err != nil {
		return nil, err
	}
	names := map[uuid.UUID]string{}
	for _, t := range types {
		names[t.ID] = t.Name
	}
	for _, site := range sites {
		names[site.ID] = site.Name
	}
	slices.SortStableFunc(vehicles, func(a, b Vehicle) int { return cmp.Compare(key(a.UnitNumber), key(b.UnitNumber)) })

	var file bytes.Buffer
	file.WriteString(byteOrderMark)
	w := csv.NewWriter(&file)
	_ = w.Write(columns) // Flush reports any error, and a buffer has none
	for _, v := range vehicles {
		if v.Status != active {
			continue
		}
		cells := []string{v.UnitNumber, names[v.TypeID], names[v.SiteID], v.VIN, v.SerialNumber, v.Plate, v.MeterUnit}
		for i, cell := range cells {
			cells[i] = neutralize(cell)
		}
		_ = w.Write(cells)
	}
	w.Flush()
	return file.Bytes(), w.Error()
}

// ImportVehicles adds and updates vehicles from a CSV file, all of them or none. A dry run
// does everything but save. The error is a RowErrors if the file has mistakes.
func (s Store) ImportVehicles(ctx context.Context, actor access.Actor, file io.Reader, dryRun bool) (Import, error) {
	rows, err := readRows(file)
	if err != nil {
		return Import{}, err
	}
	var result Import
	err = s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		plan, err := planImport(ctx, q, actor.OrgID, rows)
		if err != nil {
			return err
		}
		result = plan.result
		if dryRun {
			return nil
		}
		for _, v := range plan.created {
			if _, err := s.insertVehicle(ctx, tx, q, actor, v); err != nil {
				return err
			}
		}
		for _, u := range plan.updated {
			if err := s.saveVehicle(ctx, tx, q, actor, u.before, u.after); err != nil {
				return err
			}
		}
		return schedules.Refresh(ctx, tx, actor.OrgID, nil, s.Clock.Now())
	})
	return result, err
}

type importPlan struct {
	created []Vehicle
	updated []struct{ before, after Vehicle }
	result  Import
}

// planImport checks every row against the org's fleet and works out what to save.
func planImport(ctx context.Context, q *db.Queries, orgID uuid.UUID, rows []row) (importPlan, error) {
	types, err := listTypes(ctx, q, orgID, uuid.Nil, allRows)
	if err != nil {
		return importPlan{}, err
	}
	sites, err := listSites(ctx, q, orgID, uuid.Nil, allRows)
	if err != nil {
		return importPlan{}, err
	}
	vehicles, err := listVehicles(ctx, q, orgID, uuid.Nil, allRows)
	if err != nil {
		return importPlan{}, err
	}
	typeIDs, siteIDs, retiredSites := map[string]uuid.UUID{}, map[string]uuid.UUID{}, map[string]bool{}
	for _, t := range types {
		typeIDs[key(t.Name)] = t.ID
	}
	for _, site := range sites {
		if site.Status == active {
			siteIDs[key(site.Name)] = site.ID
		} else {
			retiredSites[key(site.Name)] = true
		}
	}
	current, former := map[string]Vehicle{}, map[string][]Vehicle{}
	for _, v := range vehicles {
		if k := key(v.UnitNumber); v.Status == active {
			current[k] = v
		} else {
			former[k] = append(former[k], v)
		}
	}

	var plan importPlan
	var problems RowErrors
	firstRow := map[string]int{} // by unit number
	for _, r := range rows {
		report := func(column, message string) { problems = append(problems, RowIssue{r.number, column, message}) }
		known := len(problems)

		v, mistakes := Vehicle{
			UnitNumber: r.cells["unit_number"], VIN: r.cells["vin"], SerialNumber: r.cells["serial_number"],
			Plate: r.cells["plate"], MeterUnit: strings.ToLower(r.cells["meter_unit"]), Status: active,
		}.clean()
		for _, m := range mistakes {
			report(m.field, m.message)
		}
		var ok bool
		if v.TypeID, ok = typeIDs[key(r.cells["type"])]; !ok {
			report("type", fmt.Sprintf("there is no vehicle type named %q", r.cells["type"]))
		}
		if v.SiteID, ok = siteIDs[key(r.cells["site"])]; !ok && retiredSites[key(r.cells["site"])] {
			report("site", fmt.Sprintf("the site %q is retired; reactivate it first, or choose another one", r.cells["site"]))
		} else if !ok {
			report("site", fmt.Sprintf("there is no site named %q", r.cells["site"]))
		}
		unit := key(v.UnitNumber)
		if first, ok := firstRow[unit]; ok && unit != "" {
			report("unit_number", fmt.Sprintf("row %d has the same unit number", first))
		} else {
			firstRow[unit] = r.number
		}
		before, exists := current[unit]
		if !exists && slices.ContainsFunc(former[unit], v.isSameMachine) {
			report("unit_number", "this vehicle is retired; reactivate it first, or take it out of the file")
		}
		if len(problems) > known {
			continue
		}

		if len(v.Warnings()) > 0 {
			plan.result.Warnings = append(plan.result.Warnings, RowIssue{r.number, "vin", "the VIN does not match its check digit, so it may have a typing mistake"})
		}
		v.ID, v.Condition = before.ID, before.Condition
		switch {
		case !exists:
			plan.created = append(plan.created, v)
		case v == before:
			plan.result.Unchanged++
		default:
			plan.updated = append(plan.updated, struct{ before, after Vehicle }{before, v})
		}
	}
	if len(problems) > 0 {
		return importPlan{}, problems
	}
	plan.result.Created, plan.result.Updated = len(plan.created), len(plan.updated)
	return plan, nil
}

// isSameMachine reports whether two records share a VIN or serial number.
func (v Vehicle) isSameMachine(other Vehicle) bool {
	return v.VIN != "" && v.VIN == other.VIN || v.SerialNumber != "" && v.SerialNumber == other.SerialNumber
}

// key is the form in which names and unit numbers are compared.
func key(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// row is one row of a file. Its cells are in the map by column.
type row struct {
	number int
	cells  map[string]string
}

// readRows splits a file into rows. It checks its layout but not its values.
func readRows(file io.Reader) ([]row, error) {
	content, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	content = bytes.TrimPrefix(content, []byte(byteOrderMark))
	if !utf8.Valid(content) {
		return nil, RowErrors{{invalidLine(content), "", "the text is not UTF-8; save the file as \"CSV UTF-8\""}}
	}
	r := csv.NewReader(bytes.NewReader(content))
	r.FieldsPerRecord = -1 // checked below, to name the row and column

	headers, err := r.Read()
	if errors.Is(err, io.EOF) {
		return nil, RowErrors{{1, "", "the file is empty"}}
	} else if err != nil {
		return nil, malformed(err)
	}
	var problems RowErrors
	headerRow, _ := r.FieldPos(0)
	for i, header := range headers {
		headers[i] = key(header)
		if !slices.Contains(columns, headers[i]) {
			problems = append(problems, RowIssue{headerRow, header, fmt.Sprintf("%q is not a column of this format", header)})
		} else if slices.Contains(headers[:i], headers[i]) {
			problems = append(problems, RowIssue{headerRow, header, "this column is there twice"})
		}
	}
	for _, column := range columns {
		if !slices.Contains(headers, column) {
			problems = append(problems, RowIssue{headerRow, column, "this column is missing"})
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}

	var rows []row
	for {
		cells, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, append(problems, malformed(err)...)
		}
		if strings.TrimSpace(strings.Join(cells, "")) == "" {
			continue // spreadsheets can leave empty rows at the end
		}
		number, _ := r.FieldPos(0)
		if len(cells) < len(headers) {
			problems = append(problems, RowIssue{number, headers[len(cells)], "the row ends before this column"})
			continue
		} else if len(cells) > len(headers) {
			problems = append(problems, RowIssue{number, "", "the row has more cells than there are headers"})
			continue
		}
		parsed := row{number, map[string]string{}}
		for i, header := range headers {
			parsed.cells[header] = restore(strings.TrimSpace(cells[i]))
		}
		rows = append(rows, parsed)
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return rows, nil
}

// malformed describes a mistake in the CSV syntax. Only quotation marks can cause one.
func malformed(err error) RowErrors {
	line := 1
	if e, ok := errors.AsType[*csv.ParseError](err); ok {
		line = e.StartLine
	}
	return RowErrors{{line, "", "a quotation mark is out of place"}}
}

// invalidLine returns the first line that is not UTF-8.
func invalidLine(content []byte) int {
	for i, line := range bytes.Split(content, []byte("\n")) {
		if !utf8.Valid(line) {
			return i + 1
		}
	}
	return 1
}

// neutralize puts an apostrophe before a cell that a spreadsheet would run as a formula.
// It does the same to a cell that starts with an apostrophe, so that restore always gives
// back the original.
func neutralize(cell string) string {
	if startsLikeFormula(cell) || strings.HasPrefix(cell, "'") {
		return "'" + cell
	}
	return cell
}

// restore undoes neutralize. It leaves alone an apostrophe that neutralize would not add.
func restore(cell string) string {
	if rest, ok := strings.CutPrefix(cell, "'"); ok && neutralize(rest) != rest {
		return rest
	}
	return cell
}

// startsLikeFormula also covers the wide forms, which some spreadsheets treat the same. Tabs
// and line breaks are refused in every value, so they cannot come first.
func startsLikeFormula(cell string) bool {
	first, _ := utf8.DecodeRuneInString(cell)
	return strings.ContainsRune("=+-@＝＋－＠", first)
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package fleet

import (
	"reflect"
	"strings"
	"testing"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/spreadsheet"
)

func TestFormulasAreNeutralized(t *testing.T) {
	for cell, want := range map[string]string{
		"=1+1":      "'=1+1",
		"+1":        "'+1",
		"-12":       "'-12",
		"@SUM(A1)":  "'@SUM(A1)",
		"＝1+1":      "'＝1+1",
		"'=1+1":     "''=1+1",
		"'quoted'":  "''quoted'",
		"T-104":     "T-104",
		"a=b":       "a=b",
		"":          "",
		"Dana's 12": "Dana's 12",
	} {
		if got := spreadsheet.Neutralize(cell); got != want {
			t.Errorf("Neutralize(%q) = %q, want %q", cell, got, want)
		}
		if got := restore(want); got != cell {
			t.Errorf("restore(%q) = %q, want %q", want, got, cell)
		}
	}
	// Someone typed this one; no export makes it.
	if got := restore("'quoted'"); got != "'quoted'" {
		t.Errorf("restore changed a typed apostrophe: %q", got)
	}
}

func TestFileLayout(t *testing.T) {
	const headers = "unit_number,type,site,vin,serial_number,plate,meter_unit\n"
	tests := []struct {
		name, file string
		want       RowErrors
	}{
		{"empty", "", RowErrors{{1, "", "the file is empty"}}},
		{"columns", "Unit_Number,type,site,vin,plate,plate,colour\n", RowErrors{
			{1, "plate", "this column is there twice"},
			{1, "colour", `"colour" is not a column of this format`},
			{1, "serial_number", "this column is missing"},
			{1, "meter_unit", "this column is missing"},
		}},
		{"row lengths", headers + "\nA,Bus,North,,1,,mi\nB,Bus,North\n,,,,,,\nC,Bus,North,,1,,mi,extra\n", RowErrors{
			{4, "vin", "the row ends before this column"},
			{6, "", "the row has more cells than there are headers"},
		}},
		{"quotation mark", headers + "A,Bus,North,,1,,mi\nB,Bus \"big\",North,,1,,mi\n", RowErrors{
			{3, "", "a quotation mark is out of place"},
		}},
		{"encoding", headers + "A,Bus,Pe\xf1a,,1,,mi\n", RowErrors{
			{2, "", `the text is not UTF-8; save the file as "CSV UTF-8"`},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := readRows(strings.NewReader(tt.file)); !reflect.DeepEqual(err, error(tt.want)) {
				t.Errorf("error = %v\nwant %v", err, tt.want)
			}
		})
	}

	rows, err := readRows(strings.NewReader(spreadsheet.ByteOrderMark + "site, TYPE ,unit_number,vin,serial_number,plate,meter_unit\r\nNorth, Bus ,'-1,,\"5, 6\",,mi\r\n,,,,,,\r\n"))
	want := []row{{2, map[string]string{
		"unit_number": "-1", "type": "Bus", "site": "North", "vin": "", "serial_number": "5, 6", "plate": "", "meter_unit": "mi",
	}}}
	if err != nil || !reflect.DeepEqual(rows, want) {
		t.Errorf("rows = %v, %v, want %v", rows, err, want)
	}
}

func TestTimeZones(t *testing.T) {
	for name, want := range map[string]bool{
		"America/Chicago": true, "America/Argentina/Ushuaia": true, "Etc/GMT+5": true, "UTC": true,
		"": false, "Local": false, "localtime": false, "America/Gotham": false, "posix/America/Chicago": false,
		"../etc/passwd": false, "/etc/localtime": false, "CST": false,
	} {
		if got := validTimeZone(name); got != want {
			t.Errorf("validTimeZone(%q) = %v, want %v", name, got, want)
		}
	}
}

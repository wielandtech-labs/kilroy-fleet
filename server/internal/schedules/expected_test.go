// SPDX-License-Identifier: AGPL-3.0-or-later

package schedules

import (
	"testing"
	"time"
)

func TestLocalTime(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, zone, day, clock, want string }{
		{"winter", "America/Chicago", "2027-01-04", "08:00", "2027-01-04T14:00:00Z"},
		{"summer", "America/Chicago", "2027-07-05", "08:00", "2027-07-05T13:00:00Z"},
		{"before the clocks go forward", "America/Chicago", "2027-03-14", "01:59", "2027-03-14T07:59:00Z"},
		{"skipped", "America/Chicago", "2027-03-14", "02:30", "2027-03-14T08:30:00Z"},
		{"after the clocks go forward", "America/Chicago", "2027-03-14", "03:00", "2027-03-14T08:00:00Z"},
		{"before the clocks go back", "America/Chicago", "2027-11-07", "00:59", "2027-11-07T05:59:00Z"},
		{"shown twice", "America/Chicago", "2027-11-07", "01:30", "2027-11-07T07:30:00Z"},
		{"after the clocks go back", "America/Chicago", "2027-11-07", "02:00", "2027-11-07T08:00:00Z"},
		{"skipped in Berlin", "Europe/Berlin", "2027-03-28", "02:30", "2027-03-28T01:30:00Z"},
		{"shown twice in Berlin", "Europe/Berlin", "2027-10-31", "02:30", "2027-10-31T01:30:00Z"},
		{"ends at midnight in Santiago", "America/Santiago", "2027-09-05", "00:00", "2027-09-05T04:00:00Z"},
		{"far ahead of UTC", "Pacific/Kiritimati", "2027-01-04", "00:00", "2027-01-03T10:00:00Z"},
		{"far behind UTC", "Pacific/Pago_Pago", "2027-01-04", "23:59", "2027-01-05T10:59:00Z"},
		{"UTC", "UTC", "2027-01-04", "23:59", "2027-01-04T23:59:00Z"},
	} {
		zone, err := time.LoadLocation(tt.zone)
		if err != nil {
			t.Fatal(err)
		}
		day, err := time.Parse(time.DateOnly, tt.day)
		if err != nil {
			t.Fatal(err)
		}
		got, err := localTime(day, tt.clock, zone)
		if err != nil || got.UTC().Format(time.RFC3339) != tt.want {
			t.Errorf("%s: %s %s in %s = %s, %v; want %s", tt.name, tt.day, tt.clock, tt.zone, got.UTC().Format(time.RFC3339), err, tt.want)
		}
	}
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package schedules

import (
	"testing"
	"time"
)

func TestStatusAt(t *testing.T) {
	t.Parallel()
	deadline := time.Date(2026, 12, 28, 14, 0, 0, 0, time.UTC)
	graceEnds := deadline.Add(time.Hour)
	for _, tt := range []struct {
		name      string
		completed *time.Time
		now       time.Time
		want      string
	}{
		{"before the deadline", nil, deadline.Add(-time.Hour), "due"},
		{"in the grace period", nil, graceEnds.Add(-time.Microsecond), "due"},
		{"when the grace period ends", nil, graceEnds, "missed"},
		{"completed at the deadline", new(deadline), graceEnds.Add(24 * time.Hour), "done"},
		{"completed just after the deadline", new(deadline.Add(time.Microsecond)), graceEnds, "late"},
		{"completed after the grace period", new(graceEnds.Add(time.Hour)), graceEnds.Add(2 * time.Hour), "late"},
	} {
		if got := statusAt(deadline, graceEnds, tt.completed, tt.now); got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
	}
}

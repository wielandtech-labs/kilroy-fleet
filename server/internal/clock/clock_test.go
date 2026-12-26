// SPDX-License-Identifier: AGPL-3.0-or-later

package clock_test

import (
	"testing"
	"time"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
)

func TestSystemIsUTC(t *testing.T) {
	if got := (clock.System{}).Now().Location(); got != time.UTC {
		t.Errorf("location = %v, want UTC", got)
	}
}

func TestFake(t *testing.T) {
	start := time.Date(2026, 12, 26, 8, 0, 0, 0, time.FixedZone("", -5*60*60))
	c := clock.NewFake(start)
	if got := c.Now(); !got.Equal(start) || got.Location() != time.UTC {
		t.Errorf("Now() = %v, want %v in UTC", got, start)
	}
	c.Advance(time.Hour)
	if got, want := c.Now(), start.Add(time.Hour); !got.Equal(want) {
		t.Errorf("after Advance, Now() = %v, want %v", got, want)
	}
}

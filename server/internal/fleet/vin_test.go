// SPDX-License-Identifier: AGPL-3.0-or-later

package fleet

import "testing"

func TestVIN(t *testing.T) {
	tests := []struct {
		vin                 string
		valid, checkMatches bool
	}{
		{"1M8GDM9AXKP042788", true, true}, // the example that explains check digit X
		{"11111111111111111", true, true},
		{"1M8GDM9A1KP042788", true, false},
		{"1M8GDM9AXKP042789", true, false},
		{"1M8GDM9AXKP04278", false, false},
		{"1M8GDM9AXKP0427888", false, false},
		{"1M8GDM9AXKPO42788", false, false}, // the letter O
		{"1M8GDM9AXKP-42788", false, false},
		{"1M8GDM9AXKPÉ2788", false, false}, // 17 bytes, but 16 characters
	}
	for _, tt := range tests {
		if got := validVIN(tt.vin); got != tt.valid {
			t.Errorf("validVIN(%q) = %v", tt.vin, got)
		} else if got && checkDigitMatches(tt.vin) != tt.checkMatches {
			t.Errorf("checkDigitMatches(%q) = %v", tt.vin, !tt.checkMatches)
		}
	}
}

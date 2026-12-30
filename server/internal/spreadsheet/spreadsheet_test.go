// SPDX-License-Identifier: AGPL-3.0-or-later

package spreadsheet

import "testing"

func TestNeutralize(t *testing.T) {
	for _, dangerous := range []string{
		"=1+1", "+1", "-1", "@SUM(A1)", "＝1", "＋1", "－1", "＠A", " =1", "\u00a0=1", "\t=1", "\tx", "\rx", "\nx", "'x", "'=1", "=HYPERLINK(\"https://example.com\")",
	} {
		if got := Neutralize(dangerous); got != "'"+dangerous {
			t.Errorf("Neutralize(%q) = %q", dangerous, got)
		}
	}
	for _, safe := range []string{"", " ", "T-104", "1+1", "a=b", "José", " x", "\ufffd"} {
		if got := Neutralize(safe); got != safe {
			t.Errorf("Neutralize(%q) = %q", safe, got)
		}
	}
}

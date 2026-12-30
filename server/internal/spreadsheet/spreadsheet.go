// SPDX-License-Identifier: AGPL-3.0-or-later

// Package spreadsheet makes CSV files safe to open in a spreadsheet.
package spreadsheet

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// ByteOrderMark tells Excel that a file is UTF-8.
const ByteOrderMark = "\ufeff"

// Neutralize puts an apostrophe before a cell that a spreadsheet would run as a formula. It does
// the same to a cell that starts with an apostrophe, so that it is always clear which one was
// added.
func Neutralize(cell string) string {
	if startsLikeFormula(cell) || strings.HasPrefix(cell, "'") {
		return "'" + cell
	}
	return cell
}

// startsLikeFormula also covers the wide forms, which some spreadsheets treat the same, and white
// space at the start, which some take off.
func startsLikeFormula(cell string) bool {
	if strings.HasPrefix(cell, "\t") || strings.HasPrefix(cell, "\r") || strings.HasPrefix(cell, "\n") {
		return true
	}
	first, _ := utf8.DecodeRuneInString(strings.TrimLeftFunc(cell, unicode.IsSpace))
	return strings.ContainsRune("=+-@＝＋－＠", first)
}

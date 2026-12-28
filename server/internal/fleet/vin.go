// SPDX-License-Identifier: AGPL-3.0-or-later

package fleet

import "strings"

const (
	// vinCharacters holds every character a VIN can have. I, O and Q look like digits.
	vinCharacters = "0123456789ABCDEFGHJKLMNPRSTUVWXYZ"
	// vinValues holds the value of each of those characters in the check digit's sum.
	vinValues = "012345678912345678123457923456789"
)

// vinWeights holds the weight of each position. The check digit itself has none.
var vinWeights = [17]int{8, 7, 6, 5, 4, 3, 2, 10, 0, 9, 8, 7, 6, 5, 4, 3, 2}

// validVIN checks the length and characters of an upper-case VIN.
func validVIN(vin string) bool {
	return len(vin) == len(vinWeights) && strings.Trim(vin, vinCharacters) == ""
}

// checkDigitMatches applies the rule in 49 CFR 565.15(c) to a valid VIN. Vehicles made for
// markets outside North America can fail it.
func checkDigitMatches(vin string) bool {
	sum := 0
	for i, weight := range vinWeights {
		sum += weight * int(vinValues[strings.IndexByte(vinCharacters, vin[i])]-'0')
	}
	return vin[8] == "0123456789X"[sum%11]
}

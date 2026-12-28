// SPDX-License-Identifier: AGPL-3.0-or-later

// Package records hashes what people sign.
package records

import (
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
)

// Hash returns the SHA-256 of a record in the form of RFC 8785. Hashes are stored for good, so
// a record must always give the same one: a field added to a signed type has to be left out of
// the JSON when it is not set.
func Hash(record any) ([sha256.Size]byte, error) {
	encoded, err := json.Marshal(record)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	canonical := jsontext.Value(encoded)
	if err := canonical.Canonicalize(); err != nil {
		return [sha256.Size]byte{}, err
	}
	return sha256.Sum256(canonical), nil
}

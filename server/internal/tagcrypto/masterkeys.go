// SPDX-License-Identifier: AGPL-3.0-or-later

package tagcrypto

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// MasterKeys holds the master keys that tag keys are derived from, by version. It
// does not show their values when printed or logged.
type MasterKeys struct {
	keys map[uint8]secret[[32]byte]
}

// ParseMasterKeys reads one or more keys, separated by commas or white space. Each is
// written as its version, a colon and 64 hex characters, such as 1:8f3a... Versions go
// from 1 to 255.
//
// Its errors never repeat any of the text, because a misplaced key could be anywhere
// in it.
func ParseMasterKeys(text string) (MasterKeys, error) {
	entries := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(", \t\r\n", r) })
	if len(entries) == 0 {
		return MasterKeys{}, errors.New("there is no key")
	}
	keys := make(map[uint8]secret[[32]byte], len(entries))
	for i, entry := range entries {
		fail := func(problem string) (MasterKeys, error) {
			return MasterKeys{}, fmt.Errorf("key %d in the list %s", i+1, problem)
		}
		versionText, keyText, _ := strings.Cut(entry, ":")
		version, err := strconv.ParseUint(versionText, 10, 8)
		if err != nil || version == 0 {
			return fail("does not start with a version from 1 to 255 and a colon")
		}
		decoded, err := hex.DecodeString(keyText)
		if err != nil || len(decoded) != 32 {
			return fail("is not 64 hex characters after the colon")
		}
		key := [32]byte(decoded)
		if key == [32]byte{} {
			return fail("is all zeros")
		}
		if keys[uint8(version)] != nil {
			return fail("has the same version as an earlier one")
		}
		keys[uint8(version)] = hide(key)
	}
	return MasterKeys{keys}, nil
}

// Has reports whether there is a key with this version.
func (m MasterKeys) Has(version uint8) bool { return m.keys[version] != nil }

// Reveal returns the keys in the form that ParseMasterKeys reads, one on each line. It is only for
// a backup whose owner asked for them.
func (m MasterKeys) Reveal() string {
	var text strings.Builder
	for _, version := range slices.Sorted(maps.Keys(m.keys)) {
		key := m.keys[version]()
		fmt.Fprintf(&text, "%d:%x\n", version, key[:])
	}
	return text.String()
}

// Format keeps the keys out of all formatted output.
func (MasterKeys) Format(s fmt.State, _ rune) { _, _ = io.WriteString(s, redacted) }

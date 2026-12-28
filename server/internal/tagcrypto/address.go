// SPDX-License-Identifier: AGPL-3.0-or-later

package tagcrypto

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net/url"
	"path"
	"strings"
)

var (
	// ErrNotTagAddress means that the text holds no public ID of a tag.
	ErrNotTagAddress = errors.New("not a tag address")
	// ErrBadTapValues means that the address names a tag, but that its UID, counter
	// and code are incomplete, repeated or malformed.
	ErrBadTapValues = errors.New("tag address has invalid tap values")
)

var publicIDEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// NewPublicID returns a random ID for a new tag.
func NewPublicID() string {
	var id [16]byte
	_, _ = rand.Read(id[:]) // never fails; it ends the process instead
	return publicIDEncoding.EncodeToString(id[:])
}

// QRAddress returns the text of a tag's QR code. The public URL has no slash at the end.
func QRAddress(publicURL, publicID string) string { return publicURL + "/t/" + publicID }

// Address is the content of a tag address.
type Address struct {
	PublicID string
	Tap      *Tap // nil if the address has no tap values, as in a QR code
}

// ParseAddress reads the raw text of a tag or QR code. It ignores the host, and any
// query values it does not know. With ErrBadTapValues, the returned address still has
// its public ID. Errors never repeat the text.
func ParseAddress(raw string) (Address, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return Address{}, ErrNotTagAddress
	}
	prefix, id := path.Split(u.Path)
	if !strings.HasSuffix(prefix, "/t/") || !validPublicID(id) {
		return Address{}, ErrNotTagAddress
	}
	address := Address{PublicID: id}

	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return address, ErrBadTapValues
	}
	if !query.Has("u") && !query.Has("n") && !query.Has("c") {
		return address, nil
	}
	var tap Tap
	var counter [3]byte
	if !decodeHex(tap.UID[:], query["u"]) || !decodeHex(counter[:], query["n"]) || !decodeHex(tap.Code[:], query["c"]) {
		return address, ErrBadTapValues
	}
	tap.Counter = uint32(counter[0])<<16 | uint32(counter[1])<<8 | uint32(counter[2])
	address.Tap = &tap
	return address, nil
}

// validPublicID also refuses a second spelling of the same 128 bits, which the unused
// bits of the last character would allow.
func validPublicID(id string) bool {
	decoded, err := publicIDEncoding.DecodeString(id)
	return err == nil && len(decoded) == 16 && publicIDEncoding.EncodeToString(decoded) == id
}

// decodeHex fills dst from the only value, which must have exactly the right length.
func decodeHex(dst []byte, values []string) bool {
	if len(values) != 1 || len(values[0]) != hex.EncodedLen(len(dst)) {
		return false
	}
	_, err := hex.Decode(dst, []byte(values[0]))
	return err == nil
}

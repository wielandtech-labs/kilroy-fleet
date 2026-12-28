// SPDX-License-Identifier: AGPL-3.0-or-later

// Package tagcrypto tells a genuine tap on a secure tag (NTAG 424 DNA) from an
// invented one. It follows "Secure tag verification" in docs/CONTRACTS.md, and has
// no side effects.
package tagcrypto

import (
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/google/uuid"
)

// maxCounter is the highest value of a tag's 3-byte read counter.
const maxCounter = 1<<24 - 1

const redacted = "[redacted key]"

// ErrNoMasterKey means that the server does not have the master key that a tag was written with.
var ErrNoMasterKey = errors.New("no tag master key has version")

// UID is the serial number of an NFC chip.
type UID [7]byte

// Code is the code a tag signs each read with (SDMMAC).
type Code [8]byte

// Tap holds what a secure tag adds to its address on each read.
type Tap struct {
	UID     UID
	Counter uint32
	Code    Code
}

// TagKey is one of the keys stored on one tag. It does not show its value when
// printed or logged.
type TagKey struct {
	uid UID
	key secret[[16]byte]
}

// secret hides a key in a function. The Format methods below do not protect a key
// that is in an unexported field of another type, because fmt cannot call them there,
// and prints the content of the field instead, even through a pointer. It never prints
// what a function holds.
type secret[T any] func() T

func hide[T any](key T) secret[T] { return func() T { return key } }

// DeriveTagKey derives the key that the tag with this UID holds under keyNumber.
// The version selects the master key.
//
// To check a tap, pass the UID recorded for the tag when it was registered, not the
// one in the tap. The code does not cover the tag's public ID, so otherwise the code
// of one genuine tag would pass under the public ID of another.
func (m MasterKeys) DeriveTagKey(version uint8, orgID uuid.UUID, uid UID, keyNumber uint8) (TagKey, error) {
	master, ok := m.keys[version]
	if !ok {
		return TagKey{}, fmt.Errorf("%w %d", ErrNoMasterKey, version)
	}
	masterKey := master()
	info := append([]byte("kilroy/tag/v1"), uid[:]...)
	info = append(info, keyNumber)
	derived, err := hkdf.Key(sha256.New, masterKey[:], orgID[:], string(info), 16)
	if err != nil {
		return TagKey{}, errors.New("derive tag key")
	}
	return TagKey{uid: uid, key: hide([16]byte(derived))}, nil
}

// Verify reports whether this key's tag signed the tap. The key must be the tag's
// file-read key.
func (k TagKey) Verify(tap Tap) bool {
	if k.key == nil || tap.UID != k.uid || tap.Counter > maxCounter {
		return false
	}
	want := sign(k.key(), k.uid, tap.Counter)
	return subtle.ConstantTimeCompare(want[:], tap.Code[:]) == 1
}

// Tap returns what this key's tag sends when its counter has this value. Only simulated tags
// need it.
func (k TagKey) Tap(counter uint32) Tap {
	return Tap{UID: k.uid, Counter: counter, Code: sign(k.key(), k.uid, counter)}
}

// Bytes returns a copy of the key itself, for writing to the tag. Never log it.
func (k TagKey) Bytes() []byte {
	if k.key == nil {
		return nil
	}
	key := k.key()
	return key[:]
}

// Format keeps the key out of all formatted output.
func (TagKey) Format(s fmt.State, _ rune) { _, _ = io.WriteString(s, redacted) }

// sign returns the code that a tag with this file-read key sends.
func sign(fileReadKey [16]byte, uid UID, counter uint32) Code {
	sv2 := append([]byte{0x3C, 0xC3, 0x00, 0x01, 0x00, 0x80}, uid[:]...)
	sv2 = binary.LittleEndian.AppendUint32(sv2, counter)
	sessionKey := cmac(fileReadKey, sv2[:16]) // the counter has only 3 bytes
	full := cmac(sessionKey, nil)
	var code Code
	for i := range code {
		code[i] = full[2*i+1]
	}
	return code
}

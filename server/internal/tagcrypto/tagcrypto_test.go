// SPDX-License-Identifier: AGPL-3.0-or-later

package tagcrypto

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"
)

const (
	masterHex = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	otherHex  = "f00102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
)

var (
	testOrg = uuid.MustParse("01234567-89ab-7def-8123-456789abcdef")
	testUID = UID{0x04, 0xDE, 0x5F, 0x1E, 0xAC, 0xC0, 0x40}
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func masterKeys(t *testing.T, text string) MasterKeys {
	t.Helper()
	keys, err := ParseMasterKeys(text)
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func tagKey(t *testing.T, keys MasterKeys, version uint8, org uuid.UUID, uid UID, number uint8) TagKey {
	t.Helper()
	key, err := keys.DeriveTagKey(version, org, uid, number)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// The examples in section 4 of RFC 4493.
func TestCMAC(t *testing.T) {
	key := [16]byte(unhex(t, "2b7e151628aed2a6abf7158809cf4f3c"))
	msg := unhex(t, "6bc1bee22e409f96e93d7e117393172aae2d8a571e03ac9c9eb76fac45af8e51"+
		"30c81c46a35ce411e5fbc1191a0a52eff69f2445df4f9b17ad2b417be66c3710")
	for length, want := range map[int]string{
		0:  "bb1d6929e95937287fa37d129b756746",
		16: "070a16b46b4d4144f79bdd9dd04a287c",
		40: "dfa66747de9ae63030ca32611497c827",
		64: "51f0bebf7e3b9d92fc49741779363cfe",
	} {
		if got := cmac(key, msg[:length]); hex.EncodeToString(got[:]) != want {
			t.Errorf("CMAC of %d bytes = %x, want %s", length, got, want)
		}
	}
}

// The first known answer in docs/CONTRACTS.md.
func TestKnownAnswer(t *testing.T) {
	address, err := ParseAddress(testAddress("?u=04DE5F1EACC040&n=00003D&c=94EED9EE65337086"))
	if err != nil {
		t.Fatal(err)
	}
	if got := sign([16]byte{}, testUID, 0x3D); got != address.Tap.Code {
		t.Errorf("code = %X, want %X", got, address.Tap.Code)
	}
	if key := (TagKey{uid: testUID, key: hide([16]byte{})}); !key.Verify(*address.Tap) {
		t.Error("the known answer does not pass")
	}
}

// The second known answer in docs/CONTRACTS.md. It was calculated with the Python
// package cryptography, not with this code.
func TestKnownAnswerWithDerivation(t *testing.T) {
	keys := masterKeys(t, "1:"+masterHex)
	for number, want := range map[uint8]struct{ key, code string }{
		0: {"66D95DCEA1E90738D97A6E286D974346", "00D6AFE05745980A"},
		2: {"6F69685BE0D994EC1E5E4ECE01A42498", "1F9A08844854AD62"},
	} {
		key := tagKey(t, keys, 1, testOrg, testUID, number)
		if got := fmt.Sprintf("%X", key.Bytes()); got != want.key {
			t.Errorf("key %d = %s, want %s", number, got, want.key)
		}
		if !key.Verify(Tap{UID: testUID, Counter: 0x3D, Code: Code(unhex(t, want.code))}) {
			t.Errorf("the code for key %d does not pass", number)
		}
	}
}

func TestDerivedKeyDependsOnEveryInput(t *testing.T) {
	keys := masterKeys(t, "1:"+masterHex+",2:"+otherHex+",3:"+masterHex)
	otherUID := testUID
	otherUID[6]++
	base := tagKey(t, keys, 1, testOrg, testUID, 0).Bytes()
	for name, key := range map[string]TagKey{
		"master key": tagKey(t, keys, 2, testOrg, testUID, 0),
		"org":        tagKey(t, keys, 1, uuid.Max, testUID, 0),
		"UID":        tagKey(t, keys, 1, testOrg, otherUID, 0),
		"key number": tagKey(t, keys, 1, testOrg, testUID, 1),
	} {
		if bytes.Equal(key.Bytes(), base) {
			t.Errorf("another %s gives the same key", name)
		}
	}
	// The version only selects the master key.
	if !bytes.Equal(tagKey(t, keys, 3, testOrg, testUID, 0).Bytes(), base) {
		t.Error("the version number changes the derived key")
	}
	if _, err := keys.DeriveTagKey(4, testOrg, testUID, 0); err == nil {
		t.Error("an unknown version gives no error")
	}
}

func TestVerifyFailsWhenAnyBitChanges(t *testing.T) {
	keys := masterKeys(t, "1:"+masterHex)
	key := tagKey(t, keys, 1, testOrg, testUID, 0)
	good := Tap{UID: testUID, Counter: 0x3D, Code: sign(key.key(), testUID, 0x3D)}
	if !key.Verify(good) {
		t.Fatal("the genuine tap does not pass")
	}
	for bit := range 8 * len(good.UID) {
		tap := good
		tap.UID[bit/8] ^= 1 << (bit % 8)
		if key.Verify(tap) {
			t.Errorf("passes with UID bit %d changed", bit)
		}
		// The code itself must also cover the UID.
		if tagKey(t, keys, 1, testOrg, tap.UID, 0).Verify(tap) {
			t.Errorf("passes with UID bit %d changed and a key derived from it", bit)
		}
		if (TagKey{uid: tap.UID, key: key.key}).Verify(tap) {
			t.Errorf("passes with UID bit %d changed under the same key", bit)
		}
	}
	for bit := range 32 { // the top 8 do not exist on a tag, but must not be ignored
		tap := good
		tap.Counter ^= 1 << bit
		if key.Verify(tap) {
			t.Errorf("passes with counter bit %d changed", bit)
		}
	}
	for bit := range 8 * len(good.Code) {
		tap := good
		tap.Code[bit/8] ^= 1 << (bit % 8)
		if key.Verify(tap) {
			t.Errorf("passes with code bit %d changed", bit)
		}
	}
	if (TagKey{}).Verify(good) {
		t.Error("passes without a key")
	}
}

func TestParseMasterKeys(t *testing.T) {
	keys := masterKeys(t, "\n1:"+masterHex+"\r\n255:"+strings.ToUpper(otherHex)+"\n")
	for _, version := range []uint8{1, 255} {
		tagKey(t, keys, version, testOrg, testUID, 0)
		if !keys.Has(version) || keys.Has(version-1) {
			t.Errorf("Has() is wrong around version %d", version)
		}
	}
	if got, want := keys.Reveal(), "1:"+masterHex+"\n255:"+otherHex+"\n"; !strings.EqualFold(got, want) {
		t.Error("Reveal() does not give back the keys")
	}
	if _, err := ParseMasterKeys(keys.Reveal()); err != nil {
		t.Errorf("the revealed keys cannot be read: %v", err)
	}

	for name, text := range map[string]string{
		"empty":             " \n",
		"no version":        masterHex,
		"version 0":         "0:" + masterHex,
		"version too high":  "256:" + masterHex,
		"version is a key":  masterHex + ":1",
		"short":             "1:" + masterHex[2:],
		"long":              "1:" + masterHex + "00",
		"not hex":           "1:" + masterHex[:63] + "~",
		"all zeros":         "1:" + strings.Repeat("0", 64),
		"later all zeros":   "1:" + masterHex + ",2:" + strings.Repeat("0", 64),
		"repeated version":  "1:" + masterHex + ",1:" + otherHex,
		"space after colon": "1: " + masterHex,
	} {
		_, err := ParseMasterKeys(text)
		if err == nil {
			t.Errorf("%s: no error", name)
		} else if strings.Contains(err.Error(), "~") || strings.Contains(err.Error(), masterHex[:8]) {
			t.Errorf("%s: the error shows part of the key: %v", name, err)
		}
	}
}

func TestKeysAreNeverShown(t *testing.T) {
	keys := masterKeys(t, "1:"+masterHex)
	key := tagKey(t, keys, 1, testOrg, testUID, 0)
	_, unknownVersion := keys.DeriveTagKey(9, testOrg, testUID, 0)

	// Unexported fields are the hard case: fmt cannot call their Format method.
	type holder struct {
		Keys  MasterKeys
		Key   TagKey
		keys  MasterKeys
		key   TagKey
		ptr   *TagKey
		slice []TagKey
	}
	held := holder{keys, key, keys, key, &key, []TagKey{key}}

	var out strings.Builder
	for _, value := range []any{keys, &keys, key, &key, held, &held, []any{keys, key}, unknownVersion} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d"} {
			fmt.Fprintf(&out, verb+"\n", value)
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		out.Write(encoded)
		slog.New(slog.NewJSONHandler(&out, nil)).Info("test", "value", value)
		slog.New(slog.NewTextHandler(&out, nil)).Info("test", "value", value)
	}

	masterKey, derivedKey := keys.keys[1](), key.key()
	shown := strings.ToLower(out.String())
	for name, secret := range map[string][]byte{"master key": masterKey[:], "tag key": derivedKey[:]} {
		part := secret[4:8] // enough to find the key, however it is cut up
		for _, format := range []string{"%x", "% x", "%d", "%#v", "%q", "%s"} {
			if text := strings.Trim(fmt.Sprintf(format, part), "[]"); strings.Contains(shown, strings.ToLower(text)) {
				t.Errorf("the output shows the %s as %s", name, format)
			}
		}
		// %#v writes a byte array as a list of hex numbers.
		if text := fmt.Sprintf("%#x, %#x, %#x", part[0], part[1], part[2]); strings.Contains(shown, text) {
			t.Errorf("the output shows the %s as a Go value", name)
		}
	}
}

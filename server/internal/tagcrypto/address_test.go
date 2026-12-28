// SPDX-License-Identifier: AGPL-3.0-or-later

package tagcrypto

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

const testPublicID = "abcdefghijklmnopqrstuvwxya"

func testAddress(query string) string { return "https://fleet.example/t/" + testPublicID + query }

func TestParseAddress(t *testing.T) {
	want := Tap{UID: testUID, Counter: 0x01023D, Code: Code{0x94, 0xEE, 0xD9, 0xEE, 0x65, 0x33, 0x70, 0x86}}
	for _, raw := range []string{
		testAddress("?u=04DE5F1EACC040&n=01023D&c=94EED9EE65337086"),
		testAddress("?c=94eed9ee65337086&other=1&n=01023d&u=04de5f1eacc040#x"),
		"http://10.0.0.5:8080/kilroy/t/" + testPublicID + "?u=04DE5F1EACC040&n=01023D&c=94EED9EE65337086",
	} {
		got, err := ParseAddress(raw)
		if err != nil || got.PublicID != testPublicID || got.Tap == nil || *got.Tap != want {
			t.Errorf("ParseAddress(%q) = %+v, %v", raw, got, err)
		}
	}

	for _, query := range []string{"", "?", "?other=1"} {
		got, err := ParseAddress(testAddress(query))
		if err != nil || got != (Address{PublicID: testPublicID}) {
			t.Errorf("with query %q: %+v, %v", query, got, err)
		}
	}
}

func TestParseAddressKeepsPublicIDWithBadTapValues(t *testing.T) {
	for _, query := range []string{
		"?u=04DE5F1EACC040&n=00003D", // no code
		"?u=&n=&c=",                  // empty
		"?u=04DE5F1EACC0&n=00003D&c=94EED9EE65337086",                    // short UID
		"?u=04DE5F1EACC040&n=0000003D&c=94EED9EE65337086",                // long counter
		"?u=04DE5F1EACC040&n=00003D&c=94EED9EE6533708G",                  // not hex
		"?u=04DE5F1EACC040&n=00003D&n=00003E&c=94EED9EE65337086",         // repeated
		"?u=04DE5F1EACC040&n=00003D&c=94EED9EE65337086&x=%zz",            // bad escape
		"?u=00000000000000&n=000000&c=0000000000000000;u=00000000000000", // bad separator
	} {
		got, err := ParseAddress(testAddress(query))
		if !errors.Is(err, ErrBadTapValues) || got != (Address{PublicID: testPublicID}) {
			t.Errorf("with query %q: %+v, %v", query, got, err)
		}
	}
}

func TestParseAddressRefusesOtherText(t *testing.T) {
	for _, raw := range []string{
		"",
		"hello",
		testPublicID,
		"/t/" + testPublicID,
		"ftp://fleet.example/t/" + testPublicID,
		"https://fleet.example/" + testPublicID,
		"https://fleet.example/tt/" + testPublicID,
		"https://fleet.example/xt/" + testPublicID,
		"https://fleet.example/t/",
		testAddress("/"),
		testAddress("a"),
		"https://fleet.example/t/" + testPublicID[:25],
		"https://fleet.example/t/" + strings.ToUpper(testPublicID),
		"https://fleet.example/t/" + testPublicID[:25] + "b", // sets an unused bit
		"https://fleet.example/t/" + testPublicID[:25] + "1", // not in the alphabet
		"https://fleet.example/%zz/t/" + testPublicID,
	} {
		if got, err := ParseAddress(raw); !errors.Is(err, ErrNotTagAddress) || got != (Address{}) {
			t.Errorf("ParseAddress(%q) = %+v, %v", raw, got, err)
		}
	}
}

func FuzzParseAddress(f *testing.F) {
	f.Add(testAddress(""))
	f.Add(testAddress("?u=04DE5F1EACC040&n=00003D&c=94EED9EE65337086"))
	f.Add(testAddress("?u=04DE5F1EACC040&n=00003D&n=00003E&c="))
	f.Add("https://[::1]:80/a/t/%61?;")
	f.Fuzz(func(t *testing.T, raw string) {
		address, err := ParseAddress(raw)
		if errors.Is(err, ErrNotTagAddress) {
			if address != (Address{}) {
				t.Fatalf("an address with an error: %+v", address)
			}
			return
		}
		if len(address.PublicID) != 26 {
			t.Fatalf("public ID %q", address.PublicID)
		}
		if err != nil || address.Tap == nil {
			return
		}
		// Whatever is accepted must survive being written out again.
		tap := *address.Tap
		again, err := ParseAddress(fmt.Sprintf("https://fleet.example/t/%s?u=%X&n=%06X&c=%X", address.PublicID, tap.UID, tap.Counter, tap.Code))
		if err != nil || again.PublicID != address.PublicID || *again.Tap != tap {
			t.Fatalf("%+v became %+v, %v", address, again, err)
		}
	})
}

func TestNewPublicID(t *testing.T) {
	first, second := NewPublicID(), NewPublicID()
	if first == second {
		t.Errorf("two tags got the ID %s", first)
	}
	got, err := ParseAddress(QRAddress("https://kilroy.example.com", first))
	if err != nil || got != (Address{PublicID: first}) {
		t.Errorf("ParseAddress = %+v, %v, want %s", got, err, first)
	}
}

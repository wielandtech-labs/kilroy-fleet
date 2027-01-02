// SPDX-License-Identifier: AGPL-3.0-or-later

package devices

import (
	"strings"
	"testing"
)

// An error can quote what someone typed, scanned or got from the server.
func TestCrashReportsHoldNoSecrets(t *testing.T) {
	t.Parallel()
	// Made up, and in two parts so that the search for secrets in this repository does not find it.
	const token = "KZ7Q2XW4T6P3N" + "5M2R7V4B6C2DA"
	for text, secret := range map[string]string{
		`The password "correct horse battery" is wrong: {"password":"correct horse battery"}`: `"password":"correct`,
		`{"access_token":"` + token + `"}`:                                                   "KZ7Q2XW4",
		"header " + token + "." + token:                                                      "2XW4T6P3",
		`Authorization: Bearer abc.def-ghi`:                                                  "abc.def",
		`fetch failed with bearer abcdef`:                                                    "abcdef",
		`Cannot parse https://kilroy.example.com/t/abcdefghijklmnopqrstuvwxyz`:               "abcdefghij",
		`https://kilroy.example.com/x?u=04DE5F1EACC040&n=00003D&c=94EED9EE65337086 failed`:   "94EED9EE",
		`https://kilroy.example.com/reset-password#token=SECRET`:                             "SECRET",
		`kilroy-fleet://work-account?code=SHORT`:                                             "SHORT",
		`No user dana.reyes+1@example.com`:                                                   "dana",
		`pin: 493817`:                                                                        "493817",
		`PIN:493817`:                                                                         "493817",
		`"493817" is not a valid value`:                                                      "493817",
		`key 000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f`:               "0a0b0c",
		`data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk`: "iVBORw0K",
	} {
		if got := clean(text, maxMessage); strings.Contains(got, secret) || !strings.Contains(got, removed) {
			t.Errorf("clean(%q) = %q, which has %q", text, got, secret)
		}
	}
}

func TestCrashReportsKeepWhatHelps(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"TypeError: Cannot read property 'zones' of undefined",
		"    at commitPassiveUnmountEffectsInsideOfDeletedTree (address at index.android.bundle:1:2345678)",
		"    at Zone (https://kilroy.example.com/assets/index-BxK3d9f2.js:12:34567)",
		"    at /data/app/~~x==/com.wielandtech.kilroy/base.apk/assets/index.android.bundle:1:100200",
		"at node_modules/react-native/Libraries/Renderer/implementations/ReactFabric-prod.js:10:5",
		"/inspections/01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3",
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36",
	} {
		if got := clean(text, maxStack); got != strings.TrimSpace(text) {
			t.Errorf("clean(%q) = %q", text, got)
		}
	}
	if got := clean("a\x00b\x1b\nc"+strings.Repeat("é", 20), 6); got != "ab\ncéé" {
		t.Errorf("clean = %q", got)
	}
}

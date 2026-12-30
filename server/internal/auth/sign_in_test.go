// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import "testing"

func TestCheckNewPIN(t *testing.T) {
	for pin, ok := range map[string]bool{
		"493817": true, "1234567809": true, "112233": true, "890123": true,
		"": false, "49381": false, "49381749381": false, "49381a": false, "４９３８１７": false,
		"111111": false, "123456": false, "654321": false, "0123456789": false,
	} {
		if err := checkNewPIN(pin); (err == nil) != ok {
			t.Errorf("PIN %q: got %v", pin, err)
		}
	}
}

func TestTemporaryPINIsAllowed(t *testing.T) {
	for range 1000 {
		pin, err := newTemporaryPIN()
		if err != nil || len(pin) != minPIN || checkNewPIN(pin) != nil {
			t.Fatalf("got a PIN of %d digits and %v", len(pin), err)
		}
	}
}

func TestSafeReturn(t *testing.T) {
	for page, want := range map[string]string{
		"/defects/1?status=open#top": "/defects/1?status=open#top",
		"":                           "/",
		"defects":                    "/",
		"//evil.example.com":         "/",
		`/\evil.example.com`:         "/",
		"/\t/evil.example.com":       "/",
		"https://evil.example.com":   "/",
		"javascript:alert(1)":        "/",
		"/api/v1/oidc/start":         "/",
	} {
		if got := safeReturn(page); got != want {
			t.Errorf("safeReturn(%q) = %q, want %q", page, got, want)
		}
	}
}

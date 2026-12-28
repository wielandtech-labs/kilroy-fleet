// SPDX-License-Identifier: AGPL-3.0-or-later

package webhooks

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

func TestPublicAddresses(t *testing.T) {
	allowed := Network{Allowed: prefixes("10.1.0.0/16", "fd12::/32")}
	for ip, want := range map[string]struct{ public, encrypted, plain bool }{
		"8.8.8.8":                {true, true, false},
		"2606:4700:4700::1111":   {true, true, false},
		"10.1.2.3":               {false, true, true},
		"::ffff:10.1.2.3":        {false, true, true},
		"fd12::1":                {false, true, true},
		"10.2.0.1":               {},
		"127.0.0.1":              {},
		"127.8.8.8":              {},
		"0.0.0.0":                {},
		"100.64.0.1":             {},
		"169.254.169.254":        {}, // where clouds hand out keys
		"172.31.255.255":         {},
		"192.168.1.1":            {},
		"198.18.0.1":             {},
		"224.0.0.1":              {},
		"255.255.255.255":        {},
		"::":                     {},
		"::1":                    {},
		"::ffff:127.0.0.1":       {},
		"::ffff:169.254.169.254": {},
		"::7f00:1":               {}, // 127.0.0.1 in an outdated form
		"64:ff9b::7f00:1":        {}, // 127.0.0.1 behind a translator
		"2002:7f00:1::":          {}, // 127.0.0.1 in a tunnel
		"2001::1":                {},
		"fc00::1":                {},
		"fe80::1%eth0":           {},
		"fec0::1":                {},
		"ff02::1":                {},
	} {
		addr := netip.MustParseAddr(ip)
		if got := (Network{}).may(addr, true); got != want.public {
			t.Errorf("%s without settings: %t, want %t", ip, got, want.public)
		}
		if got := allowed.may(addr, true); got != want.encrypted {
			t.Errorf("%s over https: %t, want %t", ip, got, want.encrypted)
		}
		if got := allowed.may(addr, false); got != want.plain {
			t.Errorf("%s over http: %t, want %t", ip, got, want.plain)
		}
	}
}

func TestCheckAddress(t *testing.T) {
	local := Network{Allowed: prefixes("127.0.0.0/8", "::1/128")}
	for _, tt := range []struct {
		network Network
		address string
		want    error // or nil if it is fine
	}{
		{Network{}, "https://8.8.8.8/hook?token=x", nil},
		{local, "http://localhost:8080", nil},
		{local, "https://127.0.0.1/", nil},
		{Network{}, "https://localhost/", ErrAddressNotAllowed},
		{Network{}, "http://localhost/", ErrAddressNotAllowed},
		{Network{}, "https://[::1]/", ErrAddressNotAllowed},
		{Network{}, "https://169.254.169.254/latest", ErrAddressNotAllowed},
		{Network{}, "https://kilroy.invalid/", ErrAddressNotFound},
		{Network{}, "http://8.8.8.8/", users.InvalidError("")},
		{Network{}, "ftp://8.8.8.8/", users.InvalidError("")},
		{Network{}, "https://user:pass@8.8.8.8/", users.InvalidError("")},
		{Network{}, "https://8.8.8.8/#x", users.InvalidError("")},
		{Network{}, "https:///x", users.InvalidError("")},
		{Network{}, "8.8.8.8", users.InvalidError("")},
		{Network{}, "", users.InvalidError("")},
		{Network{}, "https://8.8.8.8/" + strings.Repeat("x", 2000), users.InvalidError("")},
	} {
		err := tt.network.check(t.Context(), tt.address)
		_, isInvalid := errors.AsType[users.InvalidError](err)
		_, wantInvalid := tt.want.(users.InvalidError) //nolint:errorlint // it is not wrapped
		if isInvalid != wantInvalid || !wantInvalid && !errors.Is(err, tt.want) {
			t.Errorf("%.60s: %v, want %T %v", tt.address, err, tt.want, tt.want)
		}
	}
}

// The name could lead to a public address when the webhook is saved, and to a private one later.
func TestClientChecksWhereItConnects(t *testing.T) {
	calls := 0
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer receiver.Close()
	get := func(n Network, encrypted bool) (int, error) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, receiver.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := n.client(encrypted).Do(req)
		if err != nil {
			return 0, err
		}
		return res.StatusCode, res.Body.Close()
	}
	if transport, ok := (Network{}).client(true).Transport.(*http.Transport); !ok || transport.Proxy != nil {
		t.Error("the client can use a proxy, which would hide the address")
	}
	for _, encrypted := range []bool{true, false} {
		if _, err := get(Network{}, encrypted); !errors.Is(err, ErrAddressNotAllowed) || explain(err) != api.WebhookErrorAddressNotAllowed {
			t.Errorf("connecting to a private address gives %v", err)
		}
	}
	if calls != 0 {
		t.Errorf("the private address got %d requests", calls)
	}
	status, err := get(Network{Allowed: prefixes("127.0.0.0/8")}, false)
	if err != nil || status != http.StatusTemporaryRedirect || calls != 1 {
		t.Errorf("an allowed address gives %d, %v after %d requests; want one, without following it", status, err, calls)
	}
}

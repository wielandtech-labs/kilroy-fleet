// SPDX-License-Identifier: AGPL-3.0-or-later

package webhooks

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"syscall"
	"time"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

const (
	lookupTimeout = 5 * time.Second
	sendTimeout   = 15 * time.Second
)

// special are the networks that are not part of the public internet, or that lead to an IPv4
// address inside an IPv6 one, which could be private. IANA keeps the lists of special-purpose
// addresses.
var special = prefixes(
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24",
	"192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24",
	"224.0.0.0/4", "240.0.0.0/4",
	"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
)

// publicIPv6 is the only part of IPv6 that is given out for the internet.
var publicIPv6 = netip.MustParsePrefix("2000::/3")

func prefixes(texts ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(texts))
	for i, text := range texts {
		out[i] = netip.MustParsePrefix(text)
	}
	return out
}

func isPublic(ip netip.Addr) bool {
	return !contains(special, ip) && (ip.Is4() || publicIPv6.Contains(ip))
}

func contains(networks []netip.Prefix, ip netip.Addr) bool {
	return slices.ContainsFunc(networks, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// Network decides which addresses that an admin typed the server may connect to: those on the
// public internet, and those in the networks that the operator allows. This keeps an admin of an org from reaching other
// programs near the server.
type Network struct {
	Allowed []netip.Prefix
}

// may reports whether a webhook can lead to ip. Without encryption it can only lead to an
// allowed network.
func (n Network) may(ip netip.Addr, encrypted bool) bool {
	ip = ip.Unmap().WithZone("")
	return contains(n.Allowed, ip) || encrypted && isPublic(ip)
}

// check returns why a webhook cannot have an address, if so. The name can lead somewhere else
// later, so Client checks again each time.
func (n Network) check(ctx context.Context, address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || len(address) > maxURL {
		return users.InvalidError("the address must start with https://, without a user name, password or #, and have up to 2000 characters")
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil || len(ips) == 0 {
		return ErrAddressNotFound
	}
	for _, ip := range ips {
		if n.may(ip, u.Scheme == "https") {
			continue
		}
		if n.may(ip, true) {
			return users.InvalidError("the address must start with https://, because it is not in a network that the server's settings allow")
		}
		return ErrAddressNotAllowed
	}
	return nil
}

// Client returns an HTTP client that checks each address just before it connects, after the
// name was looked up. It uses no proxy, which would connect without this check, and follows no
// redirects.
func (n Network) Client(encrypted bool) *http.Client {
	dialer := &net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
		to, err := netip.ParseAddrPort(address)
		if err != nil || !n.may(to.Addr(), encrypted) {
			return ErrAddressNotAllowed
		}
		return nil
	}}
	return &http.Client{
		Timeout:       sendTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DialContext: dialer.DialContext, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10,
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
	}
}

// explain sorts an error of the client into the ones that the delivery log shows. The error
// itself is not kept, because it can hold the address, which can hold a secret.
func explain(err error) api.WebhookError {
	var (
		dns         *net.DNSError
		timeout     net.Error
		certificate *tls.CertificateVerificationError
		header      tls.RecordHeaderError
		alert       tls.AlertError
	)
	switch {
	case errors.Is(err, ErrAddressNotAllowed):
		return api.WebhookErrorAddressNotAllowed
	case errors.As(err, &dns):
		return api.WebhookErrorDnsFailed
	case errors.As(err, &timeout) && timeout.Timeout():
		return api.WebhookErrorTimeout
	case errors.As(err, &certificate), errors.As(err, &header), errors.As(err, &alert):
		return api.WebhookErrorTlsFailed
	}
	return api.WebhookErrorConnectionFailed
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestPasswordHashes(t *testing.T) {
	const password = "correct horse battery"
	first, err := hashPassword(t.Context(), password)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := hashPassword(t.Context(), password)
	if first == second || !strings.HasPrefix(first, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("hashes %q and %q, want two different Argon2id hashes", first, second)
	}
	for attempt, want := range map[string]bool{password: true, "Correct horse battery": false, "": false} {
		if got, err := verifyPassword(t.Context(), attempt, first); err != nil || got != want {
			t.Errorf("%q matches = %v (%v), want %v", attempt, got, err, want)
		}
	}
	for _, bad := range []string{"", "plain", strings.Replace(first, "argon2id", "argon2i", 1), first[:len(first)-5]} {
		if ok, err := verifyPassword(t.Context(), password, bad); ok || err == nil {
			t.Errorf("stored value %q: matches = %v, error = %v; want an error", bad, ok, err)
		}
	}
}

func TestLimits(t *testing.T) {
	var l Limits
	now := time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)
	for range 3 {
		if err := l.take("a", 3, now); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(5*time.Minute + time.Second)
	tooMany, ok := errors.AsType[TooManyError](l.take("a", 3, now))
	if !ok || tooMany.Wait != 10*time.Minute-time.Second {
		t.Errorf("fourth attempt: %+v, want a wait until the window ends", tooMany)
	}
	if got := tooMany.Error(); !strings.HasSuffix(got, "in 10 minutes") {
		t.Errorf("message = %q", got)
	}
	if err := l.take("b", 3, now); err != nil {
		t.Errorf("another key: %v", err)
	}
	l.refund("a")
	if l.take("a", 3, now) != nil || l.take("a", 3, now) == nil {
		t.Error("a refund should allow exactly one more attempt")
	}
	l.forget("a")
	if err := l.take("a", 3, now); err != nil {
		t.Errorf("after forgetting: %v", err)
	}
	if err := l.take("c", 3, now.Add(time.Hour)); err != nil || len(l.counts) != 1 {
		t.Errorf("an hour later %d keys remain (%v), want only the new one", len(l.counts), err)
	}
}

func TestAddressKey(t *testing.T) {
	key := func(s string) string { return addressKey(netip.MustParseAddr(s)) }
	if key("2001:db8::1") != key("2001:db8::ffff:2") || key("2001:db8::1") == key("2001:db8:0:1::1") {
		t.Error("an IPv6 /64 should share one key")
	}
	if key("192.0.2.1") == key("192.0.2.2") {
		t.Error("IPv4 addresses should not share a key")
	}
}

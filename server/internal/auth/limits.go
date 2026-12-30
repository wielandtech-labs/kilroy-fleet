// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"fmt"
	"net/netip"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	limitWindow = 15 * time.Minute
	// Failed attempts allowed in one window. Everyone in a yard can share one address,
	// so it gets more.
	accountLimit = 10
	addressLimit = 50
	// A PIN is short, so each code gets fewer attempts. Several drivers share a phone.
	pinLimit   = 5
	phoneLimit = 15
	// Every start of a sign-in with a work account counts, because each is kept for a while.
	startLimit = 200
)

// TooManyError refuses an attempt because too many others failed.
type TooManyError struct{ Wait time.Duration }

func (e TooManyError) Error() string {
	return fmt.Sprintf("too many failed attempts; try again in %d minutes", int((e.Wait+time.Minute-1)/time.Minute))
}

// Limits counts failed sign-in attempts. It keeps them in memory, so restarting the
// server clears them. The zero value is ready to use.
type Limits struct {
	mu        sync.Mutex
	counts    map[string]*count
	nextSweep time.Time
}

type count struct {
	n   int
	end time.Time
}

// take counts an attempt before its outcome is known, so that many at the same moment
// cannot all pass. Call forget or refund if it succeeds.
func (l *Limits) take(key string, limit int, now time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !now.Before(l.nextSweep) {
		for k, c := range l.counts {
			if !now.Before(c.end) {
				delete(l.counts, k)
			}
		}
		l.nextSweep = now.Add(limitWindow)
	}
	c := l.counts[key]
	if c == nil || !now.Before(c.end) {
		c = &count{end: now.Add(limitWindow)}
		if l.counts == nil {
			l.counts = map[string]*count{}
		}
		l.counts[key] = c
	}
	if c.n >= limit {
		return TooManyError{Wait: c.end.Sub(now)}
	}
	c.n++
	return nil
}

// forget clears a key's failures.
func (l *Limits) forget(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.counts, key)
}

// refund takes back one attempt, and keeps the key's earlier failures.
func (l *Limits) refund(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if c := l.counts[key]; c != nil && c.n > 0 {
		c.n--
	}
}

func accountKey(email string) string { return "account " + email }

func pinKey(orgID uuid.UUID, code string) string { return "pin " + orgID.String() + " " + code }

func phoneKey(id uuid.UUID) string { return "phone " + id.String() }

// addressKey treats an IPv6 /64 as one address, because one customer usually gets at
// least that many.
func addressKey(addr netip.Addr) string {
	if addr.Is6() {
		if prefix, err := addr.Prefix(64); err == nil {
			return "address " + prefix.String()
		}
	}
	return "address " + addr.String()
}

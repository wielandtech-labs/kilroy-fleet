// SPDX-License-Identifier: AGPL-3.0-or-later

package devices

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

const (
	// maxCrashes is how many reports the server takes from one user within crashWindow.
	maxCrashes  = 50
	crashWindow = 24 * time.Hour

	maxMessage = 1000
	maxStack   = 20_000
	maxShort   = 300 // browsers describe themselves at length
)

// SaveCrash stores a report without what looks like a secret. The same report again adds nothing.
func (s Store) SaveCrash(ctx context.Context, actor access.Actor, id uuid.UUID, r api.NewCrashReport) error {
	if !r.Source.Valid() {
		return users.InvalidError("there is no source of crash reports with this name")
	}
	now := s.Clock.Now()
	q := db.New(s.Pool)
	sent, err := q.CountCrashReportsOf(ctx, db.CountCrashReportsOfParams{OrgID: actor.OrgID, UserID: actor.UserID, After: now.Add(-crashWindow), ExceptID: id})
	if err != nil {
		return err
	}
	if sent >= maxCrashes {
		return ErrTooManyCrashes
	}
	row := db.InsertCrashReportParams{
		ID: id, OrgID: actor.OrgID, Source: string(r.Source), Version: clean(r.Version, maxShort), Platform: clean(r.Platform, maxShort),
		Message: clean(r.Message, maxMessage), Stack: clean(r.Stack, maxStack),
		HappenedAt: corrected(r.HappenedAt, r.PhoneTimeAtSync, now), ReceivedAt: now, UserID: actor.UserID, PhoneID: r.PhoneId,
	}
	if r.Screen != nil {
		row.Screen = new(clean(*r.Screen, maxShort))
	}
	return q.InsertCrashReport(ctx, row)
}

// Crashes returns up to limit reports of an org that arrived before the given one, or the latest.
func (s Store) Crashes(ctx context.Context, orgID, after uuid.UUID, limit int32) ([]db.ListCrashReportsRow, error) {
	q := db.New(s.Pool)
	params := db.ListCrashReportsParams{OrgID: orgID, MaxRows: limit}
	if after != uuid.Nil {
		at, err := q.GetCrashReportTime(ctx, db.GetCrashReportTimeParams{OrgID: orgID, ID: after})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUnknownCursor
		} else if err != nil {
			return nil, err
		}
		params.BeforeTime, params.BeforeID = &at, &after
	}
	return q.ListCrashReports(ctx, params)
}

const removed = "[removed]"

var (
	emailAddress = regexp.MustCompile(`[\p{L}\p{N}._%+\-]+@[\p{L}\p{N}\-]+(\.[\p{L}\p{N}\-]+)+`)
	tagAddress   = regexp.MustCompile(`/t/[A-Za-z2-7]{10,}`)
	// What follows the question mark or hash of an address, such as the code of a tag or a reset link.
	addressEnd = regexp.MustCompile(`((?:https?|kilroy-fleet)://[^\s?#"'<>()]*)[?#][^\s"'<>():]*`)
	// A name that says what follows, as in `"password":"..."` or `token=...`.
	namedSecret = regexp.MustCompile(`(?i)\b(\w*(?:password|passcode|secret|token|pin|authorization|cookie|bearer|signature)["']?\s*[:=]\s*(?:Bearer\s+)?)("[^"]*"|'[^']*'|[^\s,;&})]+)`)
	bearer      = regexp.MustCompile(`(?i)\b(bearer\s+)[\w.~+/\-]+=*`)
	// Tokens are 26 characters of base32, and hashes and keys 32 or more of hex. Names in code can be as
	// long, but they have small letters or no digits.
	longCode    = regexp.MustCompile(`[A-Z2-7]{20,}|[0-9a-fA-F]{28,}|[A-Za-z0-9+_\-]{40,}`)
	dataAddress = regexp.MustCompile(`;base64,[A-Za-z0-9+/=]+`) // such as a picture of a signature
	digits      = regexp.MustCompile(`(:\d+)?:\d+|\d{6,}`)
	position    = regexp.MustCompile(`^:\d+:\d+$`)
)

// clean removes what could be a secret or name a person, because an error can quote what someone
// typed or scanned. It also cuts the text, and removes characters that no one can see.
func clean(text string, limit int) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, text)
	text = addressEnd.ReplaceAllString(text, "$1?"+removed)
	text = dataAddress.ReplaceAllString(text, ";base64,"+removed)
	text = tagAddress.ReplaceAllString(text, "/t/"+removed)
	text = emailAddress.ReplaceAllString(text, removed)
	text = namedSecret.ReplaceAllString(text, "${1}"+removed)
	text = bearer.ReplaceAllString(text, "${1}"+removed)
	text = longCode.ReplaceAllStringFunc(text, func(found string) string {
		if !strings.ContainsAny(found, "0123456789") && strings.ToUpper(found) != found {
			return found // a name in the code
		}
		return removed
	})
	// PINs have 6 to 10 digits. A line and column in the code can have as many.
	text = digits.ReplaceAllStringFunc(text, func(found string) string {
		if position.MatchString(found) || len(strings.TrimLeft(found, ":")) < 6 {
			return found
		}
		return removed
	})
	if runes := []rune(text); len(runes) > limit {
		text = string(runes[:limit])
	}
	return strings.TrimSpace(text)
}

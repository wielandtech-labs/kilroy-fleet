// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

const (
	minPIN = 6
	maxPIN = 10
	// temporaryPINAge lets an admin prepare the PIN of someone who starts next week.
	temporaryPINAge = 7 * 24 * time.Hour
)

var driverCode = regexp.MustCompile(`^[A-Z0-9-]{1,20}$`)

func cleanCode(code string) string { return strings.ToUpper(strings.TrimSpace(code)) }

// checkNewPIN refuses the PINs that people try first.
func checkNewPIN(pin string) error {
	if len(pin) < minPIN || len(pin) > maxPIN || strings.ContainsFunc(pin, func(r rune) bool { return r < '0' || r > '9' }) {
		return users.InvalidError(fmt.Sprintf("the PIN must have %d to %d digits", minPIN, maxPIN))
	}
	for step := -1; step <= 1; step++ {
		simple := true
		for i := 1; i < len(pin); i++ {
			simple = simple && int(pin[i])-int(pin[i-1]) == step
		}
		if simple {
			return users.InvalidError("the PIN must not be one digit repeated, or digits in a row such as 123456")
		}
	}
	return nil
}

func newTemporaryPIN() (string, error) {
	for {
		n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
		if err != nil {
			return "", err
		}
		if pin := fmt.Sprintf("%06d", n); checkNewPIN(pin) == nil {
			return pin, nil
		}
	}
}

// UserSignIn holds the ways to sign in that a user has, apart from a password.
type UserSignIn struct {
	DriverCode   *string // nil without a PIN
	TemporaryPIN bool
	WorkAccount  bool
}

// UserSignIn returns the ways to sign in of a user in the actor's org.
func (s Store) UserSignIn(ctx context.Context, actor access.Actor, userID uuid.UUID) (UserSignIn, error) {
	row, err := db.New(s.Pool).GetUserSignIn(ctx, db.GetUserSignInParams{OrgID: actor.OrgID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return UserSignIn{}, users.ErrNotFound
	}
	return UserSignIn{DriverCode: row.Code, TemporaryPIN: row.TemporaryUntil != nil, WorkAccount: row.WorkAccount}, err
}

// TemporaryPIN is what an admin gives to a driver.
type TemporaryPIN struct {
	Code, PIN string
	ExpiresAt time.Time
}

// IssuePIN gives a driver in the actor's org a code and a temporary PIN. The earlier PIN stops
// working, because someone else may know it.
func (s Store) IssuePIN(ctx context.Context, actor access.Actor, userID uuid.UUID, code string) (TemporaryPIN, error) {
	code = cleanCode(code)
	if !driverCode.MatchString(code) {
		return TemporaryPIN{}, users.InvalidError("the code must have 1 to 20 letters, digits or hyphens")
	}
	pin, err := newTemporaryPIN()
	if err != nil {
		return TemporaryPIN{}, err
	}
	hash, err := hashPassword(ctx, pin)
	if err != nil {
		return TemporaryPIN{}, err
	}
	now := s.Clock.Now()
	issued := TemporaryPIN{Code: code, PIN: pin, ExpiresAt: now.Add(temporaryPINAge)}
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.LockOrg(ctx, actor.OrgID); err != nil { // so that the user stays as they are
			return err
		}
		user, err := s.users().Get(ctx, actor.OrgID, userID)
		if err != nil {
			return err
		}
		if !user.Active {
			return ErrUserInactive
		}
		if !slices.Contains(user.Roles, string(api.RoleDriver)) {
			return ErrNotDriver
		}
		err = q.SavePIN(ctx, db.SavePINParams{OrgID: actor.OrgID, UserID: userID, Code: code, PinHash: hash, TemporaryUntil: issued.ExpiresAt})
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.ConstraintName == "driver_pins_code_key" {
			return ErrCodeTaken
		}
		if err != nil {
			return err
		}
		err = q.DeleteSessionsByMethod(ctx, db.DeleteSessionsByMethodParams{OrgID: actor.OrgID, UserID: userID, Method: access.MethodPIN})
		if err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "user.pin_issued",
			Target: audit.Target{Kind: "user", ID: userID}, At: now,
			After: struct {
				Code string `json:"driver_code"`
			}{code},
		})
	})
	if err != nil {
		return TemporaryPIN{}, err
	}
	s.Limits.forget(pinKey(actor.OrgID, code))
	return issued, nil
}

// RemovePIN takes a user's PIN away.
func (s Store) RemovePIN(ctx context.Context, actor access.Actor, userID uuid.UUID) error {
	return s.removeMethod(ctx, actor, userID, access.MethodPIN, "user.pin_removed", func(q *db.Queries) (int64, error) {
		return q.DeletePIN(ctx, db.DeletePINParams{OrgID: actor.OrgID, UserID: userID})
	})
}

// Phone is one on which PINs work.
type Phone struct {
	ID         uuid.UUID
	Name       string
	EnrolledBy uuid.UUID
	EnrolledAt time.Time
}

// EnrollPhone lets drivers sign in with a PIN on a phone, which has to keep the secret.
func (s Store) EnrollPhone(ctx context.Context, actor access.Actor, name string) (Phone, string, error) {
	name, err := users.CleanName("device name", name)
	if err != nil {
		return Phone{}, "", err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Phone{}, "", err
	}
	secret := rand.Text()
	phone := Phone{ID: id, Name: name, EnrolledBy: actor.UserID, EnrolledAt: s.Clock.Now()}
	return phone, secret, pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		err := db.New(tx).InsertPhone(ctx, db.InsertPhoneParams{
			ID: id, OrgID: actor.OrgID, Name: name, SecretHash: digest(secret), EnrolledBy: actor.UserID, EnrolledAt: phone.EnrolledAt,
		})
		if err != nil {
			return err
		}
		return auditPhone(ctx, tx, actor, "phone.enrolled", id, nil, phoneName{name}, phone.EnrolledAt)
	})
}

// Phones returns up to limit enrolled phones of an org, whose ID comes after the given one.
func (s Store) Phones(ctx context.Context, actor access.Actor, after uuid.UUID, limit int32) ([]Phone, error) {
	rows, err := db.New(s.Pool).ListPhones(ctx, db.ListPhonesParams{OrgID: actor.OrgID, AfterID: after, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	found := make([]Phone, len(rows))
	for i, row := range rows {
		found[i] = Phone(row)
	}
	return found, nil
}

// RemovePhone stops PINs from working on a phone, and ends the sessions that began with one there.
func (s Store) RemovePhone(ctx context.Context, actor access.Actor, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		name, err := db.New(tx).DeletePhone(ctx, db.DeletePhoneParams{OrgID: actor.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPhoneNotFound
		}
		if err != nil {
			return err
		}
		return auditPhone(ctx, tx, actor, "phone.removed", id, phoneName{name}, nil, s.Clock.Now())
	})
}

type phoneName struct {
	Name string `json:"name"`
}

func auditPhone(ctx context.Context, tx pgx.Tx, actor access.Actor, action string, id uuid.UUID, before, after any, at time.Time) error {
	return audit.Write(ctx, tx, audit.Entry{
		OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: action,
		Target: audit.Target{Kind: "phone", ID: id}, At: at, Before: before, After: after,
	})
}

// PINAttempt is a driver trying to sign in on an enrolled phone.
type PINAttempt struct {
	PhoneSecret, Code, PIN string
	NewPIN                 string // replaces the PIN, unless it is empty
	Address                netip.Addr
}

// SignInPIN signs a driver in on an enrolled phone. Another driver's session there goes on, so
// that the phone can still send that driver's work.
func (s Store) SignInPIN(ctx context.Context, a PINAttempt) (AppTokens, users.User, error) {
	none := users.User{}
	now := s.Clock.Now()
	address := addressKey(a.Address)
	if err := s.Limits.take(address, addressLimit, now); err != nil {
		return AppTokens{}, none, err
	}
	q := db.New(s.Pool)
	phone, err := q.GetPhoneBySecret(ctx, digest(a.PhoneSecret))
	if errors.Is(err, pgx.ErrNoRows) {
		return AppTokens{}, none, ErrPhoneNotEnrolled
	}
	if err != nil {
		return AppTokens{}, none, err
	}
	code := cleanCode(a.Code)
	if !driverCode.MatchString(code) {
		return AppTokens{}, none, ErrCredentials
	}
	perPhone, perCode := phoneKey(phone.ID), pinKey(phone.OrgID, code)
	if err := s.Limits.take(perPhone, phoneLimit, now); err != nil {
		return AppTokens{}, none, err
	}
	if err := s.Limits.take(perCode, pinLimit, now); err != nil {
		return AppTokens{}, none, err
	}

	var hash *string
	found, err := q.GetPIN(ctx, db.GetPINParams{OrgID: phone.OrgID, Code: code})
	if err == nil {
		hash = &found.PinHash
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return AppTokens{}, none, err
	}
	if ok, err := checkPassword(ctx, a.PIN, hash); err != nil {
		return AppTokens{}, none, err
	} else if !ok {
		return AppTokens{}, none, ErrCredentials
	}
	s.Limits.forget(perCode)
	s.Limits.refund(perPhone)
	s.Limits.refund(address)

	allowed, err := q.SignInAllowed(ctx, db.SignInAllowedParams{OrgID: phone.OrgID, UserID: found.UserID, Method: access.MethodPIN})
	if err != nil {
		return AppTokens{}, none, err
	}
	switch {
	case !allowed:
		return AppTokens{}, none, s.whyNoPIN(ctx, phone.OrgID)
	case found.TemporaryUntil != nil && !now.Before(*found.TemporaryUntil):
		return AppTokens{}, none, ErrPINExpired
	case found.TemporaryUntil != nil && a.NewPIN == "":
		return AppTokens{}, none, ErrPINChangeNeeded
	}
	current := found.PinHash
	if a.NewPIN != "" {
		if err := checkNewPIN(a.NewPIN); err != nil {
			return AppTokens{}, none, err
		}
		if a.NewPIN == a.PIN {
			return AppTokens{}, none, users.InvalidError("the new PIN must differ from the current one")
		}
		if current, err = hashPassword(ctx, a.NewPIN); err != nil {
			return AppTokens{}, none, err
		}
	}

	tokens, session := newAppSession(phone.Name, now)
	session.Method, session.PhoneID, session.OrgID, session.UserID = access.MethodPIN, &phone.ID, phone.OrgID, found.UserID
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if locked, err := q.LockPhone(ctx, db.LockPhoneParams{OrgID: phone.OrgID, ID: phone.ID}); err != nil {
			return err
		} else if locked == 0 { // removed a moment ago
			return ErrPhoneNotEnrolled
		}
		if a.NewPIN != "" {
			changed, err := q.ChoosePIN(ctx, db.ChoosePINParams{OrgID: phone.OrgID, UserID: found.UserID, PinHash: current, OldHash: found.PinHash})
			if err != nil {
				return err
			}
			if changed == 0 {
				return ErrCredentials
			}
			if err := auditPassword(ctx, tx, audit.User(found.UserID), phone.OrgID, found.UserID, "user.pin_chosen", now); err != nil {
				return err
			}
		}
		latest, err := q.LockPIN(ctx, db.LockPINParams{OrgID: phone.OrgID, UserID: found.UserID})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && latest != current {
			return ErrCredentials
		}
		if err != nil {
			return err
		}
		err = q.DeletePhoneSessions(ctx, db.DeletePhoneSessionsParams{OrgID: phone.OrgID, UserID: found.UserID, PhoneID: phone.ID})
		if err != nil {
			return err
		}
		return addSession(ctx, q, session)
	})
	if err != nil {
		return AppTokens{}, none, err
	}
	if tokens.PINOfflineDays, err = s.pinOfflineDays(ctx, phone.OrgID); err != nil {
		return AppTokens{}, none, err
	}
	user, err := s.users().Get(ctx, phone.OrgID, found.UserID)
	return tokens, asDriver(user), err
}

// whyNoPIN tells a driver who needs a work account from someone who is no driver any more.
func (s Store) whyNoPIN(ctx context.Context, orgID uuid.UUID) error {
	found, err := s.settings(ctx, db.New(s.Pool), orgID)
	if err != nil {
		return err
	}
	if slices.Contains(found.WorkAccountRoles, string(api.RoleDriver)) {
		return ErrWorkAccountRequired
	}
	return ErrCredentials
}

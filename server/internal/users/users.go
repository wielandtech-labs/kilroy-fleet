// SPDX-License-Identifier: AGPL-3.0-or-later

// Package users manages the people in an organization.
package users

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
)

// These errors are the caller's doing. Every other error is a fault.
var (
	ErrNotFound   = errors.New("no such user in this organization")
	ErrEmailTaken = errors.New("another account uses this email address")
	ErrLastAdmin  = errors.New("the organization needs at least one active admin")
	ErrEmergency  = errors.New("this is the emergency admin, whose password works when the work accounts do not; choose another one in the sign-in settings first")
	ErrOrgExists  = errors.New("this server already has an organization")
)

// InvalidError says which value cannot be accepted, and why.
type InvalidError string

func (e InvalidError) Error() string { return string(e) }

const (
	maxName  = 200
	maxText  = 2000
	maxEmail = 254 // the longest address that mail servers accept
)

// User is a person who can hold several roles. Roles and permissions are sorted and
// have no repeats.
type User struct {
	ID          uuid.UUID
	Name, Email string
	Active      bool
	Roles       []string
	Permissions []string
}

// New holds the details of a user to add.
type New struct {
	Name, Email string
	Roles       []api.Role
	Permissions []api.Permission
}

// Changes holds the details to change. Nil means no change.
type Changes struct {
	Name, Email *string
	Active      *bool
	Roles       *[]api.Role
	Permissions *[]api.Permission
}

// Store reads and changes users.
type Store struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
}

// List returns up to limit users of an org whose ID comes after the given one.
func (s Store) List(ctx context.Context, orgID, after uuid.UUID, limit int32) ([]User, error) {
	rows, err := db.New(s.Pool).ListUsers(ctx, db.ListUsersParams{OrgID: orgID, AfterID: after, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	found := make([]User, len(rows))
	for i, row := range rows {
		found[i] = User(row)
	}
	return found, nil
}

// Get returns one user of an org.
func (s Store) Get(ctx context.Context, orgID, id uuid.UUID) (User, error) {
	return get(ctx, db.New(s.Pool), orgID, id)
}

func get(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (User, error) {
	row, err := q.GetUser(ctx, db.GetUserParams{OrgID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return User(row), err
}

// Create adds a user to the actor's org.
func (s Store) Create(ctx context.Context, actor access.Actor, n New) (User, error) {
	user, err := newUser(n)
	if err != nil {
		return User{}, err
	}
	return user, pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		return s.insert(ctx, tx, actor.OrgID, audit.User(actor.UserID), user)
	})
}

// CreateFirst adds the server's first org, with n as its admin. In the same transaction, it
// then calls setUp, which can be nil.
func (s Store) CreateFirst(ctx context.Context, orgName string, n New, setUp func(tx pgx.Tx, orgID uuid.UUID) error) (uuid.UUID, User, error) {
	orgName, err := CleanName("organization name", orgName)
	if err != nil {
		return uuid.Nil, User{}, err
	}
	n.Roles = []api.Role{api.RoleAdmin}
	user, err := newUser(n)
	if err != nil {
		return uuid.Nil, User{}, err
	}
	orgID, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, User{}, err
	}
	return orgID, user, pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.LockOrgs(ctx); err != nil {
			return err
		}
		if exists, err := q.OrgExists(ctx); err != nil {
			return err
		} else if exists {
			return ErrOrgExists
		}
		now := s.Clock.Now()
		if err := q.InsertOrg(ctx, db.InsertOrgParams{ID: orgID, Name: orgName, CreatedAt: now}); err != nil {
			return err
		}
		err := audit.Write(ctx, tx, audit.Entry{
			OrgID: orgID, Actor: audit.CommandLine, Action: "org.created",
			Target: audit.Target{Kind: "org", ID: orgID}, At: now,
			After: struct {
				Name string `json:"name"`
			}{orgName},
		})
		if err != nil {
			return err
		}
		if err := s.insert(ctx, tx, orgID, audit.CommandLine, user); err != nil || setUp == nil {
			return err
		}
		return setUp(tx, orgID)
	})
}

// Update changes a user in the actor's org and returns the result.
func (s Store) Update(ctx context.Context, actor access.Actor, id uuid.UUID, c Changes) (User, error) {
	var after User
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		// Two admins who remove each other at the same moment must not both succeed.
		if err := q.LockOrg(ctx, actor.OrgID); err != nil {
			return err
		}
		before, err := get(ctx, q, actor.OrgID, id)
		if err != nil {
			return err
		}
		if after, err = before.with(c); err != nil {
			return err
		}
		if reflect.DeepEqual(before, after) {
			return nil
		}
		if err := save(ctx, q, actor.OrgID, after); err != nil {
			return err
		}
		if ok, err := q.HasActiveAdmin(ctx, actor.OrgID); err != nil {
			return err
		} else if !ok {
			return ErrLastAdmin
		}
		if !after.Active || !slices.Contains(after.Roles, string(api.RoleAdmin)) {
			if needed, err := q.IsEmergencyAdmin(ctx, db.IsEmergencyAdminParams{OrgID: actor.OrgID, UserID: id}); err != nil {
				return err
			} else if needed {
				return ErrEmergency
			}
		}
		action := "user.updated"
		if before.Active && !after.Active {
			action = "user.deactivated"
			if err := endAccess(ctx, q, actor.OrgID, id); err != nil {
				return err
			}
		} else if !before.Active && after.Active {
			action = "user.reactivated"
		}
		return audit.Write(ctx, tx, audit.Entry{
			OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: action,
			Target: audit.Target{Kind: "user", ID: id}, At: s.Clock.Now(),
			Before: before.audited(), After: after.audited(),
		})
	})
	if err != nil {
		return User{}, err
	}
	return after, nil
}

func (s Store) insert(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, actor audit.Actor, u User) error {
	q, now := db.New(tx), s.Clock.Now()
	err := q.InsertUser(ctx, db.InsertUserParams{ID: u.ID, OrgID: orgID, Name: u.Name, Email: u.Email, CreatedAt: now})
	if err != nil {
		return emailTaken(err)
	}
	if err := saveAccess(ctx, q, orgID, u); err != nil {
		return err
	}
	return audit.Write(ctx, tx, audit.Entry{
		OrgID: orgID, Actor: actor, Action: "user.created",
		Target: audit.Target{Kind: "user", ID: u.ID}, At: now,
		After: u.audited(),
	})
}

// endAccess ends a user's sessions, reset link and temporary PIN, so that reactivating the user does not
// bring them back.
func endAccess(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) error {
	if err := q.DeleteSessions(ctx, db.DeleteSessionsParams{OrgID: orgID, UserID: id}); err != nil {
		return err
	}
	if err := q.DeleteTemporaryPIN(ctx, db.DeleteTemporaryPINParams{OrgID: orgID, UserID: id}); err != nil {
		return err
	}
	return q.DeletePasswordReset(ctx, db.DeletePasswordResetParams{OrgID: orgID, UserID: id})
}

func save(ctx context.Context, q *db.Queries, orgID uuid.UUID, u User) error {
	err := q.UpdateUser(ctx, db.UpdateUserParams{Name: u.Name, Email: u.Email, Active: u.Active, OrgID: orgID, ID: u.ID})
	if err != nil {
		return emailTaken(err)
	}
	if err := q.DeleteUserRoles(ctx, db.DeleteUserRolesParams{OrgID: orgID, UserID: u.ID}); err != nil {
		return err
	}
	if err := q.DeleteUserPermissions(ctx, db.DeleteUserPermissionsParams{OrgID: orgID, UserID: u.ID}); err != nil {
		return err
	}
	return saveAccess(ctx, q, orgID, u)
}

func saveAccess(ctx context.Context, q *db.Queries, orgID uuid.UUID, u User) error {
	if err := q.InsertUserRoles(ctx, db.InsertUserRolesParams{OrgID: orgID, UserID: u.ID, Roles: u.Roles}); err != nil {
		return err
	}
	return q.InsertUserPermissions(ctx, db.InsertUserPermissionsParams{OrgID: orgID, UserID: u.ID, Permissions: u.Permissions})
}

func emailTaken(err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.ConstraintName == "users_email_key" {
		return ErrEmailTaken
	}
	return err
}

// audited returns what the audit log keeps of a user.
func (u User) audited() any {
	return struct {
		Name        string   `json:"name"`
		Email       string   `json:"email"`
		Active      bool     `json:"active"`
		Roles       []string `json:"roles"`
		Permissions []string `json:"permissions"`
	}{u.Name, u.Email, u.Active, u.Roles, u.Permissions}
}

func newUser(n New) (User, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return User{}, err
	}
	return User{ID: id, Active: true}.with(Changes{
		Name: &n.Name, Email: &n.Email, Roles: &n.Roles, Permissions: &n.Permissions,
	})
}

// with returns the user after valid changes.
func (u User) with(c Changes) (User, error) {
	var err error
	if c.Name != nil {
		if u.Name, err = CleanName("name", *c.Name); err != nil {
			return User{}, err
		}
	}
	if c.Email != nil {
		if u.Email, err = cleanEmail(*c.Email); err != nil {
			return User{}, err
		}
	}
	if c.Active != nil {
		u.Active = *c.Active
	}
	if c.Roles != nil {
		if len(*c.Roles) == 0 {
			return User{}, InvalidError("a user needs at least one role")
		}
		if u.Roles, err = CleanSet("role", *c.Roles); err != nil {
			return User{}, err
		}
	}
	if c.Permissions != nil {
		if u.Permissions, err = CleanSet("permission", *c.Permissions); err != nil {
			return User{}, err
		}
	}
	return u, nil
}

// CleanName returns a valid name without the spaces around it. The field is for the error.
func CleanName(field, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxName || strings.ContainsFunc(name, unicode.IsControl) {
		return "", InvalidError(fmt.Sprintf("the %s must have 1 to %d characters on one line", field, maxName))
	}
	return name, nil
}

// CleanText returns a trimmed text that can have several lines. The field is for the error.
func CleanText(field, text string) (string, error) {
	text = strings.TrimSpace(text)
	unprintable := func(r rune) bool { return unicode.IsControl(r) && !strings.ContainsRune("\r\n\t", r) }
	if text == "" || utf8.RuneCountInString(text) > maxText || strings.ContainsFunc(text, unprintable) {
		return "", InvalidError(fmt.Sprintf("the %s must have 1 to %d printable characters", field, maxText))
	}
	return text, nil
}

func cleanEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	parsed, err := mail.ParseAddress(email)
	// ParseAddress also accepts forms such as `Dana <dana@example.com>`.
	if err != nil || parsed.Address != email || len(email) > maxEmail {
		return "", InvalidError("the email address is not valid")
	}
	return email, nil
}

// CleanSet returns valid values, sorted and without repeats. The kind is for the error.
func CleanSet[T interface {
	~string
	Valid() bool
}](kind string, values []T) ([]string, error) {
	set := make([]string, 0, len(values))
	for _, v := range values {
		if !v.Valid() {
			return nil, InvalidError(fmt.Sprintf("%q is not a %s", string(v), kind))
		}
		set = append(set, string(v))
	}
	slices.Sort(set)
	return slices.Compact(set), nil
}

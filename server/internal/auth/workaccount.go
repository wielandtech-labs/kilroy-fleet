// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

const (
	// WorkAccountSignInAge is how long someone has to sign in at the provider.
	WorkAccountSignInAge = 10 * time.Minute
	appCodeAge           = 2 * time.Minute

	// callbackPath is where the provider sends the browser. Admins copy it to the provider.
	callbackPath = "/api/v1/oidc/callback"
	// appAddress opens the driver app, whose scheme is in mobile/app.json.
	appAddress = "kilroy-fleet://work-account"
)

// What went wrong while signing in with a work account. The browser is on its way back then, so
// the dashboard and the app read it from their address.
const (
	problemOff          = "not_available"
	problemUnreachable  = "provider_unreachable"
	problemCancelled    = "cancelled"
	problemExpired      = "expired"
	problemFailed       = "failed"
	problemUnverified   = "email_not_verified"
	problemNoAccount    = "no_account"
	problemNotConfirmed = "not_confirmed"
	problemTooMany      = "too_many_attempts"
)

// WorkAccountStart is a browser that wants to sign in at the provider.
type WorkAccountStart struct {
	ReturnTo     string // the page of the dashboard to open afterwards
	Confirm      bool   // the person must prove again who they are
	AppChallenge string // the hash of the app's verifier, or empty for the dashboard
	Browser      string // the token that the browser already has, if any
	Address      netip.Addr
}

// WorkAccountAnswer is what the provider told the browser to send.
type WorkAccountAnswer struct {
	State, Code, Error, Issuer string
	Browser                    string // the token from the start
	Device                     string // what to call the browser
}

// RedirectURI is the address that the provider has to allow.
func (s Store) RedirectURI() string { return s.PublicURL + callbackPath }

// HasProvider reports whether people can sign in with a work account.
func (s Store) HasProvider(ctx context.Context) (bool, error) {
	_, err := db.New(s.Pool).FirstOrgProvider(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// StartWorkAccount returns where to send the browser, and the token that it has to keep.
func (s Store) StartWorkAccount(ctx context.Context, w WorkAccountStart) (location, browser string, err error) {
	browser = w.Browser
	if len(browser) != len(rand.Text()) { // two tabs can sign in at the same time
		browser = rand.Text()
	}
	back := returnAddress(w.AppChallenge != "", safeReturn(w.ReturnTo))
	now := s.Clock.Now()
	if s.Limits.take("start "+addressKey(w.Address), startLimit, now) != nil {
		return back("problem", problemTooMany), browser, nil
	}
	q := db.New(s.Pool)
	row, err := q.FirstOrgProvider(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return back("problem", problemOff), browser, nil
	}
	if err != nil {
		return "", "", err
	}
	account := provider{*row.Issuer, *row.ClientID, *row.ClientSecret}
	found, err := s.Providers.find(ctx, account.issuer, now)
	if err != nil {
		s.Logger.WarnContext(ctx, "the work account provider cannot be used", "org_id", row.OrgID, "error", err)
		return back("problem", problemUnreachable), browser, nil
	}

	if err := q.DeleteExpiredWorkAccountSignIns(ctx, now); err != nil {
		return "", "", err
	}
	state, nonce, verifier, returnTo := rand.Text(), rand.Text(), oauth2.GenerateVerifier(), safeReturn(w.ReturnTo)
	var challenge *string
	if w.AppChallenge != "" {
		challenge = &w.AppChallenge
	}
	err = q.InsertWorkAccountSignIn(ctx, db.InsertWorkAccountSignInParams{
		TokenHash: digest(state), OrgID: row.OrgID, ExpiresAt: now.Add(WorkAccountSignInAge), AppChallenge: challenge,
		BrowserHash: digest(browser), Issuer: &account.issuer, Nonce: &nonce, Verifier: &verifier, ReturnTo: &returnTo, Confirm: w.Confirm,
	})
	if err != nil {
		return "", "", err
	}
	options := []oauth2.AuthCodeOption{oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)}
	if w.Confirm {
		options = append(options, oauth2.SetAuthURLParam("prompt", "login"), oauth2.SetAuthURLParam("max_age", "0"))
	}
	return account.config(found, s.RedirectURI()).AuthCodeURL(state, options...), browser, nil
}

// FinishWorkAccount returns where to send the browser, and the token of its new session. The
// token is empty if nobody was signed in, or if the driver app gets the session.
func (s Store) FinishWorkAccount(ctx context.Context, a WorkAccountAnswer) (location, token string, err error) {
	q, now := db.New(s.Pool), s.Clock.Now()
	started, err := q.UseWorkAccountSignIn(ctx, digest(a.State))
	if errors.Is(err, pgx.ErrNoRows) {
		return returnAddress(false, "/")("problem", problemExpired), "", nil
	}
	if err != nil {
		return "", "", err
	}
	back := returnAddress(started.AppChallenge != nil, *started.ReturnTo)
	// Otherwise someone could sign another person in as themselves, with a link.
	if subtle.ConstantTimeCompare(started.BrowserHash, digest(a.Browser)) == 0 || !now.Before(started.ExpiresAt) {
		return back("problem", problemExpired), "", nil
	}
	if a.Error == "access_denied" {
		return back("problem", problemCancelled), "", nil
	}
	userID, confirmedAt, problem, err := s.checkWorkAccount(ctx, started, a)
	if err != nil {
		return "", "", err
	}
	if problem != "" {
		return back("problem", problem), "", nil
	}

	if started.AppChallenge != nil {
		code := rand.Text()
		err := q.InsertAppCode(ctx, db.InsertAppCodeParams{
			TokenHash: digest(code), OrgID: started.OrgID, ExpiresAt: now.Add(appCodeAge), AppChallenge: *started.AppChallenge, UserID: userID,
		})
		return back("code", code), "", err
	}
	token, session := newBrowserSession(a.Device, now)
	session.Method, session.ConfirmedAt = access.MethodWorkAccount, confirmedAt
	session.OrgID, session.UserID = started.OrgID, userID
	if err := addSession(ctx, q, session); errors.Is(err, ErrCredentials) { // deactivated a moment ago
		return back("problem", problemNoAccount), "", nil
	} else if err != nil {
		return "", "", err
	}
	return *started.ReturnTo, token, nil
}

// checkWorkAccount returns the user whom the provider's answer is about, or a problem. The time
// says when they proved it to the provider, if it told.
func (s Store) checkWorkAccount(ctx context.Context, started db.WorkAccountSignIn, a WorkAccountAnswer) (userID uuid.UUID, confirmedAt *time.Time, problem string, err error) {
	failed := func(reason error) (uuid.UUID, *time.Time, string, error) {
		s.Logger.WarnContext(ctx, "a sign-in with a work account failed", "org_id", started.OrgID, "error", reason)
		return uuid.Nil, nil, problemFailed, nil
	}
	settings, err := s.settings(ctx, db.New(s.Pool), started.OrgID)
	if err != nil {
		return uuid.Nil, nil, "", err
	}
	if settings.Issuer != *started.Issuer { // changed since the start
		return uuid.Nil, nil, problemExpired, nil
	}
	if a.Code == "" {
		return failed(errors.New("the provider sent no code"))
	}
	if a.Issuer != "" && a.Issuer != settings.Issuer {
		return failed(errors.New("the answer names another issuer"))
	}
	account := provider{settings.Issuer, settings.ClientID, settings.clientSecret}
	who, err := s.Providers.identify(ctx, account, s.RedirectURI(), a.Code, *started.Verifier, *started.Nonce, s.Clock.Now)
	if err != nil {
		return failed(err)
	}

	now := s.Clock.Now()
	if !who.signedInAt.IsZero() {
		at := who.signedInAt
		if at.After(now) { // the two clocks differ a little
			at = now
		}
		confirmedAt = &at
	}
	if started.Confirm && (confirmedAt == nil || now.Sub(*confirmedAt) > access.ConfirmationAge) {
		return uuid.Nil, nil, problemNotConfirmed, nil
	}
	userID, problem, err = s.workAccountUser(ctx, started.OrgID, settings.Issuer, who)
	return userID, confirmedAt, problem, err
}

// workAccountUser finds the user with a work account. The first time, it links the two by the
// email address.
func (s Store) workAccountUser(ctx context.Context, orgID uuid.UUID, issuer string, who identity) (uuid.UUID, string, error) {
	q := db.New(s.Pool)
	linked, err := q.GetWorkAccountUser(ctx, db.GetWorkAccountUserParams{OrgID: orgID, Issuer: issuer, Subject: who.subject})
	switch {
	case err == nil && linked.Active:
		return linked.ID, "", nil
	case err == nil:
		return uuid.Nil, problemNoAccount, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return uuid.Nil, "", err
	case who.unverified:
		return uuid.Nil, problemUnverified, nil
	case who.email == "" || strings.ContainsRune(who.email, 0):
		return uuid.Nil, problemNoAccount, nil
	}
	var userID uuid.UUID
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		now := s.Clock.Now()
		var err error
		userID, err = db.New(tx).LinkWorkAccount(ctx, db.LinkWorkAccountParams{
			OrgID: orgID, Email: who.email, Issuer: issuer, Subject: who.subject, LinkedAt: now,
		})
		if err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			OrgID: orgID, Actor: audit.User(userID), Action: "user.work_account_linked",
			Target: audit.Target{Kind: "user", ID: userID}, At: now,
			After: struct {
				Issuer string `json:"issuer"`
				Email  string `json:"email"`
			}{issuer, who.email},
		})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, problemNoAccount, nil
	}
	return userID, "", err
}

// SignInWithAppCode finishes a sign-in that the driver app started. The verifier shows that this
// is the same app, because another one could have opened the address with the code.
func (s Store) SignInWithAppCode(ctx context.Context, code, verifier, device string) (AppTokens, users.User, error) {
	name, err := users.CleanName("device name", device)
	if err != nil {
		return AppTokens{}, users.User{}, err
	}
	q, now := db.New(s.Pool), s.Clock.Now()
	row, err := q.UseAppCode(ctx, digest(code))
	if errors.Is(err, pgx.ErrNoRows) {
		return AppTokens{}, users.User{}, ErrCredentials
	}
	if err != nil {
		return AppTokens{}, users.User{}, err
	}
	if !now.Before(row.ExpiresAt) || subtle.ConstantTimeCompare([]byte(challengeOf(verifier)), []byte(*row.AppChallenge)) == 0 {
		return AppTokens{}, users.User{}, ErrCredentials
	}
	tokens, session := newAppSession(name, now)
	session.Method, session.OrgID, session.UserID = access.MethodWorkAccount, row.OrgID, *row.UserID
	if err := addSession(ctx, q, session); err != nil {
		return AppTokens{}, users.User{}, err
	}
	user, err := s.users().Get(ctx, row.OrgID, *row.UserID)
	return tokens, user, err
}

// UnlinkWorkAccount lets another work account be linked to a user.
func (s Store) UnlinkWorkAccount(ctx context.Context, actor access.Actor, userID uuid.UUID) error {
	return s.removeMethod(ctx, actor, userID, access.MethodWorkAccount, "user.work_account_unlinked", func(q *db.Queries) (int64, error) {
		return q.DeleteWorkAccounts(ctx, db.DeleteWorkAccountsParams{OrgID: actor.OrgID, UserID: userID})
	})
}

// removeMethod takes a way to sign in from a user, and ends the sessions that began with it.
func (s Store) removeMethod(ctx context.Context, actor access.Actor, userID uuid.UUID, method, action string, remove func(*db.Queries) (int64, error)) error {
	if _, err := s.users().Get(ctx, actor.OrgID, userID); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		removed, err := remove(q)
		if err != nil || removed == 0 {
			return err
		}
		err = q.DeleteSessionsByMethod(ctx, db.DeleteSessionsByMethodParams{OrgID: actor.OrgID, UserID: userID, Method: method})
		if err != nil {
			return err
		}
		return auditPassword(ctx, tx, audit.User(actor.UserID), actor.OrgID, userID, action, s.Clock.Now())
	})
}

func challengeOf(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// returnAddress returns a function that adds a value to the page where the sign-in began.
func returnAddress(app bool, page string) func(name, value string) string {
	if app {
		page = appAddress
	}
	return func(name, value string) string {
		u, err := url.Parse(page)
		if err != nil {
			u = &url.URL{Path: "/"}
		}
		query := u.Query()
		query.Set(name, value)
		u.RawQuery = query.Encode()
		return u.String()
	}
}

// safeReturn returns the page if it is one of the dashboard, and otherwise the home page. A link
// to the sign-in must not be able to lead to another site.
func safeReturn(page string) string {
	u, err := url.Parse(page)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(page, "/") || strings.HasPrefix(page, "//") ||
		strings.HasPrefix(page, "/api/") || strings.ContainsRune(page, '\\') || strings.ContainsFunc(page, unicode.IsControl) {
		return "/"
	}
	return page
}

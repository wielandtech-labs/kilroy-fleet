// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/auth"
)

// StartWorkAccountSignIn sends the browser to the provider.
func (s *Server) StartWorkAccountSignIn(ctx context.Context, req api.StartWorkAccountSignInRequestObject) (api.StartWorkAccountSignInResponseObject, error) {
	location, browser, err := s.auth().StartWorkAccount(ctx, auth.WorkAccountStart{
		ReturnTo: value(req.Params.ReturnTo), Confirm: value(req.Params.Confirm), AppChallenge: value(req.Params.AppChallenge),
		Browser: signInBrowser(ctx), Address: middleware.GetClientIPAddr(ctx),
	})
	if err != nil {
		return nil, err
	}
	return api.StartWorkAccountSignIn302Response{Headers: api.StartWorkAccountSignIn302ResponseHeaders{
		Location: location, SetCookie: providerCookie(browser, int(auth.WorkAccountSignInAge.Seconds())),
	}}, nil
}

// FinishWorkAccountSignIn signs the browser in when the provider sends it back.
func (s *Server) FinishWorkAccountSignIn(ctx context.Context, req api.FinishWorkAccountSignInRequestObject) (api.FinishWorkAccountSignInResponseObject, error) {
	location, token, err := s.auth().FinishWorkAccount(ctx, auth.WorkAccountAnswer{
		State: value(req.Params.State), Code: value(req.Params.Code), Error: value(req.Params.Error), Issuer: value(req.Params.Iss),
		Browser: signInBrowser(ctx), Device: browserName(ctx),
	})
	if err != nil {
		return nil, err
	}
	set := providerCookie("", -1)
	if token != "" {
		set = cookie(token, int(auth.BrowserMaxAge.Seconds()))
	}
	return api.FinishWorkAccountSignIn302Response{Headers: api.FinishWorkAccountSignIn302ResponseHeaders{Location: location, SetCookie: set}}, nil
}

// SignInWorkAccount gives the driver app its session after the browser came back.
func (s *Server) SignInWorkAccount(ctx context.Context, req api.SignInWorkAccountRequestObject) (api.SignInWorkAccountResponseObject, error) {
	tokens, user, err := s.auth().SignInWithAppCode(ctx, req.Body.Code, req.Body.Verifier, req.Body.DeviceName)
	if err != nil {
		return nil, authProblem(err)
	}
	return api.SignInWorkAccount200JSONResponse(appSession(tokens, user)), nil
}

// SignInPin signs a driver in on an enrolled phone.
func (s *Server) SignInPin(ctx context.Context, req api.SignInPinRequestObject) (api.SignInPinResponseObject, error) {
	tokens, user, err := s.auth().SignInPIN(ctx, auth.PINAttempt{
		PhoneSecret: req.Body.PhoneSecret, Code: req.Body.DriverCode, PIN: req.Body.Pin, NewPIN: value(req.Body.NewPin),
		Address: middleware.GetClientIPAddr(ctx),
	})
	if err != nil {
		return nil, authProblem(err)
	}
	return api.SignInPin200JSONResponse(appSession(tokens, user)), nil
}

// GetSignInSettings returns how people in the actor's org can sign in.
func (s *Server) GetSignInSettings(ctx context.Context, _ api.GetSignInSettingsRequestObject) (api.GetSignInSettingsResponseObject, error) {
	found, err := s.auth().Settings(ctx, actorFrom(ctx))
	if err != nil {
		return nil, err
	}
	return api.GetSignInSettings200JSONResponse(s.apiSignInSettings(found)), nil
}

// SaveSignInSettings changes how people in the actor's org can sign in.
func (s *Server) SaveSignInSettings(ctx context.Context, req api.SaveSignInSettingsRequestObject) (api.SaveSignInSettingsResponseObject, error) {
	n := auth.NewSettings{WorkAccountRoles: req.Body.WorkAccountRoles, EmergencyAdminID: req.Body.EmergencyAdminId, PINOfflineDays: req.Body.PinOfflineDays}
	if p := req.Body.Provider; p != nil {
		if p.Issuer == "" {
			return nil, invalid("the issuer must be an address that starts with https://")
		}
		n.Issuer, n.ClientID, n.ClientSecret = p.Issuer, p.ClientId, value(p.ClientSecret)
	}
	saved, err := s.auth().SaveSettings(ctx, actorFrom(ctx), n)
	if err != nil {
		return nil, authProblem(err)
	}
	return api.SaveSignInSettings200JSONResponse(s.apiSignInSettings(saved)), nil
}

func (s *Server) apiSignInSettings(v auth.Settings) api.SignInSettings {
	out := api.SignInSettings{
		RedirectUri: s.auth().RedirectURI(), WorkAccountRoles: convert[api.Role](v.WorkAccountRoles),
		EmergencyAdminId: v.EmergencyAdminID, PinOfflineDays: v.PINOfflineDays,
	}
	if v.Issuer != "" {
		out.Provider = &api.WorkAccountProvider{Issuer: v.Issuer, ClientId: v.ClientID}
	}
	return out
}

// GetUserSignIn returns a user's ways to sign in.
func (s *Server) GetUserSignIn(ctx context.Context, req api.GetUserSignInRequestObject) (api.GetUserSignInResponseObject, error) {
	found, err := s.auth().UserSignIn(ctx, actorFrom(ctx), req.UserId)
	if err != nil {
		return nil, authProblem(err)
	}
	status := api.PinStatusNone
	if found.DriverCode != nil {
		status = api.PinStatusChosen
		if found.TemporaryPIN {
			status = api.PinStatusTemporary
		}
	}
	return api.GetUserSignIn200JSONResponse{DriverCode: found.DriverCode, PinStatus: status, WorkAccount: found.WorkAccount}, nil
}

// IssuePin gives a driver a code and a temporary PIN.
func (s *Server) IssuePin(ctx context.Context, req api.IssuePinRequestObject) (api.IssuePinResponseObject, error) {
	issued, err := s.auth().IssuePIN(ctx, actorFrom(ctx), req.UserId, req.Body.DriverCode)
	if err != nil {
		return nil, authProblem(err)
	}
	return api.IssuePin200JSONResponse{DriverCode: issued.Code, Pin: issued.PIN, ExpiresAt: issued.ExpiresAt.UTC()}, nil
}

// RemovePin takes a driver's PIN away.
func (s *Server) RemovePin(ctx context.Context, req api.RemovePinRequestObject) (api.RemovePinResponseObject, error) {
	if err := s.auth().RemovePIN(ctx, actorFrom(ctx), req.UserId); err != nil {
		return nil, authProblem(err)
	}
	return api.RemovePin204Response{}, nil
}

// UnlinkWorkAccount lets another work account be linked to a user.
func (s *Server) UnlinkWorkAccount(ctx context.Context, req api.UnlinkWorkAccountRequestObject) (api.UnlinkWorkAccountResponseObject, error) {
	if err := s.auth().UnlinkWorkAccount(ctx, actorFrom(ctx), req.UserId); err != nil {
		return nil, authProblem(err)
	}
	return api.UnlinkWorkAccount204Response{}, nil
}

// ListEnrolledPhones returns one page of the phones on which PINs work. The cursor is the last
// phone's ID.
func (s *Server) ListEnrolledPhones(ctx context.Context, req api.ListEnrolledPhonesRequestObject) (api.ListEnrolledPhonesResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.auth().Phones(ctx, actorFrom(ctx), page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(p auth.Phone) string { return p.ID.String() })
	return api.ListEnrolledPhones200JSONResponse{Items: each(found, apiPhone), NextCursor: next}, nil
}

// EnrollPhone lets drivers sign in with a PIN on the phone that sends this.
func (s *Server) EnrollPhone(ctx context.Context, req api.EnrollPhoneRequestObject) (api.EnrollPhoneResponseObject, error) {
	phone, secret, err := s.auth().EnrollPhone(ctx, actorFrom(ctx), req.Body.Name)
	if err != nil {
		return nil, authProblem(err)
	}
	return api.EnrollPhone201JSONResponse{Phone: apiPhone(phone), PhoneSecret: secret}, nil
}

// RemoveEnrolledPhone stops PINs from working on a phone.
func (s *Server) RemoveEnrolledPhone(ctx context.Context, req api.RemoveEnrolledPhoneRequestObject) (api.RemoveEnrolledPhoneResponseObject, error) {
	if err := s.auth().RemovePhone(ctx, actorFrom(ctx), req.EnrolledPhoneId); err != nil {
		return nil, authProblem(err)
	}
	return api.RemoveEnrolledPhone204Response{}, nil
}

func apiPhone(p auth.Phone) api.EnrolledPhone {
	return api.EnrolledPhone{Id: p.ID, Name: p.Name, EnrolledBy: p.EnrolledBy, EnrolledAt: p.EnrolledAt.UTC()}
}

func signInBrowser(ctx context.Context) string {
	browser, _ := ctx.Value(signInCookieKey{}).(string)
	return browser
}

// providerCookie returns a Set-Cookie value. Unlike the session's cookie, the browser also sends
// this one when another site, the provider, sends it back here.
func providerCookie(token string, maxAge int) string {
	return (&http.Cookie{
		Name: signInCookie, Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	}).String()
}

// value returns what an optional value points to, or its zero value.
func value[T any](v *T) T {
	if v == nil {
		return *new(T)
	}
	return *v
}

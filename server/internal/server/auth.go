// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/auth"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

const maxUserAgent = 200

// browserName returns what a browser says about itself, to recognize it in a list of devices.
func browserName(ctx context.Context) string {
	agent, _ := ctx.Value(userAgentKey{}).(string)
	if len(agent) > maxUserAgent {
		agent = agent[:maxUserAgent]
	}
	return strings.ToValidUTF8(agent, "")
}

// SignIn signs a browser in to the dashboard.
func (s *Server) SignIn(ctx context.Context, req api.SignInRequestObject) (api.SignInResponseObject, error) {
	token, user, err := s.auth().SignInBrowser(ctx, auth.Attempt{
		Email: req.Body.Email, Password: req.Body.Password,
		Device: browserName(ctx), Address: middleware.GetClientIPAddr(ctx),
	})
	if err != nil {
		return nil, authProblem(err)
	}
	return api.SignIn200JSONResponse{
		Body:    api.Session{User: apiUser(user)},
		Headers: api.SignIn200ResponseHeaders{SetCookie: cookie(token, int(auth.BrowserMaxAge.Seconds()))},
	}, nil
}

// SignInApp signs a phone in to the driver app.
func (s *Server) SignInApp(ctx context.Context, req api.SignInAppRequestObject) (api.SignInAppResponseObject, error) {
	tokens, user, err := s.auth().SignInApp(ctx, auth.Attempt{
		Email: req.Body.Email, Password: req.Body.Password,
		Device: req.Body.DeviceName, Address: middleware.GetClientIPAddr(ctx),
	})
	if err != nil {
		return nil, authProblem(err)
	}
	return api.SignInApp200JSONResponse(appSession(tokens, user)), nil
}

// RefreshAppSession trades the app's refresh token for new tokens.
func (s *Server) RefreshAppSession(ctx context.Context, req api.RefreshAppSessionRequestObject) (api.RefreshAppSessionResponseObject, error) {
	tokens, user, err := s.auth().Refresh(ctx, req.Body.RefreshToken)
	if err != nil {
		return nil, authProblem(err)
	}
	return api.RefreshAppSession200JSONResponse(appSession(tokens, user)), nil
}

// GetSession returns the signed-in user.
func (s *Server) GetSession(ctx context.Context, _ api.GetSessionRequestObject) (api.GetSessionResponseObject, error) {
	user, err := s.auth().User(ctx, actorFrom(ctx))
	if err != nil {
		return nil, err
	}
	return api.GetSession200JSONResponse{User: apiUser(user)}, nil
}

// SignOut ends the session that sent the request.
func (s *Server) SignOut(ctx context.Context, _ api.SignOutRequestObject) (api.SignOutResponseObject, error) {
	if err := s.auth().SignOut(ctx, actorFrom(ctx)); err != nil {
		return nil, err
	}
	return api.SignOut204Response{Headers: api.SignOut204ResponseHeaders{SetCookie: cookie("", -1)}}, nil
}

// ChangePassword changes the signed-in user's own password.
func (s *Server) ChangePassword(ctx context.Context, req api.ChangePasswordRequestObject) (api.ChangePasswordResponseObject, error) {
	if err := s.auth().ChangePassword(ctx, actorFrom(ctx), req.Body.CurrentPassword, req.Body.NewPassword); err != nil {
		return nil, authProblem(err)
	}
	return api.ChangePassword204Response{}, nil
}

// ConfirmPassword checks the signed-in user's own password again.
func (s *Server) ConfirmPassword(ctx context.Context, req api.ConfirmPasswordRequestObject) (api.ConfirmPasswordResponseObject, error) {
	if err := s.auth().Confirm(ctx, actorFrom(ctx), req.Body.Password); err != nil {
		return nil, authProblem(err)
	}
	return api.ConfirmPassword204Response{}, nil
}

// ResetPassword sets a password with the token from a reset link.
func (s *Server) ResetPassword(ctx context.Context, req api.ResetPasswordRequestObject) (api.ResetPasswordResponseObject, error) {
	if err := s.auth().Reset(ctx, req.Body.Token, req.Body.NewPassword); err != nil {
		return nil, authProblem(err)
	}
	return api.ResetPassword204Response{}, nil
}

// CreatePasswordReset makes a reset link for a user in the actor's org.
func (s *Server) CreatePasswordReset(ctx context.Context, req api.CreatePasswordResetRequestObject) (api.CreatePasswordResetResponseObject, error) {
	actor := actorFrom(ctx)
	link, err := s.auth().IssueReset(ctx, audit.User(actor.UserID), actor.OrgID, req.UserId, s.PublicURL)
	if err != nil {
		return nil, authProblem(err)
	}
	return api.CreatePasswordReset201JSONResponse{Url: link.URL, ExpiresAt: link.ExpiresAt}, nil
}

// ListDevices returns one page of a user's devices. The cursor is the last device's ID.
func (s *Server) ListDevices(ctx context.Context, req api.ListDevicesRequestObject) (api.ListDevicesResponseObject, error) {
	actor := actorFrom(ctx)
	userID := actor.UserID
	if req.Params.UserId != nil {
		userID = *req.Params.UserId
	}
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.auth().Devices(ctx, actor, userID, page.after, page.fetch())
	if err != nil {
		return nil, authProblem(err)
	}
	found, next := cut(page, found, func(d auth.Device) string { return d.ID.String() })
	items := make([]api.Device, len(found))
	for i, d := range found {
		items[i] = api.Device{
			Id: d.ID, Kind: api.DeviceKind(d.Kind), Name: d.Name,
			SignedInAt: d.CreatedAt.UTC(), LastSeenAt: d.LastSeenAt.UTC(), Current: d.ID == actor.SessionID,
		}
	}
	return api.ListDevices200JSONResponse{Items: items, NextCursor: next}, nil
}

// RevokeDevice signs a device out.
func (s *Server) RevokeDevice(ctx context.Context, req api.RevokeDeviceRequestObject) (api.RevokeDeviceResponseObject, error) {
	if err := s.auth().Revoke(ctx, actorFrom(ctx), req.DeviceId); err != nil {
		return nil, authProblem(err)
	}
	return api.RevokeDevice204Response{}, nil
}

func (s *Server) auth() auth.Store {
	return auth.Store{Pool: s.Pool, Clock: s.Clock, Logger: s.Logger, Limits: &s.limits, Providers: s.Providers, PublicURL: s.PublicURL}
}

func appSession(t auth.AppTokens, u users.User) api.AppSession {
	return api.AppSession{
		User: apiUser(u), AccessToken: t.Access, AccessTokenExpiresAt: t.AccessExpiresAt, RefreshToken: t.Refresh,
		PinOfflineDays: t.PINOfflineDays,
	}
}

// cookie returns a Set-Cookie value. A negative age removes the cookie.
func cookie(token string, maxAge int) string {
	return (&http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	}).String()
}

// authProblem turns the errors that a client can act on into problems.
func authProblem(err error) error {
	if e, ok := errors.AsType[auth.TooManyError](err); ok {
		return &problemError{
			status: http.StatusTooManyRequests, code: "too_many_attempts", title: "Too many attempts",
			detail: e.Error(), retryAfter: e.Wait,
		}
	}
	switch {
	case errors.Is(err, auth.ErrUnauthenticated):
		return &problemError{status: http.StatusUnauthorized, code: "unauthenticated", title: "Sign in first"}
	case errors.Is(err, auth.ErrCredentials):
		return &problemError{status: http.StatusForbidden, code: "invalid_credentials", title: "Wrong email address or password"}
	case errors.Is(err, auth.ErrForbidden):
		return forbidden(err.Error())
	case errors.Is(err, auth.ErrDeviceNotFound):
		return &problemError{status: http.StatusNotFound, code: "not_found", title: "Not found"}
	case errors.Is(err, auth.ErrUserInactive):
		return &problemError{status: http.StatusConflict, code: "user_inactive", title: "User is deactivated"}
	case errors.Is(err, auth.ErrWorkAccountRequired):
		return &problemError{status: http.StatusForbidden, code: "work_account_required", title: "Use your work account", detail: err.Error()}
	case errors.Is(err, auth.ErrPhoneNotEnrolled):
		return &problemError{status: http.StatusForbidden, code: "phone_not_enrolled", title: "Phone not enrolled", detail: err.Error()}
	case errors.Is(err, auth.ErrPINExpired):
		return &problemError{status: http.StatusForbidden, code: "pin_expired", title: "PIN too old", detail: err.Error()}
	case errors.Is(err, auth.ErrPINChangeNeeded):
		return &problemError{status: http.StatusConflict, code: "pin_change_needed", title: "Choose a new PIN", detail: err.Error()}
	case errors.Is(err, auth.ErrCodeTaken):
		return &problemError{status: http.StatusConflict, code: "driver_code_taken", title: "Code in use", detail: err.Error()}
	case errors.Is(err, auth.ErrNotDriver):
		return &problemError{status: http.StatusConflict, code: "not_a_driver", title: "Not a driver", detail: err.Error()}
	case errors.Is(err, auth.ErrPhoneNotFound):
		return &problemError{status: http.StatusNotFound, code: "not_found", title: "Not found"}
	case errors.Is(err, auth.ErrEmergencyAdmin):
		return &problemError{status: http.StatusConflict, code: "emergency_admin", title: "Emergency admin", detail: err.Error()}
	case errors.Is(err, auth.ErrProvider):
		return &problemError{status: http.StatusUnprocessableEntity, code: "provider_unreachable", title: "Provider cannot be used", detail: err.Error()}
	case errors.Is(err, auth.ErrResetLink):
		return &problemError{status: http.StatusBadRequest, code: "invalid_reset_link", title: "Reset link does not work", detail: err.Error()}
	}
	return userProblem(err)
}

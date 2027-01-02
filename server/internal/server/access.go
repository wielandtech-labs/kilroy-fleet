// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/auth"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos"
)

// sessionCookie holds the dashboard's token. Browsers accept the __Host- prefix only on
// a secure cookie that no other subdomain can set.
const sessionCookie = "__Host-kilroy_session"

// signInCookie ties a sign-in with a work account to the browser that started it.
const signInCookie = "__Host-kilroy_sign_in"

const maxBody = 1 << 20 // bytes

// largeBodies holds the limits of the operations that take more than maxBody.
var largeBodies = map[string]int64{
	"PUT /api/v1/photos/{photo_id}": photos.MaxBytes,
}

var (
	adminOnly  = access.Role(api.RoleAdmin)
	managers   = access.Role(api.RoleManager)
	shop       = access.Role(api.RoleMechanic, api.RoleManager)
	certifiers = access.Permission(api.PermissionCertifyRepairs)
	// Whoever can sign a certification must be able to read what they sign.
	defectReaders = shop.Or(certifiers)
)

// rules says who may use each operation. One without a rule is closed to everyone, and a
// test fails until it has one.
var rules = map[string]access.Rule{
	"GET /api/v1/meta": access.Public,

	"POST /api/v1/session":             access.Public,
	"GET /api/v1/session":              access.SignedIn,
	"DELETE /api/v1/session":           access.SignedIn,
	"POST /api/v1/app-session":         access.Public,
	"POST /api/v1/app-session/refresh": access.Public,

	// The browser opens these two pages itself.
	"GET /api/v1/oidc/start":                access.Public,
	"GET /api/v1/oidc/callback":             access.Public,
	"POST /api/v1/app-session/work-account": access.Public,
	"POST /api/v1/app-session/pin":          access.Public,

	"GET /api/v1/sign-in-settings":                       adminOnly,
	"PUT /api/v1/sign-in-settings":                       adminOnly,
	"GET /api/v1/users/{user_id}/sign-in":                adminOnly,
	"PUT /api/v1/users/{user_id}/pin":                    adminOnly,
	"DELETE /api/v1/users/{user_id}/pin":                 adminOnly,
	"DELETE /api/v1/users/{user_id}/work-account":        adminOnly,
	"GET /api/v1/enrolled-phones":                        adminOnly,
	"POST /api/v1/enrolled-phones":                       adminOnly,
	"DELETE /api/v1/enrolled-phones/{enrolled_phone_id}": adminOnly,

	"GET /api/v1/audit-log": adminOnly,

	"GET /api/v1/retention":                            adminOnly,
	"PUT /api/v1/retention":                            adminOnly,
	"GET /api/v1/retention/preview":                    adminOnly,
	"POST /api/v1/retention/resume":                    adminOnly,
	"GET /api/v1/legal-holds":                          adminOnly,
	"POST /api/v1/legal-holds":                         adminOnly,
	"POST /api/v1/legal-holds/{legal_hold_id}/release": adminOnly,

	"PUT /api/v1/password":                        access.SignedIn,
	"POST /api/v1/password/confirm":               access.SignedIn,
	"POST /api/v1/password/reset":                 access.Public,
	"POST /api/v1/users/{user_id}/password-reset": adminOnly,

	"GET /api/v1/devices":                access.SignedIn,
	"DELETE /api/v1/devices/{device_id}": access.SignedIn,

	// Everyone's phone says what it holds, and every screen can crash.
	"GET /api/v1/phones":                          managers,
	"PUT /api/v1/phones/{phone_id}":               access.SignedIn,
	"DELETE /api/v1/phones/{phone_id}":            adminOnly,
	"GET /api/v1/crash-reports":                   adminOnly,
	"PUT /api/v1/crash-reports/{crash_report_id}": access.SignedIn,

	"GET /api/v1/users":             adminOnly,
	"POST /api/v1/users":            adminOnly,
	"PATCH /api/v1/users/{user_id}": adminOnly,
	"GET /api/v1/people":            shop,

	// Everyone but admins can only see and choose their own, which the operation checks.
	"GET /api/v1/users/{user_id}/alerts": shop,
	"PUT /api/v1/users/{user_id}/alerts": shop,

	"GET /api/v1/webhooks":                         adminOnly,
	"POST /api/v1/webhooks":                        adminOnly,
	"PATCH /api/v1/webhooks/{webhook_id}":          adminOnly,
	"DELETE /api/v1/webhooks/{webhook_id}":         adminOnly,
	"GET /api/v1/webhooks/{webhook_id}/deliveries": adminOnly,

	// Drivers read these too, because the app keeps the fleet on the phone.
	"GET /api/v1/sites":                                   access.SignedIn,
	"POST /api/v1/sites":                                  adminOnly,
	"PATCH /api/v1/sites/{site_id}":                       adminOnly,
	"GET /api/v1/vehicle-types":                           access.SignedIn,
	"POST /api/v1/vehicle-types":                          adminOnly,
	"PATCH /api/v1/vehicle-types/{vehicle_type_id}":       adminOnly,
	"GET /api/v1/template-versions":                       access.SignedIn,
	"GET /api/v1/template-versions/{template_version_id}": access.SignedIn,
	"GET /api/v1/vehicles":                                access.SignedIn,
	"POST /api/v1/vehicles":                               adminOnly,
	"GET /api/v1/vehicles/export":                         access.SignedIn,
	"POST /api/v1/vehicles/import":                        adminOnly,
	"GET /api/v1/vehicles/{vehicle_id}":                   access.SignedIn,
	"PATCH /api/v1/vehicles/{vehicle_id}":                 adminOnly,

	// Every role sees the current hold as part of the vehicle.
	"GET /api/v1/vehicles/{vehicle_id}/holds":                    shop,
	"POST /api/v1/vehicles/{vehicle_id}/holds":                   managers,
	"POST /api/v1/vehicles/{vehicle_id}/holds/{hold_id}/release": managers,
	"GET /api/v1/sync/reference":                                 access.SignedIn,
	"GET /api/v1/vehicles/{vehicle_id}/last-report":              access.SignedIn,
	"PUT /api/v1/report-reviews/{report_review_id}":              access.Role(api.RoleDriver),

	// The list of public IDs is enough to print copies of every QR code, so only those who
	// manage tags see it.
	"GET /api/v1/tags":                   managers,
	"POST /api/v1/tags":                  adminOnly,
	"POST /api/v1/tags/lookup":           managers,
	"POST /api/v1/tags/{tag_id}/assign":  adminOnly,
	"POST /api/v1/tags/{tag_id}/replace": adminOnly,
	"POST /api/v1/tags/{tag_id}/retire":  adminOnly,
	"GET /api/v1/tag-assignments":        managers,
	"POST /api/v1/tag-labels":            adminOnly,
	"GET /api/v1/vehicle-zones":          managers,

	"GET /api/v1/tag-repair-tasks":                             managers,
	"POST /api/v1/tag-repair-tasks/{tag_repair_task_id}/close": managers,
	"GET /api/v1/unverified-zones":                             managers,

	// Drivers read only the inspections that they signed.
	"GET /api/v1/inspections":                             access.Role(api.RoleManager, api.RoleDriver),
	"GET /api/v1/inspections/{inspection_id}":             access.Role(api.RoleManager, api.RoleDriver),
	"PUT /api/v1/inspections/{inspection_id}":             access.Role(api.RoleDriver),
	"POST /api/v1/inspections/{inspection_id}/amendments": access.Role(api.RoleManager, api.RoleDriver),

	// These show certifications and reviews too, which drivers cannot read.
	"GET /api/v1/inspections/{inspection_id}/pdf": managers,
	"GET /api/v1/exports":                         managers,
	"POST /api/v1/exports":                        managers,
	"GET /api/v1/exports/{export_id}/file":        managers,

	"GET /api/v1/inspection-log": managers,
	"GET /api/v1/today":          managers,

	// Lowering the severity of a safety defect needs a manager, which the operation checks.
	"GET /api/v1/defects":                       defectReaders,
	"POST /api/v1/defects":                      managers,
	"GET /api/v1/defect-counts":                 defectReaders,
	"GET /api/v1/defects/{defect_id}":           defectReaders,
	"POST /api/v1/defects/{defect_id}/status":   shop,
	"POST /api/v1/defects/{defect_id}/severity": shop,
	"POST /api/v1/defects/{defect_id}/assignee": shop,
	"POST /api/v1/defects/{defect_id}/comments": shop,
	"POST /api/v1/defects/{defect_id}/work":     shop,

	// Every role takes photos. Whoever may read a record finds the IDs of its photos there, and
	// nobody can guess an ID.
	"GET /api/v1/photos/{photo_id}": access.SignedIn,
	"PUT /api/v1/photos/{photo_id}": access.SignedIn,

	"GET /api/v1/certification-statements":                                    access.SignedIn,
	"POST /api/v1/defects/{defect_id}/certifications":                         certifiers,
	"GET /api/v1/defects/{defect_id}/certifications/{certification_id}/check": defectReaders,

	"GET /api/v1/schedules":                          managers,
	"PUT /api/v1/sites/{site_id}/schedule":           adminOnly,
	"DELETE /api/v1/sites/{site_id}/schedule":        adminOnly,
	"PUT /api/v1/vehicles/{vehicle_id}/schedule":     adminOnly,
	"DELETE /api/v1/vehicles/{vehicle_id}/schedule":  adminOnly,
	"GET /api/v1/site-holidays":                      managers,
	"POST /api/v1/site-holidays":                     adminOnly,
	"DELETE /api/v1/site-holidays/{site_holiday_id}": adminOnly,
	"GET /api/v1/unused-days":                        managers,
	"POST /api/v1/unused-days":                       managers,
	"DELETE /api/v1/unused-days/{unused_day_id}":     managers,

	"GET /api/v1/expected-inspections":                                    managers,
	"GET /api/v1/expected-inspections/{expected_inspection_id}":           managers,
	"POST /api/v1/expected-inspections/{expected_inspection_id}/excuse":   managers,
	"DELETE /api/v1/expected-inspections/{expected_inspection_id}/excuse": managers,

	"GET /api/v1/template-drafts":                              adminOnly,
	"POST /api/v1/template-drafts":                             adminOnly,
	"GET /api/v1/template-drafts/{template_draft_id}":          adminOnly,
	"PUT /api/v1/template-drafts/{template_draft_id}":          adminOnly,
	"GET /api/v1/template-drafts/{template_draft_id}/coverage": adminOnly,
	"POST /api/v1/template-drafts/{template_draft_id}/publish": adminOnly,
	"POST /api/v1/starter-templates/import":                    adminOnly,
}

type (
	userAgentKey    struct{}
	signInCookieKey struct{}
)

// authorize finds out who sent an API request and applies the operation's rule, before
// the body is read.
func (s *Server) authorize(next http.Handler) http.Handler {
	var csrf http.CrossOriginProtection
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		// Browsers say which site a request comes from, so this stops other sites from
		// using the cookie of someone who visits them.
		if err := csrf.Check(r); err != nil {
			writeProblem(w, http.StatusForbidden, "cross_origin", "Request from another site", "")
			return
		}
		ctx := context.WithValue(r.Context(), userAgentKey{}, r.UserAgent())
		if cookie, err := r.Cookie(signInCookie); err == nil {
			ctx = context.WithValue(ctx, signInCookieKey{}, cookie.Value)
		}

		operation := r.Method + " " + chi.RouteContext(ctx).RoutePattern()
		rule := rules[operation]
		if !rule.IsPublic() {
			actor, ok := access.ActorFrom(ctx) // which tests can set
			if !ok {
				var err error
				if actor, err = s.authenticate(r); err != nil {
					s.failed(w, r, authProblem(err))
					return
				}
				ctx = access.WithActor(ctx, actor)
			}
			if !rule.Allows(actor) {
				s.failed(w, r, forbidden("Your account does not have access to this."))
				return
			}
		}
		limit, ok := largeBodies[operation]
		if !ok {
			limit = maxBody
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// authenticate reads the app's access token or the dashboard's cookie.
func (s *Server) authenticate(r *http.Request) (access.Actor, error) {
	if header := r.Header.Get("Authorization"); header != "" {
		scheme, token, _ := strings.Cut(header, " ")
		if !strings.EqualFold(scheme, "Bearer") {
			return access.Actor{}, auth.ErrUnauthenticated
		}
		return s.auth().Authenticate(r.Context(), api.DeviceKindApp, token)
	}
	cookie, err := r.Cookie(sessionCookie)
	if errors.Is(err, http.ErrNoCookie) {
		return access.Actor{}, auth.ErrUnauthenticated
	}
	return s.auth().Authenticate(r.Context(), api.DeviceKindBrowser, cookie.Value)
}

// actorFrom returns who sent the request. Only operations that are not public have one.
func actorFrom(ctx context.Context) access.Actor {
	actor, _ := access.ActorFrom(ctx)
	return actor
}

func forbidden(detail string) error {
	return &problemError{status: http.StatusForbidden, code: "forbidden", title: "Not allowed", detail: detail}
}

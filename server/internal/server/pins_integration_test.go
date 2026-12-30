// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

const (
	phonesPath = "/api/v1/enrolled-phones"
	pinPath    = "/api/v1/app-session/pin"
	testPIN    = "271828"
)

func (f signInFleet) enroll(t *testing.T) api.PhoneEnrollment {
	t.Helper()
	return decode[api.PhoneEnrollment](t, send(t, f.Server, f.dana, http.MethodPost, phonesPath, `{"name":"Yard phone"}`), http.StatusCreated)
}

func (f signInFleet) issue(t *testing.T, user uuid.UUID, code string) api.TemporaryPin {
	t.Helper()
	return decode[api.TemporaryPin](t, send(t, f.Server, f.dana, http.MethodPut, userPath(user)+"/pin", fmt.Sprintf(`{"driver_code":%q}`, code)), http.StatusOK)
}

type pinFleet struct {
	signInFleet
	secret string // of an enrolled phone
}

// newPINFleet has an enrolled phone, on which Sam chose testPIN for the code S1.
func newPINFleet(t *testing.T) pinFleet {
	t.Helper()
	f := pinFleet{signInFleet: newSignInFleet(t)}
	f.secret = f.enroll(t).PhoneSecret
	f.choose(t, f.sam.Id, "S1")
	return f
}

func (f pinFleet) choose(t *testing.T, user uuid.UUID, code string) api.AppSession {
	t.Helper()
	pin := testPIN
	return decode[api.AppSession](t, f.attempt(t, api.PinCredentials{DriverCode: code, Pin: f.issue(t, user, code).Pin, NewPin: &pin}), http.StatusOK)
}

// attempt uses the enrolled phone unless the credentials name another.
func (f pinFleet) attempt(t *testing.T, c api.PinCredentials) *httptest.ResponseRecorder {
	t.Helper()
	if c.PhoneSecret == "" {
		c.PhoneSecret = f.secret
	}
	return newClient(t, f.Server).send(http.MethodPost, pinPath, c)
}

func (f pinFleet) signIn(t *testing.T, code string) (client, api.AppSession) {
	t.Helper()
	session := decode[api.AppSession](t, f.attempt(t, api.PinCredentials{DriverCode: code, Pin: testPIN}), http.StatusOK)
	return newClient(t, f.Server).with("Authorization", "Bearer "+session.AccessToken), session
}

func TestPINNeedsEnrolledPhone(t *testing.T) {
	t.Parallel()
	f := newPINFleet(t)
	right := api.PinCredentials{DriverCode: "S1", Pin: testPIN}
	phone, session := f.signIn(t, " s1 ")
	if session.User.Id != f.sam.Id || session.PinOfflineDays == nil || *session.PinOfflineDays != 7 {
		t.Errorf("session = %+v", session)
	}

	right.PhoneSecret = "a phone that nobody enrolled"
	wantProblem(t, f.attempt(t, right), http.StatusForbidden, "phone_not_enrolled")
	newClient(t, f.Server).wantProblem(http.MethodPost, pinPath, api.PinCredentials{DriverCode: "S1", Pin: testPIN}, http.StatusForbidden, "phone_not_enrolled")

	phones := decode[api.EnrolledPhoneList](t, send(t, f.Server, f.dana, http.MethodGet, phonesPath, ""), http.StatusOK)
	if len(phones.Items) != 1 || phones.Items[0].Name != "Yard phone" || phones.Items[0].EnrolledBy != f.dana.UserID {
		t.Fatalf("phones = %+v", phones)
	}
	path := phonesPath + "/" + phones.Items[0].Id.String()
	if rec := send(t, f.Server, f.dana, http.MethodDelete, path, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove = %d: %s", rec.Code, rec.Body)
	}
	phone.wantSignedOut()
	newClient(t, f.Server).wantProblem(http.MethodPost, refreshPath, api.RefreshRequest{RefreshToken: session.RefreshToken}, http.StatusUnauthorized, "unauthenticated")
	right.PhoneSecret = ""
	wantProblem(t, f.attempt(t, right), http.StatusForbidden, "phone_not_enrolled")
	wantProblem(t, send(t, f.Server, f.dana, http.MethodDelete, path, ""), http.StatusNotFound, "not_found")
	if f.auditCount(t, "phone.enrolled") != 1 || f.auditCount(t, "phone.removed") != 1 {
		t.Error("the audit log lacks the phone")
	}
}

func TestPhoneOfAnotherOrg(t *testing.T) {
	t.Parallel()
	f := newPINFleet(t)
	olga := newOtherFleet(t, f.Server)
	other := decode[api.PhoneEnrollment](t, send(t, f.Server, olga, http.MethodPost, phonesPath, `{"name":"Theirs"}`), http.StatusCreated)
	wantProblem(t, f.attempt(t, api.PinCredentials{PhoneSecret: other.PhoneSecret, DriverCode: "S1", Pin: testPIN}), http.StatusForbidden, "invalid_credentials")
}

func TestTemporaryPIN(t *testing.T) {
	t.Parallel()
	f := newPINFleet(t)
	issued := f.issue(t, f.sam.Id, "s-2")
	if issued.DriverCode != "S-2" || len(issued.Pin) != 6 {
		t.Errorf("issued = %+v", issued)
	}
	wantProblem(t, f.attempt(t, api.PinCredentials{DriverCode: "S1", Pin: testPIN}), http.StatusForbidden, "invalid_credentials") // replaced
	temporary := api.PinCredentials{DriverCode: "S-2", Pin: issued.Pin}
	wantProblem(t, f.attempt(t, temporary), http.StatusConflict, "pin_change_needed")
	for _, pin := range []string{"12345", "12345678901", "abcdef", "111111", "123456", "987654", issued.Pin} {
		temporary.NewPin = &pin
		wantProblem(t, f.attempt(t, temporary), http.StatusBadRequest, "bad_request")
	}
	status := func() api.PinStatus {
		return decode[api.UserSignIn](t, send(t, f.Server, f.dana, http.MethodGet, userPath(f.sam.Id)+"/sign-in", ""), http.StatusOK).PinStatus
	}
	if got := status(); got != api.PinStatusTemporary {
		t.Errorf("status = %s", got)
	}
	chosen := testPIN
	temporary.NewPin = &chosen
	decode[api.AppSession](t, f.attempt(t, temporary), http.StatusOK)
	wantProblem(t, f.attempt(t, temporary), http.StatusForbidden, "invalid_credentials")
	phone, _ := f.signIn(t, "S-2")
	if got := status(); got != api.PinStatusChosen {
		t.Errorf("status = %s", got)
	}

	issued = f.issue(t, f.sam.Id, "S-2")
	phone.wantSignedOut()
	f.now.Advance(7 * 24 * time.Hour)
	wantProblem(t, f.attempt(t, api.PinCredentials{DriverCode: "S-2", Pin: issued.Pin, NewPin: &chosen}), http.StatusForbidden, "pin_expired")

	if rec := send(t, f.Server, f.dana, http.MethodDelete, userPath(f.sam.Id)+"/pin", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove = %d: %s", rec.Code, rec.Body)
	}
	if got := status(); got != api.PinStatusNone {
		t.Errorf("status = %s", got)
	}
}

func TestWhoCanHaveAPIN(t *testing.T) {
	t.Parallel()
	f := newPINFleet(t)
	max := addUser(t, f.Server, f.dana, `{"name":"Max","email":"max@example.com","roles":["mechanic"]}`)
	dora := addUser(t, f.Server, f.dana, `{"name":"Dora","email":"dora@example.com","roles":["driver"]}`)
	put := func(id uuid.UUID, code string) *httptest.ResponseRecorder {
		return send(t, f.Server, f.dana, http.MethodPut, userPath(id)+"/pin", fmt.Sprintf(`{"driver_code":%q}`, code))
	}
	wantProblem(t, put(max.Id, "M1"), http.StatusConflict, "not_a_driver")
	wantProblem(t, put(dora.Id, "s1"), http.StatusConflict, "driver_code_taken")
	wantProblem(t, put(dora.Id, "a b"), http.StatusBadRequest, "bad_request")
	wantProblem(t, put(uuid.New(), "X"), http.StatusNotFound, "not_found")
	send(t, f.Server, f.dana, http.MethodPatch, userPath(dora.Id), `{"active":false}`)
	wantProblem(t, put(dora.Id, "D1"), http.StatusConflict, "user_inactive")

	phone, _ := f.signIn(t, "S1")
	send(t, f.Server, f.dana, http.MethodPatch, userPath(f.sam.Id), `{"roles":["mechanic"]}`)
	phone.wantSignedOut()
	wantProblem(t, f.attempt(t, api.PinCredentials{DriverCode: "S1", Pin: testPIN}), http.StatusForbidden, "invalid_credentials")
}

// A short PIN on a shared phone must not open what an admin or a certifier can do.
func TestPINSessionIsOnlyADriver(t *testing.T) {
	t.Parallel()
	f := newPINFleet(t)
	send(t, f.Server, f.dana, http.MethodPatch, userPath(f.sam.Id), `{"roles":["admin","driver"],"permissions":["certify_repairs"]}`)
	phone, session := f.signIn(t, "S1")
	refreshed := decode[api.AppSession](t, newClient(t, f.Server).send(http.MethodPost, refreshPath, api.RefreshRequest{RefreshToken: session.RefreshToken}), http.StatusOK)
	phone = phone.with("Authorization", "Bearer "+refreshed.AccessToken)
	current := decode[api.Session](t, phone.send(http.MethodGet, sessionPath, nil), http.StatusOK)
	for _, user := range []api.User{session.User, refreshed.User, current.User} {
		if !slices.Equal(user.Roles, []api.Role{api.RoleDriver}) || len(user.Permissions) != 0 {
			t.Errorf("the session has %v and %v", user.Roles, user.Permissions)
		}
	}
	if refreshed.PinOfflineDays == nil {
		t.Error("the refreshed session does not say how long the PIN works offline")
	}
	phone.wantProblem(http.MethodGet, usersPath, nil, http.StatusForbidden, "forbidden")
	phone.wantProblem(http.MethodGet, "/api/v1/defects", nil, http.StatusForbidden, "forbidden")
	phone.wantProblem(http.MethodPost, phonesPath, api.NewEnrolledPhone{Name: "Mine"}, http.StatusForbidden, "forbidden")
	phone.wantProblem(http.MethodPost, passwordPath+"/confirm", api.PasswordConfirmation{Password: testPassword}, http.StatusForbidden, "invalid_credentials")
	phone.want(http.MethodGet, "/api/v1/sync/reference", nil, http.StatusOK)
}

// Two drivers on one phone keep their own sessions, so that it can send the work of both.
func TestDriversShareAPhone(t *testing.T) {
	t.Parallel()
	f := newPINFleet(t)
	dora := addUser(t, f.Server, f.dana, `{"name":"Dora","email":"dora@example.com","roles":["driver"]}`)
	f.choose(t, dora.Id, "D1")
	old, _ := f.signIn(t, "S1")
	sam, _ := f.signIn(t, "S1")
	old.wantSignedOut() // replaced on the same phone
	other, _ := f.signIn(t, "D1")
	for c, want := range map[*client]uuid.UUID{&sam: f.sam.Id, &other: dora.Id} {
		if got := decode[api.Session](t, c.send(http.MethodGet, sessionPath, nil), http.StatusOK); got.User.Id != want {
			t.Errorf("session of %s, want %s", got.User.Id, want)
		}
	}
}

func TestPINWhenDriversNeedWorkAccounts(t *testing.T) {
	t.Parallel()
	w := newWorkAccountFleet(t)
	f := pinFleet{signInFleet: w.signInFleet, secret: w.enroll(t).PhoneSecret}
	f.choose(t, f.sam.Id, "S1")
	phone, _ := f.signIn(t, "S1")
	w.save(t, api.RoleManager)
	phone.want(http.MethodGet, sessionPath, nil, http.StatusOK)
	w.save(t, api.RoleDriver)
	phone.wantSignedOut()
	wantProblem(t, f.attempt(t, api.PinCredentials{DriverCode: "S1", Pin: testPIN}), http.StatusForbidden, "work_account_required")
	wantProblem(t, f.attempt(t, api.PinCredentials{DriverCode: "S1", Pin: "000000"}), http.StatusForbidden, "invalid_credentials")
}

func TestPINLimits(t *testing.T) {
	t.Parallel()
	f := newPINFleet(t)
	second := f.enroll(t).PhoneSecret
	wrong := func(secret, code string) *httptest.ResponseRecorder {
		return f.attempt(t, api.PinCredentials{PhoneSecret: secret, DriverCode: code, Pin: "000000"})
	}

	// By driver, on whichever phone, and for a code that nobody has too.
	for _, code := range []string{"S1", "NOBODY"} {
		for i := range 5 {
			secret := []string{f.secret, second}[i%2]
			wantProblem(t, wrong(secret, code), http.StatusForbidden, "invalid_credentials")
		}
		wantProblem(t, wrong(second, code), http.StatusTooManyRequests, "too_many_attempts")
	}
	wantProblem(t, f.attempt(t, api.PinCredentials{DriverCode: "s1", Pin: testPIN}), http.StatusTooManyRequests, "too_many_attempts")
	f.now.Advance(15 * time.Minute)
	f.signIn(t, "S1")

	// By phone, whichever codes are tried.
	for i := range 15 {
		wantProblem(t, wrong(f.secret, fmt.Sprintf("X%d", i)), http.StatusForbidden, "invalid_credentials")
	}
	wantProblem(t, f.attempt(t, api.PinCredentials{DriverCode: "S1", Pin: testPIN}), http.StatusTooManyRequests, "too_many_attempts")
	decode[api.AppSession](t, f.attempt(t, api.PinCredentials{PhoneSecret: second, DriverCode: "S1", Pin: testPIN}), http.StatusOK)
}

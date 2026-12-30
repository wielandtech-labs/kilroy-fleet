// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// ListUsers returns one page of the actor's org. The cursor is the last user's ID.
func (s *Server) ListUsers(ctx context.Context, req api.ListUsersRequestObject) (api.ListUsersResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.users().List(ctx, actorFrom(ctx).OrgID, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(u users.User) string { return u.ID.String() })
	items := make([]api.User, len(found))
	for i, u := range found {
		items[i] = apiUser(u)
	}
	return api.ListUsers200JSONResponse{Items: items, NextCursor: next}, nil
}

// ListPeople returns one page of the actor's org, without what only admins may see of a user.
func (s *Server) ListPeople(ctx context.Context, req api.ListPeopleRequestObject) (api.ListPeopleResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.users().List(ctx, actorFrom(ctx).OrgID, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(u users.User) string { return u.ID.String() })
	items := make([]api.Person, len(found))
	for i, u := range found {
		items[i] = api.Person{Id: u.ID, Name: u.Name, Active: u.Active, Roles: convert[api.Role](u.Roles)}
	}
	return api.ListPeople200JSONResponse{Items: items, NextCursor: next}, nil
}

// CreateUser adds a user to the actor's org.
func (s *Server) CreateUser(ctx context.Context, req api.CreateUserRequestObject) (api.CreateUserResponseObject, error) {
	n := users.New{Name: req.Body.Name, Email: req.Body.Email, Roles: req.Body.Roles}
	if req.Body.Permissions != nil {
		n.Permissions = *req.Body.Permissions
	}
	user, err := s.users().Create(ctx, actorFrom(ctx), n)
	if err != nil {
		return nil, userProblem(err)
	}
	return api.CreateUser201JSONResponse(apiUser(user)), nil
}

// UpdateUser edits, deactivates or reactivates a user in the actor's org.
func (s *Server) UpdateUser(ctx context.Context, req api.UpdateUserRequestObject) (api.UpdateUserResponseObject, error) {
	user, err := s.users().Update(ctx, actorFrom(ctx), req.UserId, users.Changes{
		Name: req.Body.Name, Email: req.Body.Email, Active: req.Body.Active,
		Roles: req.Body.Roles, Permissions: req.Body.Permissions,
	})
	if err != nil {
		return nil, userProblem(err)
	}
	return api.UpdateUser200JSONResponse(apiUser(user)), nil
}

func (s *Server) users() users.Store { return users.Store{Pool: s.Pool, Clock: s.Clock} }

func apiUser(u users.User) api.User {
	return api.User{
		Id: u.ID, Name: u.Name, Email: u.Email, Active: u.Active,
		Roles: convert[api.Role](u.Roles), Permissions: convert[api.Permission](u.Permissions),
	}
}

func convert[T ~string](values []string) []T {
	out := make([]T, len(values))
	for i, v := range values {
		out[i] = T(v)
	}
	return out
}

func invalid(detail string) error {
	return &problemError{status: http.StatusBadRequest, code: "bad_request", title: "Bad request", detail: detail}
}

// userProblem turns the errors that a client can act on into problems.
func userProblem(err error) error {
	if e, ok := errors.AsType[users.InvalidError](err); ok {
		return invalid(e.Error())
	}
	switch {
	case errors.Is(err, users.ErrNotFound):
		return &problemError{status: http.StatusNotFound, code: "not_found", title: "Not found"}
	case errors.Is(err, users.ErrEmailTaken):
		return &problemError{status: http.StatusConflict, code: "email_taken", title: "Email address in use", detail: err.Error()}
	case errors.Is(err, users.ErrEmergency):
		return &problemError{status: http.StatusConflict, code: "emergency_admin", title: "Emergency admin", detail: err.Error()}
	case errors.Is(err, users.ErrLastAdmin):
		return &problemError{status: http.StatusConflict, code: "last_admin", title: "Last admin", detail: err.Error()}
	}
	return err
}

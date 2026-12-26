// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

const (
	defaultLimit = 50
	maxLimit     = 200
)

// ListUsers returns one page of the actor's org. The cursor is the last user's ID.
func (s *Server) ListUsers(ctx context.Context, req api.ListUsersRequestObject) (api.ListUsersResponseObject, error) {
	actor, err := admin(ctx)
	if err != nil {
		return nil, err
	}
	limit := defaultLimit
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	if limit < 1 || limit > maxLimit {
		return nil, invalid("limit must be from 1 to 200")
	}
	var after uuid.UUID
	if req.Params.Cursor != nil {
		if after, err = uuid.Parse(*req.Params.Cursor); err != nil {
			return nil, invalid("cursor must be the next_cursor of an earlier page")
		}
	}

	// One more than asked for shows whether another page follows.
	found, err := s.users().List(ctx, actor.OrgID, after, int32(limit)+1) //nolint:gosec // checked above
	if err != nil {
		return nil, err
	}
	page := api.ListUsers200JSONResponse{}
	if len(found) > limit {
		found = found[:limit]
		next := found[limit-1].ID.String()
		page.NextCursor = &next
	}
	page.Items = make([]api.User, len(found))
	for i, u := range found {
		page.Items[i] = apiUser(u)
	}
	return page, nil
}

// CreateUser adds a user to the actor's org.
func (s *Server) CreateUser(ctx context.Context, req api.CreateUserRequestObject) (api.CreateUserResponseObject, error) {
	actor, err := admin(ctx)
	if err != nil {
		return nil, err
	}
	n := users.New{Name: req.Body.Name, Email: req.Body.Email, Roles: req.Body.Roles}
	if req.Body.Permissions != nil {
		n.Permissions = *req.Body.Permissions
	}
	user, err := s.users().Create(ctx, actor, n)
	if err != nil {
		return nil, userProblem(err)
	}
	return api.CreateUser201JSONResponse(apiUser(user)), nil
}

// UpdateUser edits, deactivates or reactivates a user in the actor's org.
func (s *Server) UpdateUser(ctx context.Context, req api.UpdateUserRequestObject) (api.UpdateUserResponseObject, error) {
	actor, err := admin(ctx)
	if err != nil {
		return nil, err
	}
	user, err := s.users().Update(ctx, actor, req.UserId, users.Changes{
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
	case errors.Is(err, users.ErrLastAdmin):
		return &problemError{status: http.StatusConflict, code: "last_admin", title: "Last admin", detail: err.Error()}
	}
	return err
}

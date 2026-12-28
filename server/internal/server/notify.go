// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/notify"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/webhooks"
)

// GetUserAlerts returns which emails a user in the actor's org gets.
func (s *Server) GetUserAlerts(ctx context.Context, req api.GetUserAlertsRequestObject) (api.GetUserAlertsResponseObject, error) {
	sites, err := s.alerts().Get(ctx, actorFrom(ctx), req.UserId)
	if err != nil {
		return nil, userProblem(err)
	}
	return api.GetUserAlerts200JSONResponse{Sites: sites, EmailConfigured: s.Email}, nil
}

// SetUserAlerts replaces which emails a user in the actor's org gets.
func (s *Server) SetUserAlerts(ctx context.Context, req api.SetUserAlertsRequestObject) (api.SetUserAlertsResponseObject, error) {
	sites, err := s.alerts().Set(ctx, actorFrom(ctx), req.UserId, req.Body.Sites)
	if err != nil {
		return nil, userProblem(err)
	}
	return api.SetUserAlerts200JSONResponse{Sites: sites, EmailConfigured: s.Email}, nil
}

// ListWebhooks returns one page of the actor's org. The cursor is the last webhook's ID.
func (s *Server) ListWebhooks(ctx context.Context, req api.ListWebhooksRequestObject) (api.ListWebhooksResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.webhooks().List(ctx, actorFrom(ctx).OrgID, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(w webhooks.Webhook) string { return w.ID.String() })
	return api.ListWebhooks200JSONResponse{Items: each(found, apiWebhook), NextCursor: next}, nil
}

// CreateWebhook adds a webhook to the actor's org.
func (s *Server) CreateWebhook(ctx context.Context, req api.CreateWebhookRequestObject) (api.CreateWebhookResponseObject, error) {
	added, secret, err := s.webhooks().Create(ctx, actorFrom(ctx), req.Body.Url, req.Body.EventTypes)
	if err != nil {
		return nil, webhookProblem(err)
	}
	return api.CreateWebhook201JSONResponse{Webhook: apiWebhook(added), Secret: secret}, nil
}

// UpdateWebhook edits a webhook in the actor's org.
func (s *Server) UpdateWebhook(ctx context.Context, req api.UpdateWebhookRequestObject) (api.UpdateWebhookResponseObject, error) {
	saved, err := s.webhooks().Update(ctx, actorFrom(ctx), req.WebhookId, webhooks.Changes{URL: req.Body.Url, EventTypes: req.Body.EventTypes})
	if err != nil {
		return nil, webhookProblem(err)
	}
	return api.UpdateWebhook200JSONResponse(apiWebhook(saved)), nil
}

// DeleteWebhook removes a webhook from the actor's org.
func (s *Server) DeleteWebhook(ctx context.Context, req api.DeleteWebhookRequestObject) (api.DeleteWebhookResponseObject, error) {
	if err := s.webhooks().Delete(ctx, actorFrom(ctx), req.WebhookId); err != nil {
		return nil, webhookProblem(err)
	}
	return api.DeleteWebhook204Response{}, nil
}

// ListWebhookDeliveries returns one page of what a webhook got, the latest first. The cursor is
// the last delivery's ID.
func (s *Server) ListWebhookDeliveries(ctx context.Context, req api.ListWebhookDeliveriesRequestObject) (api.ListWebhookDeliveriesResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	var before *uuid.UUID
	if req.Params.Cursor != nil {
		before = &page.after
	}
	found, err := s.webhooks().Deliveries(ctx, actorFrom(ctx).OrgID, req.WebhookId, before, page.fetch())
	if err != nil {
		return nil, webhookProblem(err)
	}
	found, next := cut(page, found, func(d webhooks.Delivery) string { return d.ID.String() })
	return api.ListWebhookDeliveries200JSONResponse{Items: each(found, apiWebhookDelivery), NextCursor: next}, nil
}

func (s *Server) alerts() notify.Store { return notify.Store{Pool: s.Pool, Clock: s.Clock} }

func (s *Server) webhooks() webhooks.Store {
	return webhooks.Store{Pool: s.Pool, Clock: s.Clock, Network: s.WebhookNetwork}
}

func apiWebhook(w webhooks.Webhook) api.Webhook {
	return api.Webhook{Id: w.ID, Url: w.URL, EventTypes: convert[api.EventType](w.EventTypes), CreatedAt: w.CreatedAt.UTC()}
}

func apiWebhookDelivery(d webhooks.Delivery) api.WebhookDelivery {
	return api.WebhookDelivery{
		Id: d.ID, EventId: d.EventID, EventType: api.EventType(d.EventType), EventAt: d.EventAt.UTC(), Status: api.WebhookDeliveryStatus(d.Status),
		Attempts: each(d.Attempts, func(a webhooks.Attempt) api.WebhookAttempt {
			out := api.WebhookAttempt{Number: int(a.Number), At: a.At.UTC(), Error: (*api.WebhookError)(a.Error)}
			if a.ResponseStatus != nil {
				out.ResponseStatus = new(int(*a.ResponseStatus))
			}
			return out
		}),
	}
}

// webhookProblem turns the errors that a client can act on into problems.
func webhookProblem(err error) error {
	if e, ok := errors.AsType[users.InvalidError](err); ok {
		return invalid(e.Error())
	}
	refused := func(code, title string) error {
		return &problemError{status: http.StatusUnprocessableEntity, code: code, title: title, detail: err.Error()}
	}
	switch {
	case errors.Is(err, webhooks.ErrNotFound):
		return &problemError{status: http.StatusNotFound, code: "not_found", title: "Not found"}
	case errors.Is(err, webhooks.ErrAddressNotAllowed):
		return refused("address_not_allowed", "Address not allowed")
	case errors.Is(err, webhooks.ErrAddressNotFound):
		return refused("address_not_found", "Address not found")
	}
	return err
}

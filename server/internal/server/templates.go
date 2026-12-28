// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/starters"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/templates"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// ListTemplateDrafts returns one page of the actor's org. The cursor is the last draft's ID.
func (s *Server) ListTemplateDrafts(ctx context.Context, req api.ListTemplateDraftsRequestObject) (api.ListTemplateDraftsResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	filter, err := templateFilter(req.Params.VehicleTypeId, req.Params.InspectionType)
	if err != nil {
		return nil, err
	}
	found, err := s.templates().ListDrafts(ctx, actorFrom(ctx).OrgID, filter, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(d templates.Draft) string { return d.ID.String() })
	return api.ListTemplateDrafts200JSONResponse{NextCursor: next, Items: each(found, apiTemplateDraftSummary)}, nil
}

// CreateTemplateDraft starts a draft in the actor's org.
func (s *Server) CreateTemplateDraft(ctx context.Context, req api.CreateTemplateDraftRequestObject) (api.CreateTemplateDraftResponseObject, error) {
	d, err := s.templates().CreateDraft(ctx, actorFrom(ctx), req.Body.VehicleTypeId, req.Body.InspectionType, req.Body.FromVersionId)
	if err != nil {
		return nil, templateProblem(err)
	}
	return api.CreateTemplateDraft201JSONResponse(apiTemplateDraft(d)), nil
}

// GetTemplateDraft returns one draft of the actor's org.
func (s *Server) GetTemplateDraft(ctx context.Context, req api.GetTemplateDraftRequestObject) (api.GetTemplateDraftResponseObject, error) {
	d, err := s.templates().GetDraft(ctx, actorFrom(ctx).OrgID, req.TemplateDraftId)
	if err != nil {
		return nil, templateProblem(err)
	}
	return api.GetTemplateDraft200JSONResponse(apiTemplateDraft(d)), nil
}

// SaveTemplateDraft replaces the content of a draft in the actor's org.
func (s *Server) SaveTemplateDraft(ctx context.Context, req api.SaveTemplateDraftRequestObject) (api.SaveTemplateDraftResponseObject, error) {
	content, err := templateContent(*req.Body)
	if err != nil {
		return nil, err
	}
	d, err := s.templates().SaveDraft(ctx, actorFrom(ctx), req.TemplateDraftId, req.Body.Revision, content)
	if err != nil {
		return nil, templateProblem(err)
	}
	return api.SaveTemplateDraft200JSONResponse(apiTemplateDraft(d)), nil
}

// GetTemplateDraftCoverage checks a draft of the actor's org for required items.
func (s *Server) GetTemplateDraftCoverage(ctx context.Context, req api.GetTemplateDraftCoverageRequestObject) (api.GetTemplateDraftCoverageResponseObject, error) {
	coverage, err := s.templates().CheckDraft(ctx, actorFrom(ctx).OrgID, req.TemplateDraftId)
	if err != nil {
		return nil, templateProblem(err)
	}
	return api.GetTemplateDraftCoverage200JSONResponse{
		Checked: coverage.Checked, UncoveredItems: append([]api.FmcsaItem{}, coverage.Uncovered...),
	}, nil
}

// PublishTemplateDraft turns a draft in the actor's org into a version.
func (s *Server) PublishTemplateDraft(ctx context.Context, req api.PublishTemplateDraftRequestObject) (api.PublishTemplateDraftResponseObject, error) {
	v, err := s.templates().Publish(ctx, actorFrom(ctx), req.TemplateDraftId, req.Body.Revision, orNone(req.Body.ConfirmedUncoveredItems))
	if items, ok := errors.AsType[templates.UncoveredError](err); ok {
		detail := "Nothing was published. Cover the items listed in uncovered_items, mark them as not applicable, or confirm them."
		return api.PublishTemplateDraft422ApplicationProblemPlusJSONResponse{
			Status: http.StatusUnprocessableEntity, Code: "items_uncovered", Title: "Required items are not covered",
			Detail: &detail, UncoveredItems: items,
		}, nil
	}
	if err != nil {
		return nil, templateProblem(err)
	}
	return api.PublishTemplateDraft201JSONResponse(apiTemplateVersion(v)), nil
}

// ImportStarterTemplates adds the drafts of a starter to the actor's org.
func (s *Server) ImportStarterTemplates(ctx context.Context, req api.ImportStarterTemplatesRequestObject) (api.ImportStarterTemplatesResponseObject, error) {
	if !req.Body.Starter.Valid() {
		return nil, invalid("there is no starter with this name")
	}
	kind, drafts, err := starters.New(s.Pool, s.Clock).Import(ctx, actorFrom(ctx), req.Body.Starter)
	if err != nil {
		return nil, err
	}
	return api.ImportStarterTemplates200JSONResponse{VehicleType: apiVehicleType(kind), Drafts: each(drafts, apiTemplateDraftSummary)}, nil
}

// ListTemplateVersions returns one page of the actor's org. The cursor is the last
// version's ID.
func (s *Server) ListTemplateVersions(ctx context.Context, req api.ListTemplateVersionsRequestObject) (api.ListTemplateVersionsResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	filter, err := templateFilter(req.Params.VehicleTypeId, req.Params.InspectionType)
	if err != nil {
		return nil, err
	}
	found, err := s.templates().ListVersions(ctx, actorFrom(ctx).OrgID, filter, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(v templates.Version) string { return v.ID.String() })
	return api.ListTemplateVersions200JSONResponse{NextCursor: next, Items: each(found, func(v templates.Version) api.TemplateVersionSummary {
		return api.TemplateVersionSummary{
			Id: v.ID, VehicleTypeId: v.TypeID, InspectionType: v.InspectionType,
			Number: int(v.Number), RuleSet: v.RuleSet, PublishedAt: v.PublishedAt.UTC(),
		}
	})}, nil
}

// GetTemplateVersion returns one version of the actor's org.
func (s *Server) GetTemplateVersion(ctx context.Context, req api.GetTemplateVersionRequestObject) (api.GetTemplateVersionResponseObject, error) {
	v, err := s.templates().GetVersion(ctx, actorFrom(ctx).OrgID, req.TemplateVersionId)
	if err != nil {
		return nil, templateProblem(err)
	}
	return api.GetTemplateVersion200JSONResponse(apiTemplateVersion(v)), nil
}

func (s *Server) templates() templates.Store { return templates.Store{Pool: s.Pool, Clock: s.Clock} }

func templateFilter(typeID *uuid.UUID, inspection *api.InspectionType) (templates.Filter, error) {
	if inspection != nil && !inspection.Valid() {
		return templates.Filter{}, invalid("there is no inspection type with this name")
	}
	return templates.Filter{TypeID: typeID, InspectionType: inspection}, nil
}

// templateContent fills in the defaults. A list that is missing is a mistake, not a wish to
// remove everything in it.
func templateContent(body api.TemplateDraftContent) (templates.Content, error) {
	if body.Zones == nil {
		return templates.Content{}, invalid("zones is missing")
	}
	c := templates.Content{Zones: make([]templates.Zone, len(body.Zones))}
	for i, z := range body.Zones {
		if z.Components == nil {
			return templates.Content{}, invalid("a zone has no list of components")
		}
		c.Zones[i] = templates.Zone{
			ID: orNewID(z.Id), Name: z.Name, RequiresScan: z.RequiresScan == nil || *z.RequiresScan,
			Components: each(z.Components, func(input api.TemplateComponentInput) templates.Component {
				return templates.Component{
					ID: orNewID(input.Id), Name: input.Name, Instructions: orEmpty(input.Instructions),
					AllowedAnswers:   texts(input.AllowedAnswers),
					DefectNeedsPhoto: input.DefectNeedsPhoto != nil && *input.DefectNeedsPhoto,
					DefaultSeverity:  input.DefaultSeverity,
					FMCSAItems:       texts(orNone(input.FmcsaItems)),
				}
			}),
		}
	}
	for _, n := range orNone(body.NotApplicableItems) {
		c.NotApplicable = append(c.NotApplicable, templates.NotApplicable(n))
	}
	return c, nil
}

func apiTemplateDraftSummary(d templates.Draft) api.TemplateDraftSummary {
	return api.TemplateDraftSummary{
		Id: d.ID, VehicleTypeId: d.TypeID, InspectionType: d.InspectionType, Revision: int(d.Revision), UpdatedAt: d.UpdatedAt.UTC(),
	}
}

func apiTemplateDraft(d templates.Draft) api.TemplateDraft {
	return api.TemplateDraft{
		Id: d.ID, VehicleTypeId: d.TypeID, InspectionType: d.InspectionType, Revision: int(d.Revision), UpdatedAt: d.UpdatedAt.UTC(),
		Zones: each(d.Content.Zones, apiTemplateZone), NotApplicableItems: apiNotApplicable(d.Content.NotApplicable),
	}
}

func apiTemplateVersion(v templates.Version) api.TemplateVersion {
	return api.TemplateVersion{
		Id: v.ID, VehicleTypeId: v.TypeID, InspectionType: v.InspectionType,
		Number: int(v.Number), RuleSet: v.RuleSet, PublishedAt: v.PublishedAt.UTC(),
		Zones: each(v.Content.Zones, apiTemplateZone), NotApplicableItems: apiNotApplicable(v.Content.NotApplicable),
	}
}

func apiTemplateZone(z templates.Zone) api.TemplateZone {
	return api.TemplateZone{
		Id: z.ID, Name: z.Name, RequiresScan: z.RequiresScan,
		Components: each(z.Components, func(c templates.Component) api.TemplateComponent {
			out := api.TemplateComponent{
				Id: c.ID, Name: c.Name, Instructions: c.Instructions, AllowedAnswers: convert[api.AnswerResult](c.AllowedAnswers),
				DefectNeedsPhoto: c.DefectNeedsPhoto, DefaultSeverity: c.DefaultSeverity,
			}
			if len(c.FMCSAItems) > 0 {
				items := convert[api.FmcsaItem](c.FMCSAItems)
				out.FmcsaItems = &items
			}
			return out
		}),
	}
}

func apiNotApplicable(items []templates.NotApplicable) *api.NotApplicableItems {
	if len(items) == 0 {
		return nil
	}
	out := each(items, func(n templates.NotApplicable) api.NotApplicableItem { return api.NotApplicableItem(n) })
	return &out
}

func texts[T ~string](values []T) []string {
	return each(values, func(v T) string { return string(v) })
}

func orNone[T any](values *[]T) []T {
	if values == nil {
		return nil
	}
	return *values
}

// orNewID returns the zero ID, which means a new record, if there is none.
func orNewID(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

// templateProblem turns the errors that a client can act on into problems.
func templateProblem(err error) error {
	if e, ok := errors.AsType[users.InvalidError](err); ok {
		return invalid(e.Error())
	}
	conflict := func(code, title string) error {
		return &problemError{status: http.StatusConflict, code: code, title: title, detail: err.Error()}
	}
	switch {
	case errors.Is(err, templates.ErrNotFound):
		return &problemError{status: http.StatusNotFound, code: "not_found", title: "Not found"}
	case errors.Is(err, templates.ErrDraftExists):
		return conflict("draft_exists", "Draft exists")
	case errors.Is(err, templates.ErrDraftChanged):
		return conflict("draft_changed", "Draft changed")
	case errors.Is(err, templates.ErrDraftIncomplete):
		return conflict("draft_incomplete", "Draft incomplete")
	case errors.Is(err, templates.ErrInspectionNotUsed):
		return conflict("inspection_type_not_used", "Inspection type not used")
	}
	return err
}

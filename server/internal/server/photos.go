// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// GetPhoto returns a photo of the actor's org.
func (s *Server) GetPhoto(ctx context.Context, req api.GetPhotoRequestObject) (api.GetPhotoResponseObject, error) {
	content, err := s.photos().Get(ctx, actorFrom(ctx).OrgID, req.PhotoId)
	if err != nil {
		return nil, photoProblem(err)
	}
	return api.GetPhoto200ImagejpegResponse{Body: bytes.NewReader(content), ContentLength: int64(len(content))}, nil
}

// UploadPhoto saves a photo in the actor's org.
func (s *Server) UploadPhoto(ctx context.Context, req api.UploadPhotoRequestObject) (api.UploadPhotoResponseObject, error) {
	if err := s.photos().Save(ctx, actorFrom(ctx), req.PhotoId, req.Params.Sha256, req.Body); err != nil {
		return nil, photoProblem(err)
	}
	return api.UploadPhoto204Response{}, nil
}

func (s *Server) photos() photos.Store {
	return photos.Store{Pool: s.Pool, Clock: s.Clock, Storage: s.Photos}
}

// photoProblem turns the errors that a client can act on into problems.
func photoProblem(err error) error {
	if e, ok := errors.AsType[users.InvalidError](err); ok {
		return invalid(e.Error())
	}
	problem := func(status int, code, title string) error {
		return &problemError{status: status, code: code, title: title, detail: err.Error()}
	}
	switch {
	case errors.Is(err, photos.ErrNotFound):
		return problem(http.StatusNotFound, "not_found", "Not found")
	case errors.Is(err, photos.ErrHashMismatch):
		return problem(http.StatusBadRequest, "hash_mismatch", "Photo arrived damaged")
	case errors.Is(err, photos.ErrNotPhoto):
		return problem(http.StatusUnprocessableEntity, "not_a_photo", "Not a photo")
	case errors.Is(err, photos.ErrTooLarge):
		return problem(http.StatusRequestEntityTooLarge, "photo_too_large", "Photo is too large")
	case errors.Is(err, photos.ErrDiffers):
		return problem(http.StatusConflict, "photo_differs", "ID already in use")
	}
	return err
}

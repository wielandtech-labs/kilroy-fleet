// SPDX-License-Identifier: AGPL-3.0-or-later

// Package storage keeps the content of photos, either in a folder or in a bucket of an
// S3-compatible service.
package storage

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

// ErrNotFound means that the storage has no such content.
var ErrNotFound = errors.New("no such content in the photo storage")

// Key names the content of one photo.
type Key struct{ OrgID, ObjectID uuid.UUID }

func (k Key) name() string { return k.OrgID.String() + "/" + k.ObjectID.String() + ".jpg" }

// Storage keeps content that never changes. It is safe for concurrent use.
type Storage interface {
	// Put saves content. Once it returns nil, the content is all there, even after a crash.
	// Saving the same content under the same key again is fine.
	Put(ctx context.Context, key Key, content []byte) error
	// Get returns ErrNotFound if there is nothing under the key.
	Get(ctx context.Context, key Key) ([]byte, error)
	// Delete does nothing if there is nothing under the key.
	Delete(ctx context.Context, key Key) error
	// Check returns an error if the storage cannot be used now.
	Check(ctx context.Context) error
}

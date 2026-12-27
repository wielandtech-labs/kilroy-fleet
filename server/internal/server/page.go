// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import "github.com/google/uuid"

const (
	defaultLimit = 50
	maxLimit     = 200
)

// page is a client's place in a list that is sorted by ID.
type page struct {
	limit int32
	after uuid.UUID
}

func readPage(limit *int, cursor *string) (page, error) {
	p := page{limit: defaultLimit}
	if limit != nil {
		if *limit < 1 || *limit > maxLimit {
			return page{}, invalid("limit must be from 1 to 200")
		}
		p.limit = int32(*limit) //nolint:gosec // checked above
	}
	if cursor != nil {
		var err error
		if p.after, err = uuid.Parse(*cursor); err != nil {
			return page{}, invalid("cursor must be the next_cursor of an earlier page")
		}
	}
	return p, nil
}

// fetch is how many rows to read. One more than asked for shows whether another page
// follows.
func (p page) fetch() int32 { return p.limit + 1 }

// cut drops the extra row and returns the next cursor, or nil on the last page.
func cut[T any](p page, found []T, id func(T) string) ([]T, *string) {
	if len(found) <= int(p.limit) {
		return found, nil
	}
	found = found[:p.limit]
	next := id(found[p.limit-1])
	return found, &next
}

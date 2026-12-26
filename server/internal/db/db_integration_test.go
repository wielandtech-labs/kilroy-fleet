// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package db_test

import (
	"testing"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
)

func TestPing(t *testing.T) {
	got, err := db.New(testdb.New(t)).Ping(t.Context())
	if err != nil {
		t.Fatalf("ping: %v", err)
	}
	if got != 1 {
		t.Errorf("Ping() = %d, want 1", got)
	}
}

// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package db_test

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
)

func TestPing(t *testing.T) {
	ctx := t.Context()
	container, err := postgres.Run(ctx, "postgres:18-alpine", postgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, container)
	if err != nil {
		t.Fatalf("start Postgres: %v", err)
	}
	url, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("connection string: %v", err)
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })

	got, err := db.New(conn).Ping(ctx)
	if err != nil {
		t.Fatalf("ping: %v", err)
	}
	if got != 1 {
		t.Errorf("Ping() = %d, want 1", got)
	}
}

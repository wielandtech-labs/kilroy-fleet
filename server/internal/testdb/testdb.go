// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

// Package testdb gives each integration test its own Postgres database.
package testdb

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/migrate"
)

// Image is the Postgres version to test against.
const Image = "postgres:18-alpine"

const template = "migrated"

// All tests in one package share a container. Testcontainers removes it when the test
// process ends.
var (
	start  = sync.OnceValues(startPostgres)
	number atomic.Int64
)

// New returns a connection pool for a new database with every migration applied. The
// pool works as the application role, as the server does. The database is dropped when
// the test ends, so tests can run in parallel.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return AsApp(t, create(t, template))
}

// Copy returns a pool like that of New, for a copy of the pool's database. Close that pool first,
// because Postgres copies a database only while nothing is connected to it.
func Copy(t testing.TB, pool *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	return AsApp(t, create(t, pool.Config().ConnConfig.Database))
}

// AsApp returns another pool for the same database that works as the application role.
func AsApp(t testing.TB, pool *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	cfg := pool.Config()
	db.UseAppRole(cfg)
	app, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(app.Close)
	return app
}

// NewEmpty returns a pool for a new database without any migrations. It works as the
// database's owner, as `kilroy migrate` does.
func NewEmpty(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return create(t, "template0")
}

// URL returns the address of the pool's database, for connecting as its owner.
func URL(pool *pgxpool.Pool) string {
	c := pool.Config().ConnConfig
	return fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable", c.User, c.Password, c.Host, c.Port, c.Database)
}

func create(t testing.TB, from string) *pgxpool.Pool {
	t.Helper()
	admin, err := start()
	if err != nil {
		t.Fatalf("start Postgres: %v", err)
	}
	name := fmt.Sprintf("test_%d", number.Add(1))
	if _, err := admin.Exec(t.Context(), "CREATE DATABASE "+name+" TEMPLATE "+from); err != nil {
		t.Fatalf("create database: %v", err)
	}
	pool, err := connect(t.Context(), admin, name)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		// The test's own context is already cancelled here.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop database: %v", err)
		}
	})
	return pool
}

func connect(ctx context.Context, admin *pgxpool.Pool, name string) (*pgxpool.Pool, error) {
	cfg := admin.Config()
	cfg.ConnConfig.Database = name
	return pgxpool.NewWithConfig(ctx, cfg)
}

func startPostgres() (*pgxpool.Pool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx, Image, postgres.BasicWaitStrategies())
	if err != nil {
		return nil, err
	}
	url, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return nil, err
	}
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{template}.Sanitize()); err != nil {
		return nil, err
	}
	// Copying a migrated database is much faster than migrating each new one. Postgres
	// copies a database only while nothing is connected to it.
	pool, err := connect(ctx, admin, template)
	if err != nil {
		return nil, err
	}
	defer pool.Close()
	return admin, migrate.Up(ctx, pool, slog.New(slog.DiscardHandler))
}

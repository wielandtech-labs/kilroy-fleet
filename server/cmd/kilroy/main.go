// SPDX-License-Identifier: AGPL-3.0-or-later

// Command kilroy is the Kilroy Fleet server.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/config"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/jobs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/logs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/migrate"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/server"
)

// version is set by release builds with -ldflags "-X main.version=1.2.3".
var version = "0.0.0-dev"

const usage = `usage: kilroy COMMAND

  serve    run the server
  migrate  update the database, then exit
`

var errUsage = errors.New("unknown command")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second signal ends the process at once

	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout)
	if errors.Is(err, errUsage) {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "kilroy: %v\n", err)
		os.Exit(1)
	}
}

// run writes its logs to out.
func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	if len(args) != 1 || (args[0] != "serve" && args[0] != "migrate") {
		return errUsage
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("invalid settings:\n%w", err)
	}
	logger := logs.New(out, cfg.LogLevel)
	pool, err := pgxpool.NewWithConfig(ctx, cfg.Database)
	if err != nil {
		return fmt.Errorf("set up the database pool: %w", err)
	}
	defer pool.Close()

	if args[0] == "migrate" {
		if err := migrate.Up(ctx, pool, logger); err != nil {
			return err
		}
		logger.InfoContext(ctx, "database is up to date")
		return nil
	}

	client, err := jobs.New(pool, logger)
	if err != nil {
		return err
	}
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.ListenAddr)
	if err != nil {
		return err
	}
	srv := &server.Server{Pool: pool, Jobs: client, Logger: logger, Clock: clock.System{}, Version: version}
	return srv.Run(ctx, listener)
}

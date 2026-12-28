// SPDX-License-Identifier: AGPL-3.0-or-later

// Command kilroy is the Kilroy Fleet server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/auth"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/config"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/dashboard"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/jobs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/logs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/migrate"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/server"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// version is set by release builds with -ldflags "-X main.version=1.2.3".
var version = "0.0.0-dev"

const usage = `usage: kilroy COMMAND

  serve         run the server
  migrate       update the database, then exit
  admin create  add the first organization and its first admin, then print a link
                for choosing the admin's password
                  --org NAME --name NAME --email ADDRESS
  admin reset-link
                print a new link for choosing a user's password
                  --email ADDRESS
`

var errUsage = errors.New("invalid command")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second signal ends the process at once

	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout)
	if errors.Is(err, errUsage) {
		fmt.Fprintf(os.Stderr, "kilroy: %v\n%s", err, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "kilroy: %v\n", err)
		os.Exit(1)
	}
}

// run writes its logs, and any reset link it makes, to out.
func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	command, admin, err := parse(args)
	if err != nil {
		return err
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("invalid settings:\n%w", err)
	}
	logger := logs.New(out, cfg.LogLevel)
	if command != "migrate" { // which needs the full rights of the database's owner
		db.UseAppRole(cfg.Database)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg.Database)
	if err != nil {
		return fmt.Errorf("set up the database pool: %w", err)
	}
	defer pool.Close()

	switch command {
	case "migrate":
		if err := migrate.Up(ctx, pool, logger); err != nil {
			return err
		}
		logger.InfoContext(ctx, "database is up to date")
		return nil
	case "admin create", "admin reset-link":
		if pending, err := migrate.Pending(ctx, pool); pending || db.IsRoleMissing(err) {
			return errors.New("the database is not up to date; run `kilroy migrate` first")
		} else if err != nil {
			return err
		}
		if command == "admin create" {
			store := users.Store{Pool: pool, Clock: clock.System{}}
			orgID, user, err := store.CreateFirst(ctx, admin.org, users.New{Name: admin.name, Email: admin.email})
			if err != nil {
				return err
			}
			logger.InfoContext(ctx, "created the organization and its admin", "org_id", orgID, "user_id", user.ID)
		}
		store := auth.Store{Pool: pool, Clock: clock.System{}, Logger: logger}
		link, err := store.IssueResetByEmail(ctx, admin.email, cfg.PublicURL)
		if err != nil {
			return err
		}
		// Not through the logger, because the link is a secret for the person at the terminal.
		_, err = fmt.Fprintf(out, "Open this link to choose a password. It works once, until %s:\n%s\n",
			link.ExpiresAt.Format("2006-01-02 15:04 MST"), link.URL)
		return err
	default:
		return serve(ctx, cfg, pool, logger)
	}
}

func serve(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, logger *slog.Logger) error {
	client, err := jobs.New(pool, logger)
	if err != nil {
		return err
	}
	pages, err := dashboard.Handler(dashboard.Files())
	if err != nil {
		return err
	}
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.ListenAddr)
	if err != nil {
		return err
	}
	srv := &server.Server{
		Pool: pool, Jobs: client, Logger: logger, Clock: clock.System{}, Version: version,
		PublicURL: cfg.PublicURL, TrustedProxies: cfg.TrustedProxies, Dashboard: pages,
	}
	return srv.Run(ctx, listener)
}

// adminFlags holds the flags of the `kilroy admin` commands.
type adminFlags struct{ org, name, email string }

// parse returns the command's full name. Its errors wrap errUsage.
func parse(args []string) (command string, admin adminFlags, err error) {
	if len(args) == 1 && (args[0] == "serve" || args[0] == "migrate") {
		return args[0], admin, nil
	}
	if len(args) < 2 || args[0] != "admin" || args[1] != "create" && args[1] != "reset-link" {
		return "", admin, errUsage
	}
	command = "admin " + args[1]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard) // main prints the usage
	flags.StringVar(&admin.email, "email", "", "")
	if command == "admin create" {
		flags.StringVar(&admin.org, "org", "", "")
		flags.StringVar(&admin.name, "name", "", "")
	}
	if err := flags.Parse(args[2:]); err != nil {
		return "", admin, fmt.Errorf("%w: %w", errUsage, err)
	}
	if command == "admin create" && (admin.org == "" || admin.name == "") || admin.email == "" || flags.NArg() > 0 {
		return "", admin, fmt.Errorf("%w: %s needs every option listed below", errUsage, command)
	}
	return command, admin, nil
}

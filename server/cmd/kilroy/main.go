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
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/auth"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/backup"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/config"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/dashboard"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/exports"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/inspections"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/jobs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/logs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/metrics"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/migrate"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/notify"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos/storage"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/retention"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/schedules"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/server"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/starters"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/verdict"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/webhooks"
)

// version is set by release builds with -ldflags "-X main.version=1.2.3".
var version = "0.0.0-dev"

const usage = `usage: kilroy COMMAND

  serve         run the server
  migrate       update the database, then exit
  admin create  add the first organization, its first admin, and draft templates
                for common vehicle types, then print a link for choosing the
                admin's password
                  --org NAME --name NAME --email ADDRESS
  admin reset-link
                print a new link for choosing a user's password
                  --email ADDRESS
  verdicts recompute
                judge all scans again and print each verdict that would change;
                nothing is saved without the option
                  --save
  backup        copy the database and all photos to a new file, or to standard
                output if FILE is -; the server can keep running
                  --file FILE
                  --include-tag-keys  add the master keys for tags too
  backup confirm
                note that a backup from standard output was saved, so that
                nobody is warned that there is none
  restore       fill an empty database and the photo storage from a backup, or
                from standard input if FILE is -
                  --file FILE
`

var errUsage = errors.New("invalid command")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second signal ends the process at once

	out := os.Stdout
	if len(os.Args) > 1 && os.Args[1] == "backup" {
		out = os.Stderr // standard output can be the backup itself
	}
	err := run(ctx, os.Args[1:], os.Getenv, out)
	if errors.Is(err, errUsage) {
		fmt.Fprintf(os.Stderr, "kilroy: %v\n%s", err, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "kilroy: %v\n", err)
		if errors.Is(err, backup.ErrPhotosLost) {
			os.Exit(3) // the backup is good, which deploy/backup.sh has to know
		}
		os.Exit(1)
	}
}

// run writes its logs, and any reset link it makes, to out.
func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	command, opts, err := parse(args)
	if err != nil {
		return err
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("invalid settings:\n%w", err)
	}
	logger := logs.New(out, cfg.LogLevel)
	switch command {
	case "migrate", "backup", "restore": // which need the full rights of the database's owner
	default:
		db.UseAppRole(cfg.Database)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg.Database)
	if err != nil {
		return fmt.Errorf("set up the database pool: %w", err)
	}
	defer pool.Close()

	switch command {
	case "restore":
		return restoreBackup(ctx, cfg, pool, logger, opts.file, out)
	case "migrate":
		if err := migrate.Up(ctx, pool, logger); err != nil {
			return err
		}
		logger.InfoContext(ctx, "database is up to date")
		return nil
	case "admin create", "admin reset-link", "verdicts recompute", "backup", "backup confirm":
		if pending, err := migrate.Pending(ctx, pool); pending || db.IsRoleMissing(err) {
			return errors.New("the database is not up to date; run `kilroy migrate` first")
		} else if err != nil {
			return err
		}
		if command == "backup" {
			return writeBackup(ctx, cfg, pool, logger, opts.file, opts.tagKeys)
		}
		if command == "backup confirm" {
			return backup.Store{Pool: pool, Clock: clock.System{}}.Confirm(ctx)
		}
		if command == "verdicts recompute" {
			return recompute(ctx, cfg, pool, logger, opts.save, out)
		}
		if command == "admin create" {
			store := users.Store{Pool: pool, Clock: clock.System{}}
			orgID, user, err := store.CreateFirst(ctx, opts.org, users.New{Name: opts.name, Email: opts.email}, starters.New(pool, clock.System{}).ImportAll(ctx))
			if err != nil {
				return err
			}
			logger.InfoContext(ctx, "created the organization and its admin", "org_id", orgID, "user_id", user.ID)
		}
		store := auth.Store{Pool: pool, Clock: clock.System{}, Logger: logger}
		link, err := store.IssueResetByEmail(ctx, opts.email, cfg.PublicURL)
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
	content, err := openPhotos(ctx, cfg.Photos, logger)
	if err != nil {
		return err
	}
	folders := map[string]string{"temporary": os.TempDir()} // where a backup needs space too
	if cfg.Photos.Folder != "" {
		folders["photos"] = cfg.Photos.Folder
	}
	numbers := metrics.New(pool, clock.System{}, logger, version, folders)
	expected := schedules.Store{Pool: pool, Clock: clock.System{}}
	pictures := photos.Store{Pool: pool, Clock: clock.System{}, Storage: content}
	network := webhooks.Network{Allowed: cfg.WebhookNetworks}
	client, err := jobs.New(pool, logger,
		jobs.Watch(numbers.Job),
		jobs.Every(24*time.Hour, schedules.Worker{Store: expected, Logger: logger}, schedules.Args{}),
		jobs.Every(time.Minute, schedules.MissedWorker{Store: expected, Logger: logger}, schedules.MissedArgs{}),
		jobs.Every(24*time.Hour, photos.Worker{Store: pictures, Logger: logger}, photos.Args{}),
		jobs.Every(24*time.Hour, retention.Worker{Store: retention.Store{Pool: pool, Clock: clock.System{}, Photos: pictures}, Logger: logger}, retention.Args{}),
		jobs.Work(notify.Dispatcher{Pool: pool, Clock: clock.System{}, Email: cfg.Mailer != nil}),
		jobs.Work(notify.EmailWorker{Pool: pool, Clock: clock.System{}, Logger: logger, Mailer: cfg.Mailer, PublicURL: cfg.PublicURL}),
		jobs.Work(webhooks.Worker{Pool: pool, Clock: clock.System{}, Network: network}),
		jobs.Every(24*time.Hour, notify.Cleaner{Pool: pool, Clock: clock.System{}, Logger: logger}, notify.CleanArgs{}),
		jobs.Work(exports.Worker{Store: exports.Store{Pool: pool, Clock: clock.System{}}}),
		jobs.Every(time.Hour, exports.Cleaner{Store: exports.Store{Pool: pool, Clock: clock.System{}}, Logger: logger}, exports.CleanArgs{}),
	)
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
	var metricsListener net.Listener
	if cfg.MetricsAddr != "" {
		if metricsListener, err = new(net.ListenConfig).Listen(ctx, "tcp", cfg.MetricsAddr); err != nil {
			return err
		}
	}
	srv := &server.Server{
		Pool: pool, Jobs: client, Logger: logger, Clock: clock.System{}, Version: version,
		PublicURL: cfg.PublicURL, TagKeys: cfg.TagKeys, Photos: content, TrustedProxies: cfg.TrustedProxies, Dashboard: pages,
		Email: cfg.Mailer != nil, WebhookNetwork: network, Metrics: numbers, MetricsListener: metricsListener,
		Providers: &auth.Providers{HTTP: webhooks.Network{Allowed: cfg.OIDCNetworks}.Client(true)},
	}
	return srv.Run(ctx, listener)
}

// openPhotos returns the storage that the settings name. A folder that cannot be used is a
// mistake in the settings. A bucket can be out of reach for a while, so the server starts
// anyway: phones keep what they could not send.
func openPhotos(ctx context.Context, cfg config.Photos, logger *slog.Logger) (storage.Storage, error) {
	switch {
	case cfg.Folder != "":
		disk, err := storage.NewDisk(cfg.Folder)
		if err != nil {
			return nil, fmt.Errorf("KILROY_PHOTO_DIR cannot be used: %w", err)
		}
		return disk, disk.Check(ctx)
	case cfg.S3 != nil:
		s3, err := storage.NewS3(*cfg.S3)
		if err != nil {
			return nil, fmt.Errorf("set up the photo bucket: %w", err)
		}
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := s3.Check(checkCtx); err != nil {
			logger.ErrorContext(ctx, "photos cannot be saved now", "error", err)
		}
		return s3, nil
	default:
		return nil, errors.New("set KILROY_PHOTO_DIR to a folder for photos, or KILROY_S3_ENDPOINT and the settings that go with it to a bucket")
	}
}

// recompute prints every change before it saves any. It holds no lock while it prints, because
// the output can be paused.
func recompute(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, logger *slog.Logger, save bool, out io.Writer) error {
	store := inspections.Store{Pool: pool, Clock: clock.System{}, TagKeys: cfg.TagKeys, Logger: logger}
	changes, done, err := store.Recompute(ctx, false)
	if err != nil {
		return err
	}
	for _, c := range changes {
		_, err := fmt.Fprintf(out, "Inspection %s, scan %s: %s, now %s\n", c.InspectionID, c.ScanID, describe(c.Old), describe(c.New))
		if err != nil {
			return err
		}
	}
	if done.Unchecked > 0 {
		_, err = fmt.Fprintf(out, "Scans left as they are, because KILROY_TAG_KEYS lacks the master key of their tag: %d\n", done.Unchecked)
		if err != nil {
			return err
		}
	}
	result := "Nothing to save."
	if done.Changed > 0 {
		result = "Nothing was saved. Add --save to save the new verdicts."
	}
	_, err = fmt.Fprintf(out, "Scans judged: %d. Verdicts that differ: %d.\n", done.Scans-done.Unchecked, done.Changed)
	if err != nil {
		return err
	}
	if done.Changed > 0 && save {
		_, saved, err := store.Recompute(ctx, true)
		if err != nil {
			return err
		}
		result = fmt.Sprintf("New verdicts saved: %d.", saved.Changed)
	}
	_, err = fmt.Fprintln(out, result)
	return err
}

// describe writes a verdict as in "rejected (wrong_zone, replay) [clock_skew]".
func describe(v verdict.Verdict) string {
	text := string(v.Verdict)
	if len(v.Reasons) > 0 {
		text += " (" + strings.Join(v.Reasons, ", ") + ")"
	}
	if len(v.Flags) > 0 {
		text += " [" + strings.Join(v.Flags, ", ") + "]"
	}
	return text
}

// options holds the options of the commands that have any.
type options struct {
	org, name, email string
	save             bool
	file             string
	tagKeys          bool
}

// parse returns the command's full name. Its errors wrap errUsage.
func parse(args []string) (command string, opts options, err error) {
	if len(args) == 1 && (args[0] == "serve" || args[0] == "migrate") {
		return args[0], opts, nil
	}
	if len(args) < 2 {
		return "", opts, errUsage
	}
	command, args = args[0], args[1:]
	if command != "backup" && command != "restore" || args[0] == "confirm" {
		command, args = command+" "+args[0], args[1:]
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard) // main prints the usage
	var required []*string
	text := func(value *string, name string) {
		flags.StringVar(value, name, "", "")
		required = append(required, value)
	}
	switch command {
	case "admin create":
		text(&opts.org, "org")
		text(&opts.name, "name")
		text(&opts.email, "email")
	case "admin reset-link":
		text(&opts.email, "email")
	case "verdicts recompute":
		flags.BoolVar(&opts.save, "save", false, "")
	case "backup confirm":
	case "backup":
		text(&opts.file, "file")
		flags.BoolVar(&opts.tagKeys, "include-tag-keys", false, "")
	case "restore":
		text(&opts.file, "file")
	default:
		return "", opts, errUsage
	}
	if err := flags.Parse(args); err != nil {
		return "", opts, fmt.Errorf("%w: %w", errUsage, err)
	}
	if flags.NArg() > 0 {
		return "", opts, fmt.Errorf("%w: %s takes only the options listed below", errUsage, command)
	}
	if slices.ContainsFunc(required, func(value *string) bool { return *value == "" }) {
		return "", opts, fmt.Errorf("%w: %s needs every option listed below", errUsage, command)
	}
	return command, opts, nil
}

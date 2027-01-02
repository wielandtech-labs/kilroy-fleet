// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/backup"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/config"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
)

// standard is the name of a file that means standard input or output.
const standard = "-"

func writeBackup(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, logger *slog.Logger, name string, withTagKeys bool) (err error) {
	tagKeys := ""
	if withTagKeys {
		if tagKeys = cfg.TagKeys.Reveal(); tagKeys == "" {
			return errors.New("there are no tag keys to include: KILROY_TAG_KEYS and KILROY_TAG_KEYS_FILE are not set")
		}
	}
	content, err := openPhotos(ctx, cfg.Photos, logger)
	if err != nil {
		return err
	}
	store := backup.Store{Pool: pool, Photos: content, Clock: clock.System{}, Logger: logger, Version: version}

	// Photos that were lost earlier are a problem to report, but no reason to go without a backup.
	var lost error
	write := func(to io.Writer) error {
		err := store.Write(ctx, to, tagKeys)
		if errors.Is(err, backup.ErrPhotosLost) {
			lost, err = err, nil
		}
		return err
	}
	if name == standard {
		if info, err := os.Stdout.Stat(); err != nil {
			return err
		} else if info.Mode()&os.ModeCharDevice != 0 {
			return errors.New("the backup would go to a terminal, which damages it: send the output to a file, and use the option -T of `docker compose exec`")
		}
		err = write(os.Stdout)
	} else {
		err = writeNewFile(name, write)
	}
	if err == nil {
		err = store.Audit(ctx, withTagKeys)
	}
	if err == nil && name != standard {
		err = store.Confirm(ctx)
	}
	return errors.Join(err, lost)
}

// writeNewFile gives the file its name once it is complete. It never replaces another file.
func writeNewFile(name string, write func(io.Writer) error) (err error) {
	if _, err := os.Lstat(name); err == nil {
		return fmt.Errorf("%s exists already", name)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Only its owner may read the file, because it holds the records of everyone.
	file, err := os.CreateTemp(filepath.Dir(name), filepath.Base(name)+".*.part")
	if err != nil {
		return err
	}
	defer func() { _ = file.Close(); _ = os.Remove(file.Name()) }()
	if err := errors.Join(write(file), file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), name)
}

func restoreBackup(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, logger *slog.Logger, name string, out io.Writer) error {
	content, err := openPhotos(ctx, cfg.Photos, logger)
	if err != nil {
		return err
	}
	from := os.Stdin
	if name != standard {
		if from, err = os.Open(name); err != nil { //nolint:gosec // the operator chooses the file
			return err
		}
		defer func() { _ = from.Close() }()
	}
	store := backup.Store{Pool: pool, Photos: content, Clock: clock.System{}, Logger: logger, Version: version}
	done, err := store.Restore(ctx, from)
	if err != nil {
		return err
	}
	say := func(format string, args ...any) {
		if err == nil {
			_, err = fmt.Fprintf(out, format+"\n", args...)
		}
	}
	say("Restored the backup of %s, with %d photos.", done.CreatedAt.Format("2006-01-02 15:04 MST"), done.Photos)
	say("Everyone has to sign in again, on phones too.")
	say("Old records are not removed until an admin confirms the retention setting and the legal holds, under Record retention.")
	if done.Lost > 0 {
		say("Photos that were lost before the backup was made: %d.", done.Lost)
	}
	if done.TagKeys {
		say("The backup also holds the master keys for tags, in the entry tag-keys. They were not put anywhere.")
	}
	used, countErr := db.New(pool).CountSecureTags(ctx)
	for _, key := range used {
		if version := uint8(key.KeyVersion); !cfg.TagKeys.Has(version) { //nolint:gosec // the database allows 1 to 255
			say("KILROY_TAG_KEYS lacks version %d, the master key of %d tags. Without it, their codes cannot be checked.", version, key.Tags)
		}
	}
	say("Run `kilroy migrate` before you start the server.")
	return errors.Join(err, countErr)
}

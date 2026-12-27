// SPDX-License-Identifier: AGPL-3.0-or-later

// Package config reads the server's settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/tagcrypto"
)

// Config holds the settings, already checked.
type Config struct {
	Database   *pgxpool.Config
	ListenAddr string
	LogLevel   slog.Level
	TagKeys    tagcrypto.MasterKeys // empty if none are set
}

// Load reads the settings with getenv. Its error names every invalid variable, but
// never repeats the database address, which can hold a password.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{ListenAddr: "127.0.0.1:8080", LogLevel: slog.LevelInfo}
	var problems []error

	if url := getenv("KILROY_DATABASE_URL"); url == "" {
		problems = append(problems, errors.New("KILROY_DATABASE_URL is not set"))
	} else if database, err := pgxpool.ParseConfig(url); err != nil {
		problems = append(problems, errors.New("KILROY_DATABASE_URL is not a valid Postgres address, such as postgres://user:password@host:5432/kilroy"))
	} else {
		cfg.Database = database
	}

	if addr := getenv("KILROY_LISTEN_ADDR"); addr != "" {
		cfg.ListenAddr = addr
		if !validAddr(addr) {
			problems = append(problems, fmt.Errorf("KILROY_LISTEN_ADDR is %q, but must be a host and port, such as 127.0.0.1:8080, or :8080 for every address", addr))
		}
	}

	switch level := getenv("KILROY_LOG_LEVEL"); level {
	case "", "info":
	case "debug":
		cfg.LogLevel = slog.LevelDebug
	case "warn":
		cfg.LogLevel = slog.LevelWarn
	case "error":
		cfg.LogLevel = slog.LevelError
	default:
		problems = append(problems, fmt.Errorf("KILROY_LOG_LEVEL is %q, but must be debug, info, warn or error", level))
	}

	if keys, err := LoadTagKeys(getenv); err != nil {
		problems = append(problems, err)
	} else {
		cfg.TagKeys = keys
	}

	if len(problems) > 0 {
		return Config{}, errors.Join(problems...)
	}
	return cfg, nil
}

// LoadTagKeys reads the master keys for secure tags from KILROY_TAG_KEYS, or from the
// file that KILROY_TAG_KEYS_FILE names. Both may be unset, which gives no keys. Its
// errors never repeat either value, because a key could be in the wrong one.
func LoadTagKeys(getenv func(string) string) (tagcrypto.MasterKeys, error) {
	name, text, file := "KILROY_TAG_KEYS", getenv("KILROY_TAG_KEYS"), getenv("KILROY_TAG_KEYS_FILE")
	switch {
	case text == "" && file == "":
		return tagcrypto.MasterKeys{}, nil
	case text != "" && file != "":
		return tagcrypto.MasterKeys{}, errors.New("KILROY_TAG_KEYS and KILROY_TAG_KEYS_FILE are both set, but only one may be")
	case file != "":
		content, err := os.ReadFile(file) //nolint:gosec // the operator chooses the file
		if err != nil {
			if pathErr, ok := errors.AsType[*os.PathError](err); ok {
				err = pathErr.Err // without the path
			}
			return tagcrypto.MasterKeys{}, fmt.Errorf("KILROY_TAG_KEYS_FILE names a file that cannot be read: %w", err)
		}
		name, text = "KILROY_TAG_KEYS_FILE", string(content)
	}
	keys, err := tagcrypto.ParseMasterKeys(text)
	if err != nil {
		return tagcrypto.MasterKeys{}, fmt.Errorf("%s is invalid: %w", name, err)
	}
	return keys, nil
}

func validAddr(addr string) bool {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	_, err = strconv.ParseUint(port, 10, 16)
	return err == nil
}

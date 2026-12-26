// SPDX-License-Identifier: AGPL-3.0-or-later

// Package config reads the server's settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Config holds the settings, already checked.
type Config struct {
	Database   *pgxpool.Config
	ListenAddr string
	LogLevel   slog.Level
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

	if len(problems) > 0 {
		return Config{}, errors.Join(problems...)
	}
	return cfg, nil
}

func validAddr(addr string) bool {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	_, err = strconv.ParseUint(port, 10, 16)
	return err == nil
}

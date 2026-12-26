// SPDX-License-Identifier: AGPL-3.0-or-later

package config_test

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/config"
)

const databaseURL = "postgres://kilroy:hunter2@db.example:5432/kilroy"

func load(env map[string]string) (config.Config, error) {
	return config.Load(func(name string) string { return env[name] })
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := load(map[string]string{"KILROY_DATABASE_URL": databaseURL})
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Database.ConnConfig.Host; got != "db.example" {
		t.Errorf("database host = %q, want db.example", got)
	}
	if cfg.ListenAddr != "127.0.0.1:8080" || cfg.LogLevel != slog.LevelInfo {
		t.Errorf("defaults = %q, %v", cfg.ListenAddr, cfg.LogLevel)
	}
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := load(map[string]string{
		"KILROY_DATABASE_URL": databaseURL, "KILROY_LISTEN_ADDR": ":9000", "KILROY_LOG_LEVEL": "debug",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != ":9000" || cfg.LogLevel != slog.LevelDebug {
		t.Errorf("settings = %q, %v", cfg.ListenAddr, cfg.LogLevel)
	}
}

func TestLoadNamesEveryInvalidVariable(t *testing.T) {
	_, err := load(map[string]string{
		"KILROY_DATABASE_URL": "postgres://kilroy:hunter2@db.example:port/kilroy",
		"KILROY_LISTEN_ADDR":  "8080",
		"KILROY_LOG_LEVEL":    "loud",
	})
	if err == nil {
		t.Fatal("no error")
	}
	for _, name := range []string{"KILROY_DATABASE_URL", "KILROY_LISTEN_ADDR", "KILROY_LOG_LEVEL"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error shows the password: %v", err)
	}
}

func TestLoadNeedsDatabase(t *testing.T) {
	if _, err := load(nil); err == nil || !strings.Contains(err.Error(), "KILROY_DATABASE_URL is not set") {
		t.Errorf("error = %v", err)
	}
}

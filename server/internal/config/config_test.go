// SPDX-License-Identifier: AGPL-3.0-or-later

package config_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/config"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/tagcrypto"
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

func TestLoadTagKeys(t *testing.T) {
	const key = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	write := func(content string) string {
		path := filepath.Join(t.TempDir(), "tag-keys")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	for name, env := range map[string]map[string]string{
		"variable": {"KILROY_TAG_KEYS": "7:" + key},
		"file":     {"KILROY_TAG_KEYS_FILE": write("7:" + key + "\n")},
	} {
		env["KILROY_DATABASE_URL"] = databaseURL
		cfg, err := load(env)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if _, err := cfg.TagKeys.DeriveTagKey(7, uuid.Max, tagcrypto.UID{}, 0); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	for name, env := range map[string]map[string]string{
		"both":                {"KILROY_TAG_KEYS": "7:" + key, "KILROY_TAG_KEYS_FILE": write("7:" + key)},
		"no version":          {"KILROY_TAG_KEYS": key},
		"all zeros":           {"KILROY_TAG_KEYS": "1:" + strings.Repeat("0", 64)},
		"all zeros in a file": {"KILROY_TAG_KEYS_FILE": write("1:" + strings.Repeat("0", 64))},
		"empty file":          {"KILROY_TAG_KEYS_FILE": write("")},
		"key as file name":    {"KILROY_TAG_KEYS_FILE": "7:" + key},
	} {
		env["KILROY_DATABASE_URL"] = databaseURL
		_, err := load(env)
		if err == nil || !strings.Contains(err.Error(), "KILROY_TAG_KEYS") {
			t.Errorf("%s: error = %v", name, err)
		} else if strings.Contains(err.Error(), key[:8]) {
			t.Errorf("%s: the error shows the key: %v", name, err)
		}
	}
}

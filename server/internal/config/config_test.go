// SPDX-License-Identifier: AGPL-3.0-or-later

package config_test

import (
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/config"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/tagcrypto"
)

const databaseURL = "postgres://kilroy:hunter2@db.example:5432/kilroy"

func load(env map[string]string) (config.Config, error) {
	if _, ok := env["KILROY_PUBLIC_URL"]; !ok {
		env["KILROY_PUBLIC_URL"] = "https://kilroy.example.com"
	}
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
		"KILROY_TRUSTED_PROXIES": "127.0.0.1/32, fd00::/8",
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("fd00::/8")}; !slices.Equal(cfg.TrustedProxies, want) {
		t.Errorf("trusted proxies = %v, want %v", cfg.TrustedProxies, want)
	}
	if cfg.ListenAddr != ":9000" || cfg.LogLevel != slog.LevelDebug {
		t.Errorf("settings = %q, %v", cfg.ListenAddr, cfg.LogLevel)
	}
}

func TestLoadNamesEveryInvalidVariable(t *testing.T) {
	_, err := load(map[string]string{
		"KILROY_DATABASE_URL":    "postgres://kilroy:hunter2@db.example:port/kilroy",
		"KILROY_LISTEN_ADDR":     "8080",
		"KILROY_LOG_LEVEL":       "loud",
		"KILROY_PUBLIC_URL":      "kilroy.example.com",
		"KILROY_TRUSTED_PROXIES": "10.0.0.1",
	})
	if err == nil {
		t.Fatal("no error")
	}
	for _, name := range []string{"KILROY_DATABASE_URL", "KILROY_LISTEN_ADDR", "KILROY_LOG_LEVEL", "KILROY_PUBLIC_URL", "KILROY_TRUSTED_PROXIES"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error shows the password: %v", err)
	}
}

func TestLoadNeedsDatabaseAndPublicURL(t *testing.T) {
	if _, err := load(map[string]string{"KILROY_PUBLIC_URL": ""}); err == nil || !strings.Contains(err.Error(), "KILROY_DATABASE_URL is not set") || !strings.Contains(err.Error(), "KILROY_PUBLIC_URL is not set") {
		t.Errorf("error = %v", err)
	}
}

func TestPublicURL(t *testing.T) {
	for address, want := range map[string]string{
		"https://kilroy.example.com":       "https://kilroy.example.com",
		"https://kilroy.example.com:8443/": "https://kilroy.example.com:8443",
		"http://localhost:5173":            "http://localhost:5173",
		"http://127.0.0.1:8080":            "http://127.0.0.1:8080",
		// Refused.
		"http://kilroy.example.com":          "",
		"https://kilroy.example.com/fleet":   "",
		"https://kilroy.example.com?a=b":     "",
		"https://dana:pw@kilroy.example.com": "",
		"https://":                           "",
		"ftp://kilroy.example.com":           "",
	} {
		cfg, err := load(map[string]string{"KILROY_DATABASE_URL": databaseURL, "KILROY_PUBLIC_URL": address})
		if cfg.PublicURL != want || (err == nil) != (want != "") {
			t.Errorf("%s: got %q and error %v, want %q", address, cfg.PublicURL, err, want)
		}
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
		env["KILROY_DATABASE_URL"], env["KILROY_PUBLIC_URL"] = databaseURL, "https://kilroy.example.com"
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
		env["KILROY_DATABASE_URL"], env["KILROY_PUBLIC_URL"] = databaseURL, "https://kilroy.example.com"
		_, err := load(env)
		if err == nil || !strings.Contains(err.Error(), "KILROY_TAG_KEYS") {
			t.Errorf("%s: error = %v", name, err)
		} else if strings.Contains(err.Error(), key[:8]) {
			t.Errorf("%s: the error shows the key: %v", name, err)
		}
	}
}

func TestLoadPhotos(t *testing.T) {
	s3 := func(change ...string) map[string]string {
		env := map[string]string{
			"KILROY_DATABASE_URL": databaseURL, "KILROY_S3_ENDPOINT": "https://s3.example.com/", "KILROY_S3_BUCKET": "photos",
			"KILROY_S3_ACCESS_KEY_ID": "id-1", "KILROY_S3_SECRET_ACCESS_KEY": "hunter3",
		}
		for i := 0; i < len(change); i += 2 {
			env[change[i]] = change[i+1]
		}
		return env
	}

	cfg, err := load(map[string]string{"KILROY_DATABASE_URL": databaseURL})
	if err != nil || cfg.Photos != (config.Photos{}) {
		t.Errorf("without settings: %+v, %v", cfg.Photos, err)
	}
	cfg, err = load(map[string]string{"KILROY_DATABASE_URL": databaseURL, "KILROY_PHOTO_DIR": "/srv/photos"})
	if err != nil || cfg.Photos != (config.Photos{Folder: "/srv/photos"}) {
		t.Errorf("folder: %+v, %v", cfg.Photos, err)
	}
	cfg, err = load(s3())
	if err != nil || cfg.Photos.Folder != "" || cfg.Photos.S3 == nil {
		t.Fatalf("bucket: %+v, %v", cfg.Photos, err)
	}
	if got := *cfg.Photos.S3; got.Endpoint.Host != "s3.example.com" || got.Region != "us-east-1" || got.Bucket != "photos" || got.AccessKey != "id-1" || got.SecretKey != "hunter3" {
		t.Errorf("bucket: %+v", got)
	}

	for want, env := range map[string]map[string]string{
		"both set":                    s3("KILROY_PHOTO_DIR", "/srv/photos"),
		"KILROY_S3_BUCKET":            s3("KILROY_S3_BUCKET", ""),
		"KILROY_S3_SECRET_ACCESS_KEY": s3("KILROY_S3_SECRET_ACCESS_KEY", ""),
		"KILROY_S3_ENDPOINT must be":  s3("KILROY_S3_ENDPOINT", "s3.example.com"),
		"without the bucket":          s3("KILROY_S3_ENDPOINT", "https://s3.example.com/photos"),
	} {
		if _, err := load(env); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "hunter3") {
			t.Errorf("error = %v, want one with %q and without the key", err, want)
		}
	}
}

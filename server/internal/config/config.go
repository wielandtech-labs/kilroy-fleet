// SPDX-License-Identifier: AGPL-3.0-or-later

// Package config reads the server's settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/mail"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/notify"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos/storage"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/tagcrypto"
)

// Config holds the settings, already checked.
type Config struct {
	Database   *pgxpool.Config
	ListenAddr string
	// MetricsAddr is where Prometheus gets the metrics, or empty if they are off.
	MetricsAddr string
	LogLevel    slog.Level
	TagKeys     tagcrypto.MasterKeys // empty if none are set

	Photos Photos

	// PublicURL is the address people open, without a slash at the end.
	PublicURL string
	// TrustedProxies are the networks of reverse proxies in front of the server.
	TrustedProxies []netip.Prefix

	// Mailer sends the emails, or is nil if there is no mail server.
	Mailer *notify.Mailer
	// WebhookNetworks are the private networks that webhooks may lead to.
	WebhookNetworks []netip.Prefix
	// OIDCNetworks are the private networks where an OpenID Connect provider may be.
	OIDCNetworks []netip.Prefix
}

// Photos says where photos are kept: in Folder, or in a bucket if S3 is not nil. Without
// either, the server cannot run, but the other commands can.
type Photos struct {
	Folder string
	S3     *storage.S3Config
}

// Load reads the settings with getenv. Its error names every invalid variable, but
// never repeats the database address, which can hold a password.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{ListenAddr: "127.0.0.1:8080", LogLevel: slog.LevelInfo}
	var problems []error

	if address := getenv("KILROY_DATABASE_URL"); address == "" {
		problems = append(problems, errors.New("KILROY_DATABASE_URL is not set"))
	} else if database, err := pgxpool.ParseConfig(address); err != nil {
		problems = append(problems, errors.New("KILROY_DATABASE_URL is not a valid Postgres address, such as postgres://user:password@host:5432/kilroy"))
	} else {
		cfg.Database = database
	}

	if address := getenv("KILROY_PUBLIC_URL"); address == "" {
		problems = append(problems, errors.New("KILROY_PUBLIC_URL is not set"))
	} else if origin, ok := parseOrigin(address); !ok {
		problems = append(problems, fmt.Errorf("KILROY_PUBLIC_URL is %q, but must be the https address of the server without a path, such as https://kilroy.example.com; http works only for localhost", address))
	} else {
		cfg.PublicURL = origin
	}

	for _, v := range []struct {
		name, example string
		networks      *[]netip.Prefix
	}{
		{"KILROY_TRUSTED_PROXIES", "127.0.0.1/32,172.16.0.0/12", &cfg.TrustedProxies},
		{"KILROY_WEBHOOK_ALLOWED_NETWORKS", "10.20.0.0/16,fd12:3456::/32", &cfg.WebhookNetworks},
		{"KILROY_OIDC_ALLOWED_NETWORKS", "10.20.0.0/16,fd12:3456::/32", &cfg.OIDCNetworks},
	} {
		list := getenv(v.name)
		if list == "" {
			continue
		}
		for item := range strings.SplitSeq(list, ",") {
			prefix, err := netip.ParsePrefix(strings.TrimSpace(item))
			if err != nil {
				problems = append(problems, fmt.Errorf("%s contains %q, but must be a list of networks, such as %s", v.name, item, v.example))
				continue
			}
			*v.networks = append(*v.networks, prefix)
		}
	}

	if mailer, err := loadMailer(getenv); err != nil {
		problems = append(problems, err)
	} else {
		cfg.Mailer = mailer
	}

	if addr := getenv("KILROY_LISTEN_ADDR"); addr != "" {
		cfg.ListenAddr = addr
		if !validAddr(addr) {
			problems = append(problems, fmt.Errorf("KILROY_LISTEN_ADDR is %q, but must be a host and port, such as 127.0.0.1:8080, or :8080 for every address", addr))
		}
	}

	if addr := getenv("KILROY_METRICS_ADDR"); addr != "" {
		cfg.MetricsAddr = addr
		if !validAddr(addr) {
			problems = append(problems, fmt.Errorf("KILROY_METRICS_ADDR is %q, but must be a host and port, such as 127.0.0.1:9464", addr))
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

	if photos, err := loadPhotos(getenv); err != nil {
		problems = append(problems, err)
	} else {
		cfg.Photos = photos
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

// loadPhotos never repeats the keys in its errors.
func loadPhotos(getenv func(string) string) (Photos, error) {
	folder, s3 := getenv("KILROY_PHOTO_DIR"), storage.S3Config{Region: getenv("KILROY_S3_REGION")}
	address := getenv("KILROY_S3_ENDPOINT")
	var missing []string
	for _, v := range []struct {
		name  string
		value *string
	}{
		{"KILROY_S3_ENDPOINT", &address},
		{"KILROY_S3_BUCKET", &s3.Bucket},
		{"KILROY_S3_ACCESS_KEY_ID", &s3.AccessKey},
		{"KILROY_S3_SECRET_ACCESS_KEY", &s3.SecretKey},
	} {
		if *v.value = getenv(v.name); *v.value == "" {
			missing = append(missing, v.name)
		}
	}
	switch {
	case len(missing) == 4 && s3.Region == "":
		return Photos{Folder: folder}, nil
	case folder != "":
		return Photos{}, errors.New("KILROY_PHOTO_DIR and KILROY_S3 settings are both set, but photos can only be in one place")
	case len(missing) > 0:
		return Photos{}, fmt.Errorf("photos need these settings too: %s", strings.Join(missing, ", "))
	}
	endpoint, err := url.Parse(address)
	if err != nil || endpoint.Scheme != "https" && endpoint.Scheme != "http" || endpoint.Host == "" || endpoint.User != nil ||
		strings.Trim(endpoint.Path, "/") != "" || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return Photos{}, errors.New("KILROY_S3_ENDPOINT must be the address of the service without the bucket, such as https://s3.eu-central-1.amazonaws.com")
	}
	if s3.Region == "" {
		s3.Region = "us-east-1" // which services without regions expect
	}
	s3.Endpoint = endpoint
	return Photos{S3: &s3}, nil
}

// loadMailer returns nil if no mail server is set. It never repeats the password in its errors.
func loadMailer(getenv func(string) string) (*notify.Mailer, error) {
	m := notify.Mailer{
		Addr: getenv("KILROY_SMTP_ADDR"), Security: notify.Security(getenv("KILROY_SMTP_SECURITY")),
		Username: getenv("KILROY_SMTP_USERNAME"), Password: getenv("KILROY_SMTP_PASSWORD"),
	}
	from := getenv("KILROY_SMTP_FROM")
	if m == (notify.Mailer{}) && from == "" {
		return nil, nil
	}
	if host, _, err := net.SplitHostPort(m.Addr); err != nil || host == "" || !validAddr(m.Addr) {
		return nil, fmt.Errorf("KILROY_SMTP_ADDR is %q, but must be the host and port of the mail server, such as smtp.example.com:587", m.Addr)
	}
	sender, err := mail.ParseAddress(from)
	if err != nil {
		return nil, fmt.Errorf("KILROY_SMTP_FROM is %q, but must be the address that emails come from, such as Kilroy Fleet <kilroy@example.com>", from)
	}
	m.From = *sender
	switch m.Security {
	case "":
		m.Security = notify.StartTLS
	case notify.StartTLS, notify.ImplicitTLS, notify.NoTLS:
	default:
		return nil, fmt.Errorf("KILROY_SMTP_SECURITY is %q, but must be starttls, tls or none", m.Security)
	}
	if (m.Username == "") != (m.Password == "") {
		return nil, errors.New("KILROY_SMTP_USERNAME and KILROY_SMTP_PASSWORD must be set together, or not at all")
	}
	if m.Username != "" && m.Security == notify.NoTLS {
		return nil, errors.New("KILROY_SMTP_SECURITY is none, but a password must not be sent without encryption")
	}
	return &m, nil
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

// parseOrigin returns the scheme and host of an address. Browsers keep the sign-in cookie
// only over HTTPS, or on the same computer.
func parseOrigin(address string) (string, bool) {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	if u.Scheme != "https" && (u.Scheme != "http" || !local) {
		return "", false
	}
	return u.Scheme + "://" + u.Host, true
}

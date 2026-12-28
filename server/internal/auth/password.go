// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

const (
	minPassword = 12
	maxPassword = 128

	// The Argon2id settings that OWASP recommends. Each hash names its own settings, so
	// raising these does not break the passwords already stored.
	argonMemory  = 19 * 1024 // KiB
	argonTime    = 2
	argonThreads = 1
	saltSize     = 16
	keySize      = 32
)

const hashFormat = "$argon2id$v=%d$m=%d,t=%d,p=%d$"

// hashing limits how many passwords are hashed at once, because each takes 19 MiB and
// anyone can ask for one by trying to sign in.
var hashing = make(chan struct{}, 4)

func argon(ctx context.Context, password string, salt []byte, time, memory uint32, threads uint8, size uint32) ([]byte, error) {
	select {
	case hashing <- struct{}{}:
		defer func() { <-hashing }()
		return argon2.IDKey([]byte(password), salt, time, memory, threads, size), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func checkNewPassword(password string) error {
	if n := utf8.RuneCountInString(password); n < minPassword || n > maxPassword {
		return users.InvalidError(fmt.Sprintf("the password must have %d to %d characters", minPassword, maxPassword))
	}
	return nil
}

// hashPassword returns the hash in the usual text form, which includes the salt.
func hashPassword(ctx context.Context, password string) (string, error) {
	salt := make([]byte, saltSize)
	_, _ = rand.Read(salt) // never fails
	key, err := argon(ctx, password, salt, argonTime, argonMemory, argonThreads, keySize)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(hashFormat, argon2.Version, argonMemory, argonTime, argonThreads) +
		base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key), nil
}

// verifyPassword reports whether hash was made from password.
func verifyPassword(ctx context.Context, password, hash string) (bool, error) {
	errFormat := errors.New("the stored password hash is not valid")
	parts := strings.Split(hash, "$") // "", argon2id, version, settings, salt, key
	if len(parts) != 6 {
		return false, errFormat
	}
	var version int
	var memory, time uint32
	var threads uint8
	if _, err := fmt.Sscanf(strings.Join(parts[:4], "$")+"$", hashFormat, &version, &memory, &time, &threads); err != nil || version != argon2.Version {
		return false, errFormat
	}
	salt, saltErr := base64.RawStdEncoding.DecodeString(parts[4])
	want, keyErr := base64.RawStdEncoding.DecodeString(parts[5])
	if saltErr != nil || keyErr != nil || len(want) != keySize {
		return false, errFormat
	}
	got, err := argon(ctx, password, salt, time, memory, threads, keySize)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// decoyHash is checked when an account has no password or does not exist, so that the
// time an answer takes does not show which accounts exist.
var decoyHash = sync.OnceValues(func() (string, error) {
	return hashPassword(context.Background(), rand.Text())
})

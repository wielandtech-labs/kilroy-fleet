// SPDX-License-Identifier: AGPL-3.0-or-later

package webhooks

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
)

// The example from the Standard Webhooks specification, so that its libraries accept what the
// server signs.
func TestSignatureIsStandard(t *testing.T) {
	key, err := base64.StdEncoding.DecodeString("MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw")
	if err != nil {
		t.Fatal(err)
	}
	got := sign(key, "msg_p5jXN8AQM9LWM0D4loKWxJek", "1614265330", []byte(`{"test": 2432232314}`))
	if want := "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="; got != want {
		t.Errorf("signature = %s, want %s", got, want)
	}
}

// These run the examples in docs/WEBHOOKS.md exactly as they are printed there.
const (
	goMain = `package main

import (
	"fmt"
	"net/http"
	"os"
)

func main() {
	h := http.Header{}
	h.Set("Webhook-Id", os.Args[2])
	h.Set("Webhook-Timestamp", os.Args[3])
	h.Set("Webhook-Signature", os.Args[4])
	if err := verify(os.Args[1], h, []byte(os.Args[5])); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("ok")
}
`
	pythonMain = `
import sys

secret, event_id, timestamp, signature, body = sys.argv[1:]
try:
    verify(secret, {"webhook-id": event_id, "webhook-timestamp": timestamp, "webhook-signature": signature}, body.encode())
    print("ok")
except ValueError as error:
    print(error)
`
)

func TestDocumentedExamples(t *testing.T) {
	t.Parallel()
	guide, err := os.ReadFile("../../../docs/WEBHOOKS.md")
	if err != nil {
		t.Fatal(err)
	}
	example := func(language string) string {
		_, rest, _ := strings.Cut(string(guide), "\n```"+language+"\n")
		code, _, found := strings.Cut(rest, "\n```\n")
		if !found {
			t.Fatalf("docs/WEBHOOKS.md has no example in %s", language)
		}
		return code + "\n"
	}
	dir := t.TempDir()
	for name, content := range map[string]string{"verify.go": example("go"), "main.go": goMain, "check.py": example("python") + pythonMain} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	program := filepath.Join(dir, "verify")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", program, filepath.Join(dir, "verify.go"), filepath.Join(dir, "main.go")) //nolint:gosec // our own files
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("the Go example does not compile: %v\n%s", err, out)
	}

	key := []byte("0123456789abcdef0123456789abcdef")
	secret := secretPrefix + base64.StdEncoding.EncodeToString(key)
	const id, body = "019b5d2e-7c1a-7e52-9a55-3f0c6a1f7d10", `{"type":"hold.placed","reason":"Brémsen, “left”"}`
	now := clock.System{}.Now()
	stamp := func(age time.Duration) string { return strconv.FormatInt(now.Add(-age).Unix(), 10) }
	signature := sign(key, id, stamp(0), []byte(body))
	old := stamp(time.Hour)

	for language, command := range map[string][]string{"Go": {program}, "Python": {"python3", filepath.Join(dir, "check.py")}} {
		t.Run(language, func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(command[0]); err != nil {
				if os.Getenv("CI") != "" {
					t.Fatal(err)
				}
				t.Skip(err)
			}
			for _, tt := range []struct{ name, timestamp, signature, body, want string }{
				{"genuine", stamp(0), signature, body, "ok"},
				{"one of several signatures", stamp(0), "v2,abc v1,bm8= " + signature, body, "ok"},
				{"changed body", stamp(0), signature, body + " ", "the signature is wrong"},
				{"other signature", stamp(0), sign([]byte("other"), id, stamp(0), []byte(body)), body, "the signature is wrong"},
				{"no signature", stamp(0), "", body, "the signature is wrong"},
				{"recorded an hour ago", old, sign(key, id, old, []byte(body)), body, "the timestamp is too far from now"},
			} {
				args := append(command[1:len(command):len(command)], secret, id, tt.timestamp, tt.signature, tt.body)
				out, err := exec.CommandContext(t.Context(), command[0], args...).CombinedOutput() //nolint:gosec // our own files
				if got := strings.TrimSpace(string(out)); err != nil || got != tt.want {
					t.Errorf("%s: %q, %v, want %q", tt.name, got, err, tt.want)
				}
			}
		})
	}
}

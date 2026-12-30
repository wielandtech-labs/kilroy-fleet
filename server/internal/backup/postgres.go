// SPDX-License-Identifier: AGPL-3.0-or-later

package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
)

// Postgres' own tools copy the database, because they know everything that can be in one.
func postgresTool(ctx context.Context, address, name string, args ...string) (*exec.Cmd, error) {
	database, password, err := toolAddress(address)
	if err != nil {
		return nil, err
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return nil, fmt.Errorf("%s is missing: install the Postgres client programs, in the version of the database or a newer one, or use the container image, which has them", name)
	}
	cmd := exec.CommandContext(ctx, path, append(args, "--no-password", "--dbname="+database)...) //nolint:gosec // the name is one of two constants
	for _, setting := range os.Environ() {
		// Not the server's own secrets, which the tools have no use for.
		if !strings.HasPrefix(setting, "KILROY_") {
			cmd.Env = append(cmd.Env, setting)
		}
	}
	if password != "" { // which every user of the computer could read in the arguments
		cmd.Env = append(cmd.Env, "PGPASSWORD="+password)
	}
	return cmd, nil
}

// toolAddress returns the address as Postgres' tools understand it, and the password apart from it.
func toolAddress(address string) (database, password string, err error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return "", "", errors.New("backup and restore need KILROY_DATABASE_URL in the form postgres://user:password@host:5432/kilroy")
	}
	if u.User != nil {
		password, _ = u.User.Password()
		u.User = url.User(u.User.Username())
	}
	query := u.Query()
	if p := query.Get("password"); p != "" {
		password = p
		query.Del("password")
	}
	for name := range query {
		// Settings that only the server's own database library knows.
		if strings.HasPrefix(name, "pool_") || name == "default_query_exec_mode" ||
			name == "statement_cache_capacity" || name == "description_cache_capacity" {
			query.Del(name)
		}
	}
	u.RawQuery = query.Encode()
	return u.String(), password, nil
}

// runTool runs a command. Its error holds what the command wrote about the problem.
func runTool(cmd *exec.Cmd, in io.Reader, out io.Writer) error {
	problems := &tail{}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, problems
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w\n%s", cmd.Args[0], err, strings.TrimSpace(string(problems.kept)))
	}
	return nil
}

// tail keeps the end of what is written to it.
type tail struct{ kept []byte }

func (t *tail) Write(p []byte) (int, error) {
	const most = 4 << 10
	t.kept = append(t.kept, p...)
	if extra := len(t.kept) - most; extra > 0 {
		t.kept = append([]byte(nil), t.kept[extra:]...)
	}
	return len(p), nil
}

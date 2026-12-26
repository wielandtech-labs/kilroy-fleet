// SPDX-License-Identifier: AGPL-3.0-or-later

// Command generatedcheck runs a generator and fails if any file in the
// repository changed, which means the generated files were out of date.
package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: generatedcheck REPO_ROOT COMMAND [ARG...]")
		os.Exit(2)
	}
	changed, err := check(os.Args[1], os.Args[2:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "generatedcheck:", err)
		os.Exit(2)
	}
	if len(changed) > 0 {
		fmt.Fprintf(os.Stderr, "Generated files were out of date. They are now rebuilt, so commit them:\n  %s\n",
			strings.Join(changed, "\n  "))
		os.Exit(1)
	}
}

// check compares the files before and after, rather than using git diff, so
// that uncommitted but current files pass.
func check(root string, command []string) ([]string, error) {
	before, err := snapshot(root)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(command[0], command[1:]...) //nolint:noctx // the caller chooses the command
	cmd.Dir, cmd.Stdout, cmd.Stderr = root, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("run %s: %w", strings.Join(command, " "), err)
	}
	after, err := snapshot(root)
	if err != nil {
		return nil, err
	}
	all := maps.Clone(before)
	maps.Copy(all, after)
	var changed []string
	for _, name := range slices.Sorted(maps.Keys(all)) {
		if before[name] != after[name] {
			changed = append(changed, name)
		}
	}
	return changed, nil
}

// snapshot hashes every file Git tracks or would add.
func snapshot(root string) (map[string][sha256.Size]byte, error) {
	cmd := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard") //nolint:noctx // short-lived command
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}
	files := map[string][sha256.Size]byte{}
	for name := range strings.SplitSeq(string(out), "\x00") {
		if name == "" {
			continue // after the last separator
		}
		content, err := os.ReadFile(filepath.Join(root, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files[name] = sha256.Sum256(content)
	}
	return files, nil
}

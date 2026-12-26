// SPDX-License-Identifier: AGPL-3.0-or-later

// Command licensecheck reports source files whose SPDX license header is
// missing or wrong. Files in mobile/ are Apache-2.0, apart from its generated API
// client; all others are AGPL-3.0.
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	defaultLicense = "AGPL-3.0-or-later"
	mobileLicense  = "Apache-2.0"
	mobileClient   = "mobile/api/client.gen.ts" // built from the AGPL files in api/
	headerLines    = 5                          // room for a shebang, doctype or build tag above the header
)

var (
	spdxLine      = regexp.MustCompile(`SPDX-License-Identifier:\s*([^*>\r\n]*)`)
	generatedLine = regexp.MustCompile(`(?m)^\W*Code generated .* DO NOT EDIT\.`)
	names         = []string{"Makefile", "Dockerfile"}
	extensions    = []string{
		".cjs", ".css", ".go", ".html", ".js", ".jsx", ".kt", ".mjs", ".py", ".sh",
		".sql", ".swift", ".toml", ".ts", ".tsx", ".yaml", ".yml",
	}
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: licensecheck REPO_ROOT")
		os.Exit(2)
	}
	problems, err := check(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "licensecheck:", err)
		os.Exit(2)
	}
	for _, p := range problems {
		fmt.Fprintln(os.Stderr, p)
	}
	if len(problems) > 0 {
		os.Exit(1)
	}
}

// check looks at every file Git tracks or would add.
func check(root string) ([]string, error) {
	cmd := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard") //nolint:noctx // short-lived command
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}
	var problems []string
	for name := range strings.SplitSeq(string(out), "\x00") {
		if !needsHeader(name) {
			continue
		}
		content, err := os.ReadFile(filepath.Join(root, name))
		if os.IsNotExist(err) {
			continue // deleted but not yet staged
		}
		if err != nil {
			return nil, err
		}
		if problem := checkFile(name, content); problem != "" {
			problems = append(problems, name+": "+problem)
		}
	}
	return problems, nil
}

func needsHeader(name string) bool {
	return slices.Contains(names, path.Base(name)) || slices.Contains(extensions, path.Ext(name))
}

// checkFile returns what is wrong with a file's header, or "" if it is right.
func checkFile(name string, content []byte) string {
	want := defaultLicense
	if strings.HasPrefix(name, "mobile/") && name != mobileClient {
		want = mobileLicense
	}
	lines := bytes.SplitN(content, []byte("\n"), headerLines+1)
	head := bytes.Join(lines[:min(len(lines), headerLines)], []byte("\n"))

	match := spdxLine.FindSubmatch(head)
	if match == nil {
		if generatedLine.Match(head) {
			return "" // generators do not all support a header
		}
		return "missing license header, want SPDX-License-Identifier: " + want
	}
	got := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(string(match[1])), "--"))
	if got != want {
		return fmt.Sprintf("license header is %q, want %q", got, want)
	}
	return ""
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	threatHeading = regexp.MustCompile(`^### ([DCPOT]\d+)\. `)
	gapHeading    = regexp.MustCompile(`^### (G\d+)\. (.+)$`)
	gapLink       = regexp.MustCompile(`\[(G\d+)\]\(#([\w-]+)\)`)
	appTest       = regexp.MustCompile("`([^`]+\\.test\\.tsx?)` \"([^\"]+)\"")
	goTest        = regexp.MustCompile("`((?:Test|Fuzz)\\w+)`")
	goTestFunc    = regexp.MustCompile(`(?m)^func ((?:Test|Fuzz)\w+)\(`)
	notInAnchor   = regexp.MustCompile(`[^\w\- ]`)
)

// anchor is the link that GitHub gives to a heading.
func anchor(heading string) string {
	return strings.ReplaceAll(notInAnchor.ReplaceAllString(strings.ToLower(heading), ""), " ", "-")
}

// Every threat in docs/THREAT_MODEL.md must name a test that exists, or an accepted gap.
func TestThreatModel(t *testing.T) {
	t.Parallel()
	const root = "../../.."
	content, err := os.ReadFile(root + "/docs/THREAT_MODEL.md")
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]bool{}
	err = filepath.WalkDir(root+"/server", func(path string, _ fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		source, err := os.ReadFile(path) //nolint:gosec // a file of this repository
		for _, match := range goTestFunc.FindAllSubmatch(source, -1) {
			tests[string(match[1])] = true
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(string(content), "\n")
	gaps, mentioned, threats := map[string]string{}, map[string]bool{}, 0
	for _, line := range lines {
		if match := gapHeading.FindStringSubmatch(line); match != nil {
			gaps[match[1]] = anchor(strings.TrimPrefix(line, "### "))
		}
	}
	for i, line := range lines {
		for _, link := range gapLink.FindAllStringSubmatch(line, -1) {
			mentioned[link[1]] = true
			if gaps[link[1]] != link[2] {
				t.Errorf("line %d links to #%s, but the heading of %s is #%s", i+1, link[2], link[1], gaps[link[1]])
			}
		}
		if !threatHeading.MatchString(line) {
			continue
		}
		threats++
		var parts []string
		for _, label := range []string{"Stops it", "Reveals it", "Not covered", "Tests"} {
			prefix := "- **" + label + ":** "
			if at := i + 2 + len(parts); at >= len(lines) || !strings.HasPrefix(lines[at], prefix) || len(lines[at]) == len(prefix) {
				t.Fatalf("%s: line %d does not start with %q and a text", line, at+1, prefix)
			}
			parts = append(parts, strings.TrimPrefix(lines[i+2+len(parts)], prefix))
		}
		proof := parts[3]
		found := 0
		for _, match := range goTest.FindAllStringSubmatch(proof, -1) {
			found++
			if !tests[match[1]] {
				t.Errorf("%s: there is no test %s", line, match[1])
			}
		}
		for _, match := range appTest.FindAllStringSubmatch(proof, -1) {
			found++
			source, err := os.ReadFile(filepath.Join(root, match[1]))
			if err != nil || !strings.Contains(strings.ReplaceAll(string(source), `\'`, "'"), match[2]) {
				t.Errorf("%s: %s has no test %q (%v)", line, match[1], match[2], err)
			}
		}
		if marked := strings.Count(proof, "`") / 2; marked != found {
			t.Errorf("%s: %d of %d names after Tests are no names of tests", line, marked-found, marked)
		}
		if found == 0 && !gapLink.MatchString(parts[2]) {
			t.Errorf("%s: it has neither a test nor an accepted gap", line)
		}
	}
	if threats == 0 || len(gaps) == 0 {
		t.Fatalf("found %d threats and %d gaps", threats, len(gaps))
	}
	for gap := range gaps {
		if !mentioned[gap] {
			t.Errorf("no threat mentions the gap %s", gap)
		}
	}
	// The issue that asked for this file wants these in it.
	for _, title := range []string{"tags-moved-into-the-cab", "saved-taps", "tapping-without-looking"} {
		if !slices.ContainsFunc(slices.Collect(maps.Values(gaps)), func(a string) bool { return strings.Contains(a, title) }) {
			t.Errorf("the gaps lack %s", title)
		}
	}
}

package main

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/mod/semver"
)

var (
	shownRelease = regexp.MustCompile(`\boas v?(\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?)\b`)
	shownCommit  = regexp.MustCompile(`\bcommit ([0-9a-f]{7,40})\b`)
)

// TestGuidesShowTheNewestRelease holds every oas release an output in the guides shows, and the commit beside it, to
// the newest release tag: a reader whose oas matches an older release the guides show has no reason to upgrade, and
// the guides say what the newest does. A checkout without tags, such as a shallow clone, has nothing to hold them to.
func TestGuidesShowTheNewestRelease(t *testing.T) {
	tags, err := exec.Command("git", "tag", "--list", "v*").Output()
	if err != nil {
		t.Skipf("git can't list this checkout's tags: %v", err)
	}
	// The guides can't show the commit they are part of, so a release's own commit is held to the release before it.
	head, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		t.Skipf("git can't read this checkout's commit: %v", err)
	}
	newest := ""
	for _, tag := range strings.Fields(string(tags)) {
		if !semver.IsValid(tag) || (newest != "" && semver.Compare(tag, newest) <= 0) {
			continue
		}
		if at, err := exec.Command("git", "rev-parse", tag+"^{commit}").Output(); err == nil && string(at) == string(head) {
			continue
		}
		newest = tag
	}
	if newest == "" {
		t.Skip("this checkout has no release tags before its own commit")
	}
	out, err := exec.Command("git", "rev-parse", newest+"^{commit}").Output()
	if err != nil {
		t.Fatalf("the commit %s tags: %v", newest, err)
	}
	commit := strings.TrimSpace(string(out))
	shown := 0
	for _, g := range readGuides(t) {
		for _, s := range g.Steps {
			for _, p := range s.Body {
				if p.Code == nil || p.Code.Output == nil {
					continue
				}
				where := fmt.Sprintf("%s.md:%d", g.Slug, p.Code.Output.line)
				for _, m := range shownRelease.FindAllStringSubmatch(p.Code.Output.Text, -1) {
					shown++
					if "v"+m[1] != newest {
						t.Errorf("%s shows oas %s; the newest release is %s", where, m[1], newest)
					}
				}
				for _, m := range shownCommit.FindAllStringSubmatch(p.Code.Output.Text, -1) {
					if !strings.HasPrefix(commit, m[1]) {
						t.Errorf("%s shows commit %s; %s is %.12s", where, m[1], newest, commit)
					}
				}
			}
		}
	}
	if shown == 0 {
		t.Error("no output in the guides shows an oas release; this test holds nothing")
	}
}

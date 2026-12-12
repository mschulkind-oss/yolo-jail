package jailcontent

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestShippedPackBriefingsStayPointers pins Goldfish Layer B for the per-tool pack briefings: each
// is a short pointer (at most three non-blank lines), names an on-demand skill or live command to
// read, and carries no flag or subcommand list. A multi-step workflow belongs in the skill.
func TestShippedPackBriefingsStayPointers(t *testing.T) {
	flag := regexp.MustCompile("`--[a-z]")
	files, err := filepath.Glob("../../packs/*/briefing/*.md")
	if err != nil || len(files) == 0 {
		t.Fatalf("no shipped pack briefings found: %v", err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.TrimSpace(string(b))
		if n := len(strings.Split(text, "\n")); n > 3 {
			t.Errorf("%s: %d lines; keep always-loaded briefings to 1-3 and move the procedure to a skill", f, n)
		}
		if flag.MatchString(text) {
			t.Errorf("%s lists a flag; point at live --help instead", f)
		}
		if !strings.Contains(text, "skill") && !strings.Contains(text, "--help") {
			t.Errorf("%s names neither an on-demand skill nor --help", f)
		}
	}
}

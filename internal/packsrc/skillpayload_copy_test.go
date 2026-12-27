package packsrc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopySkillPayloadRefusesEscapingLinkAndWritesNothing(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "SKILL.md"), []byte("body"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../../../../../etc/passwd", filepath.Join(src, "escape")); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "payload")
	err := CopySkillPayload(src, dst)
	if err == nil {
		t.Fatal("copied a payload whose link escapes the tree")
	}
	if _, statErr := os.Lstat(dst); !os.IsNotExist(statErr) {
		t.Fatalf("refused copy left %s behind: %v", dst, statErr)
	}
	if !strings.Contains(err.Error(), "escape") {
		t.Fatalf("refusal does not name the escaping link: %v", err)
	}
}

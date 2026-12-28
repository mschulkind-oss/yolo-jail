package packsrc

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeSkillPayloadWritableOnCleanup(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(func() {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0o700)
			}
			return nil
		})
	})
}

func TestCopySkillPayloadPreservesContentAndModes(t *testing.T) {
	src := t.TempDir()
	for rel, mode := range map[string]os.FileMode{"plain": 0644, "tool": 0755} {
		if err := os.WriteFile(filepath.Join(src, rel), []byte(rel+" body"), mode); err != nil {
			t.Fatal(err)
		}
	}
	dst := filepath.Join(t.TempDir(), "payload")
	makeSkillPayloadWritableOnCleanup(t, dst)
	if err := CopySkillPayload(src, dst); err != nil {
		t.Fatal(err)
	}
	for rel, wantMode := range map[string]os.FileMode{"plain": 0444, "tool": 0555} {
		info, err := os.Stat(filepath.Join(dst, rel))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != wantMode {
			t.Errorf("%s mode = %o, want %o", rel, got, wantMode)
		}
		body, err := os.ReadFile(filepath.Join(dst, rel))
		if err != nil {
			t.Fatal(err)
		}
		if string(body) != rel+" body" {
			t.Errorf("%s body = %q", rel, body)
		}
	}
}

func TestCopySkillPayloadFileClonePathAndBufferedFallback(t *testing.T) {
	for _, tc := range []struct {
		name      string
		clonePath skillPayloadClonePath
		cloneFile skillPayloadCloneFiles
		pathCalls int
		fileCalls int
	}{
		{
			name: "clone path",
			clonePath: func(src, dst string, mode os.FileMode) (bool, error) {
				in, err := os.Open(src)
				if err != nil {
					return false, err
				}
				defer in.Close()
				out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
				if err != nil {
					return false, err
				}
				if _, err = io.Copy(out, in); err != nil {
					_ = out.Close()
					return false, err
				}
				return true, out.Chmod(mode)
			},
			cloneFile: func(*os.File, *os.File) bool { t.Fatal("file clone used after path clone"); return false },
			pathCalls: 1,
		},
		{
			name:      "file clone",
			clonePath: func(string, string, os.FileMode) (bool, error) { return false, nil },
			cloneFile: func(in, out *os.File) bool {
				_, err := io.Copy(out, in)
				return err == nil
			},
			pathCalls: 1,
			fileCalls: 1,
		},
		{
			name:      "buffered fallback",
			clonePath: func(string, string, os.FileMode) (bool, error) { return false, nil },
			cloneFile: func(*os.File, *os.File) bool { return false },
			pathCalls: 1,
			fileCalls: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srcBase, dstBase := t.TempDir(), t.TempDir()
			if err := os.WriteFile(filepath.Join(srcBase, "payload"), []byte(strings.Repeat("x", 300000)), 0755); err != nil {
				t.Fatal(err)
			}
			pathCalls, fileCalls := 0, 0
			clonePath := func(src, dst string, mode os.FileMode) (bool, error) {
				pathCalls++
				return tc.clonePath(src, dst, mode)
			}
			cloneFile := func(in, out *os.File) bool {
				fileCalls++
				return tc.cloneFile(in, out)
			}
			data := []byte(strings.Repeat("x", 300000))
			if err := copySkillPayloadFileWithClone(srcBase, dstBase, "payload", 0555, data, clonePath, cloneFile); err != nil {
				t.Fatal(err)
			}
			if pathCalls != tc.pathCalls {
				t.Errorf("clone path calls = %d, want %d", pathCalls, tc.pathCalls)
			}
			if fileCalls != tc.fileCalls {
				t.Errorf("clone file calls = %d, want %d", fileCalls, tc.fileCalls)
			}
			got, err := os.ReadFile(filepath.Join(dstBase, "payload"))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 300000 || got[0] != 'x' || got[len(got)-1] != 'x' {
				t.Fatal("copied payload differs")
			}
			info, err := os.Stat(filepath.Join(dstBase, "payload"))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0555 {
				t.Errorf("mode = %o, want 555", info.Mode().Perm())
			}
		})
	}
}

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

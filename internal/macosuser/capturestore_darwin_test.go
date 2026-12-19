//go:build darwin

package macosuser

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Exercise the production script with the inheritable grants a macos-user capture carries.
// A clone must inherit the destination's (empty) ACL, not the source's; clearing ACLs after
// copying would instead risk following a captured symlink and changing a file outside the tree.
func TestStageCaptureScriptDoesNotCarrySourceACLs(t *testing.T) {
	for _, ordinaryCopy := range []bool{false, true} {
		name := "clone"
		if ordinaryCopy {
			name = "ordinary-copy-fallback"
		}
		t.Run(name, func(t *testing.T) {
			root := evalTempDir(t)
			unsealOnCleanup(t, root)
			src := filepath.Join(root, "source")
			mustMkdir(t, src, 0o755)
			run := func(argv []string) string {
				t.Helper()
				out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
				if err != nil {
					t.Fatalf("%v: %v\n%s", argv, err, out)
				}
				return string(out)
			}
			aces := WorkspaceACLAces("everyone")
			for _, kind := range []string{"dir", "file_inherit"} {
				run([]string{chmodBin, "+a", aces[kind], src})
			}
			dir := filepath.Join(src, "tree")
			mustMkdir(t, dir, 0o755)
			file := filepath.Join(dir, "file")
			mustWrite(t, file, "captured bytes", 0o444)
			aceLine := regexp.MustCompile(`(?m)^\s*\d+: `)
			for _, p := range []string{src, dir, file} {
				if out := run([]string{"/bin/ls", "-lde", p}); !aceLine.MatchString(out) {
					t.Fatalf("source fixture has no ACE at %s:\n%s", p, out)
				}
			}

			outside := filepath.Join(root, "outside")
			mustWrite(t, outside, "outside bytes", 0o640)
			run([]string{chmodBin, "+a", aces["file"], outside})
			outsideACL := run([]string{"/bin/ls", "-lde", outside})
			outsideInfo, err := os.Stat(outside)
			if err != nil {
				t.Fatal(err)
			}
			for link, target := range map[string]string{"external": outside, "dangling": outside + "-missing"} {
				if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
					t.Fatal(err)
				}
			}

			staged := filepath.Join(root, "staged")
			for _, leaf := range []string{capturesEntriesLeaf, capturesStagingLeaf} {
				mustMkdir(t, filepath.Join(staged, leaf), 0o755)
			}
			argv := stageCaptureArgv(staged, CaptureEntry{Key: captureKeyA, Source: src})
			if ordinaryCopy {
				// Run the ordinary-copy path even on APFS, where cp would normally clone.
				argv = unclonedForHost(argv)
			}
			run(argv)
			dst := filepath.Join(staged, capturesEntriesLeaf, captureKeyA)
			err = filepath.Walk(dst, func(p string, info os.FileInfo, err error) error {
				if err != nil {
					return err
				}
				if out := run([]string{"/bin/ls", "-lde", p}); aceLine.MatchString(out) {
					t.Errorf("source ACE crossed into %s:\n%s", p, out)
				}
				if info.Mode()&os.ModeSymlink == 0 && info.Mode().Perm()&0o222 != 0 {
					t.Errorf("staged path %s is writable: %v", p, info.Mode())
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			copied := filepath.Join(dst, "tree", "file")
			if body, err := os.ReadFile(copied); err != nil || string(body) != "captured bytes" {
				t.Fatalf("staged bytes = %q, %v", body, err)
			}
			sourceInfo, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			copiedInfo, err := os.Stat(copied)
			if err != nil {
				t.Fatal(err)
			}
			if os.SameFile(sourceInfo, copiedInfo) {
				t.Error("staged file is a hardlink of the source")
			}
			for _, link := range []string{"external", "dangling"} {
				got, err := os.Readlink(filepath.Join(dst, "tree", link))
				want, _ := os.Readlink(filepath.Join(dir, link))
				if err != nil || got != want {
					t.Errorf("staged link %s = %q, %v; want %q", link, got, err, want)
				}
			}
			if got := run([]string{"/bin/ls", "-lde", outside}); got != outsideACL {
				t.Errorf("staging changed the external symlink target's ACL:\nbefore: %s\nafter: %s", outsideACL, got)
			}
			if info, err := os.Stat(outside); err != nil || info.Mode() != outsideInfo.Mode() {
				t.Errorf("staging changed the external symlink target's mode: %v", err)
			}
			if out := run([]string{"/bin/ls", "-lde", file}); !strings.Contains(out, "inherited") {
				t.Errorf("staging changed the source's inherited ACL:\n%s", out)
			}
		})
	}
}

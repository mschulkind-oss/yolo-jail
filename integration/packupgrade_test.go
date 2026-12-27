package integration

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// packupgrade_test.go is the container-level integration test for `yolo pack upgrade`
// (docs/reference/program-delivery/live-pack-program-upgrade.md LPU-D1..LPU-D6): inside a running jail, `yolo pack
// upgrade <pack>` dials the loopback-TLS host doorway, runs sealed builds, hits capture.Store on
// unchanged revisions, atomically swaps the binary into ~/.yolo/bin/live, and refuses raw host
// paths via the host-filesystem read fence.

func TestPackUpgradeLiveInRunningJail(t *testing.T) {
	requireJail(t)
	const pack, bin = "packupfx", "packupfx-tool"

	root := t.TempDir()
	src := filepath.Join(root, "tools", "x")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "VERSION"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	build := `printf '#!/bin/sh\necho tool-v%s\n' "$(cat VERSION)" > x`
	buildJSON := strings.ReplaceAll(strings.ReplaceAll(build, `\`, `\\`), `"`, `\"`)
	if err := os.WriteFile(filepath.Join(root, "pack.json"), []byte(`{"name":"`+pack+`","contributes":[`+
		`{"kind":"program","bin":"`+bin+`","via":"pack","from":"tools/x","build":"`+buildJSON+`","run":"x"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	packHome(t, `{"packs": [{"source": "file://`+root+`", "name": "`+pack+`"}]}`)
	withPrivateFixtureYoloStore(t)

	ws := t.TempDir()
	// 1. Fence refusal inside the jail.
	rFence := runCommand(t, ws, append(jailRunArgs(), "--", "yolo", "pack", "upgrade", "/etc/passwd"), withHostSemantics())
	if rFence.rc != 2 {
		t.Fatalf("in-jail fence rc = %d, want 2\nstdout:\n%s\nstderr:\n%s", rFence.rc, rFence.stdout, rFence.stderr)
	}

	// 2. Live upgrade inside a running jail: sealed build -> atomic swap -> immediate exec.
	rLive := runCommand(t, ws, append(jailRunArgs(), "--", "sh", "-c",
		"yolo pack upgrade "+pack+" && "+bin+" && yolo pack upgrade "+pack), withHostSemantics())
	out := rLive.combined()
	t.Logf("live upgrade output:\n%s", out)
	if rLive.rc != 0 {
		t.Fatalf("in-jail live upgrade failed (rc %d)", rLive.rc)
	}
	if !strings.Contains(out, "tool-v1") {
		t.Errorf("expected upgraded binary output tool-v1, got:\n%s", out)
	}
	if !strings.Contains(out, "capture cache hit") {
		t.Errorf("expected second upgrade in same jail to hit capture cache, got:\n%s", out)
	}
}

// TestPackUpgradeCompanionFilesLiveInRunningJail is the end-to-end proof for companion `files`
// in a live upgrade (docs/design/live-pack-upgrade-coherence.md OQ-LPU1, OQ-LPU2): a pack ships a
// program whose binary checks `~/.local/share/<pack>/support-revision` and a `kind = "files"` tree
// landing there. Bumping both in the source and running `yolo pack upgrade <pack>` inside the same
// running jail swaps the binary and the companion files together, with no `yolo stop && yolo`. The
// booted pack tree (`pack-trees/.live` and `pack-trees/<gen>`) stays byte-for-byte unchanged, and an
// in-jail `yolo pack upgrade --all` exits 2 with the refusal from packUpgrade.
func TestPackUpgradeCompanionFilesLiveInRunningJail(t *testing.T) {
	requireJail(t)
	const pack, bin = "packcompfx", "packcompfx-tool"
	const releaseLive, releasePost = "release-companion-live", "release-companion-post"

	root := t.TempDir()
	tool := filepath.Join(root, "tools", "x")
	share := filepath.Join(root, "share")
	for _, d := range []string{tool, share} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeRev := func(rev string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(tool, "VERSION"), []byte(rev+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(share, "support-revision"), []byte(rev+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeRev("1")
	// The binary reads the companion marker through the same $HOME path the jail sees.
	build := `printf '#!/bin/sh\necho tool-v%s\necho support-$(cat "$HOME/.local/share/` + pack + `/support-revision")\n' "$(cat VERSION)" > x`
	buildJSON := strings.ReplaceAll(strings.ReplaceAll(build, `\`, `\\`), `"`, `\"`)
	if err := os.WriteFile(filepath.Join(root, "pack.json"), []byte(`{"name":"`+pack+`","contributes":[`+
		`{"kind":"program","bin":"`+bin+`","via":"pack","from":"tools/x","build":"`+buildJSON+`","run":"x"},`+
		`{"kind":"files","from":"share","into":".local/share/`+pack+`"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	packHome(t, `{"packs": [{"source": "file://`+root+`", "name": "`+pack+`"}]}`)
	withPrivateFixtureYoloStore(t)

	dir := writeProject(t, "{}")
	cname := jailName(dir)
	script := fmt.Sprintf(`set -u
yolo pack upgrade %[1]s; echo "PRE-UPGRADE-RC=$?"
echo "BOOT-REV=$(cat "$HOME/.local/share/%[1]s/support-revision")"
echo "READY-$((40+2))"
for _ in $(seq 1 1200); do [ -f /workspace/%[3]s ] && break; sleep 0.5; done
yolo pack upgrade %[1]s; echo "LIVE-UPGRADE-RC=$?"
echo "LIVE-REV=$(cat "$HOME/.local/share/%[1]s/support-revision")"
echo "LIVE-BIN-$((40+2))-BEGIN"
%[2]s
echo "LIVE-BIN-$((40+2))-END"
yolo pack upgrade --all %[1]s; echo "ALL-RC=$?"
echo "DONE-$((40+2))"
for _ in $(seq 1 1200); do [ -f /workspace/%[4]s ] && break; sleep 0.5; done
`, pack, bin, releaseLive, releasePost)
	run := startYoloBackground(t, "companion upgrade", dir, script)
	t.Cleanup(func() {
		writeRelease(t, dir, releaseLive)
		writeRelease(t, dir, releasePost)
	})

	awaitOutput(t, run, regexp.MustCompile(`READY-42`))
	if out := run.combined(); !strings.Contains(out, "PRE-UPGRADE-RC=0") || !strings.Contains(out, "BOOT-REV=1") {
		t.Fatalf("booted jail is not at revision 1:\n%s", out)
	}
	before := packTreeSnapshot(t, cname)

	// The host bumps the source; the jail's upgrade rebuilds it and swaps the binary and files together.
	writeRev("2")
	writeRelease(t, dir, releaseLive)
	awaitOutput(t, run, regexp.MustCompile(`DONE-42`))
	after := packTreeSnapshot(t, cname)
	if diff := packTreeDiff(before, after); diff != "" {
		t.Fatalf("booted pack tree changed during live upgrade:\n%s", diff)
	}
	writeRelease(t, dir, releasePost)
	if rc := run.wait(t, jailTimeout()); rc != 0 {
		t.Fatalf("running jail exited %d:\n%s", rc, run.combined())
	}

	out := run.combined()
	t.Logf("companion live upgrade output:\n%s", out)
	if !strings.Contains(out, "LIVE-UPGRADE-RC=0") {
		t.Fatalf("in-jail live upgrade failed:\n%s", out)
	}
	if !strings.Contains(out, "BOOT-REV=1") || !strings.Contains(out, "LIVE-REV=2") {
		t.Errorf("companion support-revision did not move 1 -> 2 in the running jail:\n%s", out)
	}
	bodyOf := func(begin, end string) string {
		_, rest, ok := strings.Cut(out, begin+"\n")
		if !ok {
			return ""
		}
		body, _, _ := strings.Cut(rest, end)
		return body
	}
	if got, want := bodyOf("LIVE-BIN-42-BEGIN", "LIVE-BIN-42-END"), "tool-v2\nsupport-2\n"; got != want {
		t.Errorf("upgraded binary output = %q, want %q (binary and companion files must move together)", got, want)
	}
	if !strings.Contains(out, "ALL-RC=2") || !strings.Contains(out, "refused inside a jail") {
		t.Errorf("in-jail `yolo pack upgrade --all` was not refused with exit 2:\n%s", out)
	}
}

// packTreeSnapshot records every entry under the jail's pack-trees root (files by mode and content
// hash, directories by mode, symlinks by target) so a live upgrade can prove it wrote nothing there.
func packTreeSnapshot(t *testing.T, cname string) map[string]string {
	t.Helper()
	root := paths.PackTreeRoot(cname)
	snap := map[string]string{}
	err := filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			snap[rel] = "symlink:" + target
		case info.IsDir():
			snap[rel] = fmt.Sprintf("dir:%o", info.Mode().Perm())
		case info.Mode().IsRegular():
			body, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			snap[rel] = fmt.Sprintf("file:%o:%x", info.Mode().Perm(), sha256.Sum256(body))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot pack-trees %s: %v", root, err)
	}
	if _, ok := snap[".live"]; !ok {
		t.Fatalf("pack-trees %s has no .live record to hold immutable", root)
	}
	return snap
}

// packTreeDiff names every path whose snapshot entry differs; "" means byte-for-byte equal.
func packTreeDiff(before, after map[string]string) string {
	var lines []string
	for k, v := range before {
		if got, ok := after[k]; !ok {
			lines = append(lines, "removed "+k)
		} else if got != v {
			lines = append(lines, "changed "+k)
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok {
			lines = append(lines, "added "+k)
		}
	}
	return strings.Join(lines, "\n")
}

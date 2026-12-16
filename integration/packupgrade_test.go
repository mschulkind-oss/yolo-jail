package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// packupgrade_test.go is the container-level integration test for `yolo pack upgrade`
// (docs/design/live-pack-program-upgrade.md LPU-D1..LPU-D6): inside a running jail, `yolo pack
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

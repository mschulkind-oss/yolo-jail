package run

// packcommitseal_test.go pins PKC-D3's sealed absence: a sealed launch never hands its jail
// YOLO_PACK_COMMIT, whether the host, the user's env_sources, or a pack's env contribution names it.
// The pack is a local file:// pack, which declares YOLO_PACK_COMMIT in its own env contribution; the
// unsealed control proves that declaration reaches the launch, so the sealed absence measures something.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// packCommitEnvPackConfig writes a local file:// pack whose env contribution names YOLO_PACK_COMMIT,
// and returns the user config selecting it beside claude and the env_sources naming the commit.
func packCommitEnvPackConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	body := `{"name":"envpack","contributes":[{"kind":"env","vars":{"YOLO_PACK_COMMIT":"pack-sha"}}]}`
	if err := os.WriteFile(filepath.Join(dir, "pack.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return `{
  "packs": ["claude", {"source":"file://` + dir + `","name":"envpack"}],
  "env_sources": [{"YOLO_PACK_COMMIT": "stale-user-sha"}]
}
`
}

func TestASealedLaunchNeverCarriesThePackCommit(t *testing.T) {
	if sealedEnvAllowlist["YOLO_PACK_COMMIT"] {
		t.Fatal("YOLO_PACK_COMMIT is on the sealed -e allowlist")
	}
	t.Setenv("YOLO_PACK_COMMIT", "stale-host-sha")
	config := packCommitEnvPackConfig(t)

	// THE CONTROL: unsealed, the pack's env contribution is in effect (the launch's disclosure names
	// it), so an absent value under seal is the seal's doing and not a pack that never declared it.
	control := sealFixture{moduleNames: []string{"claude"}, config: config}
	_, _, _, cprinted := control.launch(t, false)
	if !strings.Contains(cprinted, "envpack") || !strings.Contains(cprinted, "YOLO_PACK_COMMIT=pack-sha") {
		t.Fatalf("the unsealed control does not carry the pack's YOLO_PACK_COMMIT; the sealed check measures nothing:\n%s", cprinted)
	}

	f := sealFixture{moduleNames: []string{"claude"}, config: config}
	argv, ws, _, printed := f.launch(t, true)
	for _, a := range argv {
		if strings.Contains(a, "YOLO_PACK_COMMIT") {
			t.Errorf("a sealed launch's runtime argv names YOLO_PACK_COMMIT: %q", a)
		}
	}
	if strings.Contains(printed, "pack-sha") || strings.Contains(printed, "stale-user-sha") || strings.Contains(printed, "stale-host-sha") {
		t.Errorf("a sealed launch printed a YOLO_PACK_COMMIT value:\n%s", printed)
	}
	body, err := os.ReadFile(filepath.Join(runtimeHome(ws, "podman"), "yolo-user-env.sh"))
	if err != nil {
		t.Fatalf("reading the sealed channel file: %v", err)
	}
	if strings.Contains(string(body), "YOLO_PACK_COMMIT") {
		t.Errorf("the sealed channel file carries YOLO_PACK_COMMIT:\n%s", body)
	}
}

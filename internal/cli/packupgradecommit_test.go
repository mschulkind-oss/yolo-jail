package cli

import (
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

// An explicit remote reference's resolved commit lands on both the resolved pack and the loaded pack
// (PKC-D2 / c2), so the upgrade's pack-tree build exports it as YOLO_PACK_COMMIT.
//
// This drives resolvePackForUpgrade itself through its explicit remote-reference branch, with the
// fetch and the store resolve swapped for a controlled resolver. Dropping the commit at that branch,
// or routing around it, fails this test.
func TestResolvePackForUpgradeRemoteRefCarriesTheFetchedCommit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	const sha = "0123456789abcdef0123456789abcdef01234567"
	root := t.TempDir()
	fetched, resolvedCalls := 0, 0
	oldFetch, oldResolve := fetchRemotePackRefForUpgrade, resolveRemotePackForUpgrade
	t.Cleanup(func() { fetchRemotePackRefForUpgrade, resolveRemotePackForUpgrade = oldFetch, oldResolve })
	fetchRemotePackRefForUpgrade = func(string, packsrc.RefreshPack) error {
		fetched++
		return nil
	}
	resolveRemotePackForUpgrade = func(_ string, _ packsrc.Addr, name string) (*packsrc.Resolved, error) {
		resolvedCalls++
		if name != "tillr" {
			t.Errorf("resolved name = %q, want the address's display name \"tillr\"", name)
		}
		return &packsrc.Resolved{Root: root, Commit: sha}, nil
	}

	pack, err := resolvePackForUpgrade("git+https://example.invalid/x.git//tillr?ref=main",
		t.TempDir(), t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("resolvePackForUpgrade: %v", err)
	}
	if fetched != 1 || resolvedCalls != 1 {
		t.Fatalf("the remote branch ran fetch %d times and resolve %d times, want once each", fetched, resolvedCalls)
	}
	if pack.Commit != sha {
		t.Errorf("Pack.Commit = %q, want the fetched commit %q", pack.Commit, sha)
	}
	if pack.Root != root {
		t.Errorf("Pack.Root = %q, want %q", pack.Root, root)
	}
}

// The helper the remote branch builds its resolution with records the commit on both shapes.
func TestRemoteUpgradeResolutionCarriesTheFetchedCommit(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	res := &packsrc.Resolved{Root: t.TempDir(), Commit: sha}
	entry, resolved := remoteUpgradeResolution("gp", "git+https://example.invalid/x.git//tillr?ref=main", res)
	if resolved.Commit != sha || resolved.Pack == nil || resolved.Pack.Commit != sha {
		t.Errorf("ResolvedPack.Commit = %q, Pack.Commit = %q, want %q on both", resolved.Commit, resolved.Pack.Commit, sha)
	}
	if resolved.Pack.Root != res.Root || resolved.Pack.Name != "gp" || entry.Name != "gp" {
		t.Errorf("entry %+v / pack %+v do not name the resolved root", entry, resolved.Pack)
	}
}

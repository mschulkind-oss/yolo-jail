package integration

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// TestMacosUserANormalExitLeavesNoStagedPackTree is the guest pack tree's cleanup measured on a
// Mac (docs/reference/macos-user-provisioning.md, "The guest pack tree"). A launch whose pack tree is
// content-keyed (JD-14) keeps it cached across the exit, silently, for `yolo prune --apply` to reclaim;
// a launch that stages anything else removes its tree on the way out, as the host user. Either way
// the exit says nothing about it, and leaves no unkeyed tree behind.
func TestMacosUserANormalExitLeavesNoStagedPackTree(t *testing.T) {
	requireMacosUser(t)
	packHome(t, `{"packs": ["claude"]}`)
	ws := macosUserWorkspace(t, `{}`)
	packs := filepath.Join(macosuser.StateDir(), "packs")
	before := dirNames(t, packs)

	r := runMacosUser(t, ws, `/bin/sh -c 'id -un'`)
	if r.rc != 0 || !strings.Contains(r.stdout, macosuser.SandboxUser) {
		t.Fatalf("the launch did not run the command as %s (rc %d):\n%s", macosuser.SandboxUser, r.rc, r.combined())
	}
	for _, said := range []string{"Kept guest pack tree", "Retaining guest pack tree", "Could not remove guest pack tree"} {
		if strings.Contains(r.combined(), said) {
			t.Errorf("a normal exit said %q:\n%s", said, r.combined())
		}
	}
	assertContentKeyedTreeKept(t, ws, packs, before)
}

// TestMacosUserATrueSessionKeepsNoPackTree is `yolo -- true`, the shortest session there is: it
// says nothing about its guest pack tree, and keeps only the content-keyed (JD-14) cache entry.
func TestMacosUserATrueSessionKeepsNoPackTree(t *testing.T) {
	requireMacosUser(t)
	packHome(t, `{"packs": ["claude"]}`)
	ws := macosUserWorkspace(t, `{}`)
	packs := filepath.Join(macosuser.StateDir(), "packs")
	before := dirNames(t, packs)

	r := runMacosUser(t, ws, `true`)
	if r.rc != 0 {
		t.Fatalf("`yolo -- true` failed (rc %d):\n%s", r.rc, r.combined())
	}
	for _, said := range []string{"Kept guest pack tree", "Could not remove guest pack tree"} {
		if strings.Contains(r.combined(), said) {
			t.Errorf("`yolo -- true` said %q:\n%s", said, r.combined())
		}
	}
	assertContentKeyedTreeKept(t, ws, packs, before)
}

// TestMacosUserASessionsLingeringProcessDoesNotKeepItsPackTree is the maintainer's report on
// `yolo -- pi --version`: a session that leaves a sandbox-account process running past the
// launch's few-second wait. A content-keyed tree (JD-14) is cached rather than handed to the
// pack-tree reaper, so the lingering process neither blocks the exit nor triggers a background removal.
func TestMacosUserASessionsLingeringProcessDoesNotKeepItsPackTree(t *testing.T) {
	requireMacosUser(t)
	packHome(t, `{"packs": ["claude"]}`)
	ws := macosUserWorkspace(t, `{}`)
	packs := filepath.Join(macosuser.StateDir(), "packs")
	before := dirNames(t, packs)

	// Orphaned onto launchd, outliving the session by several seconds, holding no pipe of it.
	// HUP ignored, so a session run on a terminal does not end it with the session's group.
	r := runMacosUser(t, ws, `( trap '' HUP; /bin/sleep 8 </dev/null >/dev/null 2>&1 & ); true`)
	if r.rc != 0 {
		t.Fatalf("the session failed (rc %d):\n%s", r.rc, r.combined())
	}
	if strings.Contains(r.combined(), "Kept guest pack tree") {
		t.Errorf("a lingering process kept the session's pack tree:\n%s", r.combined())
	}
	if strings.Contains(r.combined(), "removed in the background") {
		t.Errorf("the launch handed a content-keyed (JD-14) tree to the reaper:\n%s", r.combined())
	}
	assertContentKeyedTreeKept(t, ws, packs, before)
}

// assertContentKeyedTreeKept checks what a launch in workspace leaves in packs: its own
// content-keyed (JD-14) tree, kept for `yolo prune --apply`; no other tree it staged; and no cached
// tree it did not own removed.
//
// The launch's tree is found by name, since its content key is not computed here. StagedPackTreeRoot
// names it <cname>.sha256-<key>, where cname is runtime.FromWorkspace(workspace) with an optional
// "-<setup>" suffix (macosuser's cnameFor). The workspace is minted fresh per test, so nothing an
// earlier launch staged carries this prefix: a tree under it after the launch is the launch's own,
// and a launch that created and then deleted its tree leaves none, however many unrelated entries survive.
func assertContentKeyedTreeKept(t *testing.T, workspace, packs string, before []string) {
	t.Helper()
	prefix := runtime.FromWorkspace(workspace)
	if prefix == "" {
		t.Fatalf("no jail name for workspace %s, so its pack tree cannot be found", workspace)
	}
	entries, _ := os.ReadDir(packs)
	own := 0
	var cachedBefore []string
	for _, name := range before {
		if strings.Contains(name, "sha256-") {
			cachedBefore = append(cachedBefore, name)
		}
	}
	present := make(map[string]bool, len(entries))
	for _, e := range entries {
		name := e.Name()
		present[name] = true
		if !strings.Contains(name, "sha256-") && !slices.Contains(before, name) {
			t.Errorf("the launch left a non-content-keyed pack tree behind: %s", filepath.Join(packs, name))
		}
		if strings.HasPrefix(name, prefix) && strings.Contains(name, "sha256-") {
			own++
		}
	}
	for _, name := range cachedBefore {
		if !present[name] {
			t.Errorf("the launch removed a content-keyed (JD-14) pack tree it did not own: %s", filepath.Join(packs, name))
		}
	}
	if own == 0 {
		t.Errorf("the launch's own content-keyed (JD-14) pack tree (%s*.sha256-*) is not kept in %s for `yolo prune --apply`",
			prefix, packs)
	}
}

// dirNames lists dir's entries; an absent dir has none.
func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("listing %s: %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

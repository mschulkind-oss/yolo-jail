package stores

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestLeafOwnershipMatchesTheInventory pins the one derivation the warning and the inventory share
// (SB-D7): for the same fixture, the owner and reclaim command LeafOwnership gives each state child,
// cache subdir, and the mise store equal the row Inventory returns for it, on podman and on macos-user.
// The named rows must exist, so a fixture that stops producing one fails rather than passing empty.
func TestLeafOwnershipMatchesTheInventory(t *testing.T) {
	for _, rt := range []string{"podman", macosUserRuntime} {
		t.Run(rt, func(t *testing.T) {
			o, _ := ownershipFixture(t)
			o.SelectedRuntime = func() string { return rt }
			o.IsMacOS = func() bool { return rt == macosUserRuntime }
			writeFile(t, filepath.Join(o.GlobalCache(), "images", "f"), 10)
			rep := Inventory(o)

			required := []string{"state.broker", "state.stores", "state.build", "state.containers",
				"state.image-delivery", "cache.images"}
			if rt != macosUserRuntime {
				// A Mac has no external mise_store row (externalMiseStores is Linux-only).
				required = append(required, "mise_store")
			}
			for _, key := range required {
				if !hasKey(rep, key) {
					t.Fatalf("%s: fixture produced no %q row", rt, key)
				}
			}
			checked := 0
			for _, s := range rep.Stores {
				var section, name string
				switch {
				case s.Key == "mise_store":
					section = "mise"
				case strings.HasPrefix(s.Key, "state.") && !s.Aggregate:
					section, name = "state", strings.TrimPrefix(s.Key, "state.")
				case strings.HasPrefix(s.Key, "cache.") && s.Section == SectionCache:
					section, name = "cache", strings.TrimPrefix(s.Key, "cache.")
				default:
					continue
				}
				owner, reclaim := LeafOwnership(o, section, name)
				if owner != s.Owner || reclaim != s.ReclaimCommand {
					t.Errorf("%s %s: probe names %q / %q, inventory names %q / %q",
						rt, s.Key, owner, reclaim, s.Owner, s.ReclaimCommand)
				}
				checked++
			}
			if checked == 0 {
				t.Fatalf("%s: no leaf rows compared", rt)
			}
		})
	}
}

// TestLeafOwnershipNamesTheMacOSUserPassOnMacOSUser: on macos-user the container-only reclaimers name
// the Apple Container prune, which is the command that runs them, and the Mac's shared mise store is
// the user's with no command (yolo does not reclaim it there).
func TestLeafOwnershipNamesTheMacOSUserPassOnMacOSUser(t *testing.T) {
	o, _ := ownershipFixture(t)
	o.SelectedRuntime = func() string { return macosUserRuntime }
	o.IsMacOS = func() bool { return true }
	owner, reclaim := LeafOwnership(o, "state", "build")
	if owner != "yolo" || reclaim != "YOLO_SETUP=apple-container-self "+pruneApply {
		t.Errorf("build on macos-user = %q / %q, want yolo / the apple-container-self prune", owner, reclaim)
	}
	owner, reclaim = LeafOwnership(o, "mise", "")
	if owner != "user" || reclaim != "" {
		t.Errorf("mise store on a Mac = %q / %q, want user / none", owner, reclaim)
	}
}

// TestLeafOwnershipNeverClaimsYoloBookkeeping: yolo's broker and sample ledger are yolo's own,
// self-bounded, with no reclaim command, and an unknown state child is the user's.
func TestLeafOwnershipNeverClaimsYoloBookkeeping(t *testing.T) {
	o, _ := ownershipFixture(t)
	for _, name := range []string{"broker", "stores"} {
		if owner, reclaim := LeafOwnership(o, "state", name); owner != "yolo" || reclaim != "" {
			t.Errorf("state/%s = %q / %q, want yolo / none", name, owner, reclaim)
		}
	}
	if owner, reclaim := LeafOwnership(o, "state", "some-unknown-dir"); owner != "user" || reclaim != "" {
		t.Errorf("unknown state dir = %q / %q, want user / none", owner, reclaim)
	}
}

func hasKey(rep Report, key string) bool {
	for _, s := range rep.Stores {
		if s.Key == key {
			return true
		}
	}
	return false
}

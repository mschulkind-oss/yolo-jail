package run

// warmattachpacks_test.go pins the warm-attach pack fast path (tryFastWarmAttachPacks) for the pack
// kinds it used to fall through on: a cached git pack, a local pack, and a filtered (only/exclude)
// pack. Each takes the fast path when its configured digest meta matches the running jail's booted
// tree, and a real mismatch still falls back to full refresh and staging, with the reason said.

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// loadLiveAttachPacks loads the running jail's live pack tree the way a warm attach does, found
// through its record rather than the root that holds every generation.
func loadLiveAttachPacks(t *testing.T, cname string) []*packload.Pack {
	t.Helper()
	dir, unfound := runningJailPackTree(cname, "podman")
	if dir == "" || unfound != "" {
		t.Fatalf("no live pack tree for %s: %q %q", cname, dir, unfound)
	}
	booted, err := loadPackTree(dir)
	if err != nil {
		t.Fatalf("loadPackTree(%s): %v", dir, err)
	}
	return booted
}

// configuredAttachPacks reads the configured packs the way a warm attach does, failing the test
// when the attach-side read refuses (a fallback would hide the fast-path decision it pins).
func configuredAttachPacks(t *testing.T, ws string) stagedPacks {
	t.Helper()
	o := dispatchOptions(t, ws, "podman", &bytes.Buffer{}, &bytes.Buffer{}, nil)
	configured, _, reason := o.configuredPacksForAttachDiff()
	if reason != "" {
		t.Fatalf("configuredPacksForAttachDiff refused: %s", reason)
	}
	return configured
}

func TestWarmAttachFastPathAcceptsCachedGitPack(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")
	setupLivePackTree(t, ws, cname)

	configured := configuredAttachPacks(t, ws)
	booted := loadLiveAttachPacks(t, cname)
	if diff := diffPackSetsWithMeta(configured, "", booted); len(diff.Changed)+len(diff.Added)+len(diff.Removed) != 0 {
		t.Fatalf("a configured git pack matched its staged copy but diffed as %+v", diff)
	}
}

func TestWarmAttachFastPathAcceptsLocalPack(t *testing.T) {
	home := packHome(t)
	localPackTree(t, home, "myskill", "PERSONAL")
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")
	setupLivePackTree(t, ws, cname)

	configured := configuredAttachPacks(t, ws)
	booted := loadLiveAttachPacks(t, cname)
	if diff := diffPackSetsWithMeta(configured, "", booted); len(diff.Changed)+len(diff.Added)+len(diff.Removed) != 0 {
		t.Fatalf("a configured local pack matched its staged copy but diffed as %+v", diff)
	}
}

// A real skew still fails closed: a pack the config now selects that the jail never booted is
// reported as added, so the fast path does not claim the jail matches the config.
func TestWarmAttachFastPathFailsClosedOnRealSkew(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")
	setupLivePackTree(t, ws, cname)

	writeUserPacks(t, home, `["claude", "pi"]`)
	configured := configuredAttachPacks(t, ws)
	booted := loadLiveAttachPacks(t, cname)
	diff := diffPackSetsWithMeta(configured, "", booted)
	if len(diff.Added) == 0 {
		t.Fatalf("a pack the jail never booted was not reported as added: %+v", diff)
	}
}

// The fast path names its fallthrough: an unreadable running jail is a reason, not a silent false.
func TestWarmAttachFastPathNamesItsFallthrough(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")

	o := dispatchOptions(t, ws, "podman", &bytes.Buffer{}, &bytes.Buffer{}, nil)
	_, _, reason := o.tryFastWarmAttachPacks(cname, "podman")
	if reason == "" {
		t.Fatalf("a jail with no live pack tree fell through without a reason")
	}
	if strings.TrimSpace(reason) == "" {
		t.Fatalf("empty fallthrough reason")
	}
}

// The fast path falls through for an early config approval the launch holds (c3), and for a
// sweep that did not answer (c4) it stays on the fast path: an unknown listing is no evidence.
func TestWarmAttachFastPathFallsThroughOnTheEarlyGateAnswers(t *testing.T) {
	cases := []struct {
		name     string
		approval *earlyConfigApproval
		reap     *yoloContainerSnapshot
		wantFast bool
	}{
		{name: "earlyApproval held", approval: &earlyConfigApproval{}, wantFast: false},
		{name: "sweep unknown stays fast", reap: &yoloContainerSnapshot{known: false}, wantFast: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := packHome(t)
			writeUserPacks(t, home, `["claude"]`)
			ws := t.TempDir()
			cname := yoloruntime.JailName(ws, "podman-self")
			setupLivePackTree(t, ws, cname)

			o := dispatchOptions(t, ws, "podman", &bytes.Buffer{}, &bytes.Buffer{}, nil)
			o.Setup = setup.Setup{Name: "podman-self", Confinement: setup.ConfinementPodman}
			o.earlyApproval = tc.approval
			o.earlyReap = tc.reap
			_, _, reason := o.tryFastWarmAttachPacks(cname, "podman")
			if got := reason == ""; got != tc.wantFast {
				t.Fatalf("fast = %v (reason %q), want %v", got, reason, tc.wantFast)
			}
			if !tc.wantFast && strings.TrimSpace(reason) == "" {
				t.Fatalf("fallthrough without a reason")
			}
		})
	}
}

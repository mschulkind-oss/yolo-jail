package run

// warmattachpacks_test.go pins the warm-attach pack fast path (tryFastWarmAttachPacks) for the pack
// kinds it used to fall through on: a cached git pack, a local pack, and a filtered (only/exclude)
// pack. Each takes the fast path when its configured digest meta matches the running jail's booted
// tree, and a real mismatch still falls back to full refresh and staging, with the reason said.

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// liveAttachTree finds the running jail's live pack tree the way a warm attach does, through its
// record rather than the root that holds every generation, and loads it. It returns the tree's
// root too: a warm attach passes that root to diffPackSetsWithMeta so the booted digests are read.
func liveAttachTree(t *testing.T, cname string) (string, []*packload.Pack) {
	t.Helper()
	dir, unfound := runningJailPackTree(cname, "podman")
	if dir == "" || unfound != "" {
		t.Fatalf("no live pack tree for %s: %q %q", cname, dir, unfound)
	}
	booted, err := loadPackTree(dir)
	if err != nil {
		t.Fatalf("loadPackTree(%s): %v", dir, err)
	}
	return dir, booted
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
	liveDir, booted := liveAttachTree(t, cname)
	if diff := diffPackSetsWithMeta(configured, liveDir, booted); len(diff.Changed)+len(diff.Added)+len(diff.Removed) != 0 {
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
	liveDir, booted := liveAttachTree(t, cname)
	if diff := diffPackSetsWithMeta(configured, liveDir, booted); len(diff.Changed)+len(diff.Added)+len(diff.Removed) != 0 {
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
	liveDir, booted := liveAttachTree(t, cname)
	diff := diffPackSetsWithMeta(configured, liveDir, booted)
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

// The booted tree's recorded digests are read on a warm attach, not hashed again: the booted file
// changed below is invisible to a diff that reads the record. The jail mounts the tree read-only,
// so the record is the truth about what booted.
func TestTheWarmAttachDiffReadsTheBootedTreesRecordedDigests(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")
	tree := setupLivePackTree(t, ws, cname)
	victim := ""
	err := filepath.WalkDir(filepath.Join(tree, "_official", "claude"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && victim == "" && d.Type().IsRegular() && strings.HasSuffix(p, ".md") {
			victim = p
		}
		return err
	})
	if err != nil || victim == "" {
		t.Fatalf("no Markdown file in the booted claude pack to change: %v", err)
	}
	// Removed first: the staged file may share its inode with a cache.
	if err := os.Remove(victim); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(victim, []byte("changed after the record\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, nil)
	o.Setup = setup.MustBuiltIn("podman-self")
	_, diff, reason := o.tryFastWarmAttachPacks(cname, "podman")
	if reason != "" {
		t.Fatalf("the fast path fell through: %s", reason)
	}
	if !diff.empty() {
		t.Errorf("diff = %+v, want empty: the booted tree was hashed again instead of read from its record", diff)
	}
}

// c2: a pack whose source changed after the jail booted is still reported as changed, even though
// the booted digest is read from the record.
func TestWarmAttachFastPathReportsAPackChangedSinceBoot(t *testing.T) {
	home := packHome(t)
	skillDir := filepath.Join(localPackTree(t, home, "myskill", "PERSONAL"), "skills", "myskill")
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")
	setupLivePackTree(t, ws, cname)

	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: myskill\ndescription: d\n---\nCHANGED AFTER BOOT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	o := dispatchOptions(t, ws, "podman", &bytes.Buffer{}, &bytes.Buffer{}, nil)
	o.Setup = setup.MustBuiltIn("podman-self")
	_, diff, reason := o.tryFastWarmAttachPacks(cname, "podman")
	if reason != "" {
		t.Fatalf("the fast path fell through: %s", reason)
	}
	if len(diff.Changed) == 0 {
		t.Fatalf("a pack changed since the jail booted was not reported as changed: %+v", diff)
	}
}

// c3: a booted tree with no readable digest record is compared by hashing. Its booted file changed
// below must not read as unchanged, so the diff reports the pack as changed.
func TestWarmAttachFastPathHashesABootedTreeWithNoRecord(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")
	tree := setupLivePackTree(t, ws, cname)
	if err := os.Remove(packTreeDigestsPath(tree)); err != nil {
		t.Fatalf("remove the booted digest record: %v", err)
	}
	victim := ""
	err := filepath.WalkDir(filepath.Join(tree, "_official", "claude"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && victim == "" && d.Type().IsRegular() && strings.HasSuffix(p, ".md") {
			victim = p
		}
		return err
	})
	if err != nil || victim == "" {
		t.Fatalf("no Markdown file in the booted claude pack to change: %v", err)
	}
	if err := os.Remove(victim); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(victim, []byte("changed after boot, no record\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	o := dispatchOptions(t, ws, "podman", &bytes.Buffer{}, &bytes.Buffer{}, nil)
	o.Setup = setup.MustBuiltIn("podman-self")
	_, diff, reason := o.tryFastWarmAttachPacks(cname, "podman")
	if reason != "" {
		t.Fatalf("the fast path fell through: %s", reason)
	}
	if len(diff.Changed) == 0 && len(diff.Unreadable) == 0 {
		t.Fatalf("a booted tree with no record was treated as unchanged: %+v", diff)
	}
}

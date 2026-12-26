package run

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// tcNowRun is the clock the tree-copy fixtures age against.
var tcNowRun = time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

// treeCopyAt writes a verified machine-wide tree copy for slug/name, backdated to age.
func treeCopyAt(t *testing.T, root, slug, name string, age time.Duration) string {
	t.Helper()
	dir := filepath.Join(root, slug, name)
	if err := os.MkdirAll(filepath.Join(dir, "tree"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tree", "f"), []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lease"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"format": "tree-copy/3", "key": slug})
	stamp := filepath.Join(dir, "stamp")
	if err := os.WriteFile(stamp, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	when := tcNowRun.Add(-age)
	for _, p := range []string{stamp, dir} {
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// treeCopyOptions points HOME at a fresh tree and returns the options plus the shared root.
func treeCopyOptions(t *testing.T) (*Options, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	o := &Options{Now: func() time.Time { return tcNowRun }, Getenv: func(string) string { return "" }}
	return o, paths.SharedTreeCopyRoot()
}

// A superseded copy is reclaimed by a store pass when no podman is installed; the newest is kept.
func TestReapSharedTreeCopiesReclaimsSuperseded(t *testing.T) {
	o, root := treeCopyOptions(t)
	o.LookPath = func(string) (string, bool) { return "", false }
	superseded := treeCopyAt(t, root, "slug", "v1", 3*time.Hour)
	newest := treeCopyAt(t, root, "slug", "v2", time.Hour)

	res := o.reapSharedTreeCopies("macos-user", nil)
	if res.Verdict != storegc.VerdictDone {
		t.Fatalf("verdict = %v (%s), want done", res.Verdict, res.Reason)
	}
	if exists(superseded) {
		t.Error("superseded copy survived a done sweep")
	}
	if !exists(newest) {
		t.Error("newest valid copy was removed")
	}
}

// Podman that is on PATH but cannot report its mounts declines the sweep: the copy survives and
// the result is Unknown, so the pass reports it as unresolved.
func TestReapSharedTreeCopiesDeclinesWhenPodmanSilent(t *testing.T) {
	o, root := treeCopyOptions(t)
	o.LookPath = func(bin string) (string, bool) { return "/usr/bin/" + bin, bin == "podman" }
	o.Exec = func([]string, string, []string, time.Duration) ExecResult { return ExecResult{Ran: false} }
	superseded := treeCopyAt(t, root, "slug", "v1", 3*time.Hour)
	treeCopyAt(t, root, "slug", "v2", time.Hour)

	res := o.reapSharedTreeCopies("macos-user", nil)
	if res.Verdict != storegc.VerdictUnknown {
		t.Fatalf("verdict = %v, want unknown when podman is silent", res.Verdict)
	}
	if !exists(superseded) {
		t.Error("a copy was removed while podman's mounts were unknown")
	}
}

// Inside a jail the reaper does nothing at all, even with a superseded copy present.
func TestReapSharedTreeCopiesIsANoOpInJail(t *testing.T) {
	o, root := treeCopyOptions(t)
	t.Setenv("YOLO_VERSION", "1")
	o.Getenv = func(k string) string { return os.Getenv(k) }
	superseded := treeCopyAt(t, root, "slug", "v1", 3*time.Hour)
	treeCopyAt(t, root, "slug", "v2", time.Hour)

	if res := o.reapSharedTreeCopies("podman", nil); res.Verdict != storegc.VerdictSkipped {
		t.Fatalf("verdict = %v inside a jail, want skipped", res.Verdict)
	}
	if !exists(superseded) {
		t.Error("the reaper removed a copy inside a jail")
	}
}

// podmanProbe is a podman stub for the live-mount probe. With silent set, every podman call goes
// unanswered (the fail-closed case). Otherwise `podman ps` lists one running yolo container, and
// its `inspect` reports a single mount whose source is mountSrc.
func podmanProbe(silent bool, mountSrc string) func([]string, string, []string, time.Duration) ExecResult {
	return func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		if silent || len(argv) < 2 || argv[0] != "podman" {
			return ExecResult{Ran: false}
		}
		switch argv[1] {
		case "ps":
			return ExecResult{Ran: true, Stdout: "yolo-live running\n"}
		case "inspect":
			return ExecResult{Ran: true, Stdout: `[{"Source":"` + mountSrc + `","Destination":"/home/agent/.local/share/yolo-jail/tree-copies"}]`}
		}
		return ExecResult{Ran: false}
	}
}

// sharedFixture seeds one extension (slug) with a superseded copy (3h), a live-mounted OLDER copy
// (4h, the copy the podman probe reports mounted), and the newest copy (1h). The mounted copy shares
// the slug with the newer copy, so only the mount check, not the newest-per-slug rule, keeps it.
// It returns the options configured for the entry point under test.
func sharedFixture(t *testing.T, podmanOK bool) (o *Options, superseded, mounted, newest string) {
	t.Helper()
	o, root := treeCopyOptions(t)
	o.HousekeepingBudget = time.Hour
	superseded = treeCopyAt(t, root, "slug", "v1", 3*time.Hour)
	mounted = treeCopyAt(t, root, "slug", "v0", 4*time.Hour)
	newest = treeCopyAt(t, root, "slug", "v2", time.Hour)
	o.LookPath = func(bin string) (string, bool) { return "/usr/bin/" + bin, bin == "podman" }
	o.Exec = podmanProbe(!podmanOK, mounted)
	return o, superseded, mounted, newest
}

// THE RUN-STORE ENTRY POINT: RunStoreGCPass's podman pass reclaims the superseded copy, keeps the
// live-mounted and newest copies, and reports nothing unresolved when podman answers.
func TestRunStoreGCPassReclaimsSharedCopiesAndKeepsLiveMounts(t *testing.T) {
	o, superseded, mounted, newest := sharedFixture(t, true)
	pass := storegc.New(o.Now).NewPass()
	res, err := o.runStoreGCPassWithRuntime("podman", pass, func() bool { return false })
	if err != nil {
		t.Fatalf("runStoreGCPassWithRuntime: %v", err)
	}
	if res.Unresolved {
		t.Error("a pass with podman answering reported unresolved")
	}
	if exists(superseded) {
		t.Error("RunStoreGCPass kept the superseded shared copy")
	}
	if !exists(mounted) || !exists(newest) {
		t.Errorf("RunStoreGCPass removed a live-mounted or newest copy (mounted=%v newest=%v)", exists(mounted), exists(newest))
	}
}

// THE RUN-STORE ENTRY POINT, fail-closed: when podman cannot answer, the pass declines the sweep
// and reports it unresolved, and no shared copy is removed.
func TestRunStoreGCPassDeclinesSharedCopiesWhenPodmanSilent(t *testing.T) {
	o, superseded, mounted, newest := sharedFixture(t, false)
	pass := storegc.New(o.Now).NewPass()
	res, err := o.runStoreGCPassWithRuntime("podman", pass, func() bool { return false })
	if err != nil {
		t.Fatalf("runStoreGCPassWithRuntime: %v", err)
	}
	if !res.Unresolved {
		t.Error("a silent podman did not leave the pass unresolved")
	}
	if !exists(superseded) || !exists(mounted) || !exists(newest) {
		t.Error("a copy was removed while podman's mounts were unknown")
	}
}

// THE LAUNCH SLOT (podman rt): runStorePass reclaims the superseded copy and keeps the live mount.
func TestRunStorePassReclaimsSharedCopiesAndKeepsLiveMounts(t *testing.T) {
	o, superseded, mounted, newest := sharedFixture(t, true)
	o.runStorePass("podman", reclaimConsent{}, "yolo-test")
	if exists(superseded) {
		t.Error("runStorePass kept the superseded shared copy")
	}
	if !exists(mounted) || !exists(newest) {
		t.Errorf("runStorePass removed a live-mounted or newest copy (mounted=%v newest=%v)", exists(mounted), exists(newest))
	}
}

// THE LAUNCH SLOT, fail-closed: a silent podman declines the sweep inside runStorePass.
func TestRunStorePassDeclinesSharedCopiesWhenPodmanSilent(t *testing.T) {
	o, superseded, mounted, newest := sharedFixture(t, false)
	o.runStorePass("podman", reclaimConsent{}, "yolo-test")
	if !exists(superseded) || !exists(mounted) || !exists(newest) {
		t.Error("runStorePass removed a copy while podman's mounts were unknown")
	}
}

// THE MACOS-USER SLOT, sibling podman: with podman on PATH beside macos-user, the slot reclaims the
// superseded copy and keeps the live-mounted one.
func TestMacosUserSlotReclaimsSharedCopiesAndKeepsLiveMounts(t *testing.T) {
	o, superseded, mounted, newest := sharedFixture(t, true)
	o.runMacosUserHousekeeping(reclaimConsent{})
	if exists(superseded) {
		t.Error("runMacosUserHousekeeping kept the superseded shared copy")
	}
	if !exists(mounted) || !exists(newest) {
		t.Errorf("runMacosUserHousekeeping removed a live-mounted or newest copy (mounted=%v newest=%v)", exists(mounted), exists(newest))
	}
}

// THE MACOS-USER SLOT, sibling podman silent: the slot declines, so no shared copy is removed.
func TestMacosUserSlotDeclinesSharedCopiesWhenSiblingPodmanSilent(t *testing.T) {
	o, superseded, mounted, newest := sharedFixture(t, false)
	o.runMacosUserHousekeeping(reclaimConsent{})
	if !exists(superseded) || !exists(mounted) || !exists(newest) {
		t.Error("runMacosUserHousekeeping removed a copy while sibling podman's mounts were unknown")
	}
}

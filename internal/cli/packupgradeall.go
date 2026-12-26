package cli

// packupgradeall.go implements host-side `yolo pack upgrade --all <pack>` (OQ-LPU2): one build of
// the pack per target (runtime) into a shared capture.Store, then each eligible running jail's
// pack-upgrade.lock is taken one at a time, in sorted cname order, and swapped under that lock.
// Enumeration reuses `yolo ps`'s discovery and fails closed when any runtime did not answer.

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// allJailRecord is one running jail as the --all selector sees it. backend is the setup backend
// ("podman", "macos-user", "container" for Apple Container, "" for host); launchID is the live
// launch ID read from the jail's record, "" for a legacy jail with no live anchor.
type allJailRecord struct {
	cname         string
	workspace     string
	setup         string
	backend       string
	selectedPacks []string
	launchID      string
}

// allUpgradeTargets is selectAllUpgradeTargets' partition, both halves sorted by cname.
type allUpgradeTargets struct {
	eligible    []allJailRecord
	unsupported []allJailRecord
}

// allBackendOf maps a discovered container's confinement to its setup backend.
func allBackendOf(conf setup.Confinement) string {
	switch conf {
	case setup.ConfinementPodman:
		return "podman"
	case setup.ConfinementAppleContainer:
		return "container"
	case setup.ConfinementSeatbelt, setup.ConfinementExternal:
		return "macos-user"
	}
	return ""
}

// selectAllUpgradeTargets is the pure --all selector: it keeps the jails whose booted pack set
// includes pack, then partitions them into eligible (podman, macos-user, with a live anchor) and
// unsupported (apple-container-self, host, and legacy jails lacking a live anchor).
func selectAllUpgradeTargets(recs []allJailRecord, pack string) allUpgradeTargets {
	var t allUpgradeTargets
	for _, r := range recs {
		if !slices.Contains(r.selectedPacks, pack) {
			continue
		}
		if r.launchID == "" || (r.backend != "podman" && r.backend != "macos-user") {
			t.unsupported = append(t.unsupported, r)
			continue
		}
		t.eligible = append(t.eligible, r)
	}
	byCname := func(a, b allJailRecord) int { return strings.Compare(a.cname, b.cname) }
	slices.SortStableFunc(t.eligible, byCname)
	slices.SortStableFunc(t.unsupported, byCname)
	return t
}

// enumerateLiveJailsForAll lists every running jail through `yolo ps`'s discovery. It returns a
// non-empty refusal when any runtime did not answer: an unreachable or unknown listing is never
// read as an empty or partial live set (reaper fail-closed rule).
func enumerateLiveJailsForAll(deps psDeps) ([]allJailRecord, string) {
	sources := psDiscover(deps)
	var unknown []string
	for _, s := range sources {
		if s.state != runtime.SourceListed && s.state != runtime.SourceNotInstalled {
			unknown = append(unknown, fmt.Sprintf("%s did not answer (%s)", s.spec.confinement, s.detail))
		}
	}
	if len(unknown) > 0 {
		return nil, strings.Join(unknown, "; ")
	}
	var recs []allJailRecord
	for _, s := range sources {
		for _, r := range s.rows {
			recs = append(recs, allJailRecord{
				cname:         r.name,
				workspace:     r.workspace,
				setup:         r.setup,
				backend:       allBackendOf(r.confinement),
				selectedPacks: r.packs,
				launchID:      readLiveLaunchIDFile(r.name),
			})
		}
	}
	return recs, ""
}

// allLiveDirs are the live-programs and live-files directories for one jail's launch, by backend.
func allLiveDirs(cname, launchID, backend string) (liveDir, liveFilesDir string) {
	if backend == "macos-user" {
		return macosuser.StagedLiveProgramsDir(cname, launchID, ""), macosuser.StagedLiveFilesDir(cname, launchID, "")
	}
	return paths.LiveProgramsDir(cname, launchID), paths.LiveFilesDir(cname, launchID)
}

// upgradePacksAllOnHost is the host side of `yolo pack upgrade --all <pack>`.
func upgradePacksAllOnHost(opts packUpgradeOptions, out, errw io.Writer, color bool) int {
	if len(opts.packs) != 1 {
		fmt.Fprintln(errw, "yolo pack upgrade --all: name exactly one pack (`yolo pack upgrade --all <pack>`)")
		return 2
	}
	recs, refusal := enumerateLiveJailsForAll(psDefaults(psRealDeps("", nil)))
	if refusal != "" {
		fmt.Fprintf(errw, "yolo pack upgrade --all: refusing fan-out, the live jail set is unknown: %s\n  Run `yolo ps` to see which runtime did not answer, then retry.\n", refusal)
		return 1
	}
	return runPackUpgradeAll(recs, opts.packs[0], opts.force, out, errw, color, nil)
}

// runPackUpgradeAll fans one pack out to the selected jails. configure, when set, adjusts each
// per-jail runner (test seams). It returns 0 only when every eligible jail was upgraded.
func runPackUpgradeAll(recs []allJailRecord, pack string, force bool, out, errw io.Writer, color bool,
	configure func(*packUpgradeRunner)) int {
	t := selectAllUpgradeTargets(recs, pack)
	if len(t.eligible)+len(t.unsupported) == 0 {
		fmt.Fprintf(out, "yolo pack upgrade --all: no running jail selects %s; nothing to upgrade.\n", pack)
		return 0
	}
	rc := 0
	for _, u := range t.unsupported {
		rc = 1
		fmt.Fprintf(out, "  %s (%s): not upgraded live — %s\n", u.cname, u.workspace, allUnsupportedReason(u))
	}
	// One store per runtime, shared by every consumer jail of that runtime: the first jail builds
	// the pack and later jails hit the capture store instead of rebuilding.
	stores := map[string]*capture.Store{}
	for _, rec := range t.eligible {
		store := stores[rec.backend]
		if store == nil {
			store = &capture.Store{Dir: paths.CapturesDir()}
			stores[rec.backend] = store
		}
		if code := upgradeOneJailForAll(rec, pack, force, store, out, errw, color, configure); code != 0 {
			rc = 1
		}
	}
	fmt.Fprintf(out, "yolo pack upgrade --all %s: %d eligible, %d unsupported\n", pack, len(t.eligible), len(t.unsupported))
	return rc
}

func allUnsupportedReason(u allJailRecord) string {
	switch {
	case u.backend == "container":
		return "Apple Container copies home state at launch and has no live swap; run `yolo stop && yolo` in " + u.workspace
	case u.launchID == "":
		return "launched before the live anchor existed; run `yolo stop && yolo` in " + u.workspace
	}
	return "this setup has no live swap; run `yolo stop && yolo` in " + u.workspace
}

// upgradeOneJailForAll takes one jail's pack-upgrade.lock, re-reads its launch ID under the lock,
// and runs the swap. The lock is released before the next jail is taken, never two at once.
func upgradeOneJailForAll(rec allJailRecord, pack string, force bool, store *capture.Store,
	out, errw io.Writer, color bool, configure func(*packUpgradeRunner)) int {
	fmt.Fprintf(errw, "== %s (%s)\n", rec.cname, rec.workspace)
	lock, err := pidlock.Acquire(filepath.Join(paths.AgentsDir(), rec.cname, "pack-upgrade.lock"),
		pidlock.Mode{Wait: true, Bound: 20 * time.Minute}, nil)
	if err != nil {
		fmt.Fprintf(errw, "yolo pack upgrade --all: %s: acquiring its lock: %v\n", rec.cname, err)
		return 1
	}
	defer lock.Release()

	launchID := readLiveLaunchIDFile(rec.cname)
	if launchID == "" || launchID != rec.launchID {
		fmt.Fprintf(errw, "yolo pack upgrade --all: %s was stopped or relaunched during the fan-out; not upgraded — rerun `yolo pack upgrade --all %s`\n", rec.cname, pack)
		return 1
	}
	liveDir, liveFilesDir := allLiveDirs(rec.cname, launchID, rec.backend)
	r := &packUpgradeRunner{
		workspace:    rec.workspace,
		rt:           rec.backend,
		liveDir:      liveDir,
		liveFilesDir: liveFilesDir,
		packTreeDir:  paths.LivePackTreeRecord(rec.cname),
		force:        force,
		out:          errw,
		errw:         errw,
		color:        color,
		sharedStore:  store,
	}
	if configure != nil {
		configure(r)
	}
	resp := r.upgrade(context.Background(), packUpgradeRequest{
		Packs:     []string{pack},
		Force:     force,
		Workspace: rec.workspace,
		Runtime:   rec.backend,
	})
	return printPackUpgradeResponse(richtext.Printer{W: out, Color: color}, errw, resp)
}

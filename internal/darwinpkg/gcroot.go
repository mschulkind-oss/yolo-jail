package darwinpkg

// gcroot.go answers one question: WHERE the `packages:` profile's GC root lives.
// The rooting itself is not here — it is `nix build --out-link <this path>` in
// BuildProfileArgv, because nix creating the root as part of the build it is
// already running has no window a concurrent GC can slip through (see that
// function's comment for the contrast with image.RegisterImageRoot's two-step).
//
// The defect this closes: before it, the profile was built with `--no-link` and
// nothing rooted the result. `nix store gc` — or the nix daemon's own auto-GC,
// or a `nix-collect-garbage` a user runs to free disk — could collect the
// buildEnv out from under a launch that had just resolved it, and equally out
// from under a LONG-RUNNING session still executing binaries from it. On a
// non-container notch that closure IS the agent's toolset; there is no baked
// image to fall back to.
//
// SAME HOST-SIDE CAVEAT as image.RegisterImageRoot, and for the same reason: an
// indirect gcroot is only as good as the path it points at being resolvable BY
// THE DAEMON. Verified 2026-08-05 from inside a jail — `nix build --out-link`
// does register the root (it appears in /nix/var/nix/gcroots/auto/), but the
// host daemon then reports it stale and prunes it, because the link's path is
// the jail's spelling of a directory the host mounts elsewhere. That costs
// nothing in practice: every caller of this is a NON-CONTAINER notch, which by
// definition provisions a real host home and never runs inside a jail. Worth
// knowing before someone reuses this from in-jail code and wonders why the root
// evaporates.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"os/exec"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/nixchildren"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// SUPERSEDED FOR ROOTING (ContentRootLink, below): Materialize now roots each profile at a
// content-keyed link, and this fixed leaf is only the CURRENT pointer readers use. The text
// that follows is the original argument, true only where one profile is live per home.
//
// profileRootLeaf is the pointer's filename. FIXED, not derived from the
// store path — and that is the whole design of this root's lifetime:
//
// nix's `--out-link` REPLACES an existing link in place (verified: building a
// different derivation into the same path leaves exactly one entry, retargeted).
// So a changed `packages:` list moves this one link to the new profile and the
// OLD profile becomes collectable at the next GC, which is precisely the wanted
// behavior — the previous closure is not in use once the new one is resolved.
//
// The alternative, keying the leaf by sha256(storePath) the way
// image.ImageRootsDir does, would accumulate one permanent root per distinct
// package set the user ever configured, pinning every historical closure
// forever. That is right for images (several are legitimately live at once,
// across runtimes, and prune has a whole liveness protocol to decide which) and
// wrong here: at most one non-container profile is current per home, so a
// content-keyed root would be a slow disk leak with no reaper.
const profileRootLeaf = "packages"

// ProfileRootLink returns the GC-root path for the non-container `packages:`
// profile under the given home: <home>/.local/share/yolo-jail/build/package-roots/packages.
//
// Keyed on an EXPLICIT home rather than $HOME for the reason
// paths.GlobalStorageUnder documents: a caller that has already resolved which
// home it is provisioning must not re-derive it from the environment. There is
// one live caller (Materialize) and it passes the invoking user's home, but a
// `guest` notch provisions a home it was handed.
func ProfileRootLink(home string) string {
	return filepath.Join(paths.GlobalStorageUnder(home), "build", packageRootsLeaf, profileRootLeaf)
}

// packageRootsLeaf mirrors the leaf in paths.PackageRootsDir. It is spelled once
// here and asserted equal to that accessor by test, rather than calling
// PackageRootsDir directly, because that accessor resolves $HOME and this
// function must not (see ProfileRootLink).
const packageRootsLeaf = "package-roots"

// contentRootPrefix names the content-keyed roots Materialize creates beside the fixed link.
const contentRootPrefix = "floor-"

// ContentRootMaxAge is how long a content-keyed root that no launch has used survives before
// ReapContentRoots removes it (the image-retention.md one-week rule for roots).
const ContentRootMaxAge = 7 * 24 * time.Hour

// ContentRootLink is the GC-root link for one profile's CONTENT under home: keyed by the build
// inputs' hash when known (key), else by the packages list and system, so two launches with
// different `packages:` never share a leaf. The fixed ProfileRootLink stays a pointer at the
// current one (pointCurrent), read by describe and check.
func ContentRootLink(home, key string, packages []any, system string) string {
	if key == "" {
		b, err := jsonx.DumpsCompact(packages)
		if err != nil {
			b = fmt.Sprintf("%v", packages)
		}
		sum := sha256.Sum256([]byte(system + "\x00" + b))
		key = hex.EncodeToString(sum[:])
	}
	if len(key) > 16 {
		key = key[:16]
	}
	return filepath.Join(filepath.Dir(ProfileRootLink(home)), contentRootPrefix+key)
}

// pointCurrent retargets the fixed ProfileRootLink at the profile just resolved. It is a
// readers' pointer, not the root (the keyed link is), and best-effort: a failure leaves the
// previous pointer.
//
// Before retargeting it ADOPTS the profile it currently names (adoptLegacyTarget): a session
// started by code that rooted only this fixed link has no keyed root, and retargeting would
// leave its tools collectable mid-session.
func pointCurrent(home, profile string) {
	link := ProfileRootLink(home)
	adoptLegacyTarget(link, profile)
	tmp := link + ".tmp"
	_ = os.Remove(tmp)
	if os.Symlink(profile, tmp) != nil {
		return
	}
	if os.Rename(tmp, link) != nil {
		_ = os.Remove(tmp)
	}
}

// touchFloor marks a keyed root as used now, through its regular-file record (a symlink's own
// time cannot be set portably), so reaping by age measures time since last use.
func touchFloor(link string) {
	now := time.Now()
	_ = os.Chtimes(floorRecordPath(link), now, now)
}

// rootLockPath is the liveness lock beside a keyed root.
func rootLockPath(link string) string { return link + ".lock" }

// heldRoots keeps every lock this process took open for its whole life: closing the file would
// release the flock, and a launch's session runs until the process exits.
var (
	heldMu    sync.Mutex
	heldRoots []*os.File
)

// holdRoot marks link as in use by THIS process (a shared flock on its lock file, held until the
// process exits), so ReapContentRoots, in any other launch, sees a session still running from
// it however old its use record is. Best effort: a launch that cannot lock leaves the root
// guarded only by the age rule.
func holdRoot(link string) {
	f, err := os.OpenFile(rootLockPath(link), os.O_RDONLY|os.O_CREATE, 0o644)
	if err != nil {
		return
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil {
		_ = f.Close()
		return
	}
	heldMu.Lock()
	heldRoots = append(heldRoots, f)
	heldMu.Unlock()
}

// rootUnheld takes the root's lock exclusively and answers true only when nobody holds it. Any
// doubt (an unexpected error) is false: a reaper that cannot ask declines. A root with no lock
// file at all predates holdRoot and is aged by its record alone.
func rootUnheld(link string) (*os.File, bool) {
	f, err := os.OpenFile(rootLockPath(link), os.O_RDWR, 0)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return nil, false
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		_ = f.Close()
		return nil, false
	}
	return f, true
}

// ReapContentRoots removes content-keyed roots, and their records, unused for longer than
// maxAge, never `keep` (this launch's) and never one a live launch holds (holdRoot's lock): use
// is the record's mtime (touchFloor), and a session running longer than maxAge is exactly what
// the lock exists for. A root with no record is judged by its own link time. It declines on any
// doubt: an unreadable directory, an entry it cannot time or a lock it cannot ask is left alone,
// never treated as unreferenced (image-retention.md).
func ReapContentRoots(home, keep string, now time.Time, maxAge time.Duration) []string {
	dir := filepath.Dir(ProfileRootLink(home))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var reaped []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, contentRootPrefix) || strings.HasSuffix(name, ".floor.json") || strings.HasSuffix(name, ".lock") {
			continue
		}
		link := filepath.Join(dir, name)
		if link == keep {
			continue
		}
		info, err := os.Lstat(link)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		used := info.ModTime()
		if rec, err := os.Stat(floorRecordPath(link)); err == nil {
			used = rec.ModTime()
		}
		if now.Sub(used) <= maxAge {
			continue
		}
		lock, ok := rootUnheld(link)
		if !ok {
			continue
		}
		if os.Remove(link) == nil {
			_ = os.Remove(floorRecordPath(link))
			_ = os.Remove(rootLockPath(link))
			reaped = append(reaped, link)
		}
		if lock != nil {
			_ = lock.Close()
		}
	}
	return reaped
}

// addRoot makes link an indirect nix GC root for storePath (nix-store --add-root, as the image
// roots do). A variable so tests stand in for nix.
var addRoot = func(link, storePath string) error {
	return nixchildren.Run(exec.Command("nix-store", "--add-root", link, "--realise", storePath))
}

// adoptLegacyTarget roots, under a keyed floor-<hash-of-store-path> link, the store path the
// fixed link currently names when that path exists, differs from next and no floor-* root
// already names it. Only a pre-keyed-root launch leaves such a path unrooted; the adopted root
// then ages out under ReapContentRoots like any other. Best-effort: a failure changes nothing.
func adoptLegacyTarget(link, next string) {
	cur, err := os.Readlink(link)
	if err != nil || cur == next {
		return
	}
	if _, err := os.Stat(cur); err != nil {
		return
	}
	dir := filepath.Dir(link)
	roots, _ := filepath.Glob(filepath.Join(dir, contentRootPrefix+"*"))
	for _, r := range roots {
		if tgt, err := os.Readlink(r); err == nil && tgt == cur {
			return
		}
	}
	sum := sha256.Sum256([]byte(cur))
	root := filepath.Join(dir, contentRootPrefix+hex.EncodeToString(sum[:])[:16])
	if addRoot(root, cur) != nil {
		return
	}
	touchFloor(root)
}

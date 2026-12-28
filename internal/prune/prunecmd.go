// The `yolo prune` command implementation. It reclaims disk from
// yolo-jail storage:
// hardlink-dedup across workspaces, drop stopped containers, remove the Apple
// Container tool disks of workspaces that are gone (misevolumes.go), sweep old images
// and the image-tar cache, reap orphaned broker relays, reclaim legacy
// build-root staging dirs, purge overlay-shadowed seed subtrees, reap other builds'
// embedded-pack trees and the per-process copies older builds leaked into TMPDIR
// (embeddedtrees.go), and age-purge re-downloadable cache subdirs. Defaults to
// DRY-RUN; --apply actually reclaims.
//
// The byte/behavior-critical pieces — the reclaim decisions, FmtBytes numbers,
// and removed-name lists — live in the parity-tested internal/prune engine
// (dedup atomicity, tri-state agent-staging liveness, shadowed-home
// delete-contents-not-dirs, CreatedAt lexical image sort, the runtime probes
// behind the RunFunc seam). This package is the thin orchestration: it wires the
// sections in order, applies the flag gates, and renders the report.
//
// Output contract: the human output reproduces the SECTION ORDERING, the
// "would remove"/"removed" verbs, the disk-usage before-report, and the summary
// INFO. Rich markup is stripped when piped; the FmtBytes numbers, reclaim
// decisions, and removed-name lists are the stable output contract.
package prune

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/capturegc"
	"github.com/mschulkind-oss/yolo-jail/internal/capturerecords"
	"github.com/mschulkind-oss/yolo-jail/internal/execx"
	"github.com/mschulkind-oss/yolo-jail/internal/nixchildren"
	"github.com/mschulkind-oss/yolo-jail/internal/outfmt"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
	// Registers the embedded pack FS, so packload.EmbeddedHash names THIS build's tree and
	// the embedded-tree sweep can tell it from another build's. Without it the hash is
	// unknown and the sweep keeps every tree — safe, but it never reclaims one.
	"github.com/mschulkind-oss/yolo-jail/internal/clipimage"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	_ "github.com/mschulkind-oss/yolo-jail/internal/packreg"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
	"github.com/mschulkind-oss/yolo-jail/internal/tty"
)

// Options configures a prune Run. The seams (Exec, Now, DetectRuntime, path
// getters, RelayBase, RelayKill, Out) are injectable so the whole command is
// deterministically testable — apply tests point Storage/Home/Cache at a temp
// root and never touch real storage. nil/zero seams are filled with real
// implementations by fillDefaults.
type Options struct {
	// --- flags ---
	Apply             bool // --apply           (default false: dry-run)
	NoHardlink        bool // --no-hardlink
	DedupGlobal       bool // --dedup-global
	NoContainers      bool // --no-containers
	NoImages          bool // --no-images
	NoImageCache      bool // --no-image-cache
	NoBuildRoots      bool // --no-build-roots
	NoImageRoots      bool // --no-image-roots: every GC-root section, the build-state links included
	NoShadowedHome    bool // --no-shadowed-home
	NoEmbeddedPacks   bool // --no-embedded-packs
	NoSharedArtifacts bool // skip shared data artifacts LRU sweep
	ImageCacheKeep    int  // --image-cache-keep (default: per-runtime, see ResolveImageCacheKeep)
	CacheAge          int  // --cache-age        (default 30; 0 skips the pass)
	PurgeHeavyCaches  bool // --purge-heavy-caches
	// NixGC enables the bounded, rooting-aware host nix store GC (--nix-gc,
	// default OFF; image-retention.md "The store GC's refusal"). It is opt-in, host-only, and gated on
	// every running jail's image having a durable §1 GC root — see liveimageroots.go.
	NixGC bool // --nix-gc
	// NixGCMaxBytes caps an --apply store GC (0 => nixGCDefaultMaxBytes). A
	// ceiling, not a target: nix stops once it has freed this many bytes.
	NixGCMaxBytes int64 // --nix-gc-max (bytes)
	// GoCache enables the opt-in LRU trim of the Go build cache (GOCACHE,
	// default OFF; OQ-BF11: default yolo prune never deletes unowned host bytes).
	GoCache bool // --go-cache
	// GoCacheMaxBytes caps the Go build-cache LRU trim (0 => GoCacheDefaultMaxBytes,
	// 20 GiB). Setting --go-cache-max also implies GoCache=true at the CLI front door.
	GoCacheMaxBytes int64 // --go-cache-max (bytes)
	// WorkspaceDurableAge / WorkspaceSetupsAge / WorkspaceUnifiedHomeAge are STRICTLY
	// OPT-IN retention thresholds in days for per-workspace .yolo/{durable,setups,unified-home}.
	// Zero (the default) means NEVER touch these directories.
	WorkspaceDurableAge     int  // --workspace-durable-age (days; 0 = off)
	WorkspaceSetupsAge      int  // --workspace-setups-age (days; 0 = off)
	WorkspaceUnifiedHomeAge int  // --workspace-unified-home-age (days; 0 = off)
	SessionStrays           bool // --session-strays: remove stale .yolo-sessions/* dirs for stopped jails
	// Format is the output format: "" / "text" (the human report, unchanged) or
	// outfmt.JSON. The CLI front door resolves the flag family; see jsonreport.go
	// for what the document carries and what it deliberately leaves to the text.
	Format string // --format json
	// --- seams ---
	// Color requests ANSI styling. It is honored ONLY when stdout is a real
	// terminal and NO_COLOR is unset or empty (tty.Color, the one gate):
	// piped/redirected output stays byte-identical stripped text, so parity is on
	// the ANSI-stripped text and the numbers/decisions/lists are identical
	// regardless (goldens pin Color=false).
	Color bool
	// IsTTYStdout reports whether stdout is a real terminal. nil => the shared
	// internal/tty ioctl probe on os.Stdout (NOT a char-device mode check).
	// Injectable so tests drive the color gate directly.
	IsTTYStdout func() bool
	// Out is where the report is written. nil => os.Stdout.
	Out io.Writer
	// DetectRuntime returns the effective runtime ("podman"/"container"). nil =>
	// a platform-aware runtime.ResolveRuntime (a platform probe; no config here, and prune
	// cannot import the setup selection, which lives in internal/config). The CLI front door
	// (pruneOptions) injects the backend of the setup a launch selects.
	DetectRuntime func() string
	// HasBinary reports whether a program is on PATH. On macos-user it says which container
	// runtimes sit beside the backend (InstalledContainerRuntimes). nil => exec.LookPath.
	HasBinary func(string) bool
	// Exec is the container-runtime probe seam. nil =>
	// realProbeExec (captures stdout, honors the per-call timeout, with a
	// missing-binary/start-failure/timeout => Ran=false degrade).
	Exec RunFunc
	// Now is the clock seam (cache-age cutoff, build-root/relay grace floors).
	// nil => time.Now.
	Now func() time.Time
	// GlobalStorage / GlobalHome / GlobalCache / BuildDir resolve the storage
	// roots. nil => the real paths.* getters. Injected so apply tests use a temp
	// root. BuildDir holds the per-image GC roots (roots/<sha16>) and the load
	// sentinels the image-root reaper reads.
	GlobalStorage func() string
	GlobalHome    func() string
	GlobalCache   func() string
	BuildDir      func() string
	// AgentsDir / ContainerDir resolve the per-jail briefing-staging dir and the
	// container tracking-file dir (storage §4 agent-staging sweep). nil => the
	// real paths.* getters. Injected so apply tests use a temp root.
	AgentsDir    func() string
	ContainerDir func() string
	// SharedTreeRoot resolves the machine-wide tree-copy root (STC-D1..D5); nil => paths.SharedTreeCopyRoot.
	// Injected so tests never sweep the real host root.
	SharedTreeRoot func() string
	// CacheRelocations maps a cache subdir name to the absolute host directory
	// that actually holds its bytes (the `cache_relocations` user-config key).
	// nil => nothing relocated, which is the pre-feature behavior exactly.
	//
	// Plain data, not a loader seam: prune deliberately does not import
	// internal/config — the same decoupling pathsref.go keeps for the storage
	// roots — so the CLI front door reads the user config (the key is
	// user-scope only for security reasons; see config.LoadCacheRelocations)
	// and hands prune the resolved pairs. Without it prune goes blind: the
	// host-side cache/<subdir> is an empty bind mountpoint, so the largest
	// consumer on the machine vanishes from the report and the heavy purge
	// no-ops while claiming success.
	CacheRelocations map[string]string
	// CaptureRecords reads the `record` receipts beside one install-capture entry —
	// the attribution the superseded-capture sweep selects on (capture.Select).
	//
	// A SEAM FOR THE SAME REASON CacheRelocations IS PLAIN DATA: the receipt schema has
	// exactly one reader in this repo and it lives in internal/entrypoint, the jail
	// provisioner, which pulls internal/config — so prune does not import it and the CLI
	// front door hands over the reader it already has (internal/cli's captureRecords).
	//
	// nil DECLINES THE WHOLE SECTION, loudly. It is not a "read nothing" default: with no
	// reader every entry looks attributed to no program, and the complement of an empty
	// selection is the entire store.
	CaptureRecords capture.Records
	// ProtectedCaptureKeys returns capture store keys currently protected by external
	// consumer references (such as lazy handed fork keys), checked under the retirement
	// fence. nil => no extra external keys.
	ProtectedCaptureKeys func() (map[string]bool, error)
	// CaptureFreeSpace observes the filesystem under the capture store for the GC-D3 pass's
	// free-space pressure. nil => capturegc.ObservedFreeSpace (the host's real Statfs). Injected
	// so a test pins the pass's answer rather than inheriting whatever the host's disk holds.
	CaptureFreeSpace func(dir string) storegc.FreeSpace
	// CaptureHostSessionHome runs the CLI's ordinary owned-host capture for an ended session home
	// before removal. nil leaves that section unable to capture, so an applying sweep retains the
	// source and reports the per-entry error rather than silently losing user edits. A non-empty
	// keptAt means the capture moved the whole directory aside instead of letting the sweep delete
	// it (it held entries yolo did not render, or could not be accounted for); why is the report's
	// one-line reason.
	CaptureHostSessionHome func(path string) (keptAt, why string, err error)
	// GuestPackTrees sweeps macos-user's per-launch guest pack trees (internal/macosuser's
	// PrunePackTrees, which this package does not import: it pulls internal/config), returning
	// the sweep and whether the staging root has a packs directory at all. nil, and a machine
	// with no such directory, print nothing: no macos-user launch ever staged a tree there.
	GuestPackTrees func(apply bool) (EmbeddedReap, bool)
	// GuestHomeOverlays sweeps macos-user's staged per-jail home-overlay/ directories
	// (internal/macosuser's PruneStagedHomeOverlays), returning the sweep and whether
	// home-overlay/ exists under the staging root.
	GuestHomeOverlays func(apply bool) (EmbeddedReap, bool)
	// GuestCtxDirs sweeps macos-user's staged per-jail ctx/ directories
	// (internal/macosuser's PruneStagedCtx), returning the sweep and whether
	// ctx/ exists under the staging root.
	GuestCtxDirs func(apply bool) (EmbeddedReap, bool)
	// RelayBase is the dir scanned for orphaned broker-relay PID files left by a
	// PRE-broker-conversion yolo (see ReapRelayOrphans — this is a legacy sweep;
	// nothing writes these files any more). "" =>
	// "/tmp" (the default base).
	RelayBase string
	// RelayKill reaps one relay by PID file (SIGTERM/SIGKILL + pid-file removal).
	// nil => realRelayKill. Only invoked on --apply for an orphaned relay.
	RelayKill func(pidFile string)
	// InJail reports whether prune is running inside a jail. nil => the real
	// YOLO_VERSION probe. The §3 store-GC section REFUSES in-jail: there `nix
	// store gc` would collect the HOST store, but the host's live jails are
	// unenumerable from in-jail, so the rooting confirmation can't be made.
	InJail func() bool
	// MiseStore is the shared mise tool store the jails on this host use, for the unused tool
	// versions sweep (miseversions.go). nil => the mise child of GlobalStorage() on Linux, and ""
	// on a Mac, whose jails keep the store in a volume inside the container VM (or, on
	// macos-user, in the sandbox account), out of this process's reach; "" skips the sweep.
	MiseStore func() string
	// MiseStoreExternal is true when an explicit user-scope mise_store is active (or broken),
	// so --dedup-global excludes both the external store and any inactive default mise/ (STR-D6).
	MiseStoreExternal bool
	// NixStoreGC runs the bounded host store GC (§3). nil => the real
	// RunNixStoreGC over the process's own exec. Injected so tests exercise the
	// section without a real daemon.
	NixStoreGC func(maxBytes int64, apply bool) StoreGCOutcome
	// GoCacheDir resolves the Go build cache directory for --go-cache / --go-cache-max.
	// nil => ResolveGoCacheDir(os.Getenv, runtime.GOOS). Injected so tests never touch
	// the real host GOCACHE.
	GoCacheDir func() (string, bool)
	// SharedArtifactsDir is the host shared data artifacts root. nil =>
	// the artifacts child of GlobalStorage(). "" skips the section.
	SharedArtifactsDir func() string
	// SharedArtifactsTiers reads the store's tiers from the configured [storage] roots, with root
	// as the default. nil => config.LoadSharedArtifactTiers. An error declines the section.
	SharedArtifactsTiers    func(root string) (sharedartifacts.TierConfig, error)
	SharedArtifactsMaxBytes int64
	// EmbeddedPacksDir is the cache base holding one embedded-pack tree per build. nil =>
	// the embedded-packs child of GlobalStorage() — DERIVED from that seam rather than read
	// from paths on its own, so a caller that points prune at a temp storage root cannot
	// have this one sweep reach the real home. "" skips the section.
	EmbeddedPacksDir func() string
	// StagedPacksDir holds shared configured-pack snapshots; nil derives from GlobalStorage.
	StagedPacksDir func() string
	// EmbeddedHash names this build's tree: the one tree the sweep never deletes. nil =>
	// packload.EmbeddedHash. false keeps every tree.
	EmbeddedHash func() (string, bool)
	// TempDirs are the directories scanned for leaked per-process embedded-pack trees.
	// nil => paths.TempRoot() (when available), os.TempDir() and /tmp (deduplicated by resolved path).
	TempDirs func() []string
	// TempRootDir is the owned host temp root scanned for stale ephemeral scratch entries
	// (yolo-skills-*, yolo-pack-*, etc.). nil => defaultOwnedTempRoot(); "" skips the section.
	TempRootDir func() string
	// ProcStarts lists this euid's live processes with their start times, the only
	// evidence the unleased legacy trees have. false means "could not ask": every legacy
	// tree is kept. nil => the platform reader (/proc on Linux, kern.proc on darwin,
	// "could not ask" elsewhere).
	ProcStarts func() ([]ProcStart, bool)
	// DevBundlesDir is where `just dev` publishes development bundles. nil => the dev-bundles
	// child of GlobalStorage(), derived from that seam for EmbeddedPacksDir's reason. "" skips
	// the section.
	DevBundlesDir func() string
	// DevBundleProcs lists the live processes the development-bundle sweep checks for one
	// executing out of a bundle. false means "could not ask": nothing is removed. nil =>
	// DevBundleProcStarts (/proc on Linux, "could not ask" elsewhere — devbundles.go says why).
	DevBundleProcs func() ([]ProcStart, bool)
	// FlakeBundleDir is the stable flake-bundle symlink path (sibling of flake-bundles/).
	// nil => FlakeBundleDirUnder(GlobalStorage()). "" skips the flake-bundles sweep.
	FlakeBundleDir func() string
	// FlakeBundleProcs lists live process executables for flake-bundle liveness gating.
	// nil => ProcessExes.
	FlakeBundleProcs func() ([]string, bool)
	// PacksDir is the global pack store root (packs/). nil => joinPath(GlobalStorage(), "packs").
	// "" skips the pack commit trees sweep.
	PacksDir func() string
	// PackLockPath is the user-scope packs.lock.json path for pinned commit protection.
	// nil => packsrc.LockPath(paths.UserConfigPath()). "" skips reading a lockfile.
	PackLockPath func() string
	// SkillImportsDir is the global skill-imports root. nil => joinPath(GlobalStorage(), "skill-imports").
	// "" skips the skill-imports sweep.
	SkillImportsDir func() string
	// Workspace is the invoking working directory (or workspace root) when known, so
	// per-workspace stores such as seatbelt-self's Library/Caches/copilot/pkg are still
	// discovered when no session is currently running.
	Workspace string
}

// ImageCacheKeepUnset marks "--image-cache-keep was not given", so Run can
// choose the default from the RUNTIME — which it cannot do here, because the
// front door constructs Options before any runtime is detected.
//
// A sentinel rather than a pointer because 0 is now a MEANINGFUL value for this
// flag (OQ-BF6: keep zero tars on podman), so "unset" and "zero" stopped being
// the same thing the moment the default became per-runtime.
const ImageCacheKeepUnset = -1

// ImageCacheKeepAppleContainer is the retained default for the backend that
// still writes a tar per store path, because `skopeo copy docker-archive:<path>`
// and `podman save -o <path>` both interpolate a real path and cannot consume a
// stream. Unchanged until disk-footprint.md OQ-DF2 names the component
// that deletes on success (OQ-BF6).
const ImageCacheKeepAppleContainer = 3

// ResolveImageCacheKeep picks the tar-retention default for a runtime, or
// returns an explicit flag value unchanged.
//
// ZERO ON PODMAN (OQ-BF6, and it is disk-footprint.md OQ-DF1's ruling
// applied to the reaper rather than a new decision): since C3 the podman happy
// path streams the image straight into `podman load` and writes no tar at all,
// so a `3` there retains nothing but pre-C3 leftovers — measured at 10.7 GB on
// the host and 9.9 GiB nested, all of it dead.
//
// Zero retained is NOT zero readable, and conflating the two would break the
// offline start: `newestTars` still loads any tar that exists
// (internal/image/autoload.go). This changes what the REAPER keeps, not what
// the fallback can read.
func ResolveImageCacheKeep(flagValue int, rt string) int {
	if flagValue != ImageCacheKeepUnset {
		return flagValue
	}
	if rt == "podman" {
		return 0
	}
	return ImageCacheKeepAppleContainer
}

// NewDefaultOptions returns Options with the flag defaults (cache-age 30, and
// image-cache-keep left UNSET so the runtime decides — see
// ResolveImageCacheKeep) and every seam left nil (filled at Run). The front door
// constructs this, sets Color, overrides flags from argv, then calls Run.
//
// THE IMAGE RETENTION COUNT IS NOT HERE, and there is nothing to default: OQ-LS3
// replaced `--keep-images` with the per-workspace current pointers
// (currentimages.go), which are evidence rather than a dial.
func NewDefaultOptions() Options {
	return Options{ImageCacheKeep: ImageCacheKeepUnset, CacheAge: 30}
}

func fillDefaults(o *Options) {
	if o.Out == nil {
		o.Out = os.Stdout
	}
	if o.IsTTYStdout == nil {
		o.IsTTYStdout = func() bool { return tty.IsTerminalFile(os.Stdout) }
	}
	if o.DetectRuntime == nil {
		o.DetectRuntime = func() string {
			return runtime.ResolveRuntime("", "", paths.IsMacOS, func(bin string) bool {
				_, err := exec.LookPath(bin)
				return err == nil
			})
		}
	}
	if o.Exec == nil {
		o.Exec = realProbeExec
	}
	if o.HasBinary == nil {
		o.HasBinary = func(bin string) bool {
			_, err := exec.LookPath(bin)
			return err == nil
		}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.GlobalStorage == nil {
		o.GlobalStorage = pathsGlobalStorage
	}
	if o.SharedTreeRoot == nil {
		// <GlobalStorage>/tree-copies, the same leaf paths.SharedTreeCopyRootUnder names, resolved
		// through o.GlobalStorage so an injected storage root governs the sweep too.
		o.SharedTreeRoot = func() string { return filepath.Join(o.GlobalStorage(), "tree-copies") }
	}
	if o.GlobalHome == nil {
		o.GlobalHome = pathsGlobalHome
	}
	if o.GlobalCache == nil {
		o.GlobalCache = pathsGlobalCache
	}
	if o.BuildDir == nil {
		o.BuildDir = pathsBuildDir
	}
	if o.AgentsDir == nil {
		o.AgentsDir = pathsAgentsDir
	}
	if o.ContainerDir == nil {
		o.ContainerDir = pathsContainerDir
	}
	if o.RelayBase == "" {
		o.RelayBase = "/tmp"
	}
	if o.RelayKill == nil {
		o.RelayKill = realRelayKill
	}
	if o.InJail == nil {
		o.InJail = func() bool { return os.Getenv("YOLO_VERSION") != "" }
	}
	if o.MiseStore == nil {
		storage := o.GlobalStorage
		o.MiseStore = func() string {
			if paths.IsMacOS {
				return ""
			}
			return joinPath(storage(), "mise")
		}
	}
	if o.EmbeddedPacksDir == nil {
		storage := o.GlobalStorage
		o.EmbeddedPacksDir = func() string { return joinPath(storage(), embeddedPacksLeaf) }
	}
	if o.StagedPacksDir == nil {
		storage := o.GlobalStorage
		o.StagedPacksDir = func() string { return joinPath(storage(), "staged-packs") }
	}
	if o.SharedArtifactsDir == nil {
		storage := o.GlobalStorage
		o.SharedArtifactsDir = func() string { return joinPath(storage(), paths.SharedArtifactsLeaf) }
	}
	if o.EmbeddedHash == nil {
		o.EmbeddedHash = packload.EmbeddedHash
	}
	if o.TempDirs == nil {
		o.TempDirs = func() []string {
			dirs := []string{os.TempDir(), "/tmp"}
			if xdg := os.Getenv("XDG_RUNTIME_DIR"); xdg != "" && filepath.IsAbs(xdg) {
				dirs = append(dirs, filepath.Join(xdg, "yolo-jail"))
			}
			if root, err := paths.TempRoot(); err == nil {
				dirs = append([]string{root}, dirs...)
			}
			return dirs
		}
	}
	if o.TempRootDir == nil {
		o.TempRootDir = defaultOwnedTempRoot
	}
	if o.ProcStarts == nil {
		o.ProcStarts = readProcStarts
	}
	if o.DevBundlesDir == nil {
		storage := o.GlobalStorage
		o.DevBundlesDir = func() string { return DevBundlesDirUnder(storage()) }
	}
	if o.DevBundleProcs == nil {
		o.DevBundleProcs = DevBundleProcStarts
	}
	if o.FlakeBundleDir == nil {
		storage := o.GlobalStorage
		o.FlakeBundleDir = func() string { return FlakeBundleDirUnder(storage()) }
	}
	if o.FlakeBundleProcs == nil {
		o.FlakeBundleProcs = ProcessExes
	}
	if o.PacksDir == nil {
		storage := o.GlobalStorage
		o.PacksDir = func() string { return joinPath(storage(), "packs") }
	}
	if o.PackLockPath == nil {
		o.PackLockPath = func() string { return packsrc.LockPath(paths.UserConfigPath()) }
	}
	if o.SkillImportsDir == nil {
		storage := o.GlobalStorage
		o.SkillImportsDir = func() string { return joinPath(storage(), "skill-imports") }
	}
	if o.NixStoreGC == nil {
		// realProbeExec inherits the process env (cmd.Env nil => os.Environ), so
		// host-side nix reaches its daemon exactly as an interactive `nix store gc`
		// would. This path never runs in-jail (the section refuses there).
		o.NixStoreGC = func(maxBytes int64, apply bool) StoreGCOutcome {
			return RunNixStoreGC(realProbeExec, maxBytes, apply)
		}
	}
	if o.GoCacheDir == nil {
		o.GoCacheDir = func() (string, bool) {
			return ResolveGoCacheDir(os.Getenv, "")
		}
	}
}

// Grace floors + relay defaults.
const (
	buildRootOlderThanSeconds = 3600.0 // build-root sweep grace floor
	imageRootOlderThanSeconds = 3600.0 // image GC-root reap grace floor
	relayOlderThanSeconds     = 3600.0 // relay reap default grace floor
	// hostArchiveKeep is how many `yolo host apply` archive generations survive a prune.
	// Small on purpose: the archive is an undo buffer for the last few applies, and each
	// generation holds only what a render actually retired (usually nothing), so keeping
	// more buys little. Three covers "I applied, noticed, applied again, then looked".
	hostArchiveKeep     = 3
	imagesHintThreshold = 20 * (1 << 30)
	// capturesLeaf is the install-capture store's directory name under the global storage
	// root. It MUST be paths.CapturesDir()'s last segment — pinned by
	// TestCapturesLeafMatchesPathsSpelling, because a drifted spelling here reports "none"
	// forever while the real store grows.
	capturesLeaf = "captures"
)

// Run executes `yolo prune`, writing the report to Out, and returns the exit
// code (always 0 — prune never fails the process).
// DefaultCaptureRecords is the shared config-free capture receipt reader.
var DefaultCaptureRecords capture.Records = capturerecords.Read

// pruneSharedArtifacts is the pin-aware LRU pass over the store across its configured tiers.
func (o Options) pruneSharedArtifacts(apply bool) (SharedArtifactsReap, error) {
	root := o.SharedArtifactsDir()
	var tiers sharedartifacts.TierConfig
	if o.SharedArtifactsTiers != nil {
		t, err := o.SharedArtifactsTiers(root)
		if err != nil {
			return SharedArtifactsReap{}, err
		}
		tiers = t
	} else {
		t, err := config.LoadSharedArtifactTiers(nil)
		if err != nil {
			return SharedArtifactsReap{}, err
		}
		tiers = t
	}
	tiers.DefaultRoot = root
	return PruneSharedArtifacts(tiers, o.SharedArtifactsMaxBytes, apply)
}

func Run(opts Options) int {
	// A SIGNAL SENT TO PRUNE ALONE STOPS ITS NIX (internal/nixchildren): the bounded store GC,
	// which an applied prune lets run for up to half an hour, and each store delete. prune has no
	// signal teardown of its own, so the default action ended it at once and left that nix
	// running with no parent; a Ctrl-C at a terminal never showed it, because the terminal
	// signals nix too. Now the signal stops that nix and prune ends 128+N.
	defer nixchildren.StopOnSignal()()
	fillDefaults(&opts)
	// Honest color gate: ANSI only when requested AND stdout is a real terminal
	// AND NO_COLOR does not veto it (tty.Color), so piped output stays plain
	// stripped text (the output contract).
	// In JSON mode the human report is DISCARDED, not reshaped (jsonSink): the
	// text form is the contract existing readers have, and the same single pass
	// fills the report struct on the side. Color goes with it — there is no
	// terminal to decorate.
	p := &printer{Printer: richtext.Printer{W: outfmt.Sink(opts.Out, opts.Format),
		Color: tty.Color(nil, opts.Color && !outfmt.IsJSON(opts.Format), opts.IsTTYStdout())}}
	apply := opts.Apply

	rt := opts.DetectRuntime()
	// macos-user RUNS NO CONTAINER, so there is no runtime binary to ask: `macos-user` is a
	// runtime name, and every probe below used to exec it, fail, and leave the old-image sweep
	// declined — FAILED, exit 1, on every prune that backend's user ran. Its jails are its
	// host-services sessions (runtime.ListSessions), the workspaces come from their records, and
	// every container-only section says it does not apply and names the command that prunes a
	// container runtime on the same machine.
	macosUser := rt == macosUserRuntime
	var workspaces []string
	if macosUser {
		workspaces = MacosUserWorkspaces(paths.HostServicesBase(paths.IsMacOS))
	} else {
		workspaces = FindYoloWorkspaces(rt, opts.Exec)
	}

	// OQ-LS2: a sweep that DECLINED — as opposed to one that found nothing —
	// fails the command. `yolo prune` was told to reclaim; silence about not
	// having done so is the shape of the defect this whole effort began with.
	declinedSweep := false
	var declinedSteps []string
	decline := func() {
		declinedSweep = true
		declinedSteps = append(declinedSteps, p.currentStep())
	}

	// The mode token is colored at the top so DRY-RUN and APPLY differ at a glance, not only in
	// the far summary (docs/reference/cli-color.md#per-command-styling): yellow for a run that changes
	// nothing, red for one that deletes. Stripped, the header is unchanged.
	mode, modeStyle := "DRY-RUN", "bold yellow"
	if apply {
		mode, modeStyle = "APPLY", "bold red"
	}
	p.line("[" + modeStyle + "]yolo prune (" + mode + ")[/" + modeStyle + "]")
	p.line(fmt.Sprintf("Runtime: %s  Workspaces tracked: %d", rt, len(workspaces)))
	for _, ws := range workspaces {
		p.line("  • " + ws)
	}
	if len(workspaces) == 0 && macosUser {
		p.line("[dim]No running macos-user sessions found — nothing to dedupe across.[/dim]")
	} else if len(workspaces) == 0 {
		p.line("[dim]No yolo-* containers found — nothing to dedupe across.[/dim]")
	}

	gs := opts.GlobalStorage()

	// --- Pre-report ---
	before := DiskUsageReport(workspaces, gs, opts.CacheRelocations)
	p.line("")
	p.line(fmt.Sprintf("[bold]Current usage[/bold]  total=%s  (workspaces=%s, global=%s)",
		FmtBytes(before.Total), FmtBytes(before.Workspaces), FmtBytes(before.GlobalStorage)))
	if len(before.Breakdown) > 0 {
		p.line("  [dim]global-storage breakdown (largest first):[/dim]")
		for _, kv := range sortByValueDesc(before.Breakdown) {
			p.line(fmt.Sprintf("    %-20s %12s", kv.name, FmtBytes(kv.size)))
		}
	}
	if len(before.CacheBreakdown) > 0 {
		top := sortByValueDesc(before.CacheBreakdown)
		if len(top) > 5 {
			top = top[:5]
		}
		p.line("  [dim]cache/ top 5 (largest first):[/dim]")
		for _, kv := range top {
			p.line(fmt.Sprintf("    cache/%-14s %12s", kv.name, FmtBytes(kv.size)))
		}
	}
	if len(before.CacheRelocated) > 0 {
		// Its own section, never folded into the totals above: these bytes are
		// on another device, so counting them would misreport what a prune on
		// THIS filesystem can free. The mount point is printed so the user can
		// see at a glance that the relocation actually landed elsewhere.
		p.line("  [dim]relocated cache subdirs (cache_relocations — on other filesystems, NOT in the totals above):[/dim]")
		for _, r := range before.CacheRelocated {
			fs := r.Filesystem
			if fs == "" {
				fs = "unknown"
			}
			p.line(fmt.Sprintf("    cache/%-14s %12s  → %s  (fs %s)", r.Subdir, FmtBytes(r.Bytes), r.Target, fs))
		}
	}
	if imagesBytes := before.CacheBreakdown["images"]; imagesBytes >= imagesHintThreshold {
		// Post-C3 this hint had to change its ADVICE, not just its wording. It used
		// to say "worth moving to HDD storage", which presumes an ongoing
		// production of tars; on podman nothing writes one any more, so what is
		// left is a frozen backlog whose only remaining consumer is the degraded
		// build-failure fallback. Advising relocation would send someone to buy
		// disk for bytes that will never grow and are almost entirely reclaimable.
		p.line(fmt.Sprintf("  [yellow]hint:[/yellow] cache/images holds %s of jail tarballs.  "+
			"Since C3 the podman load path writes none of these — this is a legacy backlog, "+
			"and `yolo prune --apply` reclaims all but the newest few.",
			FmtBytes(imagesBytes)))
		// The old hint said "symlink this subdir" full stop, which is true for
		// cache/images (read only host-side, before any container exists) and
		// actively breaks anything else: the cache is bind-mounted into the
		// jail as ONE unit and podman resolves only that source path, so a
		// symlinked subdir arrives in the container pointing at a path that
		// does not exist there. Name the supported mechanism instead.
		p.line("  [dim]cache/images is only ever read host-side, so a symlink is safe HERE.  " +
			"Other cache subdirs are bind-mounted into the jail, where a symlink dangles — " +
			"relocate one with `yolo config set cache_relocations.<subdir> '\"/absolute/path\"' --user`.[/dim]")
		// Mental model (image-retention.md "A GC is safe at any moment" and disk-footprint.md "Lifecycle sweeps"): the tar here is a one-shot load
		// artifact — streamed into podman's own image store once, then never read
		// again — so pruning it (PruneImageCache, keep=3) is always safe and frees
		// these bytes outright. It is NOT the thing that keeps a running jail
		// alive: that is the image's ~3 GiB /nix/store CLOSURE, kept reachable by
		// the durable build/roots/<sha16> GC root (§1), a wholly separate ledger.
		// Deleting a tar never touches the closure; deleting a live root (never
		// done here without tri-state liveness) would strand a running jail.
		p.line("  [dim](the tar is a one-shot load artifact; the running jail depends on the store " +
			"closure kept alive by its §1 GC root, not on this tar — two separate ledgers.)[/dim]")
	}

	var ledger reclaimLedger
	var totalLinks int
	var removedContainers []string
	var removedImages []string
	var imageCacheBytes int64
	var imageCacheFiles int

	// --- Hardlink dedup ---
	if !opts.NoHardlink && (len(workspaces) > 0 || opts.DedupGlobal) {
		p.line("")
		p.line("[bold]Hardlink dedup[/bold]")
		var entries []Entry
		if len(workspaces) > 0 {
			entries = append(entries, WalkDedupableWorkspaces(workspaces)...)
		}
		if opts.DedupGlobal {
			if opts.MiseStoreExternal {
				entries = append(entries, WalkGlobalDedupableExcludingMise(gs)...)
			} else {
				entries = append(entries, WalkGlobalDedupable(gs)...)
			}
		}
		p.line(fmt.Sprintf("  candidate files: %s", fmtComma(len(entries))))
		if opts.DedupGlobal {
			if opts.MiseStoreExternal {
				p.line("  [dim]scope: workspaces + global cache/home (external mise_store and inactive default mise/ excluded; external mise store is reclaimed by version pruning instead)[/dim]")
			} else {
				p.line("  [dim]scope: workspaces + global cache/mise/home[/dim]")
			}
		} else {
			p.line("  [dim]scope: workspaces only  (pass --dedup-global to include the shared caches)[/dim]")
		}
		saved, links := HardlinkDuplicateFiles(entries, apply)
		p.line(fmt.Sprintf("  %s: %s across %s hardlinks", verb(apply, "would save", "saved"), FmtBytes(saved), fmtComma(links)))
		ledger.add("hardlink_dedup", "hardlink dedup", saved)
		totalLinks += links
	}

	// --- Stopped yolo-* containers ---
	if !opts.NoContainers {
		p.line("")
		p.line("[bold]Stopped yolo-* containers[/bold]")
		if !macosUser {
			removedContainers = PruneStoppedContainers(rt, apply, opts.Exec)
		}
		switch {
		case macosUser:
			p.line(macosUserNotApplicable)
		case len(removedContainers) > 0:
			p.line(fmt.Sprintf("  %s: %d", verb(apply, "would remove", "removed"), len(removedContainers)))
			for _, name := range removedContainers {
				p.line("    • " + name)
			}
		default:
			p.line("  [dim]none[/dim]")
		}
	}

	// --- Scratch volumes of gone jails ---
	// A podman jail's /tmp, /var/tmp and container dirs are NAMED volumes, deleted by a
	// detached remover after the jail exits (scratchvolumes.go). This section removes what
	// that remover never reached: dangling and past the age floor. After the stopped
	// containers, whose removal just above is what leaves a stopped jail's volumes
	// dangling. Unmeasured bytes: a volume's size is a walk of a tree the host user often
	// cannot read (a rootless store's subordinate ids), so the section names, not sizes.
	var removedScratch []string
	p.line("")
	p.line("[bold]Scratch volumes of gone jails[/bold]")
	if macosUser {
		p.line(macosUserNotApplicable)
	} else if rt != "podman" {
		p.line("  [dim]not applicable — this runtime's scratch dirs are tmpfs[/dim]")
	} else {
		removed, failed, known := PruneScratchVolumes(rt, apply, opts.Now(), opts.Exec)
		removedScratch = removed
		switch {
		case !known:
			p.line(fmt.Sprintf("  [dim]skipped — could not list %s volumes; declining to sweep[/dim]", rt))
		case len(removed) == 0 && len(failed) == 0:
			p.line("  [dim]none[/dim]")
		default:
			if len(removed) > 0 {
				p.line(fmt.Sprintf("  %s: %d volume(s)", verb(apply, "would remove", "removed"), len(removed)))
				for _, n := range removed {
					p.line("    • " + n)
				}
			}
			if len(failed) > 0 {
				p.line(fmt.Sprintf("  [yellow]could not remove %d volume(s):[/yellow]", len(failed)))
				for _, n := range failed {
					p.line("    • " + n)
				}
			}
		}
	}

	// --- Apple Container tool disks ---
	// Each workspace's /mise is a disk of its own on Apple Container (OQ-MB1,
	// misevolumes.go). This section removes the disk of a workspace that no longer exists,
	// and the one disk every jail shared before, and names each one. Unmeasured bytes, as
	// for the scratch volumes: `yolo stores` sizes the disks.
	var removedToolDisks []string
	p.line("")
	p.line("[bold]Apple Container tool disks[/bold]  [dim](/mise: one per workspace)[/dim]")
	if rt != "container" {
		p.line("  [dim]not applicable — only Apple Container gives each workspace a tool disk of its own[/dim]")
	} else {
		removed, failed, unattributed, known := PruneMiseVolumes(rt, apply, opts.Exec)
		for _, v := range removed {
			removedToolDisks = append(removedToolDisks, v.Name)
		}
		diskLines := func(vols []MiseVolume) {
			for _, v := range vols {
				_, why := v.State()
				p.line(fmt.Sprintf("    • %s  [dim]%s[/dim]", v.Name, why))
			}
		}
		switch {
		case !known:
			p.line("  [dim]skipped — could not list container volumes; declining to sweep[/dim]")
		case len(removed) == 0 && len(failed) == 0:
			p.line("  [dim]none[/dim]")
		default:
			if len(removed) > 0 {
				p.line(fmt.Sprintf("  %s: %d disk(s)", verb(apply, "would remove", "removed"), len(removed)))
				diskLines(removed)
			}
			if len(failed) > 0 {
				// The runtime refuses a disk a container still names, running or stopped.
				p.line(fmt.Sprintf("  [yellow]could not remove %d disk(s) — a container still uses it, "+
					"or the runtime refused; `container ls --all` lists the containers, and "+
					"`container rm <name>` removes a stopped one:[/yellow]", len(failed)))
				diskLines(failed)
			}
		}
		if known && len(unattributed) > 0 {
			p.line(fmt.Sprintf("  [dim]kept %d disk(s) whose workspace yolo cannot tell; `yolo stores` lists them[/dim]",
				len(unattributed)))
		}
	}

	// --- Orphaned broker relays ---
	p.line("")
	p.line("[bold]Orphaned broker relays[/bold]")
	var live runtime.LiveSet
	if rt != "" && !macosUser {
		live = LiveYoloContainers(rt, opts.Exec)
	}
	if macosUser {
		p.line(macosUserNotApplicable)
	} else if !live.Known {
		p.line(fmt.Sprintf("  [dim]skipped — could not enumerate running jails (%s); declining to sweep[/dim]", rt))
	} else {
		reaped := ReapRelayOrphans(opts.RelayBase, live.Known, live.Names, relayOlderThanSeconds, apply, opts.Now(), opts.RelayKill)
		if len(reaped) > 0 {
			p.line(fmt.Sprintf("  %s: %d relay(s)", verb(apply, "would reap", "reaped"), len(reaped)))
			for _, pidFile := range reaped {
				p.line("    • " + baseName(pidFile))
			}
		} else {
			p.line("  [dim]none[/dim]")
		}
	}

	// --- Old yolo-jail images ---
	if !opts.NoImages {
		p.line("")
		// CurrentImageTags is NOT optional decoration, and since OQ-LS3 it is the
		// WHOLE retention rule rather than a veto on top of one: with no keep
		// window left, passing an empty set here means "remove every image of ours
		// that nothing is running". That is why its readability is a SECOND return
		// rather than an empty map — unknown must decline, not sweep.
		//
		// The count in the header is the EVIDENCE, not a dial: it says how many
		// workspaces this machine will keep an image for, which is the one number
		// a reader of this section needs in order to predict what it will do.
		protectedTags, pointersKnown := CurrentImageTags(opts.BuildDir())
		pointers, _ := ReadCurrentImagePointers(opts.BuildDir())
		p.line(fmt.Sprintf("[bold]Old yolo-jail images[/bold]  "+
			"(keeping each workspace's current image: %d pointer(s))", len(pointers)))
		var declined ImageReapDecline
		if !macosUser {
			removedImages, declined = PruneOldImages(rt, protectedTags, pointersKnown, apply, opts.Exec)
		}
		switch {
		case macosUser:
			p.line(macosUserNotApplicable)
		case declined != "":
			// OQ-LS2, the manual path: the user asked yolo to reclaim and it
			// could not, so this is an ERROR and the command fails. It was a dim
			// "skipped" line, which is the wrong volume in both directions —
			// invisible in a scrollback, and indistinguishable from the ordinary
			// "nothing to remove" below.
			p.line(fmt.Sprintf("  [bold red]FAILED — %s (%s), so nothing was swept.[/bold red]", declined, rt))
			p.line("  [dim]Nothing was removed. This is not \"nothing to remove\": the sweep could not " +
				"establish what is safe to touch, and an unproven set is never a licence to delete.[/dim]")
			if declined == DeclineNoCurrentPointers {
				// THE DAY OQ-LS3 SHIPS, and the only decline a healthy machine can
				// produce. There is nothing wrong with such a host — it simply has
				// not launched since retention stopped being a count — so the line
				// says what supplies the evidence rather than describing a fault.
				p.line("  [dim]Every launch records its own workspace's current image; a machine " +
					"that has not launched since image retention became per-workspace has none " +
					"yet. Launch each workspace whose image you want kept, then re-run.[/dim]")
			}
			decline()
		case len(removedImages) > 0:
			p.line(fmt.Sprintf("  %s: %d", verb(apply, "would remove", "removed"), len(removedImages)))
			for _, img := range removedImages {
				p.line("    • " + img)
			}
		default:
			p.line("  [dim]none[/dim]")
		}
	}

	// --- Cached image tarballs ---
	if !opts.NoImageCache && macosUser {
		p.line("")
		p.line("[bold]Cached image tarballs[/bold]")
		p.line(macosUserNotApplicable)
	} else if !opts.NoImageCache {
		p.line("")
		keepTars := ResolveImageCacheKeep(opts.ImageCacheKeep, rt)
		p.line(fmt.Sprintf("[bold]Cached image tarballs[/bold]  (keep=%d)", keepTars))
		imageCacheBytes, imageCacheFiles = PruneImageCache(joinPath(opts.GlobalCache(), "images"), keepTars, apply)
		// The archive a delivery hands the loader, and the layout it tars, moved out
		// of cache/images to the state dir's image-delivery/ (out of every jail's
		// reach). A launch killed mid-delivery leaves one there; same section, since
		// it is the same kind of bytes.
		deliveryBytes, deliveryDirs := PruneImageDelivery(joinPath(gs, imageDeliveryLeaf), apply)
		if imageCacheFiles > 0 {
			p.line(fmt.Sprintf("  %s: %s across %s file(s)", verb(apply, "would remove", "removed"), FmtBytes(imageCacheBytes), fmtComma(imageCacheFiles)))
		}
		if deliveryDirs > 0 {
			p.line(fmt.Sprintf("  %s: %s across %s interrupted image delivery dir(s) in %s/",
				verb(apply, "would remove", "removed"), FmtBytes(deliveryBytes), fmtComma(deliveryDirs), imageDeliveryLeaf))
		}
		if imageCacheFiles == 0 && deliveryDirs == 0 {
			p.line("  [dim]none[/dim]")
		}
		imageCacheBytes += deliveryBytes
		imageCacheFiles += deliveryDirs
		ledger.add("image_cache", "image tarballs", imageCacheBytes)
	}

	// --- Legacy build-root staging dirs ---
	// Pre-upgrade nix-build-root* dirs from the old host-staging mechanism (now
	// replaced by the baked flake bundle). No liveness gate: nothing binds or
	// creates these any more; only an age grace floor guards a mid-upgrade write.
	var buildRootBytes int64
	var buildRootDirs int
	if !opts.NoBuildRoots {
		p.line("")
		p.line("[bold]Legacy build-root staging dirs[/bold]")
		buildRootBytes, buildRootDirs = PruneLegacyBuildRoots(gs, time.Duration(buildRootOlderThanSeconds*float64(time.Second)), apply, opts.Now())
		if buildRootDirs > 0 {
			p.line(fmt.Sprintf("  %s: %s across %s dir(s)", verb(apply, "would remove", "removed"), FmtBytes(buildRootBytes), fmtComma(buildRootDirs)))
		} else {
			p.line("  [dim]none[/dim]")
		}
		ledger.add("legacy_build_roots", "legacy build roots", buildRootBytes)
	}

	// --- Host-render archive generations ---
	// What `yolo host apply` moves aside when it retires a skill or file it previously
	// delivered. It archives rather than deletes because the ownership record authorizing
	// the removal can be stale, and a stale record plus rm is data loss in the user's own
	// home — so this is the undo buffer for host renders.
	//
	// Prune owns the cleanup, not apply: an unbounded archive is a disk leak, but a
	// destructive sweep must not be a side effect of a render. Keeps the newest few
	// generations rather than applying an age cutoff — the archive answers "undo my last few
	// applies", and an age rule would drop exactly the generation you want at the moment you
	// were iterating.
	var hostArchiveBytes int64
	var hostArchiveGens int
	{
		p.line("")
		p.line("[bold]Host-render archive[/bold]")
		var names []string
		// EVERY BUCKET under archive/, not the single hardcoded `skills` this used to name
		// (V3). Each host kind now archives into its own bucket, so naming one would leave the
		// rest to grow forever while this section reported "none" — and would also strand the
		// legacy generations already sitting under `archive/skills`.
		hostArchiveBytes, hostArchiveGens, names = PruneHostArchiveBuckets(
			joinPath(gs, "archive"), hostArchiveKeep, apply)
		if hostArchiveGens > 0 {
			p.line(fmt.Sprintf("  %s: %s across %s generation(s)",
				verb(apply, "would remove", "removed"), FmtBytes(hostArchiveBytes), fmtComma(hostArchiveGens)))
			// NO SILENT CAPS: name what went, so "reclaimed 40 MB" is auditable rather than
			// something the user has to take on trust about their own home.
			for _, n := range names {
				p.line("    [dim]" + n + "[/dim]")
			}
		} else {
			p.line("  [dim]none[/dim]")
		}
		ledger.add("host_render_archive", "host render archive", hostArchiveBytes)
	}

	// --- Interrupted host agent floor installs ---
	// The floor (paths.HostFloorDir) is self-bounded — each install keeps its program's current
	// and previous version, and `yolo host apply --assert` removes what no selected pack
	// delivers — except for what a KILLED install leaves: a directory with no completion marker,
	// or a Node download in flight. Lock-gated, so an install running now is never touched.
	var hostFloorBytes int64
	var hostFloorItems int
	{
		p.line("")
		p.line("[bold]Interrupted host agent floor installs[/bold]")
		hostFloorBytes, hostFloorItems = PruneHostFloor(joinPath(gs, hostFloorLeaf), apply)
		if hostFloorItems > 0 {
			p.line(fmt.Sprintf("  %s: %s across %s interrupted install(s) in %s/",
				verb(apply, "would remove", "removed"), FmtBytes(hostFloorBytes), fmtComma(hostFloorItems), hostFloorLeaf))
		} else {
			p.line("  [dim]none[/dim]")
		}
		ledger.add("host_floor_interrupted", "interrupted host installs", hostFloorBytes)
	}

	// --- Deselected host agent floor entries ---
	// A program no complete user-scope selection keeps: its launcher and record (the install bytes
	// are retained, and reclaimed by the lease-gated pass below). Under both host_management modes.
	{
		p.line("")
		p.line("[bold]Deselected host agent floor entries[/bold]")
		removals, derr := PruneHostFloorDeselected(joinPath(gs, hostFloorLeaf), apply)
		if derr != nil {
			p.line(fmt.Sprintf("  [yellow]declined: %v[/yellow]", derr))
		} else if len(removals) > 0 {
			for _, r := range removals {
				p.line(fmt.Sprintf("  %s: %s/bin/%s and %s/records/%s.json (%s)",
					verb(apply, "would remove", "removed"), hostFloorLeaf, r.Bin, hostFloorLeaf, r.Bin, r.Why))
			}
		} else {
			p.line("  [dim]none[/dim]")
		}
	}

	// --- Retained host agent floor versions ---
	// Older complete install directories no record currently serves (e.g. superseded by an
	// upgrade or left after a pack was deselected). Host sessions have no process-to-version
	// liveness record, so `yolo host apply --assert` retains them and warns; `yolo prune`
	// is their explicit cleanup, with the same running-session warning.
	var hostFloorRetainedBytes int64
	var hostFloorRetainedItems int
	{
		p.line("")
		p.line("[bold]Retained host agent floor versions[/bold]")
		bytes, items, names, rerr := PruneHostFloorRetained(joinPath(gs, hostFloorLeaf), apply)
		hostFloorRetainedBytes = bytes
		hostFloorRetainedItems = items
		if items > 0 {
			p.line("  [yellow]Warning: a running host session may still read these bytes" + "; automatic lease-gated reclaim removes superseded versions no host session holds a lease on, and `yolo prune --apply` can reclaim more of them, never one a host session holds a lease on[/yellow]")
			p.line(fmt.Sprintf("  %s: %s across %s older program version(s) in %s/",
				verb(apply, "would remove", "removed"), FmtBytes(bytes), fmtComma(items), hostFloorLeaf))
			for _, n := range names {
				p.line("    [dim]" + n + "[/dim]")
			}
		} else if rerr == nil {
			p.line("  [dim]none[/dim]")
		}
		if rerr != nil {
			p.line(fmt.Sprintf("  [bold red]FAILED — %v[/bold red]", rerr))
			decline()
		}
		ledger.add("host_floor_retained", "retained host floor versions", hostFloorRetainedBytes)
	}

	// --- Retained patched-extension host builds ---
	// Unlinked versioned directories under host-trees/ (docs/reference/pi-extensions.md §8.3).
	// Host sessions have no process-to-version liveness record, so `yolo host apply --assert`
	// retains them and warns; `yolo prune` is their explicit cleanup, with the same
	// running-session warning.
	var hostTreesBytes int64
	var hostTreesItems int
	{
		p.line("")
		p.line("[bold]Retained patched-extension host builds[/bold]")
		bytes, items, names, terr := PruneHostTrees(joinPath(gs, hostTreesLeaf), joinPath(gs, "host-skills-manifest.json"), apply)
		hostTreesBytes = bytes
		hostTreesItems = items
		if items > 0 {
			p.line("  [yellow]Warning: a running host session may still read these bytes" + "; automatic lease-gated reclaim removes superseded versions no host session holds a lease on, and `yolo prune --apply` can reclaim more of them, never one a host session holds a lease on[/yellow]")
			p.line(fmt.Sprintf("  %s: %s across %s older patched-extension build(s) in %s/",
				verb(apply, "would remove", "removed"), FmtBytes(bytes), fmtComma(items), hostTreesLeaf))
			for _, n := range names {
				p.line("    [dim]" + n + "[/dim]")
			}
		} else if terr == nil {
			p.line("  [dim]none[/dim]")
		}
		if terr != nil {
			p.line(fmt.Sprintf("  [bold red]FAILED — %v[/bold red]", terr))
			decline()
		}
		ledger.add("host_trees_retained", "retained host trees", hostTreesBytes)
	}

	// --- Ended host launches' session homes ---
	// `yolo host`'s per-launch config directories (hostsessionhomes.go): each exec'd launch's is
	// left for a later sweep, which the next launch runs too. Lease-gated, so the directory of a
	// program still running is never touched.
	{
		p.line("")
		p.line("[bold]Ended host launches' session homes[/bold]  [dim](state dir: " + HostSessionHomesLeaf + "/, one per launch)[/dim]")
		homes := ReapHostSessionHomes(joinPath(gs, HostSessionHomesLeaf), apply, opts.Now(),
			opts.CaptureHostSessionHome)
		if renderHostSessionHomeReap(p, apply, homes) {
			decline()
		}
		ledger.add("host_session_homes", "ended host session homes", homes.Bytes)
	}

	// --- Retired loophole state generations ---
	// What a LAUNCH moves aside when a pack that shipped a loophole leaves `packs`
	// (docs/reference/loophole-system.md#retirement-what-happens-when-a-pack-goes-away).
	// A separate section from the host-render archive above
	// because it is a separate TREE and a separate writer: the render archive lives under
	// GlobalStorage()/archive and is written by `yolo host apply` — the command
	// (docs/reference/loophole-system.md#at-the-host-target-there-is-no-jail) refuses
	// the loophole kind at — while a loophole's state lives under GlobalStorage()/state and
	// is retired on the launch path, the only place deselection is observed.
	//
	// Before this existed nothing here mentioned loopholes at all (measured: `rg -c loophole
	// internal/prune/*.go` returned zero), so a deselected pack's state was either left
	// forever or would have had to be deleted by the launch. Archiving on the launch and
	// reclaiming here keeps prune the only verb that removes, and keeps the undo buffer
	// bounded — the contents can be a CA private key, which is exactly why the launch must
	// not delete it and why an age cutoff would be the wrong rule.
	var loopholeStateBytes int64
	var loopholeStateGens int
	{
		p.line("")
		p.line("[bold]Retired loophole state[/bold]")
		var names []string
		loopholeStateBytes, loopholeStateGens, names = PruneRetiredLoopholeState(
			joinPath(gs, "state"), hostArchiveKeep, apply)
		if loopholeStateGens > 0 {
			p.line(fmt.Sprintf("  %s: %s across %s generation(s)",
				verb(apply, "would remove", "removed"), FmtBytes(loopholeStateBytes), fmtComma(loopholeStateGens)))
			// NO SILENT CAPS, and named with the loopholes inside: "reclaimed 2 MB" tells a
			// user nothing about whether the CA they were looking for just went.
			for _, n := range names {
				p.line("    [dim]" + n + "[/dim]")
			}
		} else {
			p.line("  [dim]none[/dim]")
		}
		ledger.add("retired_loophole_state", "retired loophole state", loopholeStateBytes)
	}

	// --- Superseded install captures ---
	// The machine-wide install-capture store (<gs>/captures, program-delivery.md §6.3): a
	// vendor installer run once in a throwaway jail, content-addressed, then reflinked into
	// every workspace instead of re-downloaded. Entries are gigabytes (claude: 1.2 GB), so
	// something has to remove them.
	//
	// THE REAP RULE IS THE COMPLEMENT OF THE RESOLVER (OQ-PD17), which is why this section
	// owns no policy of its own — no keep-N flag, no age floor. capture.Select is the only
	// code that reads the store, it takes the newest `record` receipt per (bin, platform),
	// and capture.PruneSupersededCaptures deletes exactly what it would not return. There is
	// no unreferenced oracle and none is needed: a reflinked destination survives its
	// source's unlink byte-identical, so the store is a cache, not an allocator, and the
	// worst case of reaping an entry is that the next COLD install re-downloads.
	//
	// IN-JAIL THIS IS A NO-OP BY CONSTRUCTION, not by a refusal: gs is the jail's own
	// per-workspace storage, whose captures/ boot creates and leaves empty, while the machine
	// store arrives as a read-only /ctx/captures bind that is not under gs at all.
	var captureBytes int64
	// Function-scope so the JSON report can name the COUNT as well as the bytes;
	// the human form reads it off reap.Entries inside the block below.
	var captureEntries int
	{
		p.line("")
		p.line("[bold]Superseded install captures[/bold]")
		if opts.CaptureRecords == nil {
			// Never silence: unwired, this section would read every entry as attributed
			// to nothing and reap the whole store, so it declines and says who must fix
			// it. See Options.CaptureRecords.
			p.line("  [dim]skipped — no capture-receipt reader wired (the CLI front door sets it)[/dim]")
		} else {
			reap, err := capture.PruneSupersededCapturesWithOptions(context.Background(), joinPath(gs, capturesLeaf), opts.CaptureRecords, apply, capture.RetireOptions{
				ProtectedKeys: opts.ProtectedCaptureKeys,
			})
			if err == nil && len(reap.Resumed) > 0 {
				p.line(fmt.Sprintf("  [dim]continued %s interrupted retirement(s): %s[/dim]",
					fmtComma(len(reap.Resumed)), strings.Join(reap.Resumed, ", ")))
			}
			switch {
			case err != nil:
				p.line(fmt.Sprintf("  [dim]skipped — %v[/dim]", err))
			case len(reap.Entries) == 0:
				p.line(fmt.Sprintf("  [dim]none  (%s entry(ies) kept — the newest per program)[/dim]",
					fmtComma(reap.Kept)))
			default:
				captureBytes = reap.Bytes
				captureEntries = len(reap.Entries)
				p.line(fmt.Sprintf("  %s: %s across %s entry(ies)  [dim](%s kept — the newest per program)[/dim]",
					verb(apply, "would remove", "removed"), FmtBytes(reap.Bytes),
					fmtComma(len(reap.Entries)), fmtComma(reap.Kept)))
				// NO SILENT CAPS: name every entry and why it went. A capture is a
				// gigabyte of someone's download; "reclaimed 2.4 GB" is not auditable.
				for _, e := range reap.Entries {
					line := fmt.Sprintf("    • %s  %s  [dim]%s[/dim]", e.Key, FmtBytes(e.Bytes), e.Reason())
					if e.Err != nil {
						line += fmt.Sprintf("  [yellow](NOT removed: %v)[/yellow]", e.Err)
					}
					p.line(line)
				}
				p.line("  [dim]the capture manifest survives each reap — drift comparison keeps working, for kilobytes[/dim]")
			}
			// GC-D6: the GC-D3 pass runs through the same guarded retirement path, deduplicated
			// against the superseded sweep above. Dry runs only plan; --apply reports only
			// retirements the fence authorized.
			swept := map[string]bool{}
			for _, e := range reap.Entries {
				swept[e.Key] = true
			}
			if err == nil {
				store := &capture.Store{Dir: joinPath(gs, capturesLeaf)}
				var gcRep capturegc.Report
				var gcErr error
				freeSpace := opts.CaptureFreeSpace
				if freeSpace == nil {
					freeSpace = capturegc.ObservedFreeSpace
				}
				if apply {
					gcRep, gcErr = capturegc.ExecuteWithFree(store, storegc.DefaultPolicy(), opts.Now(), opts.ProtectedCaptureKeys, freeSpace)
				} else {
					gcRep, gcErr = capturegc.PlanWithFree(store, storegc.DefaultPolicy(), opts.Now(), opts.ProtectedCaptureKeys, freeSpace)
				}
				if gcErr != nil {
					p.line(fmt.Sprintf("  [dim]GC-D3 pass skipped — %v[/dim]", gcErr))
				} else {
					var n int
					var b int64
					if apply {
						// Only fence-authorized retirements are reported as removed.
						for _, k := range gcRep.Retired {
							if swept[k] {
								continue
							}
							n++
							p.line(fmt.Sprintf("    • %s  [dim]removed (GC-D3)[/dim]", k))
						}
						b = gcRep.Bytes
					} else {
						for _, a := range gcRep.Plan.Actions {
							if a.Kind != storegc.ActionRetire || a.Key == "" || a.Reason == storegc.ReasonDeadStaging || swept[a.Key] {
								continue
							}
							n++
							b += a.Bytes
							p.line(fmt.Sprintf("    • %s  %s  [dim]%s (GC-D3)[/dim]", a.Key, FmtBytes(a.Bytes), a.Reason))
						}
					}
					if n > 0 {
						captureBytes += b
						captureEntries += n
						p.line(fmt.Sprintf("  %s: %s across %s entry(ies) by the GC-D3 retention policy",
							verb(apply, "would remove", "removed"), FmtBytes(b), fmtComma(n)))
					}
					if gcRep.Skipped > 0 {
						p.line(fmt.Sprintf("  [dim]%s planned entry(ies) retained — protected by a live or handed key, a durable pin, or the retirement fence[/dim]",
							fmtComma(gcRep.Skipped)))
					}
				}
			}
			ledger.add("superseded_captures", "superseded captures", captureBytes)
		}
	}

	// --- Embedded pack trees (the cache base, and TMPDIR's leaked copies) ---
	// The on-disk copies of the packs compiled into a yolo binary. Since the cache
	// rework each build keeps ONE immutable tree under the state dir, leased by every
	// process reading it; before it, every invocation of every command left its own tree
	// in TMPDIR — on a tmpfs /tmp, RAM. See embeddedtrees.go for both evidence rules.
	var embeddedTreeBytes, stagedTreeBytes, legacyTempBytes int64
	var embeddedTreeCount, stagedTreeCount, legacyTempCount int
	if !opts.NoEmbeddedPacks {
		p.line("")
		base := opts.EmbeddedPacksDir()
		// The header names the location by its place in the state dir rather than by
		// absolute path, like every other section: the report is byte-compared across
		// roots (TestRunColorGateHonorsTTY), and `yolo stores` is where paths are listed.
		p.line("[bold]Embedded pack trees[/bold]  [dim](state dir: " + embeddedPacksLeaf + "/, one per build)[/dim]")
		current, hashKnown := opts.EmbeddedHash()
		if hashKnown {
			p.line("  [dim]this build's tree: " + current + " (never removed)[/dim]")
		} else {
			p.line("  [dim]this build's tree is unknown, so every tree is kept[/dim]")
		}
		trees := PruneEmbeddedPackTrees(base, current, hashKnown, apply, opts.Now())
		if renderEmbeddedReap(p, apply, trees, "tree(s)") {
			decline()
		}
		embeddedTreeBytes, embeddedTreeCount = trees.Bytes, trees.RemovedCount()
		ledger.add("embedded_pack_trees", "embedded pack trees", embeddedTreeBytes)

		p.line("")
		p.line("[bold]Staged pack trees[/bold]  [dim](state dir: staged-packs/, shared configured packs)[/dim]")
		staged := PruneStagedPackTrees(opts.StagedPacksDir(), apply, opts.Now())
		if renderEmbeddedReap(p, apply, staged, "tree(s)") {
			decline()
		}
		stagedTreeBytes, stagedTreeCount = staged.Bytes, staged.RemovedCount()
		ledger.add("staged_pack_trees", "staged pack trees", staged.Bytes)

		p.line("")
		dirs := opts.TempDirs()
		p.line("[bold]Leaked embedded-pack temp dirs[/bold]  [dim](TMPDIR and /tmp: earlier builds' per-process copies, and leased fallbacks)[/dim]")
		procs, procsKnown := opts.ProcStarts()
		if !procsKnown {
			p.line("  [dim]the process table could not be read, so no legacy (unleased) dir is removed[/dim]")
		}
		leaked := PruneLegacyEmbeddedTemp(dirs, procs, procsKnown, apply, opts.Now())
		if renderEmbeddedReap(p, apply, leaked, "dir(s)") {
			decline()
		}
		legacyTempBytes, legacyTempCount = leaked.Bytes, leaked.RemovedCount()
		ledger.add("leaked_embedded_temp", "leaked embedded temp dirs", legacyTempBytes)
	}

	if tempRoot := opts.TempRootDir(); tempRoot != "" {
		p.line("")
		p.line("[bold]Host temp root[/bold]  [dim](stale ephemeral scratch under owned temp root)[/dim]")
		tempReap := PruneTempRoot(tempRoot, apply, opts.Now())
		if renderEmbeddedReap(p, apply, tempReap, "entry(ies)") {
			decline()
		}
		ledger.add("host_temp_root", "host temp root", tempReap.Bytes)
	}

	// --- macos-user guest pack trees ---
	// One per launch, in the host-owned staging root. A launch removes its own once its guest
	// has exited; one it had to keep (a guest still running, a table it could not read) waits
	// here for a sweep that can prove no sandbox process may still read it.
	var guestTreeBytes int64
	var guestTreeCount int
	if opts.GuestPackTrees != nil {
		if trees, ok := opts.GuestPackTrees(apply); ok {
			p.line("")
			p.line("[bold]macos-user guest pack trees[/bold]  [dim](staging root: packs/, one per launch)[/dim]")
			if renderEmbeddedReap(p, apply, trees, "tree(s)") {
				decline()
			}
			guestTreeBytes, guestTreeCount = trees.Bytes, trees.RemovedCount()
			ledger.add("macos_guest_pack_trees", "macOS guest pack trees", guestTreeBytes)
		}
	}

	// --- macos-user staged home-overlay and ctx trees ---
	// Each workspace+setup stages into <stateDir>/home-overlay/<cname> and <stateDir>/ctx/<cname>.
	// A deleted workspace can never replace its copy; reap entries whose jail has no running
	// session and that no sandbox process may still read (MSO-D1, MSO-D2).
	var guestHomeOverlayBytes int64
	var guestHomeOverlayCount int
	if opts.GuestHomeOverlays != nil {
		if overlays, ok := opts.GuestHomeOverlays(apply); ok {
			p.line("")
			p.line("[bold]macos-user staged home overlays[/bold]  [dim](staging root: home-overlay/, one per jail)[/dim]")
			if renderEmbeddedReap(p, apply, overlays, "overlay(s)") {
				decline()
			}
			guestHomeOverlayBytes, guestHomeOverlayCount = overlays.Bytes, overlays.RemovedCount()
			ledger.add("macos_guest_home_overlays", "macOS guest home overlays", guestHomeOverlayBytes)
		}
	}

	var guestCtxBytes int64
	var guestCtxCount int
	if opts.GuestCtxDirs != nil {
		if ctxDirs, ok := opts.GuestCtxDirs(apply); ok {
			p.line("")
			p.line("[bold]macos-user staged ctx trees[/bold]  [dim](staging root: ctx/, one per jail)[/dim]")
			if renderEmbeddedReap(p, apply, ctxDirs, "tree(s)") {
				decline()
			}
			guestCtxBytes, guestCtxCount = ctxDirs.Bytes, ctxDirs.RemovedCount()
			ledger.add("macos_guest_ctx_dirs", "macOS guest ctx trees", guestCtxBytes)
		}
	}

	// --- Development bundles ---
	// One read-only bundle per source snapshot `just dev` ran (devbundles.go). Held by
	// liveness — a running jail mounting one, a live process executing out of one — plus the
	// newest DevBundleKeep, and the whole section removes nothing when either liveness question
	// cannot be answered. Runs in-jail too: a developer working inside a jail publishes into
	// the jail's own state dir, and the jail's runtime and /proc are the ones that can answer.
	var devBundleBytes int64
	var devBundleCount int
	if dir := opts.DevBundlesDir(); dir != "" {
		p.line("")
		p.line(fmt.Sprintf("[bold]Development bundles[/bold]  [dim](state dir: %s/, one per `just dev` source snapshot; "+
			"the newest %d are kept)[/dim]", devBundlesLeaf, DevBundleKeep))
		ev := DevBundleEvidence(rt, live, opts.Exec, opts.DevBundleProcs)
		bundles := PruneDevBundles(dir, DevBundleKeep, ev, apply, opts.Now(), nil)
		switch {
		case bundles.OSDecline:
			// No retry changes this answer, so the line names only the by-hand removal.
			p.line(fmt.Sprintf("  [dim]not swept here — %s. Remove a bundle you know is unused by hand: "+
				"%s[/dim]", bundles.Unknown, DevBundleByHand))
		case bundles.Unknown != "":
			p.line(fmt.Sprintf("  [dim]skipped — %s; declining to remove development bundles. "+
				"Re-run once that can be read, or remove a bundle you know is unused by hand: "+
				"%s[/dim]", bundles.Unknown, DevBundleByHand))
		default:
			if renderEmbeddedReap(p, apply, bundles.EmbeddedReap, "bundle(s)") {
				decline()
			}
		}
		devBundleBytes, devBundleCount = bundles.Bytes, bundles.RemovedCount()
		ledger.add("dev_bundles", "dev bundles", devBundleBytes)
	}

	// --- Flake bundle generations (flake-bundles/; BGC-D5) ---
	var flakeBundleBytes int64
	var flakeBundleCount int
	if dir := opts.FlakeBundleDir(); dir != "" {
		p.line("")
		p.line(fmt.Sprintf("[bold]Flake bundle generations[/bold]  [dim](%s)[/dim]", fmtFlakeBundleDesc()))
		sources, sourcesKnown, _ := LivePrefixSources(rt, live, PrefixBinMountDest, opts.Exec)
		res := PruneFlakeBundles(dir, sources, sourcesKnown, apply, opts.Now(), opts.FlakeBundleProcs, nil)
		switch {
		case res.Declined != "":
			p.line(fmt.Sprintf("  [dim]skipped — %s; declining to remove flake-bundle generations.[/dim]", res.Declined))
		case len(res.Removed) == 0:
			p.line("  [dim]none[/dim]")
		default:
			p.line(fmt.Sprintf("  %s: %s across %s generation(s)", verb(apply, "would remove", "removed"), FmtBytes(res.Bytes), fmtComma(len(res.Removed))))
			for _, gen := range res.Removed {
				p.line("    • " + gen)
			}
		}
		flakeBundleBytes, flakeBundleCount = res.Bytes, len(res.Removed)
		ledger.add("flake_bundles", "flake bundles", flakeBundleBytes)
	}

	// --- Pack commit trees (packs/trees; BGC-D1) ---
	var packTreeBytes int64
	var packTreeCount int
	if dir := opts.PacksDir(); dir != "" {
		p.line("")
		p.line(fmt.Sprintf("[bold]Pack commit trees[/bold]  [dim](keep %d newest per repo/subdir + pinned; evict unused > %dd or > %d per group)[/dim]",
			PackTreeKeep, int(PackTreeMaxAge.Hours()/24), PackTreeGroupCeiling))
		res := PrunePackTrees(dir, opts.PackLockPath(), opts.Now(), apply, nil)
		switch {
		case res.Declined != "":
			p.line(fmt.Sprintf("  [yellow]declined: %s — nothing removed[/yellow]", res.Declined))
			decline()
		case len(res.Removed) == 0:
			p.line("  [dim]none[/dim]")
		default:
			if n := res.RemovedCount(); n > 0 {
				p.line(fmt.Sprintf("  %s: %s across %s tree(s)", verb(apply, "would remove", "removed"), FmtBytes(res.Bytes), fmtComma(n)))
			}
			for _, e := range res.Removed {
				if e.Err != nil {
					p.line(fmt.Sprintf("  [yellow]could not remove %s: %v[/yellow]", e.Name, e.Err))
					decline()
					continue
				}
				p.line(fmt.Sprintf("    • %s (%s; %s)", e.Name, FmtBytes(e.Bytes), e.Why))
			}
		}
		packTreeBytes, packTreeCount = res.Bytes, res.RemovedCount()
		ledger.add("pack_trees", "pack trees", packTreeBytes)
	}

	// --- Orphaned image GC roots ---
	// The durable per-image roots (build/roots/<sha16>, image-retention.md "A GC is safe at any moment") that
	// keep a `nix-collect-garbage` from deleting a jail's closure. Reap the ones
	// unused for the retention horizon, so a later nix GC can reclaim the store
	// paths — except the root of any image a container is running on, which is
	// held by liveness (OQ-LS4, PruneOrphanImageRoots). Reports a COUNT, not
	// bytes — removing a symlink frees ~0 directly (the closure bytes come back
	// only on a subsequent nix GC), so it must not inflate the reclaimed-bytes
	// total (nor the golden-pinned summary line).
	if !opts.NoImageRoots && macosUser {
		p.line("")
		p.line("[bold]Orphaned image GC roots[/bold]")
		p.line(macosUserNotApplicable)
	} else if !opts.NoImageRoots {
		p.line("")
		p.line("[bold]Orphaned image GC roots[/bold]")
		// THE LIVENESS SET IS ASKED OF THE RUNTIME, and an unanswerable runtime
		// or an unmappable running jail reaps nothing: reaping is the dangerous
		// direction (liveimageroots.go). A dim skip naming the missing evidence,
		// like the prefix-root sibling below, not a failed command.
		liveKeys, keysKnown, why := LiveImageRootKeys(rt, opts.BuildDir(), opts.Exec)
		reaped := PruneOrphanImageRoots(joinPath(opts.BuildDir(), "roots"),
			liveKeys, keysKnown, ImageRootRetention, apply, opts.Now())
		switch {
		case !keysKnown:
			p.line(fmt.Sprintf("  [dim]skipped — %s[/dim]", why))
		case len(reaped) > 0:
			p.line(fmt.Sprintf("  %s: %s root(s) unused for %s  [dim](nix store paths reclaimed by a later nix GC; "+
				"roots of running images are kept)[/dim]",
				verb(apply, "would remove", "removed"), fmtComma(len(reaped)), ImageRootRetention))
		default:
			p.line("  [dim]none[/dim]")
		}
	}

	// --- yolo's own superseded store outputs ---
	//
	// OQ-BF3/L3: ≥ 28.8 GB with ≈ 0.43 GB/day of accrual and no collector at
	// all. NOT a store GC — a named, self-scoped deletion of paths yolo itself
	// realized, gated on OQ-BF4's rooting and on nix's own liveness refusal. See
	// internal/prune/storeoutputs.go for why each of those three is load-bearing.
	if !opts.InJail() && !opts.NoImageRoots && macosUser {
		p.line("")
		p.line("[bold]yolo's own superseded store outputs[/bold]")
		p.line(macosUserNotApplicable)
	} else if !opts.InJail() && !opts.NoImageRoots {
		p.line("")
		p.line("[bold]yolo's own superseded store outputs[/bold]")
		rootDirs := []string{
			joinPath(opts.BuildDir(), "roots"),
			joinPath(opts.BuildDir(), "prefix-roots"),
		}
		// Same in-use guard as the launch path's pass: a prefix a live jail is
		// executing from is not superseded, whether or not anything rooted it.
		// An unenumerable runtime declines the section rather than proceeding.
		inUseSources, srcKnown, why := LivePrefixSources(rt, live, PrefixBinMountDest, opts.Exec)
		inUse := map[string]bool{}
		for src := range inUseSources {
			if sp := PrefixStorePathOf(src); sp != "" {
				inUse[sp] = true
			}
		}
		var candidates, removed []string
		if srcKnown {
			candidates = SupersededStoreOutputs(hostNixStoreDir, rootDirs, inUse, StoreOutputGrace, opts.Now())
			removed = DeleteSupersededStoreOutputs(candidates, apply, opts.Exec)
		}
		switch {
		case !srcKnown:
			// THE REASON IS NAMED, because the undifferentiated version of this
			// line hid a standing fault for weeks: it read identically whether
			// podman was down, one odd container had poisoned the answer, or
			// nothing was running. See LivePrefixDecline.
			p.line(fmt.Sprintf("  [dim]skipped — %s; declining to delete store paths[/dim]", why))
		case len(candidates) == 0:
			p.line("  [dim]none[/dim]")
		default:
			p.line(fmt.Sprintf("  %s: %s of %s output(s)  [dim](by name; nix refuses any that is still live)[/dim]",
				verb(apply, "would remove", "removed"), fmtComma(len(removed)), fmtComma(len(candidates))))
			for _, sp := range removed {
				p.line("    • " + describeStoreOutput(hostNixStoreDir, sp))
			}
		}
	}

	// --- Prefix GC roots (the jail's own binaries) ---
	//
	// A SEPARATE SECTION from the image roots above, with the OPPOSITE policy,
	// and the split is OQ-BF4's whole content: image roots reap on age because
	// losing one costs a rebuild; a prefix root is what a RUNNING jail executes
	// pid1 out of, so it is held by liveness and reaped only when no container is
	// on it. See internal/prune/prefixroots.go.
	if !opts.NoImageRoots {
		p.line("")
		p.line("[bold]Orphaned prefix GC roots[/bold]  [dim](the jail's own binaries)[/dim]")
		if macosUser {
			p.line(macosUserNotApplicable)
		} else if sources, srcKnown, why := LivePrefixSources(rt, live, prefixBinMountDest, opts.Exec); !srcKnown {
			p.line(fmt.Sprintf("  [dim]skipped — %s; declining to sweep[/dim]", why))
		} else {
			reaped := PruneOrphanPrefixRoots(joinPath(opts.BuildDir(), "prefix-roots"),
				sources, srcKnown, apply, opts.Now())
			// THE THIRD AMBIGUITY, answered on the SUCCESS path: "nothing to reap"
			// and "nothing was running to reap against" printed the same bare
			// "none". The consulted count separates them without a second line.
			consulted := fmt.Sprintf("  [dim](%s running jail(s) consulted, %s executing from a prefix)[/dim]",
				fmtComma(len(live.Names)), fmtComma(len(sources)))
			if len(reaped) > 0 {
				p.line(fmt.Sprintf("  %s: %s root(s)  [dim](no running jail is executing from these)[/dim]",
					verb(apply, "would remove", "removed"), fmtComma(len(reaped))))
			} else {
				p.line("  [dim]none[/dim]" + consulted)
			}
		}
	}

	// --- Dangling build out-links ---
	// build/run-result-<pid> symlinks whose nix store target is already gone
	// (storage §4). A dangling symlink protects nothing, so this needs NO liveness
	// gate — pure cleanup, safe in-jail. Reports a COUNT (removing a symlink frees
	// ~0 bytes directly), never folded into the reclaimed-bytes summary.
	if !opts.NoImageRoots {
		p.line("")
		p.line("[bold]Dangling build out-links[/bold]")
		swept := SweepDanglingOutLinks(opts.BuildDir(), apply)
		if len(swept) > 0 {
			p.line(fmt.Sprintf("  %s: %s link(s)", verb(apply, "would remove", "removed"), fmtComma(len(swept))))
			for _, link := range swept {
				p.line("    • " + baseName(link))
			}
		} else {
			p.line("  [dim]none[/dim]")
		}
	}

	// --- Retired and aged build links (buildstate.go) ---
	if !opts.NoImageRoots && macosUser {
		p.line("")
		p.line("[bold]Old build links[/bold]")
		p.line(macosUserNotApplicable)
	} else if !opts.NoImageRoots {
		renderBuildStateLinks(p, rt, live, opts.BuildDir(), apply, opts)
	}

	// --- Orphaned agent staging ---
	// AGENTS_DIR/<cname> briefing/skill staging dirs whose container is neither
	// live nor tracked (storage §4). One dir accumulates per distinct container
	// name forever; this reclaims real bytes, so it folds into the summary. Uses
	// the SAME tri-state liveness as the other sweeps: unknown → decline.
	var agentStagingBytes int64
	var agentStagingDirs int
	var sharedCopyBytes int64
	var sharedCopyCount int
	if !opts.NoBuildRoots {
		p.line("")
		p.line("[bold]Orphaned agent staging[/bold]")
		// THE KNOWN SET IS live ∪ tracked ∪ SESSIONS, the third term under every runtime
		// (SessionStagingNames says why). On macos-user there is no live container set to ask
		// for, and none to need: a container jail on the same Mac keeps its tracking file for its
		// whole life, and that backend's own jails are its sessions.
		sessionNames, sessionsKnown := SessionStagingNames(opts.AgentsDir(), paths.HostServicesBase(paths.IsMacOS))
		switch {
		case !macosUser && !live.Known:
			p.line(fmt.Sprintf("  [dim]skipped — could not enumerate running jails (%s); declining to sweep[/dim]", rt))
			p.line(runtimeDeclineNextStep(rt))
			decline()
		case !sessionsKnown:
			p.line("  [dim]skipped — could not list the host-services sessions; declining to sweep[/dim]")
			p.line(sessionsDeclineNextStep())
			decline()
		default:
			known := TrackedContainerNames(opts.ContainerDir())
			for name := range live.Names {
				known[name] = struct{}{}
			}
			for name := range sessionNames {
				known[name] = struct{}{}
			}
			var names []string
			agentStagingBytes, agentStagingDirs, names = PruneOrphanAgentStaging(opts.AgentsDir(), known,
				true, time.Duration(buildRootOlderThanSeconds*float64(time.Second)), apply, opts.Now())
			if agentStagingDirs > 0 {
				p.line(fmt.Sprintf("  %s: %s across %s dir(s)", verb(apply, "would remove", "removed"), FmtBytes(agentStagingBytes), fmtComma(agentStagingDirs)))
				for _, n := range names {
					p.line("    • " + n)
				}
			} else {
				p.line("  [dim]none[/dim]")
			}
			ledger.add("agent_staging", "agent staging", agentStagingBytes)
		}
	}

	// --- Stale staging inside active agent staging dirs ---
	// The pack-trees, home skeletons and discard batches a crashed launch left inside an
	// AGENTS_DIR/<cname> whose container is still live or tracked (BGC-D3). Same known set and
	// tri-state as the orphan sweep above, plus the live containers' mount sources: a tree or
	// skeleton a live jail mounts is never stale.
	if !opts.NoBuildRoots {
		p.line("")
		p.line("[bold]Stale staging inside active agent dirs[/bold]  [dim](pack-trees, home, .discard, tree-copies past 1h)[/dim]")
		sessionNames, sessionsKnown := SessionStagingNames(opts.AgentsDir(), paths.HostServicesBase(paths.IsMacOS))
		var mountSources map[string]bool
		mountsKnown := false
		if macosUser {
			mountsKnown = true // no container runtime: the sessions are the whole live set
		} else if live.Known {
			mountSources, mountsKnown = LiveMountSourceSet(rt, live, opts.Exec)
		}
		switch {
		case !macosUser && !live.Known:
			p.line(fmt.Sprintf("  [dim]skipped — could not enumerate running jails (%s); declining to sweep[/dim]", rt))
			p.line(runtimeDeclineNextStep(rt))
			decline()
		case !sessionsKnown:
			p.line("  [dim]skipped — could not list the host-services sessions; declining to sweep[/dim]")
			p.line(sessionsDeclineNextStep())
			decline()
		case !mountsKnown:
			p.line(fmt.Sprintf("  [dim]skipped — could not read a running jail's mounts from %s; declining to sweep[/dim]", rt))
			p.line(runtimeDeclineNextStep(rt))
			decline()
		default:
			known := TrackedContainerNames(opts.ContainerDir())
			for name := range live.Names {
				known[name] = struct{}{}
			}
			for name := range sessionNames {
				known[name] = struct{}{}
			}
			b, n, names := PruneStaleAgentSubdirsGuarded(opts.AgentsDir(), known, mountSources, true, true, true,
				StaleAgentSubdirGrace, apply, opts.Now(), nil)
			if n > 0 {
				p.line(fmt.Sprintf("  %s: %s across %s entr(ies)", verb(apply, "would remove", "removed"), FmtBytes(b), fmtComma(n)))
				for _, name := range names {
					p.line("    • " + name)
				}
			} else {
				p.line("  [dim]none[/dim]")
			}
			ledger.add("stale_agent_subdirs", "stale staging in active agent dirs", b)
		}
	}

	// --- Shared tree copies (STC-D1..D5) ---
	// Per slug the newest valid copy is kept; a copy a launch leases or a live container mounts is
	// kept too. Mount evidence comes from every container runtime that could hold a copy: the
	// target runtime, and podman whenever it is installed (also beside container and macos-user).
	// A target runtime that cannot answer declines; a sibling that cannot answer is reported
	// and the command still exits 0 (OQ-LS2, image-retention.md "Declining, and how loud").
	if !opts.NoBuildRoots {
		p.line("")
		p.line("[bold]Shared tree copies[/bold]  [dim](superseded or unleased copies, newest valid kept)[/dim]")
		var rts []string
		if !macosUser && rt != "" {
			rts = append(rts, rt)
		}
		if opts.HasBinary("podman") && rt != "podman" {
			rts = append(rts, "podman")
		}
		mountSources := map[string]bool{}
		mountsKnown, mountTarget := true, true
		mountWhy := ""
		for _, mrt := range rts {
			mlive := live
			if mrt != rt || macosUser {
				mlive = LiveYoloContainers(mrt, opts.Exec)
			}
			srcs, ok := LiveMountSourceSet(mrt, mlive, opts.Exec)
			if !ok {
				mountsKnown, mountWhy, mountTarget = false, mrt, mrt == rt && !macosUser
				break
			}
			for src := range srcs {
				mountSources[src] = true
			}
		}
		switch {
		case !mountsKnown && mountTarget:
			p.line(fmt.Sprintf("  [dim]skipped — could not read a running jail's mounts from %s; declining to sweep[/dim]", mountWhy))
			p.line(runtimeDeclineNextStep(mountWhy))
			decline()
		case !mountsKnown:
			p.line(fmt.Sprintf("  [dim]skipped — could not read a running jail's mounts from %s (not the target runtime); declining to sweep[/dim]", mountWhy))
			p.line(runtimeDeclineNextStep(mountWhy))
		default:
			rep := PruneSharedTreeCopies(opts.SharedTreeRoot(), mountSources, true, apply, opts.Now(), nil)
			sharedCopyBytes, sharedCopyCount = rep.Bytes, rep.Removed
			switch {
			case rep.Declined:
				p.line("  [dim]skipped — could not read the shared tree-copy root; declining to sweep[/dim]")
				decline()
			case rep.Removed == 0:
				p.line("  [dim]none[/dim]")
			default:
				p.line(fmt.Sprintf("  %s: %s across %s copy(ies)", verb(apply, "would remove", "removed"), FmtBytes(rep.Bytes), fmtComma(rep.Removed)))
				for _, n := range rep.Names {
					p.line("    • " + n)
				}
			}
			for _, e := range rep.Errors {
				p.line("  [dim]" + e + "[/dim]")
				decline()
			}
			ledger.add("shared_tree_copies", "shared tree copies", rep.Bytes)
		}
	}

	// --- Orphaned per-jail state ---
	// The lock files, logs, owner files, current-image pointers and approval records one
	// container name leaves under global storage (orphancname.go has the rules). Same
	// --no-build-roots gate as agent staging, its sibling class. Its known set asks the runtime
	// for containers in ANY state (a stopped container still owns its name), so it cannot reuse
	// the live set above. On macos-user the known set is the tracking files and the sessions
	// (BF-D2), plus the any-state listing of every container runtime installed beside it, read
	// through the same helper the macos-user housekeeping slot uses; one that is installed but
	// cannot answer declines.
	if !opts.NoBuildRoots {
		p.line("")
		p.line(fmt.Sprintf("[bold]Orphaned per-jail state[/bold]  [dim](locks, logs, owners, current-image pointers, approvals; untouched for %dd)[/dim]",
			int(OrphanCnameAgeFloor/(24*time.Hour))))
		runtimes := []string{rt}
		if macosUser {
			runtimes = InstalledContainerRuntimes(opts.HasBinary)
		}
		listed, failedRT, listedOK := AllYoloContainerNamesOf(runtimes, opts.Exec)
		sessionKeys, sessionsKnown := LiveSessionKeys(paths.HostServicesBase(paths.IsMacOS))
		switch {
		case !listedOK:
			p.line(fmt.Sprintf("  [dim]skipped — could not list the runtime's containers (%s); declining to sweep[/dim]", failedRT))
			p.line(runtimeDeclineNextStep(failedRT))
			if !macosUser {
				decline()
			} else {
				// OQ-LS2: a runtime installed beside macos-user is one the user did not
				// target; one that is not answering (a stopped podman machine) is
				// informational and does not fail the command.
				p.line("  [dim]This runtime is installed beside macos-user but not in use, so this does not fail the command.[/dim]")
			}
		case !sessionsKnown:
			p.line("  [dim]skipped — could not list the host-services sessions; declining to sweep[/dim]")
			p.line(sessionsDeclineNextStep())
			decline()
		default:
			known := TrackedContainerNames(opts.ContainerDir())
			for name := range listed {
				known[name] = struct{}{}
			}
			rep := PruneOrphanCnameStateGuarded(OrphanCnameDirsUnder(gs, opts.BuildDir(), opts.ContainerDir()),
				known, sessionKeys, true, apply, opts.Now(), nil)
			if rep.Files > 0 {
				var parts []string
				for _, class := range []string{OrphanClassLocks, OrphanClassLogs, OrphanClassOwners,
					OrphanClassCurrentImages, OrphanClassApprovals} {
					if n := rep.ByClass[class]; n > 0 {
						parts = append(parts, fmt.Sprintf("%s %s", fmtComma(n), class))
					}
				}
				p.line(fmt.Sprintf("  %s: %s file(s) (%s) of %s container name(s), %s",
					verb(apply, "would remove", "removed"), fmtComma(rep.Files), strings.Join(parts, ", "),
					fmtComma(len(rep.Names)), FmtBytes(rep.Bytes)))
				const listCap = 20
				for i, n := range rep.Names {
					if i == listCap {
						p.line(fmt.Sprintf("    [dim]… and %s more[/dim]", fmtComma(len(rep.Names)-listCap)))
						break
					}
					p.line("    • " + n)
				}
			} else {
				p.line("  [dim]none[/dim]")
			}
			if rep.Busy > 0 {
				p.line(fmt.Sprintf("  [dim]kept %s lock file(s) another process holds; the next run retries them[/dim]",
					fmtComma(rep.Busy)))
			}
			ledger.add("orphaned_jail_state", "orphaned per-jail state", rep.Bytes)
		}
	}

	// --- Shadowed seed subtrees ---
	var shadowedBytes int64
	var shadowedItems int
	if !opts.NoShadowedHome {
		p.line("")
		p.line("[bold]Shadowed seed subtrees[/bold]")
		p.line(fmt.Sprintf("  [dim]targets: %s (each overlay-masked at runtime)[/dim]", strings.Join(ShadowedHomePaths, ", ")))
		shadowedBytes, shadowedItems = PruneShadowedHome(opts.GlobalHome(), apply)
		if shadowedItems > 0 {
			p.line(fmt.Sprintf("  %s: %s across %s path(s)", verb(apply, "would remove", "removed"), FmtBytes(shadowedBytes), fmtComma(shadowedItems)))
		} else {
			p.line("  [dim]none[/dim]")
		}
		ledger.add("shadowed_home", "shadowed seed paths", shadowedBytes)
	}

	// --- Retired private npm caches ---
	npmWorkspaces := workspaces
	if opts.Workspace != "" && !slices.Contains(npmWorkspaces, opts.Workspace) {
		npmWorkspaces = append(slices.Clone(npmWorkspaces), opts.Workspace)
	}
	retiredBytes, retiredDirs := PruneRetiredNpmCaches(npmWorkspaces, RetiredNpmCacheAge, apply, opts.Now())
	if retiredDirs > 0 {
		p.line("")
		p.line("[bold]Retired npm caches[/bold]")
		p.line(fmt.Sprintf("  %s: %s across %s dir(s)", verb(apply, "would remove", "removed"), FmtBytes(retiredBytes), fmtComma(retiredDirs)))
		ledger.add("retired_npm_caches", "retired npm caches", retiredBytes)
	}

	// --- Cache purge (age-based) ---
	var cacheBytes int64
	var cacheFiles int
	if opts.CacheAge > 0 {
		subdirs := append([]string{}, CachePurgeDefaultSubdirs...)
		if opts.PurgeHeavyCaches {
			subdirs = append(subdirs, CachePurgeHeavySubdirs...)
		}
		p.line("")
		p.line(fmt.Sprintf("[bold]Cache purge[/bold]  (subdirs=%s, age > %dd)", strings.Join(subdirs, ","), opts.CacheAge))
		// Each purged subdir that is relocated is named with its real target:
		// the walk goes there, not to the empty stub under cache/, and a purge
		// that deletes files outside the storage root should say so.
		for _, sub := range subdirs {
			if _, forbidden := cachePurgeForbidden[sub]; forbidden {
				continue // the engine refuses it; don't announce a purge that won't happen
			}
			if target := opts.CacheRelocations[sub]; target != "" {
				p.line(fmt.Sprintf("  [dim]%s is relocated — purging %s[/dim]", sub, target))
			}
		}
		// Bounded like the launch's pass (CI-D7): a cache can hold hundreds of thousands of files.
		// --apply resumes where the last removal stopped, the launch slot's or an earlier
		// `yolo prune --apply`'s (the same cursor, CachePurgeProgress.Apply), so running it again
		// goes on rather than walking the same first subdir again. A dry run always starts at the
		// beginning and moves no cursor.
		var from CachePurgeCursor
		progressPath := joinPath(opts.BuildDir(), CachePurgeProgressName)
		if apply {
			from = LoadCachePurgeProgress(progressPath).Apply
		}
		res := PurgeCacheByAgeFrom(joinPath(gs, "cache"), subdirs, opts.CacheRelocations,
			float64(opts.CacheAge), apply, opts.Now(), nil, purgeClock().Add(CachePurgeBudget), from)
		cacheBytes, cacheFiles = res.Bytes, res.Files
		if apply {
			// RELOADED just before the save, and only the removal's place written: this command
			// takes no housekeeping lock, and a launch's slot may have moved the measurement's
			// place (or its own removal's) while the walk ran. The last writer of Apply wins,
			// which at worst walks some of a cycle twice.
			progress := LoadCachePurgeProgress(progressPath)
			progress.Apply = res.Next
			SaveCachePurgeProgress(progressPath, progress)
		}
		p.line(fmt.Sprintf("  %s: %s across %s files", verb(apply, "would remove", "removed"), FmtBytes(cacheBytes), fmtComma(cacheFiles)))
		for _, f := range res.Failed {
			p.line(fmt.Sprintf("  [yellow]could not finish removing %s — check its permissions and run "+
				"`yolo prune --apply` again[/yellow]", f))
		}
		if res.Partial {
			next := "run `yolo prune --apply` again to continue from there"
			if !apply {
				next = "`yolo prune --apply` removes as it walks and continues from where it stops, run after run"
			}
			p.line(fmt.Sprintf("  [yellow]partial: stopped at the %s budget, so this is a lower bound (%s) — %s[/yellow]",
				CachePurgeBudget, res.Describe(), next))
		} else if !from.IsStart() {
			p.line(fmt.Sprintf("  [dim]resumed at %s/%s, where the last removal stopped; %s[/dim]", from.Sub, from.Path, res.Describe()))
		}
		// The OQ-GSM2 byte cap over the same allowlist (built in; no key). It runs after the age
		// cutoff, so it only ever evicts what the cutoff left, oldest mtime first.
		sized := PurgeCacheToSize(joinPath(gs, "cache"), CachePurgeDefaultSubdirs, opts.CacheRelocations,
			CacheSizeHighBytes, CacheSizeTargetBytes, apply, nil, purgeClock().Add(CachePurgeBudget))
		if sized.Evicted {
			p.line(fmt.Sprintf("  over the %s cap (%s allowlisted): %s oldest-first, %s across %s files",
				FmtBytes(CacheSizeHighBytes), FmtBytes(sized.Total), verb(apply, "would remove", "removed"),
				FmtBytes(sized.Bytes), fmtComma(sized.Files)))
			for _, f := range sized.Failed {
				p.line(fmt.Sprintf("  [yellow]could not finish removing %s — check its permissions and run "+
					"`yolo prune --apply` again[/yellow]", f))
			}
			if sized.Partial {
				p.line(fmt.Sprintf("  [yellow]size pass stopped at the %s budget — run `yolo prune --apply` again[/yellow]", CachePurgeBudget))
			}
		}
		ledger.add("caches", "cache files", cacheBytes)
		ledger.add("caches", "cache files (size cap)", sized.Bytes)
	}

	// --- Sealed build cache purge (age-based, SBC-D5) ---
	var buildCacheBytes int64
	var buildCacheFiles int
	if opts.CacheAge > 0 {
		buildCacheRoot := joinPath(gs, paths.SealedBuildCacheLeaf)
		res := PurgeSealedBuildCache(buildCacheRoot, float64(opts.CacheAge), apply, opts.Now(), nil, purgeClock().Add(CachePurgeBudget))
		buildCacheBytes, buildCacheFiles = res.Bytes, res.Files
		if buildCacheFiles > 0 || len(res.Failed) > 0 || res.Partial {
			p.line("")
			p.line(fmt.Sprintf("[bold]Sealed build cache purge[/bold]  (subdirs=go-build,go-mod,npm,pnpm-store,uv,cargo-registry,cargo-git, age > %dd)", opts.CacheAge))
			p.line(fmt.Sprintf("  %s: %s across %s file(s)", verb(apply, "would remove", "removed"), FmtBytes(buildCacheBytes), fmtComma(buildCacheFiles)))
			for _, f := range res.Failed {
				p.line(fmt.Sprintf("  [yellow]could not finish removing %s — check its permissions and run "+
					"`yolo prune --apply` again[/yellow]", f))
			}
			if res.Partial {
				p.line(fmt.Sprintf("  [yellow]partial: stopped at the %s budget, so this is a lower bound — run `yolo prune --apply` again to continue[/yellow]",
					CachePurgeBudget))
			}
		}
		ledger.add("sealed_build_cache", "build cache", buildCacheBytes)
	}

	// --- Sealed keyed build cache purge (age-based, CBC-D6) ---
	var keyedCacheBytes int64
	var keyedCacheFiles int
	if opts.CacheAge > 0 {
		keyedCacheRoot := joinPath(gs, "build-cache-keyed")
		res := PurgeSealedKeyedCache(keyedCacheRoot, float64(opts.CacheAge), apply, opts.Now(), nil, purgeClock().Add(CachePurgeBudget))
		keyedCacheBytes, keyedCacheFiles = res.Bytes, res.Files
		if keyedCacheFiles > 0 || len(res.Failed) > 0 || res.Partial {
			p.line("")
			p.line(fmt.Sprintf("[bold]Sealed keyed build cache purge[/bold]  (age > %dd)", opts.CacheAge))
			p.line(fmt.Sprintf("  %s: %s across %s file(s)", verb(apply, "would remove", "removed"), FmtBytes(keyedCacheBytes), fmtComma(keyedCacheFiles)))
			for _, f := range res.Failed {
				p.line(fmt.Sprintf("  [yellow]could not finish removing %s — check its permissions and run "+
					"`yolo prune --apply` again[/yellow]", f))
			}
			if res.Partial {
				p.line(fmt.Sprintf("  [yellow]partial: stopped at the %s budget, so this is a lower bound — run `yolo prune --apply` again to continue[/yellow]",
					CachePurgeBudget))
			}
		}
		ledger.add("sealed_keyed_cache", "keyed caches", keyedCacheBytes)
	}

	// --- Copilot's self-update store (copilot/pkg; copilotpkg.go) ---
	// The launch's slot reaps it automatically, once a day; this is the same rule on demand, with
	// the same veto: the running jails' start times, asked of the runtime, or a decline. On
	// macos-user it is that backend's own stores (.cache and Library/Caches, including
	// per-workspace seatbelt-self homes), judged by its sessions; the shared cache's Linux
	// store is a container runtime's to judge (`YOLO_SETUP=podman-self yolo prune`).
	{
		stores := []CopilotPkgStore{{CacheRoot: joinPath(gs, "cache"), Label: "cache/copilot/pkg"}}
		jails := func() JailStarts { return RunningJailStarts(rt, opts.Exec) }
		if macosUser {
			copilotWorkspaces := append([]string(nil), workspaces...)
			if opts.Workspace != "" {
				copilotWorkspaces = append(copilotWorkspaces, opts.Workspace)
			}
			stores = CopilotPkgStoresMacosUser(gs, copilotWorkspaces)
			var cached *JailStarts
			jails = func() JailStarts {
				if cached == nil {
					js := MacosUserJailStarts(paths.HostServicesBase(paths.IsMacOS))
					cached = &js
				}
				return *cached
			}
		}
		for _, s := range stores {
			res := PruneCopilotPkgStore(s, CopilotPkgKeep, CopilotPkgGrace, opts.Now(), jails, apply, nil)
			p.line("")
			p.line(fmt.Sprintf("[bold]Copilot self-update versions[/bold]  (%s; keep the newest %d "+
				"complete per platform, and any a running jail may still use)", s.Label, CopilotPkgKeep))
			switch {
			case res.Declined != "" && rt == "container":
				p.line("  [yellow]not judged on Apple Container, which yolo reads no jail start time from yet — " +
					"disk-footprint.md's open gap \"Parity gap: Apple Container's Copilot self-update class\" is " +
					"the fix and names the Mac check that unblocks it[/yellow]")
			case res.Declined != "":
				p.line(fmt.Sprintf("  [yellow]declined: %s — nothing removed; run `yolo prune --apply` where the "+
					"runtime that runs your jails can list them[/yellow]", res.Declined))
			case len(res.Removed) == 0 && len(res.Failed) == 0:
				p.line("  [dim]none[/dim]")
			}
			for _, v := range res.Removed {
				p.line(fmt.Sprintf("  %s %s (%s)", verb(apply, "would remove", "removed"), v.Display(), FmtBytes(v.Bytes)))
			}
			for _, v := range res.Failed {
				p.line(fmt.Sprintf("  [yellow]could not remove %s: %s — check its permissions and run "+
					"`yolo prune --apply` again[/yellow]", v.Display(), v.Err))
			}
			ledger.add("copilot_self_update", "Copilot self-update versions", res.Bytes)
		}
	}

	// --- Unused tool versions in the shared mise store (disk-footprint.md OQ-DF4) ---
	// The versions no jail on this machine has used for 30 days, judged from every jail's use
	// record (miseversions.go). The launch offers them once they total 1 GiB; this is the same
	// reclaimer, on demand and at any size.
	miseSweep := renderMiseVersions(p, opts, opts.MiseStore(), live, apply)
	if miseSweep.Declined != "" {
		decline()
	}
	ledger.add("mise_versions", "mise tool versions (removed)", miseSweep.RemovedBytes)
	if !apply {
		ledger.add("mise_versions", "mise tool versions", miseSweep.Bytes+miseSweep.LeftoverBytes)
	}

	// --- Agent log purge (age-based) ---
	// Regenerable per-agent LOG dirs (AgentLogSubdirs)
	// under each tracked workspace's overlay + the shared cache (storage §4).
	// Shares the --cache-age knob. DELIBERATELY EXCLUDES the Claude session
	// transcripts (claude/projects) — durable, non-regenerable user data the
	// memory system reads, not cache. See agentlogs.go.
	var agentLogBytes int64
	var agentLogFiles int
	if opts.CacheAge > 0 {
		p.line("")
		p.line(fmt.Sprintf("[bold]Agent log purge[/bold]  (%s; age > %dd)", strings.Join(AgentLogSubdirs(), ", "), opts.CacheAge))
		p.line("  [dim]Claude transcripts (claude/projects) are durable user data — never purged[/dim]")
		agentLogBytes, agentLogFiles = PurgeAgentLogs(workspaces, opts.GlobalCache(), float64(opts.CacheAge), apply, opts.Now())
		if agentLogFiles > 0 {
			p.line(fmt.Sprintf("  %s: %s across %s file(s)", verb(apply, "would remove", "removed"), FmtBytes(agentLogBytes), fmtComma(agentLogFiles)))
		} else {
			p.line("  [dim]none[/dim]")
		}
		ledger.add("agent_logs", "agent logs", agentLogBytes)
	}

	// --- Skill import stores (skill-imports/; BGC-D4) ---
	var skillImportBytes int64
	var skillImportCount int
	if dir := opts.SkillImportsDir(); dir != "" {
		p.line("")
		p.line(fmt.Sprintf("[bold]Skill import stores[/bold]  [dim](lossless objects.git compaction; orphan partitions > %dd)[/dim]",
			int(SkillImportOrphanGrace.Hours()/24)))
		sessionNames, sessionsKnown := SessionStagingNames(opts.AgentsDir(), paths.HostServicesBase(paths.IsMacOS))
		skillLiveKnown := (macosUser || live.Known) && sessionsKnown
		known := TrackedContainerNames(opts.ContainerDir())
		for name := range live.Names {
			known[name] = struct{}{}
		}
		for name := range sessionNames {
			known[name] = struct{}{}
		}
		res := PruneSkillImports(dir, known, skillLiveKnown, opts.ContainerDir(), opts.Now(), apply, nil)
		if res.Declined != "" {
			p.line(fmt.Sprintf("  [yellow]declined: %s[/yellow]", res.Declined))
			decline()
		}
		switch {
		case len(res.Removed) == 0 && res.Compacted == 0:
			if res.Declined == "" {
				p.line("  [dim]none[/dim]")
			}
		default:
			if n := res.RemovedCount(); n > 0 {
				p.line(fmt.Sprintf("  %s: %s across %s partition(s)", verb(apply, "would remove", "removed"), FmtBytes(res.Bytes), fmtComma(n)))
			}
			for _, e := range res.Removed {
				if e.Err != nil {
					p.line(fmt.Sprintf("  [yellow]could not remove %s: %v[/yellow]", e.Name, e.Err))
					decline()
					continue
				}
				p.line(fmt.Sprintf("    • %s (%s; %s)", e.Name, FmtBytes(e.Bytes), e.Why))
			}
			if res.Compacted > 0 {
				p.line(fmt.Sprintf("  compacted %s objects.git store(s)", fmtComma(res.Compacted)))
			}
		}
		skillImportBytes, skillImportCount = res.Bytes, res.RemovedCount()
		ledger.add("skill_imports", "skill import stores", skillImportBytes)
	}

	// --- Pasted image store retention (docs/reference/image-paste.md#the-paste-store) ---
	var pasteBytes int64
	var pasteFiles int
	for _, ws := range workspaces {
		b, f, err := clipimage.SweepApply(ws, opts.Now(), apply)
		if err == nil {
			pasteBytes += b
			pasteFiles += f
		}
	}
	if pasteFiles > 0 {
		p.line("")
		p.line(fmt.Sprintf("[bold]Pasted image store[/bold]  (.yolo/paste; age > 7d or > %d files)", clipimage.MaxFiles))
		p.line(fmt.Sprintf("  %s: %s across %s file(s)", verb(apply, "would remove", "removed"), FmtBytes(pasteBytes), fmtComma(pasteFiles)))
		ledger.add("pasted_images", "pasted images", pasteBytes)
	}

	// --- Bounded, rooting-aware nix store GC (storage §3, opt-in, HOST-ONLY) ---
	// LAST in priority and the ONLY store-touching section. It reclaims HOST
	// /nix/store space via a bounded `nix store gc --max N` — but only after
	// confirming every loaded image closure has a durable §1 GC root, so the GC
	// can never delete a running jail's image (the incident §1 exists to prevent).
	// Refuses in-jail (the host's live jails are unenumerable there) and declines
	// on unknown liveness. Its store-path count is NOT folded into the reclaimed-
	// bytes summary below: those are host-store paths, a different ledger than
	// yolo's own storage, and the summary line is a golden-pinned contract.
	if opts.NixGC {
		p.line("")
		p.line("[bold]Nix store GC (bounded, rooting-aware)[/bold]")
		switch {
		case macosUser:
			p.line(macosUserNotApplicable)
		case opts.InJail():
			p.line("  [dim]skipped — refusing to GC the host store from inside a jail; " +
				"the host's live jails are unenumerable here, so image rooting can't be confirmed[/dim]")
		case !live.Known:
			p.line(fmt.Sprintf("  [dim]skipped — could not enumerate running jails (%s); declining to GC the store[/dim]", rt))
		default:
			// ONE rooting confirmation, and it is small on purpose (OQ-LS4).
			//
			// Since the GC-root reaper holds the root of every running image by
			// liveness, a running jail whose root EXISTS is pinned by
			// construction, and the sentinel-based check that used to sit here —
			// refusing the GC for any of the last ten loads without a root — was
			// protecting closures no container runs, which is a cache the age
			// reaper is entitled to give up. What liveness cannot give is refused
			// here: a running image yolo cannot map to a root at all, and one
			// whose root does not exist (UnrootedRunningImages).
			runningRefs, refsKnown := RunningImageRefs(rt, opts.Exec)
			if !refsKnown {
				p.line(fmt.Sprintf("  [dim]skipped — could not list running container images (%s); "+
					"declining to GC the store[/dim]", rt))
				break
			}
			unrooted := UnrootedRunningImages(opts.BuildDir(), runningRefs)
			if len(unrooted) > 0 {
				p.line(fmt.Sprintf("  [yellow]skipped — %s running image(s) lack a durable GC root yolo can confirm "+
					"(storage §1); a store GC could delete a running jail's image[/yellow]", fmtComma(len(unrooted))))
				for _, sp := range unrooted {
					p.line("    • " + sp)
				}
				// THE REMEDY IS A FRESH LAUNCH, NOT AN ATTACH: `yolo` in a workspace
				// whose jail is up attaches and loads no image. A fresh host launch
				// registers build/roots/<sha16> for the image it runs, and for a
				// stock image records the store path the ref maps through.
				p.line("  [dim]to fix: stop each listed jail and relaunch its workspace on the host — a fresh " +
					"launch registers build/roots/<sha16> for the image it runs, a stock image included " +
					"(attaching to a running jail loads nothing); stop any listed container yolo did not " +
					"start for the duration of the GC. Then re-run.[/dim]")
			} else {
				maxBytes := opts.NixGCMaxBytes
				if maxBytes <= 0 {
					maxBytes = nixGCDefaultMaxBytes
				}
				outcome := opts.NixStoreGC(maxBytes, apply)
				switch {
				case !outcome.Ran:
					p.line("  [dim]skipped — `nix store gc` did not run (nix absent or the daemon unreachable)[/dim]")
				case apply:
					line := fmt.Sprintf("  freed %s store path(s)", fmtComma(outcome.Paths))
					if outcome.HaveBytes {
						line += " (" + FmtBytes(outcome.Bytes) + ")"
					}
					p.line(line + fmt.Sprintf("  [dim](bounded at %s; host /nix/store, not counted in the reclaim total)[/dim]", FmtBytes(maxBytes)))
				default:
					p.line(fmt.Sprintf("  would delete up to %s store path(s)  [dim](every loaded image is rooted; "+
						"--apply bounds the reclaim at %s)[/dim]", fmtComma(outcome.Paths), FmtBytes(maxBytes)))
				}
			}
		}
	}

	// --- Shared data artifacts (pin-aware 50 GiB LRU, OQ-SDA1) ---
	var sharedArtifactsBytes int64
	var sharedArtifactsCount int
	if !opts.NoSharedArtifacts {
		rep, err := opts.pruneSharedArtifacts(apply)
		if err != nil {
			p.line("")
			p.line("[bold]Shared data artifacts[/bold]  [dim](state dir: " + paths.SharedArtifactsLeaf + "/, pin-aware 50 GiB LRU)[/dim]")
			p.line(fmt.Sprintf("  [yellow]declined — %v[/yellow]", err))
			decline()
		} else if !rep.Absent {
			p.line("")
			p.line("[bold]Shared data artifacts[/bold]  [dim](state dir: " + paths.SharedArtifactsLeaf + "/, pin-aware 50 GiB LRU)[/dim]")
			sharedArtifactsBytes = rep.EvictedBytes
			sharedArtifactsCount = len(rep.EvictedDigests)
			if len(rep.EvictedDigests) == 0 {
				p.line(fmt.Sprintf("  [dim]already within %s ceiling (%s across %d artifact(s), %d pinned by running jails)[/dim]",
					FmtBytes(rep.MaxBytes), FmtBytes(rep.TotalBytesBefore), rep.TotalArtifacts, rep.PinnedArtifacts))
			} else if apply {
				p.line(fmt.Sprintf("  removed %s across %d unpinned artifact(s)  [dim](%s → %s; %d pinned kept)[/dim]",
					FmtBytes(rep.EvictedBytes), len(rep.EvictedDigests), FmtBytes(rep.TotalBytesBefore), FmtBytes(rep.TotalBytesAfter), rep.PinnedSkipped))
			} else {
				p.line(fmt.Sprintf("  would remove %s across %d unpinned artifact(s)  [dim](%s → %s; %d pinned kept)[/dim]",
					FmtBytes(rep.EvictedBytes), len(rep.EvictedDigests), FmtBytes(rep.TotalBytesBefore), FmtBytes(rep.TotalBytesAfter), rep.PinnedSkipped))
			}
			for _, line := range sharedArtifactTierLines(rep.Tiers) {
				p.line(line)
			}
			ledger.add("shared_artifacts", "shared data artifacts", sharedArtifactsBytes)
		}
	}

	// --- Opt-in Go build-cache LRU trim (OQ-BF11: unowned host cache, never runs by default) ---
	// Like --nix-gc, GOCACHE is a host tool cache rather than yolo's own storage, so its
	// trimmed bytes are reported in their own section and not folded into the yolo-storage
	// reclaim total below.
	if opts.GoCache {
		p.line("")
		p.line("[bold]Go build cache (LRU trim)[/bold]")
		dir, ok := opts.GoCacheDir()
		if !ok || dir == "" {
			p.line("  [dim]skipped — GOCACHE is disabled or unset[/dim]")
		} else if _, statErr := os.Stat(dir); os.IsNotExist(statErr) {
			p.line(fmt.Sprintf("  [dim]none — %s does not exist[/dim]", dir))
		} else {
			maxBytes := opts.GoCacheMaxBytes
			if maxBytes <= 0 {
				maxBytes = GoCacheDefaultMaxBytes
			}
			rep, err := TrimGoCache(dir, maxBytes, !apply)
			switch {
			case err != nil:
				p.line(fmt.Sprintf("  [yellow]skipped — %v[/yellow]", err))
			case rep.FilesRemoved == 0:
				p.line(fmt.Sprintf("  [dim]already within %s ceiling (%s across %s file(s) in %s)[/dim]",
					FmtBytes(maxBytes), FmtBytes(rep.TotalBefore), fmtComma(rep.FilesKept), dir))
			case apply:
				p.line(fmt.Sprintf("  trimmed %s across %s file(s) in %s  [dim](%s → %s; ceiling %s; host GOCACHE, not counted in the reclaim total)[/dim]",
					FmtBytes(rep.Reclaimed), fmtComma(rep.FilesRemoved), dir,
					FmtBytes(rep.TotalBefore), FmtBytes(rep.TotalAfter), FmtBytes(maxBytes)))
			default:
				p.line(fmt.Sprintf("  would trim %s across %s file(s) in %s  [dim](%s → %s; ceiling %s; re-run with --apply to trim)[/dim]",
					FmtBytes(rep.Reclaimed), fmtComma(rep.FilesRemoved), dir,
					FmtBytes(rep.TotalBefore), FmtBytes(rep.TotalAfter), FmtBytes(maxBytes)))
			}
		}
	}

	// --- Opt-in per-workspace .yolo/{durable,setups,unified-home} retention (NEVER runs by default) ---
	if opts.WorkspaceDurableAge > 0 || opts.WorkspaceSetupsAge > 0 || opts.WorkspaceUnifiedHomeAge > 0 {
		wsList := append([]string(nil), workspaces...)
		if opts.Workspace != "" && !slices.Contains(wsList, opts.Workspace) {
			wsList = append(wsList, opts.Workspace)
		}
		renderOptInWorkspace := func(heading, ledgerKey, ledgerLabel, note string, ageDays int, fn func([]string, int, bool, time.Time) WorkspaceStateReapResult) {
			if ageDays <= 0 {
				return
			}
			p.line("")
			p.line(fmt.Sprintf("[bold]%s (>%dd, opt-in)[/bold]", heading, ageDays))
			res := fn(wsList, ageDays, apply, opts.Now())
			if res.Bytes > 0 {
				ledger.add(ledgerKey, ledgerLabel, res.Bytes)
			}
			if res.Files == 0 && len(res.Errors) == 0 {
				p.line(fmt.Sprintf("  [dim]none older than %d day(s)[/dim]", ageDays))
			} else if res.Files > 0 {
				p.line(fmt.Sprintf("  %s %s across %s file(s)%s",
					verb(apply, "would remove", "removed"), FmtBytes(res.Bytes), fmtComma(res.Files), note))
			}
			for _, e := range res.Errors {
				declinedSweep = true
				declinedSteps = append(declinedSteps, heading+": "+e)
				p.line(fmt.Sprintf("  [yellow]skipped — %s[/yellow]", e))
			}
		}
		renderOptInWorkspace("Workspace durable dirs (.yolo/durable)", "workspace_durable", "workspace durable files",
			"", opts.WorkspaceDurableAge, PruneWorkspaceDurable)
		renderOptInWorkspace("Workspace setup dirs (.yolo/setups)", "workspace_setups", "workspace setup files",
			" (home.fresh-* and prism preserved)", opts.WorkspaceSetupsAge, PruneWorkspaceSetups)
		renderOptInWorkspace("Workspace unified-home dirs (.yolo/unified-home)", "workspace_unified_home", "workspace unified-home files",
			" (Claude transcripts preserved)", opts.WorkspaceUnifiedHomeAge, PruneWorkspaceUnifiedHome)
	}

	// --- Opt-in stale .yolo-sessions/* cleanup ---
	if opts.SessionStrays {
		p.line("")
		p.line("[bold]Session home strays (.yolo-sessions)[/bold]")
		wsList := append([]string(nil), workspaces...)
		if opts.Workspace != "" {
			resolvedWS := resolvePath(opts.Workspace)
			if !slices.Contains(wsList, resolvedWS) {
				wsList = append(wsList, resolvedWS)
			}
		}
		runningWS, runningKnown := runningWorkspaceMap(rt, opts.Exec, macosUser)
		totalFound := 0
		var totalBytes int64
		totalRemoved := 0
		anySkippedRunning := false
		for _, ws := range wsList {
			isRunning := !runningKnown || runningWS[resolvePath(ws)]
			res := ReapWorkspaceSessionStrays(ws, isRunning, apply)
			totalFound += len(res.Found)
			totalBytes += res.Bytes
			totalRemoved += len(res.Removed)
			if res.SkippedRunning {
				anySkippedRunning = true
				p.line(fmt.Sprintf("  [yellow]skipped %s (%d stale session home(s), %s) — jail is running or state unknown; run 'yolo stop' first[/yellow]",
					ws, len(res.Found), FmtBytes(res.Bytes)))
			}
			for _, e := range res.Errors {
				declinedSweep = true
				declinedSteps = append(declinedSteps, "session-strays: "+e)
				p.line(fmt.Sprintf("  [yellow]skipped — %s[/yellow]", e))
			}
		}
		if totalFound == 0 {
			p.line("  [dim]none found[/dim]")
		} else if apply {
			if totalRemoved > 0 {
				ledger.add("session_strays", "stale session homes", totalBytes)
				p.line(fmt.Sprintf("  removed %d stale session home(s) (%s)", totalRemoved, FmtBytes(totalBytes)))
			}
		} else if !anySkippedRunning {
			p.line(fmt.Sprintf("  would remove %d stale session home(s) (%s)  [dim](re-run with --apply --session-strays to remove)[/dim]",
				totalFound, FmtBytes(totalBytes)))
		}
	}

	// --- Summary ---
	totalSaved := ledger.total()
	ledger.render(p)
	p.line("")
	if apply {
		p.line(fmt.Sprintf("[bold green]Reclaimed %s[/bold green] via %s hardlinks, %d container(s), "+
			"%d image(s), %s image tar(s), %s legacy build-root dir(s), %s agent staging dir(s), %s shadowed seed path(s), %s cache file(s), %s agent log file(s).",
			FmtBytes(totalSaved), fmtComma(totalLinks), len(removedContainers), len(removedImages),
			fmtComma(imageCacheFiles), fmtComma(buildRootDirs), fmtComma(agentStagingDirs), fmtComma(shadowedItems), fmtComma(cacheFiles), fmtComma(agentLogFiles)))
	} else {
		p.line(fmt.Sprintf("[bold yellow]DRY-RUN:[/bold yellow] would reclaim %s via %s hardlinks, remove "+
			"%d container(s), %d image(s), %s image tar(s), %s legacy build-root dir(s), %s agent staging dir(s), %s shadowed seed path(s), %s cache file(s), %s agent log file(s).  "+
			"Re-run with [cyan]--apply[/cyan] to execute.",
			FmtBytes(totalSaved), fmtComma(totalLinks), len(removedContainers), len(removedImages),
			fmtComma(imageCacheFiles), fmtComma(buildRootDirs), fmtComma(agentStagingDirs), fmtComma(shadowedItems), fmtComma(cacheFiles), fmtComma(agentLogFiles)))
	}
	// The JSON document, when one was asked for. It is emitted HERE — after every
	// sweep, before the exit code — for the same reason the summary line is: it
	// reports what the run did, so there is exactly one place in this function
	// that can produce it and no early exit to leave it unwritten (Run has none).
	//
	// The exit code below is unchanged and still authoritative. A consumer that
	// only reads the document gets `declined` for the same fact.
	if outfmt.IsJSON(opts.Format) {
		emitJSONReport(opts, Report{
			Mode:       mode,
			Runtime:    rt,
			Workspaces: workspaces,
			Usage:      usageOf(before),
			TotalBytes: totalSaved,
			Hardlinks:  totalLinks,
			// In the order the human summary names them, so the two forms can be
			// read side by side.
			Categories: ledger.completeCategories([]ReportCategory{
				{Name: "image_cache", Bytes: imageCacheBytes, Count: imageCacheFiles, Unit: "tarballs"},
				{Name: "legacy_build_roots", Bytes: buildRootBytes, Count: buildRootDirs, Unit: "dirs"},
				{Name: "host_render_archive", Bytes: hostArchiveBytes, Count: hostArchiveGens, Unit: "generations"},
				{Name: "host_floor_interrupted", Bytes: hostFloorBytes, Count: hostFloorItems, Unit: "installs"},
				{Name: "host_floor_retained", Bytes: hostFloorRetainedBytes, Count: hostFloorRetainedItems, Unit: "versions"},
				{Name: "host_trees_retained", Bytes: hostTreesBytes, Count: hostTreesItems, Unit: "builds"},
				{Name: "retired_loophole_state", Bytes: loopholeStateBytes, Count: loopholeStateGens, Unit: "generations"},
				{Name: "superseded_captures", Bytes: captureBytes, Count: captureEntries, Unit: "entries"},
				{Name: "embedded_pack_trees", Bytes: embeddedTreeBytes, Count: embeddedTreeCount, Unit: "trees"},
				{Name: "staged_pack_trees", Bytes: stagedTreeBytes, Count: stagedTreeCount, Unit: "trees"},
				{Name: "leaked_embedded_temp", Bytes: legacyTempBytes, Count: legacyTempCount, Unit: "dirs"},
				{Name: "macos_guest_pack_trees", Bytes: guestTreeBytes, Count: guestTreeCount, Unit: "trees"},
				{Name: "macos_guest_home_overlays", Bytes: guestHomeOverlayBytes, Count: guestHomeOverlayCount, Unit: "overlays"},
				{Name: "macos_guest_ctx_dirs", Bytes: guestCtxBytes, Count: guestCtxCount, Unit: "trees"},
				{Name: "dev_bundles", Bytes: devBundleBytes, Count: devBundleCount, Unit: "bundles"},
				{Name: "flake_bundles", Bytes: flakeBundleBytes, Count: flakeBundleCount, Unit: "generations"},
				{Name: "pack_trees", Bytes: packTreeBytes, Count: packTreeCount, Unit: "trees"},
				{Name: "agent_staging", Bytes: agentStagingBytes, Count: agentStagingDirs, Unit: "dirs"},
				{Name: "shared_tree_copies", Bytes: sharedCopyBytes, Count: sharedCopyCount, Unit: "copies"},
				{Name: "shadowed_home", Bytes: shadowedBytes, Count: shadowedItems, Unit: "paths"},
				{Name: "caches", Bytes: cacheBytes, Count: cacheFiles, Unit: "files"},
				{Name: "sealed_build_cache", Bytes: buildCacheBytes, Count: buildCacheFiles, Unit: "files"},
				{Name: "sealed_keyed_cache", Bytes: keyedCacheBytes, Count: keyedCacheFiles, Unit: "files"},
				miseVersionsCategory(miseSweep, apply),
				{Name: "agent_logs", Bytes: agentLogBytes, Count: agentLogFiles, Unit: "files"},
				{Name: "skill_imports", Bytes: skillImportBytes, Count: skillImportCount, Unit: "partitions"},
				{Name: "shared_artifacts", Bytes: sharedArtifactsBytes, Count: sharedArtifactsCount, Unit: "artifacts"},
			}),
			RemovedContainers:     nonNil(removedContainers),
			RemovedImages:         nonNil(removedImages),
			RemovedScratchVolumes: nonNil(removedScratch),
			RemovedToolDisks:      nonNil(removedToolDisks),
			Declined:              declinedSweep,
		})
	}
	// The summary above still prints, because what DID get reclaimed is real and
	// the reader needs it. The exit code is what carries "and one pass could not
	// run" to anything that is not a human reading a scrollback.
	if declinedSweep {
		p.line("[bold red]yolo prune exited 1: these steps failed or declined to sweep:[/bold red]")
		for _, step := range declinedSteps {
			p.line("  • " + step)
		}
		p.line("  See the lines under each heading above for the cause and next step.")
		return 1
	}
	return 0
}

// renderHostSessionHomeReap adds the command-level failure disposition for a refused capture.
// The generic embedded reaper still reports the retained entry; the command must also exit
// unsuccessfully so the caller knows the source needs a retry.
func renderHostSessionHomeReap(p *printer, apply bool, r EmbeddedReap) bool {
	failed := renderEmbeddedReap(p, apply, r, "dir(s)")
	for _, e := range r.Removed {
		if e.Err == nil {
			continue
		}
		failed = true
		p.line(fmt.Sprintf("  [bold red]FAILED — capture failed for %s; source retained for retry; rerun `yolo prune --apply`: %v[/bold red]",
			e.Name, e.Err))
	}
	// A home the sweep cannot account for is not deleted: it is kept whole, out of the sweep, and
	// the line names where it went and what the user can do with it (design §5, SHR-D8/D9).
	for _, e := range r.Aside {
		p.line(fmt.Sprintf("  [yellow]kept whole, not deleted:[/yellow] %s → %s  [dim](%s; inspect it, then delete it when you no longer need it)[/dim]",
			e.Name, e.Aside, e.Why))
	}
	return failed
}

// renderEmbeddedReap prints one embedded-tree sweep and reports whether it DECLINED.
// Removed entries are named one per line (NO SILENT CAPS); kept ones are counted by
// reason, since each is still on disk and the set can be hundreds of legacy dirs.
func renderEmbeddedReap(p *printer, apply bool, r EmbeddedReap, unit string) bool {
	if r.Declined != "" {
		p.line(fmt.Sprintf("  [bold red]FAILED — %s, so nothing there was swept.[/bold red]", r.Declined))
	}
	if len(r.Removed) > 0 {
		p.line(fmt.Sprintf("  %s: %s across %s %s", verb(apply, "would remove", "removed"),
			FmtBytes(r.Bytes), fmtComma(r.RemovedCount()), unit))
		for _, e := range r.Removed {
			line := fmt.Sprintf("    • %s  %s  [dim]%s[/dim]", e.Name, FmtBytes(e.Bytes), e.Why)
			if e.Err != nil {
				line += fmt.Sprintf("  [yellow](NOT removed: %v)[/yellow]", e.Err)
			}
			p.line(line)
		}
	} else if r.Declined == "" {
		p.line("  [dim]none[/dim]")
	}
	if len(r.Kept) > 0 || len(r.Skipped) > 0 {
		p.line("  [dim]kept: " + keptSummary(r.Kept, r.Skipped) + "[/dim]")
	}
	return r.Declined != ""
}

// macosUserRuntime is the native macOS backend's runtime name. It names no binary: the backend
// runs one sandbox per invocation and no container, so no prune probe can be addressed to it.
const macosUserRuntime = "macos-user"

// macosUserNotApplicable is the one line each container-only section prints on macos-user. It is
// not a decline (declinedSweep is never set for it, so the command exits 0), and not a "none":
// the section has nothing to ask on this runtime, and a container runtime on the same Mac is
// pruned by naming it.
const macosUserNotApplicable = "  [dim]not applicable — macos-user runs no containers or images; " +
	"a container runtime's are pruned by `YOLO_SETUP=apple-container-self yolo prune` (or YOLO_SETUP=podman-self)[/dim]"

// MacosUserWorkspaces is FindYoloWorkspaces for macos-user: the resolved, deduplicated
// workspaces of the macos-user sessions under sessionsBase that are live or starting, read from
// their records (runtime.MacosUserSessions). A session with no record names no workspace and
// adds none.
func MacosUserWorkspaces(sessionsBase string) []string {
	sessions, _ := runtime.MacosUserSessions(sessionsBase)
	found := []string{}
	seen := map[string]struct{}{}
	for _, s := range sessions {
		if s.Liveness == runtime.SessionGone || s.Workspace == "" {
			continue
		}
		resolved := resolvePath(s.Workspace)
		if _, dup := seen[resolved]; dup {
			continue
		}
		seen[resolved] = struct{}{}
		found = append(found, resolved)
	}
	return found
}

// --- small helpers ---
// verb picks the dry-run vs apply verb (the "would remove"/"removed" pattern
// used throughout the report).
func verb(apply bool, dry, applied string) string {
	if apply {
		return applied
	}
	return dry
}

// nameSize pairs a breakdown key with its byte total for sorting.
type nameSize struct {
	name string
	size int64
}

// sortByValueDesc sorts a {name: bytes} breakdown largest-first. Go map
// iteration is randomized, so ties would render nondeterministically; we break
// ties by name to keep the display deterministic (the byte totals and set of
// names are unaffected — tied entries carry equal bytes).
func sortByValueDesc(m map[string]int64) []nameSize {
	out := make([]nameSize, 0, len(m))
	for k, v := range m {
		out = append(out, nameSize{k, v})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].size != out[j].size {
			return out[i].size > out[j].size
		}
		return out[i].name < out[j].name
	})
	return out
}

// fmtComma renders an int with thousands separators (e.g. 1234567 → "1,234,567").
func fmtComma(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func baseName(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

func joinPath(a, b string) string {
	if strings.HasSuffix(a, "/") {
		return a + b
	}
	return a + "/" + b
}

// --- color-aware printer (delegates to the shared internal/richtext renderer) ---
// printer wraps richtext.Printer so prune's report lines route through the one
// shared renderer instead of a local strip-always regex. Construct with Color
// already resolved to (requested && on a TTY) — see Run: color renders ANSI on a
// terminal, and stays plain stripped text when piped (the output contract).
type printer struct {
	richtext.Printer
	step string
}

// currentStep is the heading of the section most recently printed: the step a decline names.
func (p *printer) currentStep() string {
	if p.step == "" {
		return "(unnamed step)"
	}
	return p.step
}

// line writes one console.print line, rendering known style tags to ANSI when
// color is on and stripping them otherwise (literals like [y/N] survive both).
func (p *printer) line(s string) {
	if strings.HasPrefix(s, "[bold]") {
		if end := strings.Index(s, "[/bold]"); end > 0 {
			p.step = s[len("[bold]"):end]
		}
	}
	p.Print(s)
}

// --- real seams ---
// ProbeExec is realProbeExec for a caller outside this package that asks the runtime the same
// questions a prune does (`yolo internal dev-bundle-reap`).
func ProbeExec(argv []string, timeout time.Duration) ProbeResult { return realProbeExec(argv, timeout) }

// realProbeExec runs a container-runtime probe with the given timeout, returning
// captured stdout. A missing binary / start failure / timeout yields Ran=false;
// a completed run yields Ran=true with the exit status in RC (the engine treats
// a non-zero RC as an empty degrade).
//
// A nix it runs — the store GC, a store delete — starts through the tracked set
// (internal/nixchildren), so a signal sent to prune alone stops it (Run's arm)
// rather than leaving it running with no parent; a stop refuses one not yet
// started, which reads as Ran=false.
func realProbeExec(argv []string, timeout time.Duration) ProbeResult {
	if len(argv) == 0 {
		return ProbeResult{}
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	var stdout strings.Builder
	cmd.Stdout = &stdout
	release, err := nixchildren.StartIfNix(cmd)
	if err != nil {
		return ProbeResult{Ran: false}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	select {
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		<-done
		release()
		return ProbeResult{Ran: false} // timeout => degrade
	case <-done:
		release()
		rc := 0
		if cmd.ProcessState != nil {
			rc = cmd.ProcessState.ExitCode()
		}
		return ProbeResult{Stdout: stdout.String(), RC: rc, Ran: true}
	}
}

// realRelayKill reaps one orphaned broker relay: read its PID, SIGTERM it,
// briefly poll, SIGKILL a straggler, then remove the PID file. Best-effort —
// every step tolerates a missing/dead target. The recycled-PID identity guard
// and pgrep fallback are omitted here (the same simplification
// internal/cli/run.relayKill documents): the mtime grace floor + no-live-hash
// filter in ReapRelayOrphans make a genuine orphan the overwhelming case, and
// the tri-state liveness probe bounds a misfire. This path is only reached under
// --apply for a relay whose hash matches no live jail.
func realRelayKill(pidFile string) {
	raw, err := os.ReadFile(pidFile)
	if err == nil {
		if pid, perr := strconv.Atoi(strings.TrimSpace(string(raw))); perr == nil && pid > 0 {
			if execx.IsAlive(pid) {
				_ = killPID(pid, false) // SIGTERM
				deadline := time.Now().Add(3 * time.Second)
				for time.Now().Before(deadline) {
					if !execx.IsAlive(pid) {
						break
					}
					time.Sleep(100 * time.Millisecond)
				}
				if execx.IsAlive(pid) {
					_ = killPID(pid, true) // SIGKILL
				}
			}
		}
	}
	_ = os.Remove(pidFile)
}

// runtimeDeclineNextStep is the next step a sweep that declined because the container runtime
// could not be asked names: the command that diagnoses the runtime, then this one again.
func runtimeDeclineNextStep(rt string) string {
	if rt == "" {
		return "  [dim]No container runtime was found; `yolo check` says which one yolo looks for. Re-run `yolo prune` once it is installed.[/dim]"
	}
	probe := rt + " ps -a"
	if rt == "container" {
		probe = "container ls --all"
	}
	return fmt.Sprintf("  [dim]`%s` must answer for this sweep to run; `yolo check` diagnoses the runtime. Re-run `yolo prune` once it does.[/dim]", probe)
}

// sessionsDeclineNextStep is the next step a sweep that declined because the host-services
// sessions could not be listed names.
func sessionsDeclineNextStep() string {
	return fmt.Sprintf("  [dim]The session directories under %s could not be listed; check that it is readable (`ls -ld %s`), then re-run `yolo prune`.[/dim]",
		paths.HostServicesBase(paths.IsMacOS), paths.HostServicesBase(paths.IsMacOS))
}

// reclaimLedger is the one place a reclaimable byte count joins the summary
// total. Every addition carries the source it came from, so the total can never
// include bytes no output names (the summary once showed 6.3 MiB while every
// listed count was 0).
type reclaimLedger struct {
	items []reclaimItem
}

type reclaimItem struct {
	key   string // the --format json category name
	label string // the human "Total by source" label
	bytes int64
}

// add records one source's bytes; a source with nothing to reclaim is not kept.
func (l *reclaimLedger) add(key, label string, bytes int64) {
	if bytes == 0 {
		return
	}
	l.items = append(l.items, reclaimItem{key: key, label: label, bytes: bytes})
}

// total is the sum of every named source, and the only way the summary total is formed.
func (l *reclaimLedger) total() int64 {
	var t int64
	for _, it := range l.items {
		t += it.bytes
	}
	return t
}

// lines names each source behind the total, one per line, merging repeats.
func (l *reclaimLedger) lines() []string {
	var order []string
	sums := map[string]int64{}
	for _, it := range l.items {
		if _, ok := sums[it.label]; !ok {
			order = append(order, it.label)
		}
		sums[it.label] += it.bytes
	}
	out := make([]string, 0, len(order))
	for _, n := range order {
		out = append(out, fmt.Sprintf("  %s: %s", n, FmtBytes(sums[n])))
	}
	return out
}

// render prints the breakdown that accounts for the summary total.
func (l *reclaimLedger) render(p *printer) {
	ls := l.lines()
	if len(ls) == 0 {
		return
	}
	p.line("")
	p.line("[bold]Total by source[/bold]")
	for _, line := range ls {
		p.line(line)
	}
}

// completeCategories returns cats plus one category for every ledger source cats
// does not name, so the JSON TotalBytes is always the sum of its categories.
func (l *reclaimLedger) completeCategories(cats []ReportCategory) []ReportCategory {
	named := map[string]bool{}
	for _, c := range cats {
		named[c.Name] = true
	}
	extra := map[string]int64{}
	var order []string
	for _, it := range l.items {
		if named[it.key] {
			continue
		}
		if _, ok := extra[it.key]; !ok {
			order = append(order, it.key)
		}
		extra[it.key] += it.bytes
	}
	for _, k := range order {
		cats = append(cats, ReportCategory{Name: k, Bytes: extra[k], Unit: "bytes"})
	}
	return cats
}

// sharedArtifactTierLines renders each configured tier's capability and its per-consumer full-copy
// attribution (OQ-SDA3), so a reclaim report names which consumer holds the copied bytes.
func sharedArtifactTierLines(tiers []sharedartifacts.TierReport) []string {
	var out []string
	for _, t := range tiers {
		c := t.Capability
		if !t.Exists {
			out = append(out, fmt.Sprintf("  [dim]tier %s: %s (not created yet)[/dim]", t.Name, t.Root))
			continue
		}
		cow := "no block cloning (cow exposure refused unless full copy is opted in)"
		if c.CopyOnWrite {
			cow = "cow via " + c.CloneMechanism
		}
		out = append(out, fmt.Sprintf("  [dim]tier %s: %s on %s, ro, %s[/dim]", t.Name, t.Root, c.Filesystem, cow))
		if t.ConsumersErr != "" {
			out = append(out, fmt.Sprintf("  [yellow]full-copy attribution unreadable: %s[/yellow]", t.ConsumersErr))
		}
		for _, u := range t.Consumers {
			out = append(out, fmt.Sprintf("  [dim]full-copy consumer %s: %s in %d copy(ies)[/dim]", u.ConsumerID, FmtBytes(u.BytesCopied), u.Copies))
		}
	}
	return out
}

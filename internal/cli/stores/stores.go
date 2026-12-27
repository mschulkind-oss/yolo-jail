// Package stores implements `yolo stores` — the READ-ONLY inventory of every
// store yolo can see on this machine, and the bounded sample ledger that makes
// growth measurable at all (docs/reference/disk-footprint.md "`yolo stores`",
// OQ-BF9).
//
// WHY IT IS NOT `prune --dry-run`. `yolo prune` prices what it WOULD delete;
// this prices what EXISTS. Every store with no reclaimer and no trigger — the
// unrooted /nix/store outputs, an uncovered cache subdir, the untagged podman
// rows disk-footprint.md OQ-DF3 REACH ruled permanently off-limits — is
// invisible to prune BY CONSTRUCTION, and those are exactly the rows this
// command exists to surface. A listing that could only show reclaimable stores
// would reproduce the blind spot it exists to close.
//
// FORBIDDEN, and these are the command's whole safety story: it never deletes,
// moves or mutates a store; never takes the nix GC lock (which would stall every
// concurrent host build); never launches a container to measure one; and never
// runs on the launch path. On demand only. The housekeeping slot does NOT run this
// command, but it shares this package's pure planner and bounded walk (SB-D5, built
// by sb4), so the slot's answers and this command's answers come from one place.
//
// THE ONE EXCEPTION TO "never mutates" IS THE LEDGER (OQ-BF9, ruled 2026-09-08):
// one dated line per store per run under the state dir, default on, --no-record
// to opt out, this command the SINGLE WRITER, bounded to the last 30 samples per
// store. It is bounded three ways — one writer, one line per store per run,
// thirty samples — so the handle on growth cannot itself become a store that
// grows. The same run also rewrites one companion file, stores/latest.json, the
// latest inventory snapshot (SB-D4), under the same gate and the same single writer. A pure-read command that can never report a rate fails the stated
// purpose; a pure-read command that records SILENTLY would be a defect, which is
// why ledger.go's writer is reached from exactly one place (Run, gated on
// !NoRecord) and pinned by TestRunRecordsOnlyWhenRecordingIsOn.
//
// Output discipline, inherited from the design this implements: NO FIGURE IS
// EVER PRINTED WITHOUT SAYING HOW IT WAS OBTAINED. Every size carries its
// Sizing (measured / partial / cached / absent / unknown), a partial figure is
// rendered as a lower bound, and the header states WHICH MACHINE'S VIEW was
// walked — paths.GlobalCache() resolves to the host's tree for a host yolo and
// to a jail's own for an in-jail one, and reading that expression in the wrong
// frame has already produced one wrong retraction in the design corpus.
package stores

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/buildledger"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/hostcas"
	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/outfmt"
	"github.com/mschulkind-oss/yolo-jail/internal/packworktree"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// Usage is what `yolo stores --help` prints. Registered in internal/cli's
// subcommandUsage, which is what makes it reachable.
//
// NO BACKTICKS: this is a raw string literal, and a backtick inside one ends it
// (the bug commit 2c4a10b3 fixed in prune's help two commits before this one).
const Usage = `Usage: yolo stores [--format json] [--age] [--no-record]

Inventory every store yolo can see on this machine: where it is, how big it is
and HOW that size was obtained, how fast it is growing, what reclaims it (or
"none"), what triggers that reclaimer (or "none"), and whether yolo may reclaim
it at all.

This is not "yolo prune --dry-run". Prune prices what it WOULD delete; this
prices what EXISTS — including the stores nothing reclaims, which are precisely
the ones prune cannot show you.

It also reports capture-store maintenance: candidate, protected (with durable pins),
unknown and deferred logical bytes, backlog age, scheduler health (active, opted-out,
or degraded to event/launch-only), last and next attempt, image-root releases, and
observed free-space changes. That section only reads.

READ-ONLY. It never deletes, moves or mutates a store, never takes the nix GC
lock, and never launches a container. The things it writes are its own sample
ledger and its latest inventory snapshot (see below), which no store reader
depends on.

BUDGETS AND HEADROOM. A user-scope [stores] table in ~/.config/yolo-jail/config.toml
sets advisory per-store budgets and an optional headroom_floor:

  [stores]
  headroom_floor = "10 GiB"

  [stores.budgets]
  "alias.pants-lmdb-store" = "10 GiB"

A budget key is a store's key, or its name as a fallback. Each budgeted store
shows its budget and whether it is over, under or unknown; a partial walk never
reads as under. The command also reports the free space of the filesystems holding the
state dir, the shared cache, the mise store, and each host cache it aliases
with a resolved path. It does not probe workspace durable directories,
/nix/store, or cache_relocations targets. It warns when a probed filesystem is
below its floor (the capture store's own pressure threshold unless
headroom_floor sets one). A budget never deletes
anything, and the exit code stays 0 whatever it finds. Workspace and pack configs
cannot set any of this.

One section is not yours: a content-addressed host cache yolo recognises (pants'
lmdb_store today) is bind-mounted into a jail from the HOST user's own cache,
writable, rather than pooled a second time -- so the jail's private copy is
stranded and the host's bytes are what the tool reads. Those rows get their own
section, are marked "not yolo's", and are never summed into yolo's own footprint
or offered for reclaim. The section also explains every store yolo did NOT alias
and why.

On a Mac, a macos-user section lists that backend's own storage: the copies
each launch stages under /Users/Shared/yolo-staged, which are yours, and the
sandbox account's mise store and cache. When an older yolo left the root-owned
/var/yolo-jail behind, a second section lists it with the sudo commands that
remove it by hand; a launch no longer writes there, but an older yolo's
still-running sessions may, so end them first. Nothing in yolo reclaims any of
it; each row says whether a safe reclaimer exists and how to inspect or recover
the bytes.

The image store, the scratch volumes and Apple Container's tool disks belong to
one technology: each is listed once per container technology that answered,
headed with its name, and names that technology's own prune. A technology that
did not answer is named under the header with its next step; its sections are
missing, and a judgment about what running jails use declines rather than
guess. The JSON is the yolo.stores/1 document, with the same sources array and
complete flag as yolo ps --format json.

Sizes are apparent sizes (the sum of file sizes), and each store's walk is
bounded to 60s: a store that runs out of budget reports what it had summed so
far as a lower bound, marked "partial". The one exception is an Apple
Container tool disk (each workspace's /mise), whose size is the space its
sparse disk image takes on the Mac's disk, not its 512 GB ceiling.

Flags:
  --format <fmt>  Output format: text (default) or json. JSON is stable,
                  ANSI-free and on stdout -- the form to parse. Also
                  --format=json.
  --json        Shorthand for --format json. This is the spelling stores
                shipped first; both work here and on ps, prune, check,
                loopholes list and broker status.
  --age         Also report how much of each store is older than the cache
                purge's age rule. This is a per-file walk over the whole tree
                and costs minutes on a large cache, so each store prints its own
                elapsed time.
  --no-record   Do not append this run's sizes to the sample ledger. Recording
                is ON by default: a growth rate needs two dated samples, and a
                strictly read-only command can never produce the first one.
  --setup <name>
                Keep the rows of the whole machine and only that setup's
                technology's sections (its image store, scratch volumes, tool
                disks). Every section is otherwise listed once per technology
                that answered, headed with its name.
  --help, -h    Show this help. Answered before any store is walked, so asking
                what this command does costs nothing.

Examples:
  yolo stores                         # what exists, how big, and what reclaims it
  yolo stores --format json           # the same inventory, for a script or an agent
  yolo stores --age --no-record       # add the age columns; leave the ledger alone
  yolo stores --setup podman-self     # only Podman's sections, beside the machine's rows

The ledger: one dated line per store per run, under the state dir at
<state>/stores/<store>.samples, bounded to the last 30 samples per store. Each
run also rewrites <state>/stores/latest.json, the latest inventory snapshot. This
command is the only writer of both. Delete a file there and that store simply
loses its growth column until two more runs have gone by; delete latest.json and
the next run recreates it.`

// storeWalkBudget bounds ONE store's size walk. A store that exceeds it reports
// what it summed as a lower bound rather than a wrong total or an error.
//
// 60s is the design's number (§5.3 "Defaults, with units"), not a re-derivation:
// the walks this command makes are the same walks the housekeeping slot budgets,
// and two different numbers for one measurement would be a second policy.
const storeWalkBudget = 60 * time.Second

// probeTimeout bounds one container-runtime query. Short on purpose: an
// unreachable runtime must report "unknown" quickly, not hang an inventory.
const probeTimeout = 20 * time.Second

// Options configures a Run. Every seam is injectable so the whole command is
// deterministically testable against temp roots — the same discipline
// prune.Options keeps, and for the same reason: nothing here may be exercised
// only against the developer's real disk.
type Options struct {
	// --- flags ---
	JSON     bool // --json
	Age      bool // --age
	NoRecord bool // --no-record

	// --- seams ---
	// Out is where the report goes. nil => os.Stdout.
	Out io.Writer
	// Errs is where a diagnostic goes (never a store figure). nil => os.Stderr.
	Errs io.Writer
	// Color requests ANSI styling, honored only when IsTTYStdout() as well, so
	// piped output stays byte-stable plain text, and only when NO_COLOR is
	// unset or empty (tty.Color, the one gate).
	Color       bool
	IsTTYStdout func() bool
	// Now is the clock seam (sample timestamps, walk deadlines, growth rates).
	Now func() time.Time
	// InJail reports whether this yolo runs inside a jail. It decides the FRAME
	// the header states, which is not cosmetic — see the package doc.
	InJail func() bool
	// IsMacOS reports a Mac host, whose jails keep the mise tool store in a volume inside the
	// container VM (or in the sandbox account, on macos-user) rather than in the state dir.
	// nil => paths.IsMacOS.
	IsMacOS func() bool
	// SelectedRuntime returns the backend of the setup a launch or a bare `yolo prune` from here
	// selects ("podman", "container" or "macos-user"): the machine-wide rows say whether that
	// prune runs their pass, and the host-cache aliases are the ones that launch would make. The
	// CLI front door injects the config-aware resolver; nil => "". It chooses no section: those
	// follow Sources.
	SelectedRuntime func() string
	// MacosUserMode returns the macos-user mode (account vs. self) a launch from here selects,
	// so `hostcas.Plan` knows whether `seatbelt-self` (run-as-you) admits host-cache aliasing.
	// nil => macosuser.ModeAccount.
	MacosUserMode func() macosuser.Mode
	// RunAsYouMiseStore is the user-owned mise tool store of a `seatbelt-self` (run-as-you) launch
	// from here, <GlobalStorage>/macos-user/.yolo/mise, or "" when the selected setup is not
	// run-as-you. nil => "". It gets a row of its own and the unused-versions reclaimer.
	RunAsYouMiseStore func() string
	// SelectedSetup returns the name of the setup a launch from here selects (e.g.
	// "seatbelt-self"), used with Workspace to locate the per-setup home for host-cache alias
	// reporting. nil => "seatbelt-self".
	SelectedSetup func() string
	// hostPlatform overrides hostcas.HostPlatform() in unit tests simulating macOS on Linux.
	hostPlatform string
	// Sources is every technology's answer as `yolo ps` discovered it (named-setups.md §12.5):
	// each technology-bound section is collected once per container source that listed, and the
	// running jails are their union. nil => no source, so no technology-bound section.
	Sources []Source
	// Exec is the container-runtime query seam, typed as prune's so a test fake
	// written for one works for the other. nil => realProbeExec.
	Exec prune.RunFunc
	// GlobalStorage / GlobalCache / SamplesDir / MiseStore resolve the roots. nil =>
	// the real paths.* getters.
	GlobalStorage func() string
	GlobalCache   func() string
	SamplesDir    func() string
	MiseStore     func() string
	// BuildLedger is the duplicate-build telemetry ledger, read-only here. nil =>
	// paths.BuildLedgerFile.
	BuildLedger func() string
	// MiseStoreExternal is true when an explicit user-scope mise_store is active
	// (or broken, so GlobalMise() must not be treated as the active store).
	MiseStoreExternal bool
	// NixStore is the store directory yolo's own outputs live in. "" =>
	// "/nix/store". Set to a temp dir in tests.
	NixStore string
	// Budget bounds ONE store's walk. 0 => storeWalkBudget.
	Budget time.Duration
	// AgeDays is --age's cutoff in days. 0 => the cache purge's own rule, read
	// live off prune.NewDefaultOptions so the two can never disagree.
	AgeDays float64
	// Walk is the sizing seam. nil => walkTree. Injected by tests that need a
	// store to be unreadable or partial without depending on the filesystem.
	Walk WalkFunc
	// DiskBytes sizes one disk image by the bytes it occupies on the host (its
	// allocated blocks): an Apple Container tool disk is sparse, so its apparent
	// size is its ceiling, not its cost. nil => allocatedBytes.
	DiskBytes func(path string) (int64, error)
	// HostCAS answers L9's question — which recognised host
	// caches a launch from this frame would ALIAS rather than pool a second copy
	// of (docs/reference/disk-footprint.md OQ-BF10, OQ-BF11). nil => the same
	// hostcas.Plan the launcher calls, over this frame's own facts.
	//
	// ONE PREDICATE, TWO READERS: the launch emits the mount and this command
	// explains the decision, and both go through hostcas so a row here cannot
	// describe an alias the launcher would not make. Nothing is recorded in
	// between — the decision is a pure function of the host's filesystem and
	// platform, so there is no stamp to go stale and no writer to name.
	HostCAS func() []hostcas.Disposition
	// PackWorktreeRoots returns the worktree-root declarations in force for one workspace (PW-D3),
	// which SectionPackWorktrees scans for: the packs yolo ships plus any local pack that
	// workspace selects. nil => the packs yolo ships, for every workspace.
	PackWorktreeRoots func(workspace string) []packworktree.PackRoots
	// MacosUser names the macos-user backend's roots outside the state dir (MacosUserRoots says
	// which). nil => macosUserRoots. Injected by tests, which point every root at temp dirs on
	// any platform.
	MacosUser func() MacosUserRoots
	// PodmanWorkloads reports the dedicated yolo-workloads Podman machine on darwin (its presence,
	// lifecycle state and disk image). nil => macosuser.PodmanWorkloadsStatus. Injected by tests so
	// no fixture runs podman.
	PodmanWorkloads func() macosuser.PodmanWorkloadsState
	// Workspace is the workspace the command was run in, "" for none. Its rescued agent homes are
	// listed even when no jail of it is running, as is every rescue of a workspace a runtime still
	// lists a jail for (rescueStores). Its fresh homes are listed the same way (freshHomeStores).
	Workspace string
	// CaptureSnapshot measures the capture store for the maintenance section, read-only and
	// without waiting on any lock. nil leaves the section out. internal/cli injects the same
	// measurement admission uses, which this package cannot import.
	CaptureSnapshot func() (storegc.Snapshot, error)
	// HealthPath resolves the persisted maintenance health record. nil => the real path.
	HealthPath func() string
	// StoresConfig is the user-scope [stores] table (advisory budgets and headroom_floor). The
	// zero value means no budgets and the default floor.
	StoresConfig config.StoresConfig
	// FreeSpace reads one directory's filesystem free space. nil reads every filesystem as
	// unknown headroom (never as zero free). internal/cli injects capturegc.ObservedFreeSpace,
	// which this package cannot import.
	FreeSpace func(dir string) storegc.FreeSpace
	// DeviceID returns a path's filesystem device number. nil => DeviceIDOf.
	DeviceID func(path string) uint64
}

// MacosUserRoots is the macos-user backend's storage outside yolo's state dir.
type MacosUserRoots struct {
	// StateDir is the host-owned staging root every launch stages into (macosuser.StateDir()).
	StateDir string
	// LegacyDir is the root-owned dir an older yolo staged into (macosuser.LegacyStateDir()). A
	// launch no longer writes it and nothing in yolo removes it; it is listed only when present.
	LegacyDir string
	// Home is the sandbox account's home (macosuser.SandboxHome()).
	Home string
	// OK is false where there is no such backend (not macOS), and the sections are left out.
	OK bool
}

// ParseArgs turns `yolo stores`'s argv into Options. args is the dispatched
// argv, so args[0] is the subcommand token.
//
// Unknown flags are ignored rather than fatal, matching every other yolo
// subcommand's parser (prune's, run's): this command has no destructive act to
// guard, so refusing an argument would only make it less useful than the tool it
// replaces.
func ParseArgs(args []string) Options {
	var o Options
	for i := 1; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--json":
			o.JSON = true
		// `--format json` is the CANONICAL spelling across yolo's
		// state-reporting commands (docs/reference/self-documenting-cli.md item 7),
		// and it is accepted here so the family is uniform. `stores` shipped the
		// bare `--json` first and keeps it: an agent that learned one spelling
		// must not have to remember which command wants which, because a flag
		// whose name depends on the subcommand fails the standard it implements.
		//
		// An unknown --format VALUE is refused by the CLI front door before this
		// runs (internal/cli's parseOutputFormat), so nothing here can be reached
		// with one — which is why this only has to recognize the json case.
		case a == "--format="+outfmt.JSON:
			o.JSON = true
		case a == "--format" && i+1 < len(args) && args[i+1] == outfmt.JSON:
			o.JSON = true
			i++
		case a == "--age":
			o.Age = true
		case a == "--no-record":
			o.NoRecord = true
		}
	}
	return o
}

func fillDefaults(o *Options) {
	if o.Out == nil {
		o.Out = os.Stdout
	}
	if o.Errs == nil {
		o.Errs = os.Stderr
	}
	if o.IsTTYStdout == nil {
		o.IsTTYStdout = func() bool { return false }
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.InJail == nil {
		o.InJail = func() bool { return os.Getenv("YOLO_VERSION") != "" }
	}
	if o.IsMacOS == nil {
		o.IsMacOS = func() bool { return paths.IsMacOS }
	}
	if o.SelectedRuntime == nil {
		o.SelectedRuntime = func() string { return "" }
	}
	if o.MacosUserMode == nil {
		o.MacosUserMode = func() macosuser.Mode { return macosuser.ModeAccount }
	}
	if o.PackWorktreeRoots == nil {
		o.PackWorktreeRoots = func(string) []packworktree.PackRoots { return EmbeddedPackWorktreeRoots() }
	}
	if o.RunAsYouMiseStore == nil {
		o.RunAsYouMiseStore = func() string { return "" }
	}
	if o.SelectedSetup == nil {
		o.SelectedSetup = func() string { return "seatbelt-self" }
	}
	if o.Exec == nil {
		o.Exec = realProbeExec
	}
	if o.GlobalStorage == nil {
		o.GlobalStorage = paths.GlobalStorage
	}
	if o.GlobalCache == nil {
		o.GlobalCache = paths.GlobalCache
	}
	if o.SamplesDir == nil {
		o.SamplesDir = paths.StoreSamplesDir
	}
	if o.MiseStore == nil {
		o.MiseStore = paths.GlobalMise
	}
	if o.BuildLedger == nil {
		o.BuildLedger = paths.BuildLedgerFile
	}
	if o.NixStore == "" {
		o.NixStore = "/nix/store"
	}
	if o.DeviceID == nil {
		o.DeviceID = DeviceIDOf
	}
	if o.Budget == 0 {
		o.Budget = storeWalkBudget
	}
	if o.AgeDays == 0 {
		// The cache purge's own rule, read live rather than re-typed: --age's
		// "dead" column is only legible against the age a reclaimer actually
		// applies, and a second hardcoded 30 would drift the day that one moves.
		o.AgeDays = float64(prune.NewDefaultOptions().CacheAge)
	}
	if o.Walk == nil {
		o.Walk = walkTree
	}
	if o.MacosUser == nil {
		o.MacosUser = macosUserRoots
	}
	if o.DiskBytes == nil {
		o.DiskBytes = allocatedBytes
	}
	if o.PodmanWorkloads == nil {
		o.PodmanWorkloads = macosuser.PodmanWorkloadsStatus
	}
	if o.HostCAS == nil {
		o.HostCAS = func() []hostcas.Disposition {
			// The user's cache_relocations, for the gate that refuses to alias a
			// store whose segment the user moved. Read with the loader's own scope
			// rule (host user config only) and its own in-jail inertness, so this
			// answer and the launcher's are the same answer.
			var relocated []string
			rels, err := config.LoadCacheRelocations(nil)
			if err == nil {
				for _, r := range rels {
					relocated = append(relocated, r.Subdir)
				}
			}
			rt := o.SelectedRuntime()
			self := rt == "macos-user" && o.MacosUserMode() == macosuser.ModeSelf
			jailPlatform := hostcas.JailPlatform()
			ownership := podmanOwnership(o, rt)
			var sandboxHome, machine string
			if rt == "macos-user" {
				jailPlatform = hostcas.DarwinJailPlatform()
				if self {
					ownership = hostcas.OwnershipYours
					wsHome := ""
					if o.Workspace != "" {
						wsHome = paths.SetupHomeState(o.Workspace, o.SelectedSetup())
					}
					hostHome := os.Getenv("HOME")
					if hostHome == "" {
						hostHome = paths.Home()
					}
					homes := macosuser.LaunchHomes(macosuser.ModeSelf, wsHome, hostHome)
					sandboxHome, machine = homes.Home, homes.Machine
				}
			}
			hostPlatform := o.hostPlatform
			if hostPlatform == "" {
				hostPlatform = hostcas.HostPlatform()
			}
			return hostcas.Plan(hostcas.Facts{
				Runtime:       rt,
				MacosUserSelf: self,
				IsMacOS:       o.IsMacOS(),
				HostPlatform:  hostPlatform,
				JailPlatform:  jailPlatform,
				// The same `podman info` answer the launch's readiness gate reads,
				// asked here because this command has no gate. Only asked where it
				// could matter (podman, not macOS).
				Ownership:     ownership,
				HostCacheRoot: hostcas.CacheRoot(os.Getenv),
				HostGetenv:    os.Getenv,
				// /mise's host side is machine-wide; ~/.local and ~/go are per
				// workspace, and this command is not, so those stores' private copies
				// are left unnamed (each workspace's home's local and go).
				JailMiseHost: o.MiseStore(),
				// THE FRAME AGAIN: paths.GlobalCache() is the host's tree for a host
				// yolo and this jail's own for an in-jail one, so the "stranded"
				// path this row names is the one a launch FROM THIS FRAME would
				// strand. That is the same expression the launcher passes, which is
				// what makes the two answers comparable at all.
				JailCacheHost:     o.GlobalCache(),
				MacosUserHome:     sandboxHome,
				MacosUserMachine:  machine,
				RelocatedSegments: relocated,
				ScopeBreach:       func(p string) bool { return paths.WritableSourceScopeBreach(p) != nil },
			})
		}
	}
}

// duplicateBuilds reads the build ledger and returns the groups rebuilt more than once. It is
// read-only and tolerant: an unreadable ledger reports no duplicates rather than failing the
// inventory, since the ledger is telemetry and not a store.
func duplicateBuilds(o Options) []buildledger.DuplicateGroup {
	entries, err := buildledger.Read(o.BuildLedger())
	if err != nil {
		return nil
	}
	return buildledger.SummarizeDuplicates(entries)
}

// Run executes `yolo stores`. It returns 0 for any inventory, complete or not:
// ONE UNREADABLE STORE NEVER FAILS THE COMMAND (§5.5 "Degenerate inputs") — a
// partial inventory is the useful answer, and exiting non-zero on it would make
// the command unusable exactly where it matters most. The only non-zero is a
// failure to WRITE the report, which is not a fact about any store.
func Run(o Options) int {
	fillDefaults(&o)

	rep := Inventory(o)
	rep.Maintenance = maintenanceInspection(o)
	// Growth is read BEFORE this run's own sample is appended, or every store
	// would report a rate against itself. Pinned by
	// TestGrowthIgnoresThisRunsOwnSample.
	attachGrowth(&rep, o)
	rep.DuplicateBuilds = duplicateBuilds(o)
	if !o.NoRecord {
		rep.Recorded, rep.RecordErrs = record(rep, o)
		rep.SamplesDir = o.SamplesDir()
	}

	if o.JSON {
		enc, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			fmt.Fprintln(o.Errs, "yolo stores: could not encode the inventory: "+err.Error())
			return 1
		}
		fmt.Fprintln(o.Out, string(enc))
		return 0
	}
	renderText(rep, o)
	return 0
}

// macosUserRoots is Options.MacosUser's production answer: the macos-user backend's host-owned
// staging root, the root-owned dir an older yolo staged into, and the sandbox account's home, on
// macOS only.
//
// A VARIABLE FOR ONE REASON, the one paths.HostSingletonDir states: this package's TestMain points
// it at nothing (macosuserrows_test.go), so a test that leaves the seam nil can never walk a
// developer Mac's real sandbox account and report its mise store as a fixture's row, which is the
// failure inventory_test.go's HostCAS pin measured for the host cache. Nothing in production
// writes it.
var macosUserRoots = func() MacosUserRoots {
	return MacosUserRoots{StateDir: macosuser.StateDir(), LegacyDir: macosuser.LegacyStateDir(),
		Home: macosuser.SandboxHome(), OK: paths.IsMacOS}
}

// realProbeExec runs one container-runtime query, capturing stdout and honoring
// the timeout, degrading to Ran=false on a missing binary, a start failure or a
// timeout. It is prune.realProbeExec's shape — the same seam type, so a fake
// written for one drives the other — reproduced here rather than shared because
// prune's is unexported.
func realProbeExec(argv []string, timeout time.Duration) prune.ProbeResult {
	if len(argv) == 0 {
		return prune.ProbeResult{}
	}
	if timeout <= 0 {
		timeout = probeTimeout
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	var stdout strings.Builder
	cmd.Stdout = &stdout
	if err := cmd.Start(); err != nil {
		return prune.ProbeResult{Ran: false}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		<-done
		return prune.ProbeResult{Ran: false}
	case <-done:
		rc := 0
		if cmd.ProcessState != nil {
			rc = cmd.ProcessState.ExitCode()
		}
		return prune.ProbeResult{Stdout: stdout.String(), RC: rc, Ran: true}
	}
}

// printer is the color-aware line writer, the same wrapper prune's report uses.
type printer struct{ richtext.Printer }

func (p printer) line(msg string) { p.Print(msg) }

// podmanOwnership asks `podman info` whether the runtime is rootless — the fact
// OQ-BF11's ownership gate reads — through the Exec seam. Anything but a parsed
// answer is unknown, which declines every path-keyed store.
func podmanOwnership(o *Options, rt string) hostcas.Ownership {
	isMacOS := paths.IsMacOS
	if o.IsMacOS != nil {
		isMacOS = o.IsMacOS()
	}
	if rt != "podman" || isMacOS || o.Exec == nil {
		return hostcas.OwnershipUnknown
	}
	res := o.Exec(image.PodmanInfoCmd(rt), probeTimeout)
	if !res.Ran || res.RC != 0 {
		return hostcas.OwnershipUnknown
	}
	switch image.ParsePodmanStoreFacts(res.Stdout).Rootless {
	case image.RootlessYes:
		return hostcas.OwnershipYours
	case image.RootlessNo:
		return hostcas.OwnershipNotYours
	}
	return hostcas.OwnershipUnknown
}

// Package check implements the `yolo check` command. It orchestrates every
// preflight probe the doctor cares about — container runtime, nix, macOS
// plumbing, global storage, config validation, entrypoint dry-run, GPU, KVM,
// image build, container image presence, running jails, loopholes (+ broker
// creds freshness / per-jail service liveness), and inline loopholes — and prints a
// PASS/WARN/FAIL report ending in a pass/warn/fail summary (exit 0 = no failures, 1 = any fail).
//
// The pure diagnostic engines it leans on live elsewhere:
// internal/nixdiag (nix-build classifier, dry-run parser, builder-config
// parser, duration formatter, self-check splitter), internal/config (load,
// merge, validate), internal/loopholes (discovery + validation + resolver),
// internal/storage, internal/runtime, internal/image, internal/version. This
// package supplies ONLY the orchestration and the side-effecting subprocess /
// filesystem probes that feed those engines.
//
// Output contract: the report reproduces the SECTION ORDERING, the
// PASS/WARN/FAIL badge semantics + counts, the exit code, and the control flow
// (parse errors exit before merged validation before dry-run). The exact ANSI
// bytes are pinned by an ANSI-stripped golden. Diagnostic STRINGS that carry
// meaning (nix remedy, config validation errors, creds-freshness messages) come
// from the diagnostic engines and are byte-exact.
package check

import (
	"io"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/banner"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/nixchildren"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
	"github.com/mschulkind-oss/yolo-jail/internal/reporoot"
	"github.com/mschulkind-oss/yolo-jail/internal/resourcegroups"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/selfupdate"
	"github.com/mschulkind-oss/yolo-jail/internal/storage"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
	"github.com/mschulkind-oss/yolo-jail/internal/tty"
)

// ExecResult is the outcome of a subprocess probe. Ran is false when the
// binary was absent or the process could not be started; Timeout is true when
// the call exceeded its deadline. Both degrade gracefully — callers treat a
// non-Ran/Timeout result as a soft failure, never a crash.
type ExecResult struct {
	Stdout  string
	Stderr  string
	RC      int
	Ran     bool
	Timeout bool
}

// Options configures a Check run. Every side-effecting seam is injectable so
// the whole section sequence is deterministically ; nil/zero fields
// are filled with real implementations by fillDefaults.
type Options struct {
	// Build mirrors the --build/--no-build flag (default true when wired).
	Build bool
	// Verbose mirrors --verbose / -v: expands per-jail foreign liveness rows,
	// scoped-pack inspection details, per-program host-floor rows, full PATH,
	// and individual unexplained agent-directory findings.
	Verbose bool
	// Setup mirrors the --setup <name> flag (US-D3): previews inert keys and pack
	// dependency probes for the named setup instead of the default/env selection.
	Setup string
	// AcceptConfigChanges pre-approves workspace config and writes the approval snapshot host-side (OQ-S2).
	AcceptConfigChanges bool
	// Now is the clock seam for time-dependent output: broker credential
	// freshness and the age of the cached update answer. nil => time.Now.
	Now func() time.Time
	// Version overrides the reported version string (the "Version: …" line).
	// "" => version.Get(repoRoot). Injected so goldens don't depend on the
	// test host's git describe.
	Version string
	// Getenv reads environment variables (YOLO_VERSION, YOLO_SETUP, …).
	// nil => os.Getenv.
	Getenv func(string) string
	// UpdateChannel, UpdateStatePath and UpdateCheckEnabled feed the Updates
	// section, which reads the cached update check and never the network. nil /
	// "" => selfupdate.Current, selfupdate.StatePath(), config.UpdateCheckEnabled.
	UpdateChannel      func() selfupdate.Channel
	UpdateStatePath    string
	UpdateCheckEnabled func() bool
	// CaptureSnapshot measures the capture store for the store-maintenance section, read-only.
	// nil skips the section (the CLI front door injects the real measurement). StoreHealthPath
	// is the health record's path; "" => paths.StoreMaintenanceHealthFile().
	CaptureSnapshot func() (storegc.Snapshot, error)
	StoreHealthPath string
	// BuildLedgerPath is the duplicate-build telemetry ledger (internal/buildledger), read-only.
	// "" => paths.BuildLedgerFile().
	BuildLedgerPath string
	// GoCacheWarnThreshold overrides the GOCACHE size warning threshold (0 => 50 GiB).
	// MeasureGoCache overrides the directory walk (nil => prune.MeasureGoCache). Both are
	// injectable so unit tests exercise the warning without writing 50 GiB to disk.
	GoCacheWarnThreshold int64
	MeasureGoCache       func(dir string) (bytes int64, files int, err error)
	// LookPath resolves an executable on PATH. nil => real.
	LookPath func(string) (string, bool)
	// MiseNode returns the path to a mise-installed node binary (for the nix-ld
	// env-free tripwire), or "" if none is present. nil => a real glob of
	// /mise/installs/node/*/bin/node. Injected so the drift-detection branches
	// are unit-testable without a real mise install.
	MiseNode func() string
	// MiseBinaries returns paths to mise-installed ELF binaries to probe for glibc skew.
	// nil => scan of /mise/installs. Injected for unit testing.
	MiseBinaries func() []string
	// MergedGlibc returns the nix store path of the merged tree's glibc (e.g. from /lib/libc.so.6).
	// nil => real EvalSymlinks of /lib/libc.so.6. Injected for unit testing.
	MergedGlibc func() string
	// Exec runs a subprocess with a timeout in the given working directory (""
	// = inherit the current dir) and extra environment entries ("KEY=VALUE",
	// appended to the parent env). nil => real. Tests install a stub that
	// matches on argv and ignores dir/env.
	Exec func(argv []string, dir string, env []string, timeout time.Duration) ExecResult
	// Stdout is where the report is written. nil => os.Stdout.
	Stdout io.Writer
	// Stderr is where a DISCLOSURE is written — never the report. The report is a
	// formatted artifact a caller may redirect or ask for as JSON (Format), while a
	// disclosure is a fact about this machine that OQ-RO3 says no tier may gate, so the
	// two cannot share a stream. Today the base-home walk is the only writer.
	// nil => os.Stderr.
	Stderr io.Writer
	// Stdin is read for the orphan-jail cleanup prompt. nil => never prompt
	// (treated as "N").
	Stdin io.Reader
	// PodmanReadiness is the podman readiness gate's seams (podmanready.go): the attempt
	// runner, its clock and its sleep. A zero field takes the real one. check runs the SAME
	// gate as a launch (PR-D6 of docs/reference/podman-readiness.md), so the two cannot
	// disagree about whether podman is up.
	PodmanReadiness yoloruntime.ReadySeams
	// ProbePodmanSocket probes the Linux podman.socket path for sectionPodmanService.
	// nil => runtime.NewPodmanSocketClient(socketPath).Ping(ctx).
	ProbePodmanSocket func(socketPath string) error
	// IsTTYStderr reports whether Stderr is a terminal: the gate's progress line redraws in
	// place only there, and is written as lines anywhere else. nil => the ioctl probe on
	// os.Stderr.
	IsTTYStderr func() bool
	// storageErr is what EnsureGlobalStorage returned, so the Global Storage section can say why
	// a directory it should have created is missing. nil when it succeeded or did not run.
	storageErr error
	// podmanReady is the gate's result, asked once per check and read by every section that
	// needs a podman answer on Linux. nil until the first asks.
	podmanReady *yoloruntime.ReadyResult
	// Color enables ANSI styling. The ANSI-stripped output is identical to the
	// Color=false output (verified by test), so goldens pin Color=false. It is
	// only honored when IsTTYStdout() is also true (never leak ANSI to a pipe).
	Color bool
	// Format is the output format: "" / outfmt.Text (the human report,
	// unchanged) or outfmt.JSON. The CLI front door resolves the flag family.
	//
	// It changes only the RENDERING. Every section still runs, in the same order,
	// with the same side effects — including the nix image build under --build —
	// because `check --format json` is asked the same question as `check`, and a
	// JSON run that quietly probed less would be a different command wearing the
	// same name. See jsonreport.go.
	Format string
	// IsTTYStdout reports whether Stdout is a real terminal — the color gate, so
	// ANSI reaches only a terminal. nil => the shared internal/tty ioctl probe on
	// os.Stdout. Tests inject a constant to force color on/off over a buffer.
	IsTTYStdout func() bool
	// SkipEnsureStorage suppresses the ensure_global_storage() side effect (dir
	// creation). Production leaves it false; tests set it so repeated runs over
	// a shared HOME see a stable Global Storage section.
	SkipEnsureStorage bool
	// IsMacOS overrides the compile-time platform (macOS-stubbed fixtures).
	IsMacOS bool
	// SummarizeUserWarnings suppresses individual user-level config warnings (e.g. from
	// personal.toml) during `yolo request`'s post-write check, printing a one-line summary instead.
	SummarizeUserWarnings bool
	// Geteuid and PathIsDir are two of the macos-user launch's precondition probes
	// (macosuser.LaunchProbes) that no other section needs. nil => os.Geteuid and an
	// os.Stat that reports a directory.
	Geteuid   func() int
	PathIsDir func(string) bool
	// MacosStagingRoot observes the macos-user staging root without following a link, for the
	// launch's three staging-root preconditions. nil => the launch's own probe
	// (macosuser.RealLaunchProbes().StagingRoot).
	MacosStagingRoot func(path string) macosuser.StagingRootFacts
	// PodmanWorkloads is the read-only yolo-workloads probe the macOS Platform section renders
	// (PMW-D5). nil => macosuser.PodmanWorkloadsStatus, which runs no lifecycle verb.
	PodmanWorkloads func() macosuser.PodmanWorkloadsState
	// MiseStoreMountProbe overrides the Linux statx+/proc/self/mountinfo probe
	// for mise_store verification (STR-D2). nil => default platform probe.
	MiseStoreMountProbe func(string) (storage.MiseStoreMountIdentity, error)
	// PackAdd adds a pack to the user's `packs` list, in-process: the answer to the pack-switch
	// nudge's "Add it to packs?" (packnudge.go). nil => the nudge never asks and only fails.
	PackAdd func(handle string) error
	// ListedPacks and AllowFacts are the nudge's seams: the names `packs` lists, and the packs
	// and login settings an `allow.` table is judged against. nil => the real readers.
	ListedPacks func() ([]string, error)
	AllowFacts  func(listed []string) config.AllowPackFacts
	// Machine is platform.machine() (x86_64 / aarch64). "" => derived.
	Machine string
	// BrokerAuditLog overrides the host broker audit log path for prediction-divergence
	// reporting. nil/"" => paths.BrokerAuditLog() when SkipEnsureStorage is false.
	BrokerAuditLog string
	// Workspace is the directory whose yolo-jail.jsonc is validated. "" => cwd.
	Workspace string
	// RepoRoot resolves the yolo-jail repo root. nil => default resolver.
	// Returns (resolution, ok); ok=false means the repo could not be located.
	// The resolution carries what SELECTED the root, reported alongside the
	// flake.nix line so check answers "which flake, and why that one".
	RepoRoot func() (reporoot.Resolution, bool)
	// ResourceGroupIOPaths resolves only an already-selected group to known cgroup-v2
	// io.max files. nil selects the read-only systemd/cgroup-v2 resolver; Check never
	// invokes it while resource groups are off.
	ResourceGroupIOPaths func(config.ResourceGroupSelection) (resourcegroups.IOPaths, error)
	// PathExists tests filesystem presence (device nodes, /nix, CDI specs,
	// creds file, flake.nix). nil => os.Stat.
	PathExists func(string) bool
	// readFile loads a diagnostic metadata artifact. nil => os.ReadFile.
	readFile func(string) ([]byte, error)
	// cpuPriorityGetuid returns the uid for user@<uid>.service lookup. nil => os.Getuid.
	cpuPriorityGetuid func() int
	// unifiedHomePacks is the pack selection whose state directories noteUnifiedHomeWaiting
	// reads. nil => the user scope's selected packs (config.UserScopeSelectedPacks).
	unifiedHomePacks func() ([]*packload.Pack, bool)
	// inspectGraphicsPath verifies one jail graphics tree directory and, when expected is
	// non-empty, that its resolved target matches the selected output. nil => filesystem inspection.
	inspectGraphicsPath func(root, leaf, expected string) error
	// observeMisePreflight receives a detached copy of the generated mise TOML after the
	// preflight parsed it successfully. Kept private and nil in production; check tests use
	// it to assert the public runner's rendered config without replacing any generator.
	observeMisePreflight func([]byte)
	// ioSysRoot is the root the disk resolver reads the mount table and sysfs under
	// (internal/ioprio.Resolve, for sectionIOPriority). "" => the real root; tests point it
	// at a fake tree.
	ioSysRoot string
	// tmpfsFSType reads the filesystem type under a path for the ephemeral_storage hint
	// (section_tmpfshint.go). nil => ioprio.Resolve under ioSysRoot. Tests inject it.
	tmpfsFSType func(path string) string
	// tmpfsHostRAM reads host total RAM in bytes for the ephemeral_storage hint. nil =>
	// /proc/meminfo MemTotal. Tests inject it.
	tmpfsHostRAM func() uint64
	// tmpfsHostOS is the host OS the hint grades. "" => runtime.GOOS. Tests inject it.
	tmpfsHostOS string
	// nixHostRoot is the root the Nix sections read the host's nix config (/etc/nix) and launchd
	// plists (/Library/LaunchDaemons) under, to name the file and the restart a hint gives; the
	// hint still prints the real paths. "" => the real root; tests point it at a fake tree.
	nixHostRoot string
	// cdiHostRoot is the root the AMD section reads CDI spec dirs and containers.conf under
	// (run.FindAMDCDISpec). "" => the real root; tests point it at a fake tree.
	cdiHostRoot string
	// nixVersion is `nix --version`'s answer, asked once per check and read by the Nix
	// section's version row and by every hint that depends on which Nix this is. nil until the
	// first asks.
	nixVersion *ExecResult
	// currentUser is the account this check runs as, which the untrusted-user hint names: on the
	// macos-user backend that is the sandbox's own account, not the human who pastes the fix in
	// their own terminal. nil => os/user's current user, $USER when that has no name.
	currentUser func() string

	// BuildImage runs the real `nix build .#ociImage`
	// and returns (storePath, stderrTail). storePath is "" on failure. nil =>
	// real implementation.
	BuildImage func(repoRoot string, extraPackages []any) (string, []string)
	// ResolvePackageLibraries is a read-only evaluation, never a package build.
	// nil uses run.ResolvePackageLibraries.
	ResolvePackageLibraries func(string, []any) (run.PackageLibraries, error)
	// Writable reports whether this process may write path — access(2) W_OK, which answers
	// EROFS for a read-only bind and is consulted by the macOS sandbox. Read for the in-jail
	// workspace-config lock line. nil => real syscall.
	Writable func(string) bool
	// AccessRW tests read+write access for device-node checks (KVM /
	// ROCm). nil => real syscall (Linux). Injected so device sections golden.
	AccessRW func(string) bool
	// NodeGID returns the owning GID of a device node and its group name,
	// plus ok=false when the node can't be stat'd. nil => real.
	NodeGID func(string) (gid int, groupName string, ok bool)
	// InUserGroups reports whether gid is in the process's supplementary groups. nil => real.
	InUserGroups func(gid int) bool
	// HostFloor builds the host agent floor the "Host agent floor" section reads, for the
	// selection's programs. The CLI wires the launch's own construction (so `yolo check` and
	// `yolo host --` read one floor); nil => the prefix under this home with the user-scope
	// `host_floor`, which is all a disposition reads.
	HostFloor func(progs []hostfloor.Program) *hostfloor.Floor

	// selectedPacks is the SELECTED pack set sectionPacks resolved, handed forward to the
	// host-wrappers section so it can ask "which programs do these packs install that have
	// no wrapper?" without loading the packs a second time — and without a second loader
	// free to disagree with the one that just validated them. Not a seam: sections write
	// it, never a caller.
	//
	// selectedPacksKnown distinguishes "resolved, and empty" from "sectionPacks never ran"
	// (a test driving one section directly), so the wrappers section only states a
	// completeness fact when it has one.
	selectedPacks      []*packload.Pack
	selectedPacksKnown bool
	// packTreeOwner keeps Check's staged pack copy alive through later sections and closes
	// ownership atomically on either normal return or the signal exit path.
	packTreeOwner *selectedPackTreeOwner
	// packTreeFactory injects creation of the empty staging root for deterministic ownership tests.
	// Nil uses os.MkdirTemp in sectionPacks.
	packTreeFactory func() (string, error)
	// packTreeRemoveAll pauses cleanup in subprocess tests of signal/defer overlap.
	// Nil uses os.RemoveAll.
	packTreeRemoveAll func(string) error
	// signalCleanupProbe is a subprocess-test seam that runs after Check's terminal pack-tree fence
	// and before StopOnSignal calls os.Exit.
	signalCleanupProbe func()
	// loopholeRuntime is the runtime the next launch would use, as far as check resolved it, so
	// the loopholes section skips the settings validator of a host service that backend does not
	// start (run.HostServiceAdmittedOn). "" when unknown, which admits every service. Not a seam:
	// Check writes it, never a caller.
	loopholeRuntime string
}

func fillDefaults(o *Options) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.UpdateChannel == nil {
		o.UpdateChannel = selfupdate.Current
	}
	if o.UpdateStatePath == "" {
		o.UpdateStatePath = selfupdate.StatePath()
	}
	if o.BrokerAuditLog == "" && !o.SkipEnsureStorage {
		o.BrokerAuditLog = paths.BrokerAuditLog()
	}
	if o.UpdateCheckEnabled == nil {
		o.UpdateCheckEnabled = config.UpdateCheckEnabled
	}
	if o.LookPath == nil {
		o.LookPath = func(name string) (string, bool) {
			p, err := exec.LookPath(name)
			return p, err == nil
		}
	}
	if o.MiseNode == nil {
		o.MiseNode = realFirstMiseNode
	}
	if o.MiseBinaries == nil {
		o.MiseBinaries = realMiseBinaries
	}
	if o.MergedGlibc == nil {
		o.MergedGlibc = realMergedGlibc
	}
	if o.Exec == nil {
		o.Exec = realExec
	}
	if o.Stdout == nil {
		o.Stdout = os.Stdout
	}
	if o.Stderr == nil {
		o.Stderr = os.Stderr
	}
	if o.IsTTYStdout == nil {
		o.IsTTYStdout = func() bool { return tty.IsTerminalFile(os.Stdout) }
	}
	if o.IsTTYStderr == nil {
		o.IsTTYStderr = func() bool { return tty.IsTerminalFile(os.Stderr) }
	}
	if o.Machine == "" {
		o.Machine = pythonMachine()
	}
	if o.Workspace == "" {
		if wd, err := os.Getwd(); err == nil {
			o.Workspace = wd
		} else {
			o.Workspace = "."
		}
	}
	if o.PathExists == nil {
		o.PathExists = func(p string) bool {
			_, err := os.Stat(p)
			return err == nil
		}
	}
	if o.readFile == nil {
		o.readFile = os.ReadFile
	}
	if o.inspectGraphicsPath == nil {
		o.inspectGraphicsPath = inspectGraphicsLeafReal
	}
	if o.Geteuid == nil {
		o.Geteuid = os.Geteuid
	}
	if o.PathIsDir == nil {
		o.PathIsDir = func(p string) bool {
			fi, err := os.Stat(p)
			return err == nil && fi.IsDir()
		}
	}
	if o.MacosStagingRoot == nil {
		o.MacosStagingRoot = macosuser.RealLaunchProbes().StagingRoot
	}
	if o.PodmanWorkloads == nil {
		o.PodmanWorkloads = defaultPodmanWorkloads
	}
	if o.RepoRoot == nil {
		o.RepoRoot = func() (reporoot.Resolution, bool) { return resolveRepoRoot(o.Getenv) }
	}
	if o.BuildImage == nil {
		o.BuildImage = buildImageReal
	}
	if o.AccessRW == nil {
		o.AccessRW = accessRW
	}
	if o.Writable == nil {
		o.Writable = writableReal
	}
	if o.NodeGID == nil {
		o.NodeGID = nodeGIDReal
	}
	if o.InUserGroups == nil {
		o.InUserGroups = inUserGroupsReal
	}
	if o.currentUser == nil {
		o.currentUser = func() string {
			if u, err := user.Current(); err == nil && u.Username != "" {
				return u.Username
			}
			return o.Getenv("USER")
		}
	}
}

// inJail reports whether we are running inside a jail. The host always sets
// YOLO_VERSION to a real (non-empty) version string inside a jail, so a
// non-empty read is the reliable, test-injectable signal — the theoretical
// empty-but-set case never occurs in real operation.
func (o *Options) inJail() bool {
	return o.Getenv("YOLO_VERSION") != ""
}

func (o *Options) pruneRunFunc() prune.RunFunc {
	return func(argv []string, timeout time.Duration) prune.ProbeResult {
		res := o.Exec(argv, "", nil, timeout)
		return prune.ProbeResult{
			Stdout: res.Stdout,
			RC:     res.RC,
			Ran:    res.Ran,
		}
	}
}

// pythonMachine returns the uname machine spelling for the running platform
// (x86_64 / aarch64 / arm64), NOT Go's amd64/arm64.
func pythonMachine() string {
	return machineForPlatform(runtime.GOOS, runtime.GOARCH)
}

// machineForPlatform maps Go's GOARCH to the uname machine spelling for the
// given GOOS — amd64→x86_64 everywhere; arm64→aarch64 ONLY off macOS, since on
// macOS/Apple Silicon the machine name is "arm64" (audit 2026-07-18 §C: an
// unconditional arm64→aarch64 map reported "aarch64" on darwin, diverging from
// the run banner).
//
// It used to be a hand-copied twin of the banner's own mapping, under a comment
// saying "mirrors internal/cli/run.platformMachine" — a mirror is not a
// mechanism, and the divergence that audit found is what a mirror costs. It
// delegates now; the name stays because internal/darwinpkg names it.
func machineForPlatform(goos, goarch string) string {
	return banner.Machine(goos, goarch)
}

// realExec runs argv with a timeout, capturing stdout/stderr as text. A missing
// binary or start failure yields Ran=false; a deadline overrun yields
// Timeout=true — the two graceful-degradation branches probe callers rely on.
// dir sets the working directory (""=inherit); env entries are appended to
// os.Environ().
func realExec(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
	if len(argv) == 0 {
		return ExecResult{}
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	if dir != "" {
		cmd.Dir = dir
	}
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	procgroup.LeadGroup(cmd)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// A nix (`nix --version`, the dry-run, `nix config show`) starts through the tracked set
	// (internal/nixchildren), so a signal sent to the check alone stops it; every other probe
	// starts bare. Its release is this function's once Wait returned.
	release, err := nixchildren.StartIfNix(cmd)
	if err != nil {
		return ExecResult{Ran: false}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-time.After(timeout):
		procgroup.KillTree(cmd)
		<-done
		release()
		return ExecResult{Stdout: stdout.String(), Stderr: stderr.String(), Ran: true, Timeout: true}
	case err := <-done:
		release()
		rc := 0
		if cmd.ProcessState != nil {
			rc = cmd.ProcessState.ExitCode()
		}
		_ = err
		return ExecResult{Stdout: stdout.String(), Stderr: stderr.String(), RC: rc, Ran: true}
	}
}

// NewDefaultOptions returns Options with the real platform predicate and build
// enabled — the shape the CLI front door passes (then overrides Build from the
// flag).
func NewDefaultOptions() Options {
	return Options{Build: true, IsMacOS: paths.IsMacOS}
}

// DefaultBuildEnabled is the in-jail --build default, using inJail's single YOLO_VERSION detector.
func DefaultBuildEnabled(getenv func(string) string) bool {
	return !(&Options{Getenv: getenv}).inJail()
}

// defaultPodmanWorkloads is Options.PodmanWorkloads's production answer. A variable so TestMain
// points it at nothing: a test that simulates macOS must never run the host's podman.
var defaultPodmanWorkloads = macosuser.PodmanWorkloadsStatus

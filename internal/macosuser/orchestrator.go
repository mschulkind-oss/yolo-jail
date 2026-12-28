package macosuser

import (
	"fmt"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/ioprio"
	"github.com/mschulkind-oss/yolo-jail/internal/jailtrace"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/nixchildren"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/patchrecovery"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/perside"
	"github.com/mschulkind-oss/yolo-jail/internal/provision"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
	"github.com/mschulkind-oss/yolo-jail/internal/setupcensus"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/tty"
	"github.com/mschulkind-oss/yolo-jail/internal/version"
)

// Deps are the injectable seams for the macOS-only orchestrator + the four
// macos-* command bodies. Every subprocess / filesystem / platform probe is a
// seam so the whole surface is unit-testable on Linux (the
// cli/check + ps deps-injection precedent). RealDeps wires the production implementations.
type Deps struct {
	// IsMacOS reports whether the host OS is darwin.
	IsMacOS func() bool
	// Geteuid returns the effective uid (0 under sudo).
	Geteuid func() int
	// Which reports whether a binary is on PATH.
	Which func(string) bool
	// SandboxUserExists reports `id <SANDBOX_USER>` returned 0.
	SandboxUserExists func() bool
	// SelfExe returns the path to the yolo binary staged into the host-owned staging root for the sandbox to self-exec as the
	// bootstrap (J2 §3), and the one the launch's helpers exec. A LAUNCH's is its pinned yolo
	// (PinnedSelfExe, docs/reference/pinned-host-helpers.md), "" when that is gone; a command that
	// serves no launch gets the running binary (selfExeReal).
	SelfExe func() string
	// GitConfig reads a host git config value best-effort ("" + false if unset).
	GitConfig func(key string) (string, bool)
	// Getenv reads an environment variable.
	Getenv func(string) string
	// HostUser is the invoking (admin) user ("" on failure).
	HostUser func() string
	// Run runs argv (inherit stdio) and returns the returncode. Used for the
	// host-run staging and removal commands, and for each crossing into the sandbox account
	// (RunAsSandboxArgv), the bootstrap's among them. It returns only once the process it
	// started has exited and been reaped, which is what proves a pack-tree writer has stopped
	// (packtreeproof.go).
	Run func(argv []string) int
	// CopyTree copies a host directory tree (using APFS clonefile(2) on darwin with regular-copy
	// fallback) to the staging `.new` destination during the home_overlay stage step (MSO-D3).
	// nil uses copyTree directly.
	CopyTree func(src, dst string) error
	// RunCapture runs argv with stdin inherited and its stdout and stderr captured together,
	// returning them with the returncode: for a check whose output the user needs only when it
	// fails (setup's visudo checks). nil runs argv through Run instead, its output uncaptured.
	RunCapture func(argv []string) (string, int)
	// RunRecorded runs argv with stdin inherited and its stdout and stderr on pipes, and returns
	// the last keep bytes of the two together, in the order they were written, and of stderr
	// alone, with the returncode (runRecordedReal). It is for a child whose output must reach
	// the act's own writer, Out, and not this process's inherited descriptors: the capture
	// bootstrap's (runCaptureSteps), whose stdout and stderr a build jail's log never kept, so a
	// failed bootstrap said nothing about why. nil runs argv through Run instead, its output
	// unrecorded, which is how a test that fakes Run alone drives the acts.
	RunRecorded func(argv []string, keep int) RecordedRun
	// RunBash runs `bash -c <script>` and returns the returncode (unshare /
	// fix-permissions).
	RunBash func(script string) int
	// RunWithProxy runs the session's command, argv, in the foreground and returns its exit
	// status, 128+N when a signal ended it. The name is the seam's history: darwin has no TTY
	// proxy. A launch passes its signal arm's session runner (internal/cli/run's
	// MacosUserArm.RunSession), which absorbs SIGINT and SIGQUIT and forwards SIGTERM and SIGHUP
	// to the command's sudo.
	RunWithProxy func(argv []string) int
	// WriteHostFile writes content to a new per-launch file as the host user, at mode from its
	// first instant, never following a link or replacing a file (writeHostFileReal). No sudo.
	WriteHostFile func(path, content string, mode os.FileMode) bool
	// MaterializeDarwin realizes `packages:` natively (nix build). ok=false with
	// a non-empty err aborts the run (DarwinPackagesError). A nil result with
	// ok=true means "no packages" (materialize not called).
	MaterializeDarwin func(repoRoot string, packages []any, line *progress.Line) (*Darwin, bool, error)
	// HostNix resolves the host's nix client for the sandbox PATH (hostnix.go). Asked once
	// per launch, after the floor build that proved that client works. nil delivers no nix.
	HostNix func() HostNix
	// NodeFloorMet reports whether a node the host can read on loginPath, outside home, meets
	// floor: AR-L3's host-side check (entrypoint.PackageFloorMeets), asked for each Node floor
	// the staged packs declare, so a floor already met starts no provisioning stage. nil
	// answers no for every floor, which starts the stage (the stage checks again).
	NodeFloorMet func(floor, loginPath, home string) bool
	// LockWorkspace takes the per-workspace launch lock and returns the release
	// (idempotent, never nil). nil means "no lock available", which degrades the launch
	// rather than refusing it — the same choice the container's own acquire makes.
	//
	// A SEAM because the implementation lives in internal/cli/run, which imports this
	// package: the front door wires it to run.AcquireWorkspaceLockFor. The lock is what
	// keeps two launches in one workspace from running two provisioning stages against
	// one npm prefix and one mise store; the container serialises the same window and
	// then attaches to the jail that won, which this backend cannot do.
	LockWorkspace func(workspace, cname string) func()
	// DarwinUserTempDir is `getconf DARWIN_USER_TEMP_DIR` of the invoking user, or "" when it
	// cannot be read. Asked only in the run-as-you mode, whose profile opens that directory under
	// the shared-/tmp ruling (ProfileParams.DarwinUserTempDir). nil reads "".
	DarwinUserTempDir func() string
	// AccountUserTempDir is the same question asked AS the sandbox account, through its run-as
	// rule (`sudo -n --user=_yolojail /usr/bin/env /usr/bin/getconf DARWIN_USER_TEMP_DIR`), or ""
	// when it cannot be read. Asked only in the account mode, whose deny-by-default profile opens
	// the account's own per-user temp dir (MMP-D29). nil reads "".
	AccountUserTempDir func() string
	// Ending reports that a signal has begun ending this launch, with the status it ends with
	// (128+N): the launch's signal arm's answer (internal/cli/run's macosuserarm.go). RunMacosUser
	// asks it at each step boundary and returns that status, so every deferred teardown runs. nil
	// is a caller with no arm — the `yolo macos-*` commands and a test — and RunMacosUser then
	// arms its own nix stop (nixchildren.StopOnSignal) around its host nix builds, as it always did.
	Ending func() (status int, ending bool)
	// StagingRootFacts observes a staging root without following a link (stagingRootFactsReal):
	// the launch's half of the staging-root preconditions, which JudgeStagingRoot decides. nil
	// is a root that could not be inspected, which refuses.
	StagingRootFacts func(path string) StagingRootFacts
	// RunAsGrant reports whether readiness probe G2 (RunAsGrantProbeArgv) exits 0: the one-time
	// setup's run-as rule is installed and lets this user run commands as the sandbox account
	// without a password. nil answers no, which refuses.
	RunAsGrant func() bool
	// TakenIDs returns the union of existing UIDs+GIDs (macos_setup).
	TakenIDs func() map[int]struct{}
	// SetRandomPassword sets a random password on the sandbox account.
	SetRandomPassword func() bool
	// PathIsDir reports whether a path is an existing directory.
	PathIsDir func(string) bool
	// PathExists reports whether a path exists (broker socket, etc.).
	PathExists func(string) bool
	// ReadFile reads a file, reporting whether the content is KNOWN — an ABSENT
	// file is ("", true), because "it is not there" is knowledge; only a real read
	// error is ("", false). The provisioning stage's outcome is read through it —
	// see runProvisionStage for why a returncode alone cannot answer the question
	// it is asked, and why that distinction decides the answer.
	ReadFile func(string) (string, bool)
	// RemoveFile removes a file, reporting whether it is gone afterwards (removed
	// or already absent). Used to clear the previous launch's startup log before
	// the stage writes its own, so a stale marker cannot be read as this launch's.
	RemoveFile func(string) bool
	// RemovePath removes a file or (when recursive is true) a directory tree in-process without
	// spawning a subprocess, ignoring ErrNotExist. Nil falls back to Run.
	RemovePath func(path string, recursive bool) error
	// GuestBinaries resolves the directory holding the darwin guest binaries
	// (jaildaemon.go's GuestBinaries) for a flake source: the bundle's prebuilt
	// bin/darwin-<arch>, else a `nix build .#guestPrefix`. Asked only when the launch has
	// a jail daemon to run or carries the endpoint of a guest client (GuestClients). A SEAM
	// because the build lives in internal/image, which this package does not import; the
	// front door wires it (internal/cli's guestBinariesSeam). nil refuses such a launch,
	// naming why.
	GuestBinaries func(repoRoot string) (string, error)
	// SetDiskIOPolicy sets THIS process's disk I/O policy (setiopolicy_np, process scope), and
	// DiskIOPolicy reads it back (getiopolicy_np): the launcher calls them on itself before the
	// bootstrap, so every process the session starts inherits a declared resources.io
	// (docs/reference/io-priority.md §5.5, IO-D7). Seams because the call is darwin's alone
	// (internal/ioprio's diskpolicy_darwin.go), and a test must see it made, and made first.
	// nil means this build cannot set one, which the launch reports like a failed set.
	SetDiskIOPolicy func(policy int) error
	DiskIOPolicy    func() (int, error)
	// HostCPUs is this Mac's logical CPU count (runtime.NumCPU), which is what every
	// CooperativeCPUVars variable already defaults to unset: resources.cpus's defaults are
	// capped at it, so they can only lower parallelism (cooperativeCPUCount). nil, or a count
	// below 1, caps nothing.
	HostCPUs func() int
	// SessionRecordDir is the directory holding each session's liveness record
	// (sessionfiles.go): <global storage>/locks/macos-user-sessions in production. nil, or "",
	// means no record is kept and no ended session's files are swept, which is a test's launch.
	SessionRecordDir func() string
	// PackTreeClaimDir is the directory holding each launch's claim on its guest pack tree
	// (packtreeproof.go): <global storage>/locks/macos-user-pack-trees in production. nil, or "",
	// claims nothing, which is a test's launch.
	PackTreeClaimDir func() string
	// GuestProcesses lists every process on the machine with its parent, start time and whether
	// it is the sandbox's in the launch's mode (guestprocs.go: the account's uid, or your own
	// processes carrying the sandbox marker), without privilege. nil, or an error, means the
	// launch cannot prove its guest has stopped, so it keeps its pack tree.
	GuestProcesses func(Mode) ([]GuestProc, error)
	// StartPackTreeReaper starts argv (PackTreeReaperArgv: this yolo's pack-tree reaper) detached,
	// in a session of its own, with claim, the launch's held claim on its guest pack tree, as the
	// child's fd 3, and does not wait for it (packtreereap.go). nil, or an error, means the launch
	// keeps a tree whose holders outlived its wait, for `yolo prune --apply`.
	StartPackTreeReaper func(argv []string, claim *os.File) error
	// ReadSystemKeychain exports every certificate in the Mac's System keychain as PEM, as the
	// invoking user (`security find-certificate -a -p`, no sudo), and VerifyCA asks macOS whether
	// it trusts one CA for TLS (`security verify-cert -p ssl`, offline). The two seams of the
	// launch's CA trust (cabundle.go). nil ReadSystemKeychain is a read that failed; nil VerifyCA
	// trusts nothing beyond the public roots.
	ReadSystemKeychain func() (string, error)
	VerifyCA           func(pem string) bool
	// Glob and EvalSymlinks are the two host reads the launch's fonts make (fontsconf.go): the
	// MobileAsset font folders, and a listed folder's real path. nil finds none.
	Glob         func(pattern string) []string
	EvalSymlinks func(string) (string, bool)
	// StageFontCopy refreshes the shared copy of your font folder the separate account reads
	// under share_host_fonts, and RemoveFontCopy removes it when the opt-in is off (fontcopy.go).
	// nil stages nothing and removes nothing.
	StageFontCopy  func(src, root string) FontCopy
	RemoveFontCopy func(root string)
	// ReadLoginKeychain exports every certificate in the launching user's login keychain as PEM,
	// as that user (`security find-certificate -a -p <home>/Library/Keychains/login.keychain-db`,
	// no sudo, no unlock). nil reads no login keychain; an error is one note at launch, and the
	// launch trusts the System keychain's CAs and the SSL_CERT_FILE bundle's (OQ-PS15 as ruled, PS-D14).
	ReadLoginKeychain func() (string, error)
	// StartBackground starts argv in the background, in a process group of its own, with
	// no terminal, and returns its handle: the stop that ends it (idempotent, never nil on
	// success), a channel closed when it exits, and what it wrote on its own stdout and
	// stderr. The jail-daemon supervisor's one seam (startBackgroundReal).
	StartBackground func(argv []string) (Background, error)
	// Perf is the launch's timing collector (internal/perf; docs/reference/perf-logging.md): the
	// run pipeline's own, so RunMacosUser's `macos_user.*` spans land in the same host perf log
	// and the same report as the host-side spans before the dispatch. nil records nothing, which
	// is every caller outside a launch.
	Perf *perf.Log
	// Out receives the human output. Rich markup is rendered to ANSI when
	// Color is set, else stripped to plain text.
	Out io.Writer
	// Notices receives the launch's notices that must stay out of the command's output: Out is
	// the launch's stdout, which the command's own stdout shares, so a line printed there on every
	// launch leads every piped or parsed payload. On a launch it is the launch's stderr
	// (LaunchNoticeWriter); nil prints them on Out, which is every caller that sets Out alone.
	// Today it carries the sandbox's TLS trust lines (printCATrust), the macos-user half of the
	// container launch's host-trust notes, which go to stderr for the same reason.
	Notices io.Writer
	// Progress is the rendering of the launch's slow steps on Out (the native nix
	// build). The zero value — line-oriented, silent for its first 2 s — is the
	// only one a real launch uses: the build streams nix's own stderr to the
	// terminal beside it, and a live redraw would tear on every line of that.
	Progress progress.Config
	// Color is the resolved color decision, made through the one gate (tty.Color:
	// requested, stdout a real terminal, no NO_COLOR veto). When false the printer
	// strips rich markup. It is forced OFF for the dry-run plan render (see
	// PrintPlan) and false on any non-TTY path — only interactive chatter gains
	// color.
	Color bool
}

// Options carries the run() inputs the front door resolves (workspace,
// config, agents, agent argv, repo src).
type Options struct {
	Workspace string
	// Setup and SetupSource are resolved by the host launch gate; this native arm uses them
	// to print the same launch disclosure as the container path.
	Setup       setup.Setup
	SetupSource setup.Source
	Config      *jsonx.OrderedMap
	Agents      []string
	AgentArgv   []string
	// BlockedTools are the `blocked-tool` contributions of the selected packs, which
	// core no longer supplies any of by default (config.defaultBlockedList is empty
	// since 2026-09-04). Passed in rather than re-derived here because the run pipeline
	// already loaded the packs, and a second load could disagree with the first.
	BlockedTools []packload.BlockedTool

	// HostHomeOverlay is the host-side composed CONTENT — skills and pack-declared
	// briefings — as a tree already laid out at the home-relative paths it belongs at
	// (Tree "" when there is nothing to deliver), with the destinations that tree holds.
	// The container backends mount each staged dir `:ro` at its destination; this one
	// has no mounts, so the tree is staged read-only beside the packs and copied over
	// the sandbox home by the bootstrap, and the destinations become Seatbelt write
	// denies (homereadonly.go). See internal/cli/run/macoshomeoverlay.go for why it
	// crosses as a TREE rather than as a mapping the bootstrap would have to
	// re-implement.
	HostHomeOverlay HomeOverlay

	// HostCtx is the host-side composed CONTEXT tree and the record of what the run
	// pipeline put in it: pack `reads-host` grants and the user's source-bearing
	// `host_files` entries, laid out at the /ctx-relative paths the jail reads. The
	// container backends carry those bytes on a `:ro` mount; this one has no mounts, so
	// the tree is staged read-only beside the packs and named to the bootstrap as
	// YOLO_CTX_ROOT (DP-L1, docs/reference/declaration-parity.md §6.1).
	//
	// A PARAMETER and not something this package composes, for the reason HostContext
	// states: composing it is a read of the invoking user's own config and home, which is
	// the credential boundary, and the plan builder below it is pure. The zero value is a
	// launch that carried no host bytes.
	HostCtx HostContext

	// RepoRoot is the selected matched-bundle root used for its snapshot identity and darwin packages.
	RepoRoot string
	// BundleIdentity is the selected bundle's snapshot identity, or legacy source-key digest.
	BundleIdentity string
	// HostPackRoot is the host-side staged pack tree (the run pipeline's stagePacks
	// root), copied into the host-owned staging root by the plan's stage commands and
	// named to the bootstrap as YOLO_PACK_ROOT. Empty means this launch staged no
	// packs, and the bootstrap is told nothing rather than pointed at an absent dir.
	HostPackRoot string
	// PackEnv is the launch's composed channel in launch-env form, for the ONE program this
	// invocation starts: the one ordered composition (packload's envcompose.go: the pack env
	// fold, then env_sources, then the provider env vars, one entry per name) and then the
	// three wire tables (YOLO_PROVIDERS, YOLO_PROFILES, YOLO_USE_PROFILES) — all of it already
	// narrowed by the credential gate
	// (docs/reference/providers.md; the run pipeline's packChannel.launchEnv)
	// to the shared values plus what that program's own profile scopes to it. The run
	// pipeline composes the channel above the backend dispatch, so a `-p` launch composes
	// the same environment natively that it does in a container. Nil is the pre-channel
	// shape and layers nothing.
	//
	// Layered into the plan env BEFORE SandboxEnv. The wire tables close the map; within it a
	// dotenv value beats a pack's default and the profile's value beats both. Its two wire
	// tables are ALSO relayed into the bootstrap env (BuildRunPlan), because the native
	// bootstrap renders pack surfaces and derives from them exactly as the container boot does.
	PackEnv *jsonx.OrderedMap
	// JailDaemons is what this launch runs in the guest: the supervisor's composed env,
	// payload included (jaildaemon.go). The run pipeline composes it from the daemons the
	// guest runs (internal/loopholes' JailDaemonsRunIn) and this package never selects.
	// The zero value runs none. GuestBinSource is filled here, not by the caller.
	JailDaemons JailDaemons
	// SandboxEnv is an optional caller-supplied env layered last, under only the
	// jail marker buildPlan sets over everything; nil is the common case.
	SandboxEnv *jsonx.OrderedMap
	// TraceContext is the explicit W3C traceparent handed by the launcher for the session env
	// file and guest daemons; "" when tracing is off or not acquired.
	TraceContext string
	DryRun       bool
	// Unconfined is true for host-yolo-account (SUP-D5): runs the account plan with no Seatbelt
	// profile or `/usr/bin/sandbox-exec` prefix.
	Unconfined bool
	// SessionID is this session's id (sessionfiles.go), minted by RunMacosUser after a dry run
	// has returned; "" plans with SessionPlaceholder. LaunchID is the unified launch id
	// (L-<UTC>-<hash>, JH-D5/JH-D6). CATrust is the TLS trust RunMacosUser
	// composed from the tool profile and the System keychain (cabundle.go); the zero value, as
	// in a dry run, composes none. Neither is the caller's to set.
	SessionID string
	LaunchID  string
	// KeeperOwnedLiveDirs means the keeper, not this session, removes the live anchors.
	KeeperOwnedLiveDirs bool
	CATrust             CATrust
	// OnAgentStart runs once, just before the session's command starts: after the workspace lock
	// is released and every step before the session has succeeded. Never on a dry run, a refusal,
	// or a launch a signal ended first. The run pipeline hands its macos-user arm's AgentStarting
	// (internal/cli/run's macosuserarm.go), which runs what the pipeline registered for the
	// session's start. It must return promptly: the session waits for it. nil runs nothing.
	OnAgentStart func()
	// SkipGrant and OnStaged are the stage's two questions about the endpoint-file grants
	// (endpointGrantCommands) when a keeper holds the workspace's host services
	// (docs/reference/jail-keeper.md JL-D88): every session of the workspace is
	// told the same endpoint files, in the keeper's one host-services dir, and what a second `chmod
	// +a` of one ACE on one file does is unmeasured, so a session grants only a file no session of
	// the workspace granted yet. SkipGrant reports whether a grant's path is such a file; OnStaged
	// is told, once the stage succeeded, every path a grant named, granted or skipped. Either may be
	// nil: a launch with no keeper grants every one, as before.
	SkipGrant func(path string) bool
	OnStaged  func(paths []string)
	// Mode is who the sandbox runs as (mode.go), read by cli from the user-scope
	// `macos_user_mode`; the zero value is the second account, the default. HostHome and HostUser
	// are the invoking user's resolved home and name, which the run-as-you mode runs with
	// (PlanSession); the account mode reads neither.
	Mode     Mode
	HostHome string
	HostUser string
	// SharedTmp is the user-scope `macos_user_shared_tmp` hatch (OQ-MM8, MMP-D18), read by cli;
	// the profile then grants the shared /tmp, in either mode (MMP-D36).
	SharedTmp bool
	// SharedArtifactReads are the host shared-artifact tier roots this session may read (OQ-SDA1).
	SharedArtifactReads []string
	// ShareHostFonts is the user-scope `share_host_fonts` opt-in (OQ-NX9), read by cli: in the
	// account mode it lists your ~/Library/Fonts in the session's fonts.conf and grants the
	// sandbox account read on it (fontsconf.go). The run-as-you mode lists it always.
	ShareHostFonts bool
	// ProgramsAutoprune is the user-scope `programs.autoprune` opt-in (OQ-PD4's third clause),
	// read by cli so the backend's plan builder never reads ambient user config.
	ProgramsAutoprune bool
	// Fonts is what RunMacosUser composed for fonts (ComposeFonts); not the caller's to set.
	Fonts FontSetup
}

// SelfModeDisclosure is the line a run-as-you launch prints first (the seatbelt-self setup): who
// the agent runs as, and what confines it instead of a second account.
const SelfModeDisclosure = "[bold]macos-user runs the agent as you[/bold] (the seatbelt-self setup, " +
	"experimental), with no second account, under the deny-by-default Seatbelt profile: it opens " +
	"this workspace, the agent's own home in .yolo/setups/<setup>/home and the tools, and denies the rest of your " +
	"files, your keychain and your other processes."

// runAs is the launch's one crossing into the sandbox (mode.go, MMP-D4): the preflights the
// orchestrator asks before the plan exists and the plan itself (PlanSession.Mode) both take it from
// here.
func (o Options) runAs() RunAs {
	if o.Mode != ModeSelf {
		return RunAs{Mode: o.Mode, Homes: o.homes()}
	}
	return RunAs{Mode: ModeSelf, Homes: o.homes(), User: o.HostUser}
}

// homes is the launch's Homes (LaunchHomes): HOME is the workspace's home the launch bound (its
// setup's, named-setups.md §9) in both modes (MMP-D25).
func (o Options) homes() Homes {
	return LaunchHomes(o.Mode, workspaceSidecar(resolvePathAbs(o.Workspace), o.HostHomeOverlay), o.HostHome)
}

// grantTarget is the path a stage command grants the sandbox account an ACE on (`chmod +a <ace>
// <path>`), and whether it is such a grant.
func grantTarget(cmd []string) (string, bool) {
	if len(cmd) == 4 && cmd[0] == chmodBin && cmd[1] == "+a" {
		return cmd[3], true
	}
	return "", false
}

// printer wraps the shared richtext renderer. When color is set the rich markup
// ([bold red]…[/bold red], [dim]…) is rendered to ANSI; otherwise it is stripped
// to plain text (the runcmd/check precedent; the dry-run ARTIFACTS are byte-
// pinned separately, and the dry-run plan render forces color=false).
type printer struct {
	w     io.Writer
	color bool
}

func (p printer) print(msg string)          { fmt.Fprintln(p.w, richtext.Render(msg, p.color)) }
func (p printer) printf(f string, a ...any) { p.print(fmt.Sprintf(f, a...)) }

// blank prints an empty line, which sets a stop's commands off from its headline.
func (p printer) blank() { fmt.Fprintln(p.w) }

// verbatim prints text another program wrote (or a file's content), each line after two
// spaces and never through the markup renderer, so its bytes reach the user as they were.
func (p printer) verbatim(text string) {
	for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		fmt.Fprintln(p.w, "  "+l)
	}
}

// commands prints each line as a copy-pasteable command: two spaces, then bold.
func (p printer) commands(lines ...string) {
	for _, l := range lines {
		p.print("  [bold]" + richtext.Escape(l) + "[/bold]")
	}
}

// MacosSandboxEnv returns the extra env layered into the sandbox launch (git
// identity + TERM/TERM_PROGRAM/COLORTERM/NO_COLOR, and the reachability hatch). Host credentials never
// cross.
//
// NO_COLOR crosses for the container's reason (run.Options.noColorEnvArgs): a user
// who asked the host for no color asked it of the sandbox's programs too, and it
// crosses only when set — non-empty, the convention's definition
// (https://no-color.org).
//
// YOLO_ALLOW_UNREACHABLE_SERVICES (paths.AllowUnreachableServicesEnv) crosses for the
// container's reason too: the user types it on the host, and the witness that reads it runs
// inside the sandbox (serviceprobe.go), so a hatch left on the host would be one the refusal
// names and nothing honors. Only when set, so an ordinary launch's env file does not grow it.
func MacosSandboxEnv(deps Deps, cfg *jsonx.OrderedMap) *jsonx.OrderedMap {
	env := jsonx.NewOrderedMap()
	if term := deps.Getenv("TERM"); term != "" {
		env.Set("TERM", term)
	}
	if ct := deps.Getenv("COLORTERM"); ct != "" {
		env.Set("COLORTERM", ct)
	}
	// TERM_PROGRAM crosses for the container's reason (run's termProgramVar): it is the only
	// signal an agent TUI has for a terminal whose TERM is a generic xterm, and pi keeps OSC 8
	// links off without it. Each session writes its own env file, so it is the attaching
	// terminal's, as on a container attach.
	if tp := deps.Getenv("TERM_PROGRAM"); tp != "" {
		env.Set("TERM_PROGRAM", tp)
	}
	if tty.NoColor(deps.Getenv) {
		env.Set(tty.NoColorVar, deps.Getenv(tty.NoColorVar))
	}
	if v := deps.Getenv(paths.AllowUnreachableServicesEnv); v != "" {
		env.Set(paths.AllowUnreachableServicesEnv, v)
	}
	if v := deps.Getenv(paths.AllowMissingProgramsEnv); v != "" {
		env.Set(paths.AllowMissingProgramsEnv, v)
	}
	if v := deps.Getenv(paths.NoProgramReadinessEnv); v != "" {
		env.Set(paths.NoProgramReadinessEnv, v)
	}
	// The launchers' update hatch (docs/reference/program-delivery/rulings.md PD-NF2) crosses for the same
	// reason, into the session's env file, which every sandboxed argv sources: the launcher that
	// refuses to run an installed version after a failed update reads it at run time, from the
	// environment of the command the user typed. Per session, so one command's hatch does not
	// reach another terminal's.
	if v := deps.Getenv(patchrecovery.UseInstalledEnv); v != "" {
		env.Set(patchrecovery.UseInstalledEnv, v)
	}
	for _, pair := range [][2]string{{"YOLO_GIT_NAME", "user.name"}, {"YOLO_GIT_EMAIL", "user.email"}} {
		if val, ok := deps.GitConfig(pair[1]); ok && val != "" {
			env.Set(pair[0], val)
		}
	}
	return env
}

// unenforcedResourceKeys is every `resources` key the "NOT enforced" warning below names:
// the ones this backend reads and does nothing with. Since build step 5 of
// docs/reference/io-priority.md that is no longer all of them:
//
//   - `io` is never named. A declared priority is set as the process disk policy before the
//     bootstrap (RunMacosUser), and one that resolves to "normal" makes no call on any backend
//     (IO-D8). A failed set is the launch's own warning, said where it happens.
//   - `cpus` is honored COOPERATIVELY (CooperativeCPUVars) and `memory` by the SAMPLED session
//     guard (sessionguard.go), each with a disclosure line of its own saying how far that goes.
//     A value neither can read (validation refuses one first) is still named here.
//   - `pids_limit` is the one left, and stays named: RLIMIT_NPROC is per-USER, so it would
//     collide across concurrent sessions on the shared sandbox account (DP-D1).
func unenforcedResourceKeys(res *jsonx.OrderedMap) []string {
	if res == nil {
		return nil
	}
	var keys []string
	for _, k := range res.Keys() {
		switch k {
		case "io", "cpu_priority":
			continue
		case "cpus":
			if _, ok := CooperativeCPUs(res); ok {
				continue
			}
		case "memory":
			if SessionGuardFor(res).Enabled() {
				continue
			}
		}
		keys = append(keys, k)
	}
	return keys
}

// CooperativeCPUVars are the variables `resources.cpus` sets for the session, and they are
// chosen by ONE RULE: each is a variable whose unset default is the machine's CPU count, so
// setting it to the declared count, capped at that count (cooperativeCPUCount), can only
// LOWER a program's parallelism, never raise it. That rule is why MAKEFLAGS and
// CMAKE_BUILD_PARALLEL_LEVEL are not here: make's default is one job, so `-j4` would turn a
// serial build parallel (docs/reference/declaration-parity.md ledger). Each is a default, under
// every value the user's own env layers set.
//
//   - GOMAXPROCS: the Go runtime's OS threads running Go code, and `go build -p`'s default.
//   - CARGO_BUILD_JOBS: cargo's parallel rustc jobs.
//   - RAYON_NUM_THREADS: the rayon thread pool, which rustc and many Rust tools use.
//   - OMP_NUM_THREADS: OpenMP's team size; GNU `nproc` honors it too.
var CooperativeCPUVars = []string{"GOMAXPROCS", "CARGO_BUILD_JOBS", "RAYON_NUM_THREADS", "OMP_NUM_THREADS"}

// CooperativeCPUs is the whole-CPU count a declared `resources.cpus` asks for: ceil of the
// number, at least 1, so "0.5" is 1 and "2.5" is 3, because every variable above takes a
// whole count and a fractional cap rounded down would be a stricter one than declared. false
// when cpus is absent or is not a number (validation refuses that first). A bool is the
// validator's own reading: true is 1.
func CooperativeCPUs(res *jsonx.OrderedMap) (int, bool) {
	if res == nil {
		return 0, false
	}
	v, _ := res.Get("cpus")
	var f float64
	switch t := v.(type) {
	case nil:
		return 0, false
	case bool:
		if !t {
			return 0, false
		}
		f = 1
	case string:
		n, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil {
			return 0, false
		}
		f = n
	case float64:
		f = t
	case int:
		f = float64(t) // a config built in code rather than decoded
	case int64:
		f = float64(t)
	default:
		n, ok := jsonx.AsInt(v) // a decoded JSON integer
		if !ok {
			return 0, false
		}
		f = float64(n)
	}
	if f <= 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	n := int(math.Ceil(f))
	if n < 1 {
		n = 1
	}
	return n, true
}

// cooperativeCPUCount is the value the CooperativeCPUVars defaults are set to: the declared
// whole count, capped at host, the Mac's own CPU count, which is what each of them already
// defaults to unset. Without the cap a declaration written for a bigger machine would RAISE
// parallelism here (GOMAXPROCS=32 on an 8-CPU Mac runs 32 Ps), which the rule that picks them
// forbids; at the cap they change nothing. A host below 1 (unknown) caps nothing. capped
// reports whether the cap applied, for the disclosure.
func cooperativeCPUCount(declared, host int) (n int, capped bool) {
	if host >= 1 && declared > host {
		return host, true
	}
	return declared, false
}

// hostCPUs is deps.HostCPUs' answer, 0 (cap nothing) when the seam is not wired.
func hostCPUs(deps Deps) int {
	if deps.HostCPUs == nil {
		return 0
	}
	return deps.HostCPUs()
}

// DryRunUnpinnedSource is the stage source a dry-run plan names when the launch has no pinned yolo
// (PinnedSelfExe answered ""): nothing is copied, and a live launch refuses instead.
// LinuxOnlyPackageStep is how a refusal says to mark a package Linux-only, in words true of a
// TOML and a legacy config alike (LC-D12): the entry lives in `install.nix` in the one and in
// `packages` in the other, so no single snippet would paste into both.
const LinuxOnlyPackageStep = "give the package's entry a \"platforms\" list holding only \"linux\" " +
	"(the entry is in install.nix in a TOML config, in packages in a legacy one; " +
	"`yolo config-ref` shows the table form)"

const DryRunUnpinnedSource = "(no pinned yolo: this launch resolved none, or the pinned file is gone or replaced)"

// buildPlan starts from the sandbox env, layers the composed channel (PackEnv: the launched
// program's one ordered composition, its shape vars over the gate-narrowed env_sources over the
// pack env fold, then the three wire tables), layers the caller's sandbox_env, sets the jail
// marker over all of them, then builds the plan.
func buildPlan(deps Deps, opts Options, darwin *Darwin) RunPlan {
	// Each phase below is spanned as macos_user.build_plan.<phase> on the launch's collector, so a
	// slow build_plan says which part took the time (docs/reference/perf-logging.md). Nil-safe.
	endEnv := planPhase(deps.Perf, "env")
	env := MacosSandboxEnv(deps, opts.Config)
	// Trust the workspace's mise configs, for the same reason the container gets this on its
	// `-e` line: we ENTER this environment through a `yolo` command, so the launch env is ours
	// to set, and a repo-committed mise.toml under the workspace must not stop the agent with
	// an untrusted-config prompt it cannot answer.
	//
	// The env var rather than a `mise trust` call, deliberately — see boot.go's "Workspace mise
	// trust — REMOVED": the call writes a mark under ~/.local/state that is per-workspace and
	// re-earned every launch, while this is a fact about the tree that travels with the
	// environment. Scoped to the workspace, so a config outside it stays untrusted.
	//
	// This closes a real gap rather than mirroring the container for symmetry: macos-user had
	// NEITHER the env var nor a trust call, so its agent could hit a prompt the container path
	// never sees. Set BEFORE env_sources and SandboxEnv so a user who wants a different value
	// can still override it. At the `host` notch there is deliberately nothing — we do not own
	// that environment and have no business asserting trust in it.
	if opts.Workspace != "" {
		env.Set("MISE_TRUSTED_CONFIG_PATHS", resolvePathAbs(opts.Workspace))
	}
	// uv's PROJECT VENV, KEPT OFF THE HOST'S. The container backends shadow `.venv` per side
	// with a mount; this backend has no mount namespace, so a sandbox `uv sync` would find the
	// host's `.venv`, whose interpreter links point into a home the sandbox cannot read, and
	// rebuild it in place — breaking the host's. UV_PROJECT_ENVIRONMENT moves uv alone to a
	// directory of its own. RELATIVE, so uv resolves it against each project root it is run
	// in (a monorepo's members each get theirs), and uv writes a `*` .gitignore inside it, so
	// git never shows it. VIRTUAL_ENV is deliberately not set: it would steer every other tool
	// too. Here, before PackEnv, env_sources and SandboxEnv, so a value the user set wins, and
	// the per-side disclosure below reports the value that won.
	env.Set(uvProjectEnvironmentVar, uvProjectEnvironment)
	// `resources.cpus`, COOPERATIVELY: the parallelism defaults of the common build tools, set
	// to the declared count, capped at this Mac's (CooperativeCPUVars says which, and the one
	// rule that picks them; cooperativeCPUCount, why the cap). Here, before PackEnv,
	// env_sources and SandboxEnv, for MISE_TRUSTED_CONFIG_PATHS's reason: a value the user set
	// in any of those wins, and the disclosure below reports the value that won.
	resources := config.Resources(opts.Config)
	host := hostCPUs(deps)
	if declared, ok := CooperativeCPUs(resources); ok {
		n, _ := cooperativeCPUCount(declared, host)
		for _, k := range CooperativeCPUVars {
			env.Set(k, strconv.Itoa(n))
		}
	}
	// The composed profile/provider channel, ahead of env_sources — the container's
	// precedence, where the channel rides the `-e` base env and yolo-user-env.sh
	// (sourced later) overrides it. Before the channel crossed at all, a `-p` launch on
	// this backend validated the selector and then composed nothing: no variant env, no
	// provider env, no provider table for the derives. Layering it here is what makes
	// "a profile works on macos-user" a property of the pipeline rather than a second
	// implementation.
	if opts.PackEnv != nil {
		for _, k := range opts.PackEnv.Keys() {
			v, _ := opts.PackEnv.Get(k)
			env.Set(k, v)
		}
	}
	// The resolver's warnings (e.g. "env_sources file not found") must reach
	// deps.Out via the rich-stripping printer so the plan output includes them
	// (the container path wires the same warn callback; a no-op here would
	// silently drop the line).
	out := printer{w: deps.Out, color: deps.Color}
	endEnv()
	endDisclosures := planPhase(deps.Perf, "disclosures")
	// THE REST OF WHAT THIS BACKEND CANNOT DO, said at the same boundary and for the
	// same reason as per_side_paths below. Each of these renders, validates and reads
	// exactly like it does on a container backend, and then does nothing here — which
	// is the silent-drop shape the sweep behind #39 found ten more of. The `resources`
	// lines are printed below, once the env layers have run, because the cpus line reports
	// the values that won.
	//
	// cache_relocations, DELIVERED (ctxlinks.go's cache_relocations section): each is a link the
	// bootstrap lays at ~/.cache/<subdir> to its target, which the profile opens. A DISCLOSURE,
	// every launch and every dry run, naming each link and the folder behind it, because the
	// sandbox writes your disk there. Read from the caller's record (HostContext.Relocations),
	// which the run pipeline read from the USER config alone — never from opts.Config, the
	// merged config, where a workspace-scope entry would be the agent's to write.
	printCacheRelocations(out, opts.HostCtx.Relocations)
	// NO env_sources HYDRATION HERE ANY MORE. This backend used to call
	// config.ResolveEnvSources itself and layer EVERY hydrated value — the second delivery
	// vehicle the credential gate's design counted (docs/reference/providers.md), bypassing
	// the credential gate. Its env_sources now arrive inside PackEnv, already narrowed by the gate to what
	// the launched program may see, at their rank in the one ordered composition (the run
	// pipeline's launchEnv): a user's own dotenv entry beats a pack's default and loses to the
	// selected profile's value, as at every other notch (notch-convergence NC-D72). One
	// hydration per launch also means one set of "file not found" warnings rather than two.
	if opts.SandboxEnv != nil {
		for _, k := range opts.SandboxEnv.Keys() {
			v, _ := opts.SandboxEnv.Get(k)
			env.Set(k, v)
		}
	}
	// THE PER-SIDE SET IS SHARED HERE, and the launch must SAY so (DP-D2 holds: a per-side
	// path needs the host and the sandbox to see DIFFERENT contents at one path, which is a
	// mount-namespace capability Seatbelt cannot express). Since `node_modules` joined the
	// DEFAULT set on 2026-08-23 that is every Node workspace, so the old line — printed only for
	// a user's own per_side_paths entries — was silent about the paths that matter most. One
	// disclosure (OQ-DP5 (a)), a warning (OQ-HX6), naming every user entry and each default the
	// workspace actually uses (perSideSharedPaths). After the env layers, because it reports
	// the uv redirect that won.
	printPerSideDisclosure(out, opts.Workspace, opts.Config, env)
	printResourceDispositions(out, resources, env, host)
	// THE JAIL MARKER, the one variable every container launch sets (`-e YOLO_VERSION=` in
	// internal/cli/run's commonEnvBlock) and this backend did not (docs/reference/agent-footer.md
	// OQ-FT13). config.InJail() and the probes that copy it read it, so without it every
	// `yolo` the agent runs in here answered "host" from inside a Seatbelt sandbox, the agent
	// footer included, although this backend renders at the jail notch (render.Jail).
	//
	// The launcher's version, resolved as the container arm resolves it (version.Get over the
	// same repo root), so the in-sandbox banner reports it as a jail's does. Set LAST, after
	// env_sources and the caller's own env: whether this process is a jail is the launcher's
	// fact, and a composed layer that emptied it would turn every in-jail refusal off.
	//
	// It crosses in the session env file, so it reaches the provisioning stage and the agent.
	// The bootstrap reads that file too, but into its generator Env alone (entrypoint's
	// hydrate_session_env step), never into its process environment: config.InJail reads the
	// process, so it stays false there and the bootstrap's children inherit nothing. What
	// setting it changes on this backend is audited in docs/reference/agent-footer.md, "What macos-user's marker moves".
	env.Set("YOLO_VERSION", version.Get(opts.RepoRoot))
	// AND THE JAIL'S OWN WORKSPACE beside it, for the same reason and in the same position: a
	// container jail's own workspace is its bind root, /workspace, while this backend's is the
	// host path, so the `yolo` the agent runs here learns it from YOLO_WORKSPACE
	// (config.IsJailOwnWorkspace, which reads it, as the entrypoint's Env does). Without it every
	// in-sandbox question "is this my own workspace?" compared against /workspace and answered no.
	// The launcher's fact too, so no composed layer can point it elsewhere.
	env.Set("YOLO_WORKSPACE", resolvePathAbs(opts.Workspace))
	if opts.TraceContext != "" {
		if _, ok := jailtrace.TraceID(opts.TraceContext); ok {
			env.Set(jailtrace.Env, opts.TraceContext)
		}
	}
	selfExe := ""
	if deps.SelfExe != nil {
		selfExe = deps.SelfExe()
	}
	// A dry run materializes nothing, so a launch with no resolvable pin still prints its plan,
	// naming the source as unresolved; a live launch keeps the invariant and refuses.
	if selfExe == "" && opts.DryRun {
		selfExe = DryRunUnpinnedSource
	}
	endDisclosures()
	endNodeFloor := planPhase(deps.Perf, "node_floor")
	// AR-L3 (docs/reference/agent-program-runtimes.md): a Node floor the staged packs declare starts
	// the provisioning stage unless the host can show it met. Asked HERE, host-side, because the
	// plan builder below is pure and this backend has no mount namespace: the package-floor
	// nodes the sandbox's resolution reads first are the same files on the sandbox's PATH that
	// this process can read now. A dry run asks too, against a PATH with no floor materialized,
	// so its plan shows the stage for any declared floor, which is the direction the rule fails.
	identity := opts.BundleIdentity
	if !validGuestBundleIdentity(identity) {
		root := opts.RepoRoot
		if opts.JailDaemons.GuestBinSource != "" {
			root = filepath.Dir(filepath.Dir(opts.JailDaemons.GuestBinSource))
		}
		identity = legacyGuestBundleIdentity(root)
	}
	opts.BundleIdentity = identity
	homes := opts.homes()
	home := homes.Home
	loginPath := sandboxPathForHomes(homes, sandboxPathPrefix(darwin),
		GuestSessionBinDir(opts.BundleIdentity, opts.SessionID, ""))
	var met func(string) bool
	if deps.NodeFloorMet != nil {
		met = func(floor string) bool { return deps.NodeFloorMet(floor, loginPath, home) }
	}
	floors := floorStageFor(opts.HostPackRoot, met)
	endNodeFloor()
	endProgramReadiness := planPhase(deps.Perf, "program_readiness")
	programs := programReadinessStageFor(opts.HostPackRoot, home, opts.Workspace,
		homes.Home, loginPath, config.MergeMiseTools(opts.Config), env)
	endProgramReadiness()
	endFastPath := planPhase(deps.Perf, "provision_fast_path")
	// THE NO-OP FAST PATH (provisionstate.go, MPP-D4): a stage the receipt proves has nothing to do
	// is skipped. Asked here, host-side, beside the other stage-admission checks the pure plan
	// builder cannot make; it fails closed on every doubt and on YOLO_LAUNCH_UPDATE=1.
	update := deps.Getenv != nil && deps.Getenv(paths.LaunchUpdateEnv) == "1"
	if v, ok := env.Get(paths.LaunchUpdateEnv); ok && asStr(v) == "1" {
		update = true
	}
	npmPrefix := ""
	if v, ok := env.Get("NPM_CONFIG_PREFIX"); ok {
		npmPrefix = asStr(v)
	}
	fastPath := provisionFastPathFor(provisionInputs{
		Workspace: opts.Workspace, PackRoot: opts.HostPackRoot, MiseTools: config.MergeMiseTools(opts.Config),
		NpmPrefix: npmPrefix, MiseDataDir: SandboxMiseData(homes.Machine), Home: home, PathIsDir: deps.PathIsDir,
	}, update, floors, programs)
	endFastPath()
	// THE STAGED OVERLAY'S CURRENCY, asked here for floorStageFor's reason: it reads the staging
	// root, and the plan builder below is pure. The plan keys the staged copy on the same
	// spelling (cnameFor of the resolved workspace).
	endHomeOverlay := planPhase(deps.Perf, "home_overlay")
	cname := cnameFor(resolvePathAbs(opts.Workspace), opts.Setup.Name)
	overlay := opts.HostHomeOverlay
	overlay.StagedCurrent = homeOverlayStagedCurrent(overlay.Tree, cname, "")
	endHomeOverlay()
	endPackTrees := planPhase(deps.Perf, "pack_trees")
	packTreeCurrent := packTreeStagedCurrent(opts.HostPackRoot, cname, "")
	endPackTrees()
	endTmpdir := planPhase(deps.Perf, "darwin_user_tmpdir")
	darwinTmp := deps.darwinUserTempDir(opts.Mode)
	endTmpdir()
	endAssemble := planPhase(deps.Perf, "assemble")
	defer endAssemble()
	return BuildRunPlanWithStages(opts.Workspace, opts.Config, opts.Agents, opts.AgentArgv,
		selfExe, opts.HostPackRoot, overlay, opts.HostCtx, env, darwin,
		opts.BlockedTools, opts.JailDaemons, floors, programs,
		PlanSession{ID: opts.SessionID, FastPath: fastPath, LaunchID: opts.LaunchID, KeeperOwnedLiveDirs: opts.KeeperOwnedLiveDirs, Setup: opts.Setup.Name, BundleIdentity: opts.BundleIdentity, CATrust: opts.CATrust,
			Fonts: opts.Fonts, Mode: opts.Mode, Unconfined: opts.Unconfined, PackTreeStagedCurrent: packTreeCurrent, HostHome: opts.HostHome, HostUser: opts.HostUser,
			DarwinUserTempDir: darwinTmp, SharedTmp: opts.SharedTmp, ProgramsAutoprune: opts.ProgramsAutoprune,
			SharedArtifactReads:   opts.SharedArtifactReads,
			PodmanWorkloadsSocket: opts.HostCtx.PodmanWorkloads.Socket,
			PodmanBinDir:          podmanBinDir(opts.HostCtx.PodmanWorkloads)})
}

// planPhase opens macos_user.build_plan.<name> on log and returns the func that ends it. A nil
// collector records nothing, and so does the returned func.
func planPhase(log *perf.Log, name string) func() {
	return log.Span("macos_user.build_plan." + name).End
}

// programReadinessStageFor is JR-D2's host-side stage-admission check. The same staged pack
// root, effective launcher environment, login PATH and mise declaration reach the bootstrap; no
// configured host credential or unrelated environment variable is copied into the probe. The
// incoming workspace's physical home sidecar is passed explicitly so a prior account-home link
// cannot make a cold workspace appear ready.
func programReadinessStageFor(packRoot, home, workspace, workspaceHome, loginPath string,
	miseTools *jsonx.OrderedMap, sandboxEnv *jsonx.OrderedMap) ProgramReadinessStage {
	if value, ok := sandboxEnv.Get(paths.NoProgramReadinessEnv); ok && asStr(value) != "" {
		return ProgramReadinessStage{Disabled: true}
	}
	if packRoot == "" {
		return ProgramReadinessStage{}
	}
	miseJSON := jsonx.MustDumpsCompact(orderedMapToAny(miseTools))
	vars := map[string]string{
		"YOLO_PACK_ROOT":              packRoot,
		"YOLO_MISE_TOOLS":             miseJSON,
		entrypoint.DarwinLoginPathEnv: loginPath,
	}
	if value, ok := sandboxEnv.Get("NPM_CONFIG_PREFIX"); ok {
		vars["NPM_CONFIG_PREFIX"] = asStr(value)
	}
	probes, err := entrypoint.ProgramReadinessProbes(vars, home, workspace, workspaceHome)
	if err != nil {
		return ProgramReadinessStage{Unknown: err.Error()}
	}
	var missing []string
	for _, p := range probes {
		if !p.Present {
			missing = append(missing, p.Who)
		}
	}
	return ProgramReadinessStage{Missing: missing, Probes: probes}
}

// printCacheRelocations is the cache relocations' disclosure: one line per relocation, the link
// and its target, and the one caveat a reader needs to trust it — only what a tool keeps under
// ~/.cache moves. Nothing with no relocation.
func printCacheRelocations(out printer, relocs []CacheRelocation) {
	for _, r := range relocs {
		line := "[bold]Cache relocation:[/bold] ~/.cache/" + r.Subdir + " → " + r.Target
		if r.Target != r.NamedTarget() {
			line += " (" + r.NamedTarget() + ")"
		}
		line += ", a link in the sandbox home. The sandbox reads and writes that folder"
		switch {
		case r.Created && r.GrantFailure != "":
			line += ", which yolo created now and could not add the sandbox account's access " +
				"entries to (" + r.GrantFailure + ")"
		case r.Created:
			line += ", which yolo created now and opened to the sandbox account"
		}
		out.print(line + ".")
	}
	if len(relocs) > 0 {
		out.print("[dim]  Only ~/.cache moves: a macOS tool that caches under ~/Library/Caches " +
			"(Go's build cache, and likely pip and playwright) keeps its cache in the sandbox " +
			"home.[/dim]")
	}
}

// uvProjectEnvironment is where a sandbox `uv` keeps a project's venv, relative to the project
// root (buildPlan says why), and uvProjectEnvironmentVar the variable uv reads it from.
const (
	uvProjectEnvironmentVar = "UV_PROJECT_ENVIRONMENT"
	uvProjectEnvironment    = ".venv-macos-user"
)

// perSideManifests are the files whose presence says a workspace USES a default per-side path
// before the directory exists: a Node project's package.json makes a node_modules, a Python
// project's manifest a .venv. A default the workspace neither has nor would make is not named,
// so a workspace that is neither hears nothing (the OQ-BP-3 rule: a warning about something
// the user never had is the one they learn to skip).
var perSideManifests = map[string][]string{
	"node_modules": {"package.json"},
	".venv":        {"pyproject.toml", "requirements.txt", "Pipfile"},
}

// perSideSharedPaths is the per-side set this launch shares with the host, in the order the
// disclosure names it: each default (perside.DefaultRels) that exists in the workspace or whose
// manifest does — the venv path a mise config declares always does, that config being its
// manifest — then every user per_side_paths entry, as written and whether or not it exists.
// python reports whether a Python venv is among them, which is what the uv clause is about.
func perSideSharedPaths(workspace string, cfg *jsonx.OrderedMap) (shared []string, python bool) {
	seen := map[string]bool{}
	add := func(rel string) {
		if !seen[rel] {
			seen[rel] = true
			shared = append(shared, rel)
		}
	}
	exists := func(rel string) bool {
		_, err := os.Lstat(filepath.Join(workspace, rel))
		return err == nil
	}
	miseVenv, miseDeclared := perside.MiseConfigVenvPathFromDir(workspace)
	for _, rel := range perside.DefaultRels(workspace) {
		used := exists(rel) || (miseDeclared && rel == miseVenv)
		for _, m := range perSideManifests[rel] {
			used = used || exists(m)
		}
		if used {
			add(rel)
			python = python || rel == ".venv" || (miseDeclared && rel == miseVenv)
		}
	}
	for _, rel := range perside.UserRels(cfg) {
		add(rel)
	}
	return shared, python
}

// printPerSideDisclosure prints the per-side line, or nothing when the launch shares none of
// the set (buildPlan says why it exists). env is the layered launch env, so the uv clause names
// the redirect that won.
func printPerSideDisclosure(out printer, workspace string, cfg *jsonx.OrderedMap, env *jsonx.OrderedMap) {
	shared, python := perSideSharedPaths(workspace, cfg)
	if len(shared) == 0 {
		return
	}
	// The headline and body are the setup census's notice for per_side_paths on this backend
	// (internal/setupcensus, OQ-BP-1: "the macos-user notice block reads it"); the uv clause and
	// the step after it are this function's, since they read the launch env.
	msg := setupcensus.Warning(setupcensus.MacosUser, "per_side_paths").Line(strings.Join(shared, ", "))
	if python {
		uv := ""
		if v, ok := env.Get(uvProjectEnvironmentVar); ok {
			uv = asStr(v)
		}
		if uv == uvProjectEnvironment {
			msg += " uv is redirected to " + uvProjectEnvironment + " (" + uvProjectEnvironmentVar + ")"
		} else {
			msg += " uv uses " + uvProjectEnvironmentVar + "=" + uv + ", which your own environment set"
		}
		msg += "; `python -m venv`, poetry, pipenv and mise's `_.python.venv` still use the shared path."
	}
	out.print(msg + " Where the two sides must not share them, use a container setup " +
		containerStep() + ", which shadows each per side.")
}

// containerStep is the next step every message here offers when a container would shadow, mount
// or build what this backend cannot: both container setups, spelled for where the launch was typed
// (setup.ContainerStep; `YOLO_SETUP=` inside a launched session, `--setup` outside one).
func containerStep() string { return setup.ContainerStep(config.InJail()) }

// appleContainerStep is the Apple Container setup alone, spelled as containerStep spells it: the
// step for packages that need a Linux build.
func appleContainerStep() string { return setup.Choose("apple-container-self", config.InJail()) }

// printResourceDispositions says, at launch and in a dry run, what this backend does with each
// declared `resources` key: the cooperative cpus defaults with the values that won (env is the
// layered launch env) and the cap at host's CPU count when it applied, the sampled memory
// guard and its holes, and the keys still read and ignored. A launch that declares none prints
// nothing. resources.io says nothing here: it is applied, and the launch speaks only if the
// set fails (RunMacosUser).
func printResourceDispositions(out printer, res, env *jsonx.OrderedMap, host int) {
	if n, ok := CooperativeCPUs(res); ok {
		pairs := make([]string, 0, len(CooperativeCPUVars))
		for _, k := range CooperativeCPUVars {
			v, _ := env.Get(k)
			pairs = append(pairs, k+"="+asStr(v))
		}
		capNote := ""
		if _, capped := cooperativeCPUCount(n, host); capped {
			capNote = fmt.Sprintf(" (capped at this Mac's %d CPUs, the count each one already "+
				"defaults to)", host)
		}
		out.printf("[yellow]resources.cpus (%d) is honored cooperatively on macos-user[/yellow] — "+
			"%s for the session%s; a program that ignores them is not limited.", n,
			strings.Join(pairs, ", "), capNote)
	}
	if g := SessionGuardFor(res); g.Enabled() {
		out.printf("[yellow]resources.memory (%s) is guarded by sampling on macos-user, not enforced "+
			"by the kernel[/yellow] — a process inside the sandbox sums the session's resident memory "+
			"every %s and stops the largest process when the total is over. The agent can kill that "+
			"process, and a process that leaves the session's process tree is not counted.",
			formatBytes(g.MemoryBytes), sessionGuardInterval)
	}
	// RLIMIT_NPROC, the one stand-in for pids_limit, is per-USER, so it would collide across
	// concurrent sessions on the shared _yolojail account (DP-D1): a cap a user believes in but
	// that does not hold is worse than a documented absence, so this warns.
	// The words are the setup census's notice for resources.pids_limit on this backend, the one
	// key no mechanism here acts on (internal/setupcensus); the keys are this launch's.
	if keys := unenforcedResourceKeys(res); len(keys) > 0 {
		out.print(setupcensus.Warning(setupcensus.MacosUser, "resources.pids_limit").Line(strings.Join(keys, ", ")))
	}
	if res != nil {
		if _, has := res.Get("cpu_priority"); has {
			out.print(setupcensus.Warning(setupcensus.MacosUser, "resources.cpu_priority").Line(""))
		}
	}
}

// RunMacosUser launches agent_argv in the dedicated-user + Seatbelt sandbox.
// Returns the agent exit code (or 1 on a precondition/setup failure). dry-run
// builds + prints the plan and RETURNS before the macOS/root gates (so it
// runs on Linux CI); 1. the cheap preconditions (LaunchPreconditions: macOS,
// not-root, sandbox-exec, the sandbox user and its home, the workspace off every
// home and shared) BEFORE the up-to-30-min nix build; 2. the plan is built AFTER
// the gates (it reads host git config); 3. install profile + stage
// entrypoint; 4. bootstrap; 5. launch.
func RunMacosUser(deps Deps, opts Options) int {
	out := printer{w: deps.Out, color: deps.Color}

	// ONE SPELLING OF THE WORKSPACE FOR THE WHOLE BACKEND. BuildRunPlan resolves it too, and
	// has to — it is called directly — but the checks in THIS function run before it and would
	// otherwise judge a different path than the plan they gate. The ACL probe below is the one
	// that matters: given a symlink it reports on the target while naming the link in its
	// remedy, which is the "a remedy that cannot reach the path it names" shape this backend has
	// already been bitten by twice. See BuildRunPlan for the measurement and for the policy
	// bypass the same resolution closes.
	opts.Workspace = resolvePathAbs(opts.Workspace)
	identity, identityErr := GuestBundleIdentity(opts.RepoRoot)
	if identityErr != nil {
		out.print("[bold red]Refusing the macos-user launch:[/bold red] " + identityErr.Error() +
			". Rebuild the matched bundle with `just build-dev-bundle` and invoke its printed launcher by path, or run `just install`.")
		return 1
	}
	opts.BundleIdentity = identity

	// Every launch path starts with the same setup and fields disclosure. This native arm has
	// no container runtime banner, so it uses the resolved setup passed by the gate.
	if opts.Setup.Name != "" {
		out.print(setup.LaunchDisclosure(opts.Setup, "host", opts.SetupSource))
	}

	// THE RUN-AS-YOU MODE IS SAID, every launch and every dry run, before anything else is asked:
	// the agent is you, so what keeps your files from it is the profile alone (OQ-RO3: a
	// disclosure is never suppressible).
	if opts.Mode == ModeSelf {
		out.print(SelfModeDisclosure)
	}

	// 0. Dry-run: build the plan, print it + invariants, execute nothing. Pure
	// (darwin=nil → no nix build), so CI and a Mac agent can both inspect it.
	// The plan (and the env-source warnings intermixed with it) stays plain text,
	// so force color OFF for the whole dry-run render — only interactive live
	// chatter gains color. No golden pins these bytes; this and PrintPlan's
	// forced-off printer are the whole guard.
	if opts.DryRun {
		plainDeps := deps
		plainDeps.Color = false
		// A plan render builds nothing, so the guest-helper source is named at the selected
		// bundle's prebuilt spelling. A live launch resolves that complete set before the plan;
		// either way, BuildRunPlan stages yolo and every selected helper into this session's child.
		if daemons, clients := guestBinariesWanted(opts); (len(daemons) > 0 || len(clients) > 0) &&
			opts.JailDaemons.GuestBinSource == "" {
			opts.JailDaemons.GuestBinSource = PrebuiltGuestBinDir(opts.RepoRoot)
		}
		// A dry run times nothing (TestADryRunRecordsNoSpan): the plan builder's phase spans go off.
		plainDeps.Perf = nil
		plan := buildPlan(plainDeps, opts, nil)
		problems := PlanInvariants(plan)
		PrintPlan(deps.Out, plan, problems)
		if len(problems) > 0 {
			return 1
		}
		return 0
	}

	// THIS SESSION'S ID (sessionfiles.go), minted only now: a dry run writes nothing, so it plans
	// with SessionPlaceholder, and every file a launch writes beside the env file is named by it.
	opts.SessionID = newSessionID()

	// THE STEPS ARE SPANNED (docs/reference/perf-logging.md, the macos-user family) on the run
	// pipeline's collector, one after another: each begin ends the step before it, and the defer
	// ends the one a refusal returned from, so no span is left open in the host perf log.
	steps := &launchSteps{log: deps.Perf}
	defer steps.end()

	// THE LAUNCH'S PRECONDITIONS (preconditions.go): the machine and workspace conditions it
	// refuses without — cheap, and asked BEFORE the up-to-30-minute nix build, in the order
	// that list gives. The order is load-bearing (the in-home rule before the ACL probe), and
	// `yolo check` reports from the same list. The first one that does not hold refuses the
	// launch with its own message; nothing after it is asked.
	steps.begin("preconditions")
	if opts.Mode == ModeSelf {
		// THE RUN-AS-YOU MODE asks the machine's and the staging root's alone, and makes an absent
		// staging root itself (unmetSelfModePrecondition): no account, admin setup, access grants
		// or projects folder (design §7).
		if refusal, unmet := unmetSelfModePrecondition(deps, out, opts.Workspace); unmet {
			out.print(refusal)
			return 1
		}
	} else if c, unmet := unmetLaunchPreconditionFor(deps.launchProbes(), opts.Workspace, opts.Unconfined); unmet {
		out.print(c.Refusal(opts.Workspace))
		return 1
	}

	// NO HOLD ON ANY HOME (MMP-D25): each workspace's HOME is its own home in both modes, so
	// two workspaces launch at once with no HOME in common to hold.

	// THE DAC PREFLIGHT for every context mount this launch delivers (ctxlinks.go;
	// docs/reference/context-mounts.md#the-dac-preflight-and-siting), asked here, BEFORE the nix build, for the reason the
	// preconditions above are: it is cheap, it is a fact about this machine, and a refusal after
	// a half-hour build is the worst place to learn it. The same probes the plan carries
	// (BuildRunPlan → ContextPreflight over the same links), which PlanInvariants checks. Its
	// probes run as _yolojail through the setup's rule, and a Ctrl-C that ends one ends it with the
	// signal's status, not a refusal.

	steps.begin("context_preflight")
	kept, ok := runContextPreflight(deps, out, opts.runAs(), opts.HostCtx.Links, containerStep())
	if !ok {
		return deps.endingOr(1)
	}
	opts.HostCtx.Links = kept
	// AND EVERY CACHE RELOCATION'S TARGET, the same DAC questions as a read-write context source
	// (CacheRelocationPreflight), asked here for the same reasons. The write under the session's
	// own profile needs the profile installed, so it waits for that step (relocation_probe).
	if !runCacheRelocationProbes(deps, out, CacheRelocationPreflight(opts.runAs(), opts.HostCtx.Relocations),
		containerStep()) {
		return deps.endingOr(1)
	}

	// Materialize the native tool closure for THIS Mac's arch (the acceptance
	// bar): the FLOOR plus `packages:`. Runs nix on the HOST user before any
	// sandbox; on failure abort.
	//
	// UNCONDITIONAL SINCE THE FLOOR LANDED, and the change is not a refactor.
	// Until 2026-09-12 this was `if len(pkgs) > 0`, which was right when the
	// closure held nothing but what the user declared: an empty `packages:` meant
	// an empty profile, so there was nothing to build and nothing to put on PATH.
	// The floor makes an empty `packages:` the COMMON case that most needs the
	// build — a launch that skipped it is exactly the jail with no mise, no node
	// and no git that docs/reference/macos-user-provisioning.md's floor is about.
	//
	// The cost is real and is the one OQ-P1 accepted: every macos-user launch now
	// needs a repo root and a nix that can evaluate this flake, where a bare
	// `yolo -- bash` with no config previously needed neither. run.Run's gate
	// moved with it, so the refusal still lands host-side with an actionable
	// message rather than three layers down in nix.
	//
	// A SIGNAL SENT TO YOLO ALONE WHILE IT RUNS NIX HERE STOPS THAT NIX (internal/nixchildren):
	// this build and the guest-binaries build below. On a launch, the run pipeline's signal arm
	// (Deps.Ending) does that: it stops the nix and ends the launch at the next step boundary,
	// so every teardown below runs. A caller with no arm gets the stop it always had here —
	// nixchildren.StopOnSignal, which ends the process 128+N once the nix has stopped, removed
	// once the two builds are done (disarmNix below). Never both: two handlers acting on one
	// signal, one of them exiting the process, would skip the arm's teardown.
	disarmNix := func() {}
	if deps.Ending == nil {
		disarmNix = nixchildren.StopOnSignal()
	}
	defer disarmNix()
	var darwin *Darwin
	pkgs := config.EffectivePackages(opts.Config, config.PlatformDarwin)
	// The nix build runs from the repo ROOT (the flake dir).
	//
	// A flake eval (the skip list) and a build of the whole floor: seconds warm,
	// up to half an hour cold, and the eval prints nothing while it runs — so the
	// step has a progress line.
	steps.begin("materialize")
	build := deps.Progress.Start(deps.Out, "Building the sandbox's tools with nix")
	d, ok, err := deps.MaterializeDarwin(opts.RepoRoot, pkgs, build)
	if ok {
		build.Set("")
		build.Done("done")
	} else {
		build.Done("failed")
	}
	// A BUILD THE SIGNAL STOPPED is not a failed one: the launch ends with the signal's status,
	// and says nothing of fixing a package (every step boundary below asks the same).
	if rc, ending := deps.ending(); ending {
		return rc
	}
	if !ok {
		out.printf("[bold red]Could not materialize packages natively:[/bold red] %s\n"+
			"[dim]Fix the package, or use the Apple Container setup "+
			"(%s), which builds them in a Linux VM.[/dim]", errStr(err),
			appleContainerStep())
		return 1
	}
	darwin = d
	// A SUCCESSFUL BUILD THAT CONTRIBUTES NO bin DIR IS ALSO FATAL, and it became
	// possible only when the floor made the closure unconditional. Before that an
	// empty profile was the honest answer to an empty `packages:`; now it means the
	// build returned something nothing could derive a PATH entry from, and
	// launching on it produces a sandbox with no mise, no node and no git — the
	// state this whole change exists to end, reached through a success path.
	//
	// PlanInvariants carries the same rule for the non-nil case. This one covers
	// the nil, which no invariant can see: a nil *Darwin reads as "not
	// materialized" and every store-bin loop over it is vacuously true.
	if darwin == nil || len(darwin.PathPrefix) == 0 {
		out.print("[bold red]The native package build reported success but produced no " +
			"tool directory.[/bold red]\n" +
			"Every macos-user launch builds a FLOOR — mise, node, git, ripgrep and the " +
			"rest of\nwhat the container image bakes — so an empty result is not a " +
			"launchable sandbox.\n\n" +
			"[dim]This is a yolo bug rather than a config error; `yolo run --dry-run` " +
			"prints the plan.[/dim]")
		return 1
	}
	// A DECLARED PACKAGE THAT DID NOT BUILD IS FATAL (A2 piece 1, shipped
	// 2026-09-04 — the ruling was made 2026-07-23 and the tree warn-and-skipped
	// for a year).
	//
	// The old behaviour printed the skipped names and launched anyway, which
	// masks the two cases that matter and are indistinguishable from the
	// message: a TYPO ("ripgrpe" is not an attr, so it is "skipped"), and a
	// package that genuinely has no darwin build. Either way the user asked for
	// a tool, the jail started without it, and the failure surfaced later as a
	// command that mysteriously does not exist.
	//
	// The eval still does NOT abort — the flake filters via
	// yoloUnavailablePackages and builds only the available set, which was the
	// original in-code objection to erroring. The error is raised HERE, host-side,
	// AFTER the eval, from the returned skip list. That ordering is the whole
	// trick: nix stays green, the CLI decides.
	//
	// EXPECTED-ABSENT entries are already gone: EffectivePackages dropped every
	// `platforms` entry excluding darwin before the build, so nix never saw them
	// and they cannot appear here. What remains is, by construction, a package the
	// user declared for THIS platform and did not get. PackagesExcludedOn supplies
	// the names only to explain the escape hatch in the message.
	if darwin != nil && len(darwin.Skipped) > 0 {
		sys := darwinSystemLabel(darwin)
		msg := "[bold red]These packages have no " + sys + " build:[/bold red] " +
			strings.Join(darwin.Skipped, ", ") + "\n\n" +
			"The jail did not start, because a package you declared would have been " +
			"silently missing inside it.\nThree ways forward:\n" +
			"  • a TYPO is the most common cause — an unknown attribute name is " +
			"indistinguishable from\n    a package with no build for this platform, " +
			"so check the spelling first;\n" +
			"  • mark it Linux-only and it becomes expected-absent here, still " +
			"installed in a container:\n" +
			"      " + LinuxOnlyPackageStep + "\n" +
			"  • or use the Apple Container setup (" + appleContainerStep() + "), which " +
			"builds them in a Linux VM."
		if excluded := config.PackagesExcludedOn(opts.Config, config.PlatformDarwin); len(excluded) > 0 {
			msg += "\n\n[dim]Already marked Linux-only and skipped without complaint: " +
				strings.Join(excluded, ", ") + ".[/dim]"
		}
		out.print(msg)
		return 1
	}

	// THE HOST'S nix CLIENT, for the sandbox (hostnix.go) — and SAID either way, because the
	// one backend that requires a host nix for every launch is the last place a user would
	// expect `nix: command not found`, and the reason it is absent is a fact about their host.
	steps.begin("host_nix")
	if deps.HostNix != nil {
		darwin.Nix = deps.HostNix()
		if darwin.Nix.BinDir != "" {
			out.printf("[dim]nix: the host's client (%s) is on the sandbox PATH, as a daemon "+
				"client.[/dim]", darwin.Nix.BinDir)
		} else {
			out.printf("[yellow]nix is not available inside the sandbox:[/yellow] %s.",
				darwin.Nix.Absent)
		}
	}

	// THE GUEST BINARIES (OQ-DP8), resolved only when there is a daemon to run or a guest
	// client's endpoint to use (guestBinariesWanted), and FATAL when they cannot be: the launch
	// has already told its agents these addresses are served and these endpoints published, so
	// starting the agent without them hands it a pointer at a dead port, or an endpoint with no
	// client to dial it — the state steps 3 and 4 exist to end. The same rule as a container
	// launch that cannot build its prefix.
	steps.begin("guest_binaries")
	if daemons, clients := guestBinariesWanted(opts); (len(daemons) > 0 || len(clients) > 0) &&
		opts.JailDaemons.GuestBinSource == "" {
		// No resolver is a yolo bug (macosLaunchDeps always wires one), so the refusal says so and
		// where to report it; both refusals then name the way past it that needs no fix: the
		// launch without what the guest set is for (guestWayPast).
		if deps.GuestBinaries == nil {
			out.print("[bold red]This build cannot stage the sandbox's in-jail binaries[/bold red] " +
				"(no guest-binary resolver is wired), and this launch needs them: " +
				guestNeedPhrase(daemons, clients) + ". That is a yolo bug; please report it at " +
				entrypoint.IssuesURL + "." + guestWayPast(daemons, clients))
			return 1
		}
		src, err := deps.GuestBinaries(opts.RepoRoot)
		if rc, ending := deps.ending(); ending {
			return rc
		}
		if err != nil {
			out.printf("[bold red]Could not provide the sandbox's in-jail binaries:[/bold red] %s\n"+
				"[dim]This launch needs them because %s, inside the sandbox, and there is no "+
				"copy to stage.%s[/dim]", errStr(err), guestNeedPhrase(daemons, clients),
				guestWayPast(daemons, clients))
			return 1
		}
		opts.JailDaemons.GuestBinSource = src
	}
	// The host nix builds are done: the signal arm goes before anything else runs.
	disarmNix()

	// THE SANDBOX'S TLS TRUST (cabundle.go): the tool profile's public roots, plus each CA in this
	// Mac's System keychain that macOS trusts for TLS. A read of the host, so here and not in the
	// pure plan builder, after the build that produced the profile; disclosed once the plan says
	// which variables it set.
	steps.begin("ca_trust")
	opts.CATrust = ComposeCATrust(deps, darwin)
	// AND ITS FONTS (fontsconf.go): the Mac's font folders, and yours in the run-as-you mode or,
	// under share_host_fonts, a refreshed copy of them for the separate account (fontcopy.go).
	opts.Fonts = ComposeFonts(deps, darwin, opts.HostHome, opts.Mode == ModeSelf, opts.ShareHostFonts)
	opts.CATrust.SeparateAccount = opts.Mode != ModeSelf

	steps.begin("build_plan")
	plan := buildPlan(deps, opts, darwin)
	problems := PlanInvariants(plan)
	if len(problems) > 0 {
		out.print("[bold red]macos-user run plan is not viable:[/bold red]")
		for _, p := range problems {
			out.printf("  ✗ %s", p)
		}
		out.print("\n[dim]Run `yolo run --dry-run` to inspect the full plan.[/dim]")
		return 1
	}
	// A DISCLOSURE, every launch: which certificate authorities the sandbox trusts, and which
	// variables say so.
	printCATrust(noticePrinter(deps), plan.CATrust, plan.EnvFileContent, plan.CABundleFile, plan.CAExtrasFile, plan.CAFollows)
	// And the fonts it lists, with your font folder named whenever share_host_fonts shares it.
	printFonts(out, plan.Fonts, plan.FontsConfFile, paths.UserConfigPath())
	// AND THAT YOUR WHOLE LOOPBACK IS OPEN TO IT (OQ-MM7, MMP-D14), whenever the deny-by-default
	// profile runs: every service of yours listening there is reachable.
	if line := loopbackDisclosure(plan); line != "" {
		out.print(line)
	}
	// AND THE SHARED /tmp WHEN THE USER'S HATCH OPENED IT (OQ-MM8, MMP-D18).
	if line := sharedTmpDisclosure(plan); line != "" {
		out.print(line)
	}

	// THE DISK I/O POLICY (docs/reference/io-priority.md §5.5, IO-D7), set on THIS process before
	// anything that does the session's I/O starts: the stage copies, the bootstrap, the
	// provisioning stage, the jail daemons and the agent all descend from it, and a process
	// policy is inherited across fork and exec — measured through sudo, env -i and sandbox-exec
	// (GitHub Actions run 37121866798, IOPOL VERDICT: SURVIVES). After the plan is known viable,
	// so a refused launch never ran under a policy it did not use. Never fatal (IO-D4).
	applyDiskIOPolicy(deps, out, plan.IOPriority)

	// THE PER-WORKSPACE LAUNCH LOCK, held across the three privileged steps below and
	// released before the agent — never across the agent itself, which would make a
	// second terminal in the same workspace block until the first session ended, a
	// serialisation no backend has.
	//
	// Taken HERE, above the first side effect, and not merely around the stage: the
	// bootstrap generates the very script the stage execs, into the same per-workspace
	// sidecar, so a second launch bootstrapping between our bootstrap and our stage would
	// have us exec its script. The window the lock has to cover is bootstrap-through-stage
	// or it covers the wrong half.
	//
	// ON A LAUNCH THE LOCK IS ALREADY HELD by the time this runs: the run pipeline takes it
	// before it writes the per-workspace skills and briefing staging (run.holdLaunchLock),
	// because the home-overlay and context trees this backend copies below are built from
	// that staging, and a second launch rewriting it in between would hand this session the
	// other launch's content. The pack tree is not in that window: each launch stages its own
	// (docs/reference/pack-system.md#oq-pk2), so the copy below reads a tree no other launch
	// writes. The seam then hands back THAT hold (run.AcquireWorkspaceLockFor), so the release
	// below is what ends the launch's whole window, before the agent as always.
	steps.begin("workspace_lock")
	release := func() {}
	if deps.LockWorkspace != nil {
		if r := deps.LockWorkspace(opts.Workspace, plan.Cname); r != nil {
			release = r
		}
	}
	defer release()

	out.print("[dim]Setting up the sandbox (Seatbelt profile + bootstrap).[/dim]")
	// A DISCLOSURE, every launch (docs/research/agent-safehouse.md §8.3): the Seatbelt profile
	// IS this backend's trust boundary, so a launch names it, and prints it whole under
	// --verbose (docs/reference/report-tiers.md, tier 4: never suppressed).
	out.print(seatbeltDisclosure(plan, deps.Getenv != nil && deps.Getenv(paths.VerboseEnv) != ""))

	// 1.5 THIS SESSION'S LIVENESS RECORD, THEN THE SWEEP (sessionfiles.go), before the first
	// per-launch write. The record is held until this function returns and ended LAST, after
	// every one of this session's files, so a sweeper never finds it free while a file it names
	// is still in use. Every removal below goes through the teardown, which unlinks the record
	// only when each one succeeded: one that failed keeps it, free, for the next launch's sweep,
	// and warns with the command. The sweep removes what sessions that ended without their
	// teardown left in the state dir, every workspace's that this macOS user launched (the
	// records are in this user's own state dir), and keeps everything it cannot prove ended. Every
	// removal runs as the host user, which owns the staging root, so none can prompt.
	steps.begin("session_sweep")
	sessionKey := SessionKey(plan.Cname, plan.SessionID)
	ownedLaunchID := ""
	if !opts.KeeperOwnedLiveDirs {
		ownedLaunchID = opts.LaunchID
	}
	record := openSessionRecordOrWarn(deps, out, sessionKey, ownedLaunchID)
	teardown := &sessionTeardown{deps: deps}
	defer teardown.finish(out, record, sessionKey, plan.StagedDir)
	defer teardown.remove(plan.SessionGuestBinRemoveCommands)
	defer teardown.remove(plan.LiveDirsRemoveCommands)
	if deps.SessionRecordDir != nil {
		sweepGoneSessions(deps, out, deps.SessionRecordDir())
	}

	// 2. Write the Seatbelt profile (0444, the host user's) + stage entrypoint. Its removal is
	// deferred FIRST, so it runs whether the write succeeded or failed half-way: no launch
	// used to remove its profile, and every one left a file behind.
	if !plan.Unconfined && plan.ProfilePath != "" {
		defer func() { teardown.remove(plan.ProfileRemoveCommands) }()
		steps.begin("install_profile")
		if !deps.WriteHostFile(plan.ProfilePath, plan.Seatbelt, 0o444) {
			if rc, ending := deps.ending(); ending {
				return rc
			}
			out.printf("[bold red]Could not write Seatbelt profile %s", plan.ProfilePath)
			return 1
		}
		if plan.WorktreeGitRefusal != "" {
			out.print("[yellow]" + richtext.Escape(plan.WorktreeGitRefusal) + "[/yellow]")
		} else if plan.WorktreeGitDir != "" {
			out.print("[dim]git worktree: granted Seatbelt read-write access to common .git directory " +
				richtext.Escape(plan.WorktreeGitDir) + "[/dim]")
		}
	}
	// 2.1 ONE REAL WRITE PER CACHE RELOCATION, under the profile just installed
	// (CacheRelocationWriteProbe): what the DAC preflight cannot ask — whether the profile's allow
	// and the volume under the target let a write through — asked now, before anything is staged
	// for a session that could not use its cache. FATAL, as the preflight is: a relocated cache
	// the sandbox cannot write fails at the agent's first download otherwise.
	// A step of its own only on a launch that relocates something, so every other launch's spans
	// are the ones they always were.
	if len(plan.CacheRelocationProbes) > 0 {
		steps.begin("relocation_probe")
		if !runCacheRelocationProbes(deps, out, plan.CacheRelocationProbes, containerStep()) {
			return deps.endingOr(1)
		}
	}
	steps.begin("stage")
	// THE GUEST PACK TREE (packtreeproof.go): claimed before anything reserves it, ours at its
	// successful exclusive mkdir, and removed on every return once nothing this launch started
	// may still read it. Bootstrap is its first guest consumer.
	claimSpan := deps.Perf.Span("macos_user.stage.claim_pack_tree")
	packTree := beginPackTree(deps, out, plan.PackRoot, plan.RunAs.Mode)
	packTree.cached = cacheContentKeyedPackTrees && isContentKeyedPackTree(opts.HostPackRoot)
	claimSpan.End()
	defer func() {
		steps.end() // a refused stage's span ends before the release's
		sp := deps.Perf.Span("macos_user.release_pack_tree")
		finishPackTree(deps, out, packTree)
		sp.End()
	}()
	if rc, ok := runStageCommands(deps, out, opts, plan, packTree); !ok {
		return rc
	}
	// THE INSTALL-CAPTURE STORE'S ENTRIES (H4), after every stage command this launch cannot run
	// without, and best-effort where those are fatal (stageCaptures).
	capturesSpan := deps.Perf.Span("macos_user.stage.captures")
	captureRC, ending := stageCaptures(deps, out, plan)
	capturesSpan.End()
	if ending {
		return captureRC
	}

	// 2.5 THE SESSION ENV FILE — everything this launch composed, delivered as a host-owned
	// 0600 file the sandbox account may read, instead of as words on three command lines
	// (envfile.go). Before the bootstrap, because the bootstrap is the first thing that reads
	// it: its argv names the file (SandboxEnvFileEnv), and the MCP requires_env gate it renders
	// every agent config through asks what the file holds.
	//
	// SWEPT ON EVERY EXIT PATH FROM HERE, including the failures and a write that failed
	// half-way: the file holds this launch's credentials, and a launch that died at the
	// bootstrap has no more use for them than one whose agent exited. Best-effort — a session
	// must not be reported as failed because its env file could not be removed. A removal that
	// fails keeps the record, and one killed before this runs leaves it too, so either way the
	// next launch's sweep removes the file, which the record names it to.
	//
	// THE CA FILES go beside it, after it (cabundle.go), on the same terms and swept by the same
	// commands: the env file names them, so the sandbox reads neither before both are written.
	defer func() {
		steps.end() // a refused step's span ends before the teardown's
		sp := deps.Perf.Span("macos_user.remove_env_file")
		if deps.RemovePath != nil && len(plan.EnvFileRemoveCommands) > 0 && len(plan.SessionTmpRemoveCommands) > 0 {
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				teardown.remove(plan.EnvFileRemoveCommands)
			}()
			go func() {
				defer wg.Done()
				teardown.remove(plan.SessionTmpRemoveCommands)
			}()
			wg.Wait()
		} else {
			teardown.remove(plan.EnvFileRemoveCommands)
			// The session's own temp dir (MMP-D17) goes on the same terms: best-effort, every exit
			// path, and one a killed session leaves is macOS's to sweep from the user's temp dir.
			teardown.remove(plan.SessionTmpRemoveCommands)
		}
		sp.End()
	}()
	steps.begin("env_file")
	envSpan := deps.Perf.Span("macos_user.env_file.session_env")
	envOK := installSandboxEnvFile(deps, out, plan)
	envSpan.End()
	if !envOK {
		return deps.endingOr(1)
	}
	caSpan := deps.Perf.Span("macos_user.env_file.ca_trust_files")
	caOK := installCATrustFiles(deps, out, plan.caTrustFilePlans())
	caSpan.End()
	if !caOK {
		return deps.endingOr(1)
	}
	fontsSpan := deps.Perf.Span("macos_user.env_file.fonts_conf")
	fontsOK := installFontsFiles(deps, out, plan.fontsFilePlans())
	fontsSpan.End()
	if !fontsOK {
		return deps.endingOr(1)
	}

	// 3. Bootstrap the sandbox user's home via the staged-yolo self-exec; ABORT
	// on failure. The binary was staged (fresh inode) by the StageCommands above;
	// no bootstrap FILE to install — the sandbox runs `yolo internal
	// darwin-bootstrap` with the generator env baked onto the argv.
	//
	// The failure line names the boot log, HEDGED: the log is this launch's only when the
	// bootstrap got as far as opening it. A refusal before that (the workspace-scope check in
	// `yolo internal darwin-bootstrap`), a sudo or exec failure, or a linked `.yolo` the open
	// refuses all leave the PREVIOUS launch's log at the path, which may end "boot complete".
	// So the line says how to tell (the log's first line carries the time it started) and where
	// the output is otherwise.
	steps.begin("bootstrap")
	packTree.consumerDispatched = true
	bootPerf := clearBootPerf(deps, plan.Workspace)
	bootRC := deps.Run(plan.BootstrapArgv)
	recordBootPerf(deps, bootPerf)
	if rc, ending := deps.ending(); ending {
		return rc
	}
	if bootRC != 0 {
		out.print("[bold red]entrypoint bootstrap failed[/bold red] — the sandbox " +
			"user's shims/agent configs were not generated, so the agent " +
			"would not run correctly. Aborting. If it got as far as opening its log, its full " +
			"output and the reason it refused are in " + entrypoint.BootLogPath(plan.Workspace) +
			", whose first line carries the time it started; if that time is older than this " +
			"launch, it stopped before opening the log, and the lines above are all it printed.")
		return 1
	}

	// 3.5 THE PROVISIONING STAGE — the third privileged step, between the bootstrap and
	// the agent (docs/reference/macos-user-provisioning.md, "The stage"). Confined under the same
	// Seatbelt profile the agent gets, which step 2 already installed; empty when the
	// config declares no tools, and then this costs nothing at all.
	if plan.ProvisionSkipped {
		steps.beginWith("provision", perf.Attr{Key: "skipped", Value: "true"}, perf.Attr{Key: "reason", Value: "noop_fast_path"})
	} else {
		steps.begin("provision")
	}
	plan.provisionSpan = steps.open
	recordProvisionProbes(plan.provisionSpan, plan.ProvisionFast)
	provisioned := len(plan.ProvisionArgv) == 0 || runProvisionStage(deps, out, plan)
	// A SIGNAL DURING THE STAGE ENDS THE LAUNCH whatever the stage reported: a stage it cut short
	// may have written no marker, which runProvisionStage reads as "never ran" and launches
	// anyway, and a Ctrl-C that stopped the tool installs must never continue to the agent.
	if rc, ending := deps.ending(); ending {
		return rc
	}
	if !provisioned {
		return 1
	}

	// 3.6 THE JAIL DAEMONS (OQ-DP8/DP9, jaildaemon.go): the supervisor, confined, as the
	// sandbox account, started after the provisioning stage — it runs nothing the stage
	// installs, but a failed stage the human vetoed has already returned above — and before
	// the agent, so an address the launch composed is being bound by the time a client asks.
	// Stopped when the agent exits (LIFO: the supervisor first, then its env file swept).
	steps.begin("start_jail_daemons")
	if len(plan.JailDaemonArgv) > 0 {
		stop, ok := startJailDaemons(deps, out, plan, teardown)
		if !ok {
			return deps.endingOr(1)
		}
		defer func() {
			steps.end()
			sp := deps.Perf.Span("macos_user.stop_jail_daemons")
			stop()
			sp.End()
		}()
		if rc, ending := deps.ending(); ending {
			return rc
		}
	}

	// 3.7 THE HOST-SERVICE WITNESS (serviceprobe.go): every published endpoint the session env
	// carries, dialled from inside the sandbox as the agent's clients will dial it. After the
	// jail daemons, the last thing the launch starts, and before the agent, so a service the
	// sandbox cannot use refuses the launch as it would refuse a container's boot (OQ-R2,
	// OQ-R4) — the agent never starts holding an endpoint it cannot open. A refusal returns
	// through every deferred teardown above: the supervisor is stopped and the env files swept.
	steps.begin("service_probe")
	if len(plan.ProbeArgv) > 0 && runServiceProbe(deps, out, plan) == probeRefused {
		return deps.endingOr(1)
	}

	// 4. Launch the session — OUTSIDE the lock. Everything that writes the per-workspace tier
	// has happened; the agent's own writes are the same ones two sessions on one workspace
	// already share on every backend.
	release()
	// THE LAST BOUNDARY: a signal that has begun ending the launch never reaches the agent. The
	// arm's own runner refuses too (MacosUserArm.RunSession), for a signal landing after this.
	if rc, ending := deps.ending(); ending {
		return rc
	}
	// THE LAUNCH'S SESSION-LONG HOST LISTENERS (JailDaemons.OnLaunch: the port relays), opened
	// only now that nothing is left to refuse and no signal is ending the launch, and closed when
	// the command exits, first of everything deferred above.
	if opts.JailDaemons.OnLaunch != nil {
		if stop := opts.JailDaemons.OnLaunch(); stop != nil {
			defer stop()
		}
	}
	if opts.OnAgentStart != nil {
		opts.OnAgentStart()
	}
	steps.begin("agent")
	// THE STARTUP WINDOW ENDS HERE (TR-D10): written immediately before handing off to the sandboxed
	// agent command, so startup traces close at agent handoff rather than spanning the session.
	deps.Perf.Mark(sessionExecMark)
	rc := deps.RunWithProxy(plan.LaunchArgv)
	// Ended here, not by the defer, so the teardown's own spans come after the session's.
	steps.end()
	return rc
}

// loopbackDisclosure is the line a launch prints for the open loopback (OQ-MM7, ruled 2026-10-23;
// MMP-D14) when it runs the deny-by-default profile, the run-as-you mode's: every service of yours
// on loopback is reachable from the sandbox, which is access worth naming. "" otherwise.
func loopbackDisclosure(plan RunPlan) string {
	if plan.RunAs.Mode != ModeSelf {
		return ""
	}
	return "loopback: the sandbox reaches every port of your loopback, as a jail on the host " +
		"network would"
}

// seatbeltDisclosure is the line naming this session's Seatbelt profile: its path, whether it
// denies or allows by default, and its size; with verbose, the profile itself follows. The path
// is the file sandbox-exec reads for this session, removed when the session ends.
func seatbeltDisclosure(plan RunPlan, verbose bool) string {
	if plan.Unconfined {
		return "sandbox: host-yolo-account runs the agent as the yolo account with no Seatbelt"
	}
	posture := "allow-default with targeted denies"
	if strings.Contains(plan.Seatbelt, "(deny default)") {
		posture = "deny-default"
	}
	lines := strings.Count(strings.TrimRight(plan.Seatbelt, "\n"), "\n") + 1
	line := fmt.Sprintf("sandbox: Seatbelt profile %s (%s, %d lines) ", richtext.Escape(plan.ProfilePath), posture, lines)
	if !verbose {
		return line + "[dim](--verbose prints it in full)[/dim]"
	}
	return line + "[dim]follows:[/dim]\n" + richtext.Escape(strings.TrimRight(plan.Seatbelt, "\n"))
}

// sharedTmpDisclosure is the line a launch, in either mode, prints when the user's
// `macos_user_shared_tmp` hatch opened the shared /tmp (OQ-MM8, MMP-D18), "" otherwise.
func sharedTmpDisclosure(plan RunPlan) string {
	if !plan.SharedTmp {
		return ""
	}
	return "tmp: the shared /tmp is open to the sandbox, read and write, so it can read files your " +
		"other programs leave there [dim](macos_user_shared_tmp in your user config; to close /tmp " +
		"again, run `yolo config unset macos_user_shared_tmp --user`)[/dim]"
}

// darwinUserTempDir is the DARWIN_USER_TEMP_DIR of the user the sandbox runs as — yours in the
// run-as-you mode (Deps.DarwinUserTempDir), the account's in the account mode
// (Deps.AccountUserTempDir) — physical and with no trailing slash (a profile rule on the /var
// spelling matches nothing); "" when it cannot be read.
func (d Deps) darwinUserTempDir(mode Mode) string {
	ask := d.DarwinUserTempDir
	if mode != ModeSelf {
		ask = d.AccountUserTempDir
	}
	if ask == nil {
		return ""
	}
	p := strings.TrimRight(strings.TrimSpace(ask()), "/")
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	return physicalVarPath(resolvePathAbs(p))
}

// physicalVarPath is p with /var spelled /private/var: the account's temp dir sits under a parent
// you may not be able to search, so resolvePathAbs can hand back the /var spelling unresolved, and
// /var is a symlink to /private/var on every Mac.
func physicalVarPath(p string) string {
	if p == "/var" || strings.HasPrefix(p, "/var/") {
		return "/private" + p
	}
	return p
}

// ending is Deps.Ending, false when no arm is wired.
func (d Deps) ending() (int, bool) {
	if d.Ending == nil {
		return 0, false
	}
	return d.Ending()
}

// sayFailed prints msg, a step's failure, unless a signal is ending the launch. A step the signal
// cut short failed because the signal reached its child — a crossing the signal interrupted
// fails like any refusal — so its message would name a cause that is not the cause; the launch
// returns the signal's status instead (endingOr).
func (d Deps) sayFailed(out printer, msg string) {
	if _, ending := d.ending(); !ending {
		out.print(msg)
	}
}

// endingOr is the status a failed step returns: the signal's, when one is ending the launch (the
// step most likely failed because the signal reached its child), else rc.
func (d Deps) endingOr(rc int) int {
	if status, ending := d.ending(); ending {
		return status
	}
	return rc
}

// sessionExecMark is the mark that ends a launch's startup window
// (docs/design/startup-tracing.md, TR-D10).
const sessionExecMark = "session.exec"

// launchSteps spans RunMacosUser's steps one after another on the launch's collector, as
// `macos_user.<step>`: begin ends the open step and starts the next, end ends the open one. nil-safe
// on a nil collector, which records nothing.
type launchSteps struct {
	log  *perf.Log
	open *perf.Span
}

func (s *launchSteps) begin(step string) {
	s.beginWith(step)
}

// beginWith is begin with attributes on the step's start line.
func (s *launchSteps) beginWith(step string, attrs ...perf.Attr) {
	s.open.End()
	s.open = s.log.SpanWith("macos_user."+step, attrs...)
}

func (s *launchSteps) end() {
	s.open.End()
	s.open = nil
}

// runStageCommands runs plan.StageCommands in order, the stage's fatal half, spanning each run of
// one step (RunPlan.StageCommandSteps) as macos_user.stage.<step> and noting each command with
// its duration as macos_user.stage.command — a note, so the host perf log carries every command
// and the --timing table only the steps (docs/reference/perf-logging.md). The open span ends on
// every return. ok is false when the stage refused, with the status to return.
//
// A GRANT ANOTHER SESSION OF THE WORKSPACE MADE is not made again (Options.SkipGrant): the
// keeper's endpoint files are every session's (§9.9.5).
func runStageCommands(deps Deps, out printer, opts Options, plan RunPlan, packTree *packTreeUse) (int, bool) {
	var span *perf.Span
	open := ""
	defer func() { span.End() }()
	var granted []string
	for i, cmd := range plan.StageCommands {
		if plan.HomeOverlaySource != "" && i == plan.HomeOverlayCopyBeforeIndex {
			if step := plan.stageStep(i); step != open {
				span.End()
				span, open = deps.Perf.Span("macos_user.stage."+step), step
			}
			copyFn := deps.CopyTree
			if copyFn == nil {
				copyFn = copyTree
			}
			if err := copyFn(plan.HomeOverlaySource, plan.HomeOverlayStageDst); err != nil {
				span.End()
				if rc, ending := deps.ending(); ending {
					return rc, false
				}
				out.printf("[bold red]Could not stage home overlay (%v).[/bold red]", err)
				return 1, false
			}
		}
		if target, ok := grantTarget(cmd); ok {
			granted = append(granted, target)
			if opts.SkipGrant != nil && opts.SkipGrant(target) {
				continue
			}
		}
		if step := plan.stageStep(i); step != open {
			span.End()
			span, open = deps.Perf.Span("macos_user.stage."+step), step
		}
		if deps.runNoted("macos_user.stage.command", open, cmd) != 0 {
			span.End()
			if rc, ending := deps.ending(); ending {
				return rc, false
			}
			if isPackTreeReservationCommand(cmd, plan.PackRoot) {
				printPackTreeReservationFailure(deps, out, packTree)
			} else {
				out.printf("[bold red]Could not stage entrypoint (%s).[/bold red]", shquote.JoinDisplay(cmd))
			}
			return 1, false
		}
		if isPackTreeReservationCommand(cmd, plan.PackRoot) {
			packTree.owned = true
		}
	}
	span.End()
	if opts.OnStaged != nil {
		opts.OnStaged(granted)
	}
	return 0, true
}

// stageStep is the timing step of plan.StageCommands[i] (RunPlan.StageCommandSteps), or
// "commands" for a plan whose two lists disagree, which a hand-edited plan can.
func (plan RunPlan) stageStep(i int) string {
	if len(plan.StageCommandSteps) != len(plan.StageCommands) || plan.StageCommandSteps[i] == "" {
		return "commands"
	}
	return plan.StageCommandSteps[i]
}

// runNoted is Deps.Run that also notes the command on the launch's collector as name, with its
// step, its duration and its argv — composed only when the collector records, so an
// unrecorded launch pays one nil check per command.
func (d Deps) runNoted(name, step string, argv []string) int {
	if !d.Perf.Enabled() {
		return d.Run(argv)
	}
	start := time.Now()
	rc := d.Run(argv)
	cmd := shquote.JoinDisplay(argv)
	if len(cmd) > maxNotedArgv {
		cmd = cmd[:maxNotedArgv] + "…"
	}
	d.Perf.Note(name, fmt.Sprintf("%s %.3fs rc=%d %s", step, time.Since(start).Seconds(), rc, cmd))
	return rc
}

// maxNotedArgv bounds a noted command's argv in the perf log: an unseal script's text would
// otherwise fill a line.
const maxNotedArgv = 240

// stageCaptures runs plan.CaptureStageCommands (macosuser.go's StageCaptureCommands), BEST-EFFORT:
// the store only spares a program its vendor's download, and its launcher falls back to that
// download on any miss (internal/cli's capturematerialize.go), so a copy that fails costs that
// program the copy and nothing else — a full disk partway through a 1.2 GB plain copy, an I/O
// error, or the user's entry reaped by a concurrent `yolo prune --apply` after the host picked it.
// Before this, every one of them refused the launch with "Could not stage entrypoint", which is the
// capture made mandatory, a change install-capture.md's Blockers say nobody has ruled.
//
// One line per failure, after the command's own stderr: which program installs the ordinary way,
// and that the next launch tries again, which is the next step and needs nothing from the user.
// When one of the store's own commands fails (make it, open it, prune it), no entry is copied
// into a store that may not exist. A signal still ends the launch with its status, as at every
// stage command: true is returned with it.
func stageCaptures(deps Deps, out printer, plan RunPlan) (int, bool) {
	for _, cmd := range plan.CaptureStageCommands {
		if deps.Run(cmd) == 0 {
			continue
		}
		if rc, ending := deps.ending(); ending {
			return rc, true
		}
		c, ok := captureStagedBy(plan, cmd)
		if !ok {
			out.printf("[yellow]Warning: could not prepare the install-capture store at %s[/yellow] "+
				"(%s failed; its cause is above). [dim]Every program this launch would have "+
				"materialized from it installs the ordinary way this launch, from its vendor's "+
				"installer; the next launch tries again.[/dim]", plan.CapturesDir, commandName(cmd))
			return 0, false
		}
		out.printf("[yellow]Warning: could not copy the install capture of %s (%s) from %s[/yellow] "+
			"(its cause is above). [dim]%s installs the ordinary way this launch, from its vendor's "+
			"installer; the next launch tries the copy again.[/dim]", c.Bin, c.Key, c.Source, c.Bin)
	}
	return 0, false
}

// commandName is how a warning names cmd: a `/bin/sh -c <script> <$0> …` by its $0, which every
// root script here sets to say which one ran, and anything else by its program.
func commandName(cmd []string) string {
	if len(cmd) > 3 && cmd[1] == "-c" {
		return cmd[3]
	}
	if len(cmd) == 0 {
		return ""
	}
	return filepath.Base(cmd[0])
}

// captureStagedBy is the entry cmd copies, when it is one of plan's per-entry copies.
func captureStagedBy(plan RunPlan, cmd []string) (CaptureEntry, bool) {
	for _, c := range plan.Captures {
		want := stageCaptureArgv(plan.CapturesDir, c)
		if len(cmd) == len(want) && containsArgRun(cmd, want) {
			return c, true
		}
	}
	return CaptureEntry{}, false
}

// guestBinariesWanted is why this launch stages the guest set (jaildaemon.go): the daemons its
// payload names, and the guest clients whose endpoint the composed channel carries
// (GuestClientsIn over PackEnv and SandboxEnv, the two layers a host service's endpoint
// variable arrives in). Both empty, it stages none and resolves none. The plan builder asks the
// same question of the layered env, and PlanInvariants refuses a plan whose env carries a
// client's endpoint with no client staged (guestClientInvariants), which is what a launch that
// answered no here and yes there would build.
func guestBinariesWanted(opts Options) (daemons []string, clients []GuestClient) {
	return opts.JailDaemons.Names(), GuestClientsIn(opts.PackEnv, opts.SandboxEnv)
}

// guestNeedPhrase says what the guest set is for on this launch, for the refusal that cannot
// stage it: "the jail daemons this launch runs (x) are started by yolo-jaild", "the agent runs
// yolo-serial (the serial loophole's client)", or both.
func guestNeedPhrase(daemons []string, clients []GuestClient) string {
	var parts []string
	if len(daemons) > 0 {
		parts = append(parts, "the jail daemons this launch runs ("+strings.Join(daemons, ", ")+
			") are started by "+JaildName)
	}
	if len(clients) > 0 {
		parts = append(parts, "the agent runs "+guestClientPhrase(clients))
	}
	return strings.Join(parts, ", and ")
}

// guestWayPast is the refusals' way past a guest set that cannot be staged without fixing
// anything: launch without what it is for. A client's loophole is known (GuestClient.Loophole), so
// the command that deselects its pack is spelled in full; a daemon's name is a loophole's or a pack service's, which this
// package cannot tell apart, so it is named and not spelled.
func guestWayPast(daemons []string, clients []GuestClient) string {
	var parts []string
	for _, c := range clients {
		// Each guest client's loophole is the pack of the same name (packs/<loophole>), and a
		// loophole has no switch of its own: it runs whenever its pack is selected.
		parts = append(parts, "run `yolo pack remove "+c.Loophole+"` on the host to go without "+c.Binary)
	}
	if len(daemons) > 0 {
		parts = append(parts, "deselect the loophole or pack that runs "+strings.Join(daemons, ", "))
	}
	return " To launch without them for now: " + strings.Join(parts, "; ") + "."
}

// applyDiskIOPolicy sets a declared priority as this process's disk policy and reads it back.
// Silent when it holds; one warning naming resources.io when the set fails or the read-back
// disagrees, and the launch goes on at the default policy (IO-D4, IO-D9); a read-back that
// itself fails is one dim line, since the set before it succeeded. "normal" makes no call.
func applyDiskIOPolicy(deps Deps, out printer, p ioprio.Priority) {
	want, ok := p.DarwinPolicy()
	if !ok {
		return
	}
	key := `resources.io "` + string(p) + `"`
	fail := func(why string) {
		out.print("[yellow]Warning: " + key + " was not applied on macos-user[/yellow] — " + why +
			", so the session runs at the default disk I/O policy. Remove resources.io to " +
			"silence this.")
	}
	if deps.SetDiskIOPolicy == nil {
		fail("this build has no setiopolicy_np call wired")
		return
	}
	if err := deps.SetDiskIOPolicy(want); err != nil {
		fail("setiopolicy_np(" + ioprio.DarwinPolicyName(want) + ") failed: " + err.Error())
		return
	}
	if deps.DiskIOPolicy == nil {
		return
	}
	got, err := deps.DiskIOPolicy()
	switch {
	case err != nil:
		out.printf("[dim]%s: %s was set; reading it back failed (%v).[/dim]",
			key, ioprio.DarwinPolicyName(want), err)
	case got != want:
		fail("it was set to " + ioprio.DarwinPolicyName(want) + " and reads back as " +
			ioprio.DarwinPolicyName(got))
	}
}

// runContextPreflight asks the kernel, as the sandbox account, whether it can reach every
// context mount's source, and reports whether the launch should continue. Every link is asked
// in full rather than stopping at the first refusal, so one message names every source to move;
// a link's later probes are skipped once one fails, since its line is already written.
//
// No links asks nothing and prints nothing, which is every launch that declares no context mount.
// step is containerStep, the refusal's container-setup step.
//
// AN OPTIONAL LINK THE SANDBOX CANNOT REACH IS SKIPPED, not refused: one line, and it is absent
// from the links returned, which are the ones the plan stages and the profile opens
// (docs/reference/context-mounts.md#optional-mounts). The briefing was composed before this
// question could be asked, so it may still list the skipped path; the skip line is what says so.
func runContextPreflight(deps Deps, out printer, runAs RunAs, links []ContextLink, step string) ([]ContextLink, bool) {
	if len(links) == 0 {
		return links, true
	}
	out.printf("[dim]Checking that %s can reach %d context mount source(s).[/dim]",
		SandboxUser, len(links))

	var failed []ContextProbe
	refused := map[string]bool{}
	for _, p := range ContextPreflight(runAs, links) {
		// A signal ending the launch stops the probing: each probe is a crossing of its own.
		if _, ending := deps.ending(); ending {
			return nil, false
		}
		key := p.Link.Dest + "\x00" + p.Link.Source
		if refused[key] {
			continue
		}
		if deps.Run(p.Argv) != 0 {
			refused[key] = true
			if p.Link.Optional {
				out.print(config.OptionalMountSkipLine(p.Link.NamedSource(), p.Link.Dest,
					SandboxUser+" cannot "+p.Access+" it"))
				continue
			}
			failed = append(failed, p)
		}
	}
	if len(failed) > 0 {
		deps.sayFailed(out, ContextPreflightRefusal(failed, step))
		return nil, false
	}
	kept := make([]ContextLink, 0, len(links))
	for _, l := range links {
		if !refused[l.Dest+"\x00"+l.Source] {
			kept = append(kept, l)
		}
	}
	return kept, true
}

// runCacheRelocationProbes runs each relocation probe (the DAC preflight's, or the writes under
// the session's profile) and reports whether the launch should continue. Every relocation is
// asked in full, so one message names every target to fix; a target's later probes are skipped
// once one fails. None asks nothing and prints nothing, which is every launch with no relocation.
func runCacheRelocationProbes(deps Deps, out printer, probes []CacheRelocationProbe, step string) bool {
	if len(probes) == 0 {
		return true
	}
	var failed []CacheRelocationProbe
	refused := map[string]bool{}
	for _, p := range probes {
		// A signal ending the launch stops the probing: each probe is a crossing of its own.
		if _, ending := deps.ending(); ending {
			return false
		}
		if refused[p.Relocation.Subdir] {
			continue
		}
		if deps.Run(p.Argv) != 0 {
			refused[p.Relocation.Subdir] = true
			failed = append(failed, p)
		}
	}
	if len(failed) > 0 {
		deps.sayFailed(out, CacheRelocationRefusalMessage(failed, step))
		return false
	}
	return true
}

// runProvisionStage runs the confined provisioning stage and reports whether the launch
// should continue. false means the human asked to stop, or the stage REFUSED the launch.
//
// ⚠ A FAILING STAGE MUST NOT ABORT THE LAUNCH (§4 of the design doc), and the stage's
// RETURNCODE CANNOT TELL YOU WHETHER IT FAILED. That is the whole reason this is a
// function. The script completes with status 0 on every failure it survives — it records
// the banner, the red console line and the PROVISIONING FAILED marker in
// <workspace>/.yolo/logs/startup.log that the next launch's briefing reports, and only an
// explicit `n` at the interactive prompt propagates a non-zero status.
//
// But `deps.Run` returns non-zero for a second, entirely different reason: THE STAGE
// NEVER RAN. sudo refusing authorization, sandbox-exec rejecting the profile, /bin/bash
// missing — each is an exec-layer failure nobody chose, and each is on the design doc's "what a Mac has to settle" list of
// things only a Mac can settle. This code used to state as fact that "the exit code says
// only whether the human asked it to" and return 1 on every non-zero, so on those paths a
// workspace that merely DECLARES mise_tools could not launch at all, and the message
// blamed the user for it — the exact inversion of the rule above.
//
// Explicit Script outcome statuses below always stop, independent of log readability.
// For older producers and exec-layer failures the discriminator remains the marker,
// because the marker is written by the script and exists only if the script ran:
//
//   - non-zero AND the marker is in this launch's log → the stage ran, its body failed,
//     and a human answered `n`. A deliberate veto: abort, as before.
//   - provision.RefusedStatus AND the marker → the stage ran and REFUSED the launch, which
//     the script does without asking anyone (a selected pack's Node floor nothing
//     satisfies, docs/reference/agent-program-runtimes.md OQ-AR3). Abort, naming it as a
//     refusal rather than a veto nobody gave; the reason is already on the console.
//   - non-zero AND no marker → the stage never reported anything, so the status came from
//     the exec layer. WARN and continue to the agent, per §4.
//
// The log is cleared first so "this launch's log" is a fact rather than a hope; the script
// truncates it one instruction later anyway, so clearing costs nothing. If the clear or
// the read fails we CANNOT prove the stage never ran, and the conservative direction is
// the one that honors a possible veto — so an unreadable log aborts, as it did before.
func runProvisionStage(deps Deps, out printer, plan RunPlan) bool {
	log := provision.StartupLog(plan.Workspace)
	cleared := deps.RemoveFile != nil && deps.RemoveFile(log)
	perfLog := clearProvisionPerf(deps, plan.Workspace)
	rc := deps.Run(plan.ProvisionArgv)
	recordProvisionPerf(deps, plan.provisionSpan, perfLog)
	if rc == 0 {
		// The stage's status is 0 on every failure it survives, so the receipt is written only when
		// this launch's log is readable and carries no failure marker; anything else leaves the
		// next launch to run the stage (provisionstate.go).
		if cleared && deps.ReadFile != nil {
			if body, ok := deps.ReadFile(log); ok && !strings.Contains(body, provision.FailedMarker) {
				writeProvisionState(plan.Workspace, plan.ProvisionFast, plan.ProvisionPrograms.Probes)
			}
		}
		return true
	}
	if rc == provision.StageYoloMissingStatus {
		deps.sayFailed(out, guestBinMissingStop(deps, plan))
		return false
	}
	if rc == provision.StageLogFailedStatus {
		// A log write fails as "command not found" when the stage's yolo is gone (the `--tee`
		// writer runs after the stage's own guest-bin check), so ask the host before blaming
		// permissions or disk.
		if stop, gone := guestBinGoneStop(deps, plan); gone {
			deps.sayFailed(out, stop)
			return false
		}
		deps.sayFailed(out, "[bold red]Provisioning log could not be written.[/bold red] Repair workspace .yolo permissions or free disk space, then retry yolo; log: "+log+".")
		return false
	}
	if rc == provision.StageInterruptedStatus {
		if stop, gone := guestBinGoneStop(deps, plan); gone {
			deps.sayFailed(out, stop)
			return false
		}
		deps.sayFailed(out, "[bold red]Provisioning was interrupted.[/bold red] Run yolo again to continue; log: "+log+".")
		return false
	}
	vetoed := true // the conservative reading; see the docstring.
	if rc != provision.StageRefusedStatus && rc != provision.StageAbortedStatus && cleared && deps.ReadFile != nil {
		body, ok := deps.ReadFile(log)
		vetoed = !ok || strings.Contains(body, provision.FailedMarker)
	}
	// A stage a signal cut short is reported by none of these (Deps.sayFailed): the launch is ending,
	// and its caller returns the signal's status whatever this returns.
	if rc == provision.StageRefusedStatus || (vetoed && rc == provision.RefusedStatus) {
		deps.sayFailed(out, "[bold red]Provisioning refused the launch.[/bold red] A selected pack "+
			"declares something this sandbox cannot provide; the reason is printed above "+
			"and in "+log+".")
		return false
	}
	if rc == provision.StageAbortedStatus || vetoed {
		deps.sayFailed(out, "[bold red]Provisioning was aborted.[/bold red] The sandbox is set up "+
			"but its declared tools were not installed — the log is at "+log+".")
		return false
	}
	deps.sayFailed(out, "[bold yellow]The provisioning stage could not be started.[/bold yellow] It "+
		"wrote nothing to "+log+", so it never ran — sudo, sandbox-exec or the "+
		"profile, not the tools themselves. Launching anyway: the declared tools are "+
		"NOT installed in this sandbox.")
	return true
}

// guestBinGoneStop reports whether this session's staged yolo is missing on the host, and the
// stop for it. It asks the host once; with no way to ask (no PathExists, no session dir) it says
// nothing is gone, so the caller keeps its own reading.
func guestBinGoneStop(deps Deps, plan RunPlan) (string, bool) {
	if deps.PathExists == nil || plan.SessionGuestBinDir == "" {
		return "", false
	}
	if deps.PathExists(filepath.Join(plan.SessionGuestBinDir, "yolo")) {
		return "", false
	}
	return guestBinStop(plan.SessionGuestBinDir, false), true
}

// guestBinMissingStop is the stop for provision.StageYoloMissingStatus: the stage's PATH reached
// no yolo. Whether the staged copy is still on the host is the fact that tells removal from a
// sandbox that cannot reach it, so the stop asks and says which.
func guestBinMissingStop(deps Deps, plan RunPlan) string {
	dir := plan.SessionGuestBinDir
	if dir == "" {
		dir = filepath.Dir(StagedYoloPath(""))
	}
	onHost := deps.PathExists != nil && deps.PathExists(filepath.Join(dir, "yolo"))
	return guestBinStop(dir, onHost)
}

func guestBinStop(dir string, onHost bool) string {
	where := "is gone from the host"
	if onHost {
		where = "is on the host, but the sandbox could not run the yolo in it"
	}
	return "[bold red]Provisioning found no yolo to run.[/bold red] This session's staged command directory " +
		dir + " " + where + ". yolo stages it at launch and removes it only when the session ends, " +
		"so nothing in the workspace is at fault. Retry yolo; if it stops again, run `yolo run --dry-run` " +
		"and `ls -le " + filepath.Dir(dir) + "` and report both at " + entrypoint.IssuesURL + "."
}

// PrintPlan renders a RunPlan for --dry-run (human-readable; rich markup
// stripped). Color is deliberately OFF here, on every path: the dry run is what
// CI and a Mac agent read to inspect a launch, and no golden pins its bytes, so
// this printer is the only thing keeping it plain
// (docs/reference/cli-color.md).
func PrintPlan(w io.Writer, plan RunPlan, problems []string) {
	p := printer{w: w, color: false}
	p.print("[bold]macos-user run plan[/bold] (dry-run — nothing executed)\n")
	p.printf("workspace:   %s", plan.Workspace)
	p.printf("session:     %s", SessionKey(plan.Cname, plan.SessionID))
	if plan.SessionID == SessionPlaceholder {
		p.printf("  [dim]%s is the id each launch mints, so no two terminals in this workspace "+
			"share a file below[/dim]", SessionPlaceholder)
	}
	if plan.Unconfined {
		p.print("profile:     [dim]none (unconfined — host-yolo-account)[/dim]")
	} else {
		p.printf("profile:     %s", plan.ProfilePath)
	}
	p.printf("staged yolo: %s", plan.StagedYolo)
	// Named even when empty: "this launch renders no packs" is the state that used to be
	// indistinguishable from "packs work here", so the dry run has to say which one it is.
	if plan.PackRoot == "" {
		p.print("packs:       [dim]none staged — no pack surfaces will be rendered[/dim]")
	} else {
		p.printf("packs:       %s", plan.PackRoot)
	}
	// THE HOST BYTES, named on the same rule and for the same defect one step over
	// (DP-L1). "this launch carried no host bytes" and "host bytes cannot cross on this
	// backend" were indistinguishable from the outside for as long as this backend
	// existed, and that indistinguishability IS the row the delivery closes — so a dry run
	// that simply omitted the tree when there was nothing in it would preserve it.
	//
	// It names the STAGED path, never the config's /ctx half: the destination is not a
	// constant either half may assume (entrypoint.CapturesDirEnv and YOLO_PACK_ROOT are the
	// same pattern), and on macOS the /ctx spelling names a directory that cannot be made
	// to exist without /etc/synthetic.conf and a reboot.
	if plan.CtxRoot == "" {
		p.print("host bytes:  [dim]none staged — `reads-host` surfaces and source-bearing " +
			"host_files compose from their lower layers[/dim]")
	} else {
		p.printf("host bytes:  %s [dim](staged by you, read-only; the sandbox reads it and "+
			"cannot write it)[/dim]", plan.CtxRoot)
	}
	// THE CONTEXT MOUNTS, named on the same rule: "this launch declares none" and "this
	// backend delivers none" were one statement until §4 step 4. Each is the link the agent
	// opens and the host folder behind it, or the pack file copied there (CX-D25), at the
	// STAGED path — never the /ctx spelling, which names nothing on macOS.
	if len(plan.ContextLinks) == 0 && len(plan.ContextCopies) == 0 {
		p.print("context:     [dim]no context mounts[/dim]")
	} else {
		for _, l := range plan.ContextLinks {
			p.printf("context:     %s/%s → %s [dim](%s, %s; a read-only link you staged, and "+
				"the profile decides access)[/dim]", plan.ContextDir, l.Rel(), l.Source, l.Mode(), l.Origin())
		}
		for _, c := range plan.ContextCopies {
			p.printf("context:     %s/%s ← %s [dim](read-only, %s; copied at launch, so a host "+
				"edit arrives at the next launch)[/dim]", plan.ContextDir, c.Rel(), c.Source, c.Origin())
		}
	}
	// THE CACHE RELOCATIONS, named on the same rule: the link the bootstrap lays, and the folder
	// behind it. "This launch relocates nothing" is said only by omission here, as no relocation
	// is the common case and the key is user-scope.
	for _, r := range plan.CacheRelocations {
		p.printf("cache:       %s → %s [dim](read-write, cache_relocations; a link the bootstrap "+
			"lays, and the profile opens the target)[/dim]", r.LinkPath(""), r.Target)
	}
	// THE OPEN LOOPBACK (OQ-MM7, MMP-D14), named whenever the deny-by-default profile runs.
	if line := loopbackDisclosure(plan); line != "" {
		p.print(line)
	}
	if line := sharedTmpDisclosure(plan); line != "" {
		p.print(line)
	}
	// THE INSTALL-CAPTURE STORE (H4), named either way on the same rule: "nothing captured yet"
	// and "this backend cannot materialize a capture" were one statement until it landed.
	if plan.CapturesDir == "" {
		p.print("captures:    [dim]none staged — a program its vendor's installer installs " +
			"downloads on first use[/dim]")
	} else {
		staged := make([]string, 0, len(plan.Captures))
		for _, c := range plan.Captures {
			staged = append(staged, c.Bin+" "+c.Key)
		}
		p.printf("captures:    %s ← %s [dim](read-only copies you staged, made once per machine; "+
			"a program's launcher materializes its entry instead of downloading)[/dim]",
			plan.CapturesDir, strings.Join(staged, ", "))
	}
	p.printf("git identity: %s", gitIdentityRepr(plan.GitIdentity))
	// THE ENV FILE IS DISCLOSED BY NAME AND BY KEY, NEVER BY VALUE — and that is the
	// disclosure this dry run owes its reader rather than a redaction (envfile.go).
	// Everything the launch composed used to be visible on the argvs below; it now crosses
	// in this file, so a plan that simply stopped mentioning it would have made the dry run
	// LESS truthful about the launch, which is the failure this whole change exists to
	// avoid. Names, not values: a variable's name is a fact about the launch, its value is
	// the credential, and stdout is teed into <workspace>/.yolo/logs/launch.log.
	if plan.EnvFile == "" {
		p.print("env file:    [dim]none — this launch composed no environment[/dim]")
	} else {
		p.printf("env file:    %s [dim](0600, yours, and read by %s alone besides you)[/dim]",
			plan.EnvFile, SandboxUser)
		p.printf("  [dim]sets, values not shown:[/dim] %s",
			strings.Join(SandboxEnvFileKeys(plan.EnvFileContent), ", "))
	}
	// THE TLS TRUST (cabundle.go), named whichever way it went: a dry run reads no keychain, so it
	// says when the launch composes it.
	switch {
	case plan.CABundleFile != "":
		p.printf("ca trust:    %s [dim](the tool profile's public roots plus %d CA(s) from this "+
			"Mac's System keychain)[/dim]", plan.CABundleFile, len(plan.CATrust.Kept))
		p.printf("  extra CAs: %s [dim](%s)[/dim]", plan.CAExtrasFile, NodeExtraCAVar)
	case plan.CATrust.ProfileBundle != "":
		p.printf("ca trust:    %s [dim](the tool profile's public roots)[/dim]", plan.CATrust.ProfileBundle)
	default:
		p.print("ca trust:    [dim]composed at launch, from the tool profile's public roots and " +
			"this Mac's System keychain (a dry run reads neither)[/dim]")
	}
	if plan.FontsConfFile != "" {
		p.printf("fonts:       %s [dim](%s; the Mac's font folders and the tool profile's share/fonts)[/dim]",
			plan.FontsConfFile, FontconfigFileVar)
	} else {
		p.print("fonts:       [dim]composed at launch: a fonts.conf listing the Mac's font folders (a dry run reads none)[/dim]")
	}
	// THE GUEST'S JAIL DAEMONS, named even when there are none, on the pack line's rule:
	// "this launch runs no jail daemon" and "this backend runs none" were the same statement
	// until OQ-DP8, and a dry run is how a user tells them apart.
	if len(plan.JailDaemonNames) == 0 {
		p.print("jail daemons: [dim]none run in the sandbox for this launch[/dim]")
		// The guest set staged for the agent's clients alone, named on the same rule. And when the
		// render names no client, it says what it cannot see rather than "none": the run
		// pipeline's dry run starts no host service, so a client's endpoint is never in the plan
		// it renders, and "no guest bins" here is not "no guest bins at launch".
		if len(plan.GuestClients) > 0 {
			p.printf("  guest bins: %s → %s [dim](for %s)[/dim]", plan.GuestBinSource,
				plan.SessionGuestBinDir, strings.Join(plan.GuestClients, ", "))
		} else {
			var each []string
			for _, c := range GuestClients {
				each = append(each, guestClientPhrase([]GuestClient{c}))
			}
			p.printf("  guest bins: [dim]none in this render — a dry run starts no host service, so "+
				"it cannot see whether %s will have an endpoint to dial; a live launch stages the "+
				"guest set into %s when one of those loopholes publishes[/dim]",
				strings.Join(each, " or "), plan.SessionGuestBinDir)
		}
	} else {
		p.printf("jail daemons: %s [dim](confined; %s supervise, as %s)[/dim]",
			strings.Join(plan.JailDaemonNames, ", "), JaildName, SandboxUser)
		p.printf("  guest bins: %s → %s", plan.GuestBinSource, plan.SessionGuestBinDir)
		if len(plan.GuestClients) > 0 {
			p.printf("  [dim]and for the agent's %s[/dim]", strings.Join(plan.GuestClients, ", "))
		}
		p.printf("  env file:   %s [dim](0600, yours, and read by %s alone besides you)[/dim]",
			plan.DaemonEnvFile, SandboxUser)
		p.printf("  log:        %s [dim](the supervisor's own stdout and stderr)[/dim]",
			plan.SupervisorLog)
		p.printf("  [dim]sets, values not shown:[/dim] %s",
			strings.Join(SandboxEnvFileKeys(plan.DaemonEnvFileContent), ", "))
	}
	// THE DECLARED RESOURCES THIS BACKEND ACTS ON, each named only when declared: an undeclared
	// key has nothing to show, and the keys still ignored are the warning printed above the plan.
	if pol, ok := plan.IOPriority.DarwinPolicy(); ok {
		p.printf("disk I/O:    %s [dim](resources.io %q; set on the launcher by setiopolicy_np "+
			"before the bootstrap, and inherited by every process of the session)[/dim]",
			ioprio.DarwinPolicyName(pol), string(plan.IOPriority))
	}
	if plan.CooperativeCPUs > 0 {
		pairs := make([]string, 0, len(CooperativeCPUVars))
		for _, k := range CooperativeCPUVars {
			v, _ := sandboxEnvFileValue(plan.EnvFileContent, k)
			pairs = append(pairs, k+"="+v)
		}
		p.printf("cpus:        %d, cooperatively [dim](%s in the env file; a program that ignores "+
			"them is not limited)[/dim]", plan.CooperativeCPUs, strings.Join(pairs, ", "))
	}
	if plan.SessionGuard.Enabled() {
		p.printf("memory:      %s, sampled every %s by `%s internal %s` inside the sandbox "+
			"[dim](not kernel-enforced; the largest process is stopped when the session is over)[/dim]",
			formatBytes(plan.SessionGuard.MemoryBytes), sessionGuardInterval, plan.StagedYolo, SessionGuardVerb)
	}
	if plan.DarwinMaterialized {
		p.printf("darwin pkgs: %d store bin dir(s) on PATH", len(plan.DarwinPathPrefix))
		if len(plan.DarwinSkipped) > 0 {
			p.printf("  [yellow]skipped (no darwin build):[/yellow] %s", strings.Join(plan.DarwinSkipped, ", "))
		}
	} else {
		p.print("darwin pkgs: [dim]not materialized (dry-run — nix build skipped)[/dim]")
	}
	p.print("")

	// WHAT THE LAUNCH DOES AS YOU, with no sudo (docs/reference/macos-user-privilege-lifecycle.md):
	// every per-launch file is written and removed by the host user in the staging root
	// it owns, so nothing here can ask for a password.
	p.print("[bold]── as you (no sudo) ──[/bold]")
	if !plan.Unconfined && plan.ProfilePath != "" {
		p.printf("  write %s  [dim](0444, content never on argv)[/dim]", shquote.QuoteDisplay(plan.ProfilePath))
	}
	for _, cmd := range plan.StageCommands {
		p.print("  " + shquote.JoinDisplay(cmd))
	}
	// The capture store's, after them as the launch runs them, and marked: a failure of one warns
	// and the launch goes on (stageCaptures).
	for _, cmd := range plan.CaptureStageCommands {
		p.print("  " + shquote.JoinDisplay(cmd) + "  [dim](best-effort)[/dim]")
	}
	// The env-file steps, in the order they run and NAMED — the directory's mode and the
	// sandbox's read ACE are the whole of what keeps this file private, so a dry run that
	// hid them would hide the security property it is being read to check.
	for _, cmd := range plan.EnvFileCommands {
		p.print("  " + shquote.JoinDisplay(cmd))
	}
	if plan.EnvFile != "" {
		p.printf("  write %s  [dim](0600, content never on argv)[/dim]", shquote.QuoteDisplay(plan.EnvFile))
	}
	for _, cmd := range plan.EnvFileGrantCommands {
		p.print("  " + shquote.JoinDisplay(cmd))
	}
	for _, f := range append(plan.caTrustFilePlans(), plan.fontsFilePlans()...) {
		for _, cmd := range f.dir {
			p.print("  " + shquote.JoinDisplay(cmd))
		}
		p.printf("  write %s  [dim](0600, content never on argv)[/dim]", shquote.QuoteDisplay(f.path))
		for _, cmd := range f.grant {
			p.print("  " + shquote.JoinDisplay(cmd))
		}
	}
	p.print("")
	// THE CROSSINGS INTO THE SANDBOX ACCOUNT, each the whole argv: every one is the one-time
	// setup's rule (RunAsSandboxArgv), `-n` included, so none prompts. The DAC preflight first,
	// as the launch runs it: before the nix build.
	p.printf("[bold]── as %s (the one-time setup's sudo rule, no password) ──[/bold]", SandboxUser)
	for _, probe := range plan.ContextPreflight {
		p.print("  " + shquote.JoinDisplay(probe.Argv) + "  [dim](can " + SandboxUser + " " +
			probe.Access + " it?)[/dim]")
	}
	for _, probe := range plan.CacheRelocationPreflight {
		p.print("  " + shquote.JoinDisplay(probe.Argv) + "  [dim](can " + SandboxUser + " " +
			probe.Access + " it?)[/dim]")
	}
	// The relocation writes run once the profile is written, before the stage commands.
	for _, probe := range plan.CacheRelocationProbes {
		p.print("  " + shquote.JoinDisplay(probe.Argv) + "  [dim](can " + SandboxUser + " " +
			probe.Access + "?)[/dim]")
	}
	p.print("  " + shquote.JoinDisplay(plan.BootstrapArgv))
	// NAMED EVEN WHEN THERE IS NO STAGE, for the reason the pack line above is: "this
	// launch installs nothing" and "this backend cannot install anything" were
	// indistinguishable until half two, and a dry run that simply omitted the step would
	// keep them that way.
	if len(plan.ProvisionArgv) > 0 {
		p.print("  " + shquote.JoinDisplay(plan.ProvisionArgv))
	}
	if len(plan.ProbeArgv) > 0 {
		p.print("  " + shquote.JoinDisplay(plan.ProbeArgv))
	}
	p.print("")
	// WHAT THE SESSION REMOVES WHEN IT ENDS, its own files only (sessionfiles.go): a session
	// killed before this leaves them to the next launch's sweep.
	p.print("[bold]── when the session ends (as you, no sudo) ──[/bold]")
	for _, cmd := range append(append(append(append(append([][]string{}, plan.DaemonEnvRemoveCommands...),
		plan.EnvFileRemoveCommands...), plan.SessionTmpRemoveCommands...), plan.ProfileRemoveCommands...),
		plan.SessionGuestBinRemoveCommands...) {
		p.print("  " + shquote.JoinDisplay(cmd))
	}
	p.print("")

	section := func(title, body string) {
		p.printf("[bold]── %s ──[/bold]", title)
		p.print(strings.TrimRight(body, "\n"))
		p.print("")
	}
	if !plan.Unconfined {
		section("Seatbelt profile", plan.Seatbelt)
	}
	p.print("[bold]── bootstrap argv (self-exec as sandbox) ──[/bold]")
	p.print("  " + shquote.JoinDisplay(plan.BootstrapArgv))
	p.print("")
	if len(plan.ProvisionArgv) == 0 {
		p.print("[bold]── provisioning stage ──[/bold]")
		if plan.ProvisionPrograms.Disabled {
			p.print("  [dim]skipped — no mise_tools declared, no declared Node floor the host could not show met, " +
				paths.NoProgramReadinessEnv + " is set; selected program presence was not checked[/dim]")
		} else {
			p.print("  [dim]skipped — no mise_tools declared, no declared Node floor the host could not show met, " +
				"and every selected program is present[/dim]")
		}
	} else {
		p.print("[bold]── provisioning stage (confined, before the agent) ──[/bold]")
		if why := plan.ProvisionFloors.Reason(); why != "" {
			p.print("  [dim]runs for: " + why + "[/dim]")
		}
		if len(plan.ProvisionPrograms.Missing) > 0 {
			p.print("  [dim]runs for missing programs: " + strings.Join(plan.ProvisionPrograms.Missing, ", ") + "[/dim]")
		}
		if plan.ProvisionPrograms.Unknown != "" {
			p.print("  [dim]runs because selected program readiness is unknown: " +
				plan.ProvisionPrograms.Unknown + "[/dim]")
		}
		if plan.ProvisionPrograms.Disabled {
			p.print("  [dim]program readiness disabled by " + paths.NoProgramReadinessEnv +
				"; selected program presence was not checked[/dim]")
		}
		p.print("  " + shquote.JoinDisplay(plan.ProvisionArgv))
	}
	p.print("")
	if len(plan.JailDaemonArgv) > 0 {
		p.print("[bold]── jail-daemon supervisor (confined, beside the agent) ──[/bold]")
		p.print("  " + shquote.JoinDisplay(plan.JailDaemonArgv))
		p.print("")
	}
	// THE WITNESS, named either way, on the provisioning stage's rule: "this launch enabled no
	// host service" and "this backend checks none" must read differently. And without an argv it
	// claims nothing a render cannot know: the run pipeline's dry run starts no host service and
	// names only the endpoints it can (the credential service's), so "this launch publishes no
	// endpoint" would describe every launch whose serial or host-processes loophole is on.
	if len(plan.ProbeArgv) == 0 {
		p.print("[bold]── host-service witness ──[/bold]")
		p.print("  [dim]not in this render — a dry run starts no host service, so the plan carries " +
			"only the endpoints it can name, and none here; a live launch runs this stage, before " +
			"the agent, whenever a host service it starts publishes an endpoint[/dim]")
	} else {
		p.print("[bold]── host-service witness (confined, before the agent; refuses the launch " +
			"when the sandbox cannot use a service) ──[/bold]")
		p.print("  " + shquote.JoinDisplay(plan.ProbeArgv))
	}
	p.print("")
	p.print("[bold]── launch argv ──[/bold]")
	p.print("  " + shquote.JoinDisplay(plan.LaunchArgv))
	p.print("")
	if len(problems) > 0 {
		p.print("[bold red]plan invariant violations:[/bold red]")
		for _, pr := range problems {
			p.printf("  ✗ %s", pr)
		}
	} else {
		p.print("[green]✓ all plan invariants hold[/green]")
	}
}

// gitIdentityRepr renders the git-identity map as a dict repr, or a fallback
// string when there is no identity.
func gitIdentityRepr(m *jsonx.OrderedMap) string {
	if m == nil || m.Len() == 0 {
		return "(none — commits use no identity)"
	}
	return pyDictRepr(m)
}

// pyDictRepr renders an OrderedMap as a dict repr ({'k': 'v', …}), embedded in
// the dry-run plan for the git identity. Keys/values are string reprs.
func pyDictRepr(m *jsonx.OrderedMap) string {
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range m.Keys() {
		if i > 0 {
			b.WriteString(", ")
		}
		v, _ := m.Get(k)
		b.WriteString(reprStr(k))
		b.WriteString(": ")
		b.WriteString(reprStr(asStr(v)))
	}
	b.WriteByte('}')
	return b.String()
}

func errStr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// launchWriter is the writer a LAUNCH's Deps print through, published by the run
// pipeline for the length of one launch and nil everywhere else.
//
// WHY IT IS NOT SIMPLY os.Stdout. Everything the launcher prints is teed into
// <workspace>/.yolo/logs/launch.log, and the tee is installed on the PIPELINE's writers
// (internal/cli/run/launchlog.go) — which this backend never took. So its half of the
// launch stream reached a terminal and nothing else: the dry-run plan, the Seatbelt
// profile, the three argvs, every `not enforced on macos-user` warning and every setup
// and teardown line, with the log holding that launch's header and trailer and nothing
// between them (docs/plans/runbooks/macos-user-manual-checks.md, "Launch output reaches the launch log"). A launch has no quiet
// mode by ruling and answers "too much on the terminal" by pointing at the file
// (OQ-RO3), which is half a bargain when a backend's disclosures never reach it — the
// pack read/exec banners among them, and those are the whole trust boundary.
//
// PUBLISHED RATHER THAN PASSED, which is what leaves `yolo yolo-account create` and its three
// siblings alone. They build their Deps from this same RealDeps with no pipeline to take
// a writer from (internal/cli/commands.go), so a writer PARAMETER would have had to be
// threaded through every one of them; nothing publishes on their path, LaunchWriter
// answers os.Stdout, and not one of those call sites moves.
var (
	launchWriterMu sync.Mutex
	launchWriter   io.Writer
)

// SetLaunchWriter publishes w as the writer the next RealDeps resolves Out from, and
// returns the undo (never nil). The run pipeline calls it where it installs the launch
// log's tee and undoes it when the run block closes — the log file is closed there, so a
// writer that outlived it would be a half-closed tee.
//
// Mutex-guarded for SetCrossingSink's reason rather than for a launch's: one launch is
// one call in one process, but a test binary restores this from one test while another
// reads it, which a bare var cannot make safe.
func SetLaunchWriter(w io.Writer) func() {
	launchWriterMu.Lock()
	defer launchWriterMu.Unlock()
	prev := launchWriter
	launchWriter = w
	return func() {
		launchWriterMu.Lock()
		defer launchWriterMu.Unlock()
		launchWriter = prev
	}
}

// LaunchWriter returns the published writer, or os.Stdout when nothing published one —
// which is every `yolo macos-*` command, every caller outside a launch, and a launch
// whose log could not be opened (that failure degrades silently and leaves the launch
// the writers it already had).
func LaunchWriter() io.Writer {
	launchWriterMu.Lock()
	defer launchWriterMu.Unlock()
	if launchWriter != nil {
		return launchWriter
	}
	return os.Stdout
}

// launchNoticeWriter is LaunchWriter's sibling for Deps.Notices: the launch's teed stderr,
// published by the run pipeline beside the teed stdout, so a notice reaches the launch log too.
var launchNoticeWriter io.Writer

// SetLaunchNoticeWriter publishes w as the writer the next RealDeps resolves Notices from, and
// returns the undo (never nil), on SetLaunchWriter's terms.
func SetLaunchNoticeWriter(w io.Writer) func() {
	launchWriterMu.Lock()
	defer launchWriterMu.Unlock()
	prev := launchNoticeWriter
	launchNoticeWriter = w
	return func() {
		launchWriterMu.Lock()
		defer launchWriterMu.Unlock()
		launchNoticeWriter = prev
	}
}

// LaunchNoticeWriter returns the published notice writer, or os.Stderr when nothing published
// one: a notice belongs off the command's stdout whether or not a launch log is open.
func LaunchNoticeWriter() io.Writer {
	launchWriterMu.Lock()
	defer launchWriterMu.Unlock()
	if launchNoticeWriter != nil {
		return launchNoticeWriter
	}
	return os.Stderr
}

// noticePrinter prints on deps.Notices, or on Out for a caller that set Out alone.
func noticePrinter(deps Deps) printer {
	if deps.Notices != nil {
		return printer{w: deps.Notices, color: deps.Color}
	}
	return printer{w: deps.Out, color: deps.Color}
}

// RealDeps returns Deps backed by real subprocesses / filesystem. runProxy is
// the session runner (Deps.RunWithProxy): on a launch, the one its signal arm
// supplies (internal/cli/run's MacosUserArm.RunSession, a plain foreground exec
// that absorbs SIGINT and SIGQUIT and forwards SIGTERM and SIGHUP to the
// command's sudo; darwin has no TTY proxy), nil for a caller that runs no
// session. materialize wires internal/darwinpkg's streaming nix build. Both are
// passed in so this package needs no build-tagged syscall dependencies. color is the
// resolved color capability (the caller's requested color AND a real TTY);
// it drives ANSI vs. plain output.
//
// Out is NOT a parameter, deliberately: it is resolved from LaunchWriter, so a launch's
// Deps take the run pipeline's teed stdout and every caller outside a launch keeps the
// process's own.
func RealDeps(runProxy func(argv []string) int, materialize func(repoRoot string, packages []any, line *progress.Line) (*Darwin, bool, error), color bool) Deps {
	return Deps{
		IsMacOS:             func() bool { return isMacOSReal() },
		Geteuid:             os.Geteuid,
		Which:               whichReal,
		SandboxUserExists:   func() bool { return sandboxUserExistsReal(SandboxUser) },
		SelfExe:             selfExeReal,
		GitConfig:           gitConfigReal,
		Getenv:              os.Getenv,
		HostUser:            hostUserReal,
		Run:                 runReal,
		CopyTree:            copyTree,
		RunCapture:          runCaptureReal,
		RunRecorded:         runRecordedReal,
		RunBash:             runBashReal,
		RunWithProxy:        runProxy,
		WriteHostFile:       writeHostFileReal,
		MaterializeDarwin:   materialize,
		StartBackground:     startBackgroundReal,
		SessionRecordDir:    SessionRecordsDir,
		PackTreeClaimDir:    PackTreeClaimsDir,
		GuestProcesses:      guestProcessesReal,
		StartPackTreeReaper: startPackTreeReaperReal,
		ReadSystemKeychain:  readSystemKeychainReal,
		ReadLoginKeychain:   readLoginKeychainReal,
		VerifyCA:            verifyCAReal,
		Glob:                globReal,
		EvalSymlinks:        evalSymlinksReal,
		StageFontCopy:       func(src, root string) FontCopy { return stageFontCopy(src, root, runReal) },
		RemoveFontCopy:      removeFontCopy,
		SetDiskIOPolicy:     ioprio.SetProcessDiskPolicy,
		DiskIOPolicy:        ioprio.GetProcessDiskPolicy,
		HostCPUs:            runtime.NumCPU,
		HostNix:             hostNixReal,
		NodeFloorMet:        entrypoint.PackageFloorMeets,
		TakenIDs:            takenIDsReal,
		SetRandomPassword:   func() bool { return setRandomPasswordReal(SandboxUser) },
		PathIsDir:           pathIsDirReal,
		PathExists:          pathExistsReal,
		ReadFile:            readFileReal,
		RemoveFile:          removeFileReal,
		RemovePath:          removePathReal,
		StagingRootFacts:    stagingRootFactsReal,
		RunAsGrant:          runAsGrantReal,
		DarwinUserTempDir:   darwinUserTempDirReal,
		AccountUserTempDir:  accountUserTempDirReal,
		Out:                 LaunchWriter(),
		Notices:             LaunchNoticeWriter(),
		Color:               color,
	}
}

// RealLaunchProbes is the launch's own answer to every precondition (LaunchPreconditions) on this
// machine: RealDeps' probes, for a caller that asks them before a launch does (PreflightLaunch).
func RealLaunchProbes() LaunchProbes {
	return RealDeps(nil, nil, false).launchProbes()
}

// PreflightLaunch asks, before a launch of workspace does, the first thing RunMacosUser asks —
// its preconditions (LaunchPreconditions, on p) — with the launch's own resolution of the
// workspace, so the answer cannot differ from the launch's for any reason but time. It reports
// false when the launch would be refused.
//
// For a caller that must not act for a launch about to be refused: the run pipeline's
// auto-capture (internal/cli/run's autoCaptureMacosUser), which on a Mac never set up used to
// record a failure memo that held every later capture off for a day, and with the workspace
// under a home paid an installer download only for the launch to refuse. It says nothing: the
// launch's own refusal, which names the next step, follows.
func PreflightLaunch(p LaunchProbes, workspace string) bool {
	return PreflightLaunchFor(ModeAccount, p, workspace)
}

// PreflightLaunchFor is PreflightLaunch for a launch's mode. In the run-as-you mode (ModeSelf)
// it checks selfModePreconditionIDs (treating an absent staging root as holding, matching
// unmetSelfModePrecondition and CheckLaunchPreconditionsFor(ModeSelf, ...)); in account mode
// (ModeAccount) it checks the full unmetLaunchPrecondition list.
func PreflightLaunchFor(mode Mode, p LaunchProbes, workspace string) bool {
	ws := resolvePathAbs(workspace)
	if mode == ModeSelf {
		_, unmet := unmetSelfModeLaunchPrecondition(p, ws)
		return !unmet
	}
	_, unmet := unmetLaunchPrecondition(p, ws)
	return !unmet
}

// podmanBinDir is the directory of a verified podman-workloads client, "" when there is none.
func podmanBinDir(r PodmanWorkloadsReady) string {
	if r.Socket == "" || r.PodmanBin == "" {
		return ""
	}
	return filepath.Dir(r.PodmanBin)
}

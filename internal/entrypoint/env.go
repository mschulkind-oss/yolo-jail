// Package entrypoint is the jail's boot: cmd/yolo-entrypoint hands its argv to
// Main, which generates the files a session needs — shims, launchers, .bashrc,
// each selected pack's surfaces, MCP wrappers, mise config, the bootstrap and
// venv-precreate scripts — and then execs bash. `yolo apply --host` runs the
// same renderers against the real home (RenderHostPack and its siblings).
package entrypoint

import (
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
	"github.com/mschulkind-oss/yolo-jail/internal/jailtrace"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
)

// Env captures the container environment the pure generators read. Modeling the
// path constants and env lookups as an explicit struct — instead of reading
// os.Getenv globally — makes the generators pure functions of their inputs, so
// a test can run them into a fake HOME under an env it states, as bashn_test.go
// does for every scenario in testdata/entrypoint_matrix.json.
// The Vars map holds the YOLO_* / other environment variables each generator
// consults (YOLO_BLOCK_CONFIG, YOLO_PACK_ROOT, YOLO_MCP_*, YOLO_LSP_SERVERS,
// YOLO_MISE_TOOLS, YOLO_HOST_DIR, etc.). Getenv returns "" for an absent key;
// Lookup reports presence.
type Env struct {
	// nativeSessionID is set only by the trusted ordinary Darwin bootstrap option.
	nativeSessionID string

	// Home is $JAIL_HOME (falling back to $HOME, then /home/agent) — the base
	// of every path constant below.
	Home string
	// MiseData is $MISE_DATA_DIR (or $HOME/.local/share/mise) — MISE_SHIMS is
	// MiseData/shims.
	MiseData string
	// NpmPrefix is $NPM_CONFIG_PREFIX (or $HOME/.npm-global). NPM_BIN is
	NpmPrefix string
	// GoPath is $GOPATH (or $HOME/go). GO_BIN is GoPath/bin.
	GoPath string
	// Workspace is the mounted workspace root. In the container this is the
	// literal "/workspace"; the native macOS (macos-user) bootstrap sets it to
	// the real host workspace path. Generators that used to hardcode "/workspace"
	// read this instead so the same code is correct on both platforms (J2 §1).
	// Empty resolves to "/workspace" (the container default) via WorkspaceDir().
	Workspace string
	// ShimBinDir is the directory a generated shim exec's the real tool from —
	// "/bin" in the Linux container, "/usr/bin" on macOS. Empty resolves to
	// "/bin" via ShimBinPath(). (J2 §1: shims.go hardcoded "/bin/".)
	ShimBinDir string
	// GNUStat reports whether `stat` takes GNU flags (`-c`, Linux container) vs
	// BSD flags (`-f`, macOS). Generated launcher templates branch on this.
	// Defaults to true (the container) via the zero value + StatIsGNU().
	GNUStat bool
	// Vars is the environment-variable matrix the generators consult.
	Vars map[string]string
	// Stderr receives the warning/notice lines the generators emit
	// (undefined-var warnings, requires_env skips, dropped codex tables, "Error
	// configuring X" lines). Nil discards them. These are NOT part of the
	// file-content golden but ARE part of behavioral parity.
	Stderr io.Writer

	// LogOnly receives lines that belong in the boot log but NOT on the launch
	// terminal — the record that a check ran and found nothing wrong. Nil discards
	// them, which is every caller that is not a real boot.
	//
	// It exists because silence is ambiguous exactly where it is most expensive. A
	// healthy jail's reachability witness says nothing, and "ran and was silent" then
	// reads identically to "never ran" — a distinction that stops being academic the
	// moment that witness can refuse a launch. Sending the affirmation to Stderr
	// instead would put a line on every healthy launch, which is how the ONE line
	// that matters gets skimmed past.
	LogOnly io.Writer

	// hostOwnership is the user's DECLARED `host_management` contract, carried here so
	// renderTarget() can hand it to render.Host — the host notch's mode census is a function
	// of it (docs/reference/config-ownership.md#the-host_management-key, render.HostOwnership).
	//
	// Meaningful only alongside hostTarget. It is NOT read from config here: this package
	// renders, the CLI resolves the user's declaration, and every host entry takes it as a
	// parameter so a test renders the contract it names rather than the invoking user's.
	// The zero value is render.OwnershipUnstated, which composes nothing — so a host Env
	// assembled without one writes no file rather than inheriting a contract.
	hostOwnership render.HostOwnership

	// hostTarget marks this Env as driving the HOST render (`yolo host apply`) rather
	// than the in-jail boot, so renderTarget() projects it onto render.Host instead of
	// render.Jail.
	//
	// It cannot be inferred from Workspace, and the reason is worth stating because the
	// inference LOOKED available: the host render builds its Env with Workspace unset, but
	// WorkspaceDir() resolves an unset Workspace to the container default "/workspace" —
	// so an empty Workspace means "the container default", not "no workspace". A host Env
	// was therefore indistinguishable from a jail Env, and every Target-keyed path
	// (sidecars, provenance) silently resolved against the
	// jail's tree. Unexported: only this package's host entries set it, and a caller
	// outside should be reaching for RenderHostPack, not assembling a host Env by hand.
	hostTarget bool

	// attachSession is true when this entrypoint invocation is an attach (podman exec into an
	// already-running container whose main process is a hold), as opposed to a cold boot or the
	// initial launch's first session. Attach refusals must never print the cold-boot hold offer
	// ("yolo removes this container now") or "yolo did not start the jail", because exec never
	// removes the container; instead they direct the user to `yolo stop` then relaunch.
	attachSession bool

	// trace is this process's jail-half trace writer (internal/jailtrace), opened by Main from
	// the YOLO_TRACEPARENT the launch handed it, or nil when it handed none. Nil writes nothing,
	// so every caller writes unconditionally. The macos-user bootstrap leaves it nil until that
	// backend hands its bootstrap a context.
	trace *jailtrace.Writer

	// session is this session pass's render into its session homes (sessionhome.go,
	// docs/reference/per-session-profiles.md SP-D2): set by prepare_session_homes once every
	// declared home is made, and applied by renderTarget() to the jail target. nil on the jail's
	// own boot, on a pass with no session id, and at the host.
	session *render.Session

	// captureHomes are the session homes this pass captures from before it renders each
	// surface (sessioncapture.go, OQ-SP2), found under the render lock by beginSessionCapture.
	captureHomes []sessionCaptureHome
	// captureOnly marks the compose captureFromSessionHomes runs over ANOTHER session's home: it
	// takes that file's own edits against that session's baseline and nothing of this pass's
	// profile selection, whose lift and clears belong to the session that renders the file (the
	// review's M1: applied there, a selection the capturing pass lacks cleared a model the user
	// had saved in another session).
	captureOnly bool
	// keepHomes are the session homes (by id) this pass could not capture a file from: the jail's
	// own boot keeps them, so a file pi was writing is read again at the next entry, not lost.
	keepHomes map[string]bool

	// genFailures accumulates the config-generator failures collected by genStep.
	// A12: a generator failure is FATAL — boot must not hand the agent a
	// half-configured home — but each step still runs so one run reports every
	// problem instead of one-per-restart. Main turns a non-empty slice into the
	// error that aborts the jail. See genStep.
	genFailures []string
	// genRecords are the same failures as their structured records (bootrefusal.go), which a
	// refused boot writes beside boot.log for the host's build act to read.
	genRecords []GenFailure
	// bootStopped, non-empty, is why the boot stopped before running every step: the
	// macos-user bootstrap after a failed darwin_home_layout (FS-D10). genFailuresError ends
	// the refusal with it.
	bootStopped string

	// serviceRefusals accumulates the boot's refusals about a SERVICE this jail needs rather
	// than about a config generator: a required in-jail daemon that did not start or publish,
	// daemons left running with no supervisor, and the reachability witness's unusable
	// services. Main's gate (genFailuresError) refuses on it as on genFailures, under a heading
	// of its own: listing the wire bridge as a "config generator" sent its reader to the config
	// (docs/reference/loopback-tls-reachability.md OQ-R8). See refuseService.
	serviceRefusals []serviceRefusal
	// notReadyServices names the required in-jail services the readiness wait reported as not
	// started, whether it refused the boot for them or the hatch let them through, so the
	// reachability witness does not report the same fault a second time (R-D3 in that doc).
	notReadyServices map[string]bool

	// warnedOnce remembers the lines warnOnce has already emitted, so a finding whose
	// SOURCE the boot re-reads is stated once rather than once per read. See warnOnce.
	//
	// A plain map, no mutex: the boot path is sequential where this is written. Checked
	// rather than assumed (2026-08-25) — the only goroutines the entrypoint starts are the
	// cmd.Wait() reapers in runtime.go / system_boot.go / nixrootwatcher.go and the
	// reachability probes, and
	// probeService takes a serviceEndpoint and a deadline, touching no Env at all.
	warnedOnce map[string]struct{}

	// packCache is the loaded pack tree LoadJailPacks last returned, valid while packKey still
	// names the inputs it was read from (CBT-D3).
	packCache []*packload.Pack
	packKey   *packCacheKey

	// bootCache is this boot pass's artifact-cache bookkeeping (bootcache.go).
	bootCache *bootCacheState
	// surfaceCache is non-nil only during ConfigurePackSurfaces, never the check probe.
	surfaceCache *surfaceCachePass
	// execInv is this boot pass's executable inventory (executableinventory.go, CBT-D9), nil outside
	// the launch_dir window.
	execInv *execInventory
	// listSkipped records each surface the render loop's `whenListed` gate left unwritten
	// this render, so `yolo check`'s read-back (EmbeddedPackSurfaces) asks the loop what it
	// did instead of deciding the condition a second way. Sequential, like warnedOnce.
	listSkipped map[manifest.SurfaceKey]bool
	// mcpWithheld records, per surface, the MCP servers capability-driven delivery took out
	// of the table that surface's derive was handed (luahook.WithheldMCPServers), so the drop
	// notice (noteDroppedManagedEntries) can tell a server that IS declared from an entry no
	// config declares. Written by the render step that runs the derive, read by the rmw write
	// below it; sequential, like warnedOnce.
	mcpWithheld map[manifest.SurfaceKey]mcpWithholding
	// remoteMCPWithheld records transport exclusions by agent; remoteMCPRendered is the
	// set of declared remote entries present in the resulting per-agent config layers.
	remoteMCPWithheld map[string]map[string]string
	remoteMCPRendered map[string][]string
	// mcpPlatformWithheld records per-surface platform-gate exclusions (OQ-BR22),
	// mcpSuperseded records per-agent BWS-D3 precedence drops (dropped -> preset), and
	// mcpPlatformDelivered records which agents received each platform-gated preset for
	// launch disclosure (§7).
	mcpPlatformWithheld  map[manifest.SurfaceKey]map[string]string
	mcpSuperseded        map[string]map[string]string
	mcpPlatformDelivered map[string][]string
	// mcpGated records, per agent, the MCP servers the requires_env gate removed from the table
	// that agent's surfaces are handed, each mapped to the variables it lacked (loadMCPTables,
	// recordMCPGated), so the drop notice can tell a declared server whose variable is unset
	// from an entry no config declares. Sequential, like warnedOnce.
	mcpGated map[string]map[string][]string
	// mcpGatedReach maps each server some table's requires_env gate removed to the agents whose
	// own table kept it (recordMCPGatedReach), so the drop notice names the step that delivers
	// it to an agent that lost it. Sequential, like mcpGated.
	mcpGatedReach map[string][]string
	// progressCfg is the rendering of the boot's slow steps (Env.progress). The zero
	// value is the line-oriented one with the default timings; a test sets
	// Immediate to see a step that finishes at once.
	progressCfg progress.Config
	// sessionEnvKeys names the keys hydrateEnvFromSessionEnvFile put into Vars from the
	// macos-user session env file — the LAUNCHED agent's environment, which carries the values
	// the credential gate scoped to that agent alongside the shared ones. loadMCPTables reads it
	// to rebuild the shared composition from the per-agent files (scopedMCPView). Nil on every
	// other boot.
	sessionEnvKeys map[string]struct{}
	// orphanFS is where the orphan finders read and the removal act unlinks
	// (orphanFiles): nil, the plain filesystem, everywhere but the macos-user bootstrap's
	// catalog step, which installs one confined beneath roots on the workspace sidecar
	// (catalogConfinedOrphans) for as long as the step runs.
	orphanFS orphanFS
}

// genStepFailure records a fatal config-generator failure (A12), collected rather than returned
// immediately so a single boot reports every broken step: the failure err of the generator step
// label, which was doing about:
// the refusal's line ("<label>: <err>") and its structured record (bootrefusal.go).
func (e *Env) genStepFailure(label string, about genAbout, err error) {
	about.doing = stepDoing(label, about)
	lead := label
	if about.doing != "" {
		lead = about.doing
		if about.pack != "" {
			lead += " (pack " + about.pack + ")"
		}
	}
	e.genFailures = append(e.genFailures, lead+": "+err.Error())
	e.note("boot step " + label + " failed: " + err.Error())
	e.genRecords = append(e.genRecords, genFailureOf(e, label, about, err))
}

// GenFailures returns the accumulated fatal generator failures, in order.
func (e *Env) GenFailures() []string { return e.genFailures }

// serviceRefusal is one entry of Env.serviceRefusals: msg is the one-line summary the boot's
// final refusal lists (what, and why), and hatchable says whether
// paths.AllowUnreachableServicesEnv would have let the boot past it.
type serviceRefusal struct {
	msg       string
	hatchable bool
}

// refuseService records a fatal refusal about a service this jail needs. Collected like
// genFailure, so every step still runs and one boot reports every problem.
func (e *Env) refuseService(msg string, hatchable bool) {
	e.serviceRefusals = append(e.serviceRefusals, serviceRefusal{msg: msg, hatchable: hatchable})
}

// markNotReady records that the readiness wait reported name as not started.
func (e *Env) markNotReady(name string) {
	if e.notReadyServices == nil {
		e.notReadyServices = map[string]bool{}
	}
	e.notReadyServices[name] = true
}

// warn writes a line to e.Stderr (if set).
// These two writes are the one place in this package where discarding an error is
// structurally forced rather than merely reasonable: this IS the reporting channel, so
// there is nowhere for a report about it to go. e.Stderr is a MultiWriter over the
// terminal and boot.log, and a failure of either half is already visible in its own
// terms — a missing line on the terminal, a short boot.log.
func (e *Env) warn(msg string) {
	if e.Stderr != nil {
		_, _ = io.WriteString(e.Stderr, msg+"\n")
	}
}

// progressWithGrace is progress with the grace period set to grace when the Env's own
// rendering sets none, so the runner's per-step line can show a step at one second where the
// steps that wait on something keep the two-second default.
func (e *Env) progressWithGrace(label string, grace time.Duration) *progress.Line {
	cfg := e.progressCfg
	if cfg.Grace <= 0 && !cfg.Immediate {
		cfg.Grace = grace
	}
	return cfg.Start(e.Stderr, label)
}

// progress starts one slow boot step's progress line on e.Stderr (internal/progress).
// Always the line-oriented rendering: e.Stderr is a MultiWriter over the terminal AND
// boot.log, and a live redraw would land in the log. A step that ends within
// progress.DefaultGrace prints nothing. nil (a no-op line) when there is no stderr.
func (e *Env) progress(label string) *progress.Line {
	return e.progressCfg.Start(e.Stderr, label)
}

// warnOnce writes a line the way warn does, but at most once per Env for any given text.
//
// It exists for findings that are properties of the STAGED TREE rather than of the step that
// noticed them: the boot reads the pack tree five times (surfaces, requires, launchers, the
// bootstrap, the catalog) and every read re-derives the same skew notes, so one dropped
// contribution printed five identical warnings — a repetition that reads as five problems
// and trains the reader to skim exactly the lines that exist to be read. Deduping at the
// SINK rather than at each call site is what keeps a sixth reader from reintroducing it.
//
// Deduping by the message text is deliberate: two identical lines are, by construction, the
// same finding said twice. A caller that wants a genuine repetition on the terminal wants
// warn.
func (e *Env) warnOnce(msg string) {
	if e.warnedOnce == nil {
		e.warnedOnce = make(map[string]struct{})
	} else if _, seen := e.warnedOnce[msg]; seen {
		return
	}
	e.warnedOnce[msg] = struct{}{}
	e.warn(msg)
}

// noteOnce is warnOnce for a finding the terminal has already been told: written to the boot log
// only (note), at most once per Env for any given text. It is how a skew note the launch printed
// (packload.PackTreeEntry.Skipped) stays on the record without a second terminal line.
func (e *Env) noteOnce(msg string) {
	key := "note\x00" + msg
	if e.warnedOnce == nil {
		e.warnedOnce = make(map[string]struct{})
	} else if _, seen := e.warnedOnce[key]; seen {
		return
	}
	e.warnedOnce[key] = struct{}{}
	e.note(msg)
}

// note writes a line to the boot log ONLY, never the terminal. Use it for the
// positive record — "this check ran, and here is what it found" — that a reader of
// the log needs and a user watching a healthy launch does not. See Env.LogOnly.
func (e *Env) note(msg string) {
	// Discarded for the same structural reason as warn's write: this is the sink.
	if e.LogOnly != nil {
		_, _ = io.WriteString(e.LogOnly, msg+"\n")
	}
}

// NewEnv builds an Env from a variable map, resolving Home, MiseData, NpmPrefix,
// and GoPath with these defaults:
// - HOME: JAIL_HOME || HOME || /home/agent
// - MISE_DATA: MISE_DATA_DIR || HOME/.local/share/mise (shims appended)
// - NPM: NPM_CONFIG_PREFIX || HOME/.npm-global
// - GOPATH: GOPATH || HOME/go
func NewEnv(vars map[string]string) *Env {
	if vars == nil {
		vars = map[string]string{}
	}
	home := firstNonEmpty(vars["JAIL_HOME"], vars["HOME"], "/home/agent")
	// An empty MISE_DATA_DIR is treated the same as unset — it falls back to
	// the HOME default.
	miseData := vars["MISE_DATA_DIR"]
	if miseData == "" {
		miseData = filepath.Join(home, ".local", "share", "mise")
	}
	// The default only fires when NPM_CONFIG_PREFIX is ABSENT — an explicit
	// empty value is used verbatim, so we branch on presence.
	npmPrefix, ok := vars["NPM_CONFIG_PREFIX"]
	if !ok {
		npmPrefix = filepath.Join(home, ".npm-global")
	}
	goPath, ok := vars["GOPATH"]
	if !ok {
		goPath = filepath.Join(home, "go")
	}
	return &Env{
		Home:      home,
		MiseData:  miseData,
		NpmPrefix: npmPrefix,
		GoPath:    goPath,
		// Container defaults; the macos-user bootstrap overrides these. GNUStat
		// defaults true (the Linux container) so an Env built the normal way is
		// unchanged — the darwin path explicitly sets GNUStat=false.
		Workspace:  firstNonEmpty(vars["YOLO_WORKSPACE"], "/workspace"),
		ShimBinDir: "/bin",
		GNUStat:    true,
		Vars:       vars,
	}
}

// WorkspaceDir returns the workspace root, defaulting to the container's
// "/workspace" when Workspace is unset. Generators call this instead of
// hardcoding the literal so they are correct on a native macOS home too.
func (e *Env) WorkspaceDir() string {
	if e.Workspace == "" {
		return "/workspace"
	}
	return e.Workspace
}

// renderTarget projects this Env onto the render.Target the surface writers key on
// (env-manager plan Phase 1): the boot render is the KindJail instance of the one
// Target-parameterized renderer. The writers touch exactly these three Env fields —
// Home (surface dest), WorkspaceDir (sidecar root + ${workspace}), and Stderr
// (capture/dropped-entry notices) — so the whole of
// what a render needs from the environment is this projection; everything else
// (host bytes, the computed layer) is passed to the writers as arguments. Making the
// Target explicit here is what lets the host verbs (internal/cli) and
// `yolo host apply` render through the SAME contract instead of a hand-copied mirror.
func (e *Env) renderTarget() render.Target {
	if e.hostTarget {
		// render.Host leaves Workspace empty ON PURPOSE — a host render has no
		// per-workspace referent, which is why a ${workspace} surface is refused there
		// rather than bound to an arbitrary dir. So this must NOT pass WorkspaceDir(),
		// which would hand it the container default and make KindOf() call it a jail.
		return render.Host(e.Home, e.Stderr, e.hostOwnership)
	}
	return render.Jail(e.Home, e.WorkspaceDir(), e.Stderr).WithHomeState(e.Getenv(paths.HomeStateEnv)).WithSession(e.session)
}

// sharedRenderTarget is renderTarget without this session's redirect: where the shared copies and
// the shared sidecars are, which capture from session homes reads and writes.
func (e *Env) sharedRenderTarget() render.Target {
	if e.hostTarget {
		return e.renderTarget()
	}
	return render.Jail(e.Home, e.WorkspaceDir(), e.Stderr).WithHomeState(e.Getenv(paths.HomeStateEnv))
}

// ShimBinPath returns the directory a shim exec's the real tool from, defaulting
// to "/bin" (the container) when unset.
func (e *Env) ShimBinPath() string {
	if e.ShimBinDir == "" {
		return "/bin"
	}
	return e.ShimBinDir
}

// EnvFromOS builds an Env from the real process environment. Used by the actual
// PID-1 binary; the generators themselves take an
// explicit *Env so tests can drive a fixed matrix.
func EnvFromOS() *Env {
	vars := map[string]string{}
	for _, kv := range os.Environ() {
		for i := 0; i < len(kv); i++ {
			if kv[i] == '=' {
				vars[kv[:i]] = kv[i+1:]
				break
			}
		}
	}
	return NewEnv(vars)
}

// JailEnvFromOS is EnvFromOS for an in-jail `yolo` verb that reads the jail its boot generated
// (`yolo programs`, `yolo pack update`'s launcher refresh): the Env THIS backend's boot built.
// In a container that is EnvFromOS. In a macos-user session the boot was the darwin bootstrap,
// whose Env is DarwinEnvFrom's translation — the real workspace (the receipts and the sidecar
// live under its .yolo, and /workspace does not exist there), the macOS shim dir and BSD stat,
// — and the session says which by naming the workspace as
// YOLO_DARWIN_WORKSPACE, beside the staged pack tree (macosuser.BuildRunPlanWithDaemons).
//
// YOLO_WORKSPACE is deliberately not the signal: NewEnv already honors it, and it says
// where a workspace is, not which boot built the home.
func JailEnvFromOS() *Env {
	e := EnvFromOS()
	if e.Getenv("YOLO_DARWIN_WORKSPACE") == "" {
		return e
	}
	return DarwinEnvFrom(e.Vars, e.Home)
}

// Getenv "").
func (e *Env) Getenv(key string) string { return e.Vars[key] }

func (e *Env) Lookup(key string) (string, bool) {
	v, ok := e.Vars[key]
	return v, ok
}

// --- Path constants (home-relative) ---

// GeneratedBinDir is HOME/.yolo/bin — the parent of every directory of yolo-GENERATED
// executables in the jail, and the single bind-mount ANCHOR behind them.
//
// It gathers them in the FILESYSTEM only, and nothing may ever put this parent on PATH.
//
// ⚠ THE REASON CHANGED WITH B2, and this comment gave the old one until 2026-09-09. The two
// children were once at opposite ENDS of PATH (blockers first, launchers last), so putting
// the parent on PATH would have collapsed a deliberate span. They are now ADJACENT AT THE
// HEAD — blockers first, launchers second, ahead of every install prefix — and the rule
// survives for a sharper reason: the parent holds both, so a launcher reached through it
// would be reachable from the BLOCKERS' position, which is the one precedence relation
// interception depends on. See BlockDir and LaunchDir, and BootPath for the order itself.
//
// Mirrors the host's own <state>/bin/{wrap} shape, which is what gives the mechanisms one
// vocabulary (host-agent-environment.md OQ-6).
func (e *Env) GeneratedBinDir() string { return filepath.Join(e.Home, ".yolo", "bin") }

// BlockDir is HOME/.yolo/bin/block — the BLOCKER dir, ordered FIRST on PATH.
//
// It holds only what GenerateShims writes: the blocked-tool blockers (`grep`, `find`, …)
// generated from YOLO_BLOCK_CONFIG. Interception is their entire job, so preceding the
// real binary is a requirement, not a convenience.
//
// Lazy INSTALLERS live in LaunchDir instead (see there for why the split exists).
//
// It was HOME/.yolo-shims until 2026-08-30. The rename retires the word "shim", which had
// come to name this dir in AGENTS.md while colloquially naming the host's launch wrappers
// — three mechanisms, two of them sharing a word.
func (e *Env) BlockDir() string { return filepath.Join(e.GeneratedBinDir(), "block") }

// LiveDir is HOME/.yolo/bin/live — the read-only live-programs anchor ordered SECOND on
// PATH (LPU-D4), immediately after BlockDir and ahead of LaunchDir. On Podman it is
// bind-mounted :ro from the host's per-launch live-programs directory so `yolo pack upgrade`
// can atomically rename(2) upgraded [[program]] binaries into PATH without restarting the
// jail.
func (e *Env) LiveDir() string { return filepath.Join(e.GeneratedBinDir(), "live") }

// LaunchDir is HOME/.yolo/bin/launch — the lazy-INSTALLER/UPDATER dir, ordered SECOND on
// PATH since B2 (docs/reference/program-delivery/evergreen-and-updates.md, OQ-PD12a), immediately after
// BlockDir and AHEAD of every install prefix.
//
// Blockers and lazy installers used to share ~/.yolo-shims because both are "a script
// named after a binary, early on PATH". They are not the same mechanism, and conflating
// them was a live defect: a pack declaring `program fzf` wrote ~/.yolo-shims/fzf, which
// PRECEDED the image's perfectly good /bin/fzf, and the launcher only ever execs
// $NPM_CONFIG_PREFIX/bin/<bin> — it never consults PATH — so it exited 1. Declaring a
// dependency honestly BROKE it.
//
// THE FIRST FIX WAS THIS DIR'S POSITION, AND IT COST THE UPDATE. Ordering it after /bin
// made the shadowing unrepresentable — and also put it after $NPM_CONFIG_PREFIX/bin and
// $HOME/.local/bin, which is where the launcher INSTALLS. So the launcher mediated the
// cold start and was never reached again: the lazy install worked exactly once and the
// hourly update in the same script stopped running (measured: claude.stamp untouched for
// nine days, nineteen before that — OQ-PD8). Evergreen (OQ-PD12) needs every invocation
// to reach the launcher, so the dir moved ahead of the prefixes and the shadowing
// protection moved to a GENERATION-TIME check: no launcher is written for a name the
// image or a declared mise tool already provides (launchercollision.go).
//
// The trade is now the opposite one, and it is the honest cost §3.5 names: shadowing a
// baked binary is EXPRESSIBLE again — a bug in the check would produce it — where before
// it could not happen at all. A tool the IMAGE bakes still wins over a pack's declared
// version, because the check declines to write the launcher; no shipped pack collides
// today (the six agent CLIs are not in flake.nix's corePackages/fullPackages), and that
// is still the case to re-check when baking a package whose name a pack also claims.
//
// Like BlockDir it lives under the bind-mount ANCHOR at HOME/.yolo/bin (mounted from
// <ws>/.yolo/home/yolo-bin under a read-only /home/agent), so it is cleared
// CONTENTS-ONLY. See GenerateShims.
//
// It was HOME/.yolo-launchers until 2026-08-30; see BlockDir for the rename's reason.
func (e *Env) LaunchDir() string { return filepath.Join(e.GeneratedBinDir(), "launch") }

// PrivateClientDir holds only a bound jail's private HTTP client launchers (PrivateHTTPClientsEnv),
// each the same bootstrap as its LaunchDir copy. It is on NO BootPath: a bound session's activation
// moves it to the PATH's front AFTER mise's own prepends (privateClientPathShell), so a project mise
// tool that also installs the bound name cannot resolve ahead of it, while every ordinary
// program keeps the order BootPath gives it.
func (e *Env) PrivateClientDir() string { return filepath.Join(e.GeneratedBinDir(), "private") }

// FloorPendingDir holds one record per npm launcher whose declared Node floor nothing met when
// it was generated (writeFloorPending, AR-L5), for the provisioning stage to finish once it has
// installed a satisfying node. Under the same anchor as LaunchDir, cleared with it, and on no
// PATH: a record is data, never a program.
func (e *Env) FloorPendingDir() string { return filepath.Join(e.GeneratedBinDir(), "floor-pending") }

// MiseShims is MISE_DATA/shims.
func (e *Env) MiseShims() string { return filepath.Join(e.MiseData, "shims") }

// NpmBin is NPM_PREFIX/bin.
func (e *Env) NpmBin() string { return filepath.Join(e.NpmPrefix, "bin") }

// GoBin is GOPATH/bin.
func (e *Env) GoBin() string { return filepath.Join(e.GoPath, "bin") }

// McpWrappersBin is HOME/.local/bin/mcp-wrappers.
func (e *Env) McpWrappersBin() string {
	return filepath.Join(e.Home, ".local", "bin", "mcp-wrappers")
}

// BashrcPath is HOME/.bashrc.
func (e *Env) BashrcPath() string { return filepath.Join(e.Home, ".bashrc") }

// CopilotDir is HOME/.copilot.
func (e *Env) CopilotDir() string { return filepath.Join(e.Home, ".copilot") }

// GeminiDir is HOME/.gemini. The `gemini` AGENT was removed (A1), but this tree
// is still live: the whole of it is agy's (Google Antigravity CLI) workspace
// state, and agy's config dir is its antigravity-cli subdir. Kept for AgyDir, not
// for gemini.
func (e *Env) GeminiDir() string { return filepath.Join(e.Home, ".gemini") }

// AgyDir is HOME/.gemini/antigravity-cli — the dir the agy pack renders the
// Google Antigravity CLI's settings.json and mcp_config.json into
// (packs/agy/pack.json). It is NOT agy's whole state: agy also writes
// ~/.gemini/config, so the pack's state contribution is all of ~/.gemini
// (docs/reference/agent-credentials.md).
func (e *Env) AgyDir() string { return filepath.Join(e.GeminiDir(), "antigravity-cli") }

// ClaudeDir is HOME/.claude.
func (e *Env) ClaudeDir() string { return filepath.Join(e.Home, ".claude") }

// ClaudeHostSettingsSnapshotPath is HOME/.claude/yolo-host-synced-settings.json.
func (e *Env) ClaudeHostSettingsSnapshotPath() string {
	return filepath.Join(e.ClaudeDir(), "yolo-host-synced-settings.json")
}

// PiHostSettingsSnapshotPath is HOME/.pi/agent/yolo-host-synced-settings.json
// .
func (e *Env) PiHostSettingsSnapshotPath() string {
	return filepath.Join(e.PiDir(), "yolo-host-synced-settings.json")
}

// ClaudeSharedCredentialsDir is HOME/.claude-shared-credentials.
func (e *Env) ClaudeSharedCredentialsDir() string {
	return filepath.Join(e.Home, ".claude-shared-credentials")
}

// ClaudeJSONPath is HOME/.claude.json (user-scoped MCP config).
func (e *Env) ClaudeJSONPath() string { return filepath.Join(e.Home, ".claude.json") }

// OpencodeDir is HOME/.config/opencode.
func (e *Env) OpencodeDir() string { return filepath.Join(e.Home, ".config", "opencode") }

// PiDir is HOME/.pi/agent.
func (e *Env) PiDir() string { return filepath.Join(e.Home, ".pi", "agent") }

// CodexDir is HOME/.codex.
func (e *Env) CodexDir() string { return filepath.Join(e.Home, ".codex") }

// MiseConfigDir is HOME/.config/mise.
func (e *Env) MiseConfigDir() string { return filepath.Join(e.Home, ".config", "mise") }

// LocalBin is HOME/.local/bin.
func (e *Env) LocalBin() string { return filepath.Join(e.Home, ".local", "bin") }

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

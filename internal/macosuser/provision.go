package macosuser

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/provision"
)

// provision.go is macos-user's PROVISIONING STAGE — half two of
// docs/reference/macos-user-provisioning.md: the imperative step every other backend runs
// inside its jail, run here as a third privileged step between the bootstrap and the
// agent (orchestrator.go).
//
// ⚠ IT IS A NEW CONFINED STEP, NOT A PORT, and the two halves of that sentence are the
// two things to check when reading this file.
//
// NEW: the step did not exist. macos-user ran the darwin bootstrap (yolo's own
// generators, installing nothing) and then the agent, so `mise_tools` and `lsp_servers`
// rendered config and installed nothing at all.
//
// CONFINED: the bootstrap runs OUTSIDE Seatbelt — READ OFF ITS ARGV, which is
// `sudo --user=… /usr/bin/env -i … darwin-bootstrap` with no sandbox-exec
// (macosuser/runplan.go); this used to be dated as a 2026-09-11 measurement, and it is a
// source reading, available from Linux and never run on a Mac — and that is
// tolerable only because it executes yolo's own code against a sealed staged tree the guest cannot write
// (the design's principle P4). THE STAGE RUNS VENDOR CODE: `npm install` postinstall
// hooks and mise plugins. The container runs that inside the jail, so running it
// unconfined here would be a regression the container never had. It therefore runs under
// `sandbox-exec -f <profile>` with the SAME session profile the agent gets — already
// installed before the bootstrap (orchestrator.go), so nothing new has to exist for the
// stage to be confined, and a separately-launched sandbox-exec is not the nested-profile
// case Seatbelt refuses.
//
// ⚠ WHAT "CONFINED" DOES AND DOES NOT BUY, measured on hardware 2026-09-11 and worth
// stating where the stage is built rather than only in the design: two vendor installers
// run under this very profile still reached into yolo's generated files (one appended a
// PATH export to .bashrc/.zshrc/.zprofile/.bash_profile; another prompted on /dev/tty and
// waited for a human). Seatbelt was working — the sandbox home is supposed to be writable
// and the tty is the launch's own. Confinement bounds what the stage can reach OUTSIDE
// the sandbox; it is not a promise about the sandbox home.

// ProvisionSetup returns the stage body for this backend: FIVE of provision's seven steps (the
// mise tool-skills refresh, StepToolSkills, is one of them: design §7, the confined stage and never
// the privileged bootstrap).
//
// What is dropped, and why each is a decision rather than an omission:
//
//   - StepPruneStore is gated on YOLO_STORE_PRUNE_OK, which the container's launcher sets
//     only after proving no other jail is live. This backend computes no such proof, so
//     the step would be permanently inert — carrying it would be a line that reads like a
//     feature and is one only on the other backend.
//   - StepRunVenvPrecreate is Linux-absolute (/workspace, /bin/python3), so on a Mac it
//     would exit 0 having done nothing, every launch. Nothing generates that script here
//     either (entrypoint.GenerateDarwinBootstrapScript states the same reason).
//
// `bootstrapScript` is the ABSOLUTE path of the generated script — this backend has no
// bind to reach it through at ~/.yolo-bootstrap.sh, and deliberately writes it into the
// workspace sidecar instead (entrypoint.DarwinBootstrapScriptPath).
//
// The bootstrap runs whether or not `mise install` succeeded (provision.Stage, AR-L4), as on
// the container: a workspace's broken mise.toml must not be what skips the Node floor check.
func ProvisionSetup(bootstrapScript string, color bool) string {
	return provision.Stage(
		[]string{
			provision.StepAnnounceMiseInstall(color),
			provision.StepMiseInstall,
			provision.StepToolSkills(`"$PWD"`, ""),
		},
		[]string{
			provision.StepAnnounceBootstrap(color),
			provision.StepRunBootstrapAt(bootstrapScript),
		},
	)
}

// ProvisionScript wraps ProvisionSetup in the shared tee-to-log + PROVISIONING FAILED
// wrapper, rooted at the REAL workspace's .yolo sidecar.
//
// That rebinding is the whole of step 9. The log path was a constant rooted at the
// container's fixed /workspace bind; the reader that decides whether the agent's briefing
// shows a "provisioning failed" banner (jailcontent.ReadProvisioningFailed) has always
// resolved it from the host's workspace instead. On the container the bind makes those
// two paths one file; here there is no bind, so the emitter has to name the real path or
// the record lands somewhere nothing reads. Both now come from provision.StartupLog.
//
// THE SAME WRAPPER MEANS THE SAME REFUSAL. A bootstrap that exits provision.RefusedStatus (a
// selected pack's Node floor nothing satisfies, docs/reference/agent-program-runtimes.md OQ-AR3)
// has that status passed through here exactly as in the container, and runProvisionStage
// (orchestrator.go) stops the launch on it. The bootstrap is already this backend's LAST step,
// which is what keeps a refusal from skipping anything else ProvisionSetup runs.
//
// `color` decides only whether the console failure line is red (provision.Script says why the
// caller decides); BuildRunPlan passes the NO_COLOR half of the one gate over the env the
// sandbox will run in.
func ProvisionScript(workspace, bootstrapScript string, color bool) string {
	return provision.Script(provision.StartupLog(workspace), ProvisionSetup(bootstrapScript, color), color)
}

// ProvisionArgv builds the stage's privileged argv:
//
//	/usr/bin/sudo -n --user=<sb> /usr/bin/env -i YOLO_BYPASS_SHIMS=1 <env…> \
//	    /usr/bin/sandbox-exec -f <profile> -- /bin/bash -c <script>
//
// ⚠ NO `--login`, AND THAT IS A CORRECTNESS REQUIREMENT RATHER THAN A PREFERENCE.
// `sudo -i` does not execve the argv it is given: per sudo(8) it CONCATENATES the command
// and its arguments, backslash-escaping every character except alphanumerics, underscores,
// hyphens and DOLLAR SIGNS, and hands the result to a login shell. Measured on hardware
// 2026-09-11 through the launch argv, which does carry the flag:
//
//	bash -lc $'echo A\necho B'          printed  Aecho B    (the newline became a
//	                                              `\`-continuation and was removed)
//	bash -lc 'X=inner; echo got=$X'     printed  got=       ($X was unescaped, so the
//	                                              intermediate login shell expanded it)
//
// Neither failure is an error: the wrong command runs and exits 0. This script is dense
// with `$` — "$_prc", "${PIPESTATUS[0]}", "$(date …)", "$MISE_DATA_DIR" — so forwarding it
// through `--login` would have the outer shell expand every one of them against an empty
// environment before the inner shell ever saw the text. The stage would report success
// having provisioned nothing, which is the exact failure mode the startup log exists to
// make impossible.
//
// THE STAGE ROUTED AROUND IT FIRST; THE LAUNCH ARGV WAS FIXED ON 2026-09-12 and no argv in
// this backend carries the flag any more. The stage took the BOOTSTRAP argv's shape, which
// has never had it: `/usr/bin/sudo -n --user=… /usr/bin/env -i …`, the run-as rule's shape
// (RunAsSandboxArgv). That cost nothing, because the login
// shell's rc work is discarded by the very next word in every one of these argvs —
// `/usr/bin/env -i` wipes the environment it just built — and the PATH the stage actually
// runs with is the explicit `PATH=` in the env list below, the same value SandboxPath gives
// the agent.
//
// That same reading is what retired the flag on the launch argv, where it had been kept for
// a reason that turned out not to hold: the login rc files it runs were believed to be what
// re-prepend PATH after macOS path_helper (OQ-1), but `env -i` discards them there too, and
// the re-prepend OQ-1 measures happens in the user's own downstream `bash -lc` inside the
// sandbox. Measured both ways on hardware 2026-09-12. PlanInvariants pins the absence on
// all of them.
//
// YOLO_BYPASS_SHIMS is set in the ENVIRONMENT rather than inside an `sh -c '…'` prefix the
// way the container spells it. Two things follow: the whole stage process bypasses the
// blocked-tool shims — which it must, since the bootstrap script runs `find`
// (shell.go:445) and the guardrails pack blocks that one UNCONDITIONALLY. Not `grep`: its
// blocker is flag-gated on the recursive spellings, so the script's `grep -qxF` passes
// through untouched
// and the guardrails pack refuses both with exit 127 — while the agent, a separate
// process, does not; and the script is free to embed an absolute path without nesting
// quotes inside a single-quoted `sh -c`.
func ProvisionArgv(runAs RunAs, script, profilePath, envFile string,
	workspace, user, home string, pathPrefix []string, guestBinDir string) []string {
	if user == "" {
		user = SandboxUser
	}
	if home == "" {
		home = SandboxHome()
	}
	out := runAs.Argv(false, "-i", "YOLO_BYPASS_SHIMS=1")
	// The AGENT'S OWN environment, from the same function the launch argv uses — now the
	// identity quartet plus the session env file's PATH, with the composed values inside
	// the file (envfile.go). The stage installs into the prefixes the agent resolves
	// through (~/.npm-global, ~/.local, the mise store named by MISE_DATA_DIR), so a stage
	// that composed its environment separately could install into a prefix the agent never
	// looks in — and the two spellings would be free to drift apart one key at a time.
	//
	// ⚠ THE STAGE NEEDS THE COMPOSED VALUES AS MUCH AS THE AGENT DOES: `mise install` and
	// the bootstrap script read registry tokens and proxy settings out of env_sources, so
	// wrapping it in the env-file reader is not belt-and-braces — a stage that skipped the
	// wrap would install against a different environment than the agent then runs in.
	out = append(out, sandboxEnvPairs(runAs.homes(home), runAs.user(user), sandboxPathForHomes(runAs.homes(home), pathPrefix, guestBinDir), envFile)...)
	if profilePath != "" {
		out = append(out, "/usr/bin/sandbox-exec", "-f", profilePath, "--")
	}
	if guestBinDir == "" {
		guestBinDir = filepath.Dir(StagedYoloPath(""))
	}
	miseActivate := "eval \"$(mise env -s bash)\" 2>/dev/null; for _d in \"$HOME/.yolo/bin/launch\" \"$HOME/.yolo/bin/live\" \"$HOME/.yolo/bin/block\"; do _p=\":$PATH:\"; _p=\"${_p//\":$_d:\"/:}\"; _p=\"${_p#:}\"; PATH=\"$_d:${_p%:}\"; done; unset _d _p; export PATH\n"
	out = append(out, ExecWithEnvFile(envFile, []string{"/bin/bash", "-c",
		provisionInWorkspace(workspace, miseActivate+guestBinCheck(guestBinDir)+script)})...)
	return out
}

// guestBinCheck is the stage's first command: is `yolo` on its PATH? Every log write in the
// stage is `yolo internal log-append`, and the only yolo the stage's PATH reaches is the one in
// this session's staged command directory (guestBinDir, GuestSessionBinDir). Without the check,
// a missing yolo failed the first log write with `command not found` and stopped the launch as
// "Provisioning log could not be written … repair workspace .yolo permissions or free disk
// space", which names neither the cause nor a step that helps (lab report 2026-11-13 §3). It
// exits provision.StageYoloMissingStatus, which runProvisionStage turns into the stop that does.
func guestBinCheck(guestBinDir string) string {
	return `command -v yolo >/dev/null 2>&1 || { printf "yolo is not on the provisioning stage's PATH: ` +
		`this session's staged command directory %s does not hold a yolo the sandbox can run.\n" ` +
		shQuote(guestBinDir) + ` >&2; exit ` + strconv.Itoa(provision.StageYoloMissingStatus) + "; }\n"
}

// provisionInWorkspace starts script in the workspace. The stage's `mise ls --missing` and
// `mise install` find their config upward from the cwd, so the stage must run where the
// container's does (--workdir /workspace), and a crossing into the sandbox account starts in `/`
// (real.go's commandFor), never in the launcher's cwd. A cd that fails ends the stage rather than
// provisioning against no config and reporting success.
func provisionInWorkspace(workspace, script string) string {
	if workspace == "" {
		return script
	}
	return "cd -- " + shQuote(workspace) + " || exit 1\n" + script
}

// ProvisionBootstrapScript is where this workspace's generated bootstrap script lives —
// the value both the generator (entrypoint.GenerateDarwinBootstrapScript, through the
// sidecar it is handed) and the stage argv resolve to.
func ProvisionBootstrapScript(home string) string {
	return entrypoint.DarwinBootstrapScriptPath(home)
}

// ProvisionNeeded reports whether this config gives the stage anything to do.
//
// THE SKIP RULE, and its point is that `yolo -- bash` in a workspace that declares no
// tools pays nothing: no third privileged step, no sudo, no `mise install` against an
// empty config. `mise_tools` is the one imperative surface this backend delivers.
//
// `lsp_servers` is NOT one any more. It used to count, because a recipe table mapped three
// server names to packages the generated script installed; that table is deleted
// (docs/reference/mcp-configuration.md#oq-lsp1) and yolo now installs no LSP server on any
// backend. The key only renders config — Claude's generated plugin, host-side, and
// Copilot's projection — so starting a privileged stage for it would be one that does
// nothing.
//
// A DECLARED NODE FLOOR THE HOST CANNOT SHOW MET IS ONE (docs/reference/agent-program-runtimes.md
// AR-L3), which floors carries. The floor's eager install and its refusal live in the generated
// bootstrap, so before AR-L3 they ran here only when `mise_tools` happened to start a stage: a
// workspace selecting a floor-declaring pack with no `mise_tools` got neither. Counting EVERY
// declared floor would charge each such launch a privileged stage for a node the package floor
// usually supplies already, so the caller counts only a floor the host could not show met
// (FloorStage) — and fails toward the stage, which checks again.
func ProvisionNeeded(cfg *jsonx.OrderedMap, floors FloorStage) bool {
	if floors.Needed() {
		return true
	}
	mise := config.MergeMiseTools(cfg)
	return mise != nil && mise.Len() > 0
}

// ProgramReadinessStage is the host's answer to whether selected launcher-backed programs
// are already present in the sandbox account's install prefixes. Missing and Unknown both
// start the confined stage; only a positive proof of every program being present skips it.
// Disabled records that the host deliberately made no presence check, so a plan cannot present
// an empty result as proof that every selected program is installed.
type ProgramReadinessStage struct {
	Missing  []string
	Unknown  string
	Disabled bool
	// Probes is each selected program as the host found it (entrypoint.ProgramReadinessProbes), for
	// the no-op fast path's receipt (provisionstate.go). Empty when the host made no probe.
	Probes []entrypoint.ProgramProbe
}

// Needed reports whether the host needs the stage to establish program readiness.
func (p ProgramReadinessStage) Needed() bool { return len(p.Missing) > 0 || p.Unknown != "" }

// FloorStage is the host's answer to AR-L3's question, "does a declared Node floor start the
// stage?", composed by the orchestrator (floorStageFor) and handed to the pure plan builder.
// The zero value starts nothing: no floor declared, or every declared floor shown met.
type FloorStage struct {
	// Unmet is each declared floor no candidate the host can read was shown to meet
	// (entrypoint.PackageFloorMeets), sorted.
	Unmet []string
	// Unknown is why the host could not read which floors the staged packs declare, "" when it
	// could. A host that cannot answer starts the stage, whose bootstrap asks again.
	Unknown string
}

// Needed reports whether this answer starts the stage.
func (f FloorStage) Needed() bool { return len(f.Unmet) > 0 || f.Unknown != "" }

// Reason is the dry run's words for why a floor starts the stage, "" when none does.
func (f FloorStage) Reason() string {
	switch {
	case f.Unknown != "":
		return "the staged packs' Node floors could not be read on the host (" + f.Unknown + ")"
	case len(f.Unmet) > 0:
		return "Node floor " + strings.Join(f.Unmet, ", ") + " not shown met by a node the host can read"
	}
	return ""
}

// floorStageFor is AR-L3's host-side check: the floors the staged pack tree at packRoot declares
// (entrypoint.DeclaredNodeFloorsAt, the tree this launch's bootstrap renders from), each asked of
// met, which reads the package-floor candidates on the sandbox's PATH. A nil met answers no for
// every floor, and an unreadable tree is Unknown: both start the stage.
func floorStageFor(packRoot string, met func(floor string) bool) FloorStage {
	floors, err := entrypoint.DeclaredNodeFloorsAt(packRoot)
	if err != nil {
		return FloorStage{Unknown: err.Error()}
	}
	var out FloorStage
	for _, floor := range floors {
		if met == nil || !met(floor) {
			out.Unmet = append(out.Unmet, floor)
		}
	}
	return out
}

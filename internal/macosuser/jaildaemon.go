package macosuser

// jaildaemon.go is the GUEST HALF of the loophole lifecycle on this backend: the in-jail
// binaries a declared `jail_daemon.cmd` names, staged into the sandbox's own prefix, and the
// one supervisor that runs the declared daemons inside the Seatbelt profile
// (docs/reference/macos-user-nix-and-features.md, "The jail daemons run in the sandbox").
//
// # The two rulings this builds (docs/reference/declaration-parity.md, 2026-09-28)
//
// The maintainer's principle, which both follow from: "if you would have run it on the host
// before, it runs on the host. If you would have run it in the jail container, you run it on
// the guest."
//
//   - OQ-DP8 — the in-jail binaries are built for darwin into the flake bundle as
//     bin/darwin-<arch> (flake.nix guestBinaries, scripts/stage-source-bundle.sh
//     GUEST_BINARIES) and staged by StageGuestSessionCommands into this session's immutable child
//     under the existing scoped GuestBinDir root. The child is the guest counterpart of a
//     container's /opt/yolo-jail/bin and is on no host PATH. A declared `cmd` runs exactly as
//     declared: the supervisor resolves `yolo-jaild` on this session's PATH, with no argv[0]
//     rewrite and no generated shim.
//   - OQ-DP9 — the daemons run CONFINED: the supervisor's argv is the run-as rule → env -i →
//     sandbox-exec -f <the session profile> → the env-file reader → `yolo-jaild supervise`,
//     the same four layers the agent and the provisioning stage run under, as the sandbox
//     account. Callers authenticate with the launch's caller tokens (NC-D2), which reach the
//     supervisor in a host-owned 0600 file only that account is granted read on — this
//     backend has no network isolation, so the file's ownership and ACE are the boundary.
//
// # The loophole clients the agent runs (the same ruling, one step over)
//
// OQ-DP8's principle covers the CLIENTS too: `yolo-serial`, `yolo-ps` and `yolo-log` would have
// run in the jail container, so they run on the guest. They are staged with yolo-jaild in the
// session's immutable child (GuestBinaries), whenever the session env carries an endpoint one
// of them reads (GuestClients), and resolve on the agent's PATH, which the launch derives from
// that child. A launch with neither a daemon nor such an endpoint stages no guest helpers, so a
// checkout launch never builds `.#guestPrefix` for nothing.
//
// # What a guest does NOT run
//
// The launch decides which of the composed daemons run here (internal/loopholes'
// JailDaemonsRunIn); this package receives only the ones that do, as the payload inside
// JailDaemons.Env. It never classifies, so the prediction `yolo check` makes and the payload
// this runs cannot be two different selections.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/nativehome"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/supervisor"
)

// guestBinLeaf is the state-dir subdir holding the guest's binaries — the sandbox's
// counterpart of the container's /opt/yolo-jail/bin.
const guestBinLeaf = "bin"

// jailDaemonsEnv is the supervisor's input: the YOLO_JAIL_DAEMONS payload, one JSON list
// internal/supervisor.ParseEnv reads (internal/loopholes.JailDaemonPayload is its one writer).
const jailDaemonsEnv = "YOLO_JAIL_DAEMONS"

// JaildName is the in-jail daemon dispatcher: the supervisor and every in-jail daemon.
const JaildName = "yolo-jaild"

// GuestClient is one in-jail loophole CLIENT the guest runs: the binary, the loophole whose
// host daemon it dials, and the endpoint variable it reads that daemon's endpoint file from.
//
// The variable is the CLIENT'S OWN CONTRACT (paths.SerialEndpointEnv is what cmd/yolo-serial
// reads, paths.HostProcessesEndpointEnv what cmd/yolo-ps reads), and it is the key the launch
// stages the guest set on: a session env carrying it is a session whose agent may run the
// client. Keying on the variable rather than on the config means the launch stages a client
// exactly when its host daemon published, which is the only time the client has anything to
// dial (the run pipeline sets an endpoint variable only for a service that started).
type GuestClient struct {
	Binary      string
	Loophole    string
	EndpointEnv string
}

// GuestClients are the in-jail loophole clients a guest stages, one per loophole that runs on a
// Mac. yolo-cglimit and yolo-journalctl are not here: their loopholes declare
// `platforms: ["linux"]`, so no macos-user launch publishes an endpoint either could dial
// (internal/cli/run's backendlimits.go tells the agent so).
var GuestClients = []GuestClient{
	{Binary: "yolo-serial", Loophole: "serial", EndpointEnv: paths.SerialEndpointEnv},
	{Binary: "yolo-ps", Loophole: "host-processes", EndpointEnv: paths.HostProcessesEndpointEnv},
	{Binary: "yolo-log", Loophole: "macos-log", EndpointEnv: paths.MacosLogEndpointEnv},
}

// GuestBinaries is the guest's darwin in-jail set — only what a guest actually RUNS. It is a
// subset of flake.nix's shippedBinaries and one of three spellings of the same list
// (flake.nix guestBinaries, stage-source-bundle.sh GUEST_BINARIES), pinned together by
// guestbundle_test.go.
//
// yolo-jaild, the supervisor and every in-jail daemon, then each GuestClients binary. `yolo`
// is staged in the same child from the running host binary by StageGuestSessionCommands, and
// yolo-entrypoint is not needed (the guest bootstrap is `yolo internal darwin-bootstrap`).
//
// ONE SET, STAGED WHOLE. A launch that needs any of it stages all of it in its session child
// (StageGuestSessionCommands), because the members come from one source directory and cost one
// copy each; splitting the staging per member could let a child contain a mixed bundle.
var GuestBinaries = func() []string {
	out := []string{JaildName}
	for _, c := range GuestClients {
		out = append(out, c.Binary)
	}
	return out
}()

// GuestClientsIn returns the GuestClients whose endpoint or zero-grant refusal variable one of
// envs carries with a non-empty value, in GuestClients' order: the clients this launch's sandbox
// can use. A nil env carries nothing.
func GuestClientsIn(envs ...*jsonx.OrderedMap) []GuestClient {
	var out []GuestClient
	for _, c := range GuestClients {
		noGrantEnv := paths.LoopholeNoGrantEnv(c.Loophole)
		for _, env := range envs {
			if env == nil {
				continue
			}
			if v, ok := env.Get(c.EndpointEnv); ok && asStr(v) != "" {
				out = append(out, c)
				break
			}
			if noGrantEnv != "" {
				if v, ok := env.Get(noGrantEnv); ok && asStr(v) != "" {
					out = append(out, c)
					break
				}
			}
		}
	}
	return out
}

// guestClientNames is the clients' binaries, for a plan field and a message.
func guestClientNames(clients []GuestClient) []string {
	var out []string
	for _, c := range clients {
		out = append(out, c.Binary)
	}
	return out
}

// guestClientPhrase names each client with its loophole, for a refusal or a disclosure:
// "yolo-serial (the serial loophole's client)".
func guestClientPhrase(clients []GuestClient) string {
	parts := make([]string, 0, len(clients))
	for _, c := range clients {
		parts = append(parts, c.Binary+" (the "+c.Loophole+" loophole's client)")
	}
	return strings.Join(parts, ", ")
}

// GuestBinDir is the existing scoped root for guest executables. Each live session receives a
// private child keyed by the bundle identity and session token; GuestSessionBinDir names it.
func GuestBinDir(sd string) string {
	if sd == "" {
		sd = stateDir
	}
	return filepath.Join(sd, guestBinLeaf)
}

// GuestBinaryPath is a path under the scoped guest-bin root, used by non-session staging helpers.
func GuestBinaryPath(name, sd string) string { return filepath.Join(GuestBinDir(sd), name) }

// PrebuiltGuestBinDir is the per-arch guest directory a flake bundle ships, if the resolved
// flake source has one: <root>/bin/darwin-<GOARCH>. The same bundle-format spelling as
// flake.nix's guestPrebuiltDir and stage-source-bundle.sh's layout.
//
// goruntime.GOARCH rather than a probe: this is the binary the running host yolo stages for a
// sandbox on the same Mac, so the guest's arch is this process's.
func PrebuiltGuestBinDir(root string) string {
	return filepath.Join(root, "bin", "darwin-"+goruntime.GOARCH)
}

// GuestSessionBinDir is this launch's private guest executable directory. Its direct-child name
// carries both the selected bundle identity and this launch's token, while remaining under the
// existing scoped GuestBinDir root.
func GuestSessionBinDir(bundleIdentity, sessionID, sd string) string {
	if sd == "" {
		sd = stateDir
	}
	return filepath.Join(GuestBinDir(sd), sessionBinLeaf(bundleIdentity, sessionID))
}

func sessionBinLeaf(bundleIdentity, sessionID string) string {
	if sessionID == "" {
		sessionID = SessionPlaceholder
	}
	if !nativehome.ValidID(sessionID) {
		if sessionID == SessionPlaceholder {
			sessionID = "session"
		} else {
			sum := sha256.Sum256([]byte(sessionID))
			sessionID = hex.EncodeToString(sum[:8])
		}
	}
	if !validGuestBundleIdentity(bundleIdentity) {
		sum := sha256.Sum256([]byte(bundleIdentity))
		bundleIdentity = hex.EncodeToString(sum[:])
	}
	return sessionID + "-" + bundleIdentity
}

// SessionGuestBinOf is the inverse of GuestSessionBinDir for a binary the sandbox resolved: it
// returns the session child holding binaryPath, which must be exactly
// <GuestBinDir(sd)>/<session>-<identity>/<name>, with a real 16-hex session token (never the
// placeholder's spelling) and a 64-hex bundle identity. A binary in the shared root itself, in a
// deeper or sibling directory, or under any other name is refused, so a caller asserting "this
// session's isolated child" cannot be satisfied by the pre-isolation shared layout.
func SessionGuestBinOf(binaryPath, name, sd string) (string, error) {
	root := GuestBinDir(sd)
	if binaryPath == "" || filepath.Clean(binaryPath) != binaryPath || !filepath.IsAbs(binaryPath) {
		return "", fmt.Errorf("%q is not a clean absolute path", binaryPath)
	}
	if filepath.Base(binaryPath) != name {
		return "", fmt.Errorf("%s is not named %s", binaryPath, name)
	}
	child := filepath.Dir(binaryPath)
	if filepath.Dir(child) != root {
		return "", fmt.Errorf("%s is not in a direct child of the guest-bin root %s", binaryPath, root)
	}
	session, identity, ok := strings.Cut(filepath.Base(child), "-")
	if !ok || !nativehome.ValidID(session) || !validGuestBundleIdentity(identity) {
		return "", fmt.Errorf("%s is not a session child (<16-hex session>-<64-hex bundle identity>)", child)
	}
	return child, nil
}

// GuestBundleIdentity reads the matched bundle's snapshot identity. Legacy bundles without one
// use a digest of their canonical source key, never a mutable shared destination.
func GuestBundleIdentity(root string) (string, error) {
	stampPath := filepath.Join(root, "yolo-build-stamp.json")
	data, err := os.ReadFile(stampPath)
	if err == nil {
		var stamp struct {
			SnapshotIdentity string `json:"snapshotIdentity"`
		}
		if err := json.Unmarshal(data, &stamp); err != nil {
			return "", fmt.Errorf("read guest bundle stamp %s: %w", stampPath, err)
		}
		if stamp.SnapshotIdentity != "" {
			if !validGuestBundleIdentity(stamp.SnapshotIdentity) {
				return "", fmt.Errorf("guest bundle stamp %s has an invalid snapshotIdentity", stampPath)
			}
			return stamp.SnapshotIdentity, nil
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("read guest bundle stamp %s: %w", stampPath, err)
	}
	return legacyGuestBundleIdentity(root), nil
}

func legacyGuestBundleIdentity(root string) string {
	key := filepath.Clean(root)
	if abs, absErr := filepath.Abs(key); absErr == nil {
		key = abs
	}
	if resolved, resolveErr := filepath.EvalSymlinks(key); resolveErr == nil {
		key = resolved
	}
	sum := sha256.Sum256([]byte("legacy-guest-source:" + key))
	return hex.EncodeToString(sum[:])
}

func validGuestBundleIdentity(identity string) bool {
	if len(identity) != sha256.Size*2 || strings.ToLower(identity) != identity {
		return false
	}
	decoded, err := hex.DecodeString(identity)
	return err == nil && len(decoded) == sha256.Size
}

// GuestSessionRemoveCommands remove only children carrying this session's existing token. The
// session ID is validated before it is embedded in the private-root glob, and a non-directory or
// symlink match fails closed rather than following a path outside GuestBinDir.
func GuestSessionRemoveCommands(sessionID, sd string) [][]string {
	if !nativehome.ValidID(sessionID) && sessionID != SessionPlaceholder {
		return nil
	}
	root := GuestBinDir(sd)
	script := `for p in "$1"/"$2"-*; do [ -e "$p" ] || [ -L "$p" ] || continue; [ -d "$p" ] && [ ! -L "$p" ] || exit 1; ` +
		chmodBin + ` -R -- u+w "$p" || exit 1; ` + rmBin + ` -rf -- "$p" || exit 1; done`
	return [][]string{{shBin, "-c", script, "yolo-remove-guest-session", root, sessionID}}
}

// StageGuestSessionCommands privately composes yolo and the optional guest helper set, seals the
// whole child, and publishes it with one fresh-inode atomic directory rename. No running session
// destination is replaced.
func StageGuestSessionCommands(selfExe, srcDir, bundleIdentity, sessionID, sd string) [][]string {
	prepare, publish := guestSessionStageCommands(selfExe, srcDir, bundleIdentity, sessionID, sd)
	return append(prepare, publish...)
}

func guestSessionStageCommands(selfExe, srcDir, bundleIdentity, sessionID, sd string) ([][]string, [][]string) {
	if selfExe == "" || (!nativehome.ValidID(sessionID) && sessionID != SessionPlaceholder) ||
		!validGuestBundleIdentity(bundleIdentity) {
		return nil, nil
	}
	root := GuestBinDir(sd)
	leaf := sessionBinLeaf(bundleIdentity, sessionID)
	final := filepath.Join(root, leaf)
	tmp := final + ".new"
	prepare := categoryDirCommands(root)
	prepare = append(prepare,
		[]string{shBin, "-c", `[ ! -e "$1" ] && [ ! -L "$1" ] || exit 1`, "yolo-guest-bin-unique", final},
		[]string{mkdirBin, "-m", "0700", tmp},
		[]string{cpBin, "-f", selfExe, filepath.Join(tmp, "yolo")},
		[]string{chmodBin, sealedBinaryMode, filepath.Join(tmp, "yolo")})
	publish := [][]string{}
	if srcDir != "" {
		for _, name := range GuestBinaries {
			dst := filepath.Join(tmp, name)
			publish = append(publish, []string{cpBin, "-f", filepath.Join(srcDir, name), dst},
				[]string{chmodBin, sealedBinaryMode, dst})
		}
	}
	publish = append(publish, []string{chmodBin, sealedBinaryMode, tmp}, []string{mvBin, "-f", tmp, final})
	return prepare, publish
}

func hasGuestSessionBinaryCopy(plan RunPlan, name string) bool {
	want := filepath.Join(plan.SessionGuestBinDir+".new", name)
	for _, cmd := range plan.StageCommands {
		if len(cmd) == 4 && cmd[0] == cpBin && cmd[2] != "" && cmd[3] == want {
			return true
		}
	}
	return false
}

// guestClientInvariants is PlanInvariants' rule for the guest clients: every GuestClients
// entry whose endpoint the session env file carries is staged, copy-then-rename, into
// GuestBinDir, and the agent's PATH carries that directory. Either half missing is a sandbox
// told where its service is with no program to dial it, which looks healthy until the agent
// types `yolo-serial` and gets `command not found`.
func guestClientInvariants(plan RunPlan) []string {
	var problems []string
	for _, c := range GuestClients {
		if v, ok := sandboxEnvFileValue(plan.EnvFileContent, c.EndpointEnv); !ok || v == "" {
			continue
		}
		if !hasGuestSessionBinaryCopy(plan, c.Binary) {
			problems = append(problems, "the session env carries "+c.EndpointEnv+" and the plan "+
				"stages no "+c.Binary+" into "+plan.SessionGuestBinDir+"; the agent would be "+
				"told where the "+c.Loophole+" loophole's daemon is and have no client to dial it")
		}
		if len(plan.LaunchArgv) > 0 {
			onPath := false
			if v, ok := argvEnvValue(plan.LaunchArgv, "PATH"); ok {
				for _, dir := range strings.Split(v, ":") {
					onPath = onPath || dir == plan.SessionGuestBinDir
				}
			}
			if !onPath {
				problems = append(problems, "the agent's PATH does not carry "+
					plan.SessionGuestBinDir+", so a staged "+c.Binary+" would not resolve")
			}
		}
	}
	return problems
}

// JailDaemons is what the run pipeline hands this backend to run in the guest.
//
// The zero value runs nothing, which is every launch whose payload names no daemon the guest
// runs — so `yolo -- bash` in a workspace with no loophole pays nothing: no binary staged, no
// file written, no supervisor.
type JailDaemons struct {
	// Env is the supervisor's composed environment, rendered into the daemon env file: the
	// YOLO_JAIL_DAEMONS payload, every caller token those daemons demand (a SCOPED one
	// included — the daemon is its consumer, and this file is read by no agent), the
	// endpoint file each dials, and the shared channel values. Composed by the run pipeline
	// (internal/cli/run's jailDaemonEnv), never here.
	Env *jsonx.OrderedMap
	// GuestBinSource is the directory the darwin guest binaries are copied from: a bundle's
	// bin/darwin-<arch>, or a `.#guestPrefix` build's bin. The orchestrator resolves it
	// (Deps.GuestBinaries) before the plan; a plan render names the prebuilt spelling.
	//
	// It is the source of the WHOLE guest set, the GuestClients included, so it is filled for a
	// launch that runs no daemon and carries a client's endpoint too, and the plan stages from
	// it when either is true. It stays on this struct, beside the payload it began with, because
	// both triggers are one directory resolved once per launch (resolveGuestBinSource).
	// GuestBundleIdentity is the selected helper bundle's snapshot identity, or the legacy source-key digest.
	GuestBundleIdentity string
	GuestBinSource      string
	// OnLaunch, when set, runs once, immediately before the session's command starts: after every
	// step that can refuse the launch (the preconditions, the nix builds, the bootstrap, the
	// provisioning stage, this supervisor's start and the host-service witness) has passed and
	// the workspace lock is released. What it returns runs once the command has exited, before
	// the supervisor stops; nil returns nothing to run. Never on a dry run, a refusal, or a launch
	// a signal ended first (the arm's Ending is asked before it). It must return promptly: the
	// session waits for it.
	//
	// The run pipeline's port relays open here (internal/cli/run's macosuserportrelay.go), so a
	// launch refused at any step, or still building its tools, publishes no port. It rides on
	// this value, which is about the guest's daemons, only because the value already crosses the
	// run pipeline's MacosUserRun seam whole, so the seam's signature does not change.
	OnLaunch func() (stop func())
}

// Names is the daemons the payload names, sorted — what the supervisor will start.
func (j JailDaemons) Names() []string {
	if j.Env == nil {
		return nil
	}
	v, _ := j.Env.Get(jailDaemonsEnv)
	var out []string
	for _, s := range supervisor.ParseEnv(asStr(v)) {
		out = append(out, s.Name)
	}
	sort.Strings(out)
	return out
}

// SandboxDaemonEnvFile is the supervisor's env file: <stateDir>/env/<key>.daemons.env, where key
// is the session's (SessionKey: <cname>.<session id>), so two sessions of one workspace never
// write, read or remove one file (sessionfiles.go).
//
// A SECOND FILE rather than the agent's session file, for the credential gate's reason: the
// agent's file carries what THAT program may see, and a scoped caller token is exported only
// to the agents whose profile selects its daemon (providers.md OQ-CN7 (c)).
// The supervisor needs every token its daemons demand, so it reads a file no agent is handed.
// Beside the session file, in the same 0700 directory with the same search ACE, and read-
// granted to the same one account.
func SandboxDaemonEnvFile(key, sd string) string {
	return sessionEnvDirFile(key, sd, ".daemons.env")
}

// SupervisorLogName is the supervisor's own log, beside the daemons' <name>.log files.
const SupervisorLogName = "supervisor.log"

// SupervisorLogPath is where the guest's supervisor sends its own stdout and stderr, as the
// HOST sees it: <home>/.local/state/yolo-jail-daemons/supervisor.log, where home is the
// workspace home the launch bound (the setup's, .yolo/setups/<setup>/home, since slice 6a-ii).
// That is the directory the daemons' own logs land in (supervisor.LogDir, paths.JailDaemonLogsRel
// under HOME), since HOME is the workspace home in both modes (MMP-D5, MMP-D25). Spelled from that
// home so the file the guest writes and the file the launch reads are one path.
//
// Readable by the user on the ACL model the daemons' logs already use: the guest creates it as
// the sandbox account, inside the workspace, whose inheriting `group:_yolojail` ACEs
// (WorkspaceACLAces) are applied to whatever is created there whoever creates it — and the host
// user is a member of that group. Nothing here grants anything.
func SupervisorLogPath(home string) string {
	return filepath.Join(home, filepath.FromSlash(paths.JailDaemonLogsRel()),
		SupervisorLogName)
}

// supervisorLogWrapper is the shell body that sends everything after it to the supervisor's
// log: make the log's directory, append stdout and stderr to $1, then exec the rest. Placed
// INSIDE sandbox-exec and in front of the env-file reader, so it runs confined, as the sandbox
// account, and the log catches the reader's failure, an exec failure and every line the
// supervisor writes (its readiness line included). What fails BEFORE it — sudo's own refusal,
// sandbox-exec's — is on the launcher's side of the pipe instead (Background.Output).
//
// APPEND, never truncate: the per-workspace launch lock is held across the supervisor's start,
// so the launch reads the lines THIS start added from the size it saw before starting; and a
// truncating open would put holes in a still-running earlier session's file. It grows by about
// one line per launch, so it is not rotated.
const supervisorLogWrapper = `/bin/mkdir -p "${1%/*}" && exec >>"$1" 2>&1 || exit 1; shift; exec "$@"`

// supervisorLogWrapperName is $0 for the wrapper, what a `ps` line and a dry run show.
const supervisorLogWrapperName = "yolo-supervisor-log"

// WithSupervisorLog wraps argv so its stdout and stderr go to logPath (supervisorLogWrapper).
func WithSupervisorLog(logPath string, argv []string) []string {
	if logPath == "" || len(argv) == 0 {
		return argv
	}
	return append([]string{sandboxEnvShell, "-c", supervisorLogWrapper, supervisorLogWrapperName, logPath}, argv...)
}

// JailDaemonArgv builds the supervisor's argv: `/usr/bin/sudo -n --set-home --user=<sb> /usr/bin/env -i
// <the closed identity list> /usr/bin/sandbox-exec -f <profile> -- <the log wrapper> <logPath>
// <env-file reader> <GuestBinDir>/yolo-jaild supervise`.
//
// LaunchArgv's shape, deliberately — the plan's Reuse note: sandboxEnvPairs for the closed
// `env -i` list (so no composed value is on this argv either), ExecWithEnvFile for the
// composed environment, the same sandbox-exec profile the agent runs under, and the same
// crossing (RunAsSandboxArgv): `-n` through the run-as rule, which never prompts. That matters
// most here, since this starts in the background beside the agent's terminal, where a prompt
// would land on a tty the agent is about to own; a missing rule FAILS instead.
//
// The supervisor is named by ABSOLUTE path, the one word of this argv yolo decides; the
// daemons it starts are the payload's argvs verbatim, resolved on the PATH this argv sets.
func JailDaemonArgv(runAs RunAs, profilePath, envFile, logPath, user, home string, pathPrefix []string, stagedYolo string) []string {
	if user == "" {
		user = SandboxUser
	}
	if home == "" {
		home = SandboxHome()
	}
	out := runAs.Argv(true, "-i")
	out = append(out, sandboxEnvPairs(runAs.homes(home), runAs.user(user), sandboxPathForYoloHomes(runAs.homes(home), pathPrefix, stagedYolo), envFile)...)
	if profilePath != "" {
		out = append(out, "/usr/bin/sandbox-exec", "-f", profilePath, "--")
	}
	jaild := filepath.Join(filepath.Dir(stagedYolo), JaildName)
	out = append(out, WithSupervisorLog(logPath,
		ExecWithEnvFile(envFile, []string{jaild, "supervise"}))...)
	return out
}

// sessionFilePlan is one more host-owned file a session writes beside its env file, installable
// through installSandboxEnvFile, the one installer the session file and the capture's file
// already share: 0700 directory first, content written by the host (WriteHostFile), the sandbox's read
// ACE after. The daemon env file is one, and the CA files are the others (cabundle.go).
type sessionFilePlan struct {
	path, content string
	dir, grant    [][]string
}

func (d sessionFilePlan) envFile() (string, string)                 { return d.path, d.content }
func (d sessionFilePlan) envFileCommands() ([][]string, [][]string) { return d.dir, d.grant }

// daemonEnvFilePlan is the RunPlan's daemon env file as an installable plan. The directory
// commands are included only when the session file did not already prepare the same
// directory, so a launch with both never adds the search ACE twice.
func (p RunPlan) daemonEnvFilePlan() sessionFilePlan {
	dir := SandboxEnvDirCommands(p.DaemonEnvFile, "")
	if p.EnvFile != "" && pathParent(p.EnvFile) == pathParent(p.DaemonEnvFile) {
		dir = nil
	}
	grant := SandboxEnvGrantCommands(p.DaemonEnvFile, "")
	// The run-as-you mode grants no access, as caTrustFilePlans: the file is yours, and so is
	// the supervisor that reads it. On a Mac without the second account the ACE would name a
	// user that does not exist, and chmod +a would refuse the launch.
	if p.RunAs.Mode == ModeSelf {
		dir, _ = withoutAccessGrants(dir, nil)
		grant = nil
	}
	return sessionFilePlan{
		path:    p.DaemonEnvFile,
		content: p.DaemonEnvFileContent,
		dir:     dir,
		grant:   grant,
	}
}

// Background is one process Deps.StartBackground started.
type Background struct {
	// Stop ends it (idempotent).
	Stop func()
	// Exited is closed once the process has exited. nil means the starter cannot tell, which
	// reads as "still running".
	Exited <-chan struct{}
	// Output is what the process wrote on its OWN stdout and stderr, bounded: for the
	// supervisor, only what happened before supervisorLogWrapper took them over — sudo's
	// refusal, sandbox-exec's. nil means nothing was captured.
	Output func() string
}

// supervisorReadyBound is the longest the launch waits for the supervisor's readiness line
// before it stops waiting. The wait ends the moment the line appears or the process exits,
// so this costs time only when the supervisor is still alive and has not spoken — a slow or
// hung start — and never on the stop, which is untouched.
//
// WHY THE BOUND IS SHORT. The chain in front of the line is six execs, none of which does I/O
// worth the name: a sudo matching the run-as rule with no password to ask, env,
// sandbox-exec compiling a profile of a few dozen rules, two /bin/sh wrappers, and a Go binary
// that parses one env var and writes the line before it starts anything. Every failure it is
// meant to catch (a sudo -n refusal, a sandbox-exec denial, an exec or env-file failure) EXITS,
// in milliseconds, and ends the wait through Exited rather than this bound. So the bound is
// only the ceiling on a live-but-silent start, set above that chain's estimated cost (hundreds of
// milliseconds, reasoned rather than measured — each exec of the freshly staged binary is a new inode, so its code
// signature is checked afresh) and low enough that a slow Mac costs a launch seconds rather
// than a refusal.
//
// ⚠ 1.5 s WAS MEASURED SHORT: on macos-user CI run 38020706066 the supervisor wrote its line
// after the launch had stopped waiting, so the bound is 5 s, still costing nothing on a start
// that speaks or exits. How long the chain really takes is not measured (JD-8), and a start
// slower than the bound is disclosed anyway (jailDaemonDisclosure), so the bound only decides
// whether the launch can say "Started".
var supervisorReadyBound = 5 * time.Second

// supervisorReadyPoll is how often the wait re-reads the log.
const supervisorReadyPoll = 20 * time.Millisecond

// supervisorLogTail is how many of the log's last lines a failure disclosure quotes.
const supervisorLogTail = 10

type supervisorOutcome int

const (
	supervisorStarted supervisorOutcome = iota
	supervisorExited
	supervisorUnconfirmed
)

// awaitSupervisor waits, bounded by supervisorReadyBound, for the supervisor's readiness line
// (supervisor.StartedLinePrefix) to appear in the part of its log past offset, or for the
// process to exit. It returns the outcome and that fresh part of the log.
//
// EXITED IS CHECKED FIRST: a supervisor that wrote its line and died at once is not running,
// and "Started" would be the claim this function exists not to make.
func awaitSupervisor(deps Deps, bg Background, logPath string, offset int) (supervisorOutcome, string) {
	deadline := time.Now().Add(supervisorReadyBound)
	for {
		select {
		case <-bg.Exited:
			return supervisorExited, freshSupervisorLog(deps, logPath, offset)
		default:
		}
		fresh := freshSupervisorLog(deps, logPath, offset)
		for _, line := range strings.Split(fresh, "\n") {
			if strings.HasPrefix(line, supervisor.StartedLinePrefix) {
				return supervisorStarted, fresh
			}
		}
		if !time.Now().Before(deadline) {
			return supervisorUnconfirmed, fresh
		}
		select {
		case <-bg.Exited:
		case <-time.After(supervisorReadyPoll):
		}
	}
}

// jailDaemonDisclosure is the line saying which pack-declared daemons run in the sandbox, which
// account they run as (account: the plan's RunAs.user, the invoking user under seatbelt-self and
// SandboxUser under seatbelt-yolo-account), and how. A DISCLOSURE, not progress: that code runs
// for the whole session, so it is said on every launch whose supervisor did not exit
// (report-tiers.md, OQ-RO3: no quiet mode), confirmed ("Started") or not ("Starting"); only a
// confirmed start is said to have started (JD-8).
func jailDaemonDisclosure(verb, names, account, logPath string) string {
	return fmt.Sprintf("%s %s inside the sandbox (confined by its Seatbelt profile, as %s) "+
		"under %s supervise, until the command exits. Logs: %s "+
		"(~/.local/state/yolo-jail-daemons in the sandbox).",
		verb, names, account, JaildName, pathParent(logPath))
}

// freshSupervisorLog is the log's content past offset: what THIS start wrote. A file shorter
// than offset was replaced, and is read whole.
func freshSupervisorLog(deps Deps, logPath string, offset int) string {
	if deps.ReadFile == nil || logPath == "" {
		return ""
	}
	content, _ := deps.ReadFile(logPath)
	if len(content) < offset {
		return content
	}
	return content[offset:]
}

// quoteTail renders the last n non-empty lines of s, indented, or "" when there are none.
func quoteTail(s string, n int) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("\n    " + l)
	}
	return b.String()
}

// startJailDaemons writes the daemon env file and starts the supervisor, returning the stop
// that ends it and sweeps the file. Every failure REFUSES the launch (ok false), for
// RunMacosUser's reason: the served set already pointed this launch's agents at these
// daemons' addresses. Every sweep of the file goes through the session's teardown, so one that
// fails keeps the session's record for the next launch's sweep (sessionfiles.go).
//
// "Started" is printed only once the supervisor's readiness line is in its log
// (awaitSupervisor, JD-8). A supervisor that exits first is a refusal naming the log and its
// last lines; one still running but silent past the bound is DISCLOSED all the same, said to be
// unconfirmed, and the launch goes on — a timer of ours is no reason to refuse a Mac that is
// merely slow, nor to leave running code unsaid.
func startJailDaemons(deps Deps, out printer, plan RunPlan, teardown *sessionTeardown) (func(), bool) {
	if deps.StartBackground == nil {
		out.print("[bold red]This build cannot start the sandbox's jail daemons[/bold red] " +
			"(no background launcher is wired).")
		return nil, false
	}
	// The sweep is defined BEFORE the install and runs on its failure too, as the env file's and
	// the profile's removals are deferred before theirs: an install that failed half-way may have
	// written the caller tokens (the tee ran, the chmod or the read ACE after it failed), and the
	// file's per-session name means no later launch rewrites it. Through the teardown, so a removal
	// that fails keeps the session's record for the next launch's sweep.
	sweep := func() { teardown.remove(plan.DaemonEnvRemoveCommands) }
	if !installSandboxEnvFile(deps, out, plan.daemonEnvFilePlan()) {
		sweep()
		return nil, false
	}
	names := strings.Join(plan.JailDaemonNames, ", ")
	account := plan.RunAs.user(SandboxUser)
	logPath := plan.SupervisorLog
	// The size before the start, so the wait reads only what this start adds. Exact because the
	// per-workspace launch lock is held across this call: no other launch of this workspace is
	// starting a supervisor meanwhile.
	offset := 0
	if deps.ReadFile != nil && logPath != "" {
		before, _ := deps.ReadFile(logPath)
		offset = len(before)
	}
	bg, err := deps.StartBackground(plan.JailDaemonArgv)
	if err != nil || bg.Stop == nil {
		sweep()
		deps.sayFailed(out, fmt.Sprintf("[bold red]Could not start the sandbox's jail daemons "+
			"(%s):[/bold red] %s", names, errStr(err)))
		return nil, false
	}
	outcome, fresh := awaitSupervisor(deps, bg, logPath, offset)
	launcherSaw := ""
	if bg.Output != nil {
		launcherSaw = quoteTail(bg.Output(), supervisorLogTail)
	}
	switch outcome {
	case supervisorExited:
		bg.Stop()
		sweep()
		logLines := quoteTail(fresh, supervisorLogTail)
		if logLines == "" {
			logLines = "\n    (nothing — the supervisor never reached its log)"
		}
		msg := fmt.Sprintf("[bold red]The sandbox's jail-daemon supervisor exited before it started "+
			"%s.[/bold red] Its log, %s, gained these lines:%s", names, logPath, logLines)
		if launcherSaw != "" {
			msg += "\n  Before that log took over, sudo and sandbox-exec printed:" + launcherSaw
		}
		// Unless a signal is ending the launch, which is then why the supervisor exited.
		deps.sayFailed(out, msg+"\n  The launch stops here: its agents were already pointed at these "+
			"daemons' addresses.")
		return nil, false
	case supervisorUnconfirmed:
		// The DISCLOSURE first, as on the confirmed path: the supervisor is running, so the
		// pack-declared code is too, and a slow start is no reason to leave that unsaid.
		out.printf("%s", jailDaemonDisclosure("Starting", names, account, logPath))
		out.printf("[yellow]Its supervisor is running but has not said it is supervising after "+
			"%s.[/yellow] The launch continues without that confirmation; if a daemon's client "+
			"fails, read %s and the daemons' logs beside it.", supervisorReadyBound, logPath)
	default:
		out.printf("%s", jailDaemonDisclosure("Started", names, account, logPath))
	}
	return func() {
		bg.Stop()
		sweep()
	}, true
}

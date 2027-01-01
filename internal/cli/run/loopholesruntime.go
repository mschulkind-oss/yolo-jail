package run

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/broker"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/helperpin"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
	"github.com/mschulkind-oss/yolo-jail/internal/jailtrace"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/logcap"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/openaiauth"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

var launchInputCleanups sync.WaitGroup

// WaitForLaunchInputCleanups waits for any asynchronous per-launch input cleanup
// goroutines (such as those waiting on a detached host daemon to exit) to finish.
// Tests that tear down a temporary HOME after a detached host service run register
// this cleanup before TempDir removal so RemoveAll cannot race with lock creation.
func WaitForLaunchInputCleanups() {
	launchInputCleanups.Wait()
}

// loopholeDaemon is a host-side service this jail can reach.
//
// hostPath/jailPath are deliberately transport-NEUTRAL names: for a loopback-TLS
// service they are the published endpoint file (host side and as mounted in-jail),
// for a still-unix-socket one they are the socket. envVarName is chosen to match —
// see hostServiceEnvVar vs hostServiceSocketEnvVar. stop() tears the daemon down at
// container exit.
type loopholeDaemon struct {
	name              string
	hostPath          string
	jailPath          string
	envVarName        string
	stop              func()
	finalFailure      func() error
	finalStopObserved *bool // set only after stop and a successful final-status check
	startupOutcome    hostservice.StartupOutcome
	// launchCheck is the manifest's `host_daemon.launch_check`, and hasJailDaemon whether the
	// loophole declares a jail_daemon: together they decide whether the launch asks this
	// daemon the launch check (launchcheck.go). Set by markLaunchCheck. hostWide marks an
	// ATTACH's handle whose jail fronts a machine-wide copy an older yolo left running (since
	// HD-R1 retired `host_daemon.scope: "host"` no launch starts one); runAttachLaunchChecks sets
	// it, and a fresh launch's handle never has it (a fresh launch only names such a copy, HD-D26).
	launchCheck   bool
	hasJailDaemon bool
	hostWide      bool
	// upstream is the host-only AF_UNIX socket a fronted daemon binds behind the front, "" for
	// any other service. A host-side consumer of the daemon's own private socket beside it (the
	// OpenAI credential service's, openAIHostSocket) finds it from here.
	upstream string
	// end is how the keeper sees this service go, by its own fault or by its stop, and log the file
	// the service writes, which the keeper's record of an end it did not cause names
	// (keeperwatch.go, JL-D19). A zero end watches nothing; log is "" for none.
	end          serviceEnd
	log          string
	inputExited  <-chan struct{}
	inputUnknown <-chan struct{}
}

type ownedSettingsSnapshot struct {
	path    string
	bytes   []byte
	cleanup func()
}

const defaultLoopholeStartConcurrency = 8

func (o *Options) lockLoopholeState() func() {
	if o.loopholeMu == nil {
		return func() {}
	}
	o.loopholeMu.Lock()
	return o.loopholeMu.Unlock
}

// recordStartupRefusal keeps the refusal of the loophole earliest in the canonical spawn order, so
// concurrent workers that refuse in any wall-clock order report the same one a serial walk would.
func (o *Options) recordStartupRefusal(r *hostStartupRefusal) {
	unlock := o.lockLoopholeState()
	defer unlock()
	if o.startupRefusal == nil || o.refusalOutranks(r.name, o.startupRefusal.name) {
		o.startupRefusal = r
	}
}

// refusalOutranks reports whether a refusal from loophole a beats one from loophole b: both are in
// the parallel spawn's order and a comes first. The caller holds loopholeMu.
func (o *Options) refusalOutranks(a, b string) bool {
	rankA, okA := o.loopholeStartRank[a]
	rankB, okB := o.loopholeStartRank[b]
	return okA && (!okB || rankA < rankB)
}

// refusalBlocksStart reports whether the spawn must not start the loophole at canonical index idx:
// a startup refusal from an earlier index is recorded, which a serial walk would have stopped at.
// Indices after an unranked refusal are blocked too, the conservative reading of the old first-refusal stop.
func (o *Options) refusalBlocksStart(idx int) bool {
	unlock := o.lockLoopholeState()
	defer unlock()
	if o.startupRefusal == nil {
		return false
	}
	rank, ok := o.loopholeStartRank[o.startupRefusal.name]
	return !ok || rank < idx
}

// setLoopholeStartRank records the canonical spawn position of each loophole the pool is starting,
// or clears it with nil once every worker has finished.
func (o *Options) setLoopholeStartRank(rank map[string]int) {
	unlock := o.lockLoopholeState()
	defer unlock()
	o.loopholeStartRank = rank
}

func (o *Options) hasStartupRefusal() bool {
	unlock := o.lockLoopholeState()
	defer unlock()
	return o.startupRefusal != nil
}

func (o *Options) getSettingsSnapshot(name string) *ownedSettingsSnapshot {
	unlock := o.lockLoopholeState()
	defer unlock()
	return o.settingsSnapshots[name]
}

func (o *Options) takeSettingsSnapshot(name string) *ownedSettingsSnapshot {
	unlock := o.lockLoopholeState()
	defer unlock()
	s := o.settingsSnapshots[name]
	if s != nil {
		delete(o.settingsSnapshots, name)
	}
	return s
}

func (o *Options) scopeFile(name string) (string, bool) {
	unlock := o.lockLoopholeState()
	defer unlock()
	p, ok := o.scopeFiles[name]
	return p, ok
}

func (o *Options) nextStartupAttempt(owner hostservice.StartupOwner, service string) hostservice.StartupOutcome {
	unlock := o.lockLoopholeState()
	o.startupAttempt++
	attempt := o.startupAttempt
	unlock()
	return hostservice.StartupOutcome{Owner: owner, Service: service, Attempt: attempt,
		Kind: hostservice.StartupKindUnknown, Phase: hostservice.StartupPhaseUnknown,
		ReasonRead: hostservice.StartupReasonReadOutcome{Kind: hostservice.StartupReasonReadNotEnabled}}
}

func (o *Options) collectStartupOutcome(outcome hostservice.StartupOutcome) {
	if outcome.Known() {
		o.startupOutcomes = append(o.startupOutcomes, outcome)
	}
}

// markLaunchCheck copies the facts the launch check reads from lp onto h.
func markLaunchCheck(h loopholeDaemon, lp *loopholes.Loophole) loopholeDaemon {
	if lp == nil || lp.HostDaemon == nil {
		return h
	}
	h.launchCheck = lp.HostDaemon.LaunchCheck
	h.hasJailDaemon = lp.JailDaemon != nil
	return h
}

// resolveNetMode returns the container network mode this launch will use, and is the
// one place it is resolved: a typed `--network` (o.Network) beats the config's
// `network.mode`, which beats the default bridge.
//
// THE FLAG WINS because `yolo run --help` calls it an override, and it used to lose: the
// config won whenever it named a mode, since o.Network defaulted to "bridge" and a launch
// that typed no flag could not be told from one that typed `--network bridge` (G25 in
// docs/plans/setup-support-gaps.md). So o.Network is the flag AS TYPED — "" for none, as
// Notch is — and the default lives here, below both, rather than in NewDefaultOptions or
// fillDefaults. What the answer is NOT is a second owner of the host-loopback decision:
// a flag that selects bridge gets hostloopback.go's forwarding like the default does, and
// an explicit non-bridge mode is never overridden by it (OQ-R1), from either source.
//
// UNDER THE SEAL it is always the runtime's own bridge (seal.go, FP-D13): `network.mode: "host"`
// would put a fork's build in the host's network namespace, where every service the host binds to
// 127.0.0.1 is in reach — the reach FP-D11 withholds a port forward for. Answered HERE rather than
// at the selector, so the assembler, the briefing and the shared-network disclosure, which all read
// this one answer, agree that a build is bridged.
func (o *Options) resolveNetMode(cfg *jsonx.OrderedMap) string {
	mode, _ := o.resolveNetModeSource(cfg)
	return mode
}

// The sources resolveNetModeSource names: where the mode a launch runs under came from.
const (
	netModeFromDefault = "" // the default bridge, and the seal's
	netModeFromFlag    = "--network"
	netModeFromConfig  = "network.mode"
)

// resolveNetModeSource is resolveNetMode with the source of its answer, for a message that
// tells the user what to change: a warning about a typed `--network` that said "network.mode
// is set to" sent them to a key that was not the cause, and could say a bridge key was set to
// host. The one implementation of the precedence; resolveNetMode reads it.
func (o *Options) resolveNetModeSource(cfg *jsonx.OrderedMap) (mode, source string) {
	if o.Sealed {
		return "bridge", netModeFromDefault
	}
	if o.Network != "" {
		return o.Network, netModeFromFlag
	}
	if netSec := cfgMap(cfg, "network"); netSec != nil {
		if m := mapStr(netSec, "mode"); m != "" {
			return m, netModeFromConfig
		}
	}
	return config.DefaultNetworkMode, netModeFromDefault
}

// advertiseHostFor returns the host name a loopback-TLS daemon should PUBLISH for
// this jail to dial, which is not always the container runtime's gateway.
//
// A loopback-TLS daemon binds the LAUNCHER's 127.0.0.1, so the answer depends
// entirely on whether the jail will share the launcher's network namespace:
//
//   - SHARED namespace — `--net=host`, forced for podman-in-podman (doubly-nested
//     netns can't be created without NET_ADMIN) and selectable as
//     `network.mode: "host"`. The jail's 127.0.0.1 IS the listener's, so 127.0.0.1
//     is not merely correct, it is the ONLY thing that works. The gateway name
//     resolves to the launcher's own upstream host, where nothing is listening —
//     measured in a nested jail: "connect: connection refused" at the gateway
//     address while the daemon was healthy on the shared loopback.
//   - SEPARATE namespace — the normal bridge case. The gateway name is what a jail
//     resolves to reach the machine its launcher runs on, and rootless podman's
//     network helper forwards that address to the host's loopback.
//
// Empty means "leave it to svcendpoint's default", which is the gateway name.
//
// OrbStack's route is the third answer: on an endpoint identified as an OrbStack machine the
// gateway name is the machine's own, and the Mac's loopback is orbStackHostName
// (orbstackroute.go, whose orbStackRoutes the assembler's disposition reads too).
func (o *Options) advertiseHostFor(rt string, cfg *jsonx.OrderedMap) string {
	mode := o.resolveNetMode(cfg)
	if sharesLauncherNetns(rt, mode, o.inContainer(), o.IsMacOS) {
		return "127.0.0.1"
	}
	if o.orbStackRoutes(rt, mode) {
		return orbStackHostName
	}
	return ""
}

// sharesLauncherNetns reports whether the jail being launched will share THIS
// process's network namespace. It has THREE readers and they must never disagree:
//
//   - advertiseHostFor, above, to decide what every loopback-TLS daemon PUBLISHES.
//   - assembleRunCmd, to tell the jail paths.HostLoopbackShared — the disposition
//     under which an unreachable service has no host-stack excuse, because with one
//     namespace there is no forwarding hop to have got wrong (OQ-R5).
//   - appliedNetMode (backendcaps.go), which reads it as a MODE: one namespace with
//     the launcher IS host networking, and that is what the agent's briefing says
//     `localhost` means.
//
// Which is exactly why it is one function and not three spellings of a predicate. The
// pair that drifts apart produces a jail told to escalate a failure at an address
// its daemons never published — a refused launch manufactured out of a healthy host,
// which is the one outcome the whole host-loopback path is built to avoid.
//
// Apple Container is excluded before the mode is read at all: it does its own networking and
// takes no network selector from the assembler, so its jail never shares this namespace
// whatever `network.mode` says. ⚠ THIS ALSO SAID IT "gets no host-service bind mount", which
// is FALSE and is retracted: hostServicesMountArgs emits that bind on every backend
// (TestAppleContainerMountsOnlyActiveOpenAIAuthEndpoint asserts it), and the endpoint file the
// one admitted loophole publishes really does cross it. What does not work there is the DIAL,
// measured — nothing crosses container→host on `container` 1.1.0 — which is the fact
// backendInertReason states and the launch now reports for every pack (packloopholes.go).
//
// MACOS-USER IS ALWAYS TRUE, and it is the only runtime here that is true by
// CONSTRUCTION rather than by configuration (DP-L2, docs/reference/declaration-parity.md
// §5.1.1). Neither Seatbelt profile yolo emits contains a single `network*` operation —
// `(allow default)` covers it — and nothing in internal/macosuser touches a port, a bind
// or a listener. A sandboxed process is an ordinary child of the launcher on the
// launcher's own stack, so `host` is not a mode it can be put into, it is the only mode
// it has. The briefing said "Bridge mode … reach the host at host.containers.internal"
// to an agent whose `localhost` already WAS the host's.
//
// THE WIDENING DOES MOVE AN ADVERTISE ADDRESS ON THIS BACKEND, and it is supposed to.
// The paragraph above used to end by saying it could not, on the grounds that only
// appliedNetMode was live here; that stopped being true when the macos-user arm started
// host services of its own (run.Run's native arm → startLoopholesDisclosed →
// startLoopholesMatching, which calls advertiseHostFor). ⚠ TWO CLAUSES OF THIS PARAGRAPH
// WERE STALE and are retracted rather than reworded: it named `startOpenAIAuth`, which was
// DELETED on 2026-09-17 with the subset spawn path (openaiauthbackend.go records the
// inversion), and it called this "the subset path and not the full one", which was true of
// an arm that started one credential service by hand. The arm starts EVERY admitted
// loophole now, through the same wrapper every container launch uses — measured:
// `"packs": ["claude"]` publishes both `claude-oauth-broker.endpoint` and
// `openai-auth-broker.endpoint` there. So the predicate decides what the WHOLE set
// publishes. "Always true" is what makes that 127.0.0.1: the sandboxed process is an
// ordinary child of the launcher on the launcher's own stack, so the listener's loopback IS
// the sandbox's, and a gateway name would be an address nothing is listening on.
//
// MACOS PODMAN MACHINE (BP-D38): there `network.mode: "host"` joins the Podman Machine
// Linux VM's network namespace, not the Mac's, so the jail does NOT share this process's
// loopback. Returning false keeps loopback-TLS daemons advertising the host gateway instead
// of 127.0.0.1, keeps YOLO_HOST_LOOPBACK at `unknown` instead of `shared` (avoiding spurious
// reachability refusals for a shared-network boundary that was never crossed), and suppresses
// render.SharedNetworkFact; appliedNetMode still answers "host" so --net=host stays emitted
// to the VM and port keys stay withheld.
//
// THE DISPOSITION IS STATED ONCE MORE, BY THE BACKEND ITSELF. assembleRunCmd's
// paths.HostLoopbackShared is written in the assembler, below the macos-user return, so this
// predicate does not emit it there. The macos-user plan builder writes `shared` into the session
// env on the same by-construction fact this branch returns true for
// (macosuser.BuildRunPlanWithDaemons), and its confined witness stage escalates on it
// (macosuser.ProbeServicesArgv, OQ-R5). So the widening CAN now manufacture the refused launch
// the pair-drift hazard above describes, if this branch and that value ever part: the daemons
// would advertise a gateway name and the sandbox would refuse every service on it.
// TestEveryBackendDeclaresALoopbackDisposition's macos-user case holds the two together.
//
// WHAT THE ARM STILL PRINTS ITSELF is the inert report on its `--dry-run` path (a plan
// render crosses no spawn boundary, so it reaches no wrapper) and the JAIL-DAEMON DECLINE on
// both paths: every host daemon starts here, the jail daemons its Seatbelt guest can run start
// under the guest's supervisor, and the rest are declined by name (jaildaemondecline.go).
func sharesLauncherNetns(rt, netMode string, inContainer, isMacOS bool) bool {
	if rt == "container" {
		return false
	}
	if inStrSlice(paths.NativeRuntimes, rt) {
		return true
	}
	// THE HOST NOTCH has no jail, so its agent is this process's own child on this process's
	// own stack, and a front it publishes must advertise 127.0.0.1 (hostdoorways.go).
	if rt == hostNotchRuntime {
		return true
	}
	// Podman on macOS runs inside a Linux VM (Podman Machine / OrbStack), so even `--net=host`
	// joins the VM's network namespace rather than the Mac launcher's (BP-D38).
	if rt == "podman" && isMacOS { // parity: Warned — podman on macOS runs inside a Linux VM so host mode joins the VM's netns rather than the Mac's; notePodmanMacHostNetwork warns at launch (BP-D38)
		return false
	}
	// `network.mode: "host"` is the explicit form; podman-in-podman is the forced
	// one — netavark cannot create a netns without NET_ADMIN, so the assembler emits
	// --net=host there whatever the config asked for.
	return netMode == "host" || (rt == "podman" && inContainer)
}

// inContainer reports whether THIS process is already inside a container — the same
// probe the assembler uses to decide `--net=host`. The two must agree: if the
// assembler shares the namespace and this says otherwise, every loopback-TLS daemon
// publishes an address the jail cannot reach.
func (o *Options) inContainer() bool {
	return !o.IsMacOS && o.PathExists != nil && paths.InsideContainer(o.PathExists)
}

// startLoopholes starts all host services for this jail and returns handles.
// Apple Container starts only OpenAI authentication, whose endpoint directory it
// mounts explicitly. Otherwise: the in-process cgroup delegate (Linux + cgroup v2 only, and now only
// when its own loophole says so) and external services from config.loopholes +
// manifest host_daemon specs. The broker singleton is ensured but returns NO handle
// (host-wide, not per-jail).
//
// THERE IS NO "BUILTIN SERVICE" STEP LEFT, and that is the point of the whole
// activation sprint rather than a tidy-up of this function. Two services used to sit
// at the top of this list answering "why is it on?" differently from every other row
// of §1.3's table: the JOURNAL BRIDGE, started off a top-level `journal` config key,
// and the CGROUP DELEGATE, started because the platform allowed it and nothing asked.
// Both are manifest loopholes now, shipped by official packs of their own names. The
// journal bridge went all the way through the ordinary spawn loop below; the delegate
// keeps its in-process start (see startCgroupDelegate for the SO_PEERCRED reason it
// cannot be a spawned daemon at all) but is GATED on its record like everything else.
func (o *Options) startLoopholes(cname, rt string, cfg *jsonx.OrderedMap) []loopholeDaemon {
	return o.startLoopholesMatching(loopholes.NewHostSet(loopholes.LaunchBlock(cfg)).WithPackFreeHTTPProxies(cfg, o.Workspace), cname, rt, cfg,
		o.loopholeAllow(rt, cfg))
}

// loopholeAllow is the backend's filter on which loopholes a launch starts. It is its own
// function so the config-change gate asks the SAME question the spawn does when it decides
// whether a brokered loophole's repository scope is in play (brokeredscope.go).
func (o *Options) loopholeAllow(rt string, cfg *jsonx.OrderedMap) func(string) bool {
	allow := func(string) bool { return true }
	if rt == "container" { // parity: HonoredBy — Apple Container starts only OpenAI authentication (HostServiceAdmittedOn)
		view := o.claudeCredentialView(rt, cfg)
		allow = func(name string) bool { return HostServiceAdmittedOn(rt, name, view) }
	}
	// A LOOPHOLE WHOSE POINTER THIS NESTED LAUNCH INHERITS STARTS NOTHING HERE
	// (parentjailpointers.go, SSO-D2): the launching jail's own service answers its pointer, so
	// no host daemon, front or settings file is this launch's. Asked of the records and the
	// environment alone, so the keeper, which inherits both, plans what the launch disclosed.
	if inherited := o.inheritedLoopholes(rt, cfg); len(inherited) > 0 {
		base := allow
		allow = func(name string) bool {
			if _, ok := inherited[name]; ok {
				return false
			}
			return base(name)
		}
	}
	if len(o.unstartedDaemons) > 0 {
		base := allow
		allow = func(name string) bool {
			if o.isUnstartedProfileDaemon(name) {
				return false
			}
			return base(name)
		}
	}
	return allow
}

// HostServiceAdmittedOn is the BACKEND half of loopholeAllow: whether a launch on runtime rt
// starts the host service name at all. One predicate, exported, so `yolo check` asks the same
// question before it runs a service's settings validator.
//
// Apple Container (parity: HonoredBy) starts only OpenAI authentication, AND THE CLAUDE BROKER WHEN
// THE LAUNCH DELIVERS THE CREDENTIAL VIEW (CL-D11; claudeCredentialView is that decision). Nothing
// in an Apple Container jail dials the broker, and nothing needs to: the jail's own broker is the host
// process that writes this workspace's view into the wsState the guest binds, so its endpoint
// stays unpublished to the jail (promisedEndpointIsUnpublishable), which is right rather than a
// gap. Every other backend admits every service.
func HostServiceAdmittedOn(rt, name string, claudeCredentialView bool) bool {
	if rt != "container" { // parity: HonoredBy — Apple Container starts only OpenAI authentication, and the Claude broker for a view
		return true
	}
	return name == openAIAuthBrokerName || (claudeCredentialView && name == broker.BrokerLoopholeName)
}

// unreachableBy is who a host service's failure leaves unable to reach it: the jail, or at a
// `yolo host` launch the agent it runs (reachSubject).
func (o *Options) unreachableBy() string {
	if o.reachSubject != "" {
		return o.reachSubject
	}
	return "the jail"
}

// placementWorkspace is the workspace the placement rule judges this launch's host code against
// (docs/reference/loophole-system.md#the-placement-rule): the one a jail or a macos-user session
// hands its agent read-write, and "" at the host notch, which mounts nothing. Its Workspace there
// is only the cwd `yolo host` ran in, and judged as a mounted tree from $HOME it refused aws-auth
// for living under ~/.local/share/yolo-jail, the store kept out of every agent's reach (the Mac
// lab report of 2026-10-19, §4). "" is the rule's own no-workspace-in-hand path: it still judges
// the jail home tree.
func (o *Options) placementWorkspace() string {
	if o.mountsNoWorkspace {
		return ""
	}
	return o.Workspace
}

// startLoopholesMatching is the shared lifecycle for backends that can carry only a
// subset of host services. Apple Container admits the OpenAI credential endpoint file,
// while macos-user starts that same one service without activating unrelated loopholes.
//
// set is the loophole set it spawns from: every jail launch passes the process's converged set
// (loopholes.NewHostSet, startLoopholes), and a `yolo host` launch the set of the packs its own
// selection function chose (hostdoorways.go), since that notch stages no pack tree for the
// converged set to read.
func (o *Options) prepareLoopholeSettingsForStart(set loopholes.Set, cfg *jsonx.OrderedMap,
	allow func(string) bool) bool {
	if o.settingsPrepared && o.settingsPlan != nil {
		return o.startupRefusal == nil
	}
	if !o.settingsPrepared {
		o.startupRefusal = nil
		o.cleanupSettingsSnapshots()
	}
	discovered := set.Enabled()
	kept := discovered[:0]
	var skippedGrants []*loopholes.Loophole
	for _, lp := range discovered {
		if !allow(lp.Name) {
			continue
		}
		if o.skippedForZeroGrants(lp, o.runtime, cfg) {
			skippedGrants = append(skippedGrants, lp)
			continue
		}
		if missing := unsetRequiredSettings(lp, cfg); len(missing) > 0 {
			if !o.settingsPrepared {
				o.pr(o.Stderr).print("[yellow]" + richtext.Escape(UnsetSettingsMessage(lp, missing)) + "[/yellow]")
			}
			continue
		}
		kept = append(kept, lp)
	}
	discovered = kept
	placements := map[string]bool{}
	for _, lp := range discovered {
		if len(lp.PlacementProblems(o.placementWorkspace())) != 0 {
			placements[lp.Name] = true
		}
	}
	order, _ := hostDaemonOrder(set, discovered, cfg, allow)
	startable := make(map[string]bool, len(order))
	for _, name := range order {
		if !placements[name] {
			startable[name] = true
		}
	}
	candidates := make([]*loopholes.Loophole, 0, len(discovered))
	for _, lp := range discovered {
		if placements[lp.Name] {
			continue
		}
		// Legacy loopholes without an external daemon may still own a resolved settings file
		// (for example, a doctor_cmd). Do not validate a daemon that this launch will not start.
		if lp.HostDaemon == nil || startable[lp.Name] {
			candidates = append(candidates, lp)
		}
	}
	if o.settingsPrepared {
		plan := &preparedLoopholeSettings{bytes: make(map[string][]byte), values: make(map[string]*jsonx.OrderedMap),
			checked: make(map[string]bool)}
		for _, lp := range candidates {
			if !needsSettingsFile(lp) {
				continue
			}
			frozen, ok := o.settingsFrozen[lp.Name]
			if !ok {
				o.startupRefusal = &hostStartupRefusal{name: lp.Name, class: "settings-snapshot",
					reason: "The background yolo process has no saved copy of this launch's checked settings.",
					remedy: "Retry the launch so its settings can be validated again."}
				return false
			}
			decoded, err := jsonx.Decode(frozen)
			if err != nil {
				o.startupRefusal = &hostStartupRefusal{name: lp.Name, class: "settings-snapshot",
					reason: "The background yolo process could not read its saved copy of this launch's checked settings.",
					remedy: "Retry the launch so its settings can be validated again."}
				return false
			}
			values, ok := decoded.(*jsonx.OrderedMap)
			if !ok {
				o.startupRefusal = &hostStartupRefusal{name: lp.Name, class: "settings-snapshot",
					reason: "The launch's validated settings snapshot has an invalid shape.",
					remedy: "Retry the launch so its settings can be validated again."}
				return false
			}
			plan.candidates = append(plan.candidates, lp)
			plan.bytes[lp.Name] = append([]byte(nil), frozen...)
			plan.values[lp.Name] = values
			plan.checked[lp.Name] = lp.HostDaemon != nil && len(lp.HostDaemon.SettingsCheck) > 0
		}
		o.settingsPlan = plan
	} else {
		o.settingsPlan = o.prepareLoopholeSettings(candidates, cfg)
	}
	if o.settingsPlan != nil {
		o.settingsPlan.skippedGrants = skippedGrants
	}
	o.settingsPrepared = true
	return o.startupRefusal == nil
}

func (o *Options) startLoopholesMatching(set loopholes.Set, cname, rt string, cfg *jsonx.OrderedMap,
	allow func(string) bool) []loopholeDaemon {
	if o.loopholeMu == nil {
		o.loopholeMu = &sync.Mutex{}
	}
	if o.stderrMu == nil {
		o.stderrMu = &sync.Mutex{}
	}
	if o.runtime == "" && rt != "" {
		o.runtime = rt
	}
	if len(o.unstartedDaemons) > 0 {
		base := allow
		allow = func(name string) bool {
			if o.isUnstartedProfileDaemon(name) {
				return false
			}
			return base(name)
		}
	}
	o.startupOutcomes = nil
	o.startupAttempt = 0
	o.crossingLabel = crossingLabelFor(cname, rt)
	if !o.prepareLoopholeSettingsForStart(set, cfg, allow) {
		o.cleanupSettingsSnapshots()
		return nil
	}
	o.publishLoopholeSettings(o.settingsPlan, cname)
	o.settingsPlan = nil
	o.settingsPrepared = false
	o.settingsFrozen = nil
	if o.startupRefusal != nil {
		o.cleanupSettingsSnapshots()
		return nil
	}
	// ONE DIR PER SESSION ON macos-user, one per jail everywhere else (servicessession.go). A
	// container jail has one set of fronts however many terminals attach to it, so its
	// workspace-keyed dir has one publisher; a macos-user session is a sandbox of its own, and
	// two of one workspace sharing that dir is the teardown defect OQ-HD10's second run measured.
	// A `yolo host` launch that opens a doorway is a session too: one command, the fronts
	// started for it, and its end (hostdoorways.go).
	var socketsDir string
	if rt == "macos-user" || rt == hostNotchRuntime { // parity: HonoredBy — a container backend has one container per name, so its cname-keyed dir has one publisher, and its teardown's relaunch lock and existence probe keep it for a live jail
		if o.servicesSession == nil {
			s, err := o.openServicesSession(cname, rt)
			if err != nil {
				o.pr(o.Stderr).print(servicesSessionFailure(err))
				return nil
			}
			o.servicesSession = s
		}
		socketsDir = o.servicesSession.dir
	} else if o.liveSpawn != nil {
		// A broker started after the container is up publishes into a directory no jail mounts; its
		// keeper commits the endpoint from there (keeperlivespawn.go).
		socketsDir = o.liveSpawn.stagingDir
	} else {
		socketsDir = hostServiceSocketsDir(cname, o.IsMacOS)
		mkdirHostServicesDir(socketsDir)
	}

	advertise := o.advertiseHostFor(rt, cfg)
	var handles []loopholeDaemon

	// 1. External services from config.loopholes (+ manifest host_daemon specs).
	//    Census site 4 — the host daemon SPAWN — through the converged set.
	//
	// THE SET's ManifestHostDaemonSpecs, not the package-level one. This is the list the
	// spawn loop below walks, so it is where §4.3 G3's origin gate has to bite: an
	// UNAPPROVED fetched pack's daemon used to enter this map and get started, because the
	// gate had one reader (RunDoctorChecks) and this was not it. The package-level function
	// now admits no pack record at all, and going through the Set is how this call site
	// says it evaluated the gate.
	//
	// BUILT FIRST NOW, before the cgroup delegate rather than after it, because the
	// delegate's own switch is a record in this set. The delegate used to start before
	// any discovery happened at all — which is exactly what "presence activates" looked
	// like in code.
	discovered := set.Enabled()
	kept := discovered[:0]
	for _, lp := range discovered {
		if allow(lp.Name) && !o.skippedForZeroGrants(lp, rt, cfg) && !skippedForUnsetSettings(lp, cfg) {
			kept = append(kept, lp)
		}
	}
	discovered = kept

	// 2. The in-process cgroup delegate, gated on its loophole (Linux + cgroup v2 still
	//    checked inside, because that is a fact about this kernel rather than a
	//    declaration anyone can make).
	if allow(paths.BuiltinCgroupLoopholeName) && cgroupDelegateBackend(rt) && o.cgroupDelegateHonored(set) {
		sp := o.Perf.SpanWith("launch.start_loophole",
			perf.Attr{Key: "service", Value: paths.BuiltinCgroupLoopholeName},
			perf.Attr{Key: "reused", Value: "false"})
		if h, ok := o.startCgroupDelegate(cname, rt, socketsDir); ok {
			handles = append(handles, h)
		}
		sp.End()
	}
	// BEFORE the spawn, because the opted-in files were frozen and the per-jail snapshots are
	// already private to this launch (loopholesettings.go).
	// placementRefused: a loophole whose MANIFEST names host code living where an agent
	// can rewrite it (the placement rule, landing item 1a's manifest faces). The
	// config faces are refused earlier, at validation; a manifest's own host_daemon.cmd
	// and doctor_cmd could not be, because two of the three targets are RUNTIME
	// resolutions — the module dir after symlinks, the argv after {loophole_dir}
	// substitution — and a resolved record is the first place they exist.
	//
	// Refused HERE rather than at discovery for the same reason discovery cannot refuse
	// a name collision: Discover has no error channel by contract, and the spawn is the
	// last moment before the code actually runs. A refused loophole keeps its non-exec
	// declarations (they were already emitted into the argv) — this gate covers the one
	// face that executes.
	placementRefused := map[string]bool{}
	for _, lp := range discovered {
		for _, problem := range lp.PlacementProblems(o.placementWorkspace()) {
			placementRefused[lp.Name] = true
			o.pr(o.Stderr).print("[red]Refusing to start loophole " + lp.Name + ": " + problem + "[/red]")
		}
	}
	// And for the same reason, a brokered loophole's scope file: {repository_scope} names it
	// in the argv, and it holds what this launch's gate approved (brokeredscope.go). Written
	// for exactly the brokers that will start: BrokeredToStart, the predicate the gate asked
	// with (the origin gate included), less the ones the placement rule just refused. A file
	// written for a daemon that never spawns has no handle to remove it.
	var brokered []*loopholes.Loophole
	for _, lp := range set.BrokeredToStart(allow) {
		if !placementRefused[lp.Name] {
			brokered = append(brokered, lp)
		}
	}
	for _, lp := range discovered {
		if lp.CallBroker != nil && lp.Source == loopholes.SourcePack && lp.Enabled && allow(lp.Name) && !placementRefused[lp.Name] {
			brokered = append(brokered, lp)
		}
	}
	o.writeScopeFiles(cname, brokered)
	// The TRANSPORT comes from the Loophole record, not from the config-shaped spec
	// map, because it is the framework's decision and not a user-supplied key. A name
	// absent here (a config loophole with only a `command`) takes the default in
	// startExternalService. The parsed HostDaemon rides along for its
	// publishes/request_end — the config-synthesized records carry one too, which
	// is what puts a config entry's daemon behind the loopback-TLS front.
	transportOf := map[string]string{}
	daemonOf := map[string]*loopholes.HostDaemon{}
	recordOf := map[string]*loopholes.Loophole{}
	for _, lp := range discovered {
		transportOf[lp.Name] = lp.Transport
		recordOf[lp.Name] = lp
		if lp.HostDaemon != nil {
			daemonOf[lp.Name] = lp.HostDaemon
		} else if lp.CallBroker != nil {
			daemonOf[lp.Name] = loopholes.CoreCallBrokerHostDaemon()
		} else if lp.HTTPProxy != nil {
			daemonOf[lp.Name] = loopholes.CoreHTTPAuthProxyHostDaemon()
		}
	}
	order, external := hostDaemonOrder(set, discovered, cfg, allow)
	type loopholeStartResult struct {
		handle loopholeDaemon
		ok     bool
	}
	results := make([]loopholeStartResult, len(order))
	if len(order) > 0 {
		concurrency := o.loopholeStartConcurrency
		if concurrency <= 0 {
			concurrency = defaultLoopholeStartConcurrency
		}
		if len(order) < concurrency {
			concurrency = len(order)
		}
		rank := make(map[string]int, len(order))
		for i, name := range order {
			rank[name] = i
		}
		o.setLoopholeStartRank(rank)
		jobs := make(chan int, len(order))
		for i := range order {
			jobs <- i
		}
		close(jobs)
		var wg sync.WaitGroup
		for range concurrency {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					if o.refusalBlocksStart(idx) {
						continue
					}
					name := order[idx]
					// THE BUILTIN-NAME SKIP IS GONE, and its absence is the last piece of the
					// activation sprint rather than a simplification.
					//
					// It used to drop the host daemon of any loophole whose name matched
					// paths.BuiltinLoopholeNames — `journal` or `cgroup-delegate` — with a warning
					// saying the declarations had crossed anyway. There is no builtin name left for
					// it to fire on: both are pack-shipped manifests now, `journal` declares a
					// host_daemon that this loop is SUPPOSED to spawn, and `cgroup-delegate` declares
					// none at all so it never enters `order`. Keeping the branch would have inverted
					// the original defect — refusing to start the very daemon the manifest exists to
					// declare — which is what "do not recreate that shape in reverse" means.
					if placementRefused[name] || recordOf[name].CallBroker != nil && func() bool { p, _ := o.scopeFile(name); return p == "" }() {
						continue
					}
					// NO DAEMON IS ENSURED HERE ANY MORE (HD-R1, hostdaemonperjail.go). A record declaring
					// `host_daemon.scope: "host"` used to be fronted over the one machine-wide daemon
					// (startHostSingleton, deleted); every host daemon is now this jail's own, spawned
					// below like any other and ended with the jail.
					//
					// MIGRATE, THEN SPAWN: the OpenAI legacy-state migration, under the lock it always ran
					// under, before this launch's own OpenAI daemon reads the state (hostdaemonperjail.go).
					if name == openaiauth.LoopholeName && !o.migrateLegacyOpenAIAuthState() {
						continue
					}
					lp := recordOf[name]
					hasLaunchInput := lp != nil && daemonOf[name] != nil && daemonOf[name].LaunchInput != ""
					if hasLaunchInput && !o.preflightLaunchInputCommand(name, external[name]) {
						continue
					}
					if hasLaunchInput && !o.writeLaunchInput(lp, cname) {
						continue
					}
					h, ok := o.startExternalService(name, external[name], socketsDir, transportOf[name], advertise, daemonOf[name])
					if hasLaunchInput {
						launchInputMu.Lock()
						report := o.launchInputReports[name]
						delete(o.launchInputReports, name)
						launchInputMu.Unlock()
						if ok && report != nil {
							report()
						}
					}
					if hasLaunchInput {
						launchInputMu.Lock()
						path := o.launchInputFiles[name]
						published := o.launchInputOwners[name]
						launchInputMu.Unlock()
						cleanup := func() { o.removeLaunchInput(name, path, published) }
						if h.inputExited == nil {
							if !ok {
								cleanup() // refusal before exec; no daemon can still read it
							} else {
								// A daemonizing wrapper has no observable child-exit signal.
								o.pr(o.Stderr).print("[yellow]Host service input exit is unknown; retain its private file until the daemon is known stopped.[/yellow]")
							}
						} else {
							exited, unknown := h.inputExited, h.inputUnknown
							launchInputCleanups.Add(1)
							go func() {
								defer launchInputCleanups.Done()
								select {
								case <-exited:
									cleanup()
								case <-unknown:
									// The wrapper's child is unobservable; leave its input intact.
								}
							}()
						}
					}
					if _, brokered := o.scopeFile(name); brokered {
						if !ok {
							o.removeScopeFile(name)
						} else {
							// The scope file goes with the daemon it was written for (BB-D32).
							stop := h.stop
							h.stop = func() {
								stop()
								o.removeScopeFile(name)
							}
						}
					}
					if ok {
						// Its variable is the assembler's, emitted before this spawn
						// (endpointPromisedAtAssembly), so the handle carries none to insert twice.
						if endpointPromisedAtAssembly(recordOf[name]) {
							h.envVarName = ""
						}
						h = markLaunchCheck(h, recordOf[name])
					}
					results[idx] = loopholeStartResult{handle: h, ok: ok}
				}
			}()
		}
		wg.Wait()
		o.setLoopholeStartRank(nil)
	}
	for _, res := range results {
		o.collectStartupOutcome(res.handle.startupOutcome)
		if res.ok {
			handles = append(handles, res.handle)
		}
	}
	o.cleanupSettingsSnapshots()
	return handles
}

// hostDaemonOrder is the spawn's list: the name of every loophole whose host daemon the spawn runs,
// in the order it runs them, and each one's config-shaped spec. The manifests' own host daemons
// first (the set's ManifestHostDaemonSpecs, which is where the origin gate bites), then a config
// `loopholes` entry with a `command` that no manifest already named. discovered is the set's enabled
// records the backend allows.
//
// ONE FUNCTION FOR TWO READERS: startLoopholesMatching, which spawns from it, and
// plannedLoopholeNames (keeper.go), which a fresh launch discloses and its keeper checks the spawn
// against. Two copies of the selection are how a disclosure comes to name a different set from the
// one that runs.
func hostDaemonOrder(set loopholes.Set, discovered []*loopholes.Loophole, cfg *jsonx.OrderedMap,
	allow func(string) bool) ([]string, map[string]*jsonx.OrderedMap) {
	manifestSpecs := set.ManifestHostDaemonSpecs(discovered)
	external := map[string]*jsonx.OrderedMap{}
	var order []string
	if manifestSpecs != nil {
		for _, name := range manifestSpecs.Keys() {
			if v, _ := manifestSpecs.Get(name); v != nil {
				if m, ok := v.(*jsonx.OrderedMap); ok {
					external[name] = m
					order = append(order, name)
				}
			}
		}
	}
	if loopCfg := cfgMap(cfg, "loopholes"); loopCfg != nil {
		for _, name := range loopCfg.Keys() {
			if !allow(name) {
				continue
			}
			if _, seen := external[name]; seen {
				continue
			}
			spec := cfgMap(loopCfg, name)
			if spec != nil {
				if _, hasCmd := spec.Get("command"); hasCmd {
					external[name] = spec
					order = append(order, name)
				}
			}
		}
	}
	return order, external
}

// cgroupDelegateBackend is whether a launch on runtime rt has a container cgroup to delegate. The
// macos-user backend runs no container, so it plans and starts no delegate: with the pack selected
// by default (docs/reference/loophole-grants.md PD-13), planning one there spawned a
// keeper holding a service that cannot start. Apple Container is already excluded by
// HostServiceAdmittedOn.
func cgroupDelegateBackend(rt string) bool {
	return rt != "macos-user" // parity: NotApplicable — macos-user runs no container, so there is no container cgroup to delegate
}

// cgroupDelegateHonored is the cgroup delegate's SWITCH — the thing that replaced
// "the platform allows it, so it is running".
//
// HONORED, NOT Active(), and it is now the SAME shape as brokerLoopholeActive rather
// than the contrast this comment used to draw. It said that predicate "may stop at
// Active() because the broker's record is BUNDLED — yolo's own manifest, in yolo's own
// tree, under a name no pack may claim"; all three clauses expired on 2026-08-19, when
// the manifest moved into `packs/claude` and the reserved namespace was deleted with
// it (docs/reference/loophole-system.md, "What emptying the bundled channel left behind"). Both predicates ask `Active() &&
// MayRunHostCode` for one reason: the record comes from a PACK, so the origin gate is
// live, and starting a host-side listener on the strength of a pack's record is exactly
// the crossing that gate exists to govern.
//
// THE LOOKUP IS SHADOWABLE, and so is the broker's — the asymmetry this paragraph used
// to name is gone with the reservation (TestBrokerLookupIsUnshadowable was replaced by
// TestBrokerLookupIsPackExclusive, which asserts the surviving half: loophole names are
// sole-owned ACROSS PACKS, fatally, so a second claimant refuses the launch for everyone
// who selected the pack that already owns the name). A pack a user installs may ship a
// `cgroup-delegate` loophole and turn this on. That is precisely the case OQ-A3 already
// admits — "a fetched pack can declare itself on", bounded by the origin gate rather
// than by the declaration — and the bound here is unusually comfortable: installing a
// pack is a user-scope act, and the most this switch can buy is a capability the same
// user could grant with one config line. The delegate hands a jail control of ITS OWN
// cgroup and reads no host state (OQ-A4's own severity argument).
//
// It deliberately does NOT ask whether the record declares a host_daemon. A pack
// claiming this name with a daemon of its own gets that daemon spawned by the ordinary
// loop AND, if enabled, yolo's in-process delegate — which is two services rather than
// half of one, and is the shape the sprint prefers: nothing is silently dropped.
func (o *Options) cgroupDelegateHonored(set loopholes.Set) bool {
	lp, ok := set.Lookup(paths.BuiltinCgroupLoopholeName)
	if !ok {
		return false
	}
	return lp.Active() && set.MayRunHostCode(lp)
}

// stopLoopholes tears down handles WITH THE FROZEN GUARD STACK (do not
// reorder): stop each handle, then — when cname/rt are given — take the
// per-workspace flock NON-BLOCKING; if busy, a relaunch is mid-flight → leave the
// sockets dir alone. Else, if a container of this name STILL EXISTS, running or
// not, or the runtime cannot be asked whether one does, leave it alone. Else
// retire the fronted daemons' host-only upstream sockets and rmtree the sockets
// dir.
//
// EXISTS, not "is running". A relaunch drops the workspace lock once its container
// is seen running or once onStarted's bounded poll gives up, whichever comes first,
// so a relaunch whose container is still `created` can hold no lock and show no
// running container while its fronts are live and its endpoint files are published
// here. Only the existence probe (`ps -a`) sees it — the rule forgetGoneContainer
// already keeps in this same chain.
//
// Nothing else publishes into that dir, so "no container of this jail's name
// exists" is the whole liveness question. A host-wide singleton serving other
// jails never writes there: its rendezvous is keyed by the loophole name
// (paths.HostSingletonSocket), and each jail's endpoint file for it is published
// by that jail's own front, in the jail's keeper (keeper.go). The one exception is macos-user, whose
// caller passes no cname and so skips both guards. That is right there because the dir is the
// SESSION's own (servicessession.go): no relaunch or second session publishes into it, so its
// session's end is the whole liveness answer. It was wrong while two sessions of one workspace
// shared one dir, and the first to end removed the other's endpoints
// (docs/reference/host-daemon-ownership.md, OQ-HD10).
//
// THE RELAY REAP THAT USED TO SIT HERE IS GONE with internal/brokerrelay: a
// SIGTERM-and-wait on a pid file, an unlink of the relay's own socket, and an
// ordering comment about doing both before the rmtree. Nothing replaced it,
// because the front that took the relay's place is a goroutine in THIS process
// whose stop() ran in the loop above, and the daemon behind it is this jail's own,
// stopped (or detached) by that same stop() since HD-R1.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

type containerProbeResult struct {
	probed bool
	id     string
	known  bool
}

func (o *Options) stopLoopholes(handles []loopholeDaemon, socketsDir, cname, rt string) bool {
	failed, _, _ := o.stopLoopholesWithProbe(handles, socketsDir, cname, rt, false)
	return failed
}

func (o *Options) stopLoopholesWithProbe(handles []loopholeDaemon, socketsDir, cname, rt string, keepLock bool) (bool, containerProbeResult, *workspaceLock) {
	failed := o.stopLoopholeProcesses(handles)
	return o.retireSocketsDir(failed, socketsDir, cname, rt, keepLock, containerProbeResult{})
}

// stopLoopholeProcesses is the process half of stopping the host services: every handle's stop()
// and final-failure check, concurrently. It touches no file the container may still hold, which is
// why the keeper runs it while its own stop and confirmGone are still in flight (CBT-D7). It reports
// whether any handle's final save failed.
func (o *Options) stopLoopholeProcesses(handles []loopholeDaemon) bool {
	if len(handles) > 0 && o.Stderr != nil {
		if _, ok := o.Stderr.(*syncWriter); !ok {
			origStderr := o.Stderr
			o.Stderr = &syncWriter{w: origStderr}
			defer func() { o.Stderr = origStderr }()
		}
	}
	out := o.pr(o.Stderr)
	failedPerHandle := make([]bool, len(handles))
	var wg sync.WaitGroup
	for i, h := range handles {
		wg.Add(1)
		go func(i int, h loopholeDaemon) {
			defer wg.Done()
			// One span PER FRONT, not one for the loop: a fronted daemon's stop
			// is front-close (≤2s) plus a process-group SIGTERM→1s→SIGKILL, and
			// the question this exists to answer is WHICH daemon lingered
			// (design H3) — a single span around the loop answers only "one of
			// them did".
			sp := o.Perf.Span("shutdown.stop_front." + h.name)
			defer sp.End()
			// A PANICKING stop() IS REPORTED, not swallowed. The recover is here so
			// one wedged handle cannot abandon the rest of the teardown — but a bare
			// `_ = recover()` also erased the only evidence that a teardown step ran
			// and failed, leaving a daemon alive with nothing said about it. The
			// panic value is the whole diagnostic, so it goes in the line.
			defer func() {
				if r := recover(); r != nil {
					if h.finalFailure != nil {
						failedPerHandle[i] = true
					}
					out.printf("[yellow]Warning: stopping host service '%s' panicked: %v"+
						" — its process or its listener may still be running.[/yellow]", h.name, r)
				}
			}()
			if h.stop != nil {
				h.stop()
			}
			if h.finalFailure != nil {
				if err := h.finalFailure(); err != nil {
					failedPerHandle[i] = true
					out.printf("[bold red]The host service '%s' did not shut down cleanly (%v). Check its log, %s, before you launch again.[/bold red]", h.name, err, filepath.Join(loopholeLogDir(), "host-service-"+h.name+".log"))
				} else if h.finalStopObserved != nil {
					*h.finalStopObserved = true
				}
			}
		}(i, h)
	}
	wg.Wait()
	failed := false
	for _, f := range failedPerHandle {
		if f {
			failed = true
			break
		}
	}
	return failed
}

// retireSocketsDir is the filesystem half of stopLoopholesWithProbe, once the handles' processes
// are down: it takes the non-blocking workspace relaunch lock, asks the runtime whether a container
// of the name still exists, and only then retires the fronts' sockets and removes socketsDir
// (HSD-1). A non-zero proven is the keeper's own proven-absent answer from confirmGone, held under
// its exclusive keeper and session locks, so no second `ps` is run for it (CBT-D6); every other
// caller passes the zero value and is probed.
func (o *Options) retireSocketsDir(failed bool, socketsDir, cname, rt string, keepLock bool, proven containerProbeResult) (bool, containerProbeResult, *workspaceLock) {
	out := o.pr(o.Stderr)
	if socketsDir == "" {
		return failed, containerProbeResult{}, nil
	}

	var lock *workspaceLock
	if cname != "" {
		lockDir := filepath.Join(paths.GlobalStorage(), "locks")
		// Discarded deliberately: the only consequence of a failed MkdirAll is the
		// OpenFile below failing, which IS reported — reporting both would state one
		// fault twice.
		_ = os.MkdirAll(lockDir, 0o755)
		f, err := os.OpenFile(filepath.Join(lockDir, cname+".lock"), os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			// UNLOCKED TEARDOWN IS A DECISION, so it is said out loud. Without the
			// flock this teardown cannot tell a relaunch mid-flight from a jail that
			// ended, so the rmtree below may delete the endpoint files the NEXT launch
			// is publishing into — the failure mode the lock exists to prevent.
			out.printf("[yellow]Warning: could not take the relaunch lock for %s (%v); "+
				"tearing down its sockets dir without it.[/yellow]", cname, err)
		} else {
			if ferr := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); ferr != nil {
				// Nothing was written to this fd, so a Close error cannot lose data;
				// the flock we failed to take is released by the close either way.
				_ = f.Close()
				out.printf("[dim]Another yolo invocation is launching %s; "+
					"leaving its sockets dir alone.[/dim]", cname)
				return failed, containerProbeResult{}, nil
			}
			lock = &workspaceLock{f: f}
		}
	}
	if !keepLock {
		defer func() {
			if lock != nil {
				lock.Close()
			}
		}()
	}

	var probe containerProbeResult
	if cname != "" {
		// A MARK, not a span: if the runtime hangs here this mark is the last line in the
		// timing file — the dangling record that names where the prompt went to die (gap T2 in
		// docs/reference/perf-logging.md). The probe is BOUNDED now, by trackingProbeTimeout,
		// which is the keeper's rule for every runtime call it makes (JL-D34): a keeper stuck
		// here would hold every later launch of the workspace, and `yolo stop` too. A probe that
		// times out is "could not ask", which leaves the dir, as a failed one always did.
		o.Perf.Mark("shutdown.container_check")
		// TRI-STATE, not findExistingContainer's collapsed answer, which reads "the
		// runtime could not be asked" as "no container", and the rmtree below would
		// then delete a possibly-live jail's endpoint files on no answer at all.
		//
		// BOTH early returns also keep the fronted daemons' upstream sockets, on
		// purpose: frontSocketFile keys them by this jail's hash, which a relaunch of
		// the workspace reuses, so while a container of this name may exist they may
		// be a live relaunch's. Declining costs one directory and a few socket files
		// in /tmp: the next launch of this workspace unlinks each stale endpoint and
		// upstream socket before its spawn (reportStaleRemoval) and removes both at
		// its own teardown.
		id, known := proven.id, proven.known
		if !proven.probed {
			id, known = o.probeExistingContainer(cname, rt, trackingProbeTimeout)
		}
		if lock != nil {
			probe = containerProbeResult{probed: true, id: id, known: known}
		}
		if id != "" {
			out.printf("[dim]Container %s still exists; leaving its "+
				"sockets dir alone.[/dim]", cname)
			return failed, probe, lock
		}
		if !known {
			out.printf("[yellow]Warning: could not ask %s whether container %s still "+
				"exists; leaving its host-services dir %s in place. The next launch of "+
				"this workspace reuses it and removes it when that launch ends.[/yellow]",
				rt, cname, socketsDir)
			return failed, probe, lock
		}
	}
	// Fronted daemons' upstream sockets are host-only, so the rmtree below does
	// not cover them: a SIGTERMed daemon may unlink its own, a SIGKILLed one
	// cannot, and the leftover file would litter /tmp forever. A HOST-SCOPED
	// daemon's socket is not in this set and must not be — it is keyed by loophole
	// name, not by this jail's hash, and other jails are still using it.
	// frontShortHash, the key the spawn bound them under, so a macos-user session's dir retires
	// that session's sockets and no other's.
	if strings.HasPrefix(filepath.Base(socketsDir), hostServicesDirPrefix) {
		retireFrontSockets(frontShortHash(socketsDir))
	}
	if fileExists(socketsDir) {
		// A FAILED RMTREE IS THE STALE-ENDPOINT HAZARD this whole file keeps
		// defending against, one launch later: a surviving endpoint file names a port
		// nobody is on, and the next launch's readiness wait can be satisfied by it
		// instantly. The pre-spawn unlink is the other half of that defence, and it
		// reports too.
		if err := os.RemoveAll(socketsDir); err != nil {
			out.printf("[yellow]Warning: could not remove the host-services dir %s (%v); "+
				"stale endpoint files there can mislead the next launch.[/yellow]",
				socketsDir, err)
		}
	}
	return failed, probe, lock
}

// startCgroupDelegate starts the builtin cgroup delegate as an IN-PROCESS
// goroutine (no external binary), bound to <sockets_dir>/cgroup-delegate.sock.
// Skipped on macOS and non-cgroup-v2 Linux. The container cgroup is resolved
// lazily on the first request. See startCgroupDelegateInProc.
//
// # THE LAST AF_UNIX SERVICE, and it is not waiting on a client
//
// Every other host service is on loopback-tls (docs/reference/loophole-transport.md
// §8.4). The obvious reading of why this one is not — "its in-image client is
// still generated Python" — was true for the journal bridge and is FALSE here:
// cmd/yolo-cglimit is a baked Go binary. What does not survive the hop is
// SO_PEERCRED.
//
// The delegate's whole security model is kernel-attested identity
// (docs/reference/security-shim.md §2, "we never trust the container to identify
// itself"). `create_and_join` writes the peer's HOST-NAMESPACE PID — read off
// the connection by the kernel, never sent by the caller — into the job
// cgroup's cgroup.procs, and that write is what moves the caller into the
// cgroup. A TCP connection carries no peer credential at all, and a
// loopback-TLS FRONT is worse than nothing: SO_PEERCRED on the upstream Unix
// socket would then attest YOLO'S OWN pid, so the delegate would move the yolo
// run process into the jail's job cgroup.
//
// A client-supplied PID is not a substitute twice over: it is caller-asserted
// where the current value is kernel-attested, and it is a PID in the
// container's namespace where the host needs one in its own. Crossing that gap
// (NSpid translation, or a credential the transport can carry) is a security
// decision with its own design, not a transport swap — so it is deliberately
// NOT bundled into the transport retirement. This service stays on AF_UNIX
// until that decision is made.
//
// ⚠ macOS IS UNSERVED FOR AN EARLIER REASON THAN THE TRANSPORT, and this comment
// used to name the wrong one ("still broken for the virtiofs reason the
// unification exists to fix"). The delegate is cgroup v2, so the in-process start
// is Linux-only — off Linux startCgroupDelegateInProc returns false
// (cgddaemon_other.go) and no socket is bound at all. The virtiofs limitation is
// therefore never reached there, and retiring AF_UNIX would not serve macOS: only
// a kernel with cgroups would. The AF_UNIX argument above is about what keeps this
// service off loopback-TLS on the platform where it DOES run.
func (o *Options) startCgroupDelegate(cname, rt, socketsDir string) (loopholeDaemon, bool) {
	sockPath := filepath.Join(socketsDir, paths.CgdSocketName)
	stop, end, ok := o.startCgroupDelegateInProc(cname, rt, sockPath)
	if !ok {
		return loopholeDaemon{}, false
	}
	return loopholeDaemon{
		name:     paths.BuiltinCgroupLoopholeName,
		hostPath: sockPath,
		jailPath: paths.JailHostServicesDir + "/" + paths.CgdSocketName,
		// The _SOCKET spelling, because the VALUE is a socket path. See the
		// SO_PEERCRED argument above the function.
		envVarName: hostServiceSocketEnvVar(paths.BuiltinCgroupLoopholeName),
		stop:       stop,
		end:        end,
	}, true
}

// THE DELEGATE'S TWO REPORTERS ARE NOT HERE, and the build tag is the reason.
// `noteCgroupDelegateUnavailable` and `noteCgroupDelegateFailed` live beside their
// only callers in cgddaemon_linux.go, because the declines they describe are
// Linux-only facts — a kernel without cgroup v2, a bind, a chmod. This file has no
// build tag, so a reporter left here is unused on darwin and `GOOS=darwin
// staticcheck` says so (U1000). The alternative fix — a darwin call site — is the
// one cgddaemon_other.go rules out: off Linux the PLATFORM axis owns the message
// and a second line here would be the half-message loophole-system.md forbids.

// THE JOURNAL BRIDGE'S TWO FUNCTIONS USED TO LIVE HERE — `resolveJournalMode` and
// `startJournal` — and their absence is worth a paragraph, because it is the shape
// this sprint is deleting rather than two functions that happened to move.
//
// `resolveJournalMode` read the TOP-LEVEL `journal` config key and mapped
// off/user/full (plus the bool `true`) onto a `--mode` argv; `startJournal`
// hand-built a spec and called startExternalService with it, in a numbered step of
// its own beside the cgroup delegate. So the bridge was on because a key in CORE'S
// OWN CONFIG SCHEMA said so — one of exactly two loopholes core named by hand
// (docs/reference/loophole-system.md#current-values, the retired-top-level-keys row) —
// with no manifest, no `default_enabled`,
// no scope rule over the mode, and a reserved name enforced nowhere.
//
// It is now the official `journal` pack's manifest loophole, discovered and spawned
// by the same loop as everything else, with the mode a declared `settings` key
// (`full`, `scope: "user"`) delivered through the file `{settings}` names. Nothing
// replaced these two functions; the general path already did their job.

// killServiceGroup tears down a spawned host service's whole PROCESS GROUP.
//
// The spawn set Setsid, so the daemon leads its own session and group and a
// negative pid reaches everything it forked. Signalling only the direct child —
// what this replaces — left forked grandchildren running after deselection, the
// lockfile entry, and `yolo loopholes list` all forgot the loophole
// (docs/reference/loophole-system.md#retirement-what-happens-when-a-pack-goes-away
// accepted exactly this fix).
//
// exited is the channel the spawn-side cmd.Wait() goroutine closes; waiting on
// it rather than calling Wait here keeps the child reaped in exactly one place.
// The straggler SIGKILL also goes to the group: a daemon that ignored SIGTERM
// usually shields its children the same way.
//
// THE ESCALATION IS REPORTED, with the name and the grace it burned. A daemon
// that ignores SIGTERM costs every teardown that grace in wall clock and is the
// shape that leaves forked grandchildren behind, and the branch used to be a
// bare `_ = syscall.Kill(…, SIGKILL)` — so the one observable was a quit that
// took five seconds longer than it should and said nothing about which of N
// daemons spent them.
func killServiceGroup(out printer, name string, grace time.Duration, cmd *exec.Cmd, exited <-chan struct{}) {
	if cmd.Process == nil {
		return
	}
	pgid := cmd.Process.Pid // Setsid: the child is its own group leader
	// Discarded deliberately: the only realistic error is ESRCH, meaning the group
	// is already gone — in which case `exited` is already closed and the select
	// below takes that branch immediately. A signal that failed for any other
	// reason shows up as the grace expiring, which is reported.
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-exited:
	case <-timer.C:
		out.printf("[yellow]Warning: host service '%s' ignored SIGTERM for %s; "+
			"killing its process group.[/yellow]", name, grace)
		// Discarded for the SIGTERM's reason, narrowed: SIGKILL cannot be blocked,
		// so the only way it fails is ESRCH — the group exited between the grace
		// expiring and this line, which is the outcome we wanted anyway.
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	}
}

// A detached launch-input producer may take three bounded store locks during
// final harvest. Tests shorten this without changing other services' stop grace.
var serviceFinalExitWait = 35 * time.Second

func (o *Options) serviceFinalExitWait() time.Duration { return serviceFinalExitWait }

// serviceTermGraceDefault is how long a spawned host service's teardown waits
// after SIGTERM before SIGKILLing its process group. Tests shrink it via
// Options.ServiceTermGrace so the suite need not sleep for real; production
// always uses this value.
const serviceTermGraceDefault = time.Second

func (o *Options) serviceTermGrace() time.Duration {
	if o.ServiceTermGrace > 0 {
		return o.ServiceTermGrace
	}
	return serviceTermGraceDefault
}

// serviceReadyTimeoutDefault is the production readiness deadline for a spawned
// host service. Tests shrink it via Options.ServiceReadyTimeout to avoid real
// multi-second sleeps.
const serviceReadyTimeoutDefault = 30 * time.Second

// serviceRecheckInitial is the first retry delay after a filesystem event
// for a target path that was not yet reachable (for example, the window
// between bind(2) and listen(2) on a Unix socket).
const serviceRecheckInitial = time.Millisecond

// serviceRecheckMax caps the exponential backoff for rechecking an
// already-observed path.
const serviceRecheckMax = 25 * time.Millisecond

// serviceFallbackPollInterval is used only when no filesystem watch or
// notification channel is available for the readiness wait, or the channel
// ended without leaving the service reachable and there is no watch.
const serviceFallbackPollInterval = 10 * time.Millisecond

// watchServicePath is the readiness wait's filesystem watch. Replaceable so a test can stand in for
// a host that has none.
var watchServicePath = watchTargetPath

func (o *Options) serviceReadyTimeout() time.Duration {
	if o.ServiceReadyTimeout > 0 {
		return o.ServiceReadyTimeout
	}
	return serviceReadyTimeoutDefault
}

// The selected MCP launch-input daemon has a single 40-second startup budget
// across adoption and seed. Its readiness covers that budget without extending
// the 30s default for other host services.
var mcpAuthReadinessBudget = 45 * time.Second

// externalServiceReadyWaitHook, when non-nil (tests only), runs in startExternalService after
// cmd.Start and before the readiness deadline clock starts, so a fixture that must spawn a
// descendant or exit before the readiness budget is measured can synchronize on that event
// rather than racing process startup against a short wall-clock timeout.
var externalServiceReadyWaitHook func(name string, exited <-chan struct{})

func (o *Options) serviceReadyTimeoutFor(hd *loopholes.HostDaemon) time.Duration {
	if hd != nil && hd.Detach && hd.LaunchInput == "mcp-auth-share" {
		return mcpAuthReadinessBudget
	}
	return o.serviceReadyTimeout()
}

// waitServiceReadyUntil applies the caller's absolute readiness deadline. A per-jail
// startup-reason reader uses this same deadline so observing a refusal cannot extend it.
//
// refused closes when the daemon's startup-reason channel delivered an accepted record, and ENDS
// THE WAIT as a failure (docs/reference/host-service-startup-diagnostics.md#what-the-parent-accepts: the parent stops
// waiting on readiness, a refusal, an exit or the timeout). A daemon that refuses and stays alive
// would otherwise hold the launch for the whole window. Readiness keeps its authority: a service
// found reachable before the record is ready. nil, for a service without the channel, never closes.
func (o *Options) waitServiceReadyUntil(deadline time.Time, reachable func() bool,
	exited <-chan struct{}, refused <-chan struct{}, cmd *exec.Cmd) string {
	return o.waitServiceReadyUntilWithTimeout(deadline, reachable, exited, refused, cmd, o.serviceReadyTimeout())
}

func (o *Options) waitServiceReadyUntilWithTimeout(deadline time.Time, reachable func() bool,
	exited <-chan struct{}, refused <-chan struct{}, cmd *exec.Cmd, timeout time.Duration) string {
	return o.waitServiceReadyUntilWithEvents(deadline, "", nil, reachable, exited, refused, cmd, timeout)
}

func (o *Options) waitServiceReadyUntilWithEvents(
	deadline time.Time,
	awaitedPath string,
	readyNotify <-chan struct{},
	reachable func() bool,
	exited <-chan struct{},
	refused <-chan struct{},
	cmd *exec.Cmd,
	timeout time.Duration,
) string {
	// REAL WALL CLOCK, deliberately NOT o.Now(), and this is the one place the reason
	// is written down — the two other readiness deadlines in this file used to point at
	// relayKill for it, and relayKill went with internal/brokerrelay.
	//
	// o.Now is an INJECTABLE LOGICAL CLOCK that tests freeze to make reap decisions
	// deterministic. A drain or a readiness poll measured against a frozen clock never
	// advances past its deadline, so the loop spins until the thing it is waiting for
	// happens on its own — a unit suite that hangs rather than fails. The timeout
	// MAGNITUDE stays a seam (o.ServiceReadyTimeout) so tests need not sleep for real;
	// only the clock SOURCE is pinned to the wall, which is what keeps the frozen-clock
	// regression catchable. internal/prune's own kill path takes time.Now() for the
	// identical reason.
	var watcher pathWatcher
	var watchEvents <-chan struct{}
	if awaitedPath != "" {
		watcher = watchServicePath(awaitedPath)
		if watcher != nil {
			defer watcher.close()
			watchEvents = watcher.events()
		}
	}

	if reachable() {
		return ""
	}
	if !time.Now().Before(deadline) {
		return "did not become reachable within " + timeout.String()
	}

	deadlineTimer := time.NewTimer(time.Until(deadline))
	defer deadlineTimer.Stop()

	var recheckTimer *time.Timer
	var recheckC <-chan time.Time
	var recheckDelay time.Duration
	defer func() {
		if recheckTimer != nil {
			recheckTimer.Stop()
		}
	}()

	armRecheck := func(delay time.Duration) {
		if recheckTimer == nil {
			recheckTimer = time.NewTimer(delay)
			recheckC = recheckTimer.C
			return
		}
		if !recheckTimer.Stop() {
			select {
			case <-recheckTimer.C:
			default:
			}
		}
		recheckTimer.Reset(delay)
		recheckC = recheckTimer.C
	}

	if watchEvents == nil && readyNotify == nil {
		recheckDelay = serviceFallbackPollInterval
		armRecheck(recheckDelay)
	} else if awaitedPath != "" && fileExists(awaitedPath) {
		// The path already exists (for example, bind(2) completed before this
		// wait started); schedule a short recheck in case listen(2) completes
		// right after the initial probe.
		recheckDelay = serviceRecheckInitial
		armRecheck(recheckDelay)
	}

	cleanExited := false
	expiredMsg := func() string {
		if cleanExited {
			return "exited (status 0) and its service never became reachable within " +
				timeout.String()
		}
		return "did not become reachable within " + timeout.String()
	}

	for {
		select {
		case <-watchEvents:
			if reachable() {
				return ""
			}
			// The target path changed on disk (for example, bind(2) created the
			// socket just before listen(2)). Arm a short backoff recheck so we do
			// not stall until the deadline if no second fs event arrives.
			recheckDelay = serviceRecheckInitial
			armRecheck(recheckDelay)

		case <-readyNotify:
			// One event, the daemon's byte or its end of the pipe closing, and the channel has
			// nothing more to say. A service still unreachable is looked for the other ways:
			// without this recheck a host with no filesystem watch would stall to the deadline.
			readyNotify = nil
			if reachable() {
				return ""
			}
			if watchEvents == nil {
				recheckDelay = serviceFallbackPollInterval
				armRecheck(recheckDelay)
			}

		case <-recheckC:
			if reachable() {
				return ""
			}
			if !time.Now().Before(deadline) {
				return expiredMsg()
			}
			if watchEvents == nil && readyNotify == nil {
				recheckDelay = serviceFallbackPollInterval
			} else {
				recheckDelay *= 2
				if recheckDelay > serviceRecheckMax {
					recheckDelay = serviceRecheckMax
				}
			}
			armRecheck(recheckDelay)

		case <-refused:
			// Socket acceptance stays the authority (docs/reference/host-service-startup-diagnostics.md#what-the-parent-accepts): one more look before judging.
			if reachable() {
				return ""
			}
			return serviceRefusedStartup

		case <-exited:
			// One more look before judging: the daemon may have published and
			// then exited deliberately.
			if reachable() {
				return ""
			}
			if cmd != nil && cmd.ProcessState != nil && !cmd.ProcessState.Success() {
				return "exited at startup (" + cmd.ProcessState.String() + ")"
			}
			// Clean exit (daemonizing wrapper): keep waiting without the exited
			// channel so a closed channel cannot busy-spin select.
			exited = nil
			cleanExited = true

		case <-deadlineTimer.C:
			if reachable() {
				return ""
			}
			return expiredMsg()
		}
	}
}

// serviceRefusedStartup is the readiness failure for a daemon whose startup-reason record arrived
// before it became reachable. The record itself is what the launch reports.
const serviceRefusedStartup = "refused startup before it became reachable"

// startupDiagnosticsFailure is the line for a startup-reason channel that could not be made: a
// socketpair or the attempt token failed, which on a working host means it is out of descriptors.
func startupDiagnosticsFailure(name string, err error) string {
	return "yolo could not set up the channel that host service '" + name + "' uses to report startup problems (" + err.Error() +
		"), so the service did not start. Launch again. If this repeats, the host may be out of " +
		"file descriptors. Raise the limit `ulimit -n` shows in the shell you launch from, then launch again."
}

// refusalExitGrace bounds how long a start that received a refusal waits for the daemon's own
// exit before recording it as alive and killing it.
const refusalExitGrace = time.Second

// transportLegacySocket is GONE, and its absence is the fact worth recording.
//
// It was this pipeline's private label for a host service still published as an
// AF_UNIX socket, needed because `unix-socket` was REMOVED from
// loopholes.validTransports rather than deprecated (loophole-transport.md §7.4)
// and no manifest can name it. Two built-ins used it. The journal bridge moved
// to loopback-tls; the cgroup delegate is IN-PROCESS and never reaches
// startExternalService at all (see startCgroupDelegate for why it stays on a
// socket, and it is not the client). Nothing passes a legacy transport to
// startExternalService any more, so the constant went unused — leaving it
// spelled would be an invitation.
//
// The socket branch in startExternalService below did NOT go with it: an empty
// transport still lands there, which is the live path for a `loopholes:` config
// entry that declares only a `command`.

// preflightLaunchInputCommand runs before Produce or publication. Only direct
// daemon argv and a positional argument to an exact sh/bash -c script are data
// positions. Script interpolation and interpreter wrappers (including env with
// flags or assignments) cannot prove that the path avoids another parse.
func (o *Options) preflightLaunchInputCommand(name string, spec *jsonx.OrderedMap) bool {
	cmd := asAnyList(mapGet(spec, "command"))
	if len(cmd) == 0 {
		o.pr(o.Stderr).print("[red]yolo did not start the host service '" + name + "': its settings declare no start command for it. If you maintain the pack, declare a direct command, then launch again.[/red]")
		return false
	}
	command := filepath.Base(pyStrCoerce(cmd[0]))
	shell := isShellCommand(command)
	positionalShell := (command == "sh" || command == "bash") && len(cmd) > 2 && pyStrCoerce(cmd[1]) == "-c"
	unprovenInterpreter := launchInputUnprovenInterpreter(command)
	for i, arg := range cmd {
		if !strings.Contains(pyStrCoerce(arg), loopholedecl.TokenLaunchInput) {
			continue
		}
		if i == 0 || unprovenInterpreter || (shell && (!positionalShell || i < 4)) {
			o.pr(o.Stderr).print("[red]yolo did not start the host service '" + name + "': its start command uses {launch_input} in a form yolo does not support. If you maintain the pack, pass {launch_input} as a direct argument, or as positional data after sh -c 'exec daemon \"$1\"' --, then launch again.[/red]")
			return false
		}
	}
	return true
}

func commandUsesLaunchInput(cmd []any) bool {
	for _, arg := range cmd {
		if strings.Contains(pyStrCoerce(arg), loopholedecl.TokenLaunchInput) {
			return true
		}
	}
	return false
}

// Wrappers and non-shell script interpreters do not expose a provable data
// position without interpreting their own option syntax and nested commands.
func launchInputUnprovenInterpreter(command string) bool {
	switch command {
	case "env", "timeout", "nohup", "nice", "setsid", "stdbuf", "busybox", "script", "xargs", "perl", "ruby", "node", "lua", "php", "awk":
		return true
	}
	return command == "python" || strings.HasPrefix(command, "python2") || strings.HasPrefix(command, "python3")
}

// resolveDaemonArgv turns a host daemon's declared `command` into the argv that
// will actually run: ~ expanded, {endpoint}/{socket} substituted with daemonPath,
// the placement rule applied, and the bare `yolo` launcher token self-exec'd.
// Returns ok=false having already printed the refusal.
//
// EXTRACTED, not duplicated, when the host-wide singleton path arrived. The four
// steps below are a sequence whose ORDER carries two separate decisions — the
// placement check runs after substitution and before SelfExecArgv (see its
// comment) — and a second copy of that ordering is exactly the kind of drift that
// leaves one spawn path gated and the other not.
func (o *Options) resolveDaemonArgv(name string, spec *jsonx.OrderedMap, daemonPath string) ([]string, bool) {
	cmdTemplate := asAnyList(mapGet(spec, "command"))
	if len(cmdTemplate) == 0 {
		o.pr(o.Stderr).print("[red]Host service '" + name + "' has no command; skipping[/red]")
		return nil, false
	}
	if commandUsesLaunchInput(cmdTemplate) && !o.preflightLaunchInputCommand(name, spec) {
		return nil, false
	}
	var cmdArgs []string
	for _, s := range o.stableDaemonArgv(name, cmdTemplate, daemonPath) {
		// {repository_scope}: the scope file THIS launch wrote for a brokered loophole
		// (brokeredscope.go). A per-launch fact, like {socket}, so it resolves here and not
		// at load. With no file there is no approved scope to hand the daemon, and it does
		// not start.
		scoped, ok := o.scopeTokenArg(name, s)
		if !ok {
			o.pr(o.Stderr).print("[red]Host service '" + name + "' names its repository scope, and " +
				"this launch wrote none for it; not starting it[/red]")
			return nil, false
		}
		input, ok := o.launchInputTokenArg(name, scoped)
		if !ok {
			o.pr(o.Stderr).print("[red]yolo did not start the host service '" + name + "': it could not prepare the service's private settings file. " + hostServiceBugStep + "[/red]")
			return nil, false
		}
		cmdArgs = append(cmdArgs, input)
	}
	// The PLACEMENT rule, applied to what is about to be EXECUTED: a daemon
	// program living inside the workspace this launch mounts :rw (or inside the
	// jail-home tree) is rewritable by the agent between launches, so no earlier
	// gate — who declared it, what the lockfile recorded, what the banner printed —
	// says anything about the bytes that will run. Checked here rather than only in
	// config validation because a MANIFEST's host_daemon.cmd never passes through
	// that validator, and deliberately BEFORE SelfExecArgv: after the substitution
	// argv[0] is yolo's own path, which during nested-jail verification legitimately
	// lives in the workspace.
	if probs := o.daemonPlacementProblems(name, cmdArgs); len(probs) > 0 {
		p := o.pr(o.Stderr)
		for _, prob := range probs {
			p.print("[red]Refusing to start host service '" + name + "': " + prob + "[/red]")
		}
		return nil, false
	}
	// A manifest host_daemon.cmd of the form
	// ["yolo","internal","daemon",<name>,"--socket",…] re-execs the running yolo
	// binary as the daemon. Substituting os.Executable() for the bare "yolo"
	// token makes the spawn immune to PATH divergence — the jail agent's PATH
	// need not contain "yolo" (the old console-script name `yolo-host-processes`
	// wasn't on it, which broke the spawn). A config loophole's own command
	// (argv[0] != "yolo") is left untouched. The token becomes the launch's PINNED yolo, never
	// os.Executable() (pinnedexec.go): without a pin, or with a changed one, the daemon is not started.
	argv, err := o.selfExecArgv(cmdArgs)
	if err != nil {
		p := o.pr(o.Stderr)
		p.print("[red]Not starting host service '" + name + "': " + richtext.Escape(err.Error()) + "[/red]")
		return nil, false
	}
	return argv, true
}

// stableDaemonArgv is the part of a daemon's argv that no launch input changes: its template with
// a leading "~" expanded and {endpoint}/{socket} replaced by daemonPath. It is remembered per launch
// for the same name, path, home and template. {endpoint} is canonical; {socket} stays an accepted
// alias so a third-party manifest written against the older name keeps working. Both expand to the
// same host-side path — the framework decides what that path IS, which is the whole point of owning
// the transport. (Under publishes:"socket" that path is the upstream socket; a MANIFEST naming
// {endpoint} there was already refused at load, so the alias only ever fires for a config entry,
// whose daemon wants the socket path whichever spelling it used.) The mutable tokens
// ({repository_scope}, {launch_input}) are NOT in this memo: resolveDaemonArgv substitutes them
// from this launch's files on every call, and the pinned yolo is checked before every exec.
func (o *Options) stableDaemonArgv(name string, template []any, daemonPath string) []string {
	parts := []string{name, daemonPath, os.Getenv("HOME")}
	for _, a := range template {
		parts = append(parts, pyStrCoerce(a))
	}
	key := strings.Join(parts, "\x00")
	unlock := o.lockLoopholeState()
	defer unlock()
	if words, ok := o.daemonArgvStable[key]; ok {
		return append([]string(nil), words...)
	}
	words := make([]string, 0, len(template))
	for _, a := range template {
		s := pyStrCoerce(a)
		if strings.HasPrefix(s, "~") {
			s = expandUser(s)
		}
		s = strings.ReplaceAll(s, "{endpoint}", daemonPath)
		s = strings.ReplaceAll(s, "{socket}", daemonPath)
		words = append(words, s)
	}
	if o.daemonArgvStable == nil {
		o.daemonArgvStable = map[string][]string{}
	}
	o.daemonArgvStable[key] = words
	return append([]string(nil), words...)
}

// daemonPlacementProblems is the placement rule's answer for name's argv, remembered per launch
// once it is clean. The rule reads only the argv, the workspace and the jail home's path, never the
// disk, so the same three always answer the same. Only that is remembered: the scope and input
// files are looked up each time, and the pinned yolo is checked before every exec (selfExecArgv).
func (o *Options) daemonPlacementProblems(name string, argv []string) []string {
	key := strings.Join(append([]string{o.placementWorkspace(), paths.GlobalHome()}, argv...), "\x00")
	unlock := o.lockLoopholeState()
	clean := o.placementClean[key]
	unlock()
	if clean {
		return nil
	}
	probs := config.LoopholePlacementProblems("loopholes."+name+".command", argv, o.placementWorkspace())
	if len(probs) == 0 {
		unlock := o.lockLoopholeState()
		if o.placementClean == nil {
			o.placementClean = map[string]bool{}
		}
		o.placementClean[key] = true
		unlock()
	}
	return probs
}

func isShellCommand(command string) bool {
	switch filepath.Base(command) {
	case "sh", "bash", "dash", "zsh", "ksh", "ash", "fish", "csh", "tcsh":
		return true
	}
	return false
}

// reportStaleRemoval unlinks a dead predecessor's artifact before a spawn and
// reports the one outcome that changes what happens next: a file that is still
// there.
//
// ENOENT IS THE NORMAL CASE and says nothing, so this is silent on every healthy
// launch. Anything else is worth a line precisely because the consequence is
// invisible otherwise: a surviving endpoint file satisfies the readiness wait
// instantly and yolo then reports a service the jail can never dial, while a
// surviving upstream socket fails the fresh daemon's bind with EADDRINUSE. Both
// used to be `_ = os.Remove(path)`, which is the silent-decision shape this file
// is being cleaned of.
func (o *Options) reportStaleRemoval(what, name, path string) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		o.pr(o.Stderr).printf("[yellow]Warning: could not remove the stale %s for '%s' at %s "+
			"(%v); a surviving one can make this launch report a service the jail "+
			"cannot reach.[/yellow]", what, name, path, err)
	}
}

// startExternalService is the common host-service path: substitute the host-side
// path into the argv, expand ~, spawn, wait for the service to become REACHABLE.
// Returns the handle on success.
//
// transport (with hd's publishes) selects what the daemon brings up and how we
// wait for it:
//
//   - loopback-tls, publishes "endpoint" (the default) — an endpoint FILE, and
//     the wait predicate parses it (svcendpoint.Probe). Existence is not health
//     there: a truncated or older-format file would otherwise read as healthy
//     forever, so the daemon is never respawned and the jail can never reach it.
//   - loopback-tls, publishes "socket" — the daemon binds a plain AF_UNIX socket
//     at a host-only upstream path (frontSocketFile), waited for by CONNECT with
//     its own deadline; then yolo starts a svcendpoint front and publishes the
//     endpoint file itself. The jail sees exactly what the first mode gives it.
//   - anything else — a unix socket in the services dir, waited for by
//     existence, exactly as before.
//
// The third branch is not dead and is not a safety net for a typo: it is the
// live path for a `loopholes:` config entry that declares only a `command` and
// therefore carries no transport at all. (It used to also carry the two
// built-ins on the retired socket transport; the journal bridge has moved to
// loopback-tls and the cgroup delegate is in-process, so an EMPTY transport is
// all that reaches it now.) An empty transport landing here is the conservative
// direction — the fallback keeps the path that works rather than assuming a
// publication that never happens.
//
// hd is the loophole's parsed host_daemon (nil for the built-ins and for
// anything else with no manifest-shaped daemon); only its Publishes/RequestEnd
// are read here — the argv still arrives through spec's "command".
func (o *Options) startExternalService(
	name string, spec *jsonx.OrderedMap, socketsDir, transport, advertiseHost string,
	hd *loopholes.HostDaemon,
) (loopholeDaemon, bool) {
	if spec == nil {
		return loopholeDaemon{}, false
	}
	serviceSpan := o.Perf.SpanWith("launch.start_loophole",
		perf.Attr{Key: "service", Value: name},
		perf.Attr{Key: "reused", Value: "false"})
	defer serviceSpan.End()
	traceCtx := o.keeperTraceContext(serviceSpan)
	loopbackTLS := transport == loopholes.TransportLoopbackTLS
	fronted := loopbackTLS && hd != nil && hd.Publishes == loopholes.PublishesSocket
	leaf := name + ".sock"
	if loopbackTLS {
		leaf = name + paths.ServiceEndpointExt
	}
	hostPath := filepath.Join(socketsDir, leaf)
	// Remove a dead predecessor's artifact BEFORE the spawn. Without this the wait
	// below can succeed against a stale endpoint file naming a port nobody is on,
	// and every client then dials a dead address.
	o.reportStaleRemoval("endpoint file", name, hostPath)
	// daemonPath is what the DAEMON brings up. Under publishes:"endpoint" it is
	// hostPath itself; under publishes:"socket" it is a host-only upstream socket
	// OUTSIDE the :rw-mounted services dir (frontSocketFile says why), with
	// yolo's front publishing hostPath in front of it.
	daemonPath := hostPath
	if fronted {
		daemonPath = frontSocketFile(frontShortHash(socketsDir), name)
		// Retire a dead predecessor's upstream socket BEFORE the spawn, for
		// retireFrontSockets' reasons: a leftover file would fail the fresh
		// daemon's bind with EADDRINUSE, and would satisfy any existence-shaped
		// wait instantly (the wait below is a connect for exactly that reason).
		o.reportStaleRemoval("upstream socket", name, daemonPath)
		// And the stop marker `yolo host-daemon stop` may have left for a copy no supervisor was
		// watching any more: it names that copy's pids, never this one's (hostdaemonsupervise.go).
		hostservice.ClearStopMarker(daemonPath)
	}
	resolveSpan := serviceSpan.Child("launch.start_loophole.resolve_argv",
		perf.Attr{Key: "service", Value: name})
	cmdArgs, ok := o.resolveDaemonArgv(name, spec, daemonPath)
	resolveSpan.End()
	if !ok {
		outcome := o.nextStartupAttempt(hostservice.StartupOwnerLaunch, name)
		outcome.Kind = hostservice.StartupKindPreflightRefused
		outcome.Phase = hostservice.StartupPhasePreflight
		return loopholeDaemon{name: name, startupOutcome: outcome}, false
	}
	if o.Workspace != "" && len(cmdArgs) >= 4 && cmdArgs[1] == "internal" && cmdArgs[2] == "daemon" && cmdArgs[3] == "http-auth-proxy" {
		cmdArgs = append(cmdArgs, "--workspace", o.Workspace)
	}
	outcome := o.nextStartupAttempt(hostservice.StartupOwnerLaunch, name)
	failed := func(kind hostservice.StartupKind, phase hostservice.StartupPhase) (loopholeDaemon, bool) {
		outcome.Kind = kind
		outcome.Phase = phase
		return loopholeDaemon{name: name, startupOutcome: outcome}, false
	}
	var snapshotCleanup func()
	snapshotOwned := false
	if snapshot := o.takeSettingsSnapshot(name); snapshot != nil {
		if snapshot.cleanup != nil {
			stable := loopholes.SettingsFileFor(name)
			for i, arg := range cmdArgs {
				cmdArgs[i] = strings.ReplaceAll(arg, stable, snapshot.path)
			}
			snapshotCleanup = snapshot.cleanup
		}
	}
	defer func() {
		if !snapshotOwned && snapshotCleanup != nil {
			snapshotCleanup()
		}
	}()
	logDir := filepath.Join(paths.GlobalStorage(), "logs")
	// Discarded deliberately: a failed MkdirAll surfaces as the OpenFile below
	// failing, which IS reported — one fault, one line.
	_ = os.MkdirAll(logDir, 0o755)
	logPath := filepath.Join(logDir, "host-service-"+name+".log")
	// env overrides.
	env := os.Environ()
	envSet := false
	// The advertise host reaches the daemon as an env var on THIS HOST-SIDE CHILD —
	// never inside a jail, so it carries none of the inheritance objection that keeps
	// the token out of the environment. One variable rather than a per-daemon flag:
	// a flag would have to be added to every daemon's flag set (three today, every
	// future one) and would make the framework's contract with a daemon two
	// placeholders instead of one.
	if loopbackTLS && advertiseHost != "" {
		env = append(env, svcendpoint.AdvertiseHostEnv+"="+advertiseHost)
		envSet = true
	}
	if e := cfgMap(spec, "env"); e != nil {
		for _, k := range e.Keys() {
			if v, ok := mapGet(e, k).(string); ok {
				if strings.HasPrefix(v, "~") {
					v = expandUser(v)
				}
				env = append(env, k+"="+v)
			}
		}
		envSet = true
	}
	// The jail this daemon serves, for the line it logs at start (PH-D9): the container name, or the
	// workspace's key at macos-user. Set AFTER the declared env, which a later entry wins over, so a manifest cannot rename it.
	env = append(env, helperpin.EnvJail+"="+o.jailName())
	// The backend socket lives outside this publication directory. Bind the
	// trusted endpoint locator only on the host child, after manifest/inherited
	// env, and retain it with this exact spawn's supervisor restarts.
	privateEnv := env[:0]
	for _, entry := range env {
		if !strings.HasPrefix(entry, hostservice.PublicationPathEnv+"=") &&
			!strings.HasPrefix(entry, hostservice.ReadyFDEnv+"=") &&
			!strings.HasPrefix(entry, hostservice.ReadyPathEnv+"=") &&
			!strings.HasPrefix(entry, jailtrace.Env+"=") {
			privateEnv = append(privateEnv, entry)
		}
	}
	env = privateEnv
	if fronted {
		env = append(env, hostservice.PublicationPathEnv+"="+hostPath)
	}
	envSet = true
	// newCmd is the daemon's process, before its start: the argv, the environment and the log,
	// one spelling for the first spawn and every restart its supervisor makes
	// (hostdaemonsupervise.go), so a restart is the same daemon. lf is the log it writes, nil
	// with logErr when the log could not be opened (the daemon still starts: its log is
	// diagnostics). The first spawn's startup-reason channel is added to its own command only.
	newCmd := func() (cmd *exec.Cmd, lf *os.File, logErr error) {
		cmd = exec.Command(cmdArgs[0], cmdArgs[1:]...)
		// Bounded at open (internal/logcap): past the cap the log moves to one archived
		// generation. Trimmed in place, because the same log is held open by this loophole's
		// daemon in every other jail running it.
		if lf, logErr = logcap.Open(logPath, 0o644); logErr == nil {
			cmd.Stdout, cmd.Stderr = lf, lf
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		// A KEEPER'S DAEMON ENDS WITH THE KEEPER (JL-D32): it leads a session of its own, so no pane
		// close reaches it, and no reaper kills it, so after a SIGKILLed keeper it would run on unowned.
		if o.keeperMode {
			setChildDeathSignal(cmd.SysProcAttr)
		}
		if envSet {
			cmd.Env = append([]string(nil), env...)
		}
		return cmd, lf, logErr
	}
	spawnSpan := serviceSpan.Child("launch.start_loophole.spawn",
		perf.Attr{Key: "service", Value: name})
	cmd, lf, logErr := newCmd()
	var reasonConn net.Conn
	var reasonChild *os.File
	var reasonAttempt string
	if hd != nil && hd.StartupReason {
		var channelErr error
		reasonConn, reasonChild, reasonAttempt, channelErr = hostservice.NewStartupReasonChannel()
		if channelErr != nil {
			spawnSpan.End()
			o.pr(o.Stderr).print("[red]" + richtext.Escape(startupDiagnosticsFailure(name, channelErr)) + "[/red]")
			outcome.ReasonRead = hostservice.StartupReasonReadOutcome{Kind: hostservice.StartupReasonReadChannelFault,
				Phase: hostservice.StartupReasonReadPhaseUnknown, Fault: hostservice.StartupReasonFaultUnavailable}
			return failed(hostservice.StartupKindChannelSetupFailed, hostservice.StartupPhaseChannel)
		}
		outcome.ReasonRead = hostservice.StartupReasonReadOutcome{Kind: hostservice.StartupReasonReadUnknown}
		cmd.ExtraFiles = append(cmd.ExtraFiles, reasonChild)
	}
	// One of yolo's own daemons says when it is bound; any other command is watched for.
	var ready *readyPipe
	if isInternalDaemonCommand(asAnyList(mapGet(spec, "command"))) {
		ready = newReadyPipe()
	}
	defer ready.close()
	serviceLog := ""
	if lf != nil {
		serviceLog = logPath
	} else {
		// THE DAEMON STILL STARTS — its log is diagnostics, not a dependency — but
		// every failure line below ends in "see <logPath>", and sending a reader to a
		// file that was never opened is worse than the silence it replaced. So the one
		// launch where that advice is false says so here, once, before it is given.
		o.pr(o.Stderr).printf("[yellow]Warning: host service '%s' will run with no log: "+
			"could not open %s (%v).[/yellow]", name, logPath, logErr)
	}
	if reasonConn != nil || traceCtx != "" || ready != nil {
		firstEnv := append([]string(nil), env...)
		if reasonConn != nil {
			firstEnv = append(firstEnv,
				hostservice.StartupReasonFDEnv+"=3",
				hostservice.StartupReasonAttemptEnv+"="+reasonAttempt,
				hostservice.StartupReasonServiceEnv+"="+name)
		}
		if traceCtx != "" {
			firstEnv = append(firstEnv, jailtrace.Env+"="+traceCtx)
		}
		cmd.Env = firstEnv
		ready.attach(cmd, daemonPath)
	}
	startErr := cmd.Start()
	ready.started()
	spawnSpan.End()
	if startErr != nil {
		if reasonChild != nil {
			_ = reasonChild.Close()
		}
		if reasonConn != nil {
			_ = reasonConn.Close()
		}
		o.pr(o.Stderr).print("[red]Failed to launch host service '" + name + "': " + startErr.Error() + "[/red]")
		return failed(hostservice.StartupKindDaemonStartFailed, hostservice.StartupPhaseSpawn)
	}
	outcome.Spawned = true
	outcome.Process = hostservice.StartupProcessAlive
	outcome.Readiness = hostservice.StartupReadinessNotReady
	outcome.Phase = hostservice.StartupPhaseReadiness
	if reasonChild != nil {
		_ = reasonChild.Close()
	}
	// Reap the child from a goroutine so the readiness wait can see an exit the
	// moment it happens. The check this replaces read cmd.ProcessState inline,
	// which only cmd.Wait() populates — and nothing called it — so the check was
	// dead code and an instantly-crashing daemon silently burned the whole
	// readiness deadline, serially, one per daemon.
	exited := make(chan struct{})
	// Wait's error is discarded because it is a RESTATEMENT of cmd.ProcessState,
	// which waitServiceReady reads and reports ("exited at startup (<status>)").
	// Reporting both would say one exit twice, in two wordings.
	go func() { _ = cmd.Wait(); close(exited) }()
	// A canceled activation kills the daemon here, which ends every wait below at once.
	o.liveSpawn.track(cmd, exited, true)

	// Wait for the service to become reachable. Real wall clock inside,
	// deliberately NOT o.Now() — see waitServiceReady.
	waitSpan := serviceSpan.Child("launch.start_loophole.wait_ready",
		perf.Attr{Key: "service", Value: name})
	reachable := func() bool { return fileExists(hostPath) }
	awaited := hostPath
	// What a passing wait establishes: a bare file's existence is an observation, while a
	// Probe or an accepting connect is acceptance.
	readyEvidence := hostservice.StartupReadinessObserved
	if loopbackTLS || fronted {
		readyEvidence = hostservice.StartupReadinessAccepted
	}
	if loopbackTLS {
		reachable = func() bool { return svcendpoint.Probe(hostPath) }
	}
	if fronted {
		// The fronted daemon's own readiness is its socket ACCEPTING A CONNECT —
		// never bare existence, which a leftover file would satisfy instantly
		// (the same reason Probe rather than existence is the health predicate
		// everywhere else), and never the endpoint file, which yolo itself
		// publishes only after this wait succeeds.
		reachable = func() bool { return socketConnectable(daemonPath, time.Second) }
		awaited = daemonPath
	}
	if externalServiceReadyWaitHook != nil {
		externalServiceReadyWaitHook(name, exited)
	}
	readyWait := o.serviceReadyTimeoutFor(hd)
	readyDeadline := time.Time{}
	type reasonReadResult struct {
		read hostservice.StartupReasonReadOutcome
	}
	var reasonResults chan reasonReadResult
	var reasonReadDone chan struct{}
	var reasonReadCancel context.CancelFunc
	// recordAccepted closes once the reader holds an accepted record, which ends the readiness
	// wait (waitServiceReadyUntil). The result itself still travels on reasonResults.
	var recordAccepted chan struct{}
	if reasonConn != nil {
		readyDeadline = time.Now().Add(readyWait)
		readCtx, cancel := context.WithCancel(context.Background())
		reasonReadCancel = cancel
		reasonResults = make(chan reasonReadResult, 1)
		reasonReadDone = make(chan struct{})
		recordAccepted = make(chan struct{})
		go func() {
			defer close(reasonReadDone)
			// The reader's own return closes the parent end too, whichever deadline fired first, so no
			// path leaves it open for a descendant holding the child end (docs/reference/host-service-startup-diagnostics.md#what-the-parent-accepts).
			defer reasonConn.Close()
			read := hostservice.ReadStartupReasonOutcome(readCtx, reasonConn, name, reasonAttempt, readyDeadline)
			reasonResults <- reasonReadResult{read: read}
			if read.Kind == hostservice.StartupReasonReadRecord {
				close(recordAccepted)
			}
		}()
	}
	failure := ""
	if reasonConn == nil {
		// Keep the legacy readiness path and its caller-owned timeout for services without
		// the opt-in startup-reason channel.
		failure = o.waitServiceReadyUntilWithEvents(time.Now().Add(readyWait), awaited, ready.notify(), reachable, exited, nil, cmd, readyWait)
	} else {
		failure = o.waitServiceReadyUntilWithEvents(readyDeadline, awaited, ready.notify(), reachable, exited, recordAccepted, cmd, readyWait)
	}
	var readResult reasonReadResult
	readReceived := false
	if failure != "" && reasonResults != nil {
		if remaining := time.Until(readyDeadline); remaining > 0 {
			timer := time.NewTimer(remaining)
			select {
			case readResult = <-reasonResults:
				readReceived = true
			case <-timer.C:
				select {
				case readResult = <-reasonResults:
					readReceived = true
				default:
				}
			}
			timer.Stop()
		} else {
			select {
			case readResult = <-reasonResults:
				readReceived = true
			default:
			}
		}
	}
	if reasonReadCancel != nil {
		reasonReadCancel()
		_ = reasonConn.Close()
		<-reasonReadDone
		if !readReceived {
			select {
			case readResult = <-reasonResults:
				readReceived = true
			default:
			}
		}
	}
	if readReceived {
		outcome.ReasonRead = readResult.read
		if readResult.read.Kind == hostservice.StartupReasonReadRecord {
			outcome.ReasonClass = readResult.read.ReasonClass
			outcome.Reason = readResult.read.Reason
			outcome.Remedy = readResult.read.Remedy
			if failure != "" && readResult.read.ReasonClass == "configuration" {
				o.recordStartupRefusal(&hostStartupRefusal{
					name: name, class: readResult.read.ReasonClass,
					reason: readResult.read.Reason, remedy: readResult.read.Remedy,
				})
			}
		}
	}
	if failure == serviceRefusedStartup {
		// A refusing daemon ordinarily exits right after its record. A short look, inside the
		// readiness deadline, lets the outcome carry that exit and its status rather than the
		// instant between the write and the exit; one that stays alive is killed below.
		if grace := min(refusalExitGrace, time.Until(readyDeadline)); grace > 0 {
			timer := time.NewTimer(grace)
			select {
			case <-exited:
			case <-timer.C:
			}
			timer.Stop()
		}
	}
	waitSpan.End()
	select {
	case <-exited:
		outcome.Process = hostservice.StartupProcessExited
		// exited closes only after the one cmd.Wait returned, so ProcessState is set and
		// ordered before this read. A signalled child has no exit code (ExitCode is -1):
		// its status stays unknown rather than invented.
		if ps := cmd.ProcessState; ps != nil && ps.ExitCode() >= 0 {
			outcome.ProcessExitStatusKnown = true
			outcome.ProcessExitStatus = ps.ExitCode()
		}
	default:
		outcome.Process = hostservice.StartupProcessAlive
	}
	if failure == "" {
		outcome.Kind = hostservice.StartupKindReady
		outcome.Readiness = readyEvidence
	} else {
		outcome.Readiness = hostservice.StartupReadinessNotReady
		switch {
		case readReceived && readResult.read.Kind == hostservice.StartupReasonReadRecord:
			outcome.Kind = hostservice.StartupKindCooperativeRefusal
		case outcome.Process == hostservice.StartupProcessExited:
			outcome.Kind = hostservice.StartupKindProcessExited
		default:
			outcome.Kind = hostservice.StartupKindReadinessTimedOut
		}
	}

	if failure != "" {
		// SIGKILL the GROUP (Setsid at spawn), not just the direct child: a
		// daemon that failed readiness may still have forked something. The error is
		// discarded because SIGKILL cannot be blocked: the only way it fails is ESRCH,
		// meaning the group is already gone — which the failure clause below is about
		// to report in its own words.
		//
		// EXCEPT A DAEMON THAT DECLARES `detach`, which gets its SIGTERM and is left to finish:
		// its work starts before its socket binds (a credential daemon's first proactive
		// refresh), and a slow bind is no reason to cut a refresh that may already have
		// redeemed a single-use token upstream.
		if hd != nil && hd.Detach {
			detachService(cmd)
		} else {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		if !o.hasStartupRefusal() {
			// Not fatal — ordinary reachability failures keep their established severity. A typed
			// configuration refusal is returned to the caller below, before this derived symptom.
			// Any other cooperative refusal is the daemon's own cause, so it is printed FIRST, and
			// literal, never markup.
			if outcome.Kind == hostservice.StartupKindCooperativeRefusal {
				line := "[yellow]Warning: host service '" + name + "' refused startup: " + richtext.Escape(outcome.Reason)
				if outcome.Remedy != "" {
					line += " Fix: " + richtext.Escape(outcome.Remedy)
				}
				o.pr(o.Stderr).print(line + "[/yellow]")
			}
			o.pr(o.Stderr).print("[yellow]Warning: host service '" + name + "' " + failure +
				" — " + o.unreachableBy() + " cannot reach it. Expected " + awaited +
				"; see " + logPath + "[/yellow]")
		}
		return loopholeDaemon{name: name, startupOutcome: outcome, inputExited: exited}, false
	}
	// THE DAEMON IS SUPERVISED from here on (hostdaemonsupervise.go, OQ-HD5, HD-D25): a death this
	// process did not cause is reported and restarted with the same argv, env, path and log, bounded,
	// and only a give-up or a retired state directory leaves it down. Started below, once the
	// handle is whole; a front that fails to publish stops the first process without it.
	sup := newDaemonSupervisor(name, serviceLog, cmd, exited)
	if o.workspaceEventsAllowed && o.Workspace != "" {
		sup.workspace = o.Workspace
		sup.launchID = o.launchID()
		pid := 0
		if cmd != nil && cmd.Process != nil {
			pid = cmd.Process.Pid
		}
		jailhistory.AppendBestEffort(o.Workspace, jailhistory.Event{
			Launch: o.launchID(),
			By:     jailhistory.SideHost,
			Kind:   jailhistory.KindDaemonStarted,
			Name:   name,
			PID:    pid,
		})
	}
	serviceStream := o.launchStderr()
	sup.say = supervisorSay(serviceLog, launchLogOnly(serviceStream))
	sup.wrapperExit = func(*exec.Cmd) bool {
		if !reachable() {
			return false
		}
		if hd != nil && hd.LaunchInput != "" {
			launchInputMu.Lock()
			kept := o.launchInputFiles[name]
			launchInputMu.Unlock()
			o.pr(o.Stderr).print("[yellow]Warning: yolo cannot tell when the host service's process exits, so it kept the service's private settings file at " + richtext.Escape(kept) + ". Once the service has stopped, delete only that file.[/yellow]")
		}
		return true
	}
	if fronted {
		// The copies `yolo host-daemon stop` acts on are the ones at a front socket, and its marker
		// sits beside that socket. A restart's removal of the socket's siblings clears it too.
		sup.stoppedByVerb = func(pid int) bool { return hostservice.TakeStopMarker(daemonPath, pid) }
	}
	// A RESTART RUNS THE SAME PINNED YOLO OR NONE (PH-D6, section 3.4): where this daemon was started
	// from the pin, a pin that is gone or changed turns a restart into a give-up naming the stop step.
	// Not a fallback to os.Executable(), which would be the different-build restart this removes.
	if pin := o.helperPin; pin != nil && cmdArgs[0] == pin.Path {
		pinned, step := *pin, o.stopStep()
		sup.restartBlocked = func() string {
			if pinned.Unchanged() {
				return ""
			}
			return pinGoneClause(pinned.Path) + " It stays down until the jail is launched again: " + step + "."
		}
	}
	sup.start = func() (*exec.Cmd, <-chan struct{}, error) {
		// The dead process's artifact first, as the first spawn removed a predecessor's: a leftover
		// endpoint file satisfies the wait at once, and a leftover socket fails the bind.
		_ = os.Remove(daemonPath)
		if fronted {
			removeSocketSiblings(daemonPath)
		}
		next, nextLog, _ := newCmd()
		if err := next.Start(); err != nil {
			if nextLog != nil {
				_ = nextLog.Close()
			}
			return nil, nil, err
		}
		if nextLog != nil {
			_ = nextLog.Close() // the child holds its own descriptor
		}
		nextExited := make(chan struct{})
		go func() { _ = next.Wait(); close(nextExited) }()
		o.liveSpawn.track(next, nextExited, false)
		return next, nextExited, nil
	}
	sup.ready = func(next *exec.Cmd, nextExited <-chan struct{}) string {
		// A teardown ends the wait at once: restart reads the stop before the clause this
		// returns, so the stop's wording never reaches a line, and supervision ends with the
		// teardown rather than at the readiness deadline.
		readyTimeout := o.serviceReadyTimeout()
		return o.waitServiceReadyUntilWithEvents(time.Now().Add(readyTimeout), awaited, nil, reachable, nextExited, sup.stopCh, next, readyTimeout)
	}
	sup.abandon = func(next *exec.Cmd) {
		if hd != nil && hd.Detach {
			detachService(next)
			return
		}
		_ = syscall.Kill(-next.Process.Pid, syscall.SIGKILL)
	}
	// WHAT THE KEEPER WATCHES (keeperwatch.go): the supervision's end, and below, for a fronted
	// daemon, the front too, since either going leaves the jail's clients with nothing. A death the
	// supervisor restarted is not an end. Nor is a clean exit that leaves the service reachable:
	// that is the daemonizing wrapper waitServiceReady accepts, which handed the service to a child
	// of its own, so its exit is not the service's end, and the end of that child is one this
	// process cannot see.
	end := sup.end()
	// jail_endpoint is canonical; jail_socket stays an accepted alias, for the same
	// reason {socket} does — silently ignoring a third-party loophole's override key
	// over a rename is worse than carrying two spellings.
	jailPath := paths.JailHostServicesDir + "/" + leaf
	if loopbackTLS {
		jailPath = hostServiceEndpointPath(name)
	}
	if v := mapStr(spec, "jail_endpoint"); v != "" {
		jailPath = v
	} else if v := mapStr(spec, "jail_socket"); v != "" {
		jailPath = v
	}
	envVar := hostServiceSocketEnvVar(name)
	if loopbackTLS {
		envVar = hostServiceEnvVar(name)
	}
	out := o.pr(o.launchStderr())
	var finalErr error
	checkFinalExit := hd != nil && hd.Detach && hd.LaunchInput != ""
	var finalStatus func() error
	var finalStopObserved *bool
	if checkFinalExit {
		finalStatus = func() error { return finalErr }
		finalStopObserved = new(bool)
	}
	// stopCurrent is the teardown's stop of whichever process the supervisor holds now, marked
	// stopping first so the stop is never read as a death and restarted.
	stopCurrent := func() {
		sup.stop(func(cur *exec.Cmd, curExited <-chan struct{}) {
			alreadyExited := false
			select {
			case <-curExited:
				alreadyExited = true
			default:
			}
			o.stopService(o.pr(o.launchStderr()), name, hd, cur, curExited)
			if !checkFinalExit {
				return
			}
			if alreadyExited {
				finalErr = fmt.Errorf("it stopped before yolo asked it to")
				return
			}
			timer := time.NewTimer(o.serviceFinalExitWait())
			defer timer.Stop()
			select {
			case <-curExited:
				if cur == nil || cur.ProcessState == nil || !cur.ProcessState.Success() {
					finalErr = fmt.Errorf("it exited with an error")
				}
			case <-timer.C:
				finalErr = fmt.Errorf("it did not stop within %s", o.serviceFinalExitWait())
			}
		})
	}
	stop := stopCurrent
	if fronted {
		// The daemon's socket accepts; now publish the jail-facing half. The
		// front is started only AFTER the upstream wait on purpose: ServeFront
		// publishes as soon as it binds, so starting it earlier would let the
		// endpoint probe succeed while the daemon never came up, and every
		// authenticated connection would then be silently dropped at the dial
		// (docs/reference/loophole-transport.md#two-server-shapes-and-how-a-manifest-selects-one).
		frontSpan := serviceSpan.Child("launch.start_loophole.front_publish",
			perf.Attr{Key: "service", Value: name})
		frontStop := make(chan struct{})
		// frontDone closes when the front's listener is actually closed. Without it
		// stop() only ASKS the front to stop, so "the endpoint file is gone once
		// stop() returns" was true by timing rather than by construction — the
		// listener's Close (which unlinks the file, retiring the jail's credential)
		// races the caller. frontFailed carries the front's BIND error; see frontRun.
		frontDone, frontFailed := frontRun(hostPath, advertiseHost, daemonPath, frontStop,
			svcendpoint.FrontOptions{
				HalfCloseUpstream: hd.RequestEnd == loopholes.RequestEndEOF,
				// The daemon's own declaration decides, and the two ways to
				// declare one default OPPOSITE ways on purpose. A MANIFEST is
				// written against yolo's transport, so its default is
				// preamble-on and a dumb pipe says `"preamble": false`
				// (loopholedecl.HostDaemon.Preamble). A yolo-jail.jsonc
				// `loopholes:` entry is an argv for a third-party program that
				// is already running for somebody, so discover.go defaults it
				// OFF and `"preamble": true` is the opt-in. Either way the
				// answer arrives here as one bool on the record — this call
				// site does not know which kind of declaration produced it,
				// and must not.
				NoPreamble: !hd.Preamble,
				Label:      o.crossingLabel,
			})
		failure := frontPublishFailure(hostPath, readyWait, frontFailed)
		frontSpan.End()
		if failure != "" {
			// The daemon's own socket accepted a connect above; it is the front that failed.
			outcome.Kind = hostservice.StartupKindTransportFailed
			outcome.Phase = hostservice.StartupPhaseFront
			close(frontStop)
			o.stopService(out, name, hd, cmd, exited)
			// Discarded: cleanup on a path that is already reporting a failure. A
			// socket left behind here is retired by the next launch's pre-spawn
			// unlink or by retireFrontSockets, and both of those report.
			_ = os.Remove(daemonPath)
			removeSocketSiblings(daemonPath)
			// Same loudness contract as the daemon wait above: this is the state
			// in which the daemon is healthy and the jail still cannot reach it,
			// and `failure` is what distinguishes a front that could not BIND from
			// one that simply never published inside the deadline.
			o.pr(o.Stderr).print("[yellow]Warning: the listener for host service '" + name +
				"' " + failure + " — " + o.unreachableBy() + " cannot reach it. See " +
				logPath + "[/yellow]")
			return loopholeDaemon{name: name, startupOutcome: outcome, inputExited: exited}, false
		}
		end = firstEnd(end, frontEnd(frontDone, frontFailed))
		stop = func() {
			// Close the front FIRST — its listener's Close unlinks the endpoint
			// file, retiring the jail's credential — then the daemon group, then
			// the upstream socket, which a SIGKILLed daemon cannot unlink itself.
			close(frontStop)
			// WAIT for that Close, bounded: an unbounded wait would let a wedged
			// front hold up every teardown, and the sockets-dir rmtree in
			// stopLoopholes is the backstop if this ever expires — REPORTED, because
			// past this point the endpoint file and the per-jail credential inside it
			// may outlive the jail, and the backstop is another function's job.
			o.awaitFrontClosed("host service", name, hostPath, frontDone, frontStopGrace)
			// The daemon's own teardown, detach or kill (stopService). A detached daemon
			// may still be finishing a request when the lines below remove its sockets:
			// its front is already closed, so nothing can reach it by them, and the
			// connection it is serving is unaffected.
			stopCurrent()
			// Discarded: teardown litter only, and self-limiting — the next launch's
			// pre-spawn unlink and retireFrontSockets both target this exact path and
			// both report what they cannot remove.
			_ = os.Remove(daemonPath)
			removeSocketSiblings(daemonPath)
		}
	}
	if snapshotCleanup != nil {
		priorStop := stop
		stop = func() {
			priorStop()
			snapshotCleanup()
		}
		snapshotOwned = true
	}
	h := loopholeDaemon{
		name:              name,
		hostPath:          hostPath,
		jailPath:          jailPath,
		envVarName:        envVar,
		stop:              stop,
		finalFailure:      finalStatus,
		finalStopObserved: finalStopObserved,
		startupOutcome:    outcome,
		end:               end,
		log:               serviceLog,
	}
	if fronted {
		h.upstream = daemonPath
	}
	if hd != nil && hd.LaunchInput != "" {
		h.inputExited, h.inputUnknown = sup.inputExitObserved()
	}
	go sup.run()
	return h, true
}

// crossingLabelFor is how a launch names its jail on every crossing its fronts record
// (svcendpoint.CrossingLabel, rendered by internal/crossaudit as `cname=… ws=…`): the
// container name, and the short code launches.log keys the workspace by. A `yolo host` launch
// has no container, so it records no cname and the host notch's code, `host:<code>`, the
// spelling its perf log already uses (hostNotchLabel), so a reader tells its crossings from a
// jail's at a glance.
func crossingLabelFor(cname, rt string) svcendpoint.CrossingLabel {
	code := paths.JailShortHash(cname)
	if rt == hostNotchRuntime {
		return svcendpoint.CrossingLabel{Workspace: "host:" + code}
	}
	return svcendpoint.CrossingLabel{Container: cname, Workspace: code}
}

// hostServicesDirPrefix names the per-jail host-services dir:
// <prefix><8hex-of-cname>. See paths.HostServicesDirName.
const hostServicesDirPrefix = "yolo-host-services-"

// frontSocketFile is the upstream AF_UNIX socket a PER-JAIL publishes:"socket"
// daemon binds — HOST-ONLY, in /tmp: leaving it in the :rw-mounted services dir
// would keep the retired socket transport reachable from inside the jail — which
// is what retiring it forbids — and would let the jail unlink the daemon's own
// socket. That directory holds endpoint files and nothing else.
//
// Since HD-R1 every host daemon a launch starts binds one of these (paths.FrontSocketFile).
// A machine-wide daemon an OLDER yolo left running binds paths.HostSingletonSocket instead,
// keyed by loophole name, which is also why retireFrontSockets below cannot reach it.
func frontSocketFile(shortHash, name string) string {
	return paths.FrontSocketFile(shortHash, name)
}

// frontShortHash keys a fronted daemon's upstream socket to its jail. The
// sockets dir is normally /tmp/yolo-host-services-<8hex>; reusing that hash
// lets stopLoopholes find every front socket from the dir name alone. Any other
// dir hashes its whole path instead: a dir without the prefix (tests), and a
// macos-user SESSION's dir, /tmp/yolo-host-services-<8hex>-<random>
// (servicessession.go).
//
// THE SESSION'S KEY MUST NOT START WITH ITS WORKSPACE'S HASH. Trimmed like a jail's,
// it would be "<8hex>-<random>", and a container teardown of the same workspace name
// retires by the glob /tmp/yolo-front-<8hex>-*.sock (retireFrontSockets), which
// matches it. A hash of the path is a key of its own.
func frontShortHash(socketsDir string) string {
	base := filepath.Base(socketsDir)
	if h := strings.TrimPrefix(base, hostServicesDirPrefix); h != base && isJailShortHash(h) {
		return h
	}
	return sha1Hex8(socketsDir)
}

// isJailShortHash reports whether s has paths.JailShortHash's form: eight lowercase hex digits.
func isJailShortHash(s string) bool {
	if len(s) != 8 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// retireFrontSockets removes every PER-JAIL fronted daemon's upstream socket for
// one jail: a SIGTERMed daemon may unlink its own socket, a SIGKILLed one cannot,
// and the leftover file would make the next launch's fresh daemon fail its bind
// with EADDRINUSE (the pre-spawn unlink in startExternalService covers relaunch;
// this covers a jail that simply ends).
//
// The glob is keyed by the jail's hash, so another jail's daemon socket (and an older
// yolo's host-wide one) is unreachable from here BY CONSTRUCTION rather than by a check
// somebody has to remember — which is the property that keeps one jail ending from cutting
// off every other jail's credential path.
//
// BOTH ERRORS ARE DISCARDED, and both are safe. Glob's only error is
// ErrBadPattern, which a pattern built from frontSocketFile cannot be. A failed
// Remove leaves one file in /tmp whose every consequence is reported elsewhere: the
// only thing that reads this path again is the same jail's next launch, whose
// pre-spawn unlink reports what it cannot remove (reportStaleRemoval), and a fresh
// daemon that hits EADDRINUSE fails its readiness wait loudly.
func retireFrontSockets(shortHash string) {
	matches, _ := filepath.Glob(frontSocketFile(shortHash, "*"))
	for _, m := range matches {
		_ = os.Remove(m)
		// And what the daemon bound beside it under the same name (removeSocketSiblings).
		removeSocketSiblings(m)
	}
}

// frontStopGrace bounds how long a fronted service's stop() waits for the front
// goroutine to close its listener (which unlinks the endpoint file). Short
// because the wait is for a Close, not for I/O: past it, stopLoopholes'
// sockets-dir rmtree is the backstop — and the expiry is REPORTED at both stop()
// sites, because until that rmtree runs the endpoint file still carries a live
// per-jail credential.
const frontStopGrace = 2 * time.Second

// awaitFrontClosed waits for a front's listener to finish closing and REPORTS the
// one outcome that is not silence: the grace expiring.
//
// ONE reporter for both stop() paths, and the grace is a parameter, because the
// alternative is what was here — the same bare `select { case <-frontDone: case
// <-time.After(frontStopGrace): }` written twice, with the timeout branch empty in
// both. Past that branch the endpoint file still exists and the per-jail bearer token
// inside it is still valid, and the only thing that retires it is a *different*
// function's rmtree (stopLoopholes), which this teardown does not wait for and which
// declines outright if a container is still running. So it is exactly a decision with
// a security consequence and no observable, which is the shape this file is being
// cleaned of.
//
// kind is the service's scope word ("host service" / "host-wide service"), because
// which one lingered decides who is affected: a per-jail front outlives one jail, a
// host-wide one is shared.
func (o *Options) awaitFrontClosed(kind, name, endpointPath string, done <-chan struct{}, grace time.Duration) {
	select {
	case <-done:
	case <-time.After(grace):
		o.pr(o.Stderr).printf("[yellow]Warning: the listener for %s '%s' did not close within "+
			"%s; its endpoint file %s and the credential in it may outlive this "+
			"jail.[/yellow]", kind, name, grace, endpointPath)
	}
}

// frontRun starts a svcendpoint front for one daemon and returns the two channels
// its caller needs: done, closed when the front's listener is actually closed (which
// unlinks the endpoint file and retires this jail's credential), and failed.
//
// FAILED IS THE POINT OF THIS HELPER. Both call sites used to spell the goroutine by
// hand as `_ = svcendpoint.ServeFrontWithOptions(…)`, so a front that could not come
// up produced exactly ONE observable — the publication wait timing out seconds later,
// saying "did not publish" and nothing about why. That is the shape a bind collision
// takes, and it is diagnosable only from the error this channel carries.
//
// It is silent on every healthy path and cannot cost a launch a line:
// ServeFrontWithOptions returns non-nil only when the LISTEN fails, while a listener
// closed on stop returns nil (svcendpoint/front.go's accept loop).
func frontRun(publishPath, advertiseHost, upstreamPath string, stop <-chan struct{},
	opts svcendpoint.FrontOptions) (done <-chan struct{}, failed <-chan error) {
	d := make(chan struct{})
	f := make(chan error, 1)
	go func() {
		defer close(d)
		if err := svcendpoint.ServeFrontWithOptions(
			publishPath, advertiseHost, upstreamPath, stop, opts); err != nil {
			f <- err
		}
	}()
	return d, f
}

// frontPublishFailure waits for a front to publish a COMPLETE endpoint file and
// returns "" when it does, else a clause naming WHY — its caller prefixes the
// service and appends the log. startExternalService uses it (the host-wide spawn path
// that also did, startHostSingleton, was deleted with HD-R1).
//
// Content, not existence (svcendpoint.Probe): the file is written temp+rename so a
// reader cannot see a torn line, but an older or crashed publisher can still leave
// a file that parses as nothing usable — and treating that as "published" hands the
// jail an address it can never dial.
//
// TWO DISTINGUISHABLE FAILURES, deliberately, because they call for different next
// steps: the front's listen FAILED (its error, available at once — so the rest of the
// deadline is not burned reporting a symptom of it), or nothing published and the
// deadline passed, which names the path and the duration. A timeout that says neither
// converts "the port was taken" into "the capability is missing".
func frontPublishFailure(endpointPath string, timeout time.Duration, failed <-chan error) string {
	// Real wall clock, deliberately NOT o.Now() — see waitServiceReady.
	deadline := time.Now().Add(timeout)

	watcher := watchTargetPath(endpointPath)
	var watchEvents <-chan struct{}
	if watcher != nil {
		defer watcher.close()
		watchEvents = watcher.events()
	}

	if svcendpoint.Probe(endpointPath) {
		return ""
	}
	select {
	case err, ok := <-failed:
		if !ok {
			failed = nil
		} else if err != nil {
			return "could not bind its listener: " + err.Error()
		}
	default:
	}
	if !time.Now().Before(deadline) {
		return "did not publish " + endpointPath + " within " + timeout.String()
	}

	deadlineTimer := time.NewTimer(time.Until(deadline))
	defer deadlineTimer.Stop()

	var fallbackC <-chan time.Time
	if watchEvents == nil {
		ticker := time.NewTicker(serviceFallbackPollInterval)
		defer ticker.Stop()
		fallbackC = ticker.C
	}

	for {
		select {
		case <-watchEvents:
			if svcendpoint.Probe(endpointPath) {
				return ""
			}
		case err, ok := <-failed:
			if !ok {
				failed = nil
			} else if err != nil {
				return "could not bind its listener: " + err.Error()
			}
		case <-fallbackC:
			if svcendpoint.Probe(endpointPath) {
				return ""
			}
		case <-deadlineTimer.C:
			if svcendpoint.Probe(endpointPath) {
				return ""
			}
			select {
			case err, ok := <-failed:
				if ok && err != nil {
					return "could not bind its listener: " + err.Error()
				}
			default:
			}
			return "did not publish " + endpointPath + " within " + timeout.String()
		}
	}
}

// socketConnectable is a plain connect() probe. The dial error is the ANSWER (false)
// rather than something to report: every caller turns it into a failure clause of its
// own naming the path and the deadline, and Close's error is discarded because nothing
// was written or read — a probe that connected has already learned everything it
// asked.
func socketConnectable(sockPath string, timeout time.Duration) bool {
	conn, err := net.DialTimeout("unix", sockPath, timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// packUpgradeDoorwayOffByDefault is set only by internal/cli/run's TestMain, because the
// package test binary (run.test) does not link internal/cli's `pack-upgrade` daemon handler.
var packUpgradeDoorwayOffByDefault bool

// packUpgradeStopGrace bounds how long startPackUpgradeDoorway's stop() waits for the
// pack-upgrade daemon child to exit after SIGTERM before sending SIGKILL.
const packUpgradeStopGrace = 2 * time.Second

// packUpgradeSocketsDir returns the host-services directory where startPackUpgradeDoorway
// publishes pack-upgrade.endpoint. On macos-user every host service must publish inside the
// launch's per-session directory (o.servicesSession.dir), which satisfies
// paths.IsHostServicesSessionDirName so macosuser's Seatbelt profile and ACL grants allow
// the sandbox to read it. Returning "" refuses to publish (never falls back to ".").
func (o *Options) packUpgradeSocketsDir(rt, socketsDir string) string {
	if rt == "macos-user" { // parity: HonoredBy — macos-user host services publish into o.servicesSession.dir for Seatbelt/ACL access
		if o.servicesSession == nil {
			return ""
		}
		return o.servicesSession.dir
	}
	return socketsDir
}

// startPackUpgradeDoorway starts `yolo internal daemon pack-upgrade` fronted by
// svcendpoint.ServeFrontWithOptions at <socketsDir>/pack-upgrade.endpoint (LPU-D5).
// Supported on podman and macos-user; withheld under the seal and on Apple Container.
func (o *Options) startPackUpgradeDoorway(cname, rt string, cfg *jsonx.OrderedMap, socketsDir, liveDir, liveFilesDir, packTreeDir string) (loopholeDaemon, bool) {
	if o.Sealed || packUpgradeDoorwayOffByDefault || liveDir == "" || (rt != "podman" && rt != "macos-user") { // parity: Dropped — Apple Container does not support the live pack-upgrade doorway (LPU-D5)
		return loopholeDaemon{}, false
	}
	socketsDir = o.packUpgradeSocketsDir(rt, socketsDir)
	if socketsDir == "" {
		return loopholeDaemon{}, false
	}

	daemonSock := filepath.Join(socketsDir, "pack-upgrade.daemon.sock")
	endpointPath := filepath.Join(socketsDir, "pack-upgrade"+paths.ServiceEndpointExt)
	_ = os.Remove(daemonSock)
	_ = os.Remove(endpointPath)

	argv, err := o.selfExecArgv([]string{
		"yolo", "internal", "daemon", "pack-upgrade",
		"--socket", daemonSock,
		"--live-dir", liveDir,
		"--live-files-dir", liveFilesDir,
		"--pack-tree", packTreeDir,
		"--workspace", o.Workspace,
		"--runtime", rt,
		"--cname", cname,
		// The keeper that starts this doorway ends it too: a keeper killed outright runs no stop(), so
		// the daemon watches this pid (HD-R1) and exits when it is gone.
		"--end-with-pid", strconv.Itoa(os.Getpid()),
	})
	if err != nil {
		o.pr(o.Stderr).printf("[yellow]Warning: could not resolve pack-upgrade doorway binary: %v[/yellow]", err)
		return loopholeDaemon{}, false
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	ready := newReadyPipe()
	defer ready.close()
	ready.attach(cmd, daemonSock)
	err = cmd.Start()
	ready.started()
	if err != nil {
		o.pr(o.Stderr).printf("[yellow]Warning: could not start pack-upgrade doorway: %v[/yellow]", err)
		return loopholeDaemon{}, false
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()

	readyTimeout := o.serviceReadyTimeout()
	failure := o.waitServiceReadyUntilWithEvents(
		time.Now().Add(readyTimeout),
		daemonSock,
		ready.notify(),
		func() bool { return socketConnectable(daemonSock, 200*time.Millisecond) },
		exited,
		nil,
		cmd,
		readyTimeout,
	)
	if failure != "" {
		o.pr(o.Stderr).printf("[yellow]Warning: pack-upgrade doorway %s[/yellow]", failure)
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		}
		_ = os.Remove(daemonSock)
		return loopholeDaemon{}, false
	}

	advertiseHost := o.advertiseHostFor(rt, cfg)
	frontStop := make(chan struct{})
	frontDone, frontFailed := frontRun(endpointPath, advertiseHost, daemonSock, frontStop, svcendpoint.FrontOptions{
		HalfCloseUpstream: true,
		NoPreamble:        true,
		Label:             o.crossingLabel,
	})
	if pubFailure := frontPublishFailure(endpointPath, readyTimeout, frontFailed); pubFailure != "" {
		o.pr(o.Stderr).printf("[yellow]Warning: pack-upgrade doorway front %s[/yellow]", pubFailure)
		close(frontStop)
		o.awaitFrontClosed("host service", "pack-upgrade", endpointPath, frontDone, frontStopGrace)
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		}
		_ = os.Remove(daemonSock)
		return loopholeDaemon{}, false
	}

	stop := func() {
		close(frontStop)
		o.awaitFrontClosed("host service", "pack-upgrade", endpointPath, frontDone, frontStopGrace)
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			select {
			case <-exited:
			case <-time.After(packUpgradeStopGrace):
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
		}
		_ = os.Remove(daemonSock)
		_ = os.Remove(endpointPath)
	}

	return loopholeDaemon{
		name:     "pack-upgrade",
		hostPath: endpointPath,
		jailPath: hostServiceEndpointPath("pack-upgrade"),
		stop:     stop,
	}, true
}

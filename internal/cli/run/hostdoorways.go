package run

// hostdoorways.go is the `yolo host` launch's LAUNCH-OWNED DOORWAYS
// (docs/reference/host-notch-services.md HS-D15, the doorway rule, ruled 2026-09-29; HS-D21 records
// this build). A DOORWAY is that ruling's word for the thin adapter an agent's client talks to,
// which checks the launch's caller token and forwards to a credential service's host daemon.
// The rule: the host daemon is the same on every backend, and the doorway opens on whichever
// loopback the agent sees. A container has a loopback of its own, so there the doorway is a jail
// daemon; a macos-user sandbox shares the Mac's, so that launch opens it outside Seatbelt
// (macosuserdoorways.go); and an agent `yolo host` runs is this machine's own process, so the
// host launch opens it the same way, through the same mechanism: internal/launchservice's
// admission, its plan at a settled address and caller token, its start and its stop.
//
// WHICH DOORWAYS. The ones a selected pack's pointer serves for the agent this launch runs: a
// PROFILE-SERVED daemon (coined in internal/packload's profileserved.go: every pointer naming it
// is gated on a profile or a provider platform) whose gate the agent's selection satisfies, a
// platform gate counting only for an agent with a client of that platform (HS-D23), and whose
// loophole is enabled. That is aws-auth's AWS container-credentials adapter for an agent on a
// Bedrock provider (OQ-CN7 (b): the jail starts it on the same condition). A doorway whose
// pointer is ungated, which the Codex refresh adapter is, is not opened here: its pointer
// reaches every agent the host composes and serves none of them but codex, and `yolo host --
// codex` already serves that URL from the managed adapter (HS-D20).
//
// WHERE AND TO WHOM IT ANSWERS is settled here, before the composition: a loopback port this
// launch reserves (launchservice's reserve.go; never the declared 1461, which a jail sharing this
// loopback may hold) and hands the doorway at its start, so the host-service front Start binds
// before it cannot be given the port, and a caller token minted for this launch.
// The composition then serves the daemon at that address (HostDoorways.Served), so aws-auth's
// AWS_CONTAINER_CREDENTIALS_FULL_URI and its scoped AWS_CONTAINER_AUTHORIZATION_TOKEN name the
// listener this launch starts, for the one agent whose selection asked for it.
//
// WHAT IT FORWARDS TO is the route the host already has for this daemon (HS-D19): the aws-auth
// host service, reached through the front a session of this launch publishes over the host-wide
// singleton, exactly the front a macos-user session publishes (startLoopholesMatching, with this
// file's runtime name taking that arm's session dir and loopback advertise).
//
// ⚠ THE LOOPBACK IS THE MACHINE'S. There is no network namespace at the host notch, so the
// nested-jail blindness AGENTS.md describes does not apply here, and nothing here is a
// loopback-forwarding question: the doorway binds 127.0.0.1 on the one stack the agent uses.

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/helperpin"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/launchservice"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// hostNotchRuntime is the runtime name the loophole lifecycle is handed for a `yolo host`
// launch: not a backend (no jail is launched), the name the lifecycle's two per-runtime choices
// read, a session dir of the launch's own and a front advertising 127.0.0.1
// (startLoopholesMatching, sharesLauncherNetns).
const hostNotchRuntime = "host"

// HostDoorways is one `yolo host` launch's doorways: the ones it opens, where each answers,
// its caller tokens, and why each doorway-capable daemon it leaves closed is closed.
type HostDoorways struct {
	plans []*launchservice.Plan
	// listen maps each opened doorway's name to its served address.
	listen map[string]string
	// notOpened maps a profile-served daemon whose pointer this launch composes and withholds
	// to the clause saying why the launch did not open it (packload's WithNotServedWhy).
	notOpened map[string]string
	// set is the loophole set of the packs this launch selected, for the start, and packs the
	// selected packs that ship an opened doorway, for the disclosure before it.
	set   loopholes.Set
	packs []*packload.Pack
	// forService is every doorway a carried agent's platform alone asks for
	// (PlanHostDoorwaysFor), sorted: its pointer is the launch-owned service's, never the agent's.
	forService []string
	// pin, jail and stopStep are the launch's pinned yolo, the label its host services log as the
	// jail they serve, and the stop step their give-up line names (PinnedTo).
	pin      *helperpin.Pin
	jail     string
	stopStep string
	// setup is the launch's setup, which the session Start opens names (ForSetup).
	setup setup.Setup
}

// ForSetup names the launch's setup, which the session Start opens records, so `yolo ps` lists
// the launch under it (named-setups.md SU-D11). Called before Start.
func (d *HostDoorways) ForSetup(s setup.Setup) {
	if d != nil {
		d.setup = s
	}
}

// PinnedTo hands the doorways' host services the launch's pinned yolo
// (docs/reference/pinned-host-helpers.md): they run from it, a restart that finds it replaced gives up
// naming stopStep, and jail labels them in their start lines. Called before Start; a launch that
// pins none leaves them to refuse to start, never to run another build.
func (d *HostDoorways) PinnedTo(pin *helperpin.Pin, jail, stopStep string) {
	if d != nil {
		d.pin, d.jail, d.stopStep = pin, jail, stopStep
	}
}

// PlanHostDoorways plans the doorways of a `yolo host` launch of packs, the packs its selection
// function chose, whose one agent's selection the gate reads as sel (packload.SelectionOf). cfg
// is the user-scope config the launch composes from. opens is whether the front door owns its
// command's lifetime (`yolo host --` does; `yolo host env` and `yolo host apply` run no process
// a doorway could live beside), and launch is the spelling that would open them, for a front
// door that does not.
func PlanHostDoorways(cfg *jsonx.OrderedMap, packs []*packload.Pack, sel packload.GateSelection,
	opens bool, launch string) (*HostDoorways, error) {
	return PlanHostDoorwaysFor(cfg, packs, sel, opens, launch, nil)
}

// PlanHostDoorwaysFor is PlanHostDoorways for a launch whose launch-owned service carries the
// agents in carried through a via or a carrier (docs/reference/host-notch-services.md HS-D30): a
// clientless one of them is a doorway's client after all, since the service signs its requests
// with the credential the doorway serves, so its platform asks for the doorway as a client's
// does (HS-D32, narrowing HS-D23). A doorway only such an agent's platform asked for is recorded
// as the service's alone (ForService), for the launch to hand its pointer to the service's input
// and keep it out of the agent's environment.
func PlanHostDoorwaysFor(cfg *jsonx.OrderedMap, packs []*packload.Pack, sel packload.GateSelection,
	opens bool, launch string, carried []string) (*HostDoorways, error) {
	d := &HostDoorways{listen: map[string]string{}, notOpened: map[string]string{}}
	// AN AGENT WITH NO CLIENT OF ITS SELECTION'S PLATFORM IS NOT A DOORWAY'S CLIENT (HS-D23).
	// A platform gate fires on the provider's platform alone, so copilot under `-p bedrock`,
	// which has no Bedrock client of its own (the profile line warns that the selection reaches
	// nothing for it), would get aws-auth's doorway, the host code behind it and a live
	// credential it has no model client to use. The doorways are planned over the selection less
	// such an agent's platform, and a doorway only its platform asked for stays closed, naming why.
	// UNLESS A LAUNCH-OWNED SERVICE CARRIES IT (HS-D32): then the service is the doorway's client,
	// the credential has its use, and the doorway opens for the service alone.
	gateSel, clientless := withoutClientlessPlatforms(packs, sel)
	if len(clientless) > 0 && len(carried) > 0 {
		kept := packload.GateSelection{Profiles: gateSel.Profiles, Platforms: map[string]string{},
			Sets: gateSel.Sets, SetClaims: gateSel.SetClaims}
		for agent, platform := range gateSel.Platforms {
			kept.Platforms[agent] = platform
		}
		if gateSel.SetPlatforms != nil {
			kept.SetPlatforms = map[string][]string{}
			for agent, platforms := range gateSel.SetPlatforms {
				kept.SetPlatforms[agent] = platforms
			}
		}
		for agent := range clientless {
			if !slices.Contains(carried, agent) {
				continue
			}
			if p, ok := sel.Platforms[agent]; ok {
				kept.Platforms[agent] = p
			}
			if sel.SetPlatforms != nil {
				if kept.SetPlatforms == nil {
					kept.SetPlatforms = map[string][]string{}
				}
				kept.SetPlatforms[agent] = sel.SetPlatforms[agent]
			}
			delete(clientless, agent)
		}
		closed := map[string]bool{}
		for _, u := range packload.UnselectedProfileServedDaemons(packs, gateSel) {
			closed[u.Name] = true
		}
		for _, u := range packload.UnselectedProfileServedDaemons(packs, kept) {
			delete(closed, u.Name)
		}
		// What the carried agents' platforms alone opened: closed for the selection less them,
		// asked for once they count.
		for name := range closed {
			d.forService = append(d.forService, name)
		}
		slices.Sort(d.forService)
		gateSel = kept
	}
	undelivered := map[string]bool{}
	for _, u := range packload.UnselectedProfileServedDaemons(packs, gateSel) {
		undelivered[u.Name] = true
	}
	if len(clientless) > 0 {
		askedByPlatform := map[string]bool{}
		for _, u := range packload.UnselectedProfileServedDaemons(packs, sel) {
			askedByPlatform[u.Name] = true
		}
		for name := range undelivered {
			if !askedByPlatform[name] {
				d.notOpened[name] = noClientWhy(clientless)
			}
		}
	}
	// The doorways this agent's selection asks for: every profile-served daemon, less the ones
	// no gate of the selection delivers (the jail's own filter, withoutUnselectedProfileDaemons).
	// A LOGIN LOOPHOLE WITH NO PROFILE serves nothing (packload.UnconfiguredLogins), so no doorway
	// opens to it and no host code runs for it: the launch withholds its pointer with the same
	// clause, and the agent runs on whatever credential it has of its own.
	unconfigured := packload.UnconfiguredLogins(packs, loopholes.ConfiguredSetting(cfg))
	var wanted []string
	for _, name := range packload.ProfileServedDaemonNames(packs) {
		if undelivered[name] {
			continue
		}
		if clause, ok := unconfigured[name]; ok {
			d.notOpened[name] = "which this launch does not open, because the loophole " + clause
			continue
		}
		wanted = append(wanted, name)
	}
	if len(wanted) == 0 {
		// No selection asks for a doorway, so this plan reads no loophole manifest. (A host
		// launch with `host_apply_on_launch` on still discovers, in the launch gate's observe
		// pass: `yolo host apply`'s notch line reads run.HostDoorwayLoopholes.)
		return d, nil
	}
	set := loopholes.NewSet(loopholes.DiscoverOptions{
		LoopholesConfig:   loopholes.LaunchBlock(cfg),
		PackModules:       packLoopholeModules(packs),
		PackSupersessions: packSupersessions(packs),
	})
	d.set = set
	specs, refused := launchservice.AdmitDoorways(packs,
		set.JailDaemons(set.Enabled(), hostNotchRuntime, nil))
	composed := map[string]loopholes.JailDaemonSpec{}
	for _, s := range loopholes.Doorways(specs) {
		composed[s.Name] = s
	}
	for _, name := range wanted {
		if _, ok := composed[name]; ok && opens {
			continue
		}
		d.notOpened[name] = notOpenedWhy(set, refused, name, opens, launch)
	}
	if !opens {
		return d, nil
	}
	packOf := launchservice.LoopholePacks(packs)
	for _, name := range wanted {
		s, ok := composed[name]
		if !ok {
			continue
		}
		picked, err := launchservice.ReservePorts([]string{s.Listen})
		if err != nil {
			d.Release()
			return nil, fmt.Errorf("could not pick a local port for the %q service connection: %w", name, err)
		}
		held := picked[s.Listen]
		s.Listen = held.Addr()
		decl, err := launchservice.AdmitDoorway(packs, packOf[name], name, s.ResolvedHostCmd(), s.Restart)
		if err != nil {
			// AdmitDoorways admitted this argv above; with only the address changed, a
			// refusal here is a yolo bug, and the launch refuses rather than serve a pointer
			// at nothing.
			held.Release()
			d.Release()
			return nil, fmt.Errorf("the local connection to the %q service: %w", name, err)
		}
		token, err := svcendpoint.NewToken()
		if err != nil {
			held.Release()
			d.Release()
			return nil, fmt.Errorf("could not create the caller token for the %q service connection: %w", name, err)
		}
		// The reservation goes with the plan, for Start to hand the doorway: the fronts this
		// launch binds before it cannot be given the port (launchservice's reserve.go).
		d.plans = append(d.plans, launchservice.PlanAt(decl, s.Listen,
			paths.ServiceCallerTokenEnv(name), token, held))
		d.listen[name] = s.Listen
		for _, p := range packs {
			if p != nil && p.Name == decl.Pack && !slices.Contains(d.packs, p) {
				d.packs = append(d.packs, p)
			}
		}
	}
	return d, nil
}

// withoutClientlessPlatforms is sel less the platform of each agent that has no client of it
// (packload.AgentBindsPlatform), and those agents' platforms by agent. Over each agent's whole
// ACTIVE SET when sel carries one (docs/reference/providers.md AP-P1): an entry whose
// platform the agent has no client of is blanked, and the others keep asking.
func withoutClientlessPlatforms(packs []*packload.Pack, sel packload.GateSelection) (packload.GateSelection,
	map[string]string) {
	clientless := map[string]string{}
	for agent, platform := range sel.Platforms {
		if !packload.AgentBindsPlatform(packs, agent, platform) {
			clientless[agent] = platform
		}
	}
	for agent, platforms := range sel.SetPlatforms {
		for _, platform := range platforms {
			if _, named := clientless[agent]; !named && platform != "" &&
				!packload.AgentBindsPlatform(packs, agent, platform) {
				clientless[agent] = platform
			}
		}
	}
	if len(clientless) == 0 {
		return sel, nil
	}
	out := packload.GateSelection{Profiles: sel.Profiles, Platforms: map[string]string{}, Sets: sel.Sets,
		SetClaims: sel.SetClaims}
	for agent, platform := range sel.Platforms {
		if packload.AgentBindsPlatform(packs, agent, platform) {
			out.Platforms[agent] = platform
		}
	}
	if sel.SetPlatforms != nil {
		out.SetPlatforms = map[string][]string{}
		for agent, platforms := range sel.SetPlatforms {
			kept := make([]string, len(platforms))
			for i, platform := range platforms {
				if platform != "" && packload.AgentBindsPlatform(packs, agent, platform) {
					kept[i] = platform
				}
			}
			out.SetPlatforms[agent] = kept
		}
	}
	return out, clientless
}

// noClientWhy is the clause for a doorway only a clientless agent's platform asked for.
func noClientWhy(clientless map[string]string) string {
	agents := make([]string, 0, len(clientless))
	for agent := range clientless {
		agents = append(agents, agent)
	}
	slices.Sort(agents)
	var parts []string
	for _, agent := range agents {
		parts = append(parts, fmt.Sprintf("%s has no client of platform %q", agent, clientless[agent]))
	}
	return "which this launch does not open, because " + strings.Join(parts, " and ") +
		" (the profile line's warning above)"
}

// notOpenedWhy is the clause for a doorway this launch's agent asks for and the launch does not
// open, in the order a user would fix them: the loophole is off, its host argv is refused, or
// the front door runs no process for it to live beside.
func notOpenedWhy(set loopholes.Set, refused []launchservice.RefusedDoorway, name string,
	opens bool, launch string) string {
	lp, ok := set.Lookup(name)
	if !ok {
		return "which this launch does not open: no selected pack's loophole declares it"
	}
	if !lp.Enabled {
		// Only a config-defined loophole can be switched off; a pack's runs whenever its pack is
		// selected.
		return fmt.Sprintf("which this launch does not open, because loophole %q is switched off "+
			"by its own config entry (`yolo loopholes list` names it)", name)
	}
	if !lp.Active() {
		why, _ := lp.InactiveReason()
		return fmt.Sprintf("which this launch does not open, because loophole %q is not "+
			"active here: %s", name, why)
	}
	if lp.JailDaemon == nil || len(lp.JailDaemon.HostCmd) == 0 {
		return "which declares no host-side command (`jail_daemon.host_cmd`) for a launch with no jail, " +
			"so only a jail runs it"
	}
	for _, r := range refused {
		if r.Name == name {
			return fmt.Sprintf("which this launch does not start: its host command "+
				"(pack %q) is refused, %s", r.Pack, r.Why)
		}
	}
	if !opens {
		return "which only a launch that runs the agent opens, for as long as that agent " +
			"runs, and this command runs none: " + launch + " opens it for that command"
	}
	return "which this launch does not start: its loophole declares no host-side connection"
}

// HostOpenAIServiceOn reports whether a `yolo host` launch of packs, under the user-scope cfg,
// runs the OpenAI credential service: its loophole is enabled and active, and its pack's host code
// may run. A launch-owned service that reaches the credential service host to host (the wire
// bridge's Codex route, HS-D3) is then handed a daemon of the launch's own (HD-R1), started for
// it when the prelaunch started none.
func HostOpenAIServiceOn(cfg *jsonx.OrderedMap, packs []*packload.Pack) bool {
	set := loopholes.NewSet(loopholes.DiscoverOptions{
		LoopholesConfig:   loopholes.LaunchBlock(cfg),
		PackModules:       packLoopholeModules(packs),
		PackSupersessions: packSupersessions(packs),
	})
	lp, ok := set.Lookup(openAIAuthBrokerName)
	return ok && lp.Active() && set.MayRunHostCode(lp)
}

// HostCopilotAuthServiceOn reports whether a `yolo host` launch of packs, under the user-scope
// cfg, enables copilot-auth-broker and may run its host code.
func HostCopilotAuthServiceOn(cfg *jsonx.OrderedMap, packs []*packload.Pack) bool {
	set := loopholes.NewSet(loopholes.DiscoverOptions{
		LoopholesConfig:   loopholes.LaunchBlock(cfg),
		PackModules:       packLoopholeModules(packs),
		PackSupersessions: packSupersessions(packs),
	})
	lp, ok := set.Lookup("copilot-auth-broker")
	return ok && lp.Active() && set.MayRunHostCode(lp)
}

// HostFrontedWhy is why a `yolo host` launch of packs serves none of their FRONTED HOST
// LOOPHOLES (loopholes.Set.FrontedHostWhy at the host notch; docs/reference/git-broker.md
// ID-6), keyed by loophole name: packs/git's rewrite is withheld there because the agent's git
// already runs on the host, which the host notch's doorway clause would not say.
func HostFrontedWhy(cfg *jsonx.OrderedMap, packs []*packload.Pack) map[string]string {
	set := loopholes.NewSet(loopholes.DiscoverOptions{
		LoopholesConfig:   loopholes.LaunchBlock(cfg),
		PackModules:       packLoopholeModules(packs),
		PackSupersessions: packSupersessions(packs),
	})
	return set.FrontedHostWhy(hostNotchRuntime)
}

// ForService is every doorway this launch opens for the launch-owned service that carries its
// clientless agent, and not for the agent (PlanHostDoorwaysFor), sorted; nil for none. Only the
// ones it opens: a doorway left closed (its loophole off) is not the service's either.
func (d *HostDoorways) ForService() []string {
	if d == nil {
		return nil
	}
	var out []string
	for _, name := range d.forService {
		if _, opened := d.listen[name]; opened {
			out = append(out, name)
		}
	}
	return out
}

// Release releases the reserved port of every planned doorway this launch has not started.
func (d *HostDoorways) Release() {
	if d == nil {
		return
	}
	for _, p := range d.plans {
		p.Release()
	}
}

// Plans is every doorway this launch opens, in order.
func (d *HostDoorways) Plans() []*launchservice.Plan {
	if d == nil {
		return nil
	}
	return d.plans
}

// Served is the host notch's served set with this launch's doorways in it, each at its
// settled address, and every doorway it leaves closed carrying its reason.
func (d *HostDoorways) Served() packload.ServedDaemons {
	served := packload.NothingServed()
	if d != nil && len(d.plans) > 0 {
		served = packload.ServedByLaunch(launchservice.Names(d.plans)).WithListen(d.listen)
	}
	served = served.AtHost()
	if d != nil {
		served = served.WithNotServedWhy(d.notOpened)
	}
	return served
}

// CallerTokens is each opened doorway's caller token under its variable, for the gate
// (packload.ScopeInput.CallerTokens), which scopes it to the agents its pointer reaches.
func (d *HostDoorways) CallerTokens() map[string]string {
	if d == nil {
		return nil
	}
	return launchservice.CallerTokens(d.plans)
}

// HostDoorwayStart starts one planned doorway: internal/cli's startLaunchService, so a test
// can observe it, and launchservice.Start otherwise.
type HostDoorwayStart func(*launchservice.Plan, map[string]string) (*launchservice.Running, error)

// Start opens every planned doorway for the command agent, after the host services they
// forward to: each doorway's loophole's host service, spawned for this launch alone (HD-R1)
// and fronted for this launch in a session dir of the launch's own (startLoopholesMatching). It
// returns the running doorways for the agent's parent to stop when the agent exits, and stop,
// which closes the fronts and removes the session dir after them; lines is what the launch
// says it opened, one line each. A doorway that does not start refuses the launch before the
// agent runs (§4.5), with the ones already open stopped. Output of the host-service start
// itself (a daemon that refused at spawn, a front that did not publish) goes to stderr as it
// happens, and the doorway still opens: with no endpoint it answers each request with the
// reason, as the jail's copy does (HS-D19). A service the placement rule refuses is not that
// case: the rule's answer is known before anything starts, and it refuses the launch
// (refusePlacementOfDoorways).
func (d *HostDoorways) Start(cfg *jsonx.OrderedMap, workspace, agent string, stderr io.Writer,
	start HostDoorwayStart) (running []*launchservice.Running, stop func(), lines []string, err error) {
	stop = func() {}
	if d == nil || len(d.plans) == 0 {
		return nil, stop, nil, nil
	}
	o := &Options{Stdout: stderr, Stderr: stderr, Workspace: workspace, IsMacOS: paths.IsMacOS,
		reachSubject: agent, mountsNoWorkspace: true, helperPin: d.pin, keeperJailName: d.jail, helperStopRemedy: d.stopStep, Setup: d.setup}
	fillDefaults(o)
	allow := func(name string) bool { return slices.Contains(launchservice.Names(d.plans), name) }
	if err := o.refusePlacementOfDoorways(d.set, doorwayRefsOf(d.plans)); err != nil {
		return nil, func() {}, nil, err
	}
	o.discloseSettingsCheckHostExec(d.packs, d.set, cfg, allow)
	if !o.prepareLoopholeSettingsForStart(d.set, cfg, allow) {
		return nil, func() {}, nil, o.startupRefusal
	}
	// THE EXEC DISCLOSURE BEFORE THE SPAWN (§4.3 G4: the read/exec banners are the trust
	// boundary, and a launch has no quiet mode), for the packs whose host code this start runs:
	// the ones shipping the doorways it opens, whose claims name both the host service and the
	// doorway's host argv.
	//
	// Narrowed to the loopholes this start runs, the doorways' own services (the allow the spawn
	// below is handed), so another loophole those packs ship is not announced.
	names := launchservice.Names(d.plans)
	o.notePackHostExec(d.packs, func(name string) bool { return slices.Contains(names, name) })
	// THIS LAUNCH'S OWN HOST SERVICES (HD-R1, hostdaemonperjail.go), started under the
	// workspace's spawn guard as a macos-user session's are: two `yolo host` launches of one
	// workspace are one identity too.
	cname := runtime.FromWorkspace(workspace)
	guard, gerr := o.takeHostDaemonSpawnGuard(cname)
	if gerr != nil {
		return nil, stop, nil, errors.New(hostDaemonSpawnGuardProblem(cname, gerr))
	}
	handles := o.startLoopholesMatching(d.set, cname, hostNotchRuntime, cfg, allow)
	guard.Close()
	stopServices := func() { o.endServicesSession(handles) }
	if o.startupRefusal != nil {
		stopServices()
		return nil, func() {}, lines, o.startupRefusal
	}
	// AN OLDER YOLO'S MACHINE-WIDE COPY OF A SERVICE THIS LAUNCH STARTED IS NAMED AND LEFT RUNNING,
	// as a jail launch names it (the owner's coexistence decision, 2026-10-16, superseding HD-D21's
	// refusal). This notch asks no launch check, so it prints the line alone.
	o.noteOlderHostWideCopies(handles)
	// The two routes a doorway reaches its host daemon by (doorwayInput's, for macos-user): the
	// endpoint file of each host service this session published, and the private socket of the
	// OpenAI service this session started, when it started one.
	env := doorwayInput(nil, openAIHostSocket(handles))
	for _, h := range handles {
		env[hostServiceLaunchEnvVar(h)] = h.hostPath
		lines = append(lines, fmt.Sprintf("started the %q service for this launch, with its own listener. "+
			"Both end when %s exits: %s", h.name, agent, h.hostPath))
	}
	for _, plan := range d.plans {
		r, serr := start(plan, env)
		if serr != nil {
			for _, started := range running {
				started.Stop()
			}
			stopServices()
			return nil, func() {}, lines, serr
		}
		running = append(running, r)
		lines = append(lines, fmt.Sprintf("started a local connection to the host's %q service "+
			"(pack %q, pid %d) on %s for %s. It accepts only this launch's token. It "+
			"stops when %s exits. Its log: %s", plan.Service, plan.Pack, r.PID(),
			strings.Join(plan.Addresses(), ", "), agent, agent, r.Log))
	}
	return running, stopServices, lines, nil
}

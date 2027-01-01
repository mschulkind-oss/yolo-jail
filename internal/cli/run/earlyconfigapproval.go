package run

import (
	"encoding/json"
	"errors"
	"maps"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/callbrokeridentity"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// earlyConfigApproval is a launch-local decision, never an approval file. Publishing waits
// for staging and the locked fresh-launch check; an attach never consumes this decision.
type earlyConfigApproval struct {
	pending    *config.WorkspaceApproval
	signatures map[string]string
	local      map[string]string
	localNames map[string]bool
}

// offlineApprovalPacks uses the effective selection, including workspace embedded packs and
// the closure. It never fetches; an unavailable remote postpones the gate until refresh.
func (o *Options) offlineApprovalPacks() ([]*packload.Pack, map[string]bool, bool, error) {
	entries, _, err := config.LoadEffectivePacksWithTrial(o.Workspace, o.TrialLayer, func(string) {})
	if err != nil {
		return nil, nil, false, err
	}
	if o.EnvPacks != nil {
		entries, err = config.PackEntriesFromNames(o.EnvPacks)
	}
	if err != nil {
		return nil, nil, false, err
	}
	entries = o.narrowedPackEntries(entries)
	for _, e := range entries {
		if e.Local != "" {
			// The clone's launch decision is recorded by refresh (packsrc.LocalCopyDecision), so only
			// the post-refresh gate reads the declarations staging will run. Ask there, once.
			return nil, nil, false, nil
		}
	}
	missing := false
	localNames := map[string]bool{}
	sel, err := config.SelectPacks(entries, config.PackSelectSpec{
		Resolve: func(e config.PackEntry) (*packload.Pack, error) {
			if e.IsLocal() || e.Local != "" {
				localNames[e.Name] = true
			}
			r, err := config.ResolvePackForProcess(e, config.ResolvePackSpec{ReadOnlyStore: true, Getenv: o.Getenv})
			if err != nil && !e.Embedded() && !e.IsLocal() && e.Local == "" {
				missing = true
				return nil, err
			}
			if err != nil {
				return nil, err
			}
			if len(r.Problems) > 0 {
				return nil, errors.New(strings.Join(r.Problems, "; "))
			}
			return r.Pack, nil
		}, Selection: o.launchSelection(), FailFast: true,
	})
	if missing {
		return nil, nil, false, nil
	}
	if sel.ClosureErr != nil {
		err = sel.ClosureErr
	}
	return sel.Packs(), localNames, true, err
}

// packGateSignatures excludes staging paths and unrelated executable bodies. Declarations retain
// the policy, activation and mount-fence fields that can change a gate's answer.
func packGateSignatures(packs []*packload.Pack, localNames map[string]bool) (map[string]string, map[string]string, error) {
	all, local := map[string]string{}, map[string]string{}
	for _, p := range packs {
		mods, refused, _ := p.LoopholeModules()
		if len(refused) > 0 {
			return nil, nil, errors.New(strings.Join(refused, "; "))
		}
		var fields []any
		for _, m := range mods {
			if m.Decl == nil {
				fields = append(fields, []any{m.Name, m.Problem})
				continue
			}
			d := m.Decl
			identities, err := callbrokeridentity.Resolve(p.Root, p.Name, m.Dir, d.CallBroker)
			if err != nil {
				return nil, nil, err
			}
			for name, identity := range identities {
				identity.Path = ""
				identities[name] = identity
			}
			fields = append(fields, identities)
			fields = append(fields, []any{m.From, m.Name, d.Brokered, d.CallBroker, d.HTTPProxy, d.Grants, d.Settings,
				d.Access, d.LegacyDefaultOff, d.Requires, d.Platforms, d.Serves, d.HostDaemon != nil, d.JailDaemon != nil, d.Lifecycle, d.Transport})
		}
		b, err := json.Marshal([]any{fields, p.Supersessions()})
		if err != nil {
			return nil, nil, err
		}
		all[p.Name] = string(b)
		if p.Local || localNames[p.Name] {
			// Local declarations can also change which embedded packs the closure adds.
			localBytes, err := json.Marshal([]any{fields, p.Decl})
			if err != nil {
				return nil, nil, err
			}
			local[p.Name] = string(localBytes)
		}
	}
	return all, local, nil
}

// earlyConfigRefusals is the read-only census of config/declaration refusals formerly
// between refresh and the prompt. The ordinary pipeline repeats them against staged packs.
func (o *Options) earlyConfigRefusals(cfg *jsonx.OrderedMap, rt string, packs []*packload.Pack) bool {
	// Composition plans services and reserves addresses in Options. Validate on a disposable
	// copy so keeper arrival later composes afresh against its actual roster.
	o.ensureProfileMemo()
	probe := *o
	probe.launchServices = nil
	probe.callerTokens = maps.Clone(o.callerTokens)
	probe.served = servedAddressState{}
	defer probe.releaseReservedPorts()
	return probe.validateEarlyConfigRefusals(cfg, rt, packs)
}

func (o *Options) validateEarlyConfigRefusals(cfg *jsonx.OrderedMap, rt string, packs []*packload.Pack) bool {
	var skills []jailcontent.PackSkillSource
	for _, p := range packs {
		skills = append(skills, o.packSkillSourceDirs(p)...)
	}
	if err := o.validatePackDeclarations(packs, skills, true); err != nil {
		o.printProviderRefusal([]string{"Refusing to launch: " + err.Error()})
		return false
	}

	if !o.applyRepoInstructions(cfg, rt, packs) || o.refuseNonPackTreeOverrides(packs) || !o.validateCachedGood(rt) {
		return false
	}
	channel, err := o.launchChannel(cfg, packs)
	if err == nil {
		err = o.resolveJailGrant(channel)
	}
	if err != nil {
		o.printProviderRefusal([]string{"Refusing to launch: " + err.Error()})
		return false
	}
	if rt == "macos-user" { // parity: HonoredBy — native mounts and relocation siting refuse before approval
		if o.MacosUserRun == nil {
			o.pr(o.Stderr).print("[bold red]macos-user runtime handler not wired.[/bold red] This build cannot launch the native macOS backend. Use `yolo --setup podman-self`.")
			return false
		}
		if msg := o.refuseUnsupportedMiseStore(o.Setup.Name); msg != "" {
			o.pr(o.Stderr).printf("[bold red]%s[/bold red]", msg)
			return false
		}
		o.workspaceMounts = o.pendingWorkspaceMounts()
		links, _, ok := o.planMacosUserCtxMounts(cfg, packs)
		if !ok {
			return false
		}
		if _, ok = o.planMacosUserCacheRelocationsWithMode(links, false); !ok {
			return false
		}
	}
	return true
}

func (o *Options) printEarlyConfigDrift() {
	o.pr(o.Stderr).print("[bold red]Refusing to launch: the workspace config or local pack declarations changed after the early approval read. Nothing was recorded or launched.[/bold red]\n[dim]Run `yolo` again to review the current config and packs.[/dim]")
}

// beginEarlyConfigApproval runs before refresh (or once just after the first fetch). The
// noninteractive preparation is a read-only pending-change check, not a second approval gate.
func (o *Options) beginEarlyConfigApproval(cfg *jsonx.OrderedMap, rt, cname string) (ready, ok bool) {
	// An early attach hit was decided by the early attach gate (earlyattach.go): the attach path asks
	// its own config check, so the early approval does not run again for it.
	if o.DryRun || o.Sealed || o.earlyAttach != nil {
		return true, true
	}
	span := o.Perf.Span("launch.early_config_approval")
	defer span.End()
	packs, localNames, ready, err := o.offlineApprovalPacks()
	if err != nil {
		o.pr(o.Stderr).printf("Refusing to launch: %s; run `yolo pack status` and retry.", err)
		return true, false
	}
	if !ready {
		return false, true
	}
	restore := loopholes.SnapshotPackModules()
	defer restore()
	loopholes.SetPackModules(packLoopholeModules(packs))
	loopholes.SetPackSupersessions(packSupersessions(packs))
	if !o.earlyConfigRefusals(cfg, rt, packs) {
		return true, false
	}
	read, err := readWorkspaceForGateSeam(o.Workspace)
	if err != nil {
		o.pr(o.Stderr).printf("Cannot read the workspace config for approval: %s; run `yolo config check` and retry.", err)
		return true, false
	}
	scope := o.brokeredScopeCheck(rt, cfg, read)
	_, _, _, _, err = config.PrepareWorkspaceApproval(o.Workspace, read, scope, false, false, nil, nil)
	var changed *config.ChangedNonInteractiveError
	if err != nil && !errors.As(err, &changed) {
		o.pr(o.Stderr).printf("Refusing config approval: %s; run `yolo config check` and retry.", err)
		return true, false
	}
	if rt != "macos-user" { // parity: HonoredBy — containers distinguish attach from fresh before asking
		if changed == nil {
			return true, true
		}
		if !o.NeverAttach {
			// Preserve the orphan sweep's host-services guard, and never hold this lock at y/N.
			o.holdLaunchLock(cname)
			snap := o.reapOrphanedJailsSnapshot(rt)
			cid, known := "", false
			if snap.known && !snap.reaped[cname] && strings.HasPrefix(cname, "yolo-") {
				known = true
				if _, live := snap.live[cname]; live {
					cid = cname
				}
			} else {
				cid, known = o.probeRunningContainer(cname, rt, attachProbeTimeout)
			}
			o.releaseLaunchLock()
			if !known {
				o.pr(o.Stderr).printf("Refusing to launch: could not ask %s whether this workspace's jail is running. Run `%s`, then `yolo` again.", rt, runningListCommand(rt))
				return true, false
			}
			if cid != "" {
				return true, true
			} // today's attach gate retains its live-apply semantics
		}
	}
	signatures, local, err := packGateSignatures(packs, localNames)
	if err != nil {
		o.pr(o.Stderr).printf("Refusing to launch: %s; run `yolo pack lint` and retry.", err)
		return true, false
	}
	o.earlyApproval = &earlyConfigApproval{signatures: signatures, local: local, localNames: localNames}
	return true, o.earlyConfigQuestion(cfg, rt, cname)
}

// earlyConfigQuestion asks the startup config-diff question with the workspace locks the launch
// holds released (JL-D91): a macos-user launch's question is re-checked once answered
// (macosUserGatedApproval); a container launch's releases its launch and project locks (LA-D3), and
// its own post-prompt re-check follows in recordEarlyConfigApproval.
func (o *Options) earlyConfigQuestion(cfg *jsonx.OrderedMap, rt, cname string) bool {
	if rt == "macos-user" { // parity: HonoredBy — macos-user asks with its locks released (macosUserGatedApproval)
		return o.macosUserGatedApproval(cfg, rt, cname)
	}
	o.promptGuard = o.freshLaunchPromptGuard(cname)
	ok := o.checkConfigChanges(cfg, rt)
	o.promptGuard = nil
	return ok
}

// recheckEarlyConfigApproval runs immediately after staging, before pin preparation, keeper
// arrival or cache target creation. Only remote metadata changes may trigger a delta re-ask.
func (o *Options) recheckEarlyConfigApproval(cfg *jsonx.OrderedMap, rt string, packs []*packload.Pack) bool {
	a := o.earlyApproval
	if a == nil {
		return true
	}
	if !o.earlyConfigRefusals(cfg, rt, packs) {
		return false
	}
	signatures, local, err := packGateSignatures(packs, a.localNames)
	if err != nil || !maps.Equal(a.local, local) {
		o.printEarlyConfigDrift()
		return false
	}
	read, err := readWorkspaceForGateSeam(o.Workspace)
	if err != nil || !o.gateReadIsLoaded(cfg, read) || !sameWorkspaceMounts(read.Mounts(), o.workspaceMounts) {
		o.printEarlyConfigDrift()
		return false
	}
	if !maps.Equal(a.signatures, signatures) {
		if !o.earlyConfigQuestion(cfg, rt, o.jailName()) {
			return false
		}
		a.signatures = signatures
	}
	return true
}

func (o *Options) recordEarlyConfigApproval(cfg *jsonx.OrderedMap, rt, cname string, packs []*packload.Pack) bool {
	a := o.earlyApproval
	if a == nil {
		if rt == "macos-user" { // parity: HonoredBy — macos-user asks with its locks released (macosUserGatedApproval)
			return o.macosUserGatedApproval(cfg, rt, cname)
		}
		return o.checkConfigChanges(cfg, rt)
	}
	read, err := readWorkspaceForGateSeam(o.Workspace)
	signatures, _, sigErr := packGateSignatures(packs, a.localNames)
	if err != nil || sigErr != nil || !o.gateReadIsLoaded(cfg, read) || !sameWorkspaceMounts(read.Mounts(), o.workspaceMounts) || !maps.Equal(a.signatures, signatures) {
		o.printEarlyConfigDrift()
		return false
	}
	if rt != "macos-user" && o.approvalAsked && !o.freshLaunchAfterPrompt(cfg, rt, cname) { // parity: HonoredBy — macos-user has no container attach race
		return false
	}
	if err := a.pending.Record(); err != nil {
		o.pr(o.Stderr).printf("Cannot record config approval: %s; run `yolo` again.", err)
		return false
	}
	o.unapprovedCeiling = nil
	return true
}

package run

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/httpauthproxy"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// loopholesettings.go is the LAUNCH half of docs/reference/pack-system.md:
// internal/loopholedecl declared the keys, internal/config validated the values,
// and here core resolves them once and writes the file the daemon is handed.

type preparedLoopholeSettings struct {
	candidates    []*loopholes.Loophole
	skippedGrants []*loopholes.Loophole
	bytes         map[string][]byte
	values        map[string]*jsonx.OrderedMap
	checked       map[string]bool
}

// prepareLoopholeSettings resolves and validates the exact settings this launch intends to use.
// It has no publication side effects; its bytes can be carried across a keeper boundary and are
// published only after the launch has disclosed the host code it is about to run.
func (o *Options) prepareLoopholeSettings(discovered []*loopholes.Loophole, cfg *jsonx.OrderedMap) *preparedLoopholeSettings {
	plan := &preparedLoopholeSettings{
		bytes: make(map[string][]byte), values: make(map[string]*jsonx.OrderedMap), checked: make(map[string]bool),
	}
	// ConfigBlock, not the bare block: under a TOML user config the settings are `[allow.<pack>]`.
	loopCfg := loopholes.ConfigBlock(cfg)
	listenSeen := map[string]string{}
	for _, lp := range discovered {
		if lp.Enabled && lp.HTTPProxy != nil && lp.HTTPProxy.Listen != "" {
			norm := strings.ToLower(strings.TrimSpace(lp.HTTPProxy.Listen))
			if prev, dup := listenSeen[norm]; dup {
				o.startupRefusal = &hostStartupRefusal{
					name:   lp.Name,
					class:  "configuration",
					reason: fmt.Sprintf("Duplicate HTTP proxy listen address %q claimed by %q and %q.", lp.HTTPProxy.Listen, prev, lp.Name),
					remedy: fmt.Sprintf("Change one proxy's `listen` port in %s (`yolo config set http_proxy.%s.listen <host:port> --user`).", paths.UserConfigDisplayPath(), lp.Name),
				}
				return nil
			}
			listenSeen[norm] = lp.Name
		}
		// A GRANT-DECLARING loophole is kept with no settings too: its daemon is handed a grant
		// file however few settings it declares (docs/reference/loophole-grants.md §4.6),
		// so it needs the frozen object, "{}", that the block is merged into.
		if !needsSettingsFile(lp) {
			continue
		}
		// A project's request-scope setting replaces the user's (LG-D15, LC-D17).
		supplied := lp.CoreHTTPProxySettings
		if supplied == nil {
			supplied = loopholes.WithProjectRequestSettings(cfg, lp, loopholes.SuppliedSettings(loopCfg, lp))
		}
		frozen, problems, err := loopholes.FrozenSettingsBytes(lp, supplied)
		if err != nil {
			o.pr(o.Stderr).print("[red]Could not resolve settings for loophole " + richtext.Escape(lp.Name) +
				": " + richtext.Escape(err.Error()) + " — its daemon will not start. " +
				richtext.Escape(LoopholeSettingsFixStep(lp)) + "[/red]")
			o.startupRefusal = &hostStartupRefusal{name: lp.Name, class: "settings-resolution",
				reason: "The declared settings could not be resolved.",
				remedy: LoopholeSettingsFixStep(lp)}
			return nil
		}
		for _, problem := range problems {
			o.pr(o.Stderr).print("[yellow]Warning: " + problem + "[/yellow]")
		}
		values, _ := loopholes.ResolveSettings(lp, supplied)
		o.discloseLoopholeSettingsResolved(lp, values)
		if lp.Source == loopholes.SourceCoreHTTPProxy && lp.HTTPProxy != nil && values != nil {
			if rawTokenFile, ok := values.Get(loopholedecl.SettingKeyHTTPProxyTokenFile); ok {
				if tokenFile, ok := rawTokenFile.(string); ok && strings.TrimSpace(tokenFile) != "" {
					if err := httpauthproxy.ValidateFencedTokenFile(tokenFile); err != nil {
						o.startupRefusal = &hostStartupRefusal{
							name:   lp.Name,
							class:  "configuration",
							reason: err.Error(),
							remedy: LoopholeSettingsFixStep(lp),
						}
						return nil
					}
				}
			}
		}
		checked := lp.HostDaemon != nil && len(lp.HostDaemon.SettingsCheck) > 0
		if checked {
			result := loopholes.RunSettingsCheck(lp, frozen)
			if result.Outcome != hostservice.CommandAccepted {
				class := string(result.Outcome)
				if result.Outcome == hostservice.CommandRefused {
					class = "configuration"
				}
				o.startupRefusal = &hostStartupRefusal{name: lp.Name, class: class,
					reason: result.Reason, remedy: result.Remedy}
				return nil
			}
		}
		plan.candidates = append(plan.candidates, lp)
		plan.bytes[lp.Name] = append([]byte(nil), frozen...)
		plan.values[lp.Name] = values
		plan.checked[lp.Name] = checked
	}
	return plan
}

// LoopholeSettingsFixStep is the next step for settings that could not be resolved: where they
// are set, and the preflight that re-checks them.
//
// A readable (TOML) user config holds a pack's settings under `allow.<pack>`, which
// `yolo config set` writes, and a workspace's under `requests.<pack>` (the rename table's
// `loopholes.*.settings.*` row); a legacy one keeps the loophole's `loopholes.<name>.settings`.
func LoopholeSettingsFixStep(lp *loopholes.Loophole) string {
	user := paths.UserConfigDisplayPath()
	if lp.Source == loopholes.SourceCoreHTTPProxy {
		return "Correct `http_proxy." + lp.Name + "` in " + user + " (`yolo config set http_proxy." + lp.Name + ".<key> <value> --user`), then run `yolo check --no-build`."
	}
	userOnly := false
	for _, s := range lp.Settings {
		// A user-scope setting is refused in the workspace file, so naming that file would be a
		// step that fails: name the user-scope path alone where scope matters.
		if s.Scope == loopholes.SettingScopeUser {
			userOnly = true
			break
		}
	}
	if strings.HasSuffix(user, ".toml") && lp.Pack != "" {
		where := "`allow." + lp.Pack + "` in " + user
		if !userOnly {
			where += ", or `requests." + lp.Pack + "` in the workspace config"
		}
		return "Correct " + where + " (`yolo config set allow." + lp.Pack + ".<setting> <value> --user` " +
			"sets one), then run `yolo check --no-build`."
	}
	where := user + " or the workspace's legacy config"
	if userOnly {
		where = user
	}
	return "Correct `loopholes." + lp.Name + ".settings` in " + where + ", then run `yolo check --no-build`."
}

// unsetRequiredSettings is the required settings of lp that this launch's config leaves unset,
// read the way prepareLoopholeSettings reads them.
func unsetRequiredSettings(lp *loopholes.Loophole, cfg *jsonx.OrderedMap) []string {
	if lp.CoreHTTPProxySettings != nil {
		return loopholes.UnsetRequiredSettings(lp, lp.CoreHTTPProxySettings)
	}
	supplied := loopholes.WithProjectRequestSettings(cfg, lp, loopholes.SuppliedSettings(loopholes.ConfigBlock(cfg), lp))
	return loopholes.UnsetRequiredSettings(lp, supplied)
}

// skippedForUnsetSettings reports whether lp's host daemon is omitted for this launch because a
// setting it cannot start without is unset: starting it would only spawn a daemon that exits.
func skippedForUnsetSettings(lp *loopholes.Loophole, cfg *jsonx.OrderedMap) bool {
	return len(unsetRequiredSettings(lp, cfg)) > 0
}

// UnsetSettingsMessage is the launch line for a loophole skipped over unset required settings:
// each exact setting, then the command that sets it.
func UnsetSettingsMessage(lp *loopholes.Loophole, missing []string) string {
	var set []string
	for _, key := range missing {
		if lp.Pack != "" {
			set = append(set, "`yolo config set allow."+lp.Pack+"."+key+" <value> --user`")
		} else {
			set = append(set, "`loopholes."+lp.Name+".settings."+key+"`")
		}
	}
	return "Not starting loophole " + lp.Name + ": required setting " + strings.Join(missing, ", ") +
		" is unset. Set it with " + strings.Join(set, " and ") + ", then relaunch."
}

// needsSettingsFile is whether the launch resolves a settings file for lp: one that declares
// settings, or one that declares grants, whose grant file is that file with the block merged in.
func needsSettingsFile(lp *loopholes.Loophole) bool {
	return len(lp.Settings) > 0 || len(lp.Grants) > 0
}

// publishLoopholeSettings publishes a previously validated plan, without rereading config or the
// validator input. The settings disclosure already preceded the validator during preparation.
// cname is the container (or session) the launch's daemons serve, which a grant file names.
func (o *Options) publishLoopholeSettings(plan *preparedLoopholeSettings, cname string) {
	o.settingsSnapshots = make(map[string]*ownedSettingsSnapshot)
	snapshotItems := []loopholegrant.SnapshotLoophole{}
	if plan != nil {
		for _, lp := range plan.candidates {
			body := plan.bytes[lp.Name]
			// A GRANT-DECLARING LOOPHOLE'S FILE IS ITS GRANT FILE (docs/reference/loophole-grants.md
			// §4.6, PD-2): the frozen settings with this launch's grant block merged under the reserved
			// key, always a private snapshot, since the block names this launch and no other.
			granting := len(lp.Grants) > 0
			if granting {
				block := o.loopholeGrantBlock(lp, cname)
				merged, err := loopholegrant.Merge(body, block)
				if err != nil {
					o.cleanupSettingsSnapshots()
					o.startupRefusal = &hostStartupRefusal{name: lp.Name, class: "settings-publication",
						reason: "The grant file could not be composed: " + err.Error() + ".",
						remedy: "Run `yolo check --no-build`, which names the declaration or setting at fault."}
					return
				}
				body = merged
				pack := block.Pack
				if pack == "" {
					pack = lp.Name
				}
				snapshotItems = append(snapshotItems, loopholegrant.SnapshotLoophole{
					Loophole: lp.Name,
					Pack:     pack,
					Access:   block.Access,
					Kinds:    block.Kinds,
				})
			}
			// EVERY CHECKED DAEMON GETS A PRIVATE SNAPSHOT: since HD-R1 each host daemon is this
			// launch's own, so another workspace cannot swap the bytes it starts on.
			// An [http_proxy] loophole also always uses a private 0600 host-only snapshot so
			// `token_file` never lands in a shared or jail-visible settings file.
			if plan.checked[lp.Name] || granting || lp.HTTPProxy != nil {
				path, cleanup, err := loopholes.WritePrivateSettingsSnapshot(lp, body)
				if err != nil {
					o.cleanupSettingsSnapshots()
					o.startupRefusal = &hostStartupRefusal{name: lp.Name, class: "settings-publication",
						reason: "The validated settings snapshot could not be prepared for the daemon.",
						remedy: "Check host storage permissions and run `yolo check --no-build` again."}
					return
				}
				o.settingsSnapshots[lp.Name] = &ownedSettingsSnapshot{
					path: path, bytes: append([]byte(nil), body...), cleanup: cleanup,
				}
				continue
			}
			if err := loopholes.WriteSettingsBytes(loopholes.SettingsFileFor(lp.Name), plan.bytes[lp.Name]); err != nil {
				o.pr(o.Stderr).print("[red]Could not write settings for loophole " + lp.Name +
					": " + err.Error() + " — it will start with its declared defaults[/red]")
			}
		}
		// Zero-grant-skipped mediated loopholes spawn no daemon and write no private grant file,
		// so live apply sees no running daemon and reports next restart, while the in-jail
		// access snapshot still carries their standing for `yolo access`.
		for _, lp := range plan.skippedGrants {
			block := o.loopholeGrantBlock(lp, cname)
			pack := block.Pack
			if pack == "" {
				pack = lp.Name
			}
			snapshotItems = append(snapshotItems, loopholegrant.SnapshotLoophole{
				Loophole: lp.Name,
				Pack:     pack,
				Access:   block.Access,
				Kinds:    block.Kinds,
			})
		}
	}
	if o.Workspace != "" && paths.WorkspaceStateDirAllowed(o.Workspace) {
		if launchID := o.ensureAccessLaunchID(); launchID != "" {
			if err := loopholegrant.WriteSnapshot(o.Workspace, loopholegrant.Snapshot{
				Schema:    loopholegrant.SnapshotSchema,
				LaunchID:  launchID,
				Workspace: o.Workspace,
				Container: cname,
				Loopholes: snapshotItems,
			}); err != nil {
				o.cleanupSettingsSnapshots()
				o.startupRefusal = &hostStartupRefusal{name: "access-snapshot", class: "settings-publication",
					reason: "The access snapshot could not be published: " + err.Error() + ".",
					remedy: "Check workspace permissions under `.yolo/access` and run `yolo check --no-build`."}
				return
			}
		}
	}
}

func (o *Options) discloseSettingsCheckHostExec(packs []*packload.Pack, set loopholes.Set,
	cfg *jsonx.OrderedMap, allow func(string) bool) {
	discovered := set.Enabled()
	kept := discovered[:0]
	for _, lp := range discovered {
		if allow(lp.Name) && !o.skippedForZeroGrants(lp, o.runtime, cfg) && !skippedForUnsetSettings(lp, cfg) && len(lp.PlacementProblems(o.placementWorkspace())) == 0 && lp.HostDaemon != nil &&
			len(lp.HostDaemon.SettingsCheck) > 0 {
			kept = append(kept, lp)
		}
	}
	order, _ := hostDaemonOrder(set, kept, cfg, allow)
	for _, name := range order {
		lp, ok := set.Lookup(name)
		if !ok {
			continue
		}
		pack := sourcePackName(packs, lp)
		if pack == "" {
			pack = "selected pack"
		}
		o.pr(o.Stderr).printf("[bold yellow]Running the settings validator from pack %q for host service %q on your machine[/bold yellow]", pack, name)
	}
}

func sourcePackName(packs []*packload.Pack, lp *loopholes.Loophole) string {
	if lp == nil {
		return ""
	}
	moduleDir := filepath.Clean(lp.Path)
	for _, pack := range packs {
		if pack == nil {
			continue
		}
		mods, _, _ := pack.LoopholeModules()
		for _, mod := range mods {
			if filepath.Clean(mod.Dir) == moduleDir {
				return pack.Name
			}
		}
	}
	return ""
}

func (o *Options) frozenLoopholeSettings() map[string][]byte {
	if o.settingsPlan == nil {
		return nil
	}
	out := make(map[string][]byte, len(o.settingsPlan.bytes))
	for name, b := range o.settingsPlan.bytes {
		out[name] = append([]byte(nil), b...)
	}
	return out
}

func (o *Options) cleanupSettingsSnapshots() {
	unlock := o.lockLoopholeState()
	var cleanups []func()
	for name, snapshot := range o.settingsSnapshots {
		if snapshot != nil && snapshot.cleanup != nil {
			cleanups = append(cleanups, snapshot.cleanup)
		}
		delete(o.settingsSnapshots, name)
	}
	unlock()
	for _, fn := range cleanups {
		fn()
	}
}

// discloseLoopholeSettings prints `loophole <name>: <sentence>` for every bool setting
// whose declaration carries a `disclose` sentence and whose RESOLVED value is true,
// and discloses `[http_proxy]` target URL and coarse-ceiling access (OQ-HP2).
func (o *Options) discloseLoopholeSettingsResolved(lp *loopholes.Loophole, values *jsonx.OrderedMap) {
	out := o.pr(o.Stderr)
	for _, decl := range lp.Settings {
		if decl.Disclose == "" {
			continue
		}
		if v, ok := values.Get(decl.Key); ok && v == true {
			out.print("[bold yellow]loophole " + lp.Name + ": " + decl.Disclose + "[/bold yellow]")
		}
	}
	o.discloseHTTPProxySettings(lp, values)
}

func (o *Options) discloseHTTPProxySettings(lp *loopholes.Loophole, values *jsonx.OrderedMap) {
	if lp == nil || lp.HTTPProxy == nil || values == nil {
		return
	}
	targetURL, _ := values.Get(loopholedecl.SettingKeyHTTPProxyURL)
	urlStr, _ := targetURL.(string)
	if urlStr == "" {
		return
	}
	routes, routesCoarse := httpProxyCeilingValues(values, loopholedecl.SettingKeyHTTPProxyAllowedRoutes, true)
	methods, methodsCoarse := httpProxyCeilingValues(values, loopholedecl.SettingKeyHTTPProxyAllowedMethods, false)
	out := o.pr(o.Stderr)
	if env := lp.HTTPProxy.ClientEnv; env != nil {
		out.print("loophole " + richtext.Escape(lp.Name) + ": confined shell client env " + env.URL + ", " + env.Token + " (local caller capability; only while granted and served)")
	}
	if len(lp.CoreHTTPProxyEnv) > 0 {
		out.print("loophole " + richtext.Escape(lp.Name) + ": exported env " + richtext.Escape(strings.Join(lp.CoreHTTPProxyEnv, ", ")) + " -> http://" + richtext.Escape(lp.HTTPProxy.Listen))
	}
	if routesCoarse || methodsCoarse {
		var broad []string
		if routesCoarse {
			broad = append(broad, "unrestricted routes")
		} else {
			broad = append(broad, "routes "+strings.Join(routes, ", "))
		}
		if methodsCoarse {
			broad = append(broad, "unrestricted methods")
		} else {
			broad = append(broad, "methods "+strings.Join(methods, ", "))
		}
		out.print("[bold yellow]loophole " + richtext.Escape(lp.Name) +
			": HTTP/SSE auth-proxy targeting " + richtext.Escape(urlStr) +
			" with broad coarse-ceiling access (" + richtext.Escape(strings.Join(broad, "; ")) +
			"; OQ-HP2)[/bold yellow]")
		return
	}
	out.print("[bold yellow]loophole " + richtext.Escape(lp.Name) +
		": HTTP/SSE auth-proxy targeting " + richtext.Escape(urlStr) +
		" (routes: " + richtext.Escape(strings.Join(routes, ", ")) +
		"; methods: " + richtext.Escape(strings.Join(methods, ", ")) + ")[/bold yellow]")
}

func httpProxyCeilingValues(values *jsonx.OrderedMap, key string, isRoute bool) ([]string, bool) {
	raw, ok := values.Get(key)
	if !ok || raw == nil {
		return nil, true
	}
	var items []string
	switch v := raw.(type) {
	case []string:
		items = append(items, v...)
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				items = append(items, s)
			}
		}
	}
	if len(items) == 0 {
		return nil, true
	}
	for _, item := range items {
		if item == "*" || (isRoute && item == "/*") {
			return items, true
		}
	}
	return items, false
}

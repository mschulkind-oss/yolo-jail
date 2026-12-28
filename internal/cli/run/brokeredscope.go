package run

import (
	"os"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// brokeredscope.go is the launch's half of a brokered loophole's repository scope
// (docs/design/boundary-broker.md §5.6; docs/reference/workspace-widening.md; loopholedecl/brokered.go):
// read the workspace's remotes and its `brokered.<source>.repos` entry at every FRESH launch that
// starts the loophole, put them in front of a human in the config-change gate, and hand what the
// gate approved to the daemon in this launch's scope file. An attach does none of it: it reads
// nothing and writes nothing, so a remote added or an entry edited mid-session changes nothing
// until the next fresh launch shows it.

// brokeredToStart is the set of brokered loopholes this launch will start — the SAME
// predicate the spawn applies (loopholes.Set.BrokeredToStart over the backend's allow), so
// the gate asks about a scope exactly when a broker will be handed one.
func (o *Options) brokeredToStart(rt string, cfg *jsonx.OrderedMap) []*loopholes.Loophole {
	set := loopholes.NewHostSet(loopholes.LaunchBlock(cfg))
	return set.BrokeredToStart(o.loopholeAllow(rt, cfg))
}

// ScopeInput is what the shared scope collector reads: one launch's (or one `yolo check`'s)
// workspace, merged config, runtime and the gate's own read of the workspace config.
type ScopeInput struct {
	Workspace string
	Merged    *jsonx.OrderedMap
	Runtime   string
	// Allow is the backend's admission of a host service by name (a launch's loopholeAllow);
	// nil admits what HostServiceAdmittedOn admits with no credential view, which is what
	// `yolo check` asks.
	Allow          func(string) bool
	Read           *config.WorkspaceRead
	Scopes         []config.ScopedBrokerScope
	ScopesResolved bool
	ScopeError     error
}

// PrepareScopeInput resolves the selected-pack readable plan before a collector seam runs, but
// only when an enabled call broker will consume it (WithCallBrokerDeclarations). Any other launch
// has no default roots to carry, and resolving its readable allowance would refuse user allow
// tables for packs this launch does not select.
// This keeps launch, early approval, live apply and yolo check from observing different scopes.
func PrepareScopeInput(in ScopeInput) ScopeInput {
	if in.ScopesResolved || in.Scopes != nil || in.ScopeError != nil {
		return in
	}
	set := loopholes.NewHostSet(loopholes.LaunchBlock(in.Merged))
	var settings []config.ReadablePackDeclaration
	var declarations []config.ReadableBrokerDeclaration
	needsCallBroker := false
	for _, lp := range set.All() {
		if lp.Source != loopholes.SourcePack {
			continue
		}
		if lp.CallBroker != nil && lp.Enabled {
			needsCallBroker = true
		}
		setting := config.ReadablePackDeclaration{Pack: lp.Pack, Settings: lp.Settings, Loophole: lp.Name, Grants: lp.Grants, CallBroker: lp.CallBroker}
		settings = append(settings, setting)
		if lp.CallBroker != nil {
			declarations = append(declarations, config.ReadableCallBrokerDeclarationFor(lp.Pack, lp.Name, lp.CallBroker, lp.Settings))
		}
		if lp.Brokered != nil && lp.Brokered.ReadCapability != "" {
			declarations = append(declarations, config.ReadableBrokerDeclarationFor(lp.Pack, lp.Name, *lp.Brokered))
		}
	}
	if !needsCallBroker {
		in.ScopesResolved = true
		return in
	}
	in.Scopes, in.ScopeError = config.GateReadableScopes(in.Workspace, in.Read, settings, declarations)
	in.ScopesResolved = true
	return in
}

// collectScopeCheck is CollectScopeCheck, a variable so a test can prove the launch goes
// through it.
var collectScopeCheck = CollectScopeCheck

// CollectScopeCheck is THE ONE COLLECTOR of what the config-change gate asks about beyond the
// workspace config, shared by the launch (brokeredScopeCheck) and `yolo check`
// (brokeredScopeForCheck), so the two cannot disagree: every brokered loophole this launch would
// start (loopholes.Set.BrokeredToStart, the predicate the spawn applies) with its repository
// scope, and every selected grant-declaring loophole
// (docs/reference/loophole-grants.md §4.2) with its ceiling, request and standing, an
// inert one kept out of the gate (LG-D10). nil when neither is selected, which leaves the gate
// exactly what it was before either existed.
//
// Each selected pack's declaration carries its loophole's grant kinds beside its settings, so
// the readable resolution reads `allow.<pack>.always` and `.on_request` of a grant-declaring pack
// as its ceiling, never as an undeclared setting.
func CollectScopeCheck(in ScopeInput) *config.ScopeCheck {
	in = PrepareScopeInput(in)
	if in.ScopeError != nil {
		return &config.ScopeCheck{Fatal: in.ScopeError}
	}
	allow := in.Allow
	if allow == nil {
		rt := in.Runtime
		allow = func(name string) bool { return HostServiceAdmittedOn(rt, name, false) }
	}
	set := loopholes.NewHostSet(loopholes.LaunchBlock(in.Merged))
	lps := set.BrokeredToStart(allow)
	brokers := make([]config.ScopeBroker, 0, len(lps))
	for _, lp := range lps {
		brokers = append(brokers, config.ScopeBroker{Source: lp.Brokered.Source, Label: lp.Name,
			RemoteHost: lp.Brokered.RemoteHost, GrantKinds: lp.Brokered.Grants, Pack: lp.Pack,
			Brokered: *lp.Brokered, Settings: lp.Settings})
	}
	selected := make([]config.ReadablePackDeclaration, 0)
	selectedBrokers := make([]config.ReadableSelectedBroker, 0)
	var selectedCallBrokers []config.SelectedCallBrokerScope
	var granting []config.GateLoophole
	for _, lp := range set.All() {
		if lp.Source != loopholes.SourcePack {
			continue
		}
		selected = append(selected, config.ReadablePackDeclaration{Pack: lp.Pack, Settings: lp.Settings,
			Loophole: lp.Name, Grants: lp.Grants, CallBroker: lp.CallBroker})
		if lp.CallBroker != nil && lp.Enabled {
			selectedCallBrokers = append(selectedCallBrokers, config.SelectedCallBrokerScope{Source: lp.CallBroker.Source, Label: lp.Name, Pack: lp.Pack, Access: lp.Access, Declaration: lp.CallBroker})
		}
		if lp.Brokered != nil && lp.Brokered.ReadCapability != "" {
			selectedBrokers = append(selectedBrokers, config.ReadableSelectedBroker{Pack: lp.Pack, Label: lp.Name, Brokered: *lp.Brokered})
		}
		if len(lp.Grants) > 0 {
			granting = append(granting, config.GateLoophole{Pack: lp.Pack, Loophole: lp.Name,
				Access: lp.Access, Grants: lp.Grants, CallBroker: lp.CallBroker, Inert: grantInertLine(lp, in.Runtime, allow)})
		}
	}
	var check *config.ScopeCheck
	if len(brokers) > 0 {
		check = config.NewSelectedScopeCheck(in.Workspace, brokers, in.Read, selected, selectedBrokers)
	}
	check = config.WithCallBrokerDeclarations(check, in.Workspace, selectedCallBrokers, in.Read, in.Scopes)
	return config.WithLoopholeGrants(check, in.Workspace, in.Read, granting)
}

// grantInertLine is the inert report's line for a grant-declaring loophole this setup runs not
// at all (docs/reference/loophole-system.md#where-a-loophole-does-nothing), on the report's three
// axes, backend, platform and a program not fetched; "" when it runs. A loophole the backend
// admits not for another reason (one a nested launch inherits, whose service is the launching
// jail's) is out of this launch's gate too.
func grantInertLine(lp *loopholes.Loophole, rt string, allow func(string) bool) string {
	if !allow(lp.Name) {
		if reason := backendInertReason(rt); reason != "" {
			return loopholes.InertNote{Name: lp.Name, Axis: loopholes.AxisBackend, Reason: reason}.Line()
		}
		return "loophole " + lp.Name + " is answered by the launching jail's own service here"
	}
	if reason, ok := lp.UnsupportedHereReason(); ok {
		return loopholes.InertNote{Name: lp.Name, Axis: loopholes.AxisPlatform, Reason: reason}.Line()
	}
	if reason, ok := lp.UnfetchedBinaryReason(); ok {
		return loopholes.InertNote{Name: lp.Name, Axis: loopholes.AxisBinary, Reason: reason}.Line()
	}
	return ""
}

// brokeredScopeCheck reads what this launch's gate asks about beyond the workspace config through
// the collector `yolo check` shares (CollectScopeCheck): each brokered loophole's repository
// scope and each grant-declaring loophole's grants. nil when neither is in play.
func (o *Options) brokeredScopeCheck(rt string, cfg *jsonx.OrderedMap, read *config.WorkspaceRead) *config.ScopeCheck {
	check := collectScopeCheck(PrepareScopeInput(ScopeInput{Workspace: o.Workspace, Merged: cfg, Runtime: rt,
		Allow: o.loopholeAllow(rt, cfg), Read: read}))
	if check == nil {
		return nil
	}
	for _, s := range check.Sources {
		if s.Read.Problem != "" {
			// Said at the gate, whether or not the approved scope differs: a scope that reads
			// empty because of a malformed worktree pointer is not the same as no remote. The
			// problem can name a path the agent chose, so its markup is escaped (its control
			// characters already are: brokerscope.Read).
			o.pr(o.Stderr).print("[yellow]" + s.Label + ": " + richtext.Escape(s.Read.Problem) + "[/yellow]")
		}
	}
	return check
}

// recordApprovedScopes keeps what the gate just approved, per loophole, for the spawn: the
// gate's own in-memory result (WW-P2), never a re-read of the approval record, which a
// concurrent macos-user session can write between this gate and the spawn. grants are the user
// grants are the user grants the same gate approved (config.ScopeCheck.ApprovedGrants), kept
// beside them, and readWithoutScope the loopholes whose read grant applies over no repository
// (config.ScopeCheck.ReadWithoutScope), for writeScopeFiles' line.
func (o *Options) recordApprovedScopes(approved map[string][]config.ScopeRepo, grants map[string][]brokerscope.Grant,
	readWithoutScope map[string]string, defaultRoots ...map[string][]config.DefaultCallRoot) {
	if approved != nil {
		o.approvedScopes = approved
		o.approvedGrants = grants
		o.readWithoutScope = readWithoutScope
		if len(defaultRoots) > 0 {
			o.approvedDefaultRoots = defaultRoots[0]
		}
	}
}

// recordApprovedLoopholeGrants keeps what the gate just approved for each grant-declaring
// loophole, by its name (config.ScopeCheck.ApprovedLoopholeGrants): every kind's standing, from
// the gate's own in-memory result (WW-P2), for the launch to hand its loophole in the grant file.
// nil leaves what an earlier gate of this process recorded.
func (o *Options) recordApprovedLoopholeGrants(approved map[string]map[string]config.LoopholeGrantStanding) {
	if approved != nil {
		o.approvedLoopholeGrants = approved
	}
}

// writeScopeFiles writes this launch's scope file for every brokered loophole about to
// spawn (BB-D32), BEFORE the spawn, since the daemon's argv names the file. It collects the
// files of launches known gone first, never by age.
//
// brokered is the caller's decision, and the whole of it: the loopholes the spawn will
// start (loopholes.Set.BrokeredToStart, less any the placement rule refused). This function
// filters nothing, so it cannot drift from the predicate the gate asked with.
//
// THE FILE HOLDS WHAT THIS LAUNCH'S GATE APPROVED, and nothing else (WW-P2, WW-D12): the
// remotes and the entry alike, from the gate's in-memory result. Nothing here reads a config
// file or the approval record, so an edit landing after the y waits for the next fresh launch.
//
// FAIL CLOSED: a loophole whose gate did not record an approved scope — a spawn path that
// skipped the gate — gets no repository at all, so its broker runs only commands that name
// none, and the launch says so.
func (o *Options) writeScopeFiles(cname string, brokered []*loopholes.Loophole) {
	out := o.pr(o.Stderr)
	// The names of the two workspace config files the loader reads, for the broker's
	// out-of-scope refusal to name exactly (WW-D23). A name, never a path, and no config read.
	_, configName := config.ResolveReadableWorkspaceConfigPath(o.Workspace, config.WorkspaceConfigName)
	localPath, localName := config.ResolveReadableWorkspaceConfigPath(o.Workspace, config.WorkspaceLocalConfigName)
	// A local file not written yet takes the format the workspace's config is in.
	if _, err := os.Lstat(localPath); err != nil && !strings.HasSuffix(configName, ".toml") {
		localName = config.WorkspaceLocalConfigName
	}
	for _, lp := range brokered {
		source := ""
		if lp.Brokered != nil {
			source = lp.Brokered.Source
		} else if lp.CallBroker != nil {
			source = lp.CallBroker.Source
		} else {
			continue
		}
		brokerscope.Sweep(source)
		if lp.CallBroker != nil {
			approved, ok := o.approvedScopes[lp.Name]
			// A defaults-only launch (no workspace root) still starts when its gate passed
			// (AR-D4): the broker is refused only when the gate did not approve anything at all.
			if !ok || (len(approved) == 0 && len(o.approvedDefaultRoots[lp.Name]) == 0) || o.callBrokerCells[lp.Name] == nil {
				out.print("[yellow]" + lp.Name + " will not start, because you have not approved what it may reach. Launch again and approve the config change when yolo asks.[/yellow]")
				continue
			}
			roots := make([]string, len(approved))
			for i, r := range approved {
				roots[i] = r.Repo
			}
			defaults := composeDefaultReadOnlyRoots(lp.CallBroker, roots, o.approvedDefaultRoots[lp.Name])
			disclosePassiveDefaults(out, lp.Name, defaults, o.approvedDefaultRoots[lp.Name])
			id, err := brokerscope.NewLaunchID()
			if err == nil {
				var path string
				path, err = brokerscope.Write(brokerscope.File{Source: source, LaunchID: id, JailLaunchID: o.launchID(), PID: os.Getpid(),
					Container: cname, Workspace: o.Workspace, Form: brokerscope.FormCallRoot, Repos: roots, DefaultReadOnlyRoots: defaults})
				if err == nil {
					if o.scopeFiles == nil {
						o.scopeFiles = map[string]string{}
					}
					o.scopeFiles[lp.Name] = path
					continue
				}
			}
			out.print("[yellow]" + lp.Name + ": cannot bind its host scope; retry the launch[/yellow]")
			continue
		}
		// The user-scope permission sets this source runs under are disclosed here (BB-D23): a
		// set decides what a write grant hands over, so it is named on every launch that starts
		// the broker, whether or not the workspace that reads it could see it. Read from the user
		// scope alone; a malformed set is the validator's to report and is skipped here.
		if sets := config.BrokeredSets(lp.Brokered.Source); len(sets) > 0 {
			out.printf("[dim]%s: sets from user config: %s[/dim]", lp.Name,
				richtext.Escape(config.BrokeredSetsDisclosure(sets)))
		}
		approvedRepos, approved := o.approvedScopes[lp.Name]
		if !approved {
			out.print("[yellow]" + lp.Name + ": no repository scope was approved for this launch, " +
				"so its scope holds no repository[/yellow]")
		}
		repos := make([]string, len(approvedRepos))
		for i, r := range approvedRepos {
			repos[i] = r.Repo
		}
		id, err := brokerscope.NewLaunchID()
		if err != nil {
			out.print("[yellow]" + lp.Name + ": cannot draw a launch id: " + err.Error() + "[/yellow]")
			continue
		}
		// The form is the manifest's, as the gate read it (config.NewScopeCheck): a source on any
		// host hands its broker exact remote URLs, which it must not read as OWNER/REPO.
		form := brokerscope.FormFor(lp.Brokered.RemoteHost)
		// The grants the same gate approved (docs/reference/git-broker.md ID-10), and none
		// where it approved no scope: the same fail-closed rule as the repositories.
		var grants []brokerscope.Grant
		var remotes []brokerscope.ApprovedRemote
		if approved {
			grants = o.approvedGrants[lp.Name]
			remotes = o.approvedRemotes[lp.Name]
		}
		path, err := brokerscope.Write(brokerscope.File{Source: lp.Brokered.Source, LaunchID: id, JailLaunchID: o.launchID(),
			PID: os.Getpid(), Container: cname, Workspace: o.Workspace, Form: form, Repos: repos,
			Grants: grants, ApprovedRemotes: remotes, ConfigFile: configName, LocalFile: localName})
		if err != nil {
			out.print("[yellow]" + lp.Name + ": cannot write this launch's scope file: " + err.Error() +
				" — the loophole will not start[/yellow]")
			continue
		}
		if o.scopeFiles == nil {
			o.scopeFiles = map[string]string{}
		}
		o.scopeFiles[lp.Name] = path
		// Each grant the broker starts with is disclosed beside its scope, on every launch: a
		// grant is standing access, which a human should see each time it is in force.
		if len(grants) > 0 {
			shown := make([]string, len(grants))
			for i, g := range grants {
				shown[i] = g.String()
			}
			out.printf("[dim]%s: grants for this workspace: %s[/dim]", lp.Name, richtext.Escape(strings.Join(shown, ", ")))
		}
		// A broker with no read grant grants nothing (BB-D108, BB-D110): its gate approved no
		// scope, and every call through it is refused, so the line says that and how to grant.
		if !brokerscope.HoldsRead(grants) {
			// Unless the read grant DOES apply and the workspace names no repository for it: the
			// gate approved nothing because there is nothing to serve, so the line names the
			// missing remote and how to add one, never the grant the user already holds.
			if _, held := o.readWithoutScope[lp.Name]; held && approved {
				if form == brokerscope.FormRemoteURL {
					out.printf("[dim]%s: your read grant applies, but this workspace has no remote, so the "+
						"broker has no repository to serve and every call through it is refused; add one with "+
						"`git remote add`, and the next launch asks about it[/dim]", lp.Name)
				} else {
					out.printf("[dim]%s: your read grant applies, but this workspace has no remote on %s and "+
						"no `[repos.<name>]` entry, so the broker has no repository to serve and every call through it is "+
						"refused; add a remote with `git remote add` (or name the repository with "+
						"`yolo request repos <alias> %s/<path>`), and the next launch asks about it[/dim]",
						lp.Name, lp.Brokered.RemoteHost, lp.Brokered.RemoteHost)
				}
				continue
			}
			out.printf("[dim]%s: grants nothing in this workspace: no read grant applies, so every call "+
				"through it is refused. %s[/dim]", lp.Name, richtext.Escape(config.BrokerGrantAdviceFor(*lp.Brokered)))
			continue
		}
		// The disclosure of what the broker starts with (§5.6): every repository, and where it
		// came from. A source label can name a file the agent chose, already free of control
		// characters (config.ScopeRepo), and its markup is escaped here.
		if len(approvedRepos) == 0 && form == brokerscope.FormRemoteURL {
			out.printf("[dim]%s: this workspace has no approved remote, so its scope is empty; add one "+
				"with `git remote add`, and the next launch asks about it[/dim]", lp.Name)
			continue
		}
		if len(approvedRepos) == 0 {
			out.printf("[dim]%s: this workspace has no approved remote on %s and no approved `[repos.<name>]` "+
				"entry, so its repository scope is empty; only commands that name no repository run[/dim]",
				lp.Name, lp.Brokered.RemoteHost)
			continue
		}
		shown := make([]string, len(approvedRepos))
		for i, r := range approvedRepos {
			shown[i] = r.Repo
			// A wildcard entry admits every repository its token covers, so the line says so
			// rather than naming it as one more repository.
			var facts []string
			if n := brokerscope.WildcardNote(r.Repo, lp.Brokered.RemoteHost); n != "" && form == "" {
				facts = append(facts, n)
			}
			if len(r.Sources) > 0 {
				facts = append(facts, strings.Join(r.Sources, ", "))
			}
			if len(facts) > 0 {
				shown[i] += " (" + strings.Join(facts, "; ") + ")"
			}
		}
		out.printf("[dim]%s: scope for this workspace: %s[/dim]", lp.Name, richtext.Escape(strings.Join(shown, ", ")))
		for _, line := range cellLaunchLines(lp.Name, lp.Brokered.Cells, approvedRepos, grants) {
			out.printf("[dim]%s[/dim]", richtext.Escape(line))
		}
	}
}

// cellLaunchLines is GW-D13's launch disclosure, one line per repository of the scope
// (github-write-scopes.md §5): the grants that run, then for each of the working_set and all
// tables the cells that run (a shipped default marked as such), the cells that ask and the cells
// refused. A working-set cell with no grant runs when the manifest ships it true and asks
// otherwise (GW-D42); an `all` cell with none asks. It is nil for a source declaring no cells.
// Every line is a disclosure and none is suppressible.
func cellLaunchLines(label string, cells []loopholedecl.CallBrokerCell, repos []config.ScopeRepo, grants []brokerscope.Grant) []string {
	if len(cells) == 0 {
		return nil
	}
	repoKey := func(g brokerscope.Grant) string {
		if g.RepoPattern {
			return brokerscope.PatternRepoPrefix + g.Repo
		}
		return g.Repo
	}
	var order []string
	seen := map[string]bool{}
	sources := map[string][]string{}
	for _, r := range repos {
		key := strings.ToLower(r.Repo)
		if !seen[key] {
			seen[key] = true
			order = append(order, r.Repo)
			sources[key] = r.Sources
		}
	}
	for _, g := range grants {
		if g.Kind == brokerscope.KindRead || seen[strings.ToLower(repoKey(g))] {
			continue
		}
		seen[strings.ToLower(repoKey(g))] = true
		order = append(order, repoKey(g))
	}
	var lines []string
	for _, repo := range order {
		var kinds []string
		values := map[string]string{}
		for _, g := range grants {
			if !strings.EqualFold(repoKey(g), repo) {
				continue
			}
			switch g.Kind {
			case brokerscope.KindRead:
			case brokerscope.KindCell:
				// The most restrictive value wins, as the broker's resolution does.
				if old, ok := values[g.Cell]; !ok || cellValueRank(g.Value) < cellValueRank(old) {
					values[g.Cell] = g.Value
				}
			default:
				if !slices.Contains(kinds, g.Kind) {
					kinds = append(kinds, g.Kind)
				}
			}
		}
		head := label + ": " + repo
		if src := sources[strings.ToLower(repo)]; len(src) > 0 {
			head += " (" + strings.Join(src, ", ") + ")"
		}
		parts := []string{}
		if len(kinds) > 0 {
			parts = append(parts, strings.Join(kinds, ", "))
		}
		for _, table := range []string{"working_set", "review_requested", "all"} {
			var items []string
			for _, cell := range cells {
				if cell.IsRead() || !slices.Contains(cell.Tables, table) {
					continue
				}
				path := table + "." + cell.Name
				switch value, set := values[path]; {
				case set && value == "true":
					items = append(items, cell.Name+" runs")
				case set && value == "ask":
					items = append(items, cell.Name+" asks")
				case set && value == "false":
					items = append(items, cell.Name+" is refused")
				case cell.Default[table]:
					items = append(items, cell.Name+" runs (shipped default)")
				case table == "working_set":
					items = append(items, cell.Name+" asks")
				}
			}
			if len(items) > 0 {
				parts = append(parts, strings.ReplaceAll(table, "_", " ")+": "+strings.Join(items, ", "))
			}
		}
		parts = append(parts, "every other write asks")
		lines = append(lines, head+": "+strings.Join(parts, "; "))
	}
	return lines
}

// cellValueRank orders a cell grant's values most restrictive first.
func cellValueRank(v string) int {
	switch v {
	case "false":
		return 0
	case "ask":
		return 1
	}
	return 2
}

// scopeTokenArg substitutes a loophole's scope file into one argv word, reporting false
// when the word names the token and this launch wrote no file for the loophole.
func (o *Options) scopeTokenArg(name, word string) (string, bool) {
	if !strings.Contains(word, loopholedecl.TokenRepositoryScope) {
		return word, true
	}
	path, ok := o.scopeFile(name)
	if !ok {
		return word, false
	}
	return strings.ReplaceAll(word, loopholedecl.TokenRepositoryScope, path), true
}

// removeScopeFile is a brokered loophole's teardown half: the scope file goes with the
// daemon it was written for.
func (o *Options) removeScopeFile(name string) {
	unlock := o.lockLoopholeState()
	path, ok := o.scopeFiles[name]
	if ok {
		delete(o.scopeFiles, name)
	}
	unlock()
	if ok {
		_ = brokerscope.Remove(path)
	}
}

// disclosePassiveDefaults names each active user-derived default root separately from the
// workspace-approved [call_roots] (AR-D6): its resource, declaring user [scopes.<alias>], and
// (read-only) tag. A launch with no active default prints nothing extra.
func disclosePassiveDefaults(out printer, loophole string, active []string, declared []config.DefaultCallRoot) {
	if len(active) == 0 {
		return
	}
	for _, d := range declared {
		if !slices.Contains(active, d.Resource) {
			continue
		}
		out.print("[dim]" + loophole + ": user default root " + d.Resource + " from [scopes." + d.Alias + "] (read-only)[/dim]")
	}
}

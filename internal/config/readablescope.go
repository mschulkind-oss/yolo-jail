package config

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

type ReadableAuthorityError struct {
	Cause error
}

func (e *ReadableAuthorityError) Error() string {
	return "readable broker authority could not be resolved: " + e.Cause.Error()
}

func (e *ReadableAuthorityError) Unwrap() error { return e.Cause }

// readableScopeCheck adapts the explicit readable allowance contract at the existing public
// scope producer. Callers opt in by passing the selected source declaration; legacy callers keep
// their current read path until their runtime handoff supplies that declaration.
func readableScopeCheck(workspace string, brokers []ScopeBroker, read *WorkspaceRead) (*ScopeCheck, bool) {
	return readableScopeCheckWithSettings(workspace, brokers, read, nil, nil, false)
}

func readableScopeCheckWithSettings(workspace string, brokers []ScopeBroker, read *WorkspaceRead, selectedSettings []ReadablePackDeclaration, selectedDeclarations []ReadableBrokerDeclaration, requireIdentity bool) (*ScopeCheck, bool) {
	plan, user, carriedRead, active, err := resolveGateReadablePreamble(workspace, brokers, read, selectedSettings, selectedDeclarations, requireIdentity)
	if err != nil {
		return readableScopeFailure(workspace, brokers, err), true
	}
	if !active {
		return nil, false
	}
	collectLegacyReadableRepositories(&plan, read, brokers)
	filterReadablePlanToActiveBrokers(&plan, brokers)
	gate, err := produceReadableGateInput(workspace, plan, true)
	if err != nil {
		return readableScopeFailure(workspace, brokers, err), true
	}
	applyLegacyReadableWorkspace(read, user, brokers, &gate)
	check := scopeCheckFromReadable(workspace, brokers, gate)
	projection := scopeProjectionFor(workspace, brokers, gate, true)
	record, _, _, err := readScopeRecords(workspace)
	if err != nil {
		return readableScopeFailure(workspace, brokers, err), true
	}
	for i := range check.Sources {
		source := &check.Sources[i]
		pending, paired := pairedProjection(projection.Sources, i, source.Source)
		if !paired {
			continue
		}
		if !pending.NativeDeclaration || !pending.concrete() || brokerscope.HoldsRead(source.Grants) {
			continue
		}
		executable := *source
		pending.executable = &executable
		source.policyPending = &pending
		readCapability := ""
		for _, broker := range brokers {
			if broker.Source == source.Source && broker.Readable != nil {
				readCapability = broker.Readable.ReadCapability
			}
		}
		for _, request := range gate.Requests {
			if request.Status == ReadableRequestGranted && readableRequestOfSource(request, source.Source) && request.Capability != readCapability && request.Capability != "repos" {
				source.policyPending.policyWriteLines = append(source.policyPending.policyWriteLines, fmt.Sprintf("write request %s = %v", request.Path, request.Value))
			}
		}
		for _, scope := range plan.Scopes {
			if !scope.Selected || scope.Source != source.Source || scope.Layer != "ask" {
				continue
			}
			for _, table := range []string{"working_set", "review_requested", "all"} {
				cells := make([]string, 0, len(scope.Tables[table]))
				for cell := range scope.Tables[table] {
					cells = append(cells, cell)
				}
				sort.Strings(cells)
				for _, cell := range cells {
					word := scope.Tables[table][cell]
					if word == "true" || word == "ask" {
						source.policyPending.policyWriteLines = append(source.policyPending.policyWriteLines, fmt.Sprintf("write request scopes.%s.requests.%s.%s = %s", scope.Alias, table, cell, word))
					}
				}
			}
		}
		if !sourceHasWrites(*source.policyPending) {
			source.policyPending = nil
			continue
		}
		if recordHasPolicyModel(record, source.Source) {
			*source = *source.policyPending
			source.policyPending = nil
			source.FirstRead = len(record[source.Source]) == 0
		}
	}
	markCarriedBrokerRead(check, carriedRead)
	return check, true
}

// pairedProjection is the projection source that pairs with check source i: by identity, never by
// position alone, so a projection built over a different broker list cannot lend its writes to the
// wrong source.
func pairedProjection(projection []ScopeSource, i int, source string) (ScopeSource, bool) {
	if i >= len(projection) || projection[i].Source != source {
		return ScopeSource{}, false
	}
	return projection[i], true
}

// resolveGateReadablePreamble owns the readable gate's user read, selected-pack provenance and
// legacy/carried-read folding. Both the launch projection and call-broker-only collectors use this
// path, so they cannot disagree about user defaults before ResolveReadableAllowance.
func resolveGateReadablePreamble(workspace string, brokers []ScopeBroker, read *WorkspaceRead, selectedSettings []ReadablePackDeclaration, selectedDeclarations []ReadableBrokerDeclaration, requireIdentity bool) (ReadableAllowancePlan, *jsonx.OrderedMap, map[string]bool, bool, error) {
	if read == nil || read.Config == nil {
		return ReadableAllowancePlan{}, nil, nil, false, nil
	}
	user, userSources, err := LoadReadableUserScopeConfigWithSources(true, func(string) {})
	if err != nil {
		return ReadableAllowancePlan{}, nil, nil, false, err
	}
	_, userHasAllow := user.Get("allow")
	_, userHasRepos := user.Get("repos")
	_, userHasScopes := user.Get("scopes")
	_, userHasContexts := user.Get("contexts")
	_, workspaceHasRequests := read.Config.Get("requests")
	_, workspaceHasRepos := read.Config.Get("repos")
	_, workspaceHasScopes := read.Config.Get("scopes")
	_, workspaceHasContexts := read.Config.Get("contexts")
	if !userHasAllow && !userHasRepos && !userHasScopes && !userHasContexts &&
		!workspaceHasRequests && !workspaceHasRepos && !workspaceHasScopes && !workspaceHasContexts {
		return ReadableAllowancePlan{}, user, nil, false, nil
	}
	for _, broker := range brokers {
		if broker.Readable == nil || broker.Readable.Pack == "" || broker.Readable.Brokered.Source != broker.Source {
			if requireIdentity {
				return ReadableAllowancePlan{}, nil, nil, false, fmt.Errorf("broker %q lacks matching selected-pack provenance for readable authority", broker.Source)
			}
			return ReadableAllowancePlan{}, user, nil, false, nil
		}
	}
	selectedPacks := make([]string, 0, len(selectedSettings)+len(brokers))
	selectedSeen := map[string]bool{}
	for _, pack := range selectedSettings {
		if pack.Pack == "" {
			if requireIdentity && len(pack.Settings) > 0 {
				return ReadableAllowancePlan{}, nil, nil, false, errors.New("selected readable settings lack owning pack provenance")
			}
			continue
		}
		if !selectedSeen[pack.Pack] {
			selectedSeen[pack.Pack] = true
			selectedPacks = append(selectedPacks, pack.Pack)
		}
	}
	declarations := make([]ReadableBrokerDeclaration, 0, len(selectedDeclarations)+len(brokers))
	if requireIdentity {
		for _, declaration := range selectedDeclarations {
			if declaration.Pack == "" || !selectedSeen[declaration.Pack] {
				return ReadableAllowancePlan{}, nil, nil, false, errors.New("selected broker declaration lacks selected-pack provenance")
			}
			if declaration.CallBroker != nil {
				declarations = append(declarations, readableCallBrokerDeclaration(declaration.Pack, declaration.Label, declaration.CallBroker, declaration.Settings))
			} else {
				declarations = append(declarations, readableBrokerDeclaration(declaration.Pack, declaration.Label, declaration.Brokered, nil))
			}
		}
		for _, broker := range brokers {
			matched := false
			for _, declaration := range declarations {
				if declaration.Pack == broker.Readable.Pack && declaration.Brokered.Source == broker.Source && sameReadableBrokerMetadata(*broker.Readable, declaration) {
					matched = true
					break
				}
			}
			if !matched {
				return ReadableAllowancePlan{}, nil, nil, false, fmt.Errorf("starting broker %q has no matching canonical declaration in the resolved selected set", broker.Source)
			}
		}
	} else {
		for _, broker := range brokers {
			declaration := *broker.Readable
			if !selectedSeen[declaration.Pack] {
				selectedSeen[declaration.Pack] = true
				selectedPacks = append(selectedPacks, declaration.Pack)
			}
			declarations = append(declarations, declaration)
		}
	}
	plan, user, carried, err := resolveGateReadableAllowance(workspace, user, userSources, read, selectedPacks, declarations, selectedSettings)
	return plan, user, carried, true, err
}

// GateReadableScopes resolves the authored scopes for a selected pack set through the exact
// launch gate preamble. It is used by collectors that have a call broker but no brokered source.
func GateReadableScopes(workspace string, read *WorkspaceRead, selectedSettings []ReadablePackDeclaration, selectedDeclarations []ReadableBrokerDeclaration) ([]ScopedBrokerScope, error) {
	plan, _, _, active, err := resolveGateReadablePreamble(workspace, nil, read, selectedSettings, selectedDeclarations, true)
	if err != nil || !active {
		return nil, err
	}
	return plan.Scopes, nil
}

// resolveGateReadableAllowance is the readable resolution the launch's config-change gate runs
// (readableScopeCheckWithSettings), and the one `yolo config check` and `yolo check` run to
// predict it (validateGateReadableAllowance): the user's ceiling, a legacy user config's
// allowance and a carried read grant folded in, then ResolveReadableAllowance over the workspace's
// gate read. A non-nil error is what the launch refuses for. It returns the user config as
// resolved, carried grant included, and which sources carried one.
func resolveGateReadableAllowance(workspace string, user *jsonx.OrderedMap, userSources *Sources, read *WorkspaceRead,
	selectedPacks []string, declarations []ReadableBrokerDeclaration, selectedSettings []ReadablePackDeclaration,
) (ReadableAllowancePlan, *jsonx.OrderedMap, map[string]bool, error) {
	_, userHasAllow := user.Get("allow")
	detachedSettings := make([]ReadablePackDeclaration, len(selectedSettings))
	for i, pack := range selectedSettings {
		detachedSettings[i] = pack.clone()
	}
	userOrigins := readableUserOrigins(user, userSources)
	if !userHasAllow {
		legacyOrigins := applyLegacyReadableUserAllowance(user, declarations)
		for key, files := range legacyOrigins {
			userOrigins[key] = files
		}
	}
	user, carriedRead := withCarriedBrokerRead(workspace, user, declarations)
	workspaceOrigins := readableWorkspaceOrigins(read.Config, read.sources)
	plan, err := ResolveReadableAllowance(ReadableAllowanceInput{
		User: user, Workspace: read.Config, SelectedPacks: selectedPacks, Declarations: declarations,
		PackSettings: detachedSettings,
		UserOrigins:  userOrigins, WorkspaceOrigins: workspaceOrigins,
	})
	return plan, user, carriedRead, annotateScopedBrokerConflict(err, userSources, read.sources)
}

// validateGateReadableAllowanceWithMemo reports what the launch's config-change gate would refuse in the
// readable broker authority (readableScopeCheckWithSettings → ReadableAuthorityError), so
// `yolo config check` and `yolo check` do not call valid a config a launch refuses for the
// retired `requests.<source>.repos` list (GW-D75). It runs the gate's own resolution
// (resolveGateReadableAllowance) over the selected packs' declarations, as a config edit's
// validation does (BuildReadableSemanticInputs), which is why only the unedited path (edit == nil) calls it.
// Nothing when the config names none of the keys the gate resolves, or when a read it needs
// fails: each such failure is reported by its own validator.
func validateGateReadableAllowanceWithMemo(config *jsonx.OrderedMap, workspace string, errs *[]string, memo *validationMemo) {
	named := false
	for _, key := range []string{"allow", "repos", "requests", "scopes", "contexts"} {
		if _, present := config.Get(key); present {
			named = true
		}
	}
	if !named {
		return
	}
	user, userSources, err := LoadReadableUserScopeConfigWithSources(true, func(string) {})
	if err != nil {
		return
	}
	read, err := ReadWorkspaceForGate(workspace)
	if err != nil {
		return
	}
	var resolution PackSelection
	if memo != nil {
		resolution, err = memo.selectedDetailed()
	} else {
		resolution, _, err = UserScopeSelectedPackResolution()
	}
	if err != nil && !inJail() {
		add(errs, "selected packs could not be loaded: "+err.Error()+"; run yolo config check after fixing the pack configuration")
	}
	failed := make(map[string]bool, len(resolution.Unresolved))
	for _, unresolved := range resolution.Unresolved {
		failed[unresolved.Entry.Name] = true
		if !inJail() {
			add(errs, fmt.Sprintf("selected pack %s could not be loaded: %s; run yolo config check after fixing the pack", unresolved.Entry.Name, unresolved.Err))
		}
	}
	packs := nonNilPacks(resolution.Packs())
	declarations, settings, err := ReadableDeclarationsForPacks(packs)
	if err != nil {
		if hasScopedBrokerVocabulary(user, read.Config) {
			add(errs, "selected broker declarations could not be read: "+err.Error()+"; run yolo config check after selecting a valid pack")
		}
		return
	}
	selected := make([]string, 0, len(packs))
	for _, p := range packs {
		selected = append(selected, p.Name)
	}
	reportResolutionError := hasScopedBrokerVocabulary(user, read.Config) || hasDeclarationScopedVocabulary(declarations, user, read.Config) || hasHTTPProxySettingsVocabulary(settings, user, read.Config)
	for {
		_, _, _, err = resolveGateReadableAllowance(workspace, user, userSources, read, selected, declarations, settings)
		var unknown *undeclaredAllowNameError
		if !errors.As(err, &unknown) || !failed[unknown.Name] {
			break
		}
		// Only this unknown name is explained by a load failure. Retry a detached
		// ceiling without that entry; keep every diagnostic already collected and
		// let the resolver report any unrelated error normally.
		user = shallowCopyMap(user)
		allow := shallowCopyMap(mapOrNil(readableValue(user, "allow")))
		allow.Delete(unknown.Name)
		user.Set("allow", allow)
	}
	// Only the retired key is reported. These declarations come from the selected packs, not
	// from the launch's running scope brokers (call brokers such as aws among them), so any
	// other resolution error here may be one the launch does not raise.
	var retired *RetiredReposKeyError
	if errors.As(err, &retired) || err != nil && reportResolutionError {
		add(errs, err.Error())
	}
}

// withCarriedBrokerRead is user with each declared broker's read capability in
// `allow.<source>.always` where workspace's approval record carries the read grant an older yolo's
// switch gave it (carryStaleBrokerSwitch, LC-D7) and the user's own config does not already allow
// the read, and the sources it added it for. A copy: the user config a caller holds is untouched,
// and a table the user wrote as other than a table is left as their word.
func withCarriedBrokerRead(workspace string, user *jsonx.OrderedMap, declarations []ReadableBrokerDeclaration) (*jsonx.OrderedMap, map[string]bool) {
	var added map[string]bool
	for _, d := range declarations {
		source, capability := d.Brokered.Source, d.ReadCapability
		if capability == "" || readableUserAllowsEither(user, source, capability) ||
			!brokerscope.HoldsRead(CarriedBrokerGrants(workspace, source)) {
			continue
		}
		top := getOr(user, "allow", nil)
		allow := mapOrNil(top)
		if top != nil && allow == nil {
			continue // the resolver reports an `allow` that is not a table
		}
		var existing any
		has := false
		if allow != nil {
			existing, has = allow.Get(source)
		}
		if has && mapOrNil(existing) == nil {
			continue
		}
		if added == nil {
			added = map[string]bool{}
			user = shallowCopyMap(user)
		}
		allow = shallowCopyMap(mapOrNil(getOr(user, "allow", nil)))
		table := shallowCopyMap(mapOrNil(existing))
		addToList(table, string(LoopholeCeilingAlways), []string{capability})
		allow.Set(source, table)
		user.Set("allow", allow)
		added[source] = true
	}
	return user, added
}

// markCarriedBrokerRead says, on the gate line of each read grant withCarriedBrokerRead admitted,
// that it is carried for this workspace, not the user config's grant for every workspace.
func markCarriedBrokerRead(check *ScopeCheck, carried map[string]bool) {
	if check == nil || len(carried) == 0 {
		return
	}
	for i := range check.Sources {
		s := &check.Sources[i]
		if !carried[s.Source] {
			continue
		}
		kept := s.UserGrants[:0]
		for _, g := range s.UserGrants {
			if g.Kind != brokerscope.KindRead {
				kept = append(kept, g)
			}
		}
		s.UserGrants = kept
		for _, g := range s.Grants {
			if g.Kind != brokerscope.KindRead {
				continue
			}
			if s.GrantOrigins == nil {
				s.GrantOrigins = map[string]string{}
			}
			s.GrantOrigins[g.String()] = carriedBrokerGrantOrigin
		}
	}
}

func sameReadableBrokerMetadata(a, b ReadableBrokerDeclaration) bool {
	return a.Pack == b.Pack && a.Label == b.Label && a.ReadCapability == b.ReadCapability &&
		reflect.DeepEqual(a.Brokered, b.Brokered) && reflect.DeepEqual(a.KindCapabilities, b.KindCapabilities) &&
		reflect.DeepEqual(a.PendingCapabilities, b.PendingCapabilities)
}

func filterReadablePlanToActiveBrokers(plan *ReadableAllowancePlan, brokers []ScopeBroker) {
	if plan == nil {
		return
	}
	active := make(map[string]bool, len(brokers))
	for _, broker := range brokers {
		active[broker.Source] = true
	}
	sources := plan.Sources[:0]
	for _, source := range plan.Sources {
		if active[source.Source] {
			sources = append(sources, source)
		}
	}
	plan.Sources = sources
	requests := plan.Requests[:0]
	for _, request := range plan.Requests {
		if request.Table != "" {
			if active[request.Source] {
				requests = append(requests, request)
			}
			continue
		}
		path := strings.TrimPrefix(request.Path, "requests.")
		source, _, found := strings.Cut(path, ".")
		if found && active[source] {
			requests = append(requests, request)
		}
	}
	plan.Requests = requests
}

func readableScopeFailure(workspace string, brokers []ScopeBroker, cause error) *ScopeCheck {
	rec, _, _ := readScopeRecord(ApprovalScopePath(workspace))
	check := &ScopeCheck{Fatal: &ReadableAuthorityError{Cause: cause}}
	for _, broker := range brokers {
		source := ScopeSource{Source: broker.Source, Label: broker.Label, Pack: broker.Pack, RemoteHost: broker.RemoteHost,
			Form: brokerscope.FormFor(broker.RemoteHost), Read: brokerscope.Read{Problem: "readable broker authority could not be resolved: " + cause.Error()}}
		source.Dormant = !recordHeldRead(rec, broker.Source)
		check.Sources = append(check.Sources, source)
	}
	return check
}

func hasMatchingRemoteTarget(targets []ReadableRepository, requested ReadableRepository) bool {
	for _, target := range targets {
		if strings.HasPrefix(target.Origin, "remote ") && target.RemoteHost == requested.RemoteHost && strings.EqualFold(target.Repository, requested.Repository) {
			return true
		}
	}
	return false
}

func collectLegacyReadableRepositories(plan *ReadableAllowancePlan, read *WorkspaceRead, brokers []ScopeBroker) {
	if plan == nil || read == nil {
		return
	}
	for _, broker := range brokers {
		if broker.RemoteHost == brokerscope.AnyRemoteHost {
			continue
		}
		entries := read.Entry(broker.Source)
		if len(entries) == 0 {
			continue
		}
		index := readableBrokerIndex(plan.Sources, broker.Source)
		if index < 0 {
			continue
		}
		policy := &plan.Sources[index]
		for _, entry := range entries {
			policy.Repos = appendReadableRepo(policy.Repos, ReadableRepoRequest{Repository: entry.Repo,
				Path: brokeredReposPath(broker.Source), Files: cloneOrigins(entry.Files)})
		}
	}
}

func applyLegacyReadableWorkspace(read *WorkspaceRead, user *jsonx.OrderedMap, brokers []ScopeBroker, gate *ReadableGateInput) {
	if read == nil || gate == nil {
		return
	}
	for _, broker := range brokers {
		if broker.Readable == nil {
			continue
		}
		entries := read.Entry(broker.Source)
		index := -1
		for i := range gate.Sources {
			if gate.Sources[i].Source == broker.Source {
				index = i
				break
			}
		}
		readAllowed := readableUserAllows(user, broker.Source, "always", broker.Readable.ReadCapability)
		if index < 0 {
			if !readAllowed {
				continue
			}
			var observed ReadableObservedSource
			for _, candidate := range gate.ObservedSources {
				if candidate.Source == broker.Source {
					observed = candidate
					break
				}
			}
			gate.Sources = append(gate.Sources, ReadableGateSource{Source: broker.Source, Label: broker.Label,
				RemoteHost: broker.RemoteHost, Read: cloneBrokerScopeRead(observed.Read)})
			index = len(gate.Sources) - 1
		}
		current := &gate.Sources[index]
		for _, entry := range entries {
			current.Entry = appendReadableEntry(current.Entry, entry)
			target := ReadableRepository{Source: broker.Source, RemoteHost: broker.RemoteHost, Repository: entry.Repo,
				Origin: "brokered." + broker.Source + ".repos", Files: cloneOrigins(entry.Files)}
			current.Targets = appendReadableRepository(current.Targets, target)
			if readAllowed {
				grant := brokerscope.Grant{Kind: brokerscope.KindRead, Repo: target.RemoteHost + "/" + target.Repository}
				current.Grants = appendReadableConcreteGrant(current.Grants, grant)
				current.Decisions = append(current.Decisions, ReadableGrantDecision{Grant: grant, Origins: []string{"allow." + broker.Source + ".always"}, Files: cloneOrigins(entry.Files)})
			}
		}
		legacy, files := rawWorkspaceReadableGrants(read, broker.Source, broker.Readable.Brokered.Grants)
		for _, grant := range legacy {
			capability := broker.Readable.KindCapabilities[grant.Kind]
			if capability == "" || !readableUserAllowsEither(user, broker.Source, capability) {
				continue
			}
			placed, difference := legacyWorkspaceGrant(broker.Source, broker.RemoteHost, grant, entries, current.Targets)
			if difference != "" {
				gate.Differences = appendReadableDifference(gate.Differences, difference)
				continue
			}
			grant = placed
			current.Grants = appendReadableConcreteGrant(current.Grants, grant)
			current.Decisions = append(current.Decisions, ReadableGrantDecision{Grant: grant, Origins: []string{"brokered." + broker.Source + ".grants"}, Files: cloneOrigins(files)})
		}
	}
}

// legacyWorkspaceGrant is a workspace's legacy `brokered.<source>.grants` entry placed on the
// concrete repository the scope serves, as the readable scope projection places it: an entry of
// `brokered.<source>.repos` first, then a target (a remote, or a requested repository). A grant on
// every repository ("*"), or on none of them, is not placed, and the second result says why.
func legacyWorkspaceGrant(source, remoteHost string, grant brokerscope.Grant, entries []EntryRepo, targets []ReadableRepository) (brokerscope.Grant, string) {
	if grant.Repo == brokerscope.AnyRepo {
		if brokerscope.GrantTakesName(grant.Kind) {
			return grant, "the old " + source + " " + grant.Kind + " grant covers every repository, and converting it would widen what it allows. Keep the old file, which yolo still reads."
		}
		return grant, "the old " + source + " grant covers every repository, and converting it to this workspace's remotes would change what it allows later. Keep the old file, which yolo still reads."
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Repo, grant.Repo) || strings.EqualFold(remoteHost+"/"+entry.Repo, grant.Repo) {
			grant.Repo = remoteHost + "/" + entry.Repo
			return grant, ""
		}
	}
	for _, target := range targets {
		concreteRepo := target.RemoteHost + "/" + target.Repository
		if strings.EqualFold(concreteRepo, grant.Repo) ||
			(remoteHost != brokerscope.AnyRemoteHost && strings.EqualFold(target.Repository, grant.Repo)) {
			grant.Repo = concreteRepo
			return grant, ""
		}
	}
	return grant, "the old " + source + " grant " + grant.String() + " names a repository that is not one of this workspace's remotes, so yolo wrote nothing for it. Keep the old file, which yolo still reads."
}

func rawWorkspaceReadableGrants(read *WorkspaceRead, source string, defined []string) ([]brokerscope.Grant, []string) {
	if read == nil || read.Config == nil {
		return nil, nil
	}
	value, _ := read.Config.Get(brokeredKey)
	sources, ok := asMap(value)
	if !ok {
		return nil, nil
	}
	sourceValue, _ := sources.Get(source)
	table, ok := asMap(sourceValue)
	if !ok {
		return nil, nil
	}
	value, _ = table.Get(brokeredGrantsKey)
	list, _ := value.([]any)
	node := read.sources.node().key(brokeredKey).key(source).key(brokeredGrantsKey)
	var grants []brokerscope.Grant
	var files []string
	for i, value := range list {
		m, ok := asMap(value)
		if !ok {
			continue
		}
		grant, ok := grantEntry(m)
		if !ok || !inList(defined, grant.Kind) {
			continue
		}
		grants = appendReadableConcreteGrant(grants, grant)
		for _, writer := range node.elem(i).writerList() {
			if writer.file != nil && writer.file.contained && writer.file.rel != "" {
				files = appendUniqueStrings(files, writer.file.rel)
			}
		}
	}
	return grants, files
}

func readableUserAllows(user *jsonx.OrderedMap, source, key, capability string) bool {
	if capability == "" {
		return false
	}
	allowValue, _ := user.Get("allow")
	allow, ok := asMap(allowValue)
	if !ok {
		return false
	}
	sourceValue, _ := allow.Get(source)
	table, ok := asMap(sourceValue)
	if !ok {
		return false
	}
	value, _ := table.Get(key)
	values, err := readableStringList(value, "allow."+source+"."+key)
	if err != nil {
		return false
	}
	return inList(values, capability)
}

func readableUserAllowsEither(user *jsonx.OrderedMap, source, capability string) bool {
	return readableUserAllows(user, source, "always", capability) || readableUserAllows(user, source, "on_request", capability)
}

func applyLegacyReadableUserAllowance(user *jsonx.OrderedMap, declarations []ReadableBrokerDeclaration) map[string][]string {
	legacyPath, _, readable, err := resolveUserConfigPath(paths.UserConfigPath())
	if err != nil || readable || legacyPath == "" {
		return nil
	}
	var allow *jsonx.OrderedMap
	origins := map[string][]string{}
	sources := UserScopeSources()
	legacy := UserScopeConfigOrEmpty()
	for _, declaration := range declarations {
		source := declaration.Brokered.Source
		table := LegacyUserAllowance(legacy, declaration)
		if _, has := table.Get("always"); has {
			origins["allow."+source+".always"] = scopeSourceFiles(sources, "brokered", source, brokeredGrantsKey)
		}
		if _, has := table.Get("on_request"); has {
			origins["allow."+source+".on_request"] = scopeSourceFiles(sources, "brokered", source, brokeredGrantKindsKey)
		}
		if len(table.Keys()) == 0 {
			continue
		}
		if allow == nil {
			allow = jsonx.NewOrderedMap()
		}
		allow.Set(source, table)
	}
	if allow != nil {
		user.Set("allow", allow)
	}
	return origins
}

// LegacyUserAllowance is the `allow.<source>` table a legacy user config's `brokered.<source>`
// entry says, through the broker's own declaration (docs/reference/config/user-config.md#what-a-jail-may-do-with-your-logins, appendix A.6): the user
// read grant `{"kind": "read", "repo": "*"}` becomes the source's read capability under `always`,
// and each `grant_kinds` entry the declaration maps becomes its capability under `on_request`, in
// the declaration's order. A kind the declaration does not map is left out; an empty table means
// the entry grants nothing the readable spelling can say.
func LegacyUserAllowance(legacy *jsonx.OrderedMap, declaration ReadableBrokerDeclaration) *jsonx.OrderedMap {
	source := declaration.Brokered.Source
	table := jsonx.NewOrderedMap()
	if containsGrant(userGrantsOf(legacy, source), brokerscope.Grant{Kind: brokerscope.KindRead, Repo: brokerscope.AnyRepo}) && declaration.ReadCapability != "" {
		table.Set("always", []any{declaration.ReadCapability})
	}
	allowedKinds := grantKindsOf(legacy, source)
	var onRequest []any
	for _, kind := range declaration.Brokered.Grants {
		if !inList(allowedKinds, kind) {
			continue
		}
		if capability := declaration.KindCapabilities[kind]; capability != "" && !containsStringAny(onRequest, capability) {
			onRequest = append(onRequest, capability)
		}
	}
	if len(onRequest) > 0 {
		table.Set("on_request", onRequest)
	}
	return table
}

func containsStringAny(values []any, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func readableWorkspaceOrigins(config *jsonx.OrderedMap, sources *Sources) map[string][]string {
	origins := map[string][]string{}
	scopedPolicyOrigins(origins, config, sources)
	readableNamedOrigins(origins, config, sources)
	var raw any
	if config != nil {
		raw, _ = config.Get("requests")
	}
	requests, ok := asMap(raw)
	if !ok {
		return origins
	}
	for _, source := range requests.Keys() {
		values, ok := asMap(readableValue(requests, source))
		if !ok {
			continue
		}
		origins["requests."+source] = scopeSourceFiles(sources, "requests", source)
		for _, key := range values.Keys() {
			path := []string{"requests", source, key}
			origins[strings.Join(path, ".")] = scopeSourceFiles(sources, path...)
		}
	}
	return origins
}

// readableGrantProvenance is where one gate grant came from (docs/design/github-write-scopes.md
// GW-D68): whether the user's own config holds it for every workspace, and the text its gate line
// ends with, the file and the key. A grant the user config holds outright, an
// `allow.<source>.always.<capability>` origin, or one with an `allow.` origin and no request, is
// the user config's. A grant a workspace request asked for is the workspace's even though the user
// config's `allow.<source>.on_request` (or `.always`) ceiling admits it: the ceiling lets the
// workspace ask, and the workspace asked. The label is empty when no file is known.
func readableGrantProvenance(source string, decision ReadableGrantDecision, input ReadableGateInput) (fromUser bool, label string) {
	var userKey, requestKey, brokeredKey, scopedKey string
	var scopedFiles []string
	for _, origin := range decision.Origins {
		if files, ok := scopedCeilingOriginFiles(origin, input.ScopedCeilings); ok {
			if scopedKey == "" {
				scopedKey, scopedFiles = origin, files
			}
			continue
		}
		switch {
		case strings.HasPrefix(origin, "allow."):
			parts := strings.SplitN(origin, ".", 4)
			if len(parts) == 4 || userKey == "" {
				userKey = origin
			}
		case (strings.HasPrefix(origin, "requests.") || strings.HasPrefix(origin, "repos.")) && requestKey == "":
			requestKey = origin
		case strings.HasPrefix(origin, "brokered.") && brokeredKey == "":
			brokeredKey = origin
		}
	}
	fromUser = userKey != "" && (requestKey == "" || len(strings.SplitN(userKey, ".", 4)) == 4)
	located := func(files []string, key, tail string) string {
		if len(files) == 0 {
			return ""
		}
		return termsafe.Visible(strings.Join(files, ", ") + ": " + key + tail)
	}
	switch {
	case fromUser:
		// The table's key, `allow.<source>.always`, as the user file spells it.
		parts := strings.SplitN(userKey, ".", 4)
		key := strings.Join(parts[:min(3, len(parts))], ".")
		var files []string
		for _, capability := range input.ReadCapabilities {
			if capability.Source != source {
				continue
			}
			switch {
			case strings.HasSuffix(key, ".always"):
				files = capability.AlwaysFiles
			case strings.HasSuffix(key, ".on_request"):
				files = capability.OnRequestFiles
			}
		}
		shown := make([]string, len(files))
		for i, f := range files {
			shown[i] = tildePath(f)
		}
		return true, located(shown, key, ", for every workspace")
	case requestKey != "":
		var files []string
		for _, request := range input.Requests {
			if request.Path == requestKey {
				files = request.Files
				break
			}
		}
		if files == nil && strings.HasPrefix(requestKey, "repos.") {
			// A named table's read has no request: its repo line's file is the decision's.
			files = decision.Files
		}
		return false, located(files, requestKey, "")
	case brokeredKey != "":
		return false, located(decision.Files, brokeredKey, "")
	case scopedKey != "":
		// A scoped always grant is the user's, labelled with the table's own file (GW-D64).
		shown := make([]string, len(scopedFiles))
		for i, f := range scopedFiles {
			shown[i] = tildePath(f)
		}
		return true, located(shown, scopedKey, "")
	}
	return false, ""
}

// scopedCeilingOriginFiles reports whether origin is a user scoped ceiling's list key,
// `repos.<name>.allow.<source>.<list>`, and the user file that list is written in.
func scopedCeilingOriginFiles(origin string, ceilings []ReadableScopedCeiling) ([]string, bool) {
	for _, c := range ceilings {
		prefix := "repos." + c.Name + ".allow." + c.Source + "."
		if !strings.HasPrefix(origin, prefix) {
			continue
		}
		switch origin[len(prefix):] {
		case "always":
			return c.AlwaysFiles, true
		case "on_request":
			return c.OnRequestFiles, true
		}
	}
	return nil, false
}

func readableUserOrigins(config *jsonx.OrderedMap, sources *Sources) map[string][]string {
	origins := map[string][]string{}
	scopedPolicyOrigins(origins, config, sources)
	var raw any
	if config != nil {
		raw, _ = config.Get("allow")
	}
	allow, ok := asMap(raw)
	if !ok {
		return origins
	}
	for _, source := range allow.Keys() {
		values, ok := asMap(readableValue(allow, source))
		if !ok {
			continue
		}
		origins["allow."+source] = scopeSourceFiles(sources, "allow", source)
		for _, key := range values.Keys() {
			path := []string{"allow", source, key}
			origins[strings.Join(path, ".")] = scopeSourceFiles(sources, path...)
		}
	}
	readableNamedOrigins(origins, config, sources)
	return origins
}

func scopeSourceFiles(sources *Sources, parts ...string) []string {
	if sources == nil || sources.root == nil {
		return nil
	}
	node := sources.root
	for _, part := range parts {
		node = node.key(part)
		if node == nil {
			return nil
		}
	}
	var files []string
	for _, writer := range node.writerList() {
		if writer.file == nil {
			continue
		}
		name := writer.file.rel
		if name == "" {
			name = writer.file.path
		}
		if !inList(files, name) {
			files = append(files, name)
		}
	}
	return files
}

// scopeProjectionFor builds the independent projection the policy-pending pairing reads; a test
// replaces it to hand the pairing a projection whose order differs from the check's.
var scopeProjectionFor = scopeCheckFromReadableProjection

func scopeCheckFromReadable(workspace string, brokers []ScopeBroker, input ReadableGateInput) *ScopeCheck {
	return scopeCheckFromReadableProjection(workspace, brokers, input, false)
}

func scopeCheckFromReadableProjection(workspace string, brokers []ScopeBroker, input ReadableGateInput, independentProjection bool) *ScopeCheck {
	rec, _, _ := readScopeRecord(ApprovalScopePath(workspace))
	observed := make(map[string]ReadableObservedSource, len(input.ObservedSources))
	for _, source := range input.ObservedSources {
		observed[source.Source] = source
	}
	concrete := make(map[string]ReadableGateSource, len(input.Sources))
	for _, source := range input.Sources {
		concrete[source.Source] = source
	}
	check := &ScopeCheck{ReadableInput: &input}
	for _, broker := range brokers {
		source := ScopeSource{Source: broker.Source, Label: broker.Label, Pack: broker.Pack, RemoteHost: broker.RemoteHost,
			Form: brokerscope.FormFor(broker.RemoteHost)}
		if current, ok := observed[broker.Source]; ok {
			source.Read = current.Read
			if current.EntryKey != "" {
				source.EntryKey = current.EntryKey
			}
			for _, target := range current.Targets {
				if strings.HasPrefix(target.Origin, "requests.") && strings.HasSuffix(target.Origin, ".repos") {
					source.EntryKey = target.Origin
				}
				if strings.HasPrefix(target.Origin, "requests.") && broker.RemoteHost != brokerscope.AnyRemoteHost && target.RemoteHost == broker.RemoteHost {
					source.Entry = appendReadableEntry(source.Entry, EntryRepo{Repo: target.Repository, Files: cloneOrigins(target.Files)})
				}
			}
		}
		if current, ok := concrete[broker.Source]; ok {
			source.Read = current.Read
			if current.EntryKey != "" {
				source.EntryKey = current.EntryKey
			}
			for _, target := range current.Targets {
				if strings.HasPrefix(target.Origin, "brokered.") && source.EntryKey == "" {
					source.EntryKey = brokeredReposPath(broker.Source)
				}
				if strings.HasPrefix(target.Origin, "repos.") && source.EntryKey == "" {
					source.EntryKey = target.Origin + ".repo"
				}
			}
			for _, entry := range current.Entry {
				source.Entry = appendReadableEntry(source.Entry, entry)
			}
			// A requested repository no remote names (RC-D26): on a source for any host it joins the
			// READ scope as the exact URLs a fetch of it spells, and only a github.com repository can,
			// the one forge whose URLs are known here. Any other stays unrepresentable, with the notice.
			var unrepresentable, requestedOnly []ReadableRepository
			for _, target := range current.Targets {
				if broker.RemoteHost == brokerscope.AnyRemoteHost && (strings.HasPrefix(target.Origin, "requests.") || strings.HasPrefix(target.Origin, "repos.")) && !hasMatchingRemoteTarget(current.Targets, target) {
					if urls := brokerscope.RequestedRepoURLs(target.RemoteHost, target.Repository); len(urls) > 0 {
						requestedOnly = append(requestedOnly, target)
						for _, u := range urls {
							source.Entry = appendReadableEntry(source.Entry, EntryRepo{Repo: u, Files: cloneOrigins(target.Files)})
						}
						continue
					}
					unrepresentable = append(unrepresentable, target)
				}
			}
			matchesTarget := func(repo string, targets []ReadableRepository) bool {
				for _, target := range targets {
					if strings.EqualFold(repo, target.RemoteHost+"/"+target.Repository) {
						return true
					}
				}
				return false
			}
			if len(unrepresentable) > 0 {
				for _, target := range unrepresentable {
					note := "readable target " + target.RemoteHost + "/" + target.Repository + " cannot be encoded by this remote-URL scope; add an exact remote with `git remote add` and rerun; no grant was issued"
					if source.Read.Problem == "" {
						source.Read.Problem = note
					} else {
						source.Read.Problem += "; " + note
					}
				}
			}
			// Requested repositories join the read scope only, never a push: every other grant on one
			// is dropped here, however the user's config came to name it. The one exception is a Git
			// line the workspace wrote under that repository's own name (GW-D76, GW-D77): it names
			// the repository, so its grant lands on that identity and on no other.
			namedLine := func(grant brokerscope.Grant) bool {
				for _, decision := range current.Decisions {
					if decision.Grant != grant {
						continue
					}
					for _, origin := range decision.Origins {
						if strings.HasPrefix(origin, "repos.") && strings.Contains(origin, ".requests.") {
							return true
						}
					}
				}
				return false
			}
			source.Grants = append([]brokerscope.Grant(nil), current.Grants...)
			filtered := source.Grants[:0]
			for _, grant := range source.Grants {
				if matchesTarget(grant.Repo, unrepresentable) || (grant.Kind != brokerscope.KindRead && matchesTarget(grant.Repo, requestedOnly) && !namedLine(grant)) {
					continue
				}
				filtered = append(filtered, grant)
			}
			source.Grants = filtered
			for _, decision := range current.Decisions {
				if matchesTarget(decision.Grant.Repo, unrepresentable) ||
					(decision.Grant.Kind != brokerscope.KindRead && matchesTarget(decision.Grant.Repo, requestedOnly) && !namedLine(decision.Grant)) {
					continue
				}
				for _, origin := range decision.Origins {
					if strings.HasPrefix(origin, "requests.") {
						if source.GrantPaths == nil {
							source.GrantPaths = map[string][]string{}
						}
						for _, request := range input.Requests {
							if request.Path == origin && request.Status == ReadableRequestGranted {
								source.GrantPaths[origin] = appendUniqueStrings(source.GrantPaths[origin], request.Files...)
							}
						}
						for _, target := range current.Targets {
							if target.Origin == origin {
								source.GrantPaths[origin] = appendUniqueStrings(source.GrantPaths[origin], target.Files...)
							}
						}
					}
					if strings.HasPrefix(origin, "brokered.") {
						source.GrantFiles = appendUniqueStrings(source.GrantFiles, decision.Files...)
					}
				}
				if note := current.GrantNotes[decision.Grant.String()]; note != "" {
					if source.GrantNotes == nil {
						source.GrantNotes = map[string]string{}
					}
					source.GrantNotes[decision.Grant.String()] = note
				}
				fromUser, label := readableGrantProvenance(broker.Source, decision, input)
				if fromUser && !containsGrant(source.UserGrants, decision.Grant) {
					source.UserGrants = append(source.UserGrants, decision.Grant)
				}
				if label != "" {
					if source.GrantOrigins == nil {
						source.GrantOrigins = map[string]string{}
					}
					if _, seen := source.GrantOrigins[decision.Grant.String()]; !seen {
						source.GrantOrigins[decision.Grant.String()] = label
					}
				}
			}
		}
		if len(input.Differences) > 0 {
			source.Read.Problem = strings.Join(input.Differences, "; ")
		}
		nativeDeclarationScope(&source, broker)
		readFloor := readableReadAllowed(input, broker.Source)
		if !readFloor {
			if independentProjection && source.NativeDeclaration {
				kept := source.Grants[:0]
				for _, grant := range source.Grants {
					if grant.Kind != brokerscope.KindRead {
						kept = append(kept, grant)
					}
				}
				source.Grants = kept
			} else {
				source.Grants = nil
			}
		}
		if !brokerscope.HoldsRead(source.Grants) && !(independentProjection && source.NativeDeclaration) || !source.concrete() {
			// Grants are issued per concrete target here, so a read allowance over no target
			// issues none: whether the read was allowed is read off the input itself. A target
			// dropped as unserializable (Differences) is not a missing remote, and its problem is
			// already said at the gate.
			source.ReadWithoutScope = readableReadAllowed(input, broker.Source) && len(input.Differences) == 0
			source.Read.Remotes = nil
			source.Entry = nil
			source.Grants = nil
			source.GrantFiles = nil
			source.UserGrants = nil
			source.GrantOrigins = nil
			source.GrantNotes = nil
			// A record of a read grant over no repository approved nothing (recordHeldLiveScope):
			// it shows no removal, as the legacy producer's does not (NewScopeCheck).
			source.Dormant = !recordHeldLiveScope(rec, broker.Source)
		} else {
			source.FirstRead = !recordHeldLiveScope(rec, broker.Source)
		}
		check.Sources = append(check.Sources, source)
	}
	return check
}

// readableReadAllowed reports whether the readable input lets source's broker read at all: its
// read capability is in `allow.<source>.always`, or in `on_request` and requested by the
// workspace — ProduceReadableGateInput's own readAllowed, kept per source in ReadCapabilities.
func readableReadAllowed(input ReadableGateInput, source string) bool {
	for _, c := range input.ReadCapabilities {
		if c.Source == source && (c.Always || (c.OnRequest && c.Requested)) {
			return true
		}
	}
	return false
}

func appendUniqueStrings(values []string, additions ...string) []string {
	for _, addition := range additions {
		if addition != "" && !inList(values, addition) {
			values = append(values, addition)
		}
	}
	return values
}

func containsGrant(grants []brokerscope.Grant, want brokerscope.Grant) bool {
	for _, grant := range grants {
		if grant == want {
			return true
		}
	}
	return false
}

package callbroker

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokercore"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// oncePolicy is only the existing store's encoding of BB-D77's one exact
// command/use/15m, never a pack's timed-resource or Add policy.
var oncePolicy = brokerstore.Policy{Window: 15 * time.Minute, MaxWindow: 15 * time.Minute, Uses: 1}

var readSourceGrant = loopholegrant.Read

// approvalLivePolicy is a test seam: the decision leaf ApprovalAuthority's rebuilt handler uses
// where a test gave the live handler one through CLIHandler.livePolicy. A snapshot launch
// resolves its own through the config seam, so production never sets it.
var approvalLivePolicy func() (brokerpolicy.Policy, error)

// ApprovalAuthority is the standalone host yolo approve adapter. A recorded
// request only locates its original launch; the selected declaration, current
// host ceiling, live scope/grant, classifier and canonical bytes are checked anew.
func ApprovalAuthority(q brokerstore.Request) (brokerstore.Policy, error) {
	if q.LaunchID == "" || !brokercore.ValidLifetimeToken(q.LaunchID) || !brokercore.ValidLifetimeToken(q.Start) || !loopholedecl.ValidBrokerSourceName(q.Set) {
		return brokerstore.Policy{}, errors.New("the jail that filed this request is not running, so nothing ran. Run the command again")
	}
	path := paths.BrokerScopeFile(q.Set, q.LaunchID)
	sf, err := brokerscope.ReadFile(path)
	if err != nil || sf.Form != brokerscope.FormCallRoot || sf.CallInput == "" || sf.BrokerStart != q.Start || sf.Source != q.Set {
		return brokerstore.Policy{}, errors.New("yolo could not read this jail's scope, so nothing ran. Restart the jail")
	}
	data, err := readPrivateInput(sf.CallInput)
	if err != nil {
		return brokerstore.Policy{}, err
	}
	var in callbrokerinput.Launch
	if json.Unmarshal(data, &in) != nil || in.ScopeFile != path || in.Source != q.Set || (in.Front != "cli" && in.Front != "http") {
		return brokerstore.Policy{}, errors.New("this jail's pack settings changed while the command was running, so nothing ran. Restart the jail")
	}
	// The immutable input pins the declaration/program, not the current roots:
	// root-only apply replaces the live scope. revalidate checks that scope and
	// its lease under the caller's source transaction before approving anything.
	store := &brokerstore.Store{Dir: paths.BrokerSourceDir(q.Set), Source: q.Set}
	if in.Front == "http" {
		if q.HTTPOriginalDigest == "" {
			return brokerstore.Policy{}, errors.New("yolo lost track of this web request, so nothing was sent. Send the request again")
		}
		h, err := newHTTPHandler(sf.CallInput, sf.Workspace, store, brokeraudit.Open(paths.BrokerAuditLog(), nil))
		if err != nil {
			return brokerstore.Policy{}, err
		}
		h.scopePath, h.bound, h.start = path, sf, q.Start
		h.livePolicy = approvalLivePolicy
		return h.revalidateHTTP(q)
	}
	if q.HTTPOriginalDigest != "" {
		return brokerstore.Policy{}, errors.New("a command-line request cannot carry approval for a web request, so nothing ran. Run the command again")
	}
	h, err := newCLIHandler(sf.CallInput, sf.Workspace, store, brokeraudit.Open(paths.BrokerAuditLog(), nil))
	if err != nil {
		return brokerstore.Policy{}, err
	}
	h.scopePath, h.bound, h.start = path, sf, q.Start
	h.livePolicy = approvalLivePolicy
	return h.revalidate(q)
}

// currentAuthority checks all independently revocable host authority without
// acquiring the approval store lock. Workspace Lua/config is never reloaded:
// scope/grant files are the live gate-approved state, with only the current user
// ceiling and selection re-read from host config.
func (h *CLIHandler) currentAuthority() (brokerscope.File, *jsonx.OrderedMap, error) {
	if h.start == "" || h.scopePath == "" || h.input.ScopeFile != h.scopePath || h.bound.CallInput != h.inputFile {
		return brokerscope.File{}, nil, errors.New("yolo does not know which jail this broker serves, so nothing ran. Restart the jail")
	}
	if err := h.live(); err != nil {
		return brokerscope.File{}, nil, err
	}
	sf, err := brokercore.Live(h.input.Source, h.scopePath, h.bound, h.start)
	if err != nil || sf.Form != brokerscope.FormCallRoot || sf.CallInput != h.inputFile || sf.Source != h.input.Source {
		return brokerscope.File{}, nil, errors.New("this jail's scope changed while the command was running, so nothing ran. Run the command again. If it fails the same way, restart the jail")
	}
	if h.input.Front == "cli" && (sf.CallCLIHash != h.program.sha256 || sf.CallCLIPath != h.program.path) {
		return brokerscope.File{}, nil, errors.New("the host program this pack runs changed while the command was running, so nothing ran. Restart the jail")
	}
	for _, root := range sf.Repos {
		if !loopholedecl.ValidCallBrokerRoot(root) {
			return brokerscope.File{}, nil, errors.New("a project name in this jail's scope is not valid, so nothing ran. This is a bug in the pack: report it to the pack's author")
		}
	}
	user, err := config.UserScopeConfig(true, func(string) {})
	if err != nil {
		return brokerscope.File{}, nil, errors.New("yolo could not read what the human has allowed, so nothing ran. Run yolo check on the host, then run the command again")
	}
	packs, _, _, complete, cleanup := config.UserScopeSelectedPacksWithNotesScoped()
	defer cleanup()
	if !complete {
		return brokerscope.File{}, nil, errors.New("yolo could not read the list of selected packs, so nothing ran. Run yolo check on the host, then run the command again")
	}
	matched := 0
	for _, pack := range packs {
		modules, refusals, warnings, err := packload.ReadableLoopholeModules(pack)
		if err != nil || len(refusals)+len(warnings) != 0 {
			return brokerscope.File{}, nil, errors.New("yolo could not read this pack's settings, so nothing ran. Run yolo check on the host, then run the command again")
		}
		for _, module := range modules {
			if module.Decl == nil || module.Decl.CallBroker == nil || module.Decl.CallBroker.Source != h.input.Source {
				continue
			}
			b := module.Decl.CallBroker
			readDeclared := false
			var readGrant loopholedecl.Grant
			for _, grant := range module.Decl.Grants {
				if grant.Kind == "read" {
					readDeclared = true
					readGrant = grant
				}
			}
			if !readDeclared {
				return brokerscope.File{}, nil, errors.New("the pack declares no read access, so nothing ran. Restart the jail")
			}
			requested := jsonx.NewOrderedMap()
			packRequest := jsonx.NewOrderedMap()
			packRequest.Set("read", true)
			requested.Set(pack.Name, packRequest)
			workspaceRequest := jsonx.NewOrderedMap()
			workspaceRequest.Set("requests", requested)
			plan, planErr := config.ResolveLoopholeGrants(config.LoopholeGrantInput{
				User: user, Workspace: workspaceRequest,
				Declarations: []config.LoopholeGrantDeclaration{{Pack: pack.Name, Loophole: module.Name,
					Access: module.Decl.Access, Grants: []loopholedecl.Grant{readGrant}, CallBroker: b}},
			})
			if planErr != nil || len(plan.Packs) != 1 || len(plan.Packs[0].Kinds) != 1 || plan.Packs[0].Kinds[0].Standing != config.LoopholeKindCandidate {
				return brokerscope.File{}, nil, errors.New("the human no longer allows this pack to read, so nothing ran. Ask the human to run yolo allow on the host")
			}
			if module.Name != h.input.Loophole || pack.Name != h.input.Pack || h.input.DeclarationHash == "" || callbrokerinput.DeclarationHash(b) != h.input.DeclarationHash || b.Front != h.input.Front || b.Program != h.input.Program ||
				!slices.Equal(b.Classifier, h.input.Classifier) || !slices.Equal(b.EnvFromHost, h.input.HostEnvNames) || b.Executor != h.input.Executor || !reflect.DeepEqual(b.Resources, h.input.Resources) || !reflect.DeepEqual(b.Cells, h.input.Cells) || !reflect.DeepEqual(b.Lookups, h.input.Lookups) {
				return brokerscope.File{}, nil, errors.New("the pack's settings changed while the command was running, so nothing ran. Restart the jail")
			}
			if h.input.Front == "http" && (h.input.HTTPBinding == nil || b.HTTP == nil || h.input.HTTPBinding.Pack != pack.Name || h.input.HTTPBinding.Source != b.Source || h.input.HTTPBinding.DeclarationHash != h.input.DeclarationHash || !reflect.DeepEqual(h.input.HTTPBinding.HTTP, *b.HTTP) || !slices.Equal(h.input.HTTPBinding.ReadOverPost, b.ReadOverPost)) {
				return brokerscope.File{}, nil, errors.New("the web address or credential this pack may use changed, so nothing ran. Ask the human to run yolo config apply on the host, then restart the jail")
			}
			matched++
			h.declaration.Store(b)
		}
	}
	if matched != 1 {
		return brokerscope.File{}, nil, errors.New("the pack for this broker is no longer selected, or more than one pack provides it, so nothing ran. Run yolo pack add for the pack, then run the command again")
	}
	// The exact private grant snapshot this launch published is replaced by
	// config apply. Never scan the state directory for another launch's grant.
	if h.input.Version == callbrokerinput.SnapshotLaunchVersion {
		if _, err := h.currentSnapshot(sf); err != nil {
			return brokerscope.File{}, nil, err
		}
	} else {
		if sf.PolicySnapshot != nil {
			return brokerscope.File{}, nil, errors.New("this jail's running broker cannot take over its saved access policy, so nothing ran. Stop this jail and start it again")
		}
		_, grant, err := readSourceGrant(h.input.GrantFile)
		if err != nil || grant == nil || grant.PID != sf.PID || grant.Pack != h.input.Pack ||
			grant.Workspace != sf.Workspace || grant.Container != sf.Container ||
			grant.Kinds["read"].Standing != loopholegrant.Granted {
			return brokerscope.File{}, nil, errors.New("Read access for this pack was withdrawn or cannot be read, so nothing ran. Run yolo request to ask for read access, ask the human to run yolo config apply on the host, then run the command again")
		}
	}
	if h.input.Front == "cli" {
		if err := h.program.unchanged(); err != nil {
			return brokerscope.File{}, nil, err
		}
	}
	return sf, user, nil
}

// policyRefusalError carries an actionable policy refusal from revalidate so
// boundWriteDecided surfaces the real missing/withdrawn cell instead of the
// generic "Ask the human to run yolo check" fallback.
type policyRefusalError struct {
	rule string
	next string
}

func (e policyRefusalError) Error() string { return e.next }

// revalidate runs under the store's transaction, including from yolo approve.
// The classifier sees only the recorded hash, never retained stdin or facts.
// readAdmitted reports whether a read may be served from id: workspace roots or user-derived
// read-only defaults (OQ-AR2). Writes never use this; they stay workspace-only.
func readAdmitted(sf brokerscope.File, id string) bool {
	return slices.Contains(sf.Repos, id) || slices.Contains(sf.DefaultReadOnlyRoots, id)
}

func (h *CLIHandler) revalidate(q brokerstore.Request) (brokerstore.Policy, error) {
	sf, user, err := h.currentAuthority()
	if err != nil {
		return brokerstore.Policy{}, err
	}
	if q.Set != h.input.Source || q.Repo != h.input.Source || q.Start != h.start || q.LaunchID != sf.LaunchID || q.Workspace != sf.Workspace || q.Jail != h.input.FrontJailID || len(q.CallWrites)+len(q.CallReads) == 0 || len(q.Argv) == 0 || len(q.OriginalArgv) == 0 || strings.ContainsAny(q.StdinDigest, "\r\n") {
		return brokerstore.Policy{}, errors.New("this request is not for the jail that is running, so nothing ran. Run the command again")
	}
	classifier := h.classifier
	classifier.Roots = slices.Clone(sf.Repos)
	classifier.DefaultReadOnlyRoots = slices.Clone(sf.DefaultReadOnlyRoots)
	held, heldAt, _ := q.WorkingState()
	answer, err := classifier.ClassifyCLIDigest(snapshotTransactionContext(withWorkingState(q.ExecutionContext(), held, heldAt)), q.OriginalArgv, q.StdinDigest, h.lookupWithClassifier(q.Jail, classifier))
	var readOnly *ReadOnlyDefaultRootError
	if errors.As(err, &readOnly) {
		return brokerstore.Policy{}, readOnly
	}
	if err != nil {
		return brokerstore.Policy{}, err
	}
	if answer.Classification == nil || len(answer.Classification.Operations) == 0 {
		return brokerstore.Policy{}, errors.New("the pack could not tell what this command would change, so nothing ran. Run the command again. If it fails the same way, report it to the pack's author")
	}
	call := *answer.Classification
	h.applyFollows(q.ExecutionContext(), &call, q.Workspace)
	// The route is selected again from the host user config, and its identity must be the
	// one this request was filed under: an edited route or context, or a changed unset
	// rule, is not the answer given (design 7.4). A default-context request names none.
	rc, err := h.routedContextFor(call)
	if err != nil {
		return brokerstore.Policy{}, fmt.Errorf("yolo could not set up where this command runs (%v), so nothing ran. Run the command again", err)
	}
	if rc.digest() != q.ContextDigest || (rc == nil) != (q.ContextName == "") || rc != nil && rc.Name != q.ContextName {
		return brokerstore.Policy{}, errors.New("where this command runs changed after the request was filed, so nothing ran. Run the command again")
	}
	call.contextDigest = rc.digest()
	working, now, _ := q.WorkingState()
	policy, err := h.operationPolicy(len(call.Reads) != 0)
	if err != nil {
		return brokerstore.Policy{}, err
	}
	decided := decideBundle(policy, call, working, q.Workspace, h.input.Source, now)
	if decided.Verdict.Verdict == "refused" {
		return brokerstore.Policy{}, errors.New("the human withdrew approval for one of this command's actions, so nothing ran. Ask the human to run yolo allow and yolo config apply on the host, then run the command again")
	}
	expected := callRequest(h.input.Source, q.Workspace, q.Jail, q.Start, q.LaunchID, call, nil)
	expected.StdinDigest = q.StdinDigest
	expected.OriginalArgv = slices.Clone(q.OriginalArgv)
	expected.ContextName, expected.ContextDigest = q.ContextName, q.ContextDigest
	expected = bundleSubjects(expected, call, decided)
	if expected.Digest != q.Digest || !reflect.DeepEqual(expected.Argv, q.Argv) || !reflect.DeepEqual(expected.OriginalArgv, q.OriginalArgv) || !reflect.DeepEqual(expected.CallWrites, q.CallWrites) || !reflect.DeepEqual(expected.CallReads, q.CallReads) {
		return brokerstore.Policy{}, errors.New("what this command would change is different now from when the request was filed, so nothing ran. Run the command again to file a new request")
	}
	cells, err := h.cellsFromAuthority(sf, user)
	if err != nil {
		return brokerstore.Policy{}, err
	}
	for _, op := range call.Operations {
		// Reads may use a user-derived read-only default; writes stay on workspace roots (OQ-AR2).
		admitted := len(op.Chain) != 0 && slices.Contains(sf.Repos, op.Chain[len(op.Chain)-1].ID)
		if op.Kind == brokerpolicy.Read {
			admitted = len(op.Chain) != 0 && readAdmitted(sf, op.Chain[len(op.Chain)-1].ID)
		}
		if !admitted {
			return brokerstore.Policy{}, errors.New("one part of this command would act outside what this workspace may use, so nothing ran. If it should be allowed, ask the human to run yolo config apply on the host, then run the command again")
		}
	}
	for _, w := range call.Writes {
		if len(w.Candidates) != 0 {
			continue // judged with the lookup that left them, by decideBundle
		}
		table := selectedWriteTable(w, working, q.Workspace, h.input.Source, now)
		frozen, exists := cells[w.Cell].Tables[table]
		current := config.CallBrokerCurrentCeiling(user, h.input.Source, table, w.Cell)
		if !h.policyIsLive() {
			if exists && frozen.Decision != "refuse" && frozen.Request != "false" && frozen.Ceiling == "off" {
				return brokerstore.Policy{}, policyRefusalError{
					rule: fmt.Sprintf("%s.%s is not allowed by host user config", table, w.Cell),
					next: fmt.Sprintf("Ask the human to allow %s.%s for %s on the host (`yolo allow %s on_request %s.%s`), then run `yolo config apply` and relaunch.",
						table, w.Cell, h.input.Source, h.input.Source, table, w.Cell),
				}
			}
			if !exists || frozen.Decision == "refuse" || frozen.Request == "false" ||
				current == "off" || frozen.Ceiling == "always" && current != "always" {
				return brokerstore.Policy{}, policyRefusalError{
					rule: "the human withdrew approval for one of this command's writes",
					next: fmt.Sprintf("the human withdrew approval for one of this command's writes, so nothing ran. Ask the human to run `yolo allow %s on_request %s.%s` and `yolo config apply` on the host, then run the command again.",
						h.input.Source, table, w.Cell),
				}
			}
		}
	}
	return oncePolicy, nil
}

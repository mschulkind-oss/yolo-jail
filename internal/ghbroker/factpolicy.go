package ghbroker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

const (
	// maxFactReads is the hard per-invocation cap on provider fact sends (§4.1).
	// A fifth fact read refuses the call; the cap is never raised.
	maxFactReads = 4

	decideBudget  = 30 * time.Second
	holdBudget    = 30 * time.Second
	executeBudget = 30 * time.Second
)

// holdTimers are the hold's two clocks and phase context factory. Production uses real
// timers; tests inject event-driven channels and phase contexts.
type holdTimers struct {
	Expire  func(d time.Duration) (<-chan time.Time, func())
	Poll    func() (<-chan time.Time, func())
	Context func(parent context.Context, d time.Duration) (context.Context, context.CancelFunc)
}

func (b *Broker) budget(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if b != nil && b.timers.Context != nil {
		return b.timers.Context(parent, d)
	}
	return context.WithTimeout(parent, d)
}

func realHoldTimers() holdTimers {
	return holdTimers{
		Expire: func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTimer(d)
			return t.C, func() { t.Stop() }
		},
		Poll: func() (<-chan time.Time, func()) {
			t := time.NewTicker(10 * time.Millisecond)
			return t.C, t.Stop
		},
	}
}

// factSession is one call-local assessment and provider-fact counter. It is created at the
// start of ServeContext and discarded at return, preventing duplicate fact sends within one
// invocation without creating a reusable authorization cache.
type factSession struct {
	broker          *Broker
	sends           int
	cache           map[string]json.RawMessage
	authorizedReads bool
	loginLoaded     bool
	login           string
	loginErr        error
}

func (b *Broker) newFactSession() *factSession {
	return &factSession{broker: b, cache: map[string]json.RawMessage{}}
}

type factLimitError struct {
	Path  string
	Limit int
}

func (e *factLimitError) Error() string {
	return fmt.Sprintf("fact read limit (%d) reached before %s", e.Limit, e.Path)
}

type factWithheldError struct {
	Repo       string
	Decision   brokerpolicy.Decision
	OpDecision brokerpolicy.OperationDecision
}

func (e *factWithheldError) Error() string {
	if e.Decision == brokerpolicy.Hold {
		return fmt.Sprintf("fact read on %s requires approval", e.Repo)
	}
	return fmt.Sprintf("fact read on %s is refused", e.Repo)
}

func isFactLimitErr(err error) bool {
	var limit *factLimitError
	return errors.As(err, &limit)
}

func isFactWithheldErr(err error) bool {
	var withheld *factWithheldError
	return errors.As(err, &withheld)
}

func repoChain(repo string) []brokerpolicy.Resource {
	if repo == "" {
		return []brokerpolicy.Resource{{Type: "repo", ID: SourceHost + "/*"}}
	}
	return []brokerpolicy.Resource{{Type: "repo", ID: strings.ToLower(SourceHost + "/" + repo)}}
}

func storeRepoChain(repo string) []brokerstore.CallResource {
	if repo == "" {
		return []brokerstore.CallResource{{Type: "repo", ID: SourceHost + "/*"}}
	}
	return []brokerstore.CallResource{{Type: "repo", ID: strings.ToLower(SourceHost + "/" + repo)}}
}

func (b *Broker) scopedMode() bool {
	if b == nil {
		return false
	}
	if b.livePolicy != nil {
		return true
	}
	if b.authority != nil {
		f, err := b.authority.live()
		return err == nil && f.PolicySnapshot != nil
	}
	return false
}

func (b *Broker) liveScopeFile() (brokerscope.File, error) {
	if b.authority != nil {
		return b.authority.live()
	}
	return brokerscope.File{
		Source:    Source,
		Workspace: b.workspace,
		Repos:     b.scope.Repos(),
		Grants:    slices.Clone(b.scope.grants),
	}, nil
}

func (b *Broker) readPolicyForRepo(repo string) (brokerpolicy.Policy, error) {
	if b.livePolicy != nil {
		return b.livePolicy(repo)
	}
	f, err := b.liveScopeFile()
	if err != nil {
		return brokerpolicy.Policy{}, err
	}
	matcher, err := brokerpolicy.NewScopeMatcher("exact", "", nil)
	if err != nil {
		return brokerpolicy.Policy{}, err
	}
	var askVal, ceilVal brokerpolicy.Value
	var askOrigin, ceilOrigin string
	off := false

	if f.PolicySnapshot != nil {
		snap, err := brokerscope.ReadPolicy(f, f.PolicySnapshot.DeclarationHash, f.PolicySnapshot.InputDigest)
		if err != nil {
			return brokerpolicy.Policy{}, err
		}
		askVal, askOrigin = snapshotReadAsk(snap, repo)
		_, missing := scopeOfFile(f).unread(reposForReadCheck(repo))
		if askVal == brokerpolicy.Absent && !missing {
			askVal = brokerpolicy.True
			askOrigin = "approved read grant"
		}
		ceilVal, ceilOrigin, off = userReadCeiling(repo)
	} else {
		_, missing := scopeOfFile(f).unread(reposForReadCheck(repo))
		uCeil, uOrigin, uOff := userReadCeiling(repo)
		off = uOff
		if !missing && !uOff && uCeil != brokerpolicy.Never {
			askVal, askOrigin = brokerpolicy.True, "approved read grant"
			ceilVal, ceilOrigin = brokerpolicy.Always, "approved read grant"
		} else {
			askVal, askOrigin = brokerpolicy.False, "no read grant"
			ceilVal, ceilOrigin = brokerpolicy.Absent, uOrigin
			if uCeil == brokerpolicy.Never {
				ceilVal = brokerpolicy.Never
			}
		}
	}

	var ceilings, asks []brokerpolicy.Rule
	if ceilVal != brokerpolicy.Absent && ceilVal != "" {
		ceilings = append(ceilings, brokerpolicy.Rule{
			Source: Source, Kind: brokerpolicy.Read, Cell: "", Value: ceilVal, Origin: ceilOrigin,
		})
	}
	if askVal != brokerpolicy.Absent && askVal != "" {
		asks = append(asks, brokerpolicy.Rule{
			Source: Source, Kind: brokerpolicy.Read, Cell: "", Value: askVal, Origin: askOrigin,
		})
	}
	return brokerpolicy.NewPolicy(Source, matcher, nil, true, off, ceilings, asks, nil)
}

func reposForReadCheck(repo string) []string {
	if repo == "" {
		return nil
	}
	return []string{repo}
}

func snapshotReadAsk(snap brokerscope.PolicySnapshot, repo string) (brokerpolicy.Value, string) {
	if repo != "" {
		for _, sc := range snap.Asks.Scopes {
			if strings.EqualFold(sc.Resource, SourceHost+"/"+repo) || strings.EqualFold(sc.Resource, repo) {
				var m map[string]any
				if json.Unmarshal(sc.Requests, &m) == nil {
					if raw, ok := m[ReadCapability]; ok {
						if v := parseAskWord(raw); v != brokerpolicy.Absent {
							return v, "repos." + sc.Alias + ".requests." + Source + "." + ReadCapability
						}
					}
				}
			}
		}
	}
	switch snap.Asks.SourceRead {
	case "true":
		return brokerpolicy.True, "requests." + Source + "." + ReadCapability
	case "false":
		return brokerpolicy.False, "requests." + Source + "." + ReadCapability
	case "ask":
		return brokerpolicy.Ask, "requests." + Source + "." + ReadCapability
	default:
		return brokerpolicy.Absent, ""
	}
}

func parseAskWord(raw any) brokerpolicy.Value {
	switch v := raw.(type) {
	case bool:
		if v {
			return brokerpolicy.True
		}
		return brokerpolicy.False
	case string:
		switch v {
		case "true":
			return brokerpolicy.True
		case "false":
			return brokerpolicy.False
		case "ask":
			return brokerpolicy.Ask
		}
	}
	return brokerpolicy.Absent
}

func userReadCeiling(repo string) (brokerpolicy.Value, string, bool) {
	user, _, err := config.UserScopeConfigWithSources(true, func(string) {})
	if err != nil || user == nil {
		return brokerpolicy.Absent, "", false
	}
	off := false
	ceilVal := brokerpolicy.Absent
	ceilOrigin := ""
	if allowRaw, ok := user.Get("allow"); ok {
		if allowMap, ok := allowRaw.(*jsonx.OrderedMap); ok {
			if ghRaw, ok := allowMap.Get(Source); ok {
				if ghMap, ok := ghRaw.(*jsonx.OrderedMap); ok {
					if offRaw, ok := ghMap.Get("off"); ok {
						if b, ok := offRaw.(bool); ok && b {
							off = true
						}
					}
					ceilVal, ceilOrigin = readCeilingFromTable(ghMap, "allow."+Source)
				}
			}
		}
	}
	if repo != "" {
		if reposRaw, ok := user.Get("repos"); ok {
			if reposMap, ok := reposRaw.(*jsonx.OrderedMap); ok {
				bestWild := -1
				for _, name := range reposMap.Keys() {
					tRaw, _ := reposMap.Get(name)
					tMap, ok := tRaw.(*jsonx.OrderedMap)
					if !ok {
						continue
					}
					lineRaw, _ := tMap.Get("repo")
					line, ok := lineRaw.(string)
					if !ok {
						continue
					}
					host, pattern, _ := strings.Cut(line, "/")
					if host != SourceHost || !brokerscope.Admits(pattern, repo) {
						continue
					}
					rAllowRaw, ok := tMap.Get("allow")
					if !ok {
						continue
					}
					rAllowMap, ok := rAllowRaw.(*jsonx.OrderedMap)
					if !ok {
						continue
					}
					rGHRaw, ok := rAllowMap.Get(Source)
					if !ok {
						continue
					}
					rGHMap, ok := rGHRaw.(*jsonx.OrderedMap)
					if !ok {
						continue
					}
					v, orig := readCeilingFromTable(rGHMap, "repos."+name+".allow."+Source)
					if v == brokerpolicy.Absent {
						continue
					}
					wild := strings.Count(pattern, "*")
					if bestWild < 0 || wild < bestWild || (wild == bestWild && v == brokerpolicy.Never) {
						bestWild = wild
						ceilVal = v
						ceilOrigin = orig
					}
				}
			}
		}
	}
	return ceilVal, ceilOrigin, off
}

func readCeilingFromTable(m *jsonx.OrderedMap, path string) (brokerpolicy.Value, string) {
	if m == nil {
		return brokerpolicy.Absent, ""
	}
	if listContainsRead(m, "never") {
		return brokerpolicy.Never, path + ".never"
	}
	if listContainsRead(m, "always") {
		return brokerpolicy.Always, path + ".always"
	}
	if listContainsRead(m, "on_request") {
		return brokerpolicy.OnRequest, path + ".on_request"
	}
	return brokerpolicy.Absent, ""
}

func listContainsRead(m *jsonx.OrderedMap, field string) bool {
	raw, ok := m.Get(field)
	if !ok {
		return false
	}
	items, ok := raw.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		if s, ok := item.(string); ok && s == ReadCapability {
			return true
		}
	}
	return false
}

func (b *Broker) decideRead(ctx context.Context, repo string) (brokerpolicy.Decision, brokerpolicy.OperationDecision, string, time.Time, error) {
	pol, err := b.readPolicyForRepo(repo)
	if err != nil {
		return brokerpolicy.Refuse, brokerpolicy.OperationDecision{}, "", time.Time{}, err
	}
	res := pol.Decide([]brokerpolicy.Operation{{Source: Source, Cell: "", Kind: brokerpolicy.Read, Chain: repoChain(repo)}}, b.workspace, nil)
	opDec := res.Operations[0]
	if res.Decision == brokerpolicy.Hold && b.store != nil {
		_, _, working, now, err := b.store.InspectContext(ctx)
		if err == nil {
			if entry, ok := b.timedReadCoversIn(working, now, repo); ok {
				return brokerpolicy.Run, opDec, entry.ID, entry.Expires, nil
			}
		}
	}
	return res.Decision, opDec, "", time.Time{}, nil
}

func (b *Broker) decideReadWithWorking(repo string, working []brokerstore.WorkingEntry, now time.Time) (brokerpolicy.Decision, brokerpolicy.OperationDecision, string, time.Time, error) {
	pol, err := b.readPolicyForRepo(repo)
	if err != nil {
		return brokerpolicy.Refuse, brokerpolicy.OperationDecision{}, "", time.Time{}, err
	}
	res := pol.Decide([]brokerpolicy.Operation{{Source: Source, Cell: "", Kind: brokerpolicy.Read, Chain: repoChain(repo)}}, b.workspace, nil)
	opDec := res.Operations[0]
	if res.Decision == brokerpolicy.Hold {
		if entry, ok := b.timedReadCoversIn(working, now, repo); ok {
			return brokerpolicy.Run, opDec, entry.ID, entry.Expires, nil
		}
	}
	return res.Decision, opDec, "", time.Time{}, nil
}

func (b *Broker) timedReadCoversIn(working []brokerstore.WorkingEntry, now time.Time, repo string) (brokerstore.WorkingEntry, bool) {
	key, err := brokerstore.OperationResourceKey(brokerstore.RoleRead, brokerstore.CallResourceKey(storeRepoChain(repo)), "")
	if err != nil {
		return brokerstore.WorkingEntry{}, false
	}
	storeRepo := strings.Join(reposForReadCheck(repo), ",")
	for _, e := range working {
		if !e.Timed() || !e.LiveAt(now) || !brokerstore.SameWorkspace(e.Workspace, b.workspace) {
			continue
		}
		if e.Kind == brokerstore.WorkingCallPrefix+"read" && e.Resource == key && (storeRepo == "" || strings.EqualFold(e.Repo, storeRepo)) {
			return e, true
		}
	}
	return brokerstore.WorkingEntry{}, false
}

func (b *Broker) timedWithheldWriteCovers(working []brokerstore.WorkingEntry, now time.Time, repo, cell string) (brokerstore.WorkingEntry, bool) {
	key, err := brokerstore.OperationResourceKey(brokerstore.RoleWithheldWrite, brokerstore.CallResourceKey(storeRepoChain(repo)), "")
	if err != nil {
		return brokerstore.WorkingEntry{}, false
	}
	for _, e := range working {
		if !e.Timed() || !e.LiveAt(now) || !brokerstore.SameWorkspace(e.Workspace, b.workspace) {
			continue
		}
		if e.Kind == brokerstore.WorkingCallPrefix+cell && e.Resource == key && strings.EqualFold(e.Repo, repo) {
			return e, true
		}
	}
	return brokerstore.WorkingEntry{}, false
}

// hostReadRaw executes one `gh <argv...>` call and returns its raw stdout bytes.
func (b *Broker) hostReadRaw(ctx context.Context, argv []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var out bytes.Buffer
	sink := func(p []byte) {
		if out.Len() < 1<<20 {
			out.Write(p)
		}
	}
	var res RunResult
	switch {
	case b.execute != nil:
		res = b.execute(ctx, argv, nil, sink, func([]byte) {})
	case b.runner != nil:
		res = b.runner.RunContext(ctx, argv, nil, sink, func([]byte) {})
	default:
		return nil, errors.New("no host gh")
	}
	if res.Exit != 0 {
		return nil, fmt.Errorf("gh %s exited %d", argv[0], res.Exit)
	}
	return out.Bytes(), nil
}

// factRead is the sole provider fact-read path for ghbroker. It enforces read policy,
// the hard 4-fact cap per invocation, and call-local path deduplication.
func (b *Broker) factRead(ctx context.Context, fs *factSession, repo, path string, into any) error {
	return b.factReadCmd(ctx, fs, repo, path, []string{"api", path}, into)
}

func (b *Broker) factReadCmd(ctx context.Context, fs *factSession, repo, cacheKey string, argv []string, into any) error {
	if fs == nil {
		fs = b.newFactSession()
	}
	if raw, ok := fs.cache[cacheKey]; ok {
		if err := json.Unmarshal(raw, into); err != nil {
			return errors.New("unreadable answer")
		}
		return nil
	}
	if !fs.authorizedReads {
		dec, opDec, _, _, err := b.decideRead(ctx, repo)
		if err != nil {
			return err
		}
		if dec != brokerpolicy.Run {
			return &factWithheldError{Repo: repo, Decision: dec, OpDecision: opDec}
		}
	}
	if fs.sends >= maxFactReads {
		return &factLimitError{Path: cacheKey, Limit: maxFactReads}
	}
	fs.sends++
	raw, err := b.hostReadRaw(ctx, argv)
	if err != nil {
		return err
	}
	fs.cache[cacheKey] = raw
	if err := json.Unmarshal(raw, into); err != nil {
		return errors.New("unreadable answer")
	}
	return nil
}

// boundFactOutcome is the result of applying the §4.1 bound candidate/fact matrix.
type boundFactOutcome string

const (
	boundRefuse         boundFactOutcome = "refuse"
	boundRunNoFact      boundFactOutcome = "run-no-fact"
	boundAskNoFact      boundFactOutcome = "ask-no-fact"
	boundAskWithFact    boundFactOutcome = "ask-with-fact"
	boundReadThenActual boundFactOutcome = "read-then-actual"
)

type boundFactResult struct {
	Outcome    boundFactOutcome
	Keep       []string
	Refused    []string
	RefuseRule string
}

func decideFactBound(factDec brokerpolicy.Decision, factOp brokerpolicy.OperationDecision, candDecs []brokerpolicy.OperationDecision) boundFactResult {
	var keep, refused []string
	allRun := len(candDecs) > 0
	allRefuse := true
	for _, cd := range candDecs {
		if cd.Decision == brokerpolicy.Refuse {
			refused = append(refused, cd.Operation.Cell)
			allRun = false
			continue
		}
		allRefuse = false
		keep = append(keep, cd.Operation.Cell)
		if cd.Decision != brokerpolicy.Run {
			allRun = false
		}
	}
	if allRefuse {
		return boundFactResult{Outcome: boundRefuse, Refused: refused, RefuseRule: "all candidate cells are refused"}
	}
	if allRun {
		if factDec == brokerpolicy.Run {
			return boundFactResult{Outcome: boundReadThenActual, Keep: keep}
		}
		return boundFactResult{Outcome: boundRunNoFact, Keep: keep}
	}
	if len(refused) == 0 {
		if factDec == brokerpolicy.Run {
			return boundFactResult{Outcome: boundReadThenActual, Keep: keep}
		}
		return boundFactResult{Outcome: boundAskNoFact, Keep: keep}
	}
	// Mixed: some refuse, some non-refuse.
	switch factDec {
	case brokerpolicy.Run:
		return boundFactResult{Outcome: boundReadThenActual, Keep: keep, Refused: refused}
	case brokerpolicy.Hold:
		return boundFactResult{Outcome: boundAskWithFact, Keep: keep, Refused: refused}
	default:
		readLine := factOp.Ceiling.Origin
		if readLine == "" {
			readLine = factOp.Ask.Origin
		}
		if readLine == "" {
			readLine = "read"
		}
		return boundFactResult{
			Outcome:    boundRefuse,
			Keep:       keep,
			Refused:    refused,
			RefuseRule: fmt.Sprintf("fact read (%s) is refused and candidate cells (%s) are refused", readLine, strings.Join(refused, ", ")),
		}
	}
}

func (b *Broker) evaluateInjectedCandidates(ctx context.Context, pol brokerpolicy.Policy, repo string, _ []brokerstore.WorkingEntry, _ time.Time) (boundFactResult, bool) {
	writeCells := pol.WriteCellNames()
	if len(writeCells) == 0 {
		return boundFactResult{}, false
	}
	factDec, factOp, _, _, err := b.decideRead(ctx, repo)
	if err != nil {
		return boundFactResult{Outcome: boundRefuse, RefuseRule: err.Error()}, true
	}
	sort.Strings(writeCells)
	ops := make([]brokerpolicy.Operation, len(writeCells))
	for i, name := range writeCells {
		ops[i] = brokerpolicy.Operation{Source: Source, Cell: name, Kind: brokerpolicy.Write, Chain: repoChain(repo)}
	}
	bundle := pol.Decide(ops, b.workspace, nil)
	return decideFactBound(factDec, factOp, bundle.Operations), true
}

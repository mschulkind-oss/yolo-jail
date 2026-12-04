package callbroker

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

// scopedFixture gives the selected-launch fixture a scoped decision leaf: a read
// ask and ceiling, and the same ask and ceiling for the change cell on both of
// its tables. Nothing in a launch publishes scoped asks yet, so livePolicy is the
// seam a test substitutes; everything after it is the production transaction.
func scopedFixture(t *testing.T, readAsk, readCeiling, changeAsk, changeCeiling brokerpolicy.Value) *onceFixture {
	t.Helper()
	f := selectedOnceFixtureWithStanding(t, true)
	policy := scopedLeaf(t, f.h.input.Source, readAsk, readCeiling, changeAsk, changeCeiling)
	f.h.livePolicy = func() (brokerpolicy.Policy, error) { return policy, nil }
	// The public approval path rebuilds its own handler; it takes the same leaf.
	approvalLivePolicy = f.h.livePolicy
	t.Cleanup(func() { approvalLivePolicy = nil })
	f.store.Entries = RequestEntries
	return f
}

// scopedLeaf is the scoped decision leaf the fixtures substitute for the frozen one.
func scopedLeaf(t *testing.T, source string, readAsk, readCeiling, changeAsk, changeCeiling brokerpolicy.Value) brokerpolicy.Policy {
	t.Helper()
	matcher, err := brokerpolicy.NewScopeMatcher("exact", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	cells := []brokerpolicy.Cell{
		{Name: "change", Kind: brokerpolicy.Write, Tables: []string{"working_set", "all"}},
		{Name: "blocked", Kind: brokerpolicy.Write, Tables: []string{"all"}},
	}
	var ceilings, asks []brokerpolicy.Rule
	for _, table := range []string{"working_set", "all"} {
		asks = append(asks, brokerpolicy.Rule{Source: source, Kind: brokerpolicy.Write, Cell: "change", Table: table, Value: changeAsk, Origin: "fixture change ask"})
		ceilings = append(ceilings, brokerpolicy.Rule{Source: source, Kind: brokerpolicy.Write, Cell: "change", Table: table, Value: changeCeiling, Origin: "fixture change ceiling"})
	}
	asks = append(asks, brokerpolicy.Rule{Source: source, Kind: brokerpolicy.Read, Value: readAsk, Origin: "fixture read ask"})
	ceilings = append(ceilings, brokerpolicy.Rule{Source: source, Kind: brokerpolicy.Read, Value: readCeiling, Origin: "fixture read ceiling"})
	policy, err := brokerpolicy.NewPolicy(source, matcher, cells, true, false, ceilings, asks, nil)
	if err != nil {
		t.Fatal(err)
	}
	return policy
}

// mixedClassifier makes the handler's classifier answer every call with one read
// and one write of the same canonical argv, which the fixture host program runs
// as a write. The read is of project readProject.
func mixedClassifier(t *testing.T, f *onceFixture, readProject string) {
	t.Helper()
	answer := fmt.Sprintf(`{"version":"yolo.call-broker-classifier/1","classification":{"argv":["update-pr","1"],"stdin_sha256":"%x","reads":[[{"type":"project","id":%q}]],"writes":[{"cell":"change","chain":[{"type":"pr","id":"#1"},{"type":"project","id":"team:alpha"}],"description":"update test PR"}]}}`, sha256.Sum256(nil), readProject)
	f.h.classifier.Identities = fixtureClassifier(t, "cat >/dev/null; printf '%s' '"+answer+"'").Identities
}

func TestScopedOperationApprovals(t *testing.T) {
	const (
		ask    = brokerpolicy.Ask
		onReq  = brokerpolicy.OnRequest
		always = brokerpolicy.Always
		yes    = brokerpolicy.True
	)
	t.Run("C1", func(t *testing.T) {
		f := scopedFixture(t, ask, onReq, ask, onReq)
		if v, _, err := f.call(t, "ask", "read"); err != nil || v.Verdict != "asks" || f.reads(t) != 0 {
			t.Fatalf("read did not ask: %+v %v reads=%d", v, err, f.reads(t))
		}
		pending := f.pending(t)
		if len(pending) != 1 || len(pending[0].CallReads) != 1 || len(pending[0].CallWrites) != 0 || pending[0].CallReads[0].Chain[0].ID != "team:alpha" {
			t.Fatalf("durable subject: %+v", pending)
		}
		if _, err := f.store.Decide(pending[0].ID, "pending", brokerstore.Decision{}); err != nil {
			t.Fatal(err)
		}
		if v, _, err := f.call(t, "act", "read"); err != nil || v.Verdict != "runs" || f.reads(t) != 1 {
			t.Fatalf("answered read: %+v %v reads=%d", v, err, f.reads(t))
		}
		snap, err := f.store.Snapshot()
		if err != nil || len(snap.Grants) != 1 || snap.Grants[0].Uses != 0 || snap.Grants[0].Issued != 1 {
			t.Fatalf("grant not spent once: %+v %v", snap.Grants, err)
		}
		if v, _, err := f.call(t, "act", "read"); err != nil || v.Verdict != "asks" || f.reads(t) != 1 {
			t.Fatalf("second run did not ask again: %+v %v reads=%d", v, err, f.reads(t))
		}
	})
	t.Run("public approval of a scoped ask", func(t *testing.T) {
		f := scopedFixture(t, ask, onReq, ask, onReq)
		if v, _, err := f.call(t, "ask", "read"); err != nil || v.Verdict != "asks" {
			t.Fatalf("ask: %+v %v", v, err)
		}
		pending := f.pending(t)[0]
		if _, err := ApprovalAuthority(pending); err != nil {
			t.Fatalf("the public approval path cannot revalidate a scoped ask: %v", err)
		}
		approvalLivePolicy = nil
		if _, err := ApprovalAuthority(pending); err == nil {
			t.Fatal("without the scoped leaf the rebuilt handler must not approve this ask: the seam is not reaching the public path")
		}
	})
	t.Run("C2", func(t *testing.T) {
		f := scopedFixture(t, ask, onReq, ask, onReq)
		if v, _, err := f.call(t, "ask", "read"); err != nil || v.Verdict != "asks" {
			t.Fatalf("ask: %+v %v", v, err)
		}
		if _, err := f.store.Decide(f.pending(t)[0].ID, "pending", brokerstore.Decision{}); err != nil {
			t.Fatal(err)
		}
		if v, _, err := f.call(t, "act", "read-beta"); err != nil || v.Verdict != "asks" || f.reads(t) != 0 {
			t.Fatalf("a different read ran on another read's answer: %+v %v reads=%d", v, err, f.reads(t))
		}
		snap, err := f.store.Snapshot()
		if err != nil || snap.Grants[0].Uses != 1 {
			t.Fatalf("a different read spent the answer: %+v %v", snap.Grants, err)
		}
	})
	t.Run("C3", func(t *testing.T) {
		f := scopedFixture(t, ask, onReq, ask, onReq)
		if v, _, err := f.call(t, "ask", "read"); err != nil || v.Verdict != "asks" || !strings.Contains(v.Next, "--for") {
			t.Fatalf("ask: %+v %v", v, err)
		}
		f.store.TimedLimit = ApprovalTimedLimit
		id := f.pending(t)[0].ID
		if _, err := f.store.DecideWorking(id, brokerstore.Decision{For: 30 * time.Minute}); err == nil || !strings.Contains(err.Error(), "15m") {
			t.Fatalf("an implicit read is capped at the shared 15m: %v", err)
		}
		entries, err := f.store.DecideWorking(id, brokerstore.Decision{For: 10 * time.Minute})
		if err != nil || len(entries) != 1 || !entries[0].Timed() || !strings.HasPrefix(entries[0].Kind, brokerstore.WorkingCallPrefix+"read") {
			t.Fatalf("timed read answer: %+v %v", entries, err)
		}
		for i := 0; i < 2; i++ {
			if v, _, err := f.call(t, "act", "read"); err != nil || v.Verdict != "runs" {
				t.Fatalf("run %d under the timed answer: %+v %v", i, v, err)
			}
		}
		if f.reads(t) != 2 || len(f.pending(t)) != 1 {
			t.Fatalf("reads=%d requests=%d", f.reads(t), len(f.pending(t)))
		}
		if v, _, err := f.call(t, "act", "read-beta"); err != nil || v.Verdict != "asks" || f.reads(t) != 2 {
			t.Fatalf("a neighboring chain ran on a timed answer: %+v %v reads=%d", v, err, f.reads(t))
		}
	})
	t.Run("C4", func(t *testing.T) {
		f := scopedFixture(t, ask, onReq, ask, onReq)
		mixedClassifier(t, f, "team:alpha")
		if v, _, err := f.call(t, "ask", "update-pr", "1"); err != nil || v.Verdict != "asks" {
			t.Fatalf("ask: %+v %v", v, err)
		}
		pending := f.pending(t)
		if len(pending) != 1 || len(pending[0].CallReads) != 1 || len(pending[0].CallWrites) != 1 {
			t.Fatalf("one request must name both: %+v", pending)
		}
		unbound := pending[0]
		unbound.CallReads = nil
		if brokerstore.CommandDigest(unbound) == pending[0].Digest {
			t.Fatal("the digest does not bind the read")
		}
		if _, err := f.store.Decide(pending[0].ID, "pending", brokerstore.Decision{}); err != nil {
			t.Fatal(err)
		}
		mixedClassifier(t, f, "team:beta")
		if v, _, err := f.call(t, "act", "update-pr", "1"); err != nil || v.Verdict != "asks" || f.effects(t) != 0 {
			t.Fatalf("a different read ran on this answer: %+v %v effects=%d", v, err, f.effects(t))
		}
		mixedClassifier(t, f, "team:alpha")
		if v, _, err := f.call(t, "act", "update-pr", "1"); err != nil || v.Verdict != "runs" || f.effects(t) != 1 {
			t.Fatalf("one answer for both: %+v %v effects=%d", v, err, f.effects(t))
		}
		snap, err := f.store.Snapshot()
		if err != nil || snap.Grants[0].Uses != 0 || snap.Grants[0].Issued != 1 {
			t.Fatalf("one answer spent more than once: %+v %v", snap.Grants, err)
		}
	})
	t.Run("C5", func(t *testing.T) {
		f := scopedFixture(t, brokerpolicy.False, onReq, ask, onReq)
		mixedClassifier(t, f, "team:alpha")
		v, _, err := f.call(t, "ask", "update-pr", "1")
		if err != nil || v.Verdict != "refused" || len(f.pending(t)) != 0 || f.effects(t) != 0 || f.reads(t) != 0 {
			t.Fatalf("a refused read with an asking write: %+v %v requests=%d", v, err, len(f.pending(t)))
		}
		if !strings.Contains(v.Next, "fixture read ask") {
			t.Fatalf("refusal does not name the governing line: %q", v.Next)
		}
	})
	t.Run("running read is not a subject", func(t *testing.T) {
		f := scopedFixture(t, yes, always, ask, onReq)
		mixedClassifier(t, f, "team:alpha")
		if v, _, err := f.call(t, "ask", "update-pr", "1"); err != nil || v.Verdict != "asks" {
			t.Fatalf("ask: %+v %v", v, err)
		}
		if pending := f.pending(t); len(pending) != 1 || len(pending[0].CallReads) != 0 || len(pending[0].CallWrites) != 1 {
			t.Fatalf("a read that runs under standing authority became a subject: %+v", pending)
		}
	})
}

func TestScopedPredictionHasNoEffects(t *testing.T) {
	t.Run("C8", func(t *testing.T) {
		f := scopedFixture(t, brokerpolicy.Ask, brokerpolicy.OnRequest, brokerpolicy.Ask, brokerpolicy.OnRequest)
		mixedClassifier(t, f, "team:alpha")
		for _, argv := range [][]string{{"update-pr", "1"}} {
			if v, _, err := f.call(t, "evaluate", argv...); err != nil || v.Verdict != "asks" {
				t.Fatalf("evaluate: %+v %v", v, err)
			}
		}
		if v, _, err := f.call(t, "evaluate", "read"); err != nil || v.Verdict != "asks" {
			t.Fatalf("evaluate read: %+v %v", v, err)
		}
		if len(f.pending(t)) != 0 || f.effects(t) != 0 || f.reads(t) != 0 {
			t.Fatalf("a prediction filed or ran: requests=%d effects=%d reads=%d", len(f.pending(t)), f.effects(t), f.reads(t))
		}
		snap, err := f.store.Snapshot()
		if err != nil || len(snap.Grants) != 0 {
			t.Fatalf("a prediction spent: %+v %v", snap.Grants, err)
		}
	})
}

func TestScopedRefusalHasNoAnonymousFallback(t *testing.T) {
	t.Run("G20", func(t *testing.T) {
		f := scopedFixture(t, brokerpolicy.True, brokerpolicy.Never, brokerpolicy.True, brokerpolicy.Always)
		for _, argv := range [][]string{{"read"}, {"update-pr", "1"}} {
			if argv[0] == "update-pr" {
				mixedClassifier(t, f, "team:alpha")
			}
			v, _, err := f.call(t, "act", argv...)
			if err != nil || v.Verdict != "refused" || !strings.Contains(v.Next, "fixture read ceiling") {
				t.Fatalf("%v: a never read was not refused naming its line: %+v %v", argv, v, err)
			}
		}
		if f.reads(t) != 0 || f.effects(t) != 0 || len(f.pending(t)) != 0 {
			t.Fatalf("a refused read sent or filed: reads=%d effects=%d requests=%d", f.reads(t), f.effects(t), len(f.pending(t)))
		}
	})
}

// The implicit read of an unchanged declaration is decided by the same leaf as a typed one.
func TestReadCellCardinality(t *testing.T) {
	t.Run("H26", func(t *testing.T) {
		f := selectedOnceFixtureWithStanding(t, true)
		if v, _, err := f.call(t, "act", "read"); err != nil || v.Verdict != "runs" || f.reads(t) != 1 || len(f.pending(t)) != 0 {
			t.Fatalf("an unchanged launch's read must run unasked: %+v %v reads=%d", v, err, f.reads(t))
		}
	})
	t.Run("H27", func(t *testing.T) {
		f := scopedFixture(t, brokerpolicy.False, brokerpolicy.OnRequest, brokerpolicy.Ask, brokerpolicy.OnRequest)
		v, _, err := f.call(t, "act", "read")
		if err != nil || v.Verdict != "refused" || f.reads(t) != 0 || !strings.Contains(v.Next, "fixture read ask") {
			t.Fatalf("the scoped read line must govern the implicit read: %+v %v", v, err)
		}
	})
	t.Run("H28", func(t *testing.T) {
		f := selectedOnceFixtureForApply(t, true, false, false, false)
		v, _, err := f.call(t, "act", "read")
		if v.Verdict != "refused" || f.reads(t) != 0 {
			t.Fatalf("a read without its grant must refuse: %+v %v", v, err)
		}
	})
}

// declaredScopeTOML is a synthetic declaration whose scope matcher is the declaration's own:
// nesting is "segment" with separator "/" and the given anchors, or absent for exact matching.
func declaredScopeTOML(nesting string, anchors []string) string {
	scope := "roots = \"declared\"\n"
	if nesting != "" {
		quoted := make([]string, len(anchors))
		for i, a := range anchors {
			quoted[i] = fmt.Sprintf("%q", a)
		}
		scope += "nesting = \"segment\"\nseparator = \"/\"\nanchors = [" + strings.Join(quoted, ", ") + "]\n"
	}
	return `name = "tasks"
access = "read fixture tasks"
transport = "loopback-tls"

[[grants]]
kind = "read"
text = "read tasks"

[call_broker]
source = "local-tasks"
front = "cli"
program = "tasks"
classifier = ["{program:classifier}"]
env_from_host = ["SYNTHETIC_HOST_TOKEN"]

[call_broker.scope]
` + scope + `
[[call_broker.resource]]
type = "project"

[[call_broker.resource]]
type = "task"
parent = "project"

[[call_broker.resource]]
type = "pr"
parent = "project"

[[call_broker.cell]]
name = "change"
tables = ["working_set", "all"]

[[call_broker.cell]]
name = "put_objects"
tables = ["working_set", "all"]

[[call_broker.cell]]
name = "blocked"
tables = ["all"]

[[call_broker.lookup]]
name = "task-project"
cli = ["lookup", "{id}"]
`
}

// snapshotScopeFixture is the production path end to end: a /3 launch input with no frozen
// authority, a scoped/1 policy snapshot in the scope file naming roots, the host user config
// reread on every call for scope rows, and the declaration's own scope matcher. livePolicy is
// never set.
func snapshotScopeFixture(t *testing.T, nesting string, anchors, roots []string, requests string) (*onceFixture, brokerscope.PolicySnapshot) {
	t.Helper()
	onceFixtureTOML = declaredScopeTOML(nesting, anchors)
	t.Cleanup(func() { onceFixtureTOML = "" })
	f, p := legacySnapshotReaderFixture(t)
	if f.h.livePolicy != nil {
		t.Fatal("a snapshot-backed fixture must not use livePolicy")
	}
	p.Sequence++
	p.Model, p.Roots = "scoped/1", roots
	p.Asks.Requests = json.RawMessage(requests)
	installFixtureSnapshot(t, f, p)
	f.h.classifier.Roots = roots
	f.store.Entries = RequestEntries
	return f, p
}

// scopedUser rewrites the user config's scope rows and source allowance, which the handler rereads.
func scopedUser(t *testing.T, f *onceFixture, allow string, scopes ...string) {
	t.Helper()
	base := string(mustRead(t, f.userPath))
	if i := strings.Index(base, "\n[scopes."); i >= 0 {
		base = base[:i+1]
	}
	if allow != "" {
		base = strings.Replace(base, "[allow.local-tasks]\non_request = [\"all.change\"]\n", "[allow.local-tasks]\n"+allow+"\n", 1)
	}
	for i, s := range scopes {
		base += fmt.Sprintf("[scopes.s%d]\nsource = \"local-tasks\"\n%s\n", i, s)
	}
	if err := os.WriteFile(f.userPath, []byte(base), 0600); err != nil {
		t.Fatal(err)
	}
}

// classifyRead answers every call with one read of key, as a chain under root: the root is the
// chain's last element, which core admits only if the snapshot names it.
func classifyRead(t *testing.T, f *onceFixture, root, key string) {
	t.Helper()
	chain := fmt.Sprintf(`[{"type":"task","id":%q},{"type":"project","id":%q}]`, key, root)
	if key == root {
		chain = fmt.Sprintf(`[{"type":"project","id":%q}]`, root)
	}
	answer := fmt.Sprintf(`{"version":"yolo.call-broker-classifier/1","classification":{"argv":["read"],"stdin_sha256":"%x","reads":[%s]}}`, sha256.Sum256(nil), chain)
	f.h.classifier.Identities = fixtureClassifier(t, "cat >/dev/null; printf '%s' '"+answer+"'").Identities
}

// classifyWrite answers every call with one write of the cell on a PR under root.
func classifyWrite(t *testing.T, f *onceFixture, root, cell string) {
	t.Helper()
	answer := fmt.Sprintf(`{"version":"yolo.call-broker-classifier/1","classification":{"argv":["update-pr","1"],"stdin_sha256":"%x","writes":[{"cell":%q,"chain":[{"type":"pr","id":"#1"},{"type":"project","id":%q}],"description":"update test PR"}]}}`, sha256.Sum256(nil), cell, root)
	f.h.classifier.Identities = fixtureClassifier(t, "cat >/dev/null; printf '%s' '"+answer+"'").Identities
}

// scopeRow is one user-config scope: its resource and the words of its allow table.
type scopeRow struct{ resource, allow string }

// writeScopes rewrites the user config's scope rows, numbered s0, s1, ... in the order given.
func writeScopes(t *testing.T, f *onceFixture, allow string, rows ...scopeRow) {
	t.Helper()
	var bodies []string
	for i, r := range rows {
		bodies = append(bodies, fmt.Sprintf("resource = %q\n[scopes.s%d.allow]\n%s", r.resource, i, r.allow))
	}
	scopedUser(t, f, allow, bodies...)
}

// readOutcome runs the classified read and checks whether it ran, and that a refusal sent and
// filed nothing and names the governing line.
func readOutcome(t *testing.T, f *onceFixture, wantRuns bool, root, key, refusalNames string) {
	t.Helper()
	classifyRead(t, f, root, key)
	before := f.reads(t)
	v, _, err := f.call(t, "act", "read")
	ran := err == nil && v.Verdict == "runs" && f.reads(t) == before+1
	if ran != wantRuns {
		t.Fatalf("%s under %s: runs=%t want %t: %+v %v", key, root, ran, wantRuns, v, err)
	}
	if !wantRuns && (f.reads(t) != before || len(f.pending(t)) != 0 || f.effects(t) != 0 || !strings.Contains(v.Next+fmt.Sprint(err), refusalNames)) {
		t.Fatalf("%s under %s: refusal must send and file nothing and name %q: %+v %v", key, root, refusalNames, v, err)
	}
}

const noScopedWrites = `{"all":{"change":false,"put_objects":false,"blocked":false},"working_set":{"change":false,"put_objects":false}}`

// TestScopedBrokerMatching drives the matching rows through the snapshot-backed handler: a /3
// launch input, a scoped/1 snapshot in the scope file, scope rows reread from user config, and
// the declaration's own scope matcher. The pure matcher half is in internal/brokerpolicy.
func TestScopedBrokerMatching(t *testing.T) {
	awsAnchors := []string{"s3://", "ce://"}
	never, always := `never = ["read"]`, `always = ["read"]`
	t.Run("H1", func(t *testing.T) {
		f, _ := snapshotScopeFixture(t, "segment", awsAnchors, []string{"s3://a"}, noScopedWrites)
		writeScopes(t, f, "", scopeRow{"s3://a/team/", never}, scopeRow{"s3://a/team-other/", always})
		readOutcome(t, f, false, "s3://a", "s3://a/team/x", "s0")
		// The sibling prefix is not contained by the first scope, so only its own line applies.
		writeScopes(t, f, "", scopeRow{"s3://a/team/", always}, scopeRow{"s3://a/team-other/", never})
		readOutcome(t, f, true, "s3://a", "s3://a/team/x", "")
		readOutcome(t, f, false, "s3://a", "s3://a/team-other/x", "s1")
	})
	t.Run("H2", func(t *testing.T) {
		f, _ := snapshotScopeFixture(t, "segment", awsAnchors, []string{"s3://bucket2"}, noScopedWrites)
		writeScopes(t, f, "", scopeRow{"s3://b", never}, scopeRow{"s3://bucket2", always})
		readOutcome(t, f, true, "s3://bucket2", "s3://bucket2/k", "")
		writeScopes(t, f, "", scopeRow{"s3://b", always}, scopeRow{"s3://bucket2", never})
		readOutcome(t, f, false, "s3://bucket2", "s3://bucket2/k", "s1")
	})
	t.Run("H3", func(t *testing.T) {
		f, _ := snapshotScopeFixture(t, "segment", awsAnchors, []string{"s3://b"}, noScopedWrites)
		lines := []string{"s3://", "s3://b", "s3://b/", "s3://b/reports/"}
		// Each remaining line, narrowest first, governs: it alone says never, the rest say always.
		for governing := len(lines) - 1; governing >= 0; governing-- {
			var rows []scopeRow
			for i, resource := range lines[:governing+1] {
				word := always
				if i == governing {
					word = never
				}
				rows = append(rows, scopeRow{resource, word})
			}
			writeScopes(t, f, "", rows...)
			readOutcome(t, f, false, "s3://b", "s3://b/reports/x", fmt.Sprintf("s%d", governing))
		}
	})
	t.Run("H4", func(t *testing.T) {
		f, _ := snapshotScopeFixture(t, "segment", awsAnchors, []string{"ce://host-login"}, noScopedWrites)
		writeScopes(t, f, "", scopeRow{"ce://host-login/get-tags", never}, scopeRow{"ce://host-login", always})
		readOutcome(t, f, false, "ce://host-login", "ce://host-login/get-tags", "s0")
		for _, query := range []string{"get-cost", "get-usage", "get-forecast"} {
			readOutcome(t, f, true, "ce://host-login", "ce://host-login/"+query, "")
		}
	})
	t.Run("H5", func(t *testing.T) {
		f, _ := snapshotScopeFixture(t, "segment", awsAnchors, []string{"s3://b/reports/"}, noScopedWrites)
		writeScopes(t, f, "", scopeRow{"s3://", always})
		readOutcome(t, f, true, "s3://b/reports/", "s3://b/reports/x", "")
		// A key outside the root has no admitted root: admission refuses it before any scope is asked.
		classifyRead(t, f, "s3://b", "s3://b/other/x")
		before := f.reads(t)
		if v, _, err := f.call(t, "act", "read"); err == nil || v.Verdict == "runs" || f.reads(t) != before {
			t.Fatalf("an unadmitted read ran or was not refused: %+v %v", v, err)
		}
	})
	t.Run("H8", func(t *testing.T) {
		f, _ := snapshotScopeFixture(t, "", nil, []string{"x/a", "x/a/b"}, noScopedWrites)
		writeScopes(t, f, "", scopeRow{"x/a", never})
		// With no nesting the scope does not reach the root x/a/b; it applies only to a chain naming x/a.
		readOutcome(t, f, true, "x/a/b", "x/a/b", "")
		readOutcome(t, f, false, "x/a", "x/a", "s0")
	})
	t.Run("H12", func(t *testing.T) {
		f, _ := snapshotScopeFixture(t, "segment", []string{"gh/"}, []string{"gh/acme/app"}, noScopedWrites)
		// Bytes, not case: gh/Acme/app names no root, so it is inert beside root gh/acme/app.
		writeScopes(t, f, "", scopeRow{"gh/Acme/app", never})
		readOutcome(t, f, true, "gh/acme/app", "gh/acme/app", "")
		writeScopes(t, f, "", scopeRow{"gh/acme/app", never})
		readOutcome(t, f, false, "gh/acme/app", "gh/acme/app", "s0")
	})
}

// TestNeverException is A2d: at one scope, `never = ["all"]` with `always = ["all.put_objects"]`
// leaves the put to run and refuses every other write there, through the snapshot-backed handler.
func TestNeverException(t *testing.T) {
	t.Run("A2d", func(t *testing.T) {
		const requests = `{"all":{"change":true,"put_objects":true,"blocked":false},"working_set":{"change":true,"put_objects":true}}`
		f, _ := snapshotScopeFixture(t, "segment", []string{"s3://"}, []string{"s3://b"}, requests)
		writeScopes(t, f, "", scopeRow{"s3://b", "never = [\"all\"]\nalways = [\"all.put_objects\"]"})
		classifyWrite(t, f, "s3://b", "put_objects")
		if v, _, err := f.call(t, "act", "update-pr", "1"); err != nil || v.Verdict != "runs" || f.effects(t) != 1 {
			t.Fatalf("the excepted put did not run: %+v %v effects=%d", v, err, f.effects(t))
		}
		classifyWrite(t, f, "s3://b", "change")
		v, _, err := f.call(t, "act", "update-pr", "1")
		if err != nil || v.Verdict != "refused" || f.effects(t) != 1 || len(f.pending(t)) != 0 {
			t.Fatalf("another write at the scope was not refused: %+v %v effects=%d", v, err, f.effects(t))
		}
	})
}

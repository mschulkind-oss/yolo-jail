package callbroker

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

const (
	extractionVersion = "yolo.call-broker-classifier/2"
	legacyVersion     = "yolo.call-broker-classifier/1"
)

func emptySHA() string { return fmt.Sprintf("%x", sha256.Sum256(nil)) }

// joinedFixture is a selected launch whose `change` cell runs unasked, declaring a
// joins_working_set rule for it, and whose classifier answers extraction with joined.
func joinedFixture(t *testing.T, join loopholedecl.CallBrokerJoin, joined string) *onceFixture {
	t.Helper()
	f := scopedFixture(t, brokerpolicy.True, brokerpolicy.Always, brokerpolicy.True, brokerpolicy.Always)
	classification := fmt.Sprintf(`{"version":%q,"classification":{"argv":["update-pr","1"],"stdin_sha256":%q,"writes":[{"cell":"change","chain":[{"type":"pr","id":"#1"},{"type":"project","id":"team:alpha"}],"description":"update test PR"}]}}`, legacyVersion, emptySHA())
	script := "in=$(cat)\ncase \"$in\" in *'\"execution\"'*) printf '%s' '" + joined + "';; *) printf '%s' '" + classification + "';; esac"
	f.h.classifier.Identities = fixtureClassifier(t, script).Identities
	f.h.classifier.Joins = []loopholedecl.CallBrokerJoin{join}
	f.h.input.Joins = []loopholedecl.CallBrokerJoin{join}
	return f
}

func joinedAnswer(cell, typ, id string) string {
	return fmt.Sprintf(`{"version":%q,"joined":[{"cell":%q,"chain":[{"type":%q,"id":%q},{"type":"project","id":"team:alpha"}]}]}`, extractionVersion, cell, typ, id)
}

func auditReasons(t *testing.T, f *onceFixture, event string) []string {
	t.Helper()
	var out []string
	for _, e := range readPackAuditEvents(t, filepath.Join(f.home, "audit.jsonl")) {
		if e.Event == event {
			out = append(out, e.Reason)
		}
	}
	return out
}

// TestCallBrokerCreationExtractionAddsWorkingSetEntry pins the creation join: an allowed act that
// exited 0 asks the classifier for the created resource and records it as a lasting working-set
// entry, evaluate and ask record nothing, and an extraction the declaration rejects records
// nothing, audits, and still returns the executed result.
func TestCallBrokerCreationExtractionAddsWorkingSetEntry(t *testing.T) {
	f := joinedFixture(t, loopholedecl.CallBrokerJoin{Cell: "change", Resource: "pr"}, joinedAnswer("change", "pr", "#7"))
	for _, op := range []string{"evaluate", "ask"} {
		if v, _, err := f.call(t, op, "update-pr", "1"); err != nil || v.Verdict != "runs" {
			t.Fatalf("%s: %+v %v", op, v, err)
		}
	}
	if entries, err := f.store.Working(); err != nil || len(entries) != 0 || f.effects(t) != 0 {
		t.Fatalf("evaluate/ask joined or ran: %+v %v effects=%d", entries, err, f.effects(t))
	}
	v, result, err := f.call(t, "act", "update-pr", "1")
	if err != nil || v.Verdict != "runs" || result.ExitCode != 0 || f.effects(t) != 1 {
		t.Fatalf("act: %+v %+v %v effects=%d", v, result, err, f.effects(t))
	}
	entries, err := f.store.Working()
	if err != nil || len(entries) != 1 {
		t.Fatalf("working set after creation: %+v %v", entries, err)
	}
	e := entries[0]
	if e.Kind != brokerstore.WorkingResourcePrefix+"pr" || e.Resource != "#7" || e.Repo != f.h.input.Source || e.By != "cell:change" ||
		!brokerstore.SameWorkspace(e.Workspace, f.h.workspace) || e.Timed() || !e.Live() {
		t.Fatalf("joined entry: %+v", e)
	}
	if got := auditReasons(t, f, "working-set-joined"); len(got) != 1 {
		t.Fatalf("working-set-joined audits: %v", got)
	}
	// The entry is a member for the write's leaf, so the next write on it selects working_set.
	write := Write{Cell: "change", Chain: []Resource{{Type: "pr", ID: "#7"}, {Type: "project", ID: "team:alpha"}}}
	if got := selectedWriteTable(write, entries, f.h.workspace, f.h.input.Source, time.Now()); got != "working_set" {
		t.Fatalf("table for a created resource = %q", got)
	}
	write.Chain[0].ID = "#8"
	if got := selectedWriteTable(write, entries, f.h.workspace, f.h.input.Source, time.Now()); got != "all" {
		t.Fatalf("table for another resource = %q", got)
	}

	for name, answer := range map[string]string{
		"unexecuted cell": joinedAnswer("other", "pr", "#9"),
		"pinned type":     joinedAnswer("change", "task", "t9"),
		"outside scope":   strings.Replace(joinedAnswer("change", "pr", "#9"), "team:alpha\"}]}]", "team:gamma\"}]}]", 1),
		"not joined":      fmt.Sprintf(`{"version":%q,"refused":{"class":"x","reason":"no","next_step":"none"}}`, extractionVersion),
	} {
		t.Run(name, func(t *testing.T) {
			f := joinedFixture(t, loopholedecl.CallBrokerJoin{Cell: "change", Resource: "pr"}, answer)
			v, result, err := f.call(t, "act", "update-pr", "1")
			if err != nil || v.Verdict != "runs" || result.ExitCode != 0 || f.effects(t) != 1 {
				t.Fatalf("a failed extraction changed the executed result: %+v %+v %v", v, result, err)
			}
			if entries, err := f.store.Working(); err != nil || len(entries) != 0 {
				t.Fatalf("a rejected extraction recorded %+v %v", entries, err)
			}
			if got := auditReasons(t, f, "working-set-extract-failed"); len(got) != 1 {
				t.Fatalf("working-set-extract-failed audits: %v", got)
			}
		})
	}

	t.Run("no rule for the cell", func(t *testing.T) {
		f := joinedFixture(t, loopholedecl.CallBrokerJoin{Cell: "blocked"}, joinedAnswer("change", "pr", "#9"))
		if v, _, err := f.call(t, "act", "update-pr", "1"); err != nil || v.Verdict != "runs" {
			t.Fatalf("act: %+v %v", v, err)
		}
		if entries, _ := f.store.Working(); len(entries) != 0 || len(auditReasons(t, f, "working-set-extract-failed")) != 0 {
			t.Fatalf("extraction ran for a cell with no rule: %+v", entries)
		}
	})
}

// TestCallBrokerFollowsReadsOnlyFollowedWorkingSetNeverGrants pins the cross-source follow: a
// write whose classifier fact names a resource in the followed source's workspace working set
// selects working_set live, the followed store's grants/ is never read (a corrupt record there
// changes nothing), nothing is copied into this source's store, and a follow is evaluated only
// after a lookup succeeded.
func TestCallBrokerFollowsReadsOnlyFollowedWorkingSetNeverGrants(t *testing.T) {
	f := scopedFixture(t, brokerpolicy.True, brokerpolicy.Always, brokerpolicy.True, brokerpolicy.Always)
	// working_set runs unasked; all asks.
	matcher, err := brokerpolicy.NewScopeMatcher("exact", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	cells := []brokerpolicy.Cell{{Name: "change", Kind: brokerpolicy.Write, Tables: []string{"working_set", "all"}}, {Name: "blocked", Kind: brokerpolicy.Write, Tables: []string{"all"}}}
	src := f.h.input.Source
	asks := []brokerpolicy.Rule{
		{Source: src, Kind: brokerpolicy.Write, Cell: "change", Table: "working_set", Value: brokerpolicy.True, Origin: "ws ask"},
		{Source: src, Kind: brokerpolicy.Write, Cell: "change", Table: "all", Value: brokerpolicy.Ask, Origin: "all ask"},
		{Source: src, Kind: brokerpolicy.Read, Value: brokerpolicy.True, Origin: "read ask"}}
	ceilings := []brokerpolicy.Rule{
		{Source: src, Kind: brokerpolicy.Write, Cell: "change", Table: "working_set", Value: brokerpolicy.Always, Origin: "ws ceiling"},
		{Source: src, Kind: brokerpolicy.Write, Cell: "change", Table: "all", Value: brokerpolicy.OnRequest, Origin: "all ceiling"},
		{Source: src, Kind: brokerpolicy.Read, Value: brokerpolicy.Always, Origin: "read ceiling"}}
	policy, err := brokerpolicy.NewPolicy(src, matcher, cells, true, false, ceilings, asks, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.h.livePolicy = func() (brokerpolicy.Policy, error) { return policy, nil }
	join := loopholedecl.CallBrokerJoin{FollowSource: "git", FollowFact: "branch"}
	f.h.classifier.Joins = []loopholedecl.CallBrokerJoin{join}
	f.h.input.Joins = []loopholedecl.CallBrokerJoin{join}

	write := func(branch string) string {
		return fmt.Sprintf(`{"version":%q,"classification":{"argv":["update-pr","1"],"stdin_sha256":%q,"writes":[{"cell":"change","chain":[{"type":"pr","id":"#1"},{"type":"project","id":"team:alpha"}],"description":"update test PR","facts":{"branch":%q}}]}}`, legacyVersion, emptySHA(), branch)
	}
	lookup := fmt.Sprintf(`{"version":%q,"classification":{"argv":["lookup","a1"],"stdin_sha256":%q,"reads":[[{"type":"project","id":"team:alpha"}]]}}`, legacyVersion, emptySHA())
	asksLookup := fmt.Sprintf(`{"version":%q,"lookups":[{"name":"task-project","arguments":["a1"]}]}`, legacyVersion)
	withLookup := "in=$(cat)\ncase \"$in\" in *'\"argv\":[\"lookup\"'*) printf '%s' '" + lookup + "';; *'\"facts\"'*) printf '%s' '" + write("refs/heads/agent/x") + "';; *) printf '%s' '" + asksLookup + "';; esac"
	noLookup := "cat >/dev/null; printf '%s' '" + write("refs/heads/agent/x") + "'"
	other := "in=$(cat)\ncase \"$in\" in *'\"argv\":[\"lookup\"'*) printf '%s' '" + lookup + "';; *'\"facts\"'*) printf '%s' '" + write("refs/heads/other") + "';; *) printf '%s' '" + asksLookup + "';; esac"

	// The followed source: a branch of this workspace in its working set, and a corrupt
	// grants/ record that any read of its grants would trip over.
	followRoot := filepath.Join(f.home, "followed")
	followed := &brokerstore.Store{Dir: filepath.Join(followRoot, "git"), Source: "git"}
	if _, _, err := followed.AddWorking(brokerstore.WorkingEntry{Workspace: f.h.workspace, Repo: "github.com/o/r", Kind: brokerstore.WorkingBranch, Resource: "refs/heads/agent/x", By: "create-branch"}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(followed.Dir, "grants"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(followed.Dir, "grants", "corrupt.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.h.followRoot = followRoot

	f.h.classifier.Identities = fixtureClassifier(t, withLookup).Identities
	for _, op := range []string{"evaluate", "ask"} {
		if v, _, err := f.call(t, op, "update-pr", "1"); err != nil || v.Verdict != "runs" {
			t.Fatalf("%s with a followed branch: %+v %v", op, v, err)
		}
	}
	if v, _, err := f.call(t, "act", "update-pr", "1"); err != nil || v.Verdict != "runs" || f.effects(t) != 1 {
		t.Fatalf("act with a followed branch: %+v %v effects=%d", v, err, f.effects(t))
	}
	if entries, err := f.store.Working(); err != nil || len(entries) != 0 {
		t.Fatalf("a follow copied entries into this source's store: %+v %v", entries, err)
	}

	f.h.classifier.Identities = fixtureClassifier(t, other).Identities
	if v, _, err := f.call(t, "evaluate", "update-pr", "1"); err != nil || v.Verdict != "asks" {
		t.Fatalf("a branch the followed source does not hold: %+v %v", v, err)
	}
	f.h.classifier.Identities = fixtureClassifier(t, noLookup).Identities
	if v, _, err := f.call(t, "evaluate", "update-pr", "1"); err != nil || v.Verdict != "asks" {
		t.Fatalf("a follow was evaluated without a successful lookup: %+v %v", v, err)
	}
	f.h.classifier.Identities = fixtureClassifier(t, withLookup).Identities
	// The followed source's entry is read live: ending it ends the follow on the next call.
	// (The followed store's own transaction reads grants/, so the corrupt record is moved
	// aside for this one revoke and put back.)
	grants := filepath.Join(followed.Dir, "grants")
	if err := os.Rename(grants, grants+".aside"); err != nil {
		t.Fatal(err)
	}
	if _, err := followed.EndWorkingResource(f.h.workspace, "github.com/o/r", "refs/heads/agent/x", brokerstore.EndRevoked, brokerstore.WorkingBranch); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(grants); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(grants+".aside", grants); err != nil {
		t.Fatal(err)
	}
	if v, _, err := f.call(t, "evaluate", "update-pr", "1"); err != nil || v.Verdict != "asks" {
		t.Fatalf("a revoked followed branch still followed: %+v %v", v, err)
	}
}

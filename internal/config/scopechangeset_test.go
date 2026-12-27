package config

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// csSource is one repository broker with the given remotes read and entry rows.
func csSource(remotes []brokerscope.Remote, entry ...EntryRepo) ScopeSource {
	return ScopeSource{Source: "github", Label: "github-broker", RemoteHost: "github.com",
		Read: brokerscope.Read{GitConfig: "/w/.git/config", Remotes: remotes}, Entry: entry,
		EntryKey: brokeredReposPath("github")}
}

func csCompare(s ScopeSource, old scopeRecord, oldSources sourcesRecord) scopeOutcome {
	return compareScope(&ScopeCheck{Sources: []ScopeSource{s}}, old, oldSources)
}

func onlyBroker(t *testing.T, out scopeOutcome) BrokerScopeChange {
	t.Helper()
	if out.changeSet == nil || len(out.changeSet.Brokers) != 1 {
		t.Fatalf("want one changed broker, got %+v", out.changeSet)
	}
	return out.changeSet.Brokers[0]
}

// TestScopeChangeSetFirstApprovalAddsEveryRepository: a first read against no record is an
// added repository per remote, and the summary names only the non-zero clauses.
func TestScopeChangeSetFirstApprovalAddsEveryRepository(t *testing.T) {
	out := csCompare(csSource([]brokerscope.Remote{origin}), scopeRecord{}, sourcesRecord{})
	b := onlyBroker(t, out)
	if !b.FirstApproval || len(b.Added) != 1 || b.Added[0].Target != "o/r" {
		t.Fatalf("first approval = %+v", b)
	}
	if got := FormatScopeSummaryCounts(out.changeSet); !reflect.DeepEqual(got, []string{"github-broker: 1 repository added"}) {
		t.Fatalf("summary = %q", got)
	}
	for _, line := range FormatScopeSummaryCounts(out.changeSet) {
		if strings.Contains(line, "0 ") || strings.Contains(line, "removed") {
			t.Fatalf("zero or absent clause leaked into %q", line)
		}
	}
}

// TestScopeChangeSetRemovedRepositoryKeepsItsRecordedOrigin: a repository the record held and the
// read no longer does is Removed, and names where it was approved from.
func TestScopeChangeSetRemovedRepositoryKeepsItsRecordedOrigin(t *testing.T) {
	old := scopeRecord{"github": {"o/gone"}}
	srcs := sourcesRecord{"github": {"o/gone": {remoteSourceKey("origin")}}}
	out := csCompare(csSource([]brokerscope.Remote{origin}), old, srcs)
	b := onlyBroker(t, out)
	if len(b.Removed) != 1 || b.Removed[0].Target != "o/gone" {
		t.Fatalf("removed = %+v", b.Removed)
	}
	if got := FormatScopeChangeSet(out.changeSet, ScopeFormatOptions{}); !hasLineContaining(texts(got), `was from git remote "origin"`) {
		t.Fatalf("removed line lacks its recorded origin: %v", texts(got))
	}
}

// TestScopeChangeSetMovedWhenSourcesChange: a repository kept under a different origin is Moved,
// with its previous origin, and it is not counted as added or removed.
func TestScopeChangeSetMovedWhenSourcesChange(t *testing.T) {
	old := scopeRecord{"github": {"o/r"}}
	srcs := sourcesRecord{"github": {"o/r": {fileSourceKey("yolo-jail.jsonc")}}}
	out := csCompare(csSource([]brokerscope.Remote{origin}), old, srcs)
	b := onlyBroker(t, out)
	if len(b.Moved) != 1 || len(b.Added) != 0 || len(b.Removed) != 0 {
		t.Fatalf("moved = %+v added=%+v removed=%+v", b.Moved, b.Added, b.Removed)
	}
	if b.Moved[0].PreviousOrigins == nil {
		t.Fatalf("moved repository lost its previous origin")
	}
}

// TestScopeChangeSetUnchangedIsCountedNotListed: a kept repository is never listed as added or
// moved; a changed broker reports it as one compact unchanged count beside its real changes.
func TestScopeChangeSetUnchangedIsCountedNotListed(t *testing.T) {
	old := scopeRecord{"github": {"o/r", "o/gone"}}
	srcs := sourcesRecord{"github": {"o/r": {remoteSourceKey("origin")}, "o/gone": {remoteSourceKey("origin")}}}
	out := csCompare(csSource([]brokerscope.Remote{origin}), old, srcs)
	b := onlyBroker(t, out)
	if len(b.Unchanged) != 1 || len(b.Added) != 0 || len(b.Moved) != 0 || len(b.Removed) != 1 {
		t.Fatalf("unchanged=%+v added=%+v moved=%+v removed=%+v", b.Unchanged, b.Added, b.Moved, b.Removed)
	}
	if got := unchangedLine(b); got != "Unchanged: 1 repository already approved (run `yolo check` to inspect)." {
		t.Fatalf("unchanged line = %q", got)
	}
}

// TestScopeChangeSetCallBrokerRootIsAResourceBroker: a broker whose scope is a root reads as a
// broker scope, not a repository scope, and NonRepoScope agrees.
func TestScopeChangeSetCallBrokerRootIsAResourceBroker(t *testing.T) {
	s := csSource(nil)
	s.Source, s.Label, s.ScopeKind, s.Pack = "aws", "aws-broker", "call-broker", "aws"
	s.Entry = []EntryRepo{{Repo: "s3://demo-bucket/team/", Files: []string{"yolo-jail.jsonc"}}}
	out := csCompare(s, scopeRecord{}, sourcesRecord{})
	if !out.changeSet.NonRepoScope() {
		t.Fatalf("a call-broker root change is not a broker scope: %+v", out.changeSet)
	}
	if got := onlyBroker(t, out).ResourceKind; got != resourceKindResources {
		t.Fatalf("resource kind = %q", got)
	}
}

// TestScopeChangeSetMixedBrokersNameTheirBrokerScope: a repository broker and a root broker that
// both change make the whole change a broker scope.
func TestScopeChangeSetMixedBrokersNameTheirBrokerScope(t *testing.T) {
	repo := csSource([]brokerscope.Remote{origin})
	root := csSource(nil)
	root.Source, root.Label, root.ScopeKind = "aws", "aws-broker", "call-broker"
	root.Entry = []EntryRepo{{Repo: "s3://demo-bucket/team/", Files: []string{"yolo-jail.jsonc"}}}
	out := compareScope(&ScopeCheck{Sources: []ScopeSource{repo, root}}, scopeRecord{}, sourcesRecord{})
	if len(out.changeSet.Brokers) != 2 || !out.changeSet.NonRepoScope() {
		t.Fatalf("mixed change set = %+v", out.changeSet)
	}
}

// TestScopeChangeSetEscapesHostileText: a repository, a file name and a label an agent could
// shape reach the formatted lines with every control and bidi character escaped, never raw.
func TestScopeChangeSetEscapesHostileText(t *testing.T) {
	hostile := "evil\x1b[2J\u202e"
	s := csSource(nil, EntryRepo{Repo: hostile, Files: []string{"ev\x1b]52;c;x\x07il.jsonc"}})
	s.Label = "gh\x1b[31m"
	out := csCompare(s, scopeRecord{}, sourcesRecord{})
	for _, l := range FormatScopeChangeSet(out.changeSet, ScopeFormatOptions{}) {
		if strings.ContainsAny(l.Text, "\x1b\x07\u202e") {
			t.Fatalf("raw control or bidi in formatted line %q", l.Text)
		}
	}
	joined := strings.Join(texts(FormatScopeChangeSet(out.changeSet, ScopeFormatOptions{})), "\n")
	if !strings.Contains(joined, `\x1b`) || !strings.Contains(joined, `\u202e`) {
		t.Fatalf("hostile text was not escaped visibly: %q", joined)
	}
}

// TestScopeChangeSetNegativeAssertions: no zero clause, no empty provenance, no stray "read from"
// for an unchanged set, and an empty set formats to nothing at all.
func TestScopeChangeSetNegativeAssertions(t *testing.T) {
	if FormatScopeChangeSet(nil, ScopeFormatOptions{}) != nil || FormatScopeSummaryCounts(&ScopeChangeSet{}) != nil {
		t.Fatalf("an empty change set formatted something")
	}
	out := csCompare(csSource([]brokerscope.Remote{origin}), scopeRecord{}, sourcesRecord{})
	for _, l := range append(texts(FormatScopeChangeSet(out.changeSet, ScopeFormatOptions{})), FormatScopeSummaryCounts(out.changeSet)...) {
		for _, bad := range []string{"0 added", "0 removed", "from )", "was: )", "()"} {
			if strings.Contains(l, bad) {
				t.Fatalf("line %q contains %q", l, bad)
			}
		}
	}
}

// TestScopeChangeSetFooterTenseFollowsRecording: the prompt says what approving will write, the
// recorded footer says what was written.
func TestScopeChangeSetFooterTenseFollowsRecording(t *testing.T) {
	out := csCompare(csSource([]brokerscope.Remote{origin}), scopeRecord{}, sourcesRecord{})
	prompt := FormatScopeChangeSet(out.changeSet, ScopeFormatOptions{})
	recorded := FormatScopeChangeSet(out.changeSet, ScopeFormatOptions{Recorded: true})
	if !strings.HasPrefix(prompt[len(prompt)-1].Text, "Approving records") || !strings.HasPrefix(recorded[len(recorded)-1].Text, "Recording") {
		t.Fatalf("footer tense: prompt=%q recorded=%q", prompt[len(prompt)-1].Text, recorded[len(recorded)-1].Text)
	}
}

// TestScopeChangeSetDoesNotChangeLegacyBlock: the typed set is additive; the legacy block and
// counts compareScope produced before it are still set for the same change.
func TestScopeChangeSetDoesNotChangeLegacyBlock(t *testing.T) {
	out := csCompare(csSource([]brokerscope.Remote{origin}), scopeRecord{}, sourcesRecord{})
	if len(out.block) == 0 || len(out.counts) == 0 {
		t.Fatalf("legacy block/counts were dropped: block=%v counts=%v", out.block, out.counts)
	}
}

// TestApprovedDefaultRootsEndToEndNoPromptNoScopeWrite: an AR-D4 default root is approved with no
// prompt and writes neither .scope.json nor .scope-sources.json.
func TestApprovedDefaultRootsEndToEndNoPromptNoScopeWrite(t *testing.T) {
	input, _ := scopedPolicyFixture(t, `packs = ["aws"]
[scopes.public]
source = "aws"
resource = "s3://demo-bucket/team/"
[scopes.public.allow]
always = ["read"]
`, ``)
	var declaration *loopholedecl.CallBroker
	for _, d := range input.Declarations {
		if d.CallBroker != nil && d.CallBroker.Source == "aws" {
			declaration = d.CallBroker
		}
	}
	selected := []ReadablePackDeclaration{{Pack: "aws", Loophole: "aws", CallBroker: declaration}}
	scopes, err := GateReadableScopes("", &WorkspaceRead{Config: input.Workspace}, selected,
		[]ReadableBrokerDeclaration{readableCallBrokerDeclaration("aws", "aws", declaration, nil)})
	if err != nil {
		t.Fatal(err)
	}
	check := WithCallBrokerDeclarations(nil, "", []SelectedCallBrokerScope{{Source: "aws", Label: "aws", Pack: "aws", Declaration: declaration}}, &WorkspaceRead{Config: input.Workspace}, scopes)
	ws := t.TempDir()
	p := &failPrompter{t: t}
	ok, _, err := ApproveConfigAndScope(ws, decode(t, `{}`), check, true, false, p)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if p.called {
		t.Fatal("a default root prompted")
	}
	for _, path := range []string{ApprovalScopePath(ws), ApprovalScopeSourcesPath(ws)} {
		if _, err := os.Stat(path); err == nil {
			t.Fatalf("default root wrote %s", path)
		}
	}
	if got := check.ApprovedDefaultRootDetails()["aws"]; len(got) != 1 {
		t.Fatalf("default root did not reach the approved handoff: %+v", got)
	}
}

func hasLineContaining(lines []string, sub string) bool {
	for _, l := range lines {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

func texts(lines []ScopeDisplayLine) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.Text
	}
	return out
}

// TestScopeChangeSetRemovedWithoutRecordedSourceSaysPreviouslyApproved: a removal with no
// .scope-sources.json entry falls back to "previously approved", never an empty provenance label.
func TestScopeChangeSetRemovedWithoutRecordedSourceSaysPreviouslyApproved(t *testing.T) {
	out := csCompare(csSource([]brokerscope.Remote{origin}), scopeRecord{"github": {"o/gone"}}, sourcesRecord{})
	got := texts(FormatScopeChangeSet(out.changeSet, ScopeFormatOptions{}))
	if !hasLineContaining(got, "was previously approved") || hasLineContaining(got, "was: )") {
		t.Fatalf("removed provenance = %q", got)
	}
}

// TestScopeChangeSetClearingTheLastEntryFootersClears: when the approved broker's last entry goes,
// the footer says approving clears the saved scope rather than records it.
func TestScopeChangeSetClearingTheLastEntryFootersClears(t *testing.T) {
	out := csCompare(csSource(nil), scopeRecord{"github": {"o/gone"}}, sourcesRecord{})
	b := onlyBroker(t, out)
	if !b.ClearsRecord {
		t.Fatalf("want ClearsRecord, got %+v", b)
	}
	lines := texts(FormatScopeChangeSet(out.changeSet, ScopeFormatOptions{}))
	if !hasLineContaining(lines, "Approving clears this workspace's saved broker scope") {
		t.Fatalf("footer = %q", lines)
	}
}

// TestScopeSummaryCountsPluralAndNonZero: plural nouns once more than one, and only non-zero clauses.
func TestScopeSummaryCountsPluralAndNonZero(t *testing.T) {
	out := csCompare(csSource([]brokerscope.Remote{origin}), scopeRecord{}, sourcesRecord{})
	out.changeSet.Brokers[0].Added = append(out.changeSet.Brokers[0].Added, ResourceDelta{Target: "o/two"})
	got := FormatScopeSummaryCounts(out.changeSet)
	if !reflect.DeepEqual(got, []string{"github-broker: 2 repositories added"}) {
		t.Fatalf("summary = %q", got)
	}
}

// csGrantRecord is a record holding the given grants under the source's grants key, as a prior
// approval would have written them.
func csGrantRecord(s ScopeSource, grants ...brokerscope.Grant) scopeRecord {
	return scopeRecord{grantsRecordKey(s.Source): grantStrings(grants)}
}

// TestScopeChangeSetGrantAddedAndKept: a grant the record did not hold is an added grant with
// its plain-English summary; a grant the record held stays unchanged, typed as such.
func TestScopeChangeSetGrantAddedAndKept(t *testing.T) {
	kept := brokerscope.Grant{Kind: brokerscope.KindRead, Repo: "github.com/example/notes"}
	added := brokerscope.Grant{Kind: brokerscope.KindRuns, Repo: "github.com/example/tools", Workflow: "lint.yml"}
	s := csSource(nil)
	s.Grants = []brokerscope.Grant{kept, added}
	b := onlyBroker(t, csCompare(s, csGrantRecord(s, kept), sourcesRecord{}))
	if len(b.AddedGrants) != 1 || b.AddedGrants[0].Canonical != added.String() {
		t.Fatalf("added grants = %+v", b.AddedGrants)
	}
	if b.AddedGrants[0].Summary == "" || b.AddedGrants[0].Summary == added.String() {
		t.Fatalf("added grant has no plain-English summary: %q", b.AddedGrants[0].Summary)
	}
	if len(b.UnchangedGrants) != 1 || b.UnchangedGrants[0].Canonical != kept.String() {
		t.Fatalf("unchanged grants = %+v", b.UnchangedGrants)
	}
	if len(b.RemovedGrants) != 0 {
		t.Fatalf("removed grants = %+v, want none", b.RemovedGrants)
	}
}

// TestScopeChangeSetGrantRemoved: a grant the record held and the source no longer has is a
// removed grant, carrying the recorded spelling.
func TestScopeChangeSetGrantRemoved(t *testing.T) {
	kept := brokerscope.Grant{Kind: brokerscope.KindRead, Repo: "github.com/example/notes"}
	dropped := brokerscope.Grant{Kind: brokerscope.KindRuns, Repo: "github.com/example/tools", Workflow: "lint.yml"}
	s := csSource(nil)
	s.Grants = []brokerscope.Grant{kept}
	b := onlyBroker(t, csCompare(s, csGrantRecord(s, kept, dropped), sourcesRecord{}))
	if len(b.RemovedGrants) != 1 || b.RemovedGrants[0].Canonical != dropped.String() {
		t.Fatalf("removed grants = %+v", b.RemovedGrants)
	}
	if len(b.AddedGrants) != 0 {
		t.Fatalf("added grants = %+v, want none", b.AddedGrants)
	}
}

// TestScopeChangeSetCustomDeclarationChange: a changed custom declaration is typed as a custom
// broker, with the lines it added and removed.
func TestScopeChangeSetCustomDeclarationChange(t *testing.T) {
	s := csSource([]brokerscope.Remote{origin})
	s.Disclosure = []string{"reads the new thing"}
	old := scopeRecord{selectedDeclarationRecordKey(s): []string{"reads the old thing"}}
	b := onlyBroker(t, csCompare(s, old, sourcesRecord{}))
	if b.Declaration.Kind != DeclCustomBroker {
		t.Fatalf("declaration kind = %v, want DeclCustomBroker", b.Declaration.Kind)
	}
	if !reflect.DeepEqual(b.Declaration.Added, []string{"reads the new thing"}) ||
		!reflect.DeepEqual(b.Declaration.Removed, []string{"reads the old thing"}) {
		t.Fatalf("declaration added=%v removed=%v", b.Declaration.Added, b.Declaration.Removed)
	}
}

// TestScopeChangeSetUnchangedDeclarationIsNone: a declaration the record already holds is not a
// change, and the broker carries no declaration change.
func TestScopeChangeSetUnchangedDeclarationIsNone(t *testing.T) {
	s := csSource(nil)
	s.Disclosure = []string{"reads the thing"}
	s.Grants = []brokerscope.Grant{{Kind: brokerscope.KindRead, Repo: "github.com/example/notes"}}
	old := csGrantRecord(s, s.Grants...)
	old[selectedDeclarationRecordKey(s)] = []string{"reads the thing"}
	out := csCompare(s, old, sourcesRecord{})
	if out.changeSet == nil || len(out.changeSet.Brokers) != 0 {
		t.Fatalf("an unchanged declaration and grant set changed a broker: %+v", out.changeSet)
	}
}

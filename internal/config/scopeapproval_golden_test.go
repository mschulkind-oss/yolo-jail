package config

import (
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// updateScopeGolden rewrites the checked-in scope approval snapshots. Run it only after reading
// the new output: the golden files are the reviewed rendering, not whatever the code prints.
var updateScopeGolden = flag.Bool("update-scope-golden", false, "rewrite internal/config/testdata/scope_approval/*.golden")

// goldenOrigin shorthands keep the fixtures readable.
func gitOrigin() ScopeOrigin { return OriginGitRemote{Name: "origin", GitConfig: ".git/config"} }
func wsOrigin(key string) ScopeOrigin {
	return OriginWorkspaceFile{File: ".yolo/config.toml", Key: key}
}
func userOrigin(key string, every bool) ScopeOrigin {
	return OriginUserConfig{File: "~/.config/yolo-jail/config.toml", Key: key, EveryWorkspace: every}
}

// scopeTransition is one golden case: a typed change set and the footer tense it is rendered in.
type scopeTransition struct {
	name string
	cs   *ScopeChangeSet
	opts ScopeFormatOptions
}

func scopeTransitions() []scopeTransition {
	githubRepos := func(b BrokerScopeChange) BrokerScopeChange {
		b.Source, b.Label, b.Pack, b.Shipped, b.ResourceKind = "github", "github-broker", "github", true, resourceKindRepositories
		return b
	}
	return []scopeTransition{
		{name: "initial_grant", cs: &ScopeChangeSet{Brokers: []BrokerScopeChange{githubRepos(BrokerScopeChange{
			FirstApproval: true,
			Added:         []ResourceDelta{{Target: "acme/infra", Origins: []ScopeOrigin{gitOrigin()}}},
			AddedGrants:   []GrantDelta{{Summary: "push branch main on github.com/acme/infra", Origin: wsOrigin("[scopes.github]")}},
		})}}},
		{name: "widening_repo_wildcard_gb_d25", cs: &ScopeChangeSet{Brokers: []BrokerScopeChange{githubRepos(BrokerScopeChange{
			Added: []ResourceDelta{
				{Target: "acme/tools", Origins: []ScopeOrigin{gitOrigin()}, CoveredByGrants: []string{"acme/*"}},
				{Target: "acme/*", Origins: []ScopeOrigin{wsOrigin("[repos]")}, WildcardNote: " (every repository under acme)"},
			},
			Unchanged: []ResourceDelta{{Target: "acme/infra"}},
		})}}},
		{name: "grant_only_widening_compact_unchanged", cs: &ScopeChangeSet{Brokers: []BrokerScopeChange{githubRepos(BrokerScopeChange{
			AddedGrants:     []GrantDelta{{Summary: "write branch feature on github.com/acme/infra", Origin: wsOrigin("[scopes.github]")}},
			Unchanged:       []ResourceDelta{{Target: "acme/infra"}, {Target: "acme/web"}, {Target: "acme/api"}, {Target: "acme/docs"}, {Target: "acme/ops"}, {Target: "acme/www"}},
			UnchangedGrants: []GrantDelta{{Summary: "push branch main on github.com/acme/infra"}, {Summary: "push branch main on github.com/acme/web"}, {Summary: "push branch main on github.com/acme/api"}, {Summary: "push branch main on github.com/acme/docs"}},
		})}}},
		{name: "narrowing_partial", cs: &ScopeChangeSet{Brokers: []BrokerScopeChange{githubRepos(BrokerScopeChange{
			Removed:       []ResourceDelta{{Target: "acme/old", PreviousOrigins: []ScopeOrigin{wsOrigin("[repos]")}}},
			Unchanged:     []ResourceDelta{{Target: "acme/infra"}},
			RemovedGrants: []GrantDelta{{Summary: "push branch main on github.com/acme/old"}},
		})}}},
		{name: "narrowing_removes_last_call_root_clears_record", cs: &ScopeChangeSet{Brokers: []BrokerScopeChange{{
			Source: "aws", Label: "aws-broker", Pack: "aws", Shipped: true, ResourceKind: resourceKindResources,
			ClearsRecord: true,
			Removed:      []ResourceDelta{{Target: "s3://logs-bucket/", PreviousOrigins: []ScopeOrigin{wsOrigin("[call_roots]")}}},
		}}}},
		{name: "source_change_remote_to_file", cs: &ScopeChangeSet{Brokers: []BrokerScopeChange{githubRepos(BrokerScopeChange{
			Moved: []ResourceDelta{{Target: "acme/infra", Origins: []ScopeOrigin{wsOrigin("[repos]")}, PreviousOrigins: []ScopeOrigin{gitOrigin()}}},
		})}}},
		{name: "source_change_added_remote", cs: &ScopeChangeSet{Brokers: []BrokerScopeChange{githubRepos(BrokerScopeChange{
			Added: []ResourceDelta{{Target: "acme/fork", Origins: []ScopeOrigin{OriginGitRemote{Name: "upstream"}}}},
		})}}},
		{name: "source_change_missing_scope_sources", cs: &ScopeChangeSet{Brokers: []BrokerScopeChange{githubRepos(BrokerScopeChange{
			Moved: []ResourceDelta{{Target: "acme/infra", Origins: []ScopeOrigin{gitOrigin()}, PreviousOrigins: nil}},
		})}}},
		{name: "held_write_policy_upgrade", cs: &ScopeChangeSet{Brokers: []BrokerScopeChange{githubRepos(BrokerScopeChange{
			PolicyUpgradeWrites: []string{"write branch main on github.com/acme/infra (held until approved)"},
		})}}},
		{name: "declaration_change_shipped_call", cs: &ScopeChangeSet{Brokers: []BrokerScopeChange{{
			Source: "aws", Label: "aws-broker", Pack: "aws", Shipped: true, ResourceKind: resourceKindResources,
			Declaration: DeclarationChange{Kind: DeclShippedCallBroker, Summary: []string{"Runs AWS CLI calls on the approved roots (read-only by default)."}},
		}}}},
		{name: "declaration_change_shipped_native", cs: &ScopeChangeSet{Brokers: []BrokerScopeChange{githubRepos(BrokerScopeChange{
			Declaration: DeclarationChange{Kind: DeclShippedNativeBroker,
				Added:   []string{"read capability: fetch"},
				Removed: []string{"read capability: clone"}},
		})}}},
		{name: "declaration_change_custom_call_broker", cs: &ScopeChangeSet{Brokers: []BrokerScopeChange{{
			Source: "acme-tool", Label: "acme-tool-broker", Pack: "", ResourceKind: resourceKindResources,
			Declaration: DeclarationChange{Kind: DeclCustomBroker,
				Added:   []string{"executor: /usr/local/bin/acme-tool"},
				Removed: []string{"executor: /usr/bin/acme-tool-old"}},
		}}}},
		{name: "multi_broker_github_git_aws", cs: &ScopeChangeSet{Brokers: []BrokerScopeChange{
			githubRepos(BrokerScopeChange{Added: []ResourceDelta{{Target: "acme/infra", Origins: []ScopeOrigin{gitOrigin()}}}}),
			{Source: "git", Label: "git-broker", Pack: "git", Shipped: true, ResourceKind: resourceKindRepositories,
				AddedGrants: []GrantDelta{{Summary: "fetch from git.example.com/team/app", Origin: userOrigin("[scopes.git]", true)}}},
			{Source: "aws", Label: "aws-broker", Pack: "aws", Shipped: true, ResourceKind: resourceKindResources,
				Removed: []ResourceDelta{{Target: "s3://old/", PreviousOrigins: []ScopeOrigin{wsOrigin("[call_roots]")}}}},
		}}},
		{name: "workspace_root_with_ar_d4_defaults", opts: ScopeFormatOptions{Recorded: true}, cs: &ScopeChangeSet{Brokers: []BrokerScopeChange{{
			Source: "aws", Label: "aws-broker", Pack: "aws", Shipped: true, ResourceKind: resourceKindResources,
			HasActiveUserDefaults: true,
			Added:                 []ResourceDelta{{Target: "s3://team-data/", Origins: []ScopeOrigin{wsOrigin("[call_roots]")}}},
			Unchanged:             []ResourceDelta{{Target: "s3://defaults-bucket/", Origins: []ScopeOrigin{userOrigin("[scopes.aws]", false)}}},
		}}}},
	}
}

// renderScopePlain is the exact plain text a surface prints for a change set: the lines in order,
// tags dropped, one per line, with the trailing newline.
func renderScopePlain(cs *ScopeChangeSet, opts ScopeFormatOptions) string {
	var b strings.Builder
	for _, l := range FormatScopeChangeSet(cs, opts) {
		b.WriteString(l.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

// scopeInvariantViolations lists every negative invariant (c3) the rendered text breaks: provenance
// that reads empty, zero-count clauses, and raw internal declaration plumbing. Empty means clean.
func scopeInvariantViolations(out string) []string {
	var v []string
	for _, f := range []string{"read from :", "from :", "0 added", "0 removed", "0 now read from a different place",
		"declaration_sha256=", "http declaration_sha256=", "classifier_argv_json=", "front=", "executor="} {
		if strings.Contains(out, f) {
			v = append(v, "contains "+strconv.Quote(f))
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasSuffix(strings.TrimRight(line, " "), "was:") {
			v = append(v, "empty provenance colon in "+strconv.Quote(line))
		}
	}
	return v
}

// assertScopeNegativeInvariants is the shared guard every transition output must pass.
func assertScopeNegativeInvariants(t *testing.T, name, out string) {
	t.Helper()
	for _, msg := range scopeInvariantViolations(out) {
		t.Errorf("%s: %s\n%s", name, msg, out)
	}
}

func TestScopeApprovalGoldenPlainOutput(t *testing.T) {
	dir := filepath.Join("testdata", "scope_approval")
	for _, tr := range scopeTransitions() {
		t.Run(tr.name, func(t *testing.T) {
			out := renderScopePlain(tr.cs, tr.opts)
			assertScopeNegativeInvariants(t, tr.name, out)
			path := filepath.Join(dir, tr.name+".golden")
			if *updateScopeGolden {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("missing golden %s (run with -update-scope-golden): %v", path, err)
			}
			if string(want) != out {
				t.Errorf("%s drifted.\n--- want\n%s\n--- got\n%s", path, want, out)
			}
		})
	}
}

// TestScopeApprovalNegativeInvariantsCatchRegressions pins the guard itself: each bad shape it names
// must be reported, and clean output must pass, so a green golden run means something.
func TestScopeApprovalNegativeInvariantsCatchRegressions(t *testing.T) {
	bad := []string{
		"  Moved: from :\n", "        was: \n", "Repos: 0 added, 1 removed", "Repos: 0 now read from a different place",
		"declaration_sha256=abc", "http declaration_sha256=abc", "classifier_argv_json=[]", "front=x",
		"executor=/bin/x", "read from :",
	}
	for _, s := range bad {
		if len(scopeInvariantViolations(s)) == 0 {
			t.Errorf("guard missed bad output %q", s)
		}
	}
	clean := "  Added:\n    + acme/infra\n        from git remote \"origin\" (.git/config)\n  Changed:\n        was: sources not recorded before\n"
	if v := scopeInvariantViolations(clean); len(v) != 0 {
		t.Errorf("guard rejected clean output: %v", v)
	}
}

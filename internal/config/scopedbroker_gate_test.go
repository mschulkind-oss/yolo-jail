package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

func scopedBrokerGateFixture(t *testing.T, roots bool) (string, *WorkspaceRead, *loopholedecl.CallBroker) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	body := ""
	if roots {
		body = "[call_roots]\nlocal-tasks = [\"team:alpha\"]\n"
	}
	write(t, filepath.Join(workspace, "yolo-jail.toml"), body)
	read, err := ReadWorkspaceForGate(workspace)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := loopholedecl.Decode([]byte(`{"name":"tasks-loop","transport":"loopback-tls","call_broker":{"source":"local-tasks","front":"cli","program":"fixture-task","classifier":["yolo","internal","call-broker-classify","circleci"],"scope":{"roots":"declared"},"resource":[{"type":"project"}],"cell":[{"name":"update","tables":["all"]}]}}`), "/selected/task-pack/loopholes/tasks-loop")
	if err != nil {
		t.Fatal(err)
	}
	return workspace, read, manifest.CallBroker
}

func scopedBrokerGateCheck(workspace string, read *WorkspaceRead, declaration *loopholedecl.CallBroker) *ScopeCheck {
	return WithCallBrokerDeclarations(nil, workspace, []SelectedCallBrokerScope{{Source: "local-tasks", Label: "tasks-loop", Pack: "task-pack", Declaration: declaration}}, read)
}

func TestScopedBrokerGateInactiveDeclarationRecordsNothing(t *testing.T) {
	workspace, read, declaration := scopedBrokerGateFixture(t, false)
	check := scopedBrokerGateCheck(workspace, read, declaration)
	report, err := ScopeChanges(workspace, check)
	if err != nil || report.ScopeChanged || len(report.ScopeBlock)+len(report.ScopeCounts) != 0 {
		t.Fatalf("rootless declaration prompted: %+v %v", report, err)
	}
	if err := RecordApproval(workspace, read.Config, check); err != nil {
		t.Fatal(err)
	}
	record, _, _, err := readScopeRecords(workspace)
	if err != nil || len(record) != 0 {
		t.Fatalf("inactive source acquired record: %+v %v", record, err)
	}
	if _, err := os.Stat(ApprovalScopePath(workspace)); !os.IsNotExist(err) {
		t.Fatalf("inactive source created scope record: %v", err)
	}
}

func TestScopedBrokerGateDeclaredFirstRootAndDeclarationOnly(t *testing.T) {
	workspace, read, declaration := scopedBrokerGateFixture(t, true)
	check := scopedBrokerGateCheck(workspace, read, declaration)
	report, err := ScopeChanges(workspace, check)
	block := strings.Join(report.ScopeBlock, "\n")
	if err != nil || !report.ScopeChanged || !strings.Contains(block, "team:alpha") || !strings.Contains(block, "yolo-jail.toml") || strings.Contains(block, ".git/config") || !strings.Contains(block, "Broker policy:") {
		t.Fatalf("first declared root disclosure: %+v %v", report, err)
	}
	if err := RecordApproval(workspace, read.Config, check); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(ApprovalScopePath(workspace))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("initial admitted record: %s", before)
	declaration.Cells[0].MaxFor = "1h"
	changed := scopedBrokerGateCheck(workspace, read, declaration)
	report, err = ScopeChanges(workspace, changed)
	block = strings.Join(report.ScopeBlock, "\n")
	if err != nil || !report.ScopeChanged || strings.Join(report.ScopeCounts, "\n") != "tasks-loop: broker policy changed" || strings.Contains(block, "from workspace") || strings.Contains(block, "from git remote") || !strings.Contains(block, "    - ") || !strings.Contains(block, "    + ") {
		t.Fatalf("declaration-only showed scope/origin/count or hid diff: %+v %v", report, err)
	}
	ok, err := CheckConfigAndScopeChanges(workspace, read.Config, changed, false, false, nil)
	if ok || err == nil {
		t.Fatalf("unapproved declaration passed: %v %v", ok, err)
	}
	after, _ := os.ReadFile(ApprovalScopePath(workspace))
	if !bytes.Equal(before, after) {
		t.Fatal("decline changed admitted record")
	}
	if err := RecordApproval(workspace, read.Config, changed); err != nil {
		t.Fatal(err)
	}
	report, err = ScopeChanges(workspace, changed)
	if err != nil || report.ScopeChanged {
		t.Fatalf("approved declaration asked again: %+v %v", report, err)
	}
}

type scopedBrokerModelPrompter struct {
	accept bool
	report ChangeReport
}

func (p *scopedBrokerModelPrompter) Prompt([]string) bool { return p.accept }
func (p *scopedBrokerModelPrompter) PromptReport(report ChangeReport) bool {
	p.report = report
	return p.accept
}

func TestScopedBrokerGateLegacyAbsentReadRequiresExplicitWriteUpgrade(t *testing.T) {
	h := newBrokeredHost(t)
	write(t, filepath.Join(h.ws, ".git", "config"), "[remote \"origin\"]\n url = git@github.com:o/r.git\n")
	if err := os.Remove(h.userCfg); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	write(t, filepath.Join(filepath.Dir(h.userCfg), "config.toml"), "[allow.git]\non_request = [\"push\"]\n")
	write(t, filepath.Join(h.ws, "yolo-jail.toml"), "[requests.git]\npush = [\"main\"]\n")
	read, err := ReadWorkspaceForGate(h.ws)
	if err != nil {
		t.Fatal(err)
	}
	if err := RecordApproval(h.ws, read.Config, nil); err != nil {
		t.Fatal(err)
	}
	legacy, err := scopeRecordJSON(scopeRecord{"git": {"git@github.com:o/r.git"}})
	if err != nil {
		t.Fatal(err)
	}
	legacy += "\n"
	write(t, ApprovalScopePath(h.ws), legacy)
	metadata := loopholedecl.Brokered{Source: "git", RemoteHost: "*", Grants: []string{"branch"}, ReadCapability: "fetch", KindCapabilities: map[string]string{"branch": "push"}}
	declaration := readableBrokerDeclaration("git-pack", "git-broker", metadata, nil)
	broker := ScopeBroker{Source: "git", Label: "git-broker", Pack: "git-pack", RemoteHost: "*", GrantKinds: metadata.Grants, Brokered: metadata, Readable: &declaration}
	check := NewScopeCheck(h.ws, []ScopeBroker{broker}, read)
	report, err := ScopeChanges(h.ws, check)
	if err != nil || report.ScopeChanged || len(check.ApprovedGrants()["git-broker"]) != 0 {
		t.Fatalf("legacy absent-read acquired authority/prompt: %+v %v", report, err)
	}
	ok, err := CheckConfigAndScopeChanges(h.ws, read.Config, check, false, false, nil)
	before, _ := os.ReadFile(ApprovalScopePath(h.ws))
	if !ok || err != nil || string(before) != legacy {
		t.Fatalf("unchanged gate rewrote legacy record: %s %v %v", before, ok, err)
	}
	write(t, filepath.Join(h.ws, "yolo-jail.toml"), "[requests.git]\npush = [\"main\"]\n[network]\nmode = \"host\"\n")
	read, err = ReadWorkspaceForGate(h.ws)
	if err != nil {
		t.Fatal(err)
	}
	check = NewScopeCheck(h.ws, []ScopeBroker{broker}, read)
	prompt := &scopedBrokerModelPrompter{}
	ok, err = CheckConfigAndScopeChanges(h.ws, read.Config, check, true, false, prompt)
	block := strings.Join(prompt.report.ScopeBlock, "\n")
	after, _ := os.ReadFile(ApprovalScopePath(h.ws))
	if ok || err != nil || !bytes.Equal(before, after) || !strings.Contains(block, "+ push branch main on github.com/o/r") || !strings.Contains(block, "+ write request requests.git.push") || !strings.Contains(block, "Added:") {
		t.Fatalf("pending upgrade omitted added writes or recorded cancellation: %+v %v %v", prompt.report, ok, err)
	}
	prompt.accept = true
	ok, err = CheckConfigAndScopeChanges(h.ws, read.Config, check, true, false, prompt)
	if !ok || err != nil {
		t.Fatalf("explicit upgrade failed: %v %v", ok, err)
	}
	record, _, _, err := readScopeRecords(h.ws)
	if err != nil || len(record["git.policy-model"]) != 1 || len(ApprovedGrants(h.ws, "git")) != 1 || recordHeldRead(record, "git") {
		t.Fatalf("marked write-only approval projected incorrectly: %+v %v", record, err)
	}
	projected := NewScopeCheck(h.ws, []ScopeBroker{broker}, read)
	if len(projected.Sources[0].Repos()) != 1 || len(projected.ApprovedGrants()["git-broker"]) != 1 {
		t.Fatalf("marked projection lost independent write: %+v", projected)
	}
}

func TestScopedBrokerGateLegacyBroadReadDoesNotPromptOrGainMarker(t *testing.T) {
	h := newBrokeredHost(t)
	write(t, filepath.Join(h.ws, ".git", "config"), "[remote \"origin\"]\n url = git@github.com:o/r.git\n")
	write(t, h.userCfg, `{"brokered":{"git":{"grants":[{"kind":"read","repo":"*"}]}}}`)
	write(t, filepath.Join(h.ws, "yolo-jail.toml"), "")
	read, err := ReadWorkspaceForGate(h.ws)
	if err != nil {
		t.Fatal(err)
	}
	if err := RecordApproval(h.ws, read.Config, nil); err != nil {
		t.Fatal(err)
	}
	legacy, err := scopeRecordJSON(scopeRecord{"git": {"git@github.com:o/r.git"}, "git.grants": {"read *"}})
	if err != nil {
		t.Fatal(err)
	}
	legacy += "\n"
	write(t, ApprovalScopePath(h.ws), legacy)
	check := NewScopeCheck(h.ws, []ScopeBroker{{Source: "git", Label: "git-broker", RemoteHost: "*", Brokered: loopholedecl.Brokered{Source: "git", RemoteHost: "*"}}}, read)
	prompt := &scopedBrokerModelPrompter{}
	ok, err := CheckConfigAndScopeChanges(h.ws, read.Config, check, true, false, prompt)
	after, _ := os.ReadFile(ApprovalScopePath(h.ws))
	if !ok || err != nil || prompt.report.ScopeChanged || string(after) != legacy {
		t.Fatalf("legacy broad read prompted/rewritten: %v %v %s %+v", ok, err, after, prompt.report)
	}
}

func TestScopedBrokerGateLegacyDeclarationWithoutCLIArgvDoesNotPrompt(t *testing.T) {
	workspace, read, declaration := scopedBrokerGateFixture(t, true)
	declaration.Classifier = nil
	check := scopedBrokerGateCheck(workspace, read, declaration)
	if err := RecordApproval(workspace, read.Config, check); err != nil {
		t.Fatal(err)
	}
	record, _, sources, err := readScopeRecords(workspace)
	if err != nil {
		t.Fatal(err)
	}
	delete(record, policyModelRecordKey("local-tasks"))
	key := callBrokerScopeRecordKey("local-tasks")
	var legacy []string
	for _, line := range record[key] {
		if !strings.HasPrefix(line, "declaration_sha256=") {
			legacy = append(legacy, line)
		}
	}
	record[key] = legacy
	if err := writeScopeRecords(workspace, scopeOutcome{next: record, nextSources: sources}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(ApprovalScopePath(workspace))
	ok, err := CheckConfigAndScopeChanges(workspace, read.Config, check, false, false, nil)
	after, _ := os.ReadFile(ApprovalScopePath(workspace))
	if !ok || err != nil || !bytes.Equal(before, after) {
		t.Fatalf("legacy body disclosure acquired hash/model or prompt: %v %v %s", ok, err, after)
	}
}

func TestScopedBrokerGateArgvRepartitionRequiresReapproval(t *testing.T) {
	for _, tc := range []struct {
		name string
		argv [][]string
		set  func(*loopholedecl.CallBroker, []string)
	}{
		{
			name: "classifier",
			argv: [][]string{{"{program:classifier}", "--mode", "safe allow"}, {"{program:classifier}", "--mode", "safe", "allow"}},
			set:  func(b *loopholedecl.CallBroker, argv []string) { b.Classifier = argv },
		},
		{
			name: "lookup",
			argv: [][]string{{"{program:lookup}", "--mode", "safe allow"}, {"{program:lookup}", "--mode", "safe", "allow"}},
			set: func(b *loopholedecl.CallBroker, argv []string) {
				b.Lookups = []loopholedecl.CallBrokerLookup{{Name: "find", CLI: argv}}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, legacy := range []bool{false, true} {
				t.Run(map[bool]string{false: "hashed", true: "legacy"}[legacy], func(t *testing.T) {
					workspace, read, declaration := scopedBrokerGateFixture(t, true)
					if tc.name == "lookup" {
						declaration.Classifier = nil
					}
					tc.set(declaration, tc.argv[0])
					check := scopedBrokerGateCheck(workspace, read, declaration)
					if err := RecordApproval(workspace, read.Config, check); err != nil {
						t.Fatal(err)
					}
					if legacy {
						record, _, sources, err := readScopeRecords(workspace)
						if err != nil {
							t.Fatal(err)
						}
						delete(record, policyModelRecordKey("local-tasks"))
						key := callBrokerScopeRecordKey("local-tasks")
						var oldDisclosure []string
						for _, line := range record[key] {
							if strings.HasPrefix(line, "declaration_sha256=") || strings.Contains(line, "_argv_json=") {
								continue
							}
							oldDisclosure = append(oldDisclosure, line)
						}
						record[key] = oldDisclosure
						if err := writeScopeRecords(workspace, scopeOutcome{next: record, nextSources: sources}); err != nil {
							t.Fatal(err)
						}
					}
					before, err := os.ReadFile(ApprovalScopePath(workspace))
					if err != nil {
						t.Fatal(err)
					}
					if strings.Join(tc.argv[0], " ") != strings.Join(tc.argv[1], " ") {
						t.Fatal("fixture does not reproduce the old flattened disclosure collision")
					}
					tc.set(declaration, tc.argv[1])
					changed := scopedBrokerGateCheck(workspace, read, declaration)
					ok, err := CheckConfigAndScopeChanges(workspace, read.Config, changed, false, false, nil)
					var refusal *ChangedNonInteractiveError
					if ok || !errors.As(err, &refusal) || !refusal.ScopeChanged {
						t.Fatalf("non-TTY did not refuse changed %s argv through the scope gate: %v", tc.name, err)
					}
					after, err := os.ReadFile(ApprovalScopePath(workspace))
					if err != nil || !bytes.Equal(before, after) {
						t.Fatalf("refusal changed prior approval: %v", err)
					}
					if err := RecordApproval(workspace, read.Config, changed); err != nil {
						t.Fatal(err)
					}
					record, _, _, err := readScopeRecords(workspace)
					if err != nil {
						t.Fatal(err)
					}
					binding := "classifier_argv_json="
					if tc.name == "lookup" {
						binding = "lookup=find cli_argv_json="
					}
					if !strings.Contains(strings.Join(record[callBrokerScopeRecordKey("local-tasks")], "\n"), binding) {
						t.Fatalf("approved disclosure omitted unambiguous %s argv binding", tc.name)
					}
					ok, err = CheckConfigAndScopeChanges(workspace, read.Config, scopedBrokerGateCheck(workspace, read, declaration), false, false, nil)
					if !ok || err != nil {
						t.Fatalf("explicit approval did not make stable declaration pass: %v %v", ok, err)
					}
				})
			}
		})
	}
}

func TestScopedBrokerGateMatchingAndRouteHashMutations(t *testing.T) {
	for _, field := range []string{"mode", "separator", "anchors", "route_anchors"} {
		t.Run(field, func(t *testing.T) {
			workspace, read, declaration := scopedBrokerGateFixture(t, true)
			declaration.Scope.Nesting = "segment"
			declaration.Scope.Separator = "/"
			declaration.Scope.Anchors = []string{"team:"}
			declaration.Context = &loopholedecl.CallBrokerContext{Fields: map[string]string{"account": "FIXTURE_ACCOUNT"}, RouteAnchors: []string{"team:"}}
			if err := RecordApproval(workspace, read.Config, scopedBrokerGateCheck(workspace, read, declaration)); err != nil {
				t.Fatal(err)
			}
			switch field {
			case "mode":
				declaration.Scope.Nesting = "exact"
				declaration.Scope.Separator, declaration.Scope.Anchors = "", nil
			case "separator":
				declaration.Scope.Separator = ":"
			case "anchors":
				declaration.Scope.Anchors = []string{"team:", "task:"}
			case "route_anchors":
				declaration.Context.RouteAnchors = nil
			}
			report, err := ScopeChanges(workspace, scopedBrokerGateCheck(workspace, read, declaration))
			block := strings.Join(report.ScopeBlock, "\n")
			if err != nil || !report.ScopeChanged || strings.Join(report.ScopeCounts, "\n") != "tasks-loop: broker policy changed" || strings.Contains(block, "from workspace") || strings.Contains(block, "from git remote") || strings.Contains(block, "declaration_sha256=") || !strings.Contains(block, "    - ") || !strings.Contains(block, "    + ") {
				t.Fatalf("selected %s hash mutation escaped declaration gate or leaked raw hash: %+v %v", field, report, err)
			}
		})
	}
}

func TestScopedBrokerGateCombinedAndRootWithdrawal(t *testing.T) {
	workspace, read, declaration := scopedBrokerGateFixture(t, true)
	if err := RecordApproval(workspace, read.Config, scopedBrokerGateCheck(workspace, read, declaration)); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(workspace, "yolo-jail.toml"), "[call_roots]\nlocal-tasks = [\"team:beta\"]\n")
	read, err := ReadWorkspaceForGate(workspace)
	if err != nil {
		t.Fatal(err)
	}
	declaration.Cells[0].MaxFor = "1h"
	report, err := ScopeChanges(workspace, scopedBrokerGateCheck(workspace, read, declaration))
	block := strings.Join(report.ScopeBlock, "\n")
	if err != nil || !report.ScopeChanged || len(report.ScopeCounts) != 1 || !strings.Contains(block, "from workspace yolo-jail.toml") || !strings.Contains(block, "team:beta") || strings.Contains(block, "declaration_sha256=") || !strings.Contains(block, "max_for=1h") {
		t.Fatalf("combined gate lost scope/declaration or leaked raw hash: %+v %v", report, err)
	}
	write(t, filepath.Join(workspace, "yolo-jail.toml"), "")
	read, err = ReadWorkspaceForGate(workspace)
	if err != nil {
		t.Fatal(err)
	}
	if err := RecordApproval(workspace, read.Config, scopedBrokerGateCheck(workspace, read, declaration)); err != nil {
		t.Fatal(err)
	}
	record, _, _, err := readScopeRecords(workspace)
	if err != nil || len(record) != 0 {
		t.Fatalf("withdrawn root retained source declaration/model: %+v %v", record, err)
	}
	report, err = ScopeChanges(workspace, scopedBrokerGateCheck(workspace, read, declaration))
	if err != nil || report.ScopeChanged || len(report.ScopeBlock) != 0 {
		t.Fatalf("inactive declaration re-prompted after withdrawal: %+v %v", report, err)
	}
}

func TestScopedBrokerGateRemotesOriginNamesGitConfig(t *testing.T) {
	workspace, read, declaration := scopedBrokerGateFixture(t, false)
	if err := os.MkdirAll(filepath.Join(workspace, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(workspace, ".git", "config"), "[remote \"origin\"]\n url = git@github.com:o/r.git\n")
	declaration.Scope.Roots = "remotes"
	declaration.Scope.RemoteHost = "github.com"
	declaration.Scope.RootTemplate = "{owner}/{repo}"
	check := scopedBrokerGateCheck(workspace, read, declaration)
	if err := RecordApproval(workspace, read.Config, check); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(workspace, ".git", "config"), "[remote \"origin\"]\n url = git@github.com:o/changed.git\n")
	report, err := ScopeChanges(workspace, scopedBrokerGateCheck(workspace, read, declaration))
	block := strings.Join(report.ScopeBlock, "\n")
	if err != nil || !report.ScopeChanged || !strings.Contains(block, ".git/config") || !strings.Contains(block, "o/changed") {
		t.Fatalf("remote source origin misleading: %+v %v", report, err)
	}
}

func TestScopedBrokerGateNativeReadCapChangesDeclaration(t *testing.T) {
	h := newBrokeredHost(t)
	write(t, filepath.Join(h.ws, ".git", "config"), "[remote \"origin\"]\n url = git@github.com:o/r.git\n")
	write(t, filepath.Join(h.ws, "yolo-jail.toml"), "[requests.git]\nfetch = true\n")
	write(t, h.userCfg, `{"brokered":{"git":{"grants":[{"kind":"read","repo":"*"}]}}}`)
	broker := ScopeBroker{Source: "git", Label: "git-broker", RemoteHost: "*", Brokered: loopholedecl.Brokered{Source: "git", RemoteHost: "*"}}
	read, err := ReadWorkspaceForGate(h.ws)
	if err != nil {
		t.Fatal(err)
	}
	check := NewScopeCheck(h.ws, []ScopeBroker{broker}, read)
	if err := RecordApproval(h.ws, read.Config, check); err != nil {
		t.Fatal(err)
	}
	broker.Brokered.ReadMaxFor = "1h"
	report, err := ScopeChanges(h.ws, NewScopeCheck(h.ws, []ScopeBroker{broker}, read))
	block := strings.Join(report.ScopeBlock, "\n")
	if err != nil || !report.ScopeChanged || strings.Join(report.ScopeCounts, "\n") != "git-broker: broker policy changed" || strings.Contains(block, "from workspace") || strings.Contains(block, "from git remote") || strings.Contains(block, "declaration_sha256=") || !strings.Contains(block, "read_max_for=1h") {
		t.Fatalf("selected native declaration change did not show readable diff without raw hash: %+v %v", report, err)
	}
}

func TestNativeBrokerDeclarationDiffIsHumanReadableAndHidesRawSHA256(t *testing.T) {
	h := newBrokeredHost(t)
	write(t, filepath.Join(h.ws, ".git", "config"), "[remote \"origin\"]\n url = git@github.com:o/r.git\n")
	write(t, filepath.Join(h.ws, "yolo-jail.toml"), "[requests.github]\nread = true\n")
	write(t, h.userCfg, `{"brokered":{"github":{"grants":[{"kind":"read","repo":"*"}]}}}`)
	broker := ScopeBroker{
		Source:     "github",
		Label:      "github-broker",
		RemoteHost: "github.com",
		Brokered: loopholedecl.Brokered{
			Source:     "github",
			RemoteHost: "github.com",
			Grants:     []string{"create-pr", "runs"},
		},
	}
	read, err := ReadWorkspaceForGate(h.ws)
	if err != nil {
		t.Fatal(err)
	}
	check := NewScopeCheck(h.ws, []ScopeBroker{broker}, read)
	if err := RecordApproval(h.ws, read.Config, check); err != nil {
		t.Fatal(err)
	}

	// Same declaration hash stored in legacy minimal format (no grant lines) must not re-prompt.
	record, _, sources, err := readScopeRecords(h.ws)
	if err != nil {
		t.Fatal(err)
	}
	record["github.brokered-declaration"] = []string{
		"native broker: github",
		"declaration_sha256=" + loopholedecl.BrokeredDeclarationHash(&broker.Brokered),
	}
	if err := writeScopeRecords(h.ws, scopeOutcome{next: record, nextSources: sources}); err != nil {
		t.Fatal(err)
	}
	report, err := ScopeChanges(h.ws, NewScopeCheck(h.ws, []ScopeBroker{broker}, read))
	if err != nil || report.ScopeChanged {
		t.Fatalf("same-hash legacy native record spuriously re-prompted: %+v %v", report, err)
	}

	// Re-record enriched format, then add a new grant kind: diff names the grant and hides sha256.
	if err := RecordApproval(h.ws, read.Config, check); err != nil {
		t.Fatal(err)
	}
	broker.Brokered.Grants = append(broker.Brokered.Grants, "releases", "labels")
	report, err = ScopeChanges(h.ws, NewScopeCheck(h.ws, []ScopeBroker{broker}, read))
	block := strings.Join(report.ScopeBlock, "\n")
	if err != nil || !report.ScopeChanged {
		t.Fatalf("added grant kinds did not trigger declaration change: %+v %v", report, err)
	}
	if strings.Contains(block, "declaration_sha256=") {
		t.Fatalf("raw sha256 leaked into user prompt:\n%s", block)
	}
	if !strings.Contains(block, "+ grant: labels") || !strings.Contains(block, "+ grant: releases") {
		t.Fatalf("expected human-readable grant additions in prompt:\n%s", block)
	}
}

// TestScopedBrokerGateDefaultsOnlyActivationNeverPromptsAndWritesNothing pins the owner ruling
// that user-wide read-only defaults apply to every jail from host-user config without triggering a
// per-workspace approval prompt or writing into workspace .scope.json, while still handing over
// ApprovedDefaultRootDetails for the launch.
func TestScopedBrokerGateDefaultsOnlyActivationNeverPromptsAndWritesNothing(t *testing.T) {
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
	if declaration == nil {
		t.Fatal("selected AWS declaration missing")
	}
	scopes, err := GateReadableScopes("", &WorkspaceRead{Config: input.Workspace}, []ReadablePackDeclaration{{Pack: "aws", Loophole: "aws", CallBroker: declaration}},
		[]ReadableBrokerDeclaration{readableCallBrokerDeclaration("aws", "aws", declaration, nil)})
	if err != nil {
		t.Fatal(err)
	}
	check := WithCallBrokerDeclarations(nil, "", []SelectedCallBrokerScope{{Source: "aws", Label: "aws", Pack: "aws", Declaration: declaration}}, &WorkspaceRead{Config: input.Workspace}, scopes)
	if len(check.Sources) != 1 || !check.Sources[0].active() || check.Sources[0].concrete() {
		t.Fatalf("defaults-only source not active: %+v", check.Sources)
	}
	key := selectedDeclarationRecordKey(check.Sources[0])
	first := compareScope(check, scopeRecord{}, sourcesRecord{})
	if first.changed {
		t.Fatalf("defaults-only activation prompted per workspace: block=%v counts=%v", first.block, first.counts)
	}
	if len(first.next[key]) != 0 || len(first.next["aws"]) != 0 || len(first.nextSources["aws"]) != 0 {
		t.Fatalf("defaults-only activation wrote workspace scope records: next=%v sources=%v", first.next, first.nextSources)
	}
	if got := first.approvedDefaultRoots["aws"]; len(got) != 1 || got[0].Resource != "s3://demo-bucket/team/" {
		t.Fatalf("defaults-only activation dropped default roots: %+v", got)
	}
}

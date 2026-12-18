package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// TestNewSelectedScopeCheckAllowsSelectedCallBrokerWriteRequests pins YOLO-JAIL-116 c2:
// when a workspace selects both a repo broker (git) and a call broker that also declares
// [[grants]] (aws), NewSelectedScopeCheck must include the call-broker declaration when
// resolving readable allowances so [requests.aws.working_set] / [requests.aws.all] never
// fail git-broker or github-broker with "requests.aws.working_set is not declared".
func TestNewSelectedScopeCheckAllowsSelectedCallBrokerWriteRequests(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))

	userDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(userDir, 0o700); err != nil {
		t.Fatal(err)
	}
	userTOML := `
[allow.git]
always = ["fetch"]

[allow.aws]
on_request = ["read", "working_set.ec2_mutate", "all.ec2_mutate"]
`
	if err := os.WriteFile(filepath.Join(userDir, "config.toml"), []byte(userTOML), 0o600); err != nil {
		t.Fatal(err)
	}

	wsTOML := `
[requests.aws]
read = true

[requests.aws.working_set]
ec2_mutate = true

[requests.aws.all]
ec2_mutate = true
`
	if err := os.WriteFile(filepath.Join(ws, "yolo-jail.local.toml"), []byte(wsTOML), 0o600); err != nil {
		t.Fatal(err)
	}

	read, err := ReadWorkspaceForGate(ws)
	if err != nil {
		t.Fatalf("ReadWorkspaceForGate: %v", err)
	}

	gitBrokered := loopholedecl.Brokered{Source: "git", RemoteHost: "*", ReadCapability: "fetch"}
	gitBroker := ScopeBroker{Source: "git", Label: "git-broker", Pack: "git", RemoteHost: "*", Brokered: gitBrokered}
	selectedBrokers := []ReadableSelectedBroker{{Pack: "git", Label: "git-broker", Brokered: gitBrokered}}

	awsCB := &loopholedecl.CallBroker{
		Source:   "aws",
		Front:    "cli",
		Program:  "aws",
		Executor: "core",
		Cells: []loopholedecl.CallBrokerCell{
			{Name: "ec2_mutate", Tables: []string{"working_set", "all"}},
		},
	}
	selectedPacks := []ReadablePackDeclaration{
		{Pack: "git", Loophole: "git-broker"},
		{
			Pack:       "aws",
			Loophole:   "aws-broker",
			Grants:     []loopholedecl.Grant{{Kind: "read", Text: "read AWS"}},
			CallBroker: awsCB,
		},
	}

	check := NewSelectedScopeCheck(ws, []ScopeBroker{gitBroker}, read, selectedPacks, selectedBrokers)
	if check == nil {
		t.Fatal("expected non-nil ScopeCheck")
	}
	if check.Fatal != nil {
		t.Fatalf("unexpected fatal error resolving readable authority: %v", check.Fatal)
	}
	for _, src := range check.Sources {
		if src.Read.Problem != "" {
			t.Fatalf("unexpected problem on source %s: %s", src.Source, src.Read.Problem)
		}
	}
}

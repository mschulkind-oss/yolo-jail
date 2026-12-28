package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// artifactUserConfig writes a user config whose ceiling permits the keys on_request under a fresh
// HOME, and returns the workspace the gate is run for.
func artifactUserConfig(t *testing.T, onRequest ...string) string {
	t.Helper()
	list := ""
	for i, k := range onRequest {
		if i > 0 {
			list += ", "
		}
		list += `"` + k + `"`
	}
	return mcpServerUserConfig(t, "[allow.artifacts]\non_request = ["+list+"]\n")
}

// TestRecordApprovalPersistsArtifactGrantsAndPrunes pins the record-only path (RecordApproval,
// behind `yolo config apply --accept-config-changes`): a private artifact the workspace requests
// and the user permits on_request moves to granted, and a key the workspace stops requesting is
// pruned from the record on re-approval. Deleting the artGrants.persist call in recordApproval
// fails this test.
func TestRecordApprovalPersistsArtifactGrantsAndPrunes(t *testing.T) {
	ws := artifactUserConfig(t, "corp/weights@1", "corp/extra@1")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	wsCfg := decode(t, `{"requests":{"artifacts":["corp/weights@1","corp/extra@1"]}}`)
	writeWorkspaceRequest(t, ws, "[requests]\nartifacts = [\"corp/weights@1\", \"corp/extra@1\"]\n")

	if granted, _ := LiveArtifactGrant(ws, "corp/weights@1"); granted {
		t.Fatal("artifact granted before approval")
	}
	if err := RecordApproval(ws, wsCfg, nil); err != nil {
		t.Fatalf("RecordApproval: %v", err)
	}
	approved, err := ReadApprovedArtifacts(ws)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(approved, []string{"corp/extra@1", "corp/weights@1"}) {
		t.Fatalf("approved = %v, want both requested keys", approved)
	}
	if granted, err := LiveArtifactGrant(ws, "corp/weights@1"); err != nil || !granted {
		t.Fatalf("granted=%v err=%v after approval, want granted", granted, err)
	}

	// The workspace drops corp/extra@1: re-approval prunes it from the record.
	writeWorkspaceRequest(t, ws, "[requests]\nartifacts = [\"corp/weights@1\"]\n")
	if err := RecordApproval(ws, decode(t, `{"requests":{"artifacts":["corp/weights@1"]}}`), nil); err != nil {
		t.Fatalf("RecordApproval after prune: %v", err)
	}
	approved, err = ReadApprovedArtifacts(ws)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(approved, []string{"corp/weights@1"}) {
		t.Fatalf("after prune approved = %v, want [corp/weights@1]", approved)
	}
}

// TestApproveConfigAndScopePersistsArtifactGrantsAndReports pins the launch gate's path
// (ApproveConfigAndScope, which `yolo config apply` runs): the gate reports the new private grant
// through GrantsChanged, GrantBlock and GrantCounts, persists it, and on a later approval prunes a
// revoked grant and reports it removed. Deleting the artGrants wiring in approveConfigAndScope
// fails this test.
func TestApproveConfigAndScopePersistsArtifactGrantsAndReports(t *testing.T) {
	ws := artifactUserConfig(t, "corp/weights@1")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	wsCfg := decode(t, `{"requests":{"artifacts":["corp/weights@1"]}}`)
	prompt := &reportPrompter{accept: true}
	ok, _, err := ApproveConfigAndScope(ws, wsCfg, nil, true, false, prompt)
	if err != nil || !ok {
		t.Fatalf("ApproveConfigAndScope ok=%v err=%v", ok, err)
	}
	if prompt.got == nil || !prompt.got.GrantsChanged {
		t.Fatalf("gate report %+v, want GrantsChanged", prompt.got)
	}
	if !containsLine(prompt.got.GrantBlock, "  + corp/weights@1 (private artifact on request, approved for this workspace on your yes)") {
		t.Fatalf("GrantBlock = %q, want the added private artifact line", prompt.got.GrantBlock)
	}
	if !containsLine(prompt.got.GrantCounts, "artifacts grants: 1 added, 0 removed") {
		t.Fatalf("GrantCounts = %q, want 1 added", prompt.got.GrantCounts)
	}
	approved, err := ReadApprovedArtifacts(ws)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(approved, []string{"corp/weights@1"}) {
		t.Fatalf("gate did not persist corp/weights@1: approved = %v", approved)
	}

	// The workspace stops requesting it: the gate reports the revocation and prunes the record.
	prompt = &reportPrompter{accept: true}
	ok, _, err = ApproveConfigAndScope(ws, decode(t, `{"requests":{"artifacts":[]}}`), nil, true, false, prompt)
	if err != nil || !ok {
		t.Fatalf("ApproveConfigAndScope after revoke ok=%v err=%v", ok, err)
	}
	if prompt.got == nil || !containsLine(prompt.got.GrantBlock, "  - corp/weights@1 (revoked: no longer requested or permitted)") ||
		!containsLine(prompt.got.GrantCounts, "artifacts grants: 0 added, 1 removed") {
		t.Fatalf("revocation report %+v, want corp/weights@1 shown removed", prompt.got)
	}
	approved, err = ReadApprovedArtifacts(ws)
	if err != nil {
		t.Fatal(err)
	}
	if len(approved) != 0 {
		t.Fatalf("revoked grant still recorded: %v", approved)
	}
}

// TestArtifactNeverOverridesAlwaysInTheGate pins that a key the user lists under both always and
// never is not granted by the gate: never wins over always.
func TestArtifactNeverOverridesAlwaysInTheGate(t *testing.T) {
	ws := mcpServerUserConfig(t, "[allow.artifacts]\nalways = [\"corp/weights@1\"]\nnever = [\"corp/weights@1\"]\n")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := RecordApproval(ws, decode(t, `{"requests":{"artifacts":["corp/weights@1"]}}`), nil); err != nil {
		t.Fatalf("RecordApproval: %v", err)
	}
	if granted, err := LiveArtifactGrant(ws, "corp/weights@1"); err != nil || granted {
		t.Fatalf("granted=%v err=%v, want never to override always and refuse", granted, err)
	}
}

// TestArtifactRecordVersionFailsClosed pins that an approval record whose version is missing or
// unsupported is refused by the reader, never read as a grant.
func TestArtifactRecordVersionFailsClosed(t *testing.T) {
	ws := artifactUserConfig(t, "corp/weights@1")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(ApprovalArtifactsPath(ws)), 0o700); err != nil {
		t.Fatal(err)
	}
	path := ApprovalArtifactsPath(ws)
	for _, body := range []string{`{"approved":["corp/weights@1"]}`, `{"version":2,"approved":["corp/weights@1"]}`} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := ReadApprovedArtifacts(ws)
		if err == nil || !strings.Contains(err.Error(), "unsupported version") {
			t.Fatalf("record %s read: err=%v, want unsupported version", body, err)
		}
		if granted, _ := LiveArtifactGrant(ws, "corp/weights@1"); granted {
			t.Fatalf("record %s granted corp/weights@1", body)
		}
	}
}

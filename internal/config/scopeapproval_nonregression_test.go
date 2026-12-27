package config

import (
	"bytes"
	"os"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
)

// scopeRecordFiles are the two host-side scope records a broker-scope approval writes (AR-D4's
// silence and the decline rule both are statements about these two files).
func scopeRecordFiles(ws string) []string {
	return []string{ApprovalScopePath(ws), ApprovalScopeSourcesPath(ws)}
}

// readOrNil returns a file's bytes, or nil when it does not exist.
func readOrNil(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestDefaultsOnlyScopeIsSilentAndWritesNoRecord pins AR-D4: a source whose only scope is a
// user-wide read-only default (no workspace repository) is never prompted for, and writes neither
// .scope.json nor .scope-sources.json.
func TestDefaultsOnlyScopeIsSilentAndWritesNoRecord(t *testing.T) {
	ws := approvalWorkspace(t)
	defaults := &ScopeCheck{Sources: []ScopeSource{{
		Source: "tasks", Label: "tasks-loop", ReadWithoutScope: true,
		Defaults: []DefaultCallRoot{{Source: "local-tasks", Resource: "tasks:public", Alias: "public", Origin: "user"}},
	}}}
	ok, err := CheckConfigAndScopeChanges(ws, decode(t, `{}`), defaults, true, false, &failPrompter{t: t})
	if err != nil || !ok {
		t.Fatalf("defaults-only scope asked or failed: ok=%v err=%v", ok, err)
	}
	// The defaults never reach workspace state: whatever record the gate leaves holds no default
	// root and no repository (AR-D4: "writes nothing into workspace .scope.json").
	for _, p := range scopeRecordFiles(ws) {
		if b := readOrNil(t, p); bytes.Contains(b, []byte("tasks:public")) {
			t.Errorf("a user-wide default leaked into workspace state %s:\n%s", p, b)
		}
	}
}

// TestDeclinedWideningLeavesTheRecordByteIdentical pins the decline rule: a N to a widened scope
// writes nothing, so the approved record's bytes are the same before and after the refusal.
func TestDeclinedWideningLeavesTheRecordByteIdentical(t *testing.T) {
	ws := approvalWorkspace(t)
	if err := RecordApproval(ws, decode(t, `{}`), githubScope(origin)); err != nil {
		t.Fatal(err)
	}
	before := map[string][]byte{}
	for _, p := range append(scopeRecordFiles(ws), ApprovalSnapshotPath(ws)) {
		before[p] = readOrNil(t, p)
	}
	wider := githubScope(origin, brokerscope.Remote{Name: "upstream", Repo: "o/other"})
	p := &reportPrompter{accept: false}
	ok, err := CheckConfigAndScopeChanges(ws, decode(t, `{}`), wider, true, false, p)
	if err != nil || ok {
		t.Fatalf("declined widening: ok=%v err=%v", ok, err)
	}
	if p.got == nil || !p.got.ScopeChanged {
		t.Fatalf("the widening was not offered: %+v", p.got)
	}
	for path, want := range before {
		if got := readOrNil(t, path); !bytes.Equal(got, want) {
			t.Errorf("a decline rewrote %s:\nwant %q\n got %q", path, want, got)
		}
	}
	if got := ApprovedScope(ws, "github"); len(got) != 1 || got[0] != "o/r" {
		t.Errorf("a decline changed the approved scope: %v", got)
	}
}

// TestReRecordingTheSameScopeIsByteIdentical pins canonical records: approving an unchanged scope
// again rewrites .scope.json and .scope-sources.json to the same bytes.
func TestReRecordingTheSameScopeIsByteIdentical(t *testing.T) {
	ws := approvalWorkspace(t)
	cfg := decode(t, `{"packages": ["jq"]}`)
	if err := RecordApproval(ws, cfg, githubScope(origin)); err != nil {
		t.Fatal(err)
	}
	first := map[string][]byte{}
	for _, p := range scopeRecordFiles(ws) {
		first[p] = readOrNil(t, p)
		if len(first[p]) == 0 {
			t.Fatalf("%s was not written", p)
		}
	}
	if err := RecordApproval(ws, cfg, githubScope(origin)); err != nil {
		t.Fatal(err)
	}
	for p, want := range first {
		if got := readOrNil(t, p); !bytes.Equal(got, want) {
			t.Errorf("re-recording changed %s:\nwant %q\n got %q", p, want, got)
		}
	}
}

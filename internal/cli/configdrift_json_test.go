package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/changetiming"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

// `config drift --json` is the agent-facing contract (zero-restart-live-operation.md §2.4, ZRL-D5):
// the same 0/3/4 exit codes as the human form, a sorted object, user_scope_checked false, and one
// change per drifted key, each with its bucket, outcome, reason, and next command.
func TestConfigDriftJSONContractAndExitCodes(t *testing.T) {
	_, repo := withHomeAndCwd(t)
	t.Setenv("YOLO_SETUP", "podman-self")
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{"packs":["claude"]}`)

	run := func() (int, map[string]any, string) {
		t.Helper()
		var out, errw bytes.Buffer
		rc := configRunW([]string{"drift", "--json"}, &out, &errw)
		var got map[string]any
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatalf("drift --json is not JSON (rc %d): %v\n%s%s", rc, err, out.String(), errw.String())
		}
		return rc, got, out.String()
	}

	rc, got, _ := run()
	if rc != 4 || got["status"] != "indeterminate" {
		t.Fatalf("no baseline: rc %d status %v, want 4 indeterminate", rc, got["status"])
	}

	writeFile(t, config.WorkspaceConfigBootPath(repo, "podman-self"), canonicalWS(t, repo))
	rc, got, _ = run()
	if rc != 0 || got["status"] != "in_sync" {
		t.Fatalf("matching baseline: rc %d status %v, want 0 in_sync", rc, got["status"])
	}
	if got["user_scope_checked"] != false {
		t.Errorf("user_scope_checked = %v, want false", got["user_scope_checked"])
	}
	if got["backend"] != "podman" || got["setup"] != "podman-self" {
		t.Errorf("backend/setup = %v/%v, want podman/podman-self", got["backend"], got["setup"])
	}
	if changes, ok := got["changes"].([]any); !ok || len(changes) != 0 {
		t.Errorf("in-sync changes = %v, want an empty array", got["changes"])
	}

	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{"packs":["claude","codex"]}`)
	rc, got, raw := run()
	if rc != 3 || got["status"] != "drifted" {
		t.Fatalf("drifted: rc %d status %v, want 3 drifted", rc, got["status"])
	}
	changes, _ := got["changes"].([]any)
	if len(changes) != 1 {
		t.Fatalf("changes = %v, want exactly the packs key", got["changes"])
	}
	change := changes[0].(map[string]any)
	if change["key"] != "packs" || change["bucket"] != float64(5) || change["outcome"] != "at next restart" ||
		change["next_command"] != "yolo stop, then yolo" || change["reason"] == "" {
		t.Errorf("packs change = %v, want bucket 5, at next restart, a reason, and the restart command", change)
	}
	// Sorted object keys in the bytes themselves, not just after decoding.
	var order []int
	for _, k := range []string{`"backend"`, `"changes"`, `"contract_tags"`, `"setup"`, `"status"`, `"user_scope_checked"`} {
		order = append(order, strings.Index(raw, k))
	}
	for i := 1; i < len(order); i++ {
		if order[i-1] < 0 || order[i] < order[i-1] {
			t.Fatalf("top-level keys out of sorted order at %d: %v\n%s", i, order, raw)
		}
	}
}

func TestConfigDriftJSONRejectsExtraArguments(t *testing.T) {
	withHomeAndCwd(t)
	var out, errw bytes.Buffer
	if rc := configRunW([]string{"drift", "--json", "--bogus"}, &out, &errw); rc != 2 {
		t.Errorf("drift --json --bogus rc = %d, want 2", rc)
	}
}

// The classification is per key, sorted by key, and names the timing the frozen facts allow.
func TestDriftChangesAreSortedAndClassifiedFromFrozenFacts(t *testing.T) {
	ctx := changetiming.Context{Backend: changetiming.Podman, PackageDelivery: changetiming.BakedImage, Rebuild: true}
	got := driftChanges([]string{"provisioners", "repo_instructions", "network", "mcp_servers"}, ctx)
	var keys []string
	for _, c := range got {
		keys = append(keys, c.Key)
	}
	if strings.Join(keys, ",") != "mcp_servers,network,provisioners,repo_instructions" {
		t.Fatalf("keys = %v, want sorted", keys)
	}
	want := map[string]string{
		"mcp_servers":       "at next restart",
		"network":           "at next restart",
		"provisioners":      "user scope only",
		"repo_instructions": "at next restart",
	}
	for _, c := range got {
		if c.Outcome != want[c.Key] {
			t.Errorf("%s outcome = %q, want %q", c.Key, c.Outcome, want[c.Key])
		}
		if c.Outcome == "at next restart" && c.Reason == "" {
			t.Errorf("%s waits for a restart with no reason", c.Key)
		}
	}

	ctx.SessionInputs = true
	got = driftChanges([]string{"mcp_servers"}, ctx)
	if got[0].Outcome != "next session" || got[0].NextCommand != "yolo" || got[0].Bucket != 3 {
		t.Errorf("mcp_servers in a session-input jail = %+v, want next session, yolo, bucket 3", got[0])
	}
}

// Inside a jail only the frozen tags count; the host assumes this build's jails take session inputs.
func TestDriftTimingContextReadsOnlyFrozenFacts(t *testing.T) {
	inJailOld := driftTimingContext("podman", true, []string{"live-ctx-mounts"})
	if inJailOld.SessionInputs || inJailOld.LiveMounts || inJailOld.LiveScope || inJailOld.LiveResources {
		t.Errorf("older jail context = %+v, want no session inputs and no live capability", inJailOld)
	}
	inJailNew := driftTimingContext("podman", true, []string{run.DriftSessionInputsTag})
	if !inJailNew.SessionInputs {
		t.Errorf("jail with the session-inputs tag = %+v, want session inputs", inJailNew)
	}
	if host := driftTimingContext("", false, nil); host.Backend != changetiming.Host || !host.SessionInputs {
		t.Errorf("host context = %+v, want host backend with session inputs", host)
	}
	if mu := driftTimingContext("macos-user", false, nil); mu.PackageDelivery != changetiming.StoreDelivered || mu.Rebuild {
		t.Errorf("macos-user context = %+v, want store delivery and no rebuild", mu)
	}
}

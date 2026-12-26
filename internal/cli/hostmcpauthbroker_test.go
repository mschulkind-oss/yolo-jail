package cli

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const hostCodexSharedConfigFile = `{"packs": ["codex"], "mcp_sign_in_store": "file", "mcp_servers": {"linear": {"url": "https://mcp.linear.app/mcp"}}}`
const hostCodexSharedConfigAgent = `{"packs": ["codex"], "mcp_servers": {"linear": {"url": "https://mcp.linear.app/mcp"}}}`

// recordHostMCPAuthBroker stands in for the Linux broker spawn: it records each start with the
// share the broker would be launched with, and whether its stop ran when the launch ended.
func recordHostMCPAuthBroker(t *testing.T) (starts *int, share *[]byte, stopped *int) {
	t.Helper()
	starts, stopped, share = new(int), new(int), new([]byte)
	prev := hostMCPAuthStart
	t.Cleanup(func() { hostMCPAuthStart = prev })
	hostMCPAuthStart = func(cfg *jsonx.OrderedMap, packs []*packload.Pack, agent, home, workspace string, _ io.Writer) (func(), error) {
		*starts++
		*share = run.HostMCPAuthShare(cfg, packs, agent, home, workspace)
		return func() { *stopped++ }, nil
	}
	return starts, share, stopped
}

// MA-D19/MA-D20: `yolo host -- codex` on Linux with mcp_sign_in_store = "file" writes a replica
// share whose root is the host home and starts mcp-auth-broker for the launch, which then stays
// resident until the agent exits. Removing the broker call from hostLaunch (host.go) fails here,
// because the seam is only reached through that call site.
func TestHostLaunchWithFileStoreSharesCodexSignInsThroughTheBroker(t *testing.T) {
	starts, share, stopped := recordHostMCPAuthBroker(t)
	rc, _, errs := hostGateRunIn(t, hostCodexSharedConfigFile, nil, nil, "codex", nil)
	if rc != 0 {
		t.Fatalf("rc = %d:\n%s", rc, errs)
	}
	if *starts != 1 || *stopped != 1 {
		t.Fatalf("broker starts = %d, stops = %d; want one start, stopped when the agent exits\n%s", *starts, *stopped, errs)
	}
	var got struct {
		Replicas []struct {
			Pack string `json:"pack"`
			Root *struct {
				Dir string `json:"dir"`
			} `json:"root"`
		} `json:"replicas"`
	}
	if err := json.Unmarshal(*share, &got); err != nil {
		t.Fatalf("the broker's share is not JSON: %v\n%s", err, *share)
	}
	if len(got.Replicas) != 1 || got.Replicas[0].Pack != "codex" {
		t.Fatalf("the share's replicas = %+v, want one codex replica\n%s", got.Replicas, *share)
	}
	if got.Replicas[0].Root == nil || got.Replicas[0].Root.Dir != paths.Home() {
		t.Fatalf("the replica's root.dir = %+v, want the host home %s", got.Replicas[0].Root, paths.Home())
	}
	if strings.Contains(errs, "mcp_sign_in_store file --user") {
		t.Errorf("the file store names the opt-in notice although it is already set:\n%s", errs)
	}
}

// MA-D20: with the default "agent" store, `yolo host -- codex` starts no broker and says the
// sign-ins are not shared, naming the user-scope key that shares them.
func TestHostLaunchWithAgentStoreStartsNoBrokerAndSaysSignInsAreNotShared(t *testing.T) {
	starts, _, stopped := recordHostMCPAuthBroker(t)
	rc, _, errs := hostGateRunIn(t, hostCodexSharedConfigAgent, nil, nil, "codex", nil)
	if rc != 0 {
		t.Fatalf("rc = %d:\n%s", rc, errs)
	}
	if *starts != 0 || *stopped != 0 {
		t.Fatalf("broker starts = %d, stops = %d; want none with the agent store\n%s", *starts, *stopped, errs)
	}
	const notice = "yolo config set mcp_sign_in_store file --user"
	if !strings.Contains(errs, "MCP sign-ins") || !strings.Contains(errs, notice) {
		t.Fatalf("the launch does not print the MA-D20 notice naming %q:\n%s", notice, errs)
	}
}

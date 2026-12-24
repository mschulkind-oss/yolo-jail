package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

// registerMCPServerOnce adds the host-only [mcp_servers.<name>] registration (sign_in = "once", no
// auth_service) to the fixture's user config: the only servers an mcp_servers grant may name (GS-D5).
func registerMCPServerOnce(t *testing.T, userConfig, name string) {
	t.Helper()
	body, err := os.ReadFile(userConfig)
	if err != nil {
		t.Fatal(err)
	}
	reg := "\n[mcp_servers." + name + "]\nurl = \"https://mcp." + name + ".example.com/mcp\"\nsign_in = \"once\"\n"
	if err := os.WriteFile(userConfig, append(body, []byte(reg)...), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestAllowMCPServersWritesCeilingAndChainsTheGate pins `yolo allow mcp_servers on_request <srv>`:
// the write lands in [allow.mcp_servers.on_request], and a host allow offers the workspace's approval
// through the one gate.
func TestAllowMCPServersWritesCeilingAndChainsTheGate(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "")
	registerMCPServerOnce(t, fx.userConfig, "srv-a")
	gate := recordAllowGate(t, true)

	rc, out, errs := captureStd(t, func() int {
		return registry["allow"]([]string{"allow", "mcp_servers", "on_request", "srv-a"})
	})
	if rc != 0 {
		t.Fatalf("allow rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	if got := readFile(t, fx.userConfig); !strings.Contains(got, `on_request = ["srv-a"]`) {
		t.Fatalf("user config lacks the ceiling entry:\n%s", got)
	}
	if gate.calls != 1 || gate.workspace != fx.workspace {
		t.Fatalf("approval gate calls=%d workspace=%q, want 1 for %q", gate.calls, gate.workspace, fx.workspace)
	}
}

// An unregistered server, or one bound to an auth_service, is refused before anything is written,
// naming the step that makes it grantable; a bad level is refused with the usage.
func TestAllowMCPServersRefusesUngrantableAndBadLevel(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "")
	before := readFile(t, fx.userConfig)

	rc, _, errs := captureStd(t, func() int {
		return registry["allow"]([]string{"allow", "mcp_servers", "on_request", "srv-a"})
	})
	if rc != 1 || !strings.Contains(errs, "yolo config set mcp_servers.srv-a.sign_in once --user") {
		t.Fatalf("unregistered rc=%d stderr=%q", rc, errs)
	}
	rc, _, errs = captureStd(t, func() int {
		return registry["allow"]([]string{"allow", "mcp_servers", "sometimes", "srv-a"})
	})
	if rc != 2 || !strings.Contains(errs, "always, on_request, or never") {
		t.Fatalf("bad level rc=%d stderr=%q", rc, errs)
	}
	if readFile(t, fx.userConfig) != before {
		t.Fatal("a refused allow wrote the user config")
	}
}

// `yolo request mcp_servers <srv>` writes [requests].mcp_servers in the project file and names
// the host step; an ungrantable server is refused.
func TestRequestMCPServersWritesProjectRequest(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "")
	registerMCPServerOnce(t, fx.userConfig, "srv-a")
	userBefore := readFile(t, fx.userConfig)

	rc, out, errs := captureStd(t, func() int {
		return registry["request"]([]string{"request", "mcp_servers", "srv-a"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	if got := readFile(t, fx.project); !strings.Contains(got, `mcp_servers = ["srv-a"]`) {
		t.Fatalf("project file lacks the request:\n%s", got)
	}
	if readFile(t, fx.userConfig) != userBefore {
		t.Fatal("yolo request edited the user config")
	}

	rc, _, errs = captureStd(t, func() int {
		return registry["request"]([]string{"request", "mcp_servers", "srv-b"})
	})
	if rc != 1 || !strings.Contains(errs, "yolo config set mcp_servers.srv-b.sign_in once --user") {
		t.Fatalf("ungrantable request rc=%d stderr=%q", rc, errs)
	}
}

// TestMCPServerRequestToGrantEndToEnd pins the whole path: `yolo request mcp_servers` writes the
// workspace's request, `yolo allow mcp_servers on_request` writes the user's ceiling and chains into
// the gate, and the gate's approval (config.RecordApproval) persists the record so the resolved grant
// moves from absent to present. Deleting the WriteApprovedMCPServers call fails the second half.
func TestMCPServerRequestToGrantEndToEnd(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "")
	registerMCPServerOnce(t, fx.userConfig, "srv-a")
	recordAllowGate(t, true)

	if rc, _, errs := captureStd(t, func() int {
		return registry["request"]([]string{"request", "mcp_servers", "srv-a"})
	}); rc != 0 {
		t.Fatalf("request rc=%d stderr=%q", rc, errs)
	}
	if rc, _, errs := captureStd(t, func() int {
		return registry["allow"]([]string{"allow", "mcp_servers", "on_request", "srv-a"})
	}); rc != 0 {
		t.Fatalf("allow rc=%d stderr=%q", rc, errs)
	}

	resolve := func() []string {
		t.Helper()
		userCfg, err := config.UserScopeConfig(false, func(string) {})
		if err != nil {
			t.Fatal(err)
		}
		wsCfg, err := config.LoadWorkspaceConfig(fx.workspace, true, func(string) {})
		if err != nil {
			t.Fatal(err)
		}
		approved, err := config.ReadApprovedMCPServers(fx.workspace)
		if err != nil {
			t.Fatal(err)
		}
		res, err := config.ResolveMCPServerGrants(userCfg, wsCfg, approved)
		if err != nil {
			t.Fatal(err)
		}
		return res.Granted
	}
	if slices.Contains(resolve(), "srv-a") {
		t.Fatal("srv-a granted before approval")
	}

	wsCfg, err := config.LoadWorkspaceConfig(fx.workspace, true, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if err := config.RecordApproval(fx.workspace, wsCfg, nil); err != nil {
		t.Fatalf("RecordApproval: %v", err)
	}
	if got := resolve(); !slices.Contains(got, "srv-a") {
		t.Fatalf("srv-a not granted after approval: granted = %v", got)
	}
}

// `yolo allow mcp_servers` writes the user file that declares [mcp_servers.<server>], not a
// symlinked fragment that only holds an unrelated [allow] table. This pins the target choice.
func TestAllowMCPServersWritesTheFileDeclaringTheServer(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.git]\nalways = [\"read\"]\n")
	local := filepath.Join(filepath.Dir(fx.fragment), "local-mcp.toml")
	if err := os.WriteFile(local, []byte("[mcp_servers.srv-a]\nurl = \"https://mcp.srv-a.example.com/mcp\"\nsign_in = \"once\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	recordAllowGate(t, true)

	rc, out, errs := captureStd(t, func() int {
		return registry["allow"]([]string{"allow", "mcp_servers", "on_request", "srv-a"})
	})
	if rc != 0 {
		t.Fatalf("allow rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	if got := readFile(t, local); !strings.Contains(got, `on_request = ["srv-a"]`) {
		t.Fatalf("the declaring file lacks the ceiling entry:\n%s", got)
	}
	if got := readFile(t, fx.fragment); strings.Contains(got, "mcp_servers") {
		t.Fatalf("the unrelated fragment took the mcp_servers ceiling:\n%s", got)
	}
}

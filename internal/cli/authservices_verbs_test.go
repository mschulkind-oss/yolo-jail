package cli

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

// registerAuthService adds the host-only [auth_services.<name>] registration to the fixture's user
// config, the only place a service may be registered.
func registerAuthService(t *testing.T, userConfig, name string) {
	t.Helper()
	body, err := os.ReadFile(userConfig)
	if err != nil {
		t.Fatal(err)
	}
	reg := "\n[auth_services." + name + "]\ntype = \"oauth2\"\nissuer = \"https://auth.example.com\"\n" +
		"client_id = \"cid-" + name + "\"\nclient_secret_file = \"~/.config/yolo-jail/secrets/" + name + ".secret\"\nscopes = [\"read\"]\n"
	if err := os.WriteFile(userConfig, append(body, []byte(reg)...), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestAllowAuthServicesWritesCeilingAndChainsTheGate pins `yolo allow auth_services on_request
// <service>`: the write lands in the user's [allow.auth_services.on_request], and a host allow
// offers the workspace's approval through the one gate (allowApprovalGate), which is what then
// records the grant (config.WriteApprovedAuthServices, pinned in the config package).
func TestAllowAuthServicesWritesCeilingAndChainsTheGate(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "")
	registerAuthService(t, fx.userConfig, "svc-a")
	gate := recordAllowGate(t, true)

	rc, out, errs := captureStd(t, func() int {
		return registry["allow"]([]string{"allow", "auth_services", "on_request", "svc-a"})
	})
	if rc != 0 {
		t.Fatalf("allow rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	if got := readFile(t, fx.userConfig); !strings.Contains(got, `on_request = ["svc-a"]`) {
		t.Fatalf("user config lacks the ceiling entry:\n%s", got)
	}
	if gate.calls != 1 || gate.workspace != fx.workspace {
		t.Fatalf("approval gate calls=%d workspace=%q, want 1 for %q", gate.calls, gate.workspace, fx.workspace)
	}
}

// An unregistered service is refused before anything is written, naming the host command that
// registers it, and a bad level is refused with the usage.
func TestAllowAuthServicesRefusesUnregisteredAndBadLevel(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "")
	before := readFile(t, fx.userConfig)

	rc, _, errs := captureStd(t, func() int {
		return registry["allow"]([]string{"allow", "auth_services", "on_request", "svc-a"})
	})
	if rc != 1 || !strings.Contains(errs, "yolo config set auth_services.svc-a.type oauth2 --user") {
		t.Fatalf("unregistered rc=%d stderr=%q", rc, errs)
	}
	rc, _, errs = captureStd(t, func() int {
		return registry["allow"]([]string{"allow", "auth_services", "sometimes", "svc-a"})
	})
	if rc != 2 || !strings.Contains(errs, "always, on_request, or never") {
		t.Fatalf("bad level rc=%d stderr=%q", rc, errs)
	}
	if readFile(t, fx.userConfig) != before {
		t.Fatal("a refused allow wrote the user config")
	}
}

// `yolo request auth_services <service>` writes [requests].auth_services in the project file,
// runs the post-write check, and names `yolo config apply`; an unregistered service is refused.
func TestRequestAuthServicesWritesProjectRequest(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "")
	registerAuthService(t, fx.userConfig, "svc-a")
	userBefore := readFile(t, fx.userConfig)

	rc, out, errs := captureStd(t, func() int {
		return registry["request"]([]string{"request", "auth_services", "svc-a"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	if got := readFile(t, fx.project); !strings.Contains(got, `auth_services = ["svc-a"]`) {
		t.Fatalf("project file lacks the request:\n%s", got)
	}
	if !strings.Contains(out, "yolo config apply") {
		t.Fatalf("the verb did not name the host step: %q", out)
	}
	if readFile(t, fx.userConfig) != userBefore {
		t.Fatal("yolo request edited the user config")
	}

	rc, _, errs = captureStd(t, func() int {
		return registry["request"]([]string{"request", "auth_services", "svc-b"})
	})
	if rc != 1 || !strings.Contains(errs, "yolo config set auth_services.svc-b.type oauth2 --user") {
		t.Fatalf("unregistered request rc=%d stderr=%q", rc, errs)
	}
}

// TestAuthServiceRequestToGrantEndToEnd pins the whole path the design names: `yolo request
// auth_services` writes the workspace's request, `yolo allow auth_services on_request` writes the
// user's ceiling and chains into the approval gate, the gate's approval (config.RecordApproval, the
// record-only half of `yolo config apply`) persists the record, and the launch's granted set
// (run.AuthServiceGrantsGranted, which reads resolvedAuthServiceGrants' path) moves from absent to
// present. Deleting the WriteApprovedAuthServices call in the approval path fails the second half.
func TestAuthServiceRequestToGrantEndToEnd(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "")
	registerAuthService(t, fx.userConfig, "svc-a")
	recordAllowGate(t, true)

	if rc, _, errs := captureStd(t, func() int {
		return registry["request"]([]string{"request", "auth_services", "svc-a"})
	}); rc != 0 {
		t.Fatalf("request rc=%d stderr=%q", rc, errs)
	}
	if rc, _, errs := captureStd(t, func() int {
		return registry["allow"]([]string{"allow", "auth_services", "on_request", "svc-a"})
	}); rc != 0 {
		t.Fatalf("allow rc=%d stderr=%q", rc, errs)
	}

	if slices.Contains(run.AuthServiceGrantsGranted(fx.workspace), "svc-a") {
		t.Fatal("svc-a granted before approval")
	}

	wsCfg, err := config.LoadWorkspaceConfig(fx.workspace, true, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if err := config.RecordApproval(fx.workspace, wsCfg, nil); err != nil {
		t.Fatalf("RecordApproval: %v", err)
	}
	if got := run.AuthServiceGrantsGranted(fx.workspace); !slices.Contains(got, "svc-a") {
		t.Fatalf("svc-a not granted after approval: granted = %v", got)
	}
}

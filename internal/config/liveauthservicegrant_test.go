package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// writeLiveUserConfig writes the user's TOML config with the given [allow.auth_services] body.
func writeLiveUserConfig(t *testing.T, body string) {
	t.Helper()
	p := paths.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// writeLiveWorkspaceConfig writes the workspace's own config (yolo-jail.toml) requesting services.
func writeLiveWorkspaceConfig(t *testing.T, workspace string, services ...string) {
	t.Helper()
	quoted := make([]string, 0, len(services))
	for _, s := range services {
		quoted = append(quoted, `"`+s+`"`)
	}
	body := "[requests]\nauth_services = [" + strings.Join(quoted, ", ") + "]\n"
	p := filepath.Join(workspace, "yolo-jail.toml")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestLiveAuthServiceGrantIsolatesWorkspacesAndRevokesImmediately pins c1 and c3: two workspaces
// with the same request see only their own approval, and an `yolo config apply` that prunes the
// approval or the user's ceiling refuses the next live resolution with no relaunch.
func TestLiveAuthServiceGrantIsolatesWorkspacesAndRevokesImmediately(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	wsA := filepath.Join(home, "ws-a")
	wsB := filepath.Join(home, "ws-b")
	writeLiveUserConfig(t, `{"allow":{"auth_services":{"on_request":["svc-a"]}}}`)
	writeLiveWorkspaceConfig(t, wsA, "svc-a")
	writeLiveWorkspaceConfig(t, wsB, "svc-a")

	if err := LiveAuthServiceGrant(wsA, "svc-a"); err == nil || !strings.Contains(err.Error(), "not granted") {
		t.Fatalf("unapproved workspace granted live: %v", err)
	}
	if err := WriteApprovedAuthServices(wsA, []string{"svc-a"}); err != nil {
		t.Fatal(err)
	}
	if err := LiveAuthServiceGrant(wsA, "svc-a"); err != nil {
		t.Fatalf("approved workspace refused live: %v", err)
	}
	if err := LiveAuthServiceGrant(wsB, "svc-a"); err == nil {
		t.Fatal("approval of workspace A leaked into workspace B")
	}

	// Revocation by `yolo config apply` (the gate prunes the record) is immediate.
	if err := WriteApprovedAuthServices(wsA, nil); err != nil {
		t.Fatal(err)
	}
	if err := LiveAuthServiceGrant(wsA, "svc-a"); err == nil {
		t.Fatal("revoked approval still granted live")
	}

	// Withdrawing the user's ceiling is immediate too, even with the record still present.
	if err := WriteApprovedAuthServices(wsA, []string{"svc-a"}); err != nil {
		t.Fatal(err)
	}
	writeLiveUserConfig(t, `{"allow":{"auth_services":{"on_request":[]}}}`)
	if err := LiveAuthServiceGrant(wsA, "svc-a"); err == nil {
		t.Fatal("service withdrawn from allow.auth_services still granted live")
	}
}

// TestLiveAuthServiceGrantFailsClosed pins fail-closed: no workspace, a corrupt approval record,
// or an unreadable user config never yields a grant.
func TestLiveAuthServiceGrantFailsClosed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := filepath.Join(home, "ws")
	writeLiveUserConfig(t, `{"allow":{"auth_services":{"on_request":["svc-a"]}}}`)
	writeLiveWorkspaceConfig(t, ws, "svc-a")

	if err := LiveAuthServiceGrant("", "svc-a"); err == nil {
		t.Fatal("empty workspace granted")
	}
	if err := os.MkdirAll(filepath.Dir(ApprovalAuthServicesPath(ws)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ApprovalAuthServicesPath(ws), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := LiveAuthServiceGrant(ws, "svc-a"); err == nil {
		t.Fatal("corrupt approval record granted")
	}
	writeLiveUserConfig(t, `{"allow":`)
	if err := WriteApprovedAuthServices(ws, []string{"svc-a"}); err != nil {
		t.Fatal(err)
	}
	if err := LiveAuthServiceGrant(ws, "svc-a"); err == nil {
		t.Fatal("unreadable user config granted")
	}
}

package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// authServiceUserConfig writes a user config that registers the services and permits them
// on_request, under a fresh HOME, and returns the workspace the gate is run for.
func authServiceUserConfig(t *testing.T, onRequest ...string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	var list string
	for i, s := range onRequest {
		if i > 0 {
			list += ", "
		}
		list += `"` + s + `"`
	}
	body := "[allow.auth_services]\non_request = [" + list + "]\n"
	for _, s := range onRequest {
		body += "\n[auth_services." + s + "]\ntype = \"oauth2\"\nissuer = \"https://auth.example.com\"\n" +
			"client_id = \"cid-" + s + "\"\nclient_secret_file = \"~/.config/yolo-jail/secrets/" + s + ".secret\"\n" +
			"scopes = [\"read\"]\n"
	}
	path := paths.UserConfigDisplayPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(home, "ws")
}

// TestRecordApprovalPersistsAuthServiceGrantsAndPrunes pins the record-only path (RecordApproval,
// behind `yolo config apply --accept-config-changes` and host `yolo check`): a requested service
// the user permits on_request moves from pending to granted, and a service the workspace stops
// requesting is pruned from the record on re-approval. Deleting the WriteApprovedAuthServices call
// in authGrants.persist fails this test.
func TestRecordApprovalPersistsAuthServiceGrantsAndPrunes(t *testing.T) {
	ws := authServiceUserConfig(t, "svc-a", "svc-b")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	userCfg, err := UserScopeConfig(false, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	wsCfg := decode(t, `{"requests":{"auth_services":["svc-a","svc-b"]}}`)

	if err := CheckAuthServiceGrant(ws, userCfg, wsCfg, "svc-a"); err == nil {
		t.Fatal("svc-a granted before approval")
	}
	if err := RecordApproval(ws, wsCfg, nil); err != nil {
		t.Fatalf("RecordApproval: %v", err)
	}
	approved, err := ReadApprovedAuthServices(ws)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(approved, []string{"svc-a", "svc-b"}) {
		t.Fatalf("approved = %v, want svc-a and svc-b", approved)
	}
	if err := CheckAuthServiceGrant(ws, userCfg, wsCfg, "svc-a"); err != nil {
		t.Fatalf("svc-a refused after approval: %v", err)
	}

	// The workspace drops svc-b: re-approval prunes it from the record.
	if err := RecordApproval(ws, decode(t, `{"requests":{"auth_services":["svc-a"]}}`), nil); err != nil {
		t.Fatalf("RecordApproval after prune: %v", err)
	}
	approved, err = ReadApprovedAuthServices(ws)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(approved, []string{"svc-a"}) {
		t.Fatalf("after prune approved = %v, want [svc-a]", approved)
	}
}

// TestApproveConfigAndScopePersistsAuthServiceGrants pins the launch gate's path
// (ApproveConfigAndScope, which `yolo config apply` and a launch run): a non-interactive
// acceptance records the requested on_request services too.
func TestApproveConfigAndScopePersistsAuthServiceGrants(t *testing.T) {
	ws := authServiceUserConfig(t, "svc-a")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	wsCfg := decode(t, `{"requests":{"auth_services":["svc-a"]}}`)
	ok, _, err := ApproveConfigAndScope(ws, wsCfg, nil, false, true, nil)
	if err != nil || !ok {
		t.Fatalf("ApproveConfigAndScope ok=%v err=%v", ok, err)
	}
	approved, err := ReadApprovedAuthServices(ws)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(approved, []string{"svc-a"}) {
		t.Fatalf("gate did not persist svc-a: approved = %v", approved)
	}
}

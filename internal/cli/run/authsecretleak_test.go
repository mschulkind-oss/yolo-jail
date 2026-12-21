package run

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// Distinct, greppable seeds. Each is planted in host custody exactly where the
// production store keeps it: the refresh_token in records.json under the host-only
// service-auth dir, the client_secret in the 0600 client_secret_file the auth_service
// config points at. Neither may appear in any artifact a launch writes.
const (
	seedClientSecret = "SEEDSECRET-cs-4f81c2a7e9d03b65"
	seedRefreshToken = "SEEDREFRESH-rt-9b27d0e4a1c85f36"
	seedAccessToken  = "SEEDACCESS-at-6c15e8f2b0d479a3"
)

// seedHostCustody plants the distinct client_secret and refresh_token for an approved
// auth_service "svc" and returns after proving both are really on disk in host custody.
func seedHostCustody(t *testing.T, home string) {
	t.Helper()
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	secDir := filepath.Join(cfgDir, "secrets")
	if err := os.MkdirAll(secDir, 0o700); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(secDir, "svc.secret")
	if err := os.WriteFile(secretFile, []byte(seedClientSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := `{
  "packs": ["claude"],
  "auth_services": {"svc": {
    "type": "oauth2",
    "issuer": "https://auth.example.com",
    "client_id": "cid-svc",
    "client_secret_file": "` + secretFile + `",
    "resource": "https://api.example.com"
  }}
}
`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := mcpauth.NewServiceCustodyStore(paths.ServiceAuthDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WithLock(func(f *mcpauth.ServiceCustodyFile) error {
		f.Version = 1
		f.Records = append(f.Records, mcpauth.ServiceRecord{
			Service: "svc", Generation: 1, State: "live",
			AccessToken: seedAccessToken, RefreshToken: seedRefreshToken,
			ExpiresAtMS: 1, LifetimeMS: 1,
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(paths.ServiceAuthDir(), "records.json"))
	if err != nil || !strings.Contains(string(raw), seedRefreshToken) {
		t.Fatalf("seeded refresh_token is not in host custody: %v", err)
	}
	if got, err := os.ReadFile(secretFile); err != nil || !strings.Contains(string(got), seedClientSecret) {
		t.Fatalf("seeded client_secret is not in its host file: %v", err)
	}
}

// TestAuthServiceSecretsNeverReachLaunchArtifacts drives the production launch (Run) with
// an approved auth_service whose client_secret and refresh_token are in host custody, then
// asserts each named artifact exists and holds neither seed.
func TestAuthServiceSecretsNeverReachLaunchArtifacts(t *testing.T) {
	home := packHome(t)
	seedHostCustody(t, home)
	ws := t.TempDir()
	if err := config.WriteApprovedAuthServices(ws, []string{"svc"}); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "macos-user", &stdout, &stderr, nil)
	o.MacosUserRun = func(*jsonx.OrderedMap, string, []string, []string, string, string, macosuser.HomeOverlay, macosuser.HostContext, bool, *jsonx.OrderedMap, []packload.BlockedTool, macosuser.JailDaemons) int {
		return 0
	}
	if rc := Run(*o); rc != 0 {
		t.Fatalf("Run() = %d\nstderr:\n%s", rc, stderr.String())
	}

	// Every artifact a launch writes that could plausibly carry config or custody text.
	// Each named artifact must exist on disk: a walk over whatever happens to exist would
	// pass vacuously if the launch wrote nothing.
	artifacts := map[string]string{
		"launch.log":                 filepath.Join(ws, ".yolo", "logs", LaunchLogName),
		"assembled config":           config.WorkspaceAssembledConfigPath(ws, "seatbelt-yolo-account"),
		"assembled origins":          config.WorkspaceAssembledOriginsPath(ws, "seatbelt-yolo-account"),
		"boot config snapshot":       filepath.Join(ws, ".yolo", "setups", "seatbelt-yolo-account", "config-boot.json"),
		"approval snapshot":          config.ApprovalSnapshotPath(ws),
		"rendered claude CLAUDE.md":  renderedAgentFile(t, ".claude", "CLAUDE.md"),
		"rendered yolo config.toml":  renderedAgentFile(t, ".config", "yolo-jail", "config.toml"),
		"rendered provider-keys env": filepath.Join(ws, ".yolo", "setups", "seatbelt-yolo-account", "home", ".config", "yolo-agent-env", "provider-keys", "claude.sh"),
	}
	for name, p := range artifacts {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("named artifact %q missing at %s: %v", name, p, err)
		}
	}
	for name, p := range artifacts {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("reading %s: %v", name, err)
		}
		for _, seed := range []string{seedClientSecret, seedRefreshToken, seedAccessToken} {
			if n := strings.Count(string(b), seed); n != 0 {
				t.Errorf("%s contains seed %q %d time(s)", name, seed, n)
			}
		}
	}

}

// renderedAgentFile returns the path of a file the launch rendered into the agent's
// home overlay (under paths.GlobalStorage agents/<launch>/...), found by its suffix so the
// test does not hard-code the launch's generated directory name.
func renderedAgentFile(t *testing.T, parts ...string) string {
	t.Helper()
	root := filepath.Join(paths.GlobalStorage(), "agents")
	want := filepath.Join(parts...)
	var found string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, string(filepath.Separator)+want) {
			found = p
		}
		return nil
	})
	if found == "" {
		t.Fatalf("no rendered %s under %s", want, root)
	}
	return found
}

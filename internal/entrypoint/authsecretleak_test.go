package entrypoint

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// Distinct seeds planted in host custody for an approved auth_service. boot.log is written
// inside the jail from the entrypoint's own environment and warnings; neither seed may reach it.
const (
	seedBootClientSecret = "SEEDSECRET-cs-4f81c2a7e9d03b65"
	seedBootRefreshToken = "SEEDREFRESH-rt-9b27d0e4a1c85f36"
	seedBootAccessToken  = "SEEDACCESS-at-6c15e8f2b0d479a3"
)

// TestAuthServiceSecretsNeverReachBootLog drives the production boot-log path (attachBootLog,
// the same writer every boot uses) while host custody holds the seeded client_secret and
// refresh_token, then asserts boot.log exists and holds neither seed.
func TestAuthServiceSecretsNeverReachBootLog(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	secDir := filepath.Join(home, ".config", "yolo-jail", "secrets")
	if err := os.MkdirAll(secDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secDir, "svc.secret"), []byte(seedBootClientSecret+"\n"), 0o600); err != nil {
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
			AccessToken: seedBootAccessToken, RefreshToken: seedBootRefreshToken,
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	ws := t.TempDir()
	e := &Env{Workspace: ws, Vars: map[string]string{
		"YOLO_VERSION":       "0.8.0+test",
		"YOLO_HOST_LOOPBACK": "requested",
	}}
	var term bytes.Buffer
	blog := attachBootLog(e, &term)
	e.warn("Warning: auth_service svc is granted")
	blog.finish(nil)

	logPath := BootLogPath(ws)
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("named artifact boot.log missing at %s: %v", logPath, err)
	}
	if !strings.Contains(string(b), "boot complete") {
		t.Fatalf("boot.log was not written by the production path:\n%s", b)
	}
	for _, seed := range []string{seedBootClientSecret, seedBootRefreshToken, seedBootAccessToken} {
		if n := strings.Count(string(b), seed); n != 0 {
			t.Errorf("boot.log contains seed %q %d time(s)", seed, n)
		}
	}
}

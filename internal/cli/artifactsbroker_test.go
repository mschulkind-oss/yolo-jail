package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

// jailArtifactBroker is a jail process with a published artifact broker: its endpoint file, the
// broker's host-side store root, and the digest of its one public artifact, "weights".
func jailArtifactBroker(t *testing.T, tiers sharedartifacts.TierConfig) (endpoint, digest string) {
	t.Helper()
	payload := []byte("weights")
	sum := sha256.Sum256(payload)
	digest = hex.EncodeToString(sum[:])
	st := sharedartifacts.NewStore(tiers)
	st.Fetch = func(_ context.Context, _ string, dst io.Writer) error {
		_, err := dst.Write(payload)
		return err
	}
	b := sharedartifacts.NewBroker(st, tiers, nil, []sharedartifacts.DeclaredArtifact{
		{Ref: "weights", URL: "https://example.com/w", SHA256: digest, Format: sharedartifacts.FormatRaw,
			Mode: sharedartifacts.ModeRO, TrustClass: sharedartifacts.TrustPublic},
	})
	b.JailID, b.JailFacing = "jail-1", true
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	endpoint = filepath.Join(dir, "shared-artifacts.endpoint")
	srv, err := sharedartifacts.StartLoopbackTLSBroker(context.Background(), endpoint, "127.0.0.1", b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return endpoint, digest
}

// artifactsCommand is `yolo artifacts <args>` from the top: its exit code and what it printed.
func artifactsCommand(t *testing.T, args ...string) (rc int, out, errOut string) {
	t.Helper()
	out, errOut = captureStdio(t, func() { rc = runArtifacts(append([]string{"artifacts"}, args...)) })
	return rc, out, errOut
}

// THE WHOLE COMMAND in a jail: the endpoint decides, the config is not needed, and the path is the
// jail's.
func TestArtifactsInAJailAskTheBroker(t *testing.T) {
	hostRoot := t.TempDir()
	endpoint, digest := jailArtifactBroker(t, sharedartifacts.TierConfig{DefaultRoot: hostRoot})
	t.Setenv("HOME", t.TempDir())
	t.Setenv("YOLO_VERSION", "9.9.9")
	t.Setenv(paths.SharedArtifactsEndpointEnv, endpoint)
	t.Chdir(t.TempDir())
	if err := os.WriteFile("yolo-jail.jsonc", []byte(`{"artifacts":[`), 0o644); err != nil {
		t.Fatal(err)
	}

	want := paths.JailSharedArtifactsDir + "/sha256/" + digest
	rc, out, errOut := artifactsCommand(t, "ensure", "weights")
	if rc != 0 || !strings.Contains(out, want) || strings.Contains(out, hostRoot) {
		t.Fatalf("ensure = %d\n%s%s\nwant %s and no host path", rc, out, errOut, want)
	}
	rc, out, _ = artifactsCommand(t, "ensure", "weights", "--json")
	var ensured struct {
		Ref, Digest string
		CacheHit    bool                         `json:"cache_hit"`
		Exposure    sharedartifacts.ExposeResult `json:"exposure"`
	}
	if err := json.Unmarshal([]byte(out), &ensured); rc != 0 || err != nil || ensured.Ref != "weights" ||
		ensured.Digest != digest || !ensured.CacheHit || ensured.Exposure.Path != want {
		t.Errorf("ensure --json = %d %v %s", rc, err, out)
	}
	for _, sub := range []string{"list", "ls"} {
		rc, out, errOut = artifactsCommand(t, sub, "--json")
		var listed struct {
			Catalogs  []any              `json:"catalogs"`
			Artifacts []artifactListItem `json:"artifacts"`
		}
		if err := json.Unmarshal([]byte(out), &listed); rc != 0 || err != nil || listed.Catalogs == nil ||
			len(listed.Artifacts) != 1 || listed.Artifacts[0].Ref != "weights" || !listed.Artifacts[0].Cached {
			t.Errorf("%s --json = %d %v %s%s", sub, rc, err, out, errOut)
		}
	}
	rc, _, errOut = artifactsCommand(t, "ensure", "weights", "--target", "/etc/placed")
	if rc != 1 || !strings.Contains(errOut, "yolo artifacts ensure weights` on the host") {
		t.Errorf("ensure --target = %d %s, want the broker's refusal", rc, errOut)
	}

	// Without an endpoint, and on a host with one in the environment, the command reads the config.
	local := `{"artifacts":[{"ref":"local","url":"https://example.com/l","sha256":"` + digest + `"}]}`
	if err := os.WriteFile("yolo-jail.jsonc", []byte(local), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, env := range [][2]string{{"9.9.9", ""}, {"", endpoint}} {
		t.Setenv("YOLO_VERSION", env[0])
		t.Setenv(paths.SharedArtifactsEndpointEnv, env[1])
		if rc, out, errOut := artifactsCommand(t, "list"); rc != 0 || !strings.Contains(out, "local") || strings.Contains(out, "weights") {
			t.Errorf("version %q, endpoint %q: list = %d\n%s%s", env[0], env[1], rc, out, errOut)
		}
	}
}

func TestAnArtifactBrokerThatIsGoneIsAnErrorWithANextStep(t *testing.T) {
	var out, errw bytes.Buffer
	opts := artifactsCLIOptions{BrokerEndpoint: filepath.Join(t.TempDir(), "gone.endpoint")}
	if rc := artifactsMain([]string{"ensure", "weights"}, &out, &errw, opts); rc != 1 || out.Len() != 0 ||
		!strings.Contains(errw.String(), "yolo config apply") {
		t.Errorf("rc=%d out=%q err=%q", rc, out.String(), errw.String())
	}
}

func TestJailArtifactPathFollowsTheTierMounts(t *testing.T) {
	for tier, want := range map[sharedartifacts.TierName]string{
		sharedartifacts.TierDefault: paths.JailSharedArtifactsDir + "/sha256/d",
		sharedartifacts.TierFast:    paths.JailSharedArtifactsDir + "/fast/sha256/d",
		sharedartifacts.TierCold:    paths.JailSharedArtifactsDir + "/cold/sha256/d",
	} {
		if got := jailArtifactPath(tier, "d"); got != want {
			t.Errorf("%s: %s, want %s", tier, got, want)
		}
	}
}

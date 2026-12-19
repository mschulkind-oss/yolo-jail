package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

func TestArtifactsDispatchAndHelp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	if _, ok := registry["artifacts"]; !ok {
		t.Fatal(`registry["artifacts"] missing from dispatch.go`)
	}
	var out, errw bytes.Buffer
	rc := artifactsMain([]string{"--help"}, &out, &errw, artifactsCLIOptions{})
	if rc != 0 {
		t.Fatalf("artifacts --help rc = %d, stderr=%s", rc, errw.String())
	}
	if !strings.Contains(out.String(), "yolo artifacts <subcommand>") {
		t.Fatalf("unexpected help output: %s", out.String())
	}
	if dispatchNative("artifacts", []string{"artifacts", "--help"}) != 0 {
		t.Fatal("dispatchNative(artifacts --help) returned non-zero")
	}
}

func TestArtifactsTiersListStatusJSON(t *testing.T) {
	tmp := t.TempDir()
	defaultRoot := filepath.Join(tmp, "artifacts-default")
	fastRoot := filepath.Join(tmp, "artifacts-fast")
	tiers := sharedartifacts.TierConfig{
		DefaultRoot: defaultRoot,
		FastRoot:    fastRoot,
	}

	payload := []byte("shared-artifact-payload-bytes")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])

	st := sharedartifacts.NewStore(tiers)
	st.Fetch = func(_ context.Context, _ string, dst io.Writer) error {
		_, err := dst.Write(payload)
		return err
	}

	opts := artifactsCLIOptions{
		Tiers:      tiers,
		Store:      st,
		ConsumerID: "/workspace/app-a",
		Catalogs: []config.ArtifactCatalogConfig{
			{
				Name:       "android",
				URL:        "https://artifacts.example.com/catalog.json",
				TrustClass: sharedartifacts.TrustPublic,
			},
		},
		Artifacts: []config.ArtifactConfig{
			{
				Ref:        "android/sysimg@34",
				URL:        "https://artifacts.example.com/sysimg.bin",
				SHA256:     digest,
				Format:     sharedartifacts.FormatRaw,
				Mode:       sharedartifacts.ModeRO,
				TrustClass: sharedartifacts.TrustPublic,
			},
		},
	}

	// 1. tiers --json
	var out, errw bytes.Buffer
	if rc := artifactsMain([]string{"tiers", "--json"}, &out, &errw, opts); rc != 0 {
		t.Fatalf("tiers --json rc=%d err=%s", rc, errw.String())
	}
	var tiersResp struct {
		Tiers []sharedartifacts.TierCapability `json:"tiers"`
	}
	if err := json.Unmarshal(out.Bytes(), &tiersResp); err != nil {
		t.Fatalf("unmarshal tiers --json: %v\nraw=%s", err, out.String())
	}
	if len(tiersResp.Tiers) != 2 {
		t.Fatalf("expected 2 tiers, got %d", len(tiersResp.Tiers))
	}

	// 2. list --json (before ensure -> cached=false)
	out.Reset()
	errw.Reset()
	if rc := artifactsMain([]string{"list", "--json"}, &out, &errw, opts); rc != 0 {
		t.Fatalf("list --json rc=%d err=%s", rc, errw.String())
	}
	var listResp struct {
		Catalogs  []config.ArtifactCatalogConfig `json:"catalogs"`
		Artifacts []artifactListItem             `json:"artifacts"`
	}
	if err := json.Unmarshal(out.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal list --json: %v", err)
	}
	if len(listResp.Catalogs) != 1 || len(listResp.Artifacts) != 1 || listResp.Artifacts[0].Cached {
		t.Fatalf("unexpected initial list --json: %+v", listResp)
	}

	// 3. ensure --mode ro --json
	out.Reset()
	errw.Reset()
	if rc := artifactsMain([]string{"ensure", "android/sysimg@34", "--mode", "ro", "--json"}, &out, &errw, opts); rc != 0 {
		t.Fatalf("ensure ro --json rc=%d err=%s", rc, errw.String())
	}
	var ensureResp struct {
		Ref        string                       `json:"ref"`
		Digest     string                       `json:"digest"`
		TrustClass sharedartifacts.TrustClass   `json:"trust_class"`
		SizeBytes  int64                        `json:"size_bytes"`
		Exposure   sharedartifacts.ExposeResult `json:"exposure"`
	}
	if err := json.Unmarshal(out.Bytes(), &ensureResp); err != nil {
		t.Fatalf("unmarshal ensure --json: %v", err)
	}
	if ensureResp.Digest != digest || ensureResp.Exposure.Mode != sharedartifacts.ModeRO {
		t.Fatalf("unexpected ensure response: %+v", ensureResp)
	}

	// 4. status --json (after ensure -> 1 cached artifact)
	out.Reset()
	errw.Reset()
	if rc := artifactsMain([]string{"status", "--json"}, &out, &errw, opts); rc != 0 {
		t.Fatalf("status --json rc=%d err=%s", rc, errw.String())
	}
	var statusResp artifactStatusPayload
	if err := json.Unmarshal(out.Bytes(), &statusResp); err != nil {
		t.Fatalf("unmarshal status --json: %v", err)
	}
	if len(statusResp.Artifacts) != 1 || statusResp.TotalBytes != int64(len(payload)) {
		t.Fatalf("unexpected status --json: %+v", statusResp)
	}
}

func TestArtifactsEnsureCowRefusalAndAllowFullCopy(t *testing.T) {
	tmp := t.TempDir()
	defaultRoot := filepath.Join(tmp, "artifacts-default")
	tiers := sharedartifacts.TierConfig{
		DefaultRoot: defaultRoot,
	}

	payload := []byte("0123456789abcdef-cow-test")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])

	st := sharedartifacts.NewStore(tiers)
	st.Fetch = func(_ context.Context, _ string, dst io.Writer) error {
		_, err := dst.Write(payload)
		return err
	}

	targetDir := filepath.Join(tmp, "workspace", "exposed")
	opts := artifactsCLIOptions{
		Tiers:      tiers,
		Store:      st,
		ConsumerID: "/workspace/android-app",
		Artifacts: []config.ArtifactConfig{
			{
				Ref:        "android/sysimg@34",
				URL:        "https://artifacts.example.com/sysimg.bin",
				SHA256:     digest,
				Format:     sharedartifacts.FormatRaw,
				Mode:       sharedartifacts.ModeCOW,
				Target:     targetDir,
				TrustClass: sharedartifacts.TrustPublic,
			},
		},
	}

	// Check whether this filesystem supports block cloning between defaultRoot and targetDir.
	caps, err := sharedartifacts.ProbeTierCapabilities(tiers, filepath.Dir(targetDir))
	if err != nil {
		t.Fatalf("ProbeTierCapabilities: %v", err)
	}

	var out, errw bytes.Buffer
	rc := artifactsMain([]string{"ensure", "android/sysimg@34", "--mode", "cow", "--target", targetDir, "--json"}, &out, &errw, opts)
	if len(caps) > 0 && caps[0].CopyOnWrite {
		// On btrfs/XFS/APFS, cow succeeds natively with cloned=true.
		if rc != 0 {
			t.Fatalf("expected native cow to succeed on %s, rc=%d err=%s", caps[0].Filesystem, rc, errw.String())
		}
		return
	}

	// On filesystems without block cloning, cow must fail closed naming byte cost and cloning-capable tiers.
	if rc == 0 {
		t.Fatalf("expected fail-closed cow refusal, got rc=0 stdout=%s", out.String())
	}
	errMsg := errw.String()
	for _, want := range []string{"25 bytes", "cloning-capable tiers", "--allow-full-copy"} {
		if !strings.Contains(errMsg, want) {
			t.Errorf("cow refusal missing %q: %s", want, errMsg)
		}
	}

	// Explicit --allow-full-copy opt-in succeeds and attributes bytes to ConsumerID.
	out.Reset()
	errw.Reset()
	rc = artifactsMain([]string{"ensure", "android/sysimg@34", "--mode", "cow", "--target", targetDir, "--allow-full-copy", "--json"}, &out, &errw, opts)
	if rc != 0 {
		t.Fatalf("ensure --allow-full-copy rc=%d err=%s", rc, errw.String())
	}
	var ensureResp struct {
		Exposure sharedartifacts.ExposeResult `json:"exposure"`
	}
	if err := json.Unmarshal(out.Bytes(), &ensureResp); err != nil {
		t.Fatalf("unmarshal allow-full-copy json: %v", err)
	}
	if !ensureResp.Exposure.FullCopy || ensureResp.Exposure.BytesCopied != int64(len(payload)) {
		t.Fatalf("unexpected allow-full-copy exposure: %+v", ensureResp.Exposure)
	}

	// Verify per-consumer storage attribution is surfaced in status --json.
	out.Reset()
	errw.Reset()
	if rc := artifactsMain([]string{"status", "--json"}, &out, &errw, opts); rc != 0 {
		t.Fatalf("status --json rc=%d err=%s", rc, errw.String())
	}
	var statusResp artifactStatusPayload
	if err := json.Unmarshal(out.Bytes(), &statusResp); err != nil {
		t.Fatalf("unmarshal status --json: %v", err)
	}
	usage, ok := statusResp.Consumers[opts.ConsumerID]
	if !ok || usage.BytesCopied != int64(len(payload)) || usage.Copies != 1 {
		t.Fatalf("expected consumer attribution for %q, got %+v", opts.ConsumerID, statusResp.Consumers)
	}
}

func TestArtifactsEnsurePrivateRefusal(t *testing.T) {
	opts := artifactsCLIOptions{
		Artifacts: []config.ArtifactConfig{
			{
				Ref:           "corp/weights@1",
				URL:           "https://corp.example.com/weights.bin",
				RequiresAuth:  true,
				TrustClass:    sharedartifacts.TrustPrivate,
				NeedsApproval: true,
			},
		},
	}
	var out, errw bytes.Buffer
	rc := artifactsMain([]string{"ensure", "corp/weights@1"}, &out, &errw, opts)
	if rc == 0 {
		t.Fatal("expected private artifact without approval to be refused")
	}
	if !strings.Contains(errw.String(), "yolo request") || !strings.Contains(errw.String(), "yolo allow") {
		t.Fatalf("expected refusal naming yolo request / yolo allow, got: %s", errw.String())
	}
}

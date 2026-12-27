package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

const validTestDigestA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
const validTestDigestB = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"

func TestValidateArtifactsAndCatalogs(t *testing.T) {
	ws := t.TempDir()

	t.Run("valid public catalog and digest-pinned artifact", func(t *testing.T) {
		cfg := decode(t, `{
			"artifact_catalogs": [
				{"name": "android", "url": "https://artifacts.example.com/catalog.json"}
			],
			"artifacts": [
				{
					"ref": "android/sysimg@34",
					"url": "https://artifacts.example.com/sysimg-34.tar.gz",
					"sha256": "`+validTestDigestA+`",
					"format": "tar.gz",
					"mode": "cow",
					"tier_hint": "fast",
					"target": "/workspace/sysimg"
				}
			]
		}`)
		errs, _ := ValidateConfig(cfg, ws, nil)
		for _, e := range errs {
			if strings.Contains(e, "artifact") {
				t.Fatalf("unexpected artifact validation error: %v", errs)
			}
		}

		cats, err := LoadArtifactCatalogs(cfg)
		if err != nil {
			t.Fatalf("LoadArtifactCatalogs: %v", err)
		}
		if len(cats) != 1 || cats[0].TrustClass != sharedartifacts.TrustPublic || cats[0].NeedsApproval {
			t.Fatalf("unexpected catalogs: %+v", cats)
		}

		arts, err := LoadArtifacts(cfg)
		if err != nil {
			t.Fatalf("LoadArtifacts: %v", err)
		}
		if len(arts) != 1 || arts[0].TrustClass != sharedartifacts.TrustPublic || arts[0].NeedsApproval {
			t.Fatalf("unexpected artifacts: %+v", arts)
		}
		if arts[0].Mode != sharedartifacts.ModeCOW || arts[0].TierHint != "fast" {
			t.Fatalf("unexpected mode/tier_hint: %+v", arts[0])
		}
	})

	t.Run("public artifact missing sha256 fails", func(t *testing.T) {
		cfg := decode(t, `{
			"artifacts": [
				{"ref": "android/sysimg@34", "url": "https://artifacts.example.com/sysimg-34.tar.gz"}
			]
		}`)
		errs, _ := ValidateConfig(cfg, ws, nil)
		joined := strings.Join(errs, "\n")
		if !strings.Contains(joined, "public artifact must be digest-pinned") {
			t.Fatalf("expected digest-pinned refusal, got: %v", errs)
		}
	})

	t.Run("conflicting duplicate digests fail closed", func(t *testing.T) {
		cfg := decode(t, `{
			"artifacts": [
				{"ref": "android/sysimg@34", "url": "https://artifacts.example.com/a.tar.gz", "sha256": "`+validTestDigestA+`"},
				{"ref": "android/sysimg@34", "url": "https://artifacts.example.com/b.tar.gz", "sha256": "`+validTestDigestB+`"}
			]
		}`)
		errs, _ := ValidateConfig(cfg, ws, nil)
		joined := strings.Join(errs, "\n")
		if !strings.Contains(joined, "conflicting sha256 digests") {
			t.Fatalf("expected conflicting digest error, got: %v", errs)
		}
		if _, err := LoadArtifacts(cfg); err == nil || !strings.Contains(err.Error(), "conflicting sha256 digests") {
			t.Fatalf("LoadArtifacts should fail closed on conflicting digests, got: %v", err)
		}
	})

	t.Run("matching duplicate digests collapse into one entry", func(t *testing.T) {
		cfg := decode(t, `{
			"artifacts": [
				{"ref": "android/sysimg@34", "url": "https://artifacts.example.com/a.tar.gz", "sha256": "`+validTestDigestA+`"},
				{"ref": "android/sysimg@34", "url": "https://artifacts.example.com/a.tar.gz", "sha256": "`+validTestDigestA+`"}
			]
		}`)
		arts, err := LoadArtifacts(cfg)
		if err != nil {
			t.Fatalf("LoadArtifacts: %v", err)
		}
		if len(arts) != 1 {
			t.Fatalf("expected collapsed 1 artifact, got %d", len(arts))
		}
	})

	t.Run("private artifact classification", func(t *testing.T) {
		cfg := decode(t, `{
			"artifacts": [
				{
					"ref": "corp/weights@1",
					"url": "https://corp.example.com/weights.bin",
					"sha256": "`+validTestDigestA+`",
					"requires_auth": true,
					"credential_ref": "corp-token"
				}
			]
		}`)
		arts, err := LoadArtifacts(cfg)
		if err != nil {
			t.Fatalf("LoadArtifacts: %v", err)
		}
		if len(arts) != 1 || arts[0].TrustClass != sharedartifacts.TrustPrivate || !arts[0].NeedsApproval {
			t.Fatalf("expected private classification requiring approval, got %+v", arts)
		}
	})

	t.Run("invalid mode format and tier_hint refused", func(t *testing.T) {
		cfg := decode(t, `{
			"artifacts": [
				{
					"ref": "a/b@1",
					"mode": "rw",
					"format": "rar",
					"tier_hint": "nvme",
					"unknown_key": true
				}
			]
		}`)
		errs, _ := ValidateConfig(cfg, ws, nil)
		joined := strings.Join(errs, "\n")
		for _, want := range []string{"invalid mode", "invalid format", "invalid tier_hint", "unknown_key"} {
			if !strings.Contains(joined, want) {
				t.Errorf("expected %q in errors, got: %v", want, errs)
			}
		}
	})
}

func TestWorkspaceConfigCannotNameHostFilesystemPathsForArtifacts(t *testing.T) {
	ws := t.TempDir()
	wsTOML := filepath.Join(ws, paths.WorkspaceConfigTOMLName)
	body := `
[[artifact_catalogs]]
name = "local"
url = "file:///host/secret/catalog.json"

[[artifacts]]
ref = "local/secret@1"
url = "/host/secret/weights.bin"
sha256 = "` + validTestDigestA + `"
tier_hint = "/mnt/nvme"
`
	if err := os.WriteFile(wsTOML, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := decode(t, `{
		"artifact_catalogs": [{"name": "local", "url": "file:///host/secret/catalog.json"}],
		"artifacts": [{"ref": "local/secret@1", "url": "/host/secret/weights.bin", "sha256": "`+validTestDigestA+`", "tier_hint": "/mnt/nvme"}]
	}`)
	errs, _ := ValidateConfig(cfg, ws, nil)
	joined := strings.Join(errs, "\n")
	if !strings.Contains(joined, "artifact_catalogs[0].url: workspace config can never name host filesystem paths") {
		t.Errorf("expected workspace artifact_catalogs host path refusal, got: %v", errs)
	}
	if !strings.Contains(joined, "artifacts[0].url: workspace config can never name host filesystem paths") {
		t.Errorf("expected workspace artifacts url host path refusal, got: %v", errs)
	}
	if !strings.Contains(joined, "artifacts[0].tier_hint: workspace config can never name host filesystem paths") {
		t.Errorf("expected workspace artifacts tier_hint host path refusal, got: %v", errs)
	}
}

func TestArtifactFormatTarZstRefusedAtConfigValidation(t *testing.T) {
	ws := t.TempDir()
	cfg := decode(t, `{
		"artifacts": [
			{"ref": "a/b@1", "url": "https://artifacts.example.com/b.tar.zst", "sha256": "`+validTestDigestA+`", "format": "tar.zst"}
		]
	}`)
	errs, _ := ValidateConfig(cfg, ws, nil)
	joined := strings.Join(errs, "\n")
	for _, want := range []string{"invalid format", "tar.zst is unsupported in v1"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in errors, got: %v", want, errs)
		}
	}
}

// The strict read a long-running host broker makes on each request: what a launch refuses, it refuses.
func TestLoadValidatedSharedArtifactsFailsClosed(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("HOME", t.TempDir())
	digest := strings.Repeat("a", 64)
	for _, c := range []struct{ name, config, want string }{
		{"valid", `{"artifacts":[{"ref":"x","url":"https://example.com/x","sha256":"` + digest + `"}]}`, ""},
		{"a host path", `{"artifacts":[{"ref":"x","url":"file:///etc/passwd","sha256":"` + digest + `"}]}`, "artifacts"},
		{"an unknown key", `{"artifacts":[{"ref":"x","url":"https://example.com/x","sha256":"` + digest + `","wat":1}]}`, "wat"},
		{"a bad catalog", `{"artifact_catalogs":[{"name":"c"}]}`, "artifact_catalogs"},
		{"a file that does not parse", `{"artifacts":[`, "yolo-jail"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ws := t.TempDir()
			if err := os.WriteFile(filepath.Join(ws, "yolo-jail.jsonc"), []byte(c.config), 0o644); err != nil {
				t.Fatal(err)
			}
			_, arts, err := LoadValidatedSharedArtifacts(ws)
			if c.want == "" {
				if err != nil || len(arts) != 1 || arts[0].Ref != "x" {
					t.Fatalf("got %+v, %v", arts, err)
				}
				return
			}
			if err == nil || len(arts) != 0 || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %+v, %v; want an error naming %q", arts, err, c.want)
			}
		})
	}
}

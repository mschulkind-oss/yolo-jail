package run

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/providerallowlist"
)

func loadFixturePackDir(t *testing.T, name, manifest string) *packload.Pack {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	p, probs := packload.LoadDir(dir, name)
	if p == nil || len(probs) != 0 {
		t.Fatalf("load fixture pack %s: %v", name, probs)
	}
	return p
}

func TestProviderModelAllowlistProducerThroughComposePackChannel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	awsAuth := officialPack(t, "aws-auth")
	bedrock := officialPack(t, "bedrock")
	pi := officialPack(t, "pi")
	codex := officialPack(t, "codex")
	wireBridge := officialPack(t, "wire-bridge")

	onlyPack := loadFixturePackDir(t, "company", `{
		"name": "company",
		"description": "d",
		"contributes": [
			{"kind": "models", "provider": "bedrock", "only": ["us.anthropic.claude-sonnet-4-5-20250929-v1:0"]}
		]
	}`)

	modelsPack := loadFixturePackDir(t, "base-models", `{
		"name": "base-models",
		"description": "d",
		"contributes": [
			{"kind": "models", "provider": "bedrock", "add": [
				{"id": "us.anthropic.claude-sonnet-4-5-20250929-v1:0", "vendor": "anthropic", "alias": "sonnet"},
				{"id": "us.anthropic.claude-3-5-haiku-20241022-v1:0", "vendor": "anthropic", "alias": "haiku"}
			]}
		]
	}`)

	seedRegion := func(t *testing.T) *jsonx.OrderedMap {
		t.Helper()
		v, err := jsonx.Decode([]byte(`{
			"providers": {
				"bedrock": {
					"region": "us-east-1"
				}
			},
			"profile": {"pi": "bedrock"}
		}`))
		if err != nil {
			t.Fatal(err)
		}
		return v.(*jsonx.OrderedMap)
	}

	writeSettingsSnapshot := func(t *testing.T, unnarrowed bool) *ownedSettingsSnapshot {
		t.Helper()
		p := filepath.Join(t.TempDir(), "settings.json")
		raw, _ := json.Marshal(map[string]any{"profile": "dev", "unnarrowed": unnarrowed})
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return &ownedSettingsSnapshot{path: p}
	}

	runProducer := func(t *testing.T, cfg *jsonx.OrderedMap, packs []*packload.Pack, unnarrowed bool) (*providerallowlist.LaunchInput, string) {
		t.Helper()
		loopholes.SetPackModules(packLoopholeModules(packs))
		t.Cleanup(func() { loopholes.SetPackModules(nil) })

		ws := t.TempDir()
		var stderr bytes.Buffer
		o := &Options{
			Workspace:            ws,
			Stdout:               &stderr,
			Stderr:               &stderr,
			runtime:              "podman",
			launchInputMountArgv: []string{"podman", "run", "-v", ws + ":/workspace"},
			settingsSnapshots:    map[string]*ownedSettingsSnapshot{"aws-auth": writeSettingsSnapshot(t, unnarrowed)},
		}
		fillDefaults(o)

		if _, err := o.composePackChannel(cfg, packs, hydrate(jsonx.NewOrderedMap())); err != nil {
			t.Fatalf("composePackChannel: %v", err)
		}
		var lp *loopholes.Loophole
		for _, cand := range loopholes.NewHostSet(loopholes.LaunchBlock(cfg)).All() {
			if cand != nil && cand.Name == "aws-auth" {
				lp = cand
				break
			}
		}
		if lp == nil {
			t.Fatal("aws-auth loophole not discovered")
		}
		cname := "yolo-allowlist-test"
		if !o.writeLaunchInput(lp, cname) {
			t.Fatalf("writeLaunchInput failed:\n%s", stderr.String())
		}
		path := o.launchInputFiles["aws-auth"]
		if path == "" {
			t.Fatal("writeLaunchInput recorded no path for aws-auth")
		}
		if report := o.launchInputReports["aws-auth"]; report != nil {
			report()
		}
		snap, err := providerallowlist.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", path, err)
		}
		o.removeLaunchInput("aws-auth", path, o.launchInputOwners["aws-auth"])
		return snap, stderr.String()
	}

	t.Run("pack only enforces set and discloses count and source", func(t *testing.T) {
		cfg := seedRegion(t)
		snap, out := runProducer(t, cfg, []*packload.Pack{pi, bedrock, awsAuth, modelsPack, onlyPack}, false)
		if !snap.Reached || !snap.Enforced {
			t.Fatalf("snap = %+v, want Reached=true Enforced=true", snap)
		}
		if len(snap.Models) != 1 || snap.Models[0] != "us.anthropic.claude-sonnet-4-5-20250929-v1:0" {
			t.Errorf("Models = %v, want [us.anthropic.claude-sonnet-4-5-20250929-v1:0]", snap.Models)
		}
		if !strings.Contains(out, "aws-auth: the credential admits 1 model(s)") || !strings.Contains(out, "pack company's only") {
			t.Errorf("disclosure missing count or source:\n%s", out)
		}
	})

	t.Run("user providers.bedrock.models_only enforces set (MA-D13)", func(t *testing.T) {
		cfg := seedRegion(t)
		provV, _ := cfg.Get("providers")
		bedV, _ := provV.(*jsonx.OrderedMap).Get("bedrock")
		bedV.(*jsonx.OrderedMap).Set("models_only", true)
		snap, out := runProducer(t, cfg, []*packload.Pack{pi, bedrock, awsAuth, modelsPack}, false)
		if !snap.Enforced || len(snap.Models) != 2 {
			t.Fatalf("snap = %+v, want Enforced=true with 2 models", snap)
		}
		if !strings.Contains(out, "providers.bedrock's list") || !strings.Contains(out, "pack base-models's add") {
			t.Errorf("disclosure missing providers.bedrock's list or contributing add pack:\n%s", out)
		}
	})

	t.Run("second agent with enforce_models off lifts set (MA-D3)", func(t *testing.T) {
		cfg := seedRegion(t)
		openPack := loadFixturePackDir(t, "openprof", `{
			"name": "openprof",
			"description": "d",
			"contributes": [
				{"kind": "profile", "name": "bedrock-open", "provider": "bedrock", "enforce_models": false}
			]
		}`)
		profV, _ := cfg.Get("profile")
		profV.(*jsonx.OrderedMap).Set("codex", "bedrock-open")
		snap, out := runProducer(t, cfg, []*packload.Pack{pi, codex, bedrock, awsAuth, wireBridge, modelsPack, onlyPack, openPack}, false)
		if !snap.Reached || snap.Enforced || snap.LiftedBy == nil {
			t.Fatalf("snap = %+v, want Reached=true Enforced=false LiftedBy!=nil", snap)
		}
		if !strings.Contains(out, "admits every model") || !strings.Contains(out, "codex") || !strings.Contains(out, "bedrock-open") {
			t.Errorf("lifted disclosure missing agent/profile:\n%s", out)
		}
	})

	t.Run("unnarrowed proceeds with unsuppressible warning naming role_arn (MA-D14)", func(t *testing.T) {
		cfg := seedRegion(t)
		snap, out := runProducer(t, cfg, []*packload.Pack{pi, bedrock, awsAuth, modelsPack, onlyPack}, true)
		if !snap.Enforced {
			t.Fatalf("snap = %+v, want Enforced=true", snap)
		}
		if !strings.Contains(out, "allow.aws-auth.unnarrowed = true") || !strings.Contains(out, "allow.aws-auth.role_arn") {
			t.Errorf("unnarrowed warning missing expected text:\n%s", out)
		}
	})

	t.Run("unlisted_background_models (codex) stays enforced with MA-D15 note", func(t *testing.T) {
		cfg := seedRegion(t)
		profV, _ := cfg.Get("profile")
		profV.(*jsonx.OrderedMap).Set("codex", "bedrock")
		snap, out := runProducer(t, cfg, []*packload.Pack{pi, codex, bedrock, awsAuth, wireBridge, modelsPack, onlyPack}, false)
		if !snap.Enforced {
			t.Fatalf("snap = %+v, want Enforced=true even with codex (MA-D15)", snap)
		}
		if !strings.Contains(out, "codex") || !strings.Contains(out, "unlisted_background_models") {
			t.Errorf("MA-D15 note missing:\n%s", out)
		}
	})
}

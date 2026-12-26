package check

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestProviderModelAllowlistReport(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	emb := packload.Embedded()
	loadOfficial := func(name string) *packload.Pack {
		for _, p := range emb {
			if p.Name == name {
				return p
			}
		}
		t.Fatalf("official pack %s not found", name)
		return nil
	}
	loadFixture := func(name, manifest string) *packload.Pack {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "pack.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		p, probs := packload.LoadDir(dir, name)
		if p == nil || len(probs) != 0 {
			t.Fatalf("load fixture %s: %v", name, probs)
		}
		return p
	}

	pi := loadOfficial("pi")
	bedrock := loadOfficial("bedrock")
	awsAuth := loadOfficial("aws-auth")
	modelsPack := loadFixture("base-models", `{
		"name": "base-models",
		"description": "d",
		"contributes": [
			{"kind": "models", "provider": "bedrock", "add": [
				{"id": "us.anthropic.claude-sonnet-4-5-20250929-v1:0", "vendor": "anthropic", "alias": "sonnet"}
			]}
		]
	}`)
	onlyPack := loadFixture("company", `{
		"name": "company",
		"description": "d",
		"contributes": [
			{"kind": "models", "provider": "bedrock", "only": ["us.anthropic.claude-sonnet-4-5-20250929-v1:0"]}
		]
	}`)

	restorePackModules := loopholes.SnapshotPackModules()
	loopholes.SetPackModules([]loopholes.PackModule{{
		Dir:              filepath.Join(awsAuth.Root, "loopholes", "aws-auth"),
		Pack:             "aws-auth",
		PackRoot:         awsAuth.Root,
		HostExecApproved: true,
	}})
	// Restore the set flag as well as the value: SetPackModules(nil) would leave the record
	// marked as recorded-but-empty, and later tests in this package would see no packs.
	t.Cleanup(restorePackModules)

	packs := []*packload.Pack{pi, bedrock, awsAuth, modelsPack, onlyPack}

	runReport := func(t *testing.T, rawCfg string) string {
		t.Helper()
		v, err := jsonx.Decode([]byte(rawCfg))
		if err != nil {
			t.Fatal(err)
		}
		merged := v.(*jsonx.OrderedMap)
		providers, err := packload.ComposeProviders(subMap(merged, "providers"), packs)
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := packload.ResolveProfiles(packs, nil, providers)
		if err != nil {
			t.Fatal(err)
		}
		pred := protocolPrediction{
			Ready:     true,
			Packs:     packs,
			Providers: providers,
			Resolved:  resolved,
			Sets:      map[string][]string{"pi": {"bedrock-bridge"}},
		}
		var buf bytes.Buffer
		r := newReporter(&buf, false)
		providerModelAllowlistReport(r, pred, merged)
		return buf.String()
	}

	t.Run("enforced reports count, source, and policy size", func(t *testing.T) {
		out := runReport(t, `{
			"providers": {"bedrock": {"region": "us-east-1"}},
			"loopholes": {"aws-auth": {"enabled": true, "settings": {"profile": "dev", "role_arn": "arn:aws:iam::111122223333:role/r"}}}
		}`)
		if !strings.Contains(out, "admits 1 model(s)") || !strings.Contains(out, "pack company's only") || !strings.Contains(out, "/2048 bytes]") {
			t.Errorf("unexpected report output:\n%s", out)
		}
	})

	t.Run("off switch on reports nothing for aws-auth", func(t *testing.T) {
		out := runReport(t, `{
			"providers": {"bedrock": {"region": "us-east-1"}},
			"allow": {"aws-auth": {"off": true, "profile": "dev", "role_arn": "arn:aws:iam::111122223333:role/r"}}
		}`)
		if strings.Contains(out, "Credential model allowlist") {
			t.Errorf("aws-auth is switched off but its model allowlist was reported:\n%s", out)
		}
	})

	t.Run("off switch off still reports aws-auth", func(t *testing.T) {
		out := runReport(t, `{
			"providers": {"bedrock": {"region": "us-east-1"}},
			"allow": {"aws-auth": {"off": false, "profile": "dev", "role_arn": "arn:aws:iam::111122223333:role/r"}}
		}`)
		if !strings.Contains(out, "admits 1 model(s)") {
			t.Errorf("aws-auth is on but its model allowlist was not reported:\n%s", out)
		}
	})

	t.Run("unnarrowed warns naming role_arn", func(t *testing.T) {
		out := runReport(t, `{
			"providers": {"bedrock": {"region": "us-east-1"}},
			"loopholes": {"aws-auth": {"enabled": true, "settings": {"profile": "dev", "unnarrowed": true}}}
		}`)
		if !strings.Contains(out, "allow.aws-auth.unnarrowed = true") || !strings.Contains(out, "allow.aws-auth.role_arn") {
			t.Errorf("unexpected unnarrowed output:\n%s", out)
		}
	})
}

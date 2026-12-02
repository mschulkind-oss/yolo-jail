package providerallowlist

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func loadFixturePack(t *testing.T, name, manifest string) *packload.Pack {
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

func decodeMap(t *testing.T, raw string) *jsonx.OrderedMap {
	t.Helper()
	v, err := jsonx.Decode([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	m, ok := v.(*jsonx.OrderedMap)
	if !ok {
		t.Fatalf("not an object: %s", raw)
	}
	return m
}

func TestComputeUnionLiftEmptyAndBackgroundAgents(t *testing.T) {
	servicePack := loadFixturePack(t, "cloud-auth", `{
		"name": "cloud-auth",
		"description": "d",
		"contributes": [
			{"kind": "env", "platform": "cloud-llm", "served_by": "cloud-auth", "vars": {"CLOUD_URI": "http://127.0.0.1:9/c"}}
		]
	}`)
	providerPack := loadFixturePack(t, "cloud", `{
		"name": "cloud",
		"description": "d",
		"contributes": [
			{"kind": "provider", "name": "cloud", "platform": "cloud-llm", "region": "us-east-1",
			 "models": {"sol": "us.openai.gpt-6.1-sol", "old": "us.openai.gpt-6-sol"}},
			{"kind": "profile", "name": "cloud", "provider": "cloud"},
			{"kind": "profile", "name": "cloud-open", "provider": "cloud", "enforce_models": false}
		]
	}`)
	companyOnly := loadFixturePack(t, "company", `{
		"name": "company",
		"description": "d",
		"contributes": [
			{"kind": "models", "provider": "cloud", "only": ["us.openai.gpt-6.1-sol"]}
		]
	}`)
	extraAdd := loadFixturePack(t, "extra", `{
		"name": "extra",
		"description": "d",
		"contributes": [
			{"kind": "models", "provider": "cloud", "add": [{"id": "anthropic.claude-3-5-haiku-20241022-v1:0", "vendor": "anthropic", "alias": "haiku"}]}
		]
	}`)
	bgAgentPack := loadFixturePack(t, "bgagent", `{
		"name": "bgagent",
		"description": "d",
		"contributes": [
			{"kind": "program", "bin": "bgagent", "via": "npm", "package": "@acme/bg", "unlisted_background_models": true}
		]
	}`)

	t.Run("enforced set from pack only plus unlisted_background_models stays enforced (MA-D15)", func(t *testing.T) {
		packs := []*packload.Pack{servicePack, providerPack, companyOnly, bgAgentPack}
		providers, err := packload.ComposeProviders(nil, packs)
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := packload.ResolveProfiles(packs, nil, providers)
		if err != nil {
			t.Fatal(err)
		}
		got := Compute(Input{
			Service:    "cloud-auth",
			Packs:      packs,
			Providers:  providers,
			Resolved:   resolved,
			ActiveSets: map[string][]string{"pi": {"cloud"}, "bgagent": {"cloud"}},
		})
		if !got.Reached || !got.Enforced {
			t.Fatalf("got = %+v, want Reached=true Enforced=true", got)
		}
		if !reflect.DeepEqual(got.Models, []string{"us.openai.gpt-6.1-sol"}) {
			t.Errorf("Models = %v, want [us.openai.gpt-6.1-sol]", got.Models)
		}
		if got.Region != "us-east-1" {
			t.Errorf("Region = %q, want us-east-1", got.Region)
		}
		if !reflect.DeepEqual(got.UnlistedBackgroundAgents, []string{"bgagent"}) {
			t.Errorf("UnlistedBackgroundAgents = %v, want [bgagent]", got.UnlistedBackgroundAgents)
		}
	})

	t.Run("second agent with enforce_models off lifts enforcement (MA-D3)", func(t *testing.T) {
		packs := []*packload.Pack{servicePack, providerPack, companyOnly}
		providers, err := packload.ComposeProviders(nil, packs)
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := packload.ResolveProfiles(packs, nil, providers)
		if err != nil {
			t.Fatal(err)
		}
		got := Compute(Input{
			Service:    "cloud-auth",
			Packs:      packs,
			Providers:  providers,
			Resolved:   resolved,
			ActiveSets: map[string][]string{"pi": {"cloud"}, "codex": {"cloud-open"}},
		})
		if !got.Reached || got.Enforced || got.LiftedBy == nil {
			t.Fatalf("got = %+v, want Reached=true Enforced=false LiftedBy!=nil", got)
		}
		if got.LiftedBy.Agent != "codex" || got.LiftedBy.Profile != "cloud-open" || got.LiftedBy.Reason != "enforce_models_off" {
			t.Errorf("LiftedBy = %+v, want codex/cloud-open/enforce_models_off", got.LiftedBy)
		}
	})

	t.Run("user models_only with pack add names both sources (MA-D13)", func(t *testing.T) {
		packs := []*packload.Pack{servicePack, providerPack, extraAdd}
		userProv := decodeMap(t, `{"cloud": {"models_only": true}}`)
		providers, err := packload.ComposeProviders(userProv, packs)
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := packload.ResolveProfiles(packs, nil, providers)
		if err != nil {
			t.Fatal(err)
		}
		got := Compute(Input{
			Service:       "cloud-auth",
			Packs:         packs,
			Providers:     providers,
			UserProviders: userProv,
			Resolved:      resolved,
			ActiveSets:    map[string][]string{"pi": {"cloud"}},
		})
		if !got.Enforced {
			t.Fatalf("got = %+v, want Enforced=true", got)
		}
		wantModels := []string{"anthropic.claude-3-5-haiku-20241022-v1:0", "us.openai.gpt-6-sol", "us.openai.gpt-6.1-sol"}
		if !reflect.DeepEqual(got.Models, wantModels) {
			t.Errorf("Models = %v, want %v", got.Models, wantModels)
		}
		wantSources := []string{"providers.cloud's list", "pack extra's add"}
		if !reflect.DeepEqual(got.Sources, wantSources) {
			t.Errorf("Sources = %v, want %v", got.Sources, wantSources)
		}
	})

	t.Run("empty enforced set stays enforced with 0 models (MA-D7)", func(t *testing.T) {
		emptyOnly := loadFixturePack(t, "empty", `{
			"name": "empty",
			"description": "d",
			"contributes": [
				{"kind": "models", "provider": "cloud", "only": ["nonexistent"]}
			]
		}`)
		packs := []*packload.Pack{servicePack, providerPack, emptyOnly}
		providers, err := packload.ComposeProviders(nil, packs)
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := packload.ResolveProfiles(packs, nil, providers)
		if err != nil {
			t.Fatal(err)
		}
		got := Compute(Input{
			Service:    "cloud-auth",
			Packs:      packs,
			Providers:  providers,
			Resolved:   resolved,
			ActiveSets: map[string][]string{"pi": {"cloud"}},
		})
		if !got.Reached || !got.Enforced || len(got.Models) != 0 {
			t.Fatalf("got = %+v, want Reached=true Enforced=true Models=[]", got)
		}
	})
}

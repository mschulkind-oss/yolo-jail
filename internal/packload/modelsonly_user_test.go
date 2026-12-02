package packload

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func TestUserModelsOnlySetsMarkWithoutClearingPackOnly(t *testing.T) {
	load := func(name, manifest string) *Pack {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "pack.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		p, probs := LoadDir(dir, name)
		if p == nil || len(probs) != 0 {
			t.Fatalf("load %s: %v", name, probs)
		}
		return p
	}
	decode := func(raw string) *jsonx.OrderedMap {
		t.Helper()
		v, err := jsonx.Decode([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return v.(*jsonx.OrderedMap)
	}

	basePack := load("base", `{
		"name": "base",
		"description": "d",
		"contributes": [
			{"kind": "provider", "name": "bedrock", "platform": "aws-bedrock", "models": {"a": "m1", "b": "m2"}}
		]
	}`)
	onlyPack := load("company", `{
		"name": "company",
		"description": "d",
		"contributes": [
			{"kind": "models", "provider": "bedrock", "only": ["m1"]}
		]
	}`)

	t.Run("user models_only=true sets ModelsOnlyKey", func(t *testing.T) {
		table, err := ComposeProviders(decode(`{"bedrock": {"models_only": true}}`), []*Pack{basePack})
		if err != nil {
			t.Fatal(err)
		}
		v, _ := table.Get("bedrock")
		entry := v.(*jsonx.OrderedMap)
		if mo, _ := entry.Get(ModelsOnlyKey); mo != true {
			t.Errorf("ModelsOnlyKey = %v, want true", mo)
		}
	})

	t.Run("user models_only=false never clears a pack's only mark (P1, MA-D13)", func(t *testing.T) {
		table, err := ComposeProviders(decode(`{"bedrock": {"models_only": false}}`), []*Pack{basePack, onlyPack})
		if err != nil {
			t.Fatal(err)
		}
		v, _ := table.Get("bedrock")
		entry := v.(*jsonx.OrderedMap)
		if mo, _ := entry.Get(ModelsOnlyKey); mo != true {
			t.Errorf("ModelsOnlyKey = %v after user models_only=false beside pack only, want true", mo)
		}
	})

	t.Run("user models_only=false without pack only leaves ModelsOnlyKey absent", func(t *testing.T) {
		table, err := ComposeProviders(decode(`{"bedrock": {"models_only": false}}`), []*Pack{basePack})
		if err != nil {
			t.Fatal(err)
		}
		v, _ := table.Get("bedrock")
		entry := v.(*jsonx.OrderedMap)
		if _, has := entry.Get(ModelsOnlyKey); has {
			t.Errorf("ModelsOnlyKey present after user models_only=false without pack only, want absent")
		}
	})
}

package config

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func TestProviderModelsOnlyValidationAndScope(t *testing.T) {
	t.Run("user-scope boolean true and false validate cleanly", func(t *testing.T) {
		for _, raw := range []string{
			`{"providers": {"bedrock": {"models_only": true}}}`,
			`{"providers": {"bedrock": {"models_only": false}}}`,
		} {
			v, err := jsonx.Decode([]byte(raw))
			if err != nil {
				t.Fatal(err)
			}
			errs, _ := ValidateProviderSection(v.(*jsonx.OrderedMap))
			if len(errs) != 0 {
				t.Errorf("%s: unexpected errors: %v", raw, errs)
			}
		}
	})

	t.Run("non-boolean models_only is refused", func(t *testing.T) {
		v, err := jsonx.Decode([]byte(`{"providers": {"bedrock": {"models_only": "yes"}}}`))
		if err != nil {
			t.Fatal(err)
		}
		errs, _ := ValidateProviderSection(v.(*jsonx.OrderedMap))
		if !strings.Contains(strings.Join(errs, "\n"), "providers.bedrock.models_only: expected true or false") {
			t.Errorf("errs = %v, want boolean refusal", errs)
		}
	})

	t.Run("workspace-scope models_only is refused (MA-D13)", func(t *testing.T) {
		v, err := jsonx.Decode([]byte(`{"providers": {"bedrock": {"models_only": true}}}`))
		if err != nil {
			t.Fatal(err)
		}
		var errs []string
		validateProviderCredentialScopeConfig(v.(*jsonx.OrderedMap), &errs)
		joined := strings.Join(errs, "\n")
		if !strings.Contains(joined, "providers.bedrock.models_only") {
			t.Errorf("workspace scope errs = %v, want refusal naming providers.bedrock.models_only", errs)
		}
	})

	t.Run("schema registers providers.*.models_only as user-only boolean", func(t *testing.T) {
		found := false
		for _, k := range ReadableSchemaKeys() {
			if k.Path == "providers.*.models_only" {
				found = true
				if k.Scope != SchemaScopeUserOnly || k.Type != SchemaTypeBoolean {
					t.Errorf("ReadableSchemaKeys row = %+v, want user-only boolean", k)
				}
			}
		}
		if !found {
			t.Fatal("providers.*.models_only missing from ReadableSchemaKeys()")
		}
	})
}

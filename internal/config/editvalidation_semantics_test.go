package config

import (
	"strings"
	"testing"
)

func TestValidateExplicitRawReadableScopesPreservesLegacyProviderAndSharedFactScopes(t *testing.T) {
	ctx := &editValidationContext{
		rawUser: decode(t, `{}`),
		rawWorkspace: decode(t, `{"providers":{
			"legacy":{"region":"us-east-1","models":{"custom":{"id":"custom-model","context_window":8192}}},
			"canonical":{"every_model":{"context":16384}}
		}}`),
	}
	if err := validateExplicitRawReadableScopes(ctx); err != nil {
		t.Fatalf("legacy provider fields or both-scope canonical facts were refused: %v", err)
	}
}

// A gap an inheriting child reports for a model its parent defines, with no layer stating the
// model's table, points the fix at the parent's models table, never at the child's.
func TestModelGapProblemNamesTheParentOfAnInheritedModel(t *testing.T) {
	gap := ProviderModelGap{Provider: "bedrock-key", Model: "haiku", Problem: "model has no authored price facts", Inherits: "bedrock"}
	got := modelGapProblemFromSources(gap, nil, nil)
	if !strings.Contains(got, `provider bedrock model "haiku"`) || !strings.Contains(got, "[providers.bedrock.models]") {
		t.Fatalf("fix does not name the parent: %q", got)
	}
	if strings.Contains(got, "bedrock-key") {
		t.Fatalf("fix blames the inheriting child: %q", got)
	}
}

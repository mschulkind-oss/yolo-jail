package awsauth

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func fixtureModelList() ModelList {
	return ModelList{
		Account: "123456789012",
		Region:  "us-east-1",
		Models: []BedrockModel{
			{
				ID:     "anthropic.claude-3-5-haiku-20241022-v1:0",
				Vendor: "anthropic",
				Kind:   ModelKindFoundationModel,
			},
			{
				ID:            "us.openai.gpt-6.1-sol",
				Vendor:        "openai",
				Kind:          ModelKindInferenceProfile,
				BackingModels: []string{"openai.gpt-6.1-sol"},
			},
			{
				ID:            "us.openai.gpt-6-sol",
				Vendor:        "openai",
				Kind:          ModelKindInferenceProfile,
				BackingModels: []string{"openai.gpt-6-sol"},
			},
			{
				ID:            "global.openai.gpt-6.1-sol",
				Vendor:        "openai",
				Kind:          ModelKindInferenceProfile,
				BackingModels: []string{"openai.gpt-6.1-sol"},
			},
			{
				ID:            "eu.openai.gpt-6.1-sol",
				Vendor:        "openai",
				Kind:          ModelKindInferenceProfile,
				BackingModels: []string{"openai.gpt-6.1-sol"},
			},
		},
	}
}

// evalPolicy encodes AWS's documented IAM evaluation for a single session policy:
// a call requires EVERY resource in resources to be allowed (at least one Allow matches action &
// resource, and NO Deny matches action & resource).
func evalPolicy(t *testing.T, policyJSON, action string, resources ...string) bool {
	t.Helper()
	var doc struct {
		Statement []struct {
			Effect      string `json:"Effect"`
			Action      any    `json:"Action"`
			Resource    any    `json:"Resource"`
			NotResource any    `json:"NotResource"`
		} `json:"Statement"`
	}
	if err := json.Unmarshal([]byte(policyJSON), &doc); err != nil {
		t.Fatalf("unmarshal policy: %v\n%s", err, policyJSON)
	}
	for _, res := range resources {
		allowed := false
		denied := false
		for _, stmt := range doc.Statement {
			if !matchesAny(toStringSlice(stmt.Action), action) {
				continue
			}
			resMatch := false
			if stmt.Resource != nil {
				resMatch = matchesAny(toStringSlice(stmt.Resource), res)
			} else if stmt.NotResource != nil {
				resMatch = !matchesAny(toStringSlice(stmt.NotResource), res)
			}
			if !resMatch {
				continue
			}
			if strings.EqualFold(stmt.Effect, "Deny") {
				denied = true
			} else if strings.EqualFold(stmt.Effect, "Allow") {
				allowed = true
			}
		}
		if denied || !allowed {
			return false
		}
	}
	return true
}

func toStringSlice(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func matchesAny(patterns []string, value string) bool {
	for _, p := range patterns {
		if iamWildcardMatch(p, value) {
			return true
		}
	}
	return false
}

// iamWildcardMatch matches AWS IAM `*` wildcards (zero or more of any character).
func iamWildcardMatch(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	for i := 1; i < len(parts)-1; i++ {
		idx := strings.Index(s, parts[i])
		if idx < 0 {
			return false
		}
		s = s[idx+len(parts[i]):]
	}
	return strings.HasSuffix(s, parts[len(parts)-1])
}

func TestComposeModelAllowlistPolicyEvaluator(t *testing.T) {
	list := fixtureModelList()

	t.Run("geographic profile admits GPT-6.1 Sol and refuses GPT-6 Sol and global profile", func(t *testing.T) {
		res, err := ComposeModelAllowlistPolicy([]string{"us.openai.gpt-6.1-sol"}, list, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(res.UnlistedIDs) != 0 {
			t.Errorf("UnlistedIDs = %v, want empty", res.UnlistedIDs)
		}
		// Admitted: us.openai.gpt-6.1-sol (profile + source & destination foundation models + project/default)
		if !evalPolicy(t, res.Policy, "bedrock:InvokeModel",
			"arn:aws:bedrock:us-east-1:123456789012:inference-profile/us.openai.gpt-6.1-sol",
			"arn:aws:bedrock:us-east-1::foundation-model/openai.gpt-6.1-sol",
			"arn:aws:bedrock:us-west-2::foundation-model/openai.gpt-6.1-sol",
			"arn:aws:bedrock:us-east-1:123456789012:project/default") {
			t.Errorf("admitted geographic profile call was denied:\n%s", res.Policy)
		}
		// Refused: GPT-6 Sol (different string, no prefix matching!)
		if evalPolicy(t, res.Policy, "bedrock:InvokeModel",
			"arn:aws:bedrock:us-east-1:123456789012:inference-profile/us.openai.gpt-6-sol",
			"arn:aws:bedrock:us-east-1::foundation-model/openai.gpt-6-sol") {
			t.Errorf("GPT-6 Sol was admitted when only GPT-6.1 Sol was listed:\n%s", res.Policy)
		}
		// Refused: global.openai.gpt-6.1-sol (same backing model, but profile ARN is not admitted)
		if evalPolicy(t, res.Policy, "bedrock:InvokeModel",
			"arn:aws:bedrock:us-east-1:123456789012:inference-profile/global.openai.gpt-6.1-sol",
			"arn:aws:bedrock:us-east-1::foundation-model/openai.gpt-6.1-sol",
			"arn:aws:bedrock:::foundation-model/openai.gpt-6.1-sol") {
			t.Errorf("global profile was admitted when only us. profile was listed:\n%s", res.Policy)
		}
		// Refused: bedrock-mantle:* always denied (MA-D6)
		if evalPolicy(t, res.Policy, "bedrock-mantle:InvokeModel", "arn:aws:bedrock-mantle:us-east-1:123456789012:model/any") {
			t.Errorf("bedrock-mantle was admitted:\n%s", res.Policy)
		}
	})

	t.Run("global profile includes region-less foundation-model ARN", func(t *testing.T) {
		res, err := ComposeModelAllowlistPolicy([]string{"global.openai.gpt-6.1-sol"}, list, "")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(res.Policy, "arn:aws:bedrock:::foundation-model/openai.gpt-6.1-sol") {
			t.Errorf("missing region-less global ARN in policy:\n%s", res.Policy)
		}
		if !evalPolicy(t, res.Policy, "bedrock:InvokeModelWithResponseStream",
			"arn:aws:bedrock:us-east-1:123456789012:inference-profile/global.openai.gpt-6.1-sol",
			"arn:aws:bedrock:us-east-1::foundation-model/openai.gpt-6.1-sol",
			"arn:aws:bedrock:::foundation-model/openai.gpt-6.1-sol") {
			t.Errorf("global profile call was denied:\n%s", res.Policy)
		}
	})

	t.Run("on-demand foundation model", func(t *testing.T) {
		res, err := ComposeModelAllowlistPolicy([]string{"anthropic.claude-3-5-haiku-20241022-v1:0"}, list, "")
		if err != nil {
			t.Fatal(err)
		}
		if !evalPolicy(t, res.Policy, "bedrock:InvokeModel",
			"arn:aws:bedrock:us-east-1::foundation-model/anthropic.claude-3-5-haiku-20241022-v1:0") {
			t.Errorf("on-demand foundation model was denied:\n%s", res.Policy)
		}
		if strings.Contains(res.Policy, "inference-profile/anthropic.claude-3-5-haiku") {
			t.Errorf("on-demand foundation model emitted an inference-profile ARN:\n%s", res.Policy)
		}
	})

	t.Run("two profiles sharing a backing model deduplicate foundation-model ARN", func(t *testing.T) {
		res, err := ComposeModelAllowlistPolicy([]string{"us.openai.gpt-6.1-sol", "eu.openai.gpt-6.1-sol"}, list, "")
		if err != nil {
			t.Fatal(err)
		}
		const backingARN = "arn:aws:bedrock:*::foundation-model/openai.gpt-6.1-sol"
		if n := strings.Count(res.Policy, backingARN); n != 1 {
			t.Errorf("backing ARN appeared %d times, want 1:\n%s", n, res.Policy)
		}
	})

	t.Run("unlisted id emits both literal forms and records UnlistedIDs", func(t *testing.T) {
		res, err := ComposeModelAllowlistPolicy([]string{"us.custom.unlisted-v1"}, list, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(res.UnlistedIDs) != 1 || res.UnlistedIDs[0] != "us.custom.unlisted-v1" {
			t.Errorf("UnlistedIDs = %v, want [us.custom.unlisted-v1]", res.UnlistedIDs)
		}
		if !strings.Contains(res.Policy, "arn:aws:bedrock:*:*:inference-profile/us.custom.unlisted-v1") ||
			!strings.Contains(res.Policy, "arn:aws:bedrock:*::foundation-model/us.custom.unlisted-v1") {
			t.Errorf("unlisted id missing literal ARN forms:\n%s", res.Policy)
		}
	})

	t.Run("application inference profile ARN admitted literally", func(t *testing.T) {
		appARN := "arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/abc123"
		res, err := ComposeModelAllowlistPolicy([]string{appARN}, list, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(res.ApplicationProfileARNs) != 1 || res.ApplicationProfileARNs[0] != appARN {
			t.Errorf("ApplicationProfileARNs = %v, want [%s]", res.ApplicationProfileARNs, appARN)
		}
		if !strings.Contains(res.Policy, appARN) {
			t.Errorf("policy missing application profile ARN:\n%s", res.Policy)
		}
	})

	t.Run("empty enforced set denies every model (MA-D7)", func(t *testing.T) {
		res, err := ComposeModelAllowlistPolicy(nil, list, "")
		if err != nil {
			t.Fatal(err)
		}
		if evalPolicy(t, res.Policy, "bedrock:InvokeModel",
			"arn:aws:bedrock:us-east-1::foundation-model/anthropic.claude-3-5-haiku-20241022-v1:0") {
			t.Errorf("empty enforced set admitted a model:\n%s", res.Policy)
		}
		if evalPolicy(t, res.Policy, "bedrock-mantle:InvokeModel", "*") {
			t.Errorf("empty enforced set admitted bedrock-mantle:\n%s", res.Policy)
		}
	})

	t.Run("user policy with Statement as object and as array (MA-D1)", func(t *testing.T) {
		objPolicy := `{"Version":"2012-10-17","Statement":{"Effect":"Allow","Action":"bedrock:InvokeModel*","Resource":"*"}}`
		arrPolicy := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"bedrock:InvokeModel*","Resource":"*"}]}`
		for name, up := range map[string]string{"object": objPolicy, "array": arrPolicy} {
			res, err := ComposeModelAllowlistPolicy([]string{"us.openai.gpt-6.1-sol"}, list, up)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			// Must NOT inject an allow-all statement when user policy is provided!
			if strings.Contains(res.Policy, `"Action":"*"`) {
				t.Errorf("%s: injected Allow * beside user policy:\n%s", name, res.Policy)
			}
			if !evalPolicy(t, res.Policy, "bedrock:InvokeModel",
				"arn:aws:bedrock:us-east-1:123456789012:inference-profile/us.openai.gpt-6.1-sol",
				"arn:aws:bedrock:us-east-1::foundation-model/openai.gpt-6.1-sol") {
				t.Errorf("%s: allowed model denied:\n%s", name, res.Policy)
			}
			// User policy only allowed bedrock:InvokeModel*, so bedrock:ListFoundationModels stays denied.
			if evalPolicy(t, res.Policy, "bedrock:ListFoundationModels",
				"arn:aws:bedrock:us-east-1::foundation-model/openai.gpt-6.1-sol") {
				t.Errorf("%s: widened user policy beyond bedrock:InvokeModel*:\n%s", name, res.Policy)
			}
		}
	})

	t.Run("size boundary on both sides (MA-D8)", func(t *testing.T) {
		var many []BedrockModel
		var ids []string
		for i := 0; i < 30; i++ {
			id := fmt.Sprintf("us.vendor%02d.model-name-with-version-%02d-v1:0", i, i)
			backing := fmt.Sprintf("vendor%02d.model-name-with-version-%02d-v1:0", i, i)
			many = append(many, BedrockModel{
				ID: id, Vendor: "vendor", Kind: ModelKindInferenceProfile, BackingModels: []string{backing},
			})
			ids = append(ids, id)
		}
		bigList := ModelList{Account: "123456789012", Region: "us-east-1", Models: many}

		// Find exact crossing point.
		lastOK := 0
		for n := 1; n <= len(ids); n++ {
			res, err := ComposeModelAllowlistPolicy(ids[:n], bigList, "")
			if err == nil {
				if len(res.Policy) > MaxSessionPolicyBytes {
					t.Fatalf("n=%d returned %d bytes > %d without error", n, len(res.Policy), MaxSessionPolicyBytes)
				}
				lastOK = n
				continue
			}
			var mintErr *MintError
			if !errors.As(err, &mintErr) || mintErr.Code != "PolicyTooLarge" {
				t.Fatalf("n=%d err = %v, want *MintError PolicyTooLarge", n, err)
			}
			for _, want := range []string{fmt.Sprintf("%d models", n), "2048", "shorten", "enforce_models"} {
				if !strings.Contains(mintErr.Message, want) {
					t.Errorf("PolicyTooLarge message missing %q: %s", want, mintErr.Message)
				}
			}
			break
		}
		if lastOK == 0 || lastOK == len(ids) {
			t.Fatalf("expected crossing point between 1 and %d, got lastOK=%d", len(ids), lastOK)
		}
	})
}

func TestJoinModelsPopulatesKindAndBackingModels(t *testing.T) {
	fms := []FoundationModel{
		{
			ModelArn:                "arn:aws:bedrock:us-east-1::foundation-model/anthropic.claude-sonnet-4-5-20250929-v1:0",
			ModelID:                 "anthropic.claude-sonnet-4-5-20250929-v1:0",
			ModelName:               "Claude Sonnet 4.5",
			ProviderName:            "Anthropic",
			OutputModalities:        []string{"TEXT"},
			InferenceTypesSupported: []string{"ON_DEMAND"},
		},
	}
	ips := []InferenceProfile{
		{
			InferenceProfileID:   "us.anthropic.claude-sonnet-4-5-20250929-v1:0",
			InferenceProfileName: "US Claude Sonnet 4.5",
			Status:               "ACTIVE",
			Type:                 "SYSTEM_DEFINED",
			Models: []struct {
				ModelArn string `json:"modelArn"`
			}{
				{ModelArn: "arn:aws:bedrock:us-east-1::foundation-model/anthropic.claude-sonnet-4-5-20250929-v1:0"},
				{ModelArn: "arn:aws:bedrock:us-west-2::foundation-model/anthropic.claude-sonnet-4-5-20250929-v1:0"},
			},
		},
	}
	got := JoinModels(fms, ips)
	if len(got) != 2 {
		t.Fatalf("JoinModels len = %d, want 2: %+v", len(got), got)
	}
	if !(ModelList{Models: got}).HasKindMetadata() {
		t.Errorf("freshly joined list reported HasKindMetadata() = false: %+v", got)
	}
	byID := map[string]BedrockModel{}
	for _, m := range got {
		byID[m.ID] = m
	}
	if fm := byID["anthropic.claude-sonnet-4-5-20250929-v1:0"]; fm.Kind != ModelKindFoundationModel || len(fm.BackingModels) != 0 {
		t.Errorf("foundation model = %+v, want kind=%q backing=[]", fm, ModelKindFoundationModel)
	}
	if ip := byID["us.anthropic.claude-sonnet-4-5-20250929-v1:0"]; ip.Kind != ModelKindInferenceProfile ||
		len(ip.BackingModels) != 1 || ip.BackingModels[0] != "anthropic.claude-sonnet-4-5-20250929-v1:0" {
		t.Errorf("inference profile = %+v, want kind=%q backing=[anthropic.claude-sonnet-4-5-20250929-v1:0]", ip, ModelKindInferenceProfile)
	}
	// Legacy cache entry without Kind reports HasKindMetadata() == false.
	legacy := ModelList{Models: []BedrockModel{{ID: "us.anthropic.claude-sonnet-4-5-20250929-v1:0", Vendor: "anthropic"}}}
	if legacy.HasKindMetadata() {
		t.Error("legacy cache entry without Kind reported HasKindMetadata() = true")
	}
}

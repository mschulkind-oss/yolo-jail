package awsauthdaemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/awsauth"
	"github.com/mschulkind-oss/yolo-jail/internal/providerallowlist"
)

func writeTempJSON(t *testing.T, dir, name string, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPrepareAndMintWithModelAllowlist(t *testing.T) {
	exp := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	assumeOK := `{"Credentials":{"AccessKeyId":"ASIAALLOW","SecretAccessKey":"S","SessionToken":"T","Expiration":"` + exp + `"}}`
	exportOK := `{"Version":1,"AccessKeyId":"ASIAUNN","SecretAccessKey":"S","SessionToken":"T","Expiration":"` + exp + `"}`

	seedList := func(t *testing.T, statePath string, list awsauth.ModelList) {
		t.Helper()
		if err := awsauth.StoreModelList(awsauth.ModelCachePath(statePath), "dev", list, true); err != nil {
			t.Fatal(err)
		}
	}

	validList := awsauth.ModelList{
		Account:     "123456789012",
		Region:      "us-east-1",
		FetchedAtMS: time.Now().Add(-72 * time.Hour).UnixMilli(), // stale on purpose (§5.3)
		Models: []awsauth.BedrockModel{
			{
				ID:            "us.openai.gpt-6.1-sol",
				Vendor:        "openai",
				Kind:          awsauth.ModelKindInferenceProfile,
				BackingModels: []string{"openai.gpt-6.1-sol"},
			},
		},
	}

	t.Run("role_arn without user policy attaches allow-all plus model deny statements", func(t *testing.T) {
		dir := t.TempDir()
		statePath := filepath.Join(dir, "state", "credentials.json")
		seedList(t, statePath, validList)
		settingsPath := writeTempJSON(t, dir, "settings.json", map[string]any{
			"profile":  "dev",
			"role_arn": "arn:aws:iam::123456789012:role/BedrockInvoke",
		})
		inputPath := writeTempJSON(t, dir, "input.json", providerallowlist.LaunchInput{
			Version:  providerallowlist.Version,
			Service:  "aws-auth",
			Reached:  true,
			Enforced: true,
			Models:   []string{"us.openai.gpt-6.1-sol"},
			Region:   "us-east-1",
		})
		var sawPolicy string
		var listCalls int
		runner := func(_ context.Context, argv []string) awsauth.Output {
			if len(argv) >= 2 && argv[1] == "--version" {
				return awsauth.Output{Stdout: "aws-cli/2.15.0", Spawned: true}
			}
			if len(argv) >= 3 && argv[1] == "bedrock" {
				listCalls++
			}
			for i := 0; i < len(argv)-1; i++ {
				if argv[i] == "--policy" {
					sawPolicy = argv[i+1]
				}
			}
			return awsauth.Output{Stdout: assumeOK, Spawned: true}
		}
		var log bytes.Buffer
		broker, rc := prepare(spawnOptions{
			SettingsPath:    settingsPath,
			LaunchInputPath: inputPath,
			StatePath:       statePath,
			AWSBinary:       "aws",
			Runner:          runner,
		}, &log)
		if rc != 0 {
			t.Fatalf("prepare rc = %d, log:\n%s", rc, log.String())
		}
		res, err := broker.Fetch(context.Background(), "jail-1")
		if err != nil {
			t.Fatalf("Fetch: %v", err)
		}
		if res.Credential.AccessKeyID != "ASIAALLOW" {
			t.Errorf("AccessKeyID = %q, want ASIAALLOW", res.Credential.AccessKeyID)
		}
		if listCalls != 0 {
			t.Errorf("stale cached list caused %d bedrock list calls, want 0 (§5.3)", listCalls)
		}
		for _, want := range []string{
			`"Effect":"Allow","Action":"*","Resource":"*"`,
			`"Sid":"YoloModelAllowlist"`,
			`"arn:aws:bedrock:*:*:inference-profile/us.openai.gpt-6.1-sol"`,
			`"arn:aws:bedrock:*::foundation-model/openai.gpt-6.1-sol"`,
			`"Sid":"YoloDenyBedrockMantle"`,
		} {
			if !strings.Contains(sawPolicy, want) {
				t.Errorf("--policy missing %s:\n%s", want, sawPolicy)
			}
		}
	})

	t.Run("role_arn with user session_policy preserves user statements and appends deny", func(t *testing.T) {
		dir := t.TempDir()
		statePath := filepath.Join(dir, "state", "credentials.json")
		seedList(t, statePath, validList)
		settingsPath := writeTempJSON(t, dir, "settings.json", map[string]any{
			"profile":        "dev",
			"role_arn":       "arn:aws:iam::123456789012:role/BedrockInvoke",
			"session_policy": `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"bedrock:InvokeModel*","Resource":"*"}]}`,
		})
		inputPath := writeTempJSON(t, dir, "input.json", providerallowlist.LaunchInput{
			Version:  providerallowlist.Version,
			Service:  "aws-auth",
			Reached:  true,
			Enforced: true,
			Models:   []string{"us.openai.gpt-6.1-sol"},
			Region:   "us-east-1",
		})
		var sawPolicy string
		runner := func(_ context.Context, argv []string) awsauth.Output {
			if len(argv) >= 2 && argv[1] == "--version" {
				return awsauth.Output{Stdout: "aws-cli/2.15.0", Spawned: true}
			}
			for i := 0; i < len(argv)-1; i++ {
				if argv[i] == "--policy" {
					sawPolicy = argv[i+1]
				}
			}
			return awsauth.Output{Stdout: assumeOK, Spawned: true}
		}
		var log bytes.Buffer
		broker, rc := prepare(spawnOptions{
			SettingsPath:    settingsPath,
			LaunchInputPath: inputPath,
			StatePath:       statePath,
			AWSBinary:       "aws",
			Runner:          runner,
		}, &log)
		if rc != 0 {
			t.Fatalf("prepare rc = %d, log:\n%s", rc, log.String())
		}
		if _, err := broker.Fetch(context.Background(), "jail-1"); err != nil {
			t.Fatalf("Fetch: %v", err)
		}
		if strings.Contains(sawPolicy, `"Action":"*"`) {
			t.Errorf("--policy injected Allow * beside user policy:\n%s", sawPolicy)
		}
		if !strings.Contains(sawPolicy, `"Action":"bedrock:InvokeModel*"`) || !strings.Contains(sawPolicy, `"Sid":"YoloModelAllowlist"`) {
			t.Errorf("--policy missing user statement or model deny:\n%s", sawPolicy)
		}
	})

	t.Run("unnarrowed mode exports without AssumeRole and logs MA-D14 warning", func(t *testing.T) {
		dir := t.TempDir()
		statePath := filepath.Join(dir, "state", "credentials.json")
		settingsPath := writeTempJSON(t, dir, "settings.json", map[string]any{
			"profile":    "dev",
			"unnarrowed": true,
		})
		inputPath := writeTempJSON(t, dir, "input.json", providerallowlist.LaunchInput{
			Version:  providerallowlist.Version,
			Service:  "aws-auth",
			Reached:  true,
			Enforced: true,
			Models:   []string{"us.openai.gpt-6.1-sol"},
			Region:   "us-east-1",
		})
		var sawAssume bool
		runner := func(_ context.Context, argv []string) awsauth.Output {
			if len(argv) >= 2 && argv[1] == "--version" {
				return awsauth.Output{Stdout: "aws-cli/2.15.0", Spawned: true}
			}
			if len(argv) >= 2 && argv[1] == "sts" {
				sawAssume = true
			}
			return awsauth.Output{Stdout: exportOK, Spawned: true}
		}
		var log bytes.Buffer
		broker, rc := prepare(spawnOptions{
			SettingsPath:    settingsPath,
			LaunchInputPath: inputPath,
			StatePath:       statePath,
			AWSBinary:       "aws",
			Runner:          runner,
		}, &log)
		if rc != 0 {
			t.Fatalf("prepare rc = %d", rc)
		}
		if _, err := broker.Fetch(context.Background(), "jail-1"); err != nil {
			t.Fatalf("Fetch: %v", err)
		}
		if sawAssume {
			t.Error("unnarrowed mode called sts assume-role")
		}
		if !strings.Contains(log.String(), "unnarrowed") {
			t.Errorf("log missing MA-D14 unnarrowed note:\n%s", log.String())
		}
	})

	t.Run("list fetch failure refuses mint without running sts assume-role (MA-D10)", func(t *testing.T) {
		dir := t.TempDir()
		statePath := filepath.Join(dir, "state", "credentials.json")
		settingsPath := writeTempJSON(t, dir, "settings.json", map[string]any{
			"profile":  "dev",
			"role_arn": "arn:aws:iam::123456789012:role/BedrockInvoke",
		})
		inputPath := writeTempJSON(t, dir, "input.json", providerallowlist.LaunchInput{
			Version:  providerallowlist.Version,
			Service:  "aws-auth",
			Reached:  true,
			Enforced: true,
			Models:   []string{"us.openai.gpt-6.1-sol"},
			Region:   "us-east-1",
		})
		var assumeCalls int
		runner := func(_ context.Context, argv []string) awsauth.Output {
			if len(argv) >= 2 && argv[1] == "--version" {
				return awsauth.Output{Stdout: "aws-cli/2.15.0", Spawned: true}
			}
			if len(argv) >= 3 && argv[1] == "sts" && argv[2] == "assume-role" {
				assumeCalls++
			}
			return awsauth.Output{
				Code:    255,
				Stderr:  "Error when retrieving token from sso: Token has expired and refresh failed",
				Spawned: true,
			}
		}
		var log bytes.Buffer
		broker, rc := prepare(spawnOptions{
			SettingsPath:    settingsPath,
			LaunchInputPath: inputPath,
			StatePath:       statePath,
			AWSBinary:       "aws",
			Runner:          runner,
		}, &log)
		if rc != 0 {
			t.Fatalf("prepare rc = %d", rc)
		}
		_, err := broker.Fetch(context.Background(), "jail-1")
		var mintErr *awsauth.MintError
		if !errors.As(err, &mintErr) || mintErr.Kind != awsauth.FailureLoginRequired {
			t.Fatalf("Fetch err = %v, want FailureLoginRequired", err)
		}
		if !strings.Contains(mintErr.Message, "aws sso login --profile dev") {
			t.Errorf("error missing login fix: %s", mintErr.Message)
		}
		if assumeCalls != 0 {
			t.Errorf("ran %d sts assume-role calls after list fetch failure, want 0", assumeCalls)
		}
	})
}

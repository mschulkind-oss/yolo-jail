package config

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAWSEC2FencesValidAndUserOnly(t *testing.T) {
	ws := t.TempDir()
	raw := `{
		"aws_ec2_fences": {
			"bench": {
				"tags": {"ManagedBy": "yolo-jail", "Workspace": "bench"},
				"instance_types": ["c7i.4xlarge", "r7i.4xlarge"],
				"max_instances": 4,
				"max_volume_gb": 100,
				"max_ttl": "4h",
				"subnets": ["subnet-0123456789abcdef0"],
				"security_groups": ["sg-0123456789abcdef0"],
				"iam_instance_profiles": ["bench-ssm-profile"],
				"ami_name_prefixes": ["bench-snapshot-"],
				"shutdown_behavior": "terminate",
				"profile": "bench-dev",
				"region": "us-east-1"
			}
		}
	}`
	cfg := editReadableMap(t, raw)
	errs, warns := ValidateConfig(cfg, ws, nil)
	if len(errs) != 0 || len(warns) != 0 {
		t.Fatalf("unexpected validation errors/warnings: errs=%v warns=%v", errs, warns)
	}
	fences, parseErrs := ParseAWSEC2Fences(cfg)
	if len(parseErrs) != 0 {
		t.Fatalf("unexpected parse errors: %v", parseErrs)
	}
	f, ok := fences["bench"]
	if !ok {
		t.Fatalf("expected bench fence in %v", fences)
	}
	if f.MaxInstances != 4 || f.MaxVolumeGB != 100 || f.MaxTTL != 4*time.Hour || f.ShutdownBehavior != "terminate" || f.Profile != "bench-dev" || f.Region != "us-east-1" {
		t.Fatalf("unexpected parsed fence: %+v", f)
	}
	if disp, ok := inheritCensus["aws_ec2_fences"]; !ok || disp.preflight || disp.nested || disp.reason == "" {
		t.Fatalf("aws_ec2_fences must be explicitly non-inherited in inheritCensus, got %+v (ok=%v)", disp, ok)
	}
	if !WorkspaceUserScopeOnlyKey("aws_ec2_fences") {
		t.Fatal("aws_ec2_fences must be user-scope-only")
	}

	// Workspace-scope definition must be refused in both TOML and legacy JSONC.
	wsCfgDir := t.TempDir()
	wsTOML := filepath.Join(wsCfgDir, "yolo-jail.toml")
	write(t, wsTOML, "[aws_ec2_fences.bench]\nmax_instances = 1\n")
	if _, err := LoadConfig(wsCfgDir, true, nil); err == nil || !strings.Contains(err.Error(), "aws_ec2_fences") {
		t.Fatalf("expected workspace-scope TOML refusal for aws_ec2_fences, got %v", err)
	}
	wsLegacyDir := t.TempDir()
	write(t, filepath.Join(wsLegacyDir, WorkspaceConfigName), `{"aws_ec2_fences":{"bench":{"max_instances":1}}}`)
	wsErrs, _ := ValidateConfig(editReadableMap(t, `{}`), wsLegacyDir, nil)
	if !strings.Contains(strings.Join(wsErrs, "\n"), "aws_ec2_fences") {
		t.Fatalf("expected workspace-scope JSONC refusal for aws_ec2_fences, got %v", wsErrs)
	}
}

func TestAWSEC2FencesValidationRejectsBadFields(t *testing.T) {
	ws := t.TempDir()
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"reserved ExpiresAt tag", `{"aws_ec2_fences":{"b":{"tags":{"ExpiresAt":"2026-01-01"},"instance_types":["c7i.4xlarge"],"max_instances":1,"max_volume_gb":50,"max_ttl":"1h","subnets":["subnet-12345678"],"security_groups":["sg-12345678"]}}}`, "ExpiresAt"},
		{"empty instance_types", `{"aws_ec2_fences":{"b":{"tags":{"Owner":"me"},"instance_types":[],"max_instances":1,"max_volume_gb":50,"max_ttl":"1h","subnets":["subnet-12345678"],"security_groups":["sg-12345678"]}}}`, "instance_types"},
		{"bad subnet", `{"aws_ec2_fences":{"b":{"tags":{"Owner":"me"},"instance_types":["c7i.4xlarge"],"max_instances":1,"max_volume_gb":50,"max_ttl":"1h","subnets":["vpc-12345678"],"security_groups":["sg-12345678"]}}}`, "subnet"},
		{"bad sg", `{"aws_ec2_fences":{"b":{"tags":{"Owner":"me"},"instance_types":["c7i.4xlarge"],"max_instances":1,"max_volume_gb":50,"max_ttl":"1h","subnets":["subnet-12345678"],"security_groups":["bad"]}}}`, "security_groups"},
		{"max_ttl too long", `{"aws_ec2_fences":{"b":{"tags":{"Owner":"me"},"instance_types":["c7i.4xlarge"],"max_instances":1,"max_volume_gb":50,"max_ttl":"48h","subnets":["subnet-12345678"],"security_groups":["sg-12345678"]}}}`, "max_ttl"},
		{"max_instances zero", `{"aws_ec2_fences":{"b":{"tags":{"Owner":"me"},"instance_types":["c7i.4xlarge"],"max_instances":0,"max_volume_gb":50,"max_ttl":"1h","subnets":["subnet-12345678"],"security_groups":["sg-12345678"]}}}`, "max_instances"},
		{"bad shutdown_behavior", `{"aws_ec2_fences":{"b":{"tags":{"Owner":"me"},"instance_types":["c7i.4xlarge"],"max_instances":1,"max_volume_gb":50,"max_ttl":"1h","subnets":["subnet-12345678"],"security_groups":["sg-12345678"],"shutdown_behavior":"stop"}}}`, "shutdown_behavior"},
		{"unknown key", `{"aws_ec2_fences":{"b":{"tags":{"Owner":"me"},"instance_types":["c7i.4xlarge"],"max_instances":1,"max_volume_gb":50,"max_ttl":"1h","subnets":["subnet-12345678"],"security_groups":["sg-12345678"],"bogus":true}}}`, "unknown key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs, _ := ValidateConfig(editReadableMap(t, tc.raw), ws, nil)
			if !strings.Contains(strings.Join(errs, "\n"), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, errs)
			}
		})
	}
}

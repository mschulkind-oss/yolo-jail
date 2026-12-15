package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnvsUserConfigDecodeAndValidate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tomlCfg := `
[envs.triage]
description = "Headless triage runner"
setup = "podman-self"
packs = ["claude"]
packages = ["ripgrep"]
profile = "zai"
network = "bridge"
loopholes = ["github-broker"]
workdir = "~/scratch/triage"
scratch_root = "~/scratch"
ephemeral = true
shims = ["claude", "gh"]

[envs.triage.env]
FOO = "bar"

[envs.host-runner]
setup = "host-self"
shims = ["mytool"]
`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(tomlCfg), 0o644); err != nil {
		t.Fatal(err)
	}

	ws := t.TempDir()
	cfg, err := LoadConfig(ws, false, nil)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	errs, _ := ValidateConfig(cfg, ws, nil)
	if len(errs) > 0 {
		t.Fatalf("unexpected validation errors: %v", errs)
	}

	envs := UserEnvsFromConfig()
	if len(envs) != 2 {
		t.Fatalf("got %d envs, want 2", len(envs))
	}
	tr, ok := LookupEnv("triage")
	if !ok {
		t.Fatal("LookupEnv(triage) = false")
	}
	if tr.Setup != "podman-self" || tr.Network != "bridge" || !tr.Ephemeral {
		t.Errorf("unexpected triage env: %+v", tr)
	}
	if len(tr.Packs) != 1 || tr.Packs[0] != "claude" {
		t.Errorf("triage.Packs = %v, want [claude]", tr.Packs)
	}
	if len(tr.Shims) != 2 || tr.Shims[0] != "claude" || tr.Shims[1] != "gh" {
		t.Errorf("triage.Shims = %v, want [claude gh]", tr.Shims)
	}
	if tr.Profile["*"] != "zai" {
		t.Errorf("triage.Profile = %v, want [*]=zai", tr.Profile)
	}
	if tr.Env["FOO"] != "bar" {
		t.Errorf("triage.Env = %v, want FOO=bar", tr.Env)
	}
}

func TestEnvsRefusedInWorkspaceConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	ws := t.TempDir()
	errs, _ := validateScopedIn(t, ws, "", `{"envs": {"triage": {"setup": "podman-self"}}}`, nil)
	if len(errs) == 0 {
		t.Fatal("expected error for envs in workspace config, got none")
	}
	if !strings.Contains(strings.Join(errs, "\n"), "project cannot define named execution environments") {
		t.Errorf("unexpected error message: %v", errs)
	}
}

func TestEnvsValidationErrors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()

	cases := []struct {
		name    string
		userCfg string
		want    string
	}{
		{
			name:    "invalid shim path",
			userCfg: `{"envs": {"bad": {"shims": ["../evil"]}}}`,
			want:    "invalid command name",
		},
		{
			name:    "unknown field",
			userCfg: `{"envs": {"bad": {"bogus": "x"}}}`,
			want:    "is not an env field",
		},
		{
			name:    "unknown setup",
			userCfg: `{"envs": {"bad": {"setup": "no-such-setup"}}}`,
			want:    "config.envs.bad.setup",
		},
		{
			name:    "invalid env var name",
			userCfg: `{"envs": {"bad": {"env": {"BAD=NAME": "1"}}}}`,
			want:    "invalid variable name",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs, _ := validateScopedIn(t, ws, tc.userCfg, "", nil)
			joined := strings.Join(errs, "\n")
			if !strings.Contains(joined, tc.want) {
				t.Errorf("errs = %q, want substring %q", joined, tc.want)
			}
		})
	}
}

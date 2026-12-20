package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCredentialsOnlyInjectsGrantedKeysAndSkipsGateFloorAndForks pins that
// `yolo host --credentials-only --with-credentials all -- <cmd>` injects granted provider keys,
// skips hostApplyGate / host_floor / fork checks, and succeeds even when an unrelated pack's
// host_floor program materialization would fail on the host.
func TestCredentialsOnlyInjectsGrantedKeysAndSkipsGateFloorAndForks(t *testing.T) {
	withTestFloor(t)
	cfg := `packs = ["zai", "cerebras", "openrouter"]

[env]
set = { PORT = "8080" }

[env.secrets]
set = { ZAI_API_KEY = "tok-z", CEREBRAS_API_KEY = "tok-c", OPENROUTER_API_KEY = "tok-o" }
`
	prepare := func(home string) {
		localPackDir := filepath.Join(home, ".config", "yolo-jail", "local")
		if err := os.MkdirAll(localPackDir, 0o755); err != nil {
			t.Fatal(err)
		}
		// A conventional local pack with a program that cannot materialize on host_floor.
		// Without --credentials-only, hostReadinessAct / host_floor fails the launch.
		badPackTOML := `name = "local"

[[program]]
bin = "broken-tool"
via = "npm"
package = "broken-npm-pkg"
`
		if err := os.WriteFile(filepath.Join(localPackDir, "pack.toml"), []byte(badPackTOML), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Lazy first use (OQ-JHL1): the normal launch runs bash without installing broken-tool, which
	// bash does not need, so it execs; only launching broken-tool would reach its failing install.
	rcNormal, envNormal, errsNormal := hostGateRunIn(t, cfg, wcShell(nil), []string{"--with-credentials", "all"}, "bash", prepare)
	if rcNormal != 0 || envNormal == nil {
		t.Fatalf("expected the normal launch of bash to exec with no first-use install, got rc=%d\n%s",
			rcNormal, errsNormal)
	}

	// With --credentials-only, it skips host_floor, hostApplyGate, and fork checks, and execs directly.
	rc, env, errs := hostGateRunIn(t, cfg, wcShell(nil),
		[]string{"--credentials-only", "--with-credentials", "all"}, "bash", prepare)
	if rc != 0 || env == nil {
		t.Fatalf("--credentials-only --with-credentials all: rc = %d, reached exec = %v\n%s", rc, env != nil, errs)
	}
	for k, want := range map[string]string{
		"ZAI_API_KEY":        "tok-z",
		"CEREBRAS_API_KEY":   "tok-c",
		"OPENROUTER_API_KEY": "tok-o",
		"PORT":               "8080",
	} {
		if env[k] != want {
			t.Errorf("--credentials-only --with-credentials all: %s = %q, want %q\n%s", k, env[k], want, errs)
		}
	}
	for _, want := range []string{
		"Credential grant (--with-credentials all)",
		"  cerebras: CEREBRAS_API_KEY",
		"  openrouter: OPENROUTER_API_KEY",
		"  zai: ZAI_API_KEY",
	} {
		if !strings.Contains(errs, want) {
			t.Errorf("disclosure missing %q:\n%s", want, errs)
		}
	}
}

// TestCredentialsOnlyRequiresWithCredentials pins that `--credentials-only` without
// `--with-credentials` is refused with exit 2 and a clear next-step hint naming `--with-credentials`.
func TestCredentialsOnlyRequiresWithCredentials(t *testing.T) {
	rc, env, errs := hostGateRun(t, wcConfig, wcShell(nil), []string{"--credentials-only"}, "bash")
	if rc != 2 || env != nil {
		t.Fatalf("--credentials-only without --with-credentials: rc = %d (want 2), reached exec = %v\n%s",
			rc, env != nil, errs)
	}
	if !strings.Contains(errs, "--with-credentials") {
		t.Errorf("refusal must name --with-credentials as the next step:\n%s", errs)
	}
}

// TestCredentialsOnlyRefusesIncompatibleFlags pins that conflicting flags (-p / --profile,
// --update / -u) are refused cleanly with exit 2.
func TestCredentialsOnlyRefusesIncompatibleFlags(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags []string
		want  string
	}{
		{
			name:  "profile",
			flags: []string{"--credentials-only", "--with-credentials", "all", "-p", "zai"},
			want:  "--profile",
		},
		{
			name:  "update",
			flags: []string{"--credentials-only", "--with-credentials", "all", "--update"},
			want:  "--update",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rc, env, errs := hostGateRun(t, wcConfig, wcShell(nil), tc.flags, "bash")
			if rc != 2 || env != nil {
				t.Fatalf("%v: rc = %d (want 2), reached exec = %v\n%s", tc.flags, rc, env != nil, errs)
			}
			if !strings.Contains(errs, tc.want) {
				t.Errorf("refusal must name %q:\n%s", tc.want, errs)
			}
			if tc.name == "profile" && (strings.Contains(errs, "keys only") ||
				!strings.Contains(errs, "makes provider credentials available and selects no agent profile")) {
				t.Errorf("profile refusal must describe credentials without excluding native subscription access:\n%s", errs)
			}
		})
	}
}

// TestCredentialsOnlyEnforcesCredentialSafetyAndDisclosures pins that existing credential
// safety checks (secret-in-public-env refusal, withholding ungranted keys, unknown provider
// refusal, and concise disclosure on stderr without leaking secret values) remain enforced.
func TestCredentialsOnlyEnforcesCredentialSafetyAndDisclosures(t *testing.T) {
	t.Run("withholds_ungranted_and_discloses_by_name_only", func(t *testing.T) {
		env, errs := hostGateLaunchWith(t, wcConfig, wcShell(nil),
			[]string{"--credentials-only", "--with-credentials", "zai"}, "bash")
		if env["ZAI_API_KEY"] != "tok-z" {
			t.Errorf("ZAI_API_KEY = %q, want tok-z\n%s", env["ZAI_API_KEY"], errs)
		}
		if env["OPENROUTER_API_KEY"] != "" {
			t.Errorf("ungranted OPENROUTER_API_KEY leaked: %q", env["OPENROUTER_API_KEY"])
		}
		if line := scopeLine(t, errs, "ZAI_API_KEY"); !strings.HasSuffix(line, "): bash only") {
			t.Errorf("expected grant recipient disclosure for ZAI_API_KEY, got %q", line)
		}
		if line := scopeLine(t, errs, "OPENROUTER_API_KEY"); !strings.Contains(line, "withheld") {
			t.Errorf("expected withheld disclosure for OPENROUTER_API_KEY, got %q", line)
		}
		for _, secret := range []string{"tok-z", "tok-c", "tok-o"} {
			if strings.Contains(errs, secret) {
				t.Errorf("disclosure leaked secret value %q:\n%s", secret, errs)
			}
		}
	})

	t.Run("refuses_secret_in_public_env", func(t *testing.T) {
		badCfg := `packs = ["zai"]

[env]
set = { ZAI_API_KEY = "tok-z" }
`
		rc, env, errs := hostGateRun(t, badCfg, wcShell(nil),
			[]string{"--credentials-only", "--with-credentials", "zai"}, "bash")
		if rc == 0 || env != nil {
			t.Fatalf("expected secret in public [env] to be refused, got rc=%d\n%s", rc, errs)
		}
		if !strings.Contains(errs, "ZAI_API_KEY") {
			t.Errorf("refusal should name ZAI_API_KEY:\n%s", errs)
		}
	})

	t.Run("refuses_unknown_provider", func(t *testing.T) {
		rc, env, errs := hostGateRun(t, wcConfig, wcShell(nil),
			[]string{"--credentials-only", "--with-credentials", "zai,nonexistent"}, "bash")
		if rc == 0 || env != nil {
			t.Fatalf("expected unknown provider to be refused, got rc=%d\n%s", rc, errs)
		}
		if !strings.Contains(errs, "nonexistent") {
			t.Errorf("refusal should name unknown provider:\n%s", errs)
		}
	})
}

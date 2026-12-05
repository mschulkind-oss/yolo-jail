package compat

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseSafehouseArgv(t *testing.T) {
	t.Run("flags end at standalone --", func(t *testing.T) {
		argv := []string{"--enable=chromium-headless", "--add-dirs-ro=/extra", "--", "claude", "--model", "opus"}
		inv, err := ParseSafehouseArgv(argv)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !reflect.DeepEqual(inv.Flags.Enables, []string{"chromium-headless"}) {
			t.Errorf("got enables %v, want [chromium-headless]", inv.Flags.Enables)
		}
		if !reflect.DeepEqual(inv.Flags.AddDirsRO, []string{"/extra"}) {
			t.Errorf("got addDirsRO %v, want [/extra]", inv.Flags.AddDirsRO)
		}
		if inv.Command != "claude" {
			t.Errorf("got command %q, want claude", inv.Command)
		}
		if !reflect.DeepEqual(inv.Args, []string{"--model", "opus"}) {
			t.Errorf("got args %v, want [--model opus]", inv.Args)
		}
	})

	t.Run("flags end at first positional argument", func(t *testing.T) {
		argv := []string{"--enable=cloud-credentials", "codex", "--flag", "val"}
		inv, err := ParseSafehouseArgv(argv)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !reflect.DeepEqual(inv.Flags.Enables, []string{"cloud-credentials"}) {
			t.Errorf("got enables %v, want [cloud-credentials]", inv.Flags.Enables)
		}
		if inv.Command != "codex" {
			t.Errorf("got command %q, want codex", inv.Command)
		}
		if !reflect.DeepEqual(inv.Args, []string{"--flag", "val"}) {
			t.Errorf("got args %v, want [--flag val]", inv.Args)
		}
	})

	t.Run("NAME=VALUE words after -- are captured", func(t *testing.T) {
		argv := []string{"--", "API_KEY=secret", "DEBUG=1", "claude"}
		inv, err := ParseSafehouseArgv(argv)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !reflect.DeepEqual(inv.EnvVarsAfterDash, []string{"API_KEY=secret", "DEBUG=1"}) {
			t.Errorf("got EnvVarsAfterDash %v, want [API_KEY=secret DEBUG=1]", inv.EnvVarsAfterDash)
		}
		if inv.Command != "claude" {
			t.Errorf("got command %q, want claude", inv.Command)
		}
	})

	t.Run("--stdout before command refuses policy-only", func(t *testing.T) {
		argv := []string{"--stdout", "claude"}
		_, err := ParseSafehouseArgv(argv)
		if err == nil {
			t.Fatalf("expected refusal for --stdout before command, got nil")
		}
		refusal, ok := err.(*RefusalError)
		if !ok || !strings.Contains(refusal.Message, "--stdout requests policy output") {
			t.Errorf("expected RefusalError naming policy output, got %v", err)
		}
		if !strings.Contains(refusal.NextStep, "yolo import safehouse --dry-run") {
			t.Errorf("expected NextStep naming dry-run, got %v", refusal.NextStep)
		}
	})

	t.Run("--stdout after command stays a command arg", func(t *testing.T) {
		argv := []string{"claude", "--stdout", "--other"}
		inv, err := ParseSafehouseArgv(argv)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if inv.Command != "claude" {
			t.Errorf("got command %q, want claude", inv.Command)
		}
		if !reflect.DeepEqual(inv.Args, []string{"--stdout", "--other"}) {
			t.Errorf("got args %v, want [--stdout --other]", inv.Args)
		}
	})

	t.Run("no command has HasCommand=false", func(t *testing.T) {
		argv := []string{"--enable=chromium-headless"}
		inv, err := ParseSafehouseArgv(argv)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if inv.HasCommand {
			t.Errorf("expected HasCommand=false, got true")
		}
	})

	t.Run("--explain alone is allowed", func(t *testing.T) {
		argv := []string{"--explain", "claude"}
		inv, err := ParseSafehouseArgv(argv)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !inv.Flags.Explain {
			t.Errorf("expected Explain=true")
		}
		if inv.Command != "claude" {
			t.Errorf("got command %q, want claude", inv.Command)
		}
	})

	t.Run("skip-permissions flags are stripped", func(t *testing.T) {
		argv := []string{"claude", "--dangerously-skip-permissions", "--yolo", "--other", "arg"}
		inv, err := ParseSafehouseArgv(argv)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !reflect.DeepEqual(inv.Args, []string{"--other", "arg"}) {
			t.Errorf("got args %v, want [--other arg]", inv.Args)
		}
	})
}

func TestParseSafehouseFile(t *testing.T) {
	t.Run("valid file with all keys, comments, blanks", func(t *testing.T) {
		content := `# Safehouse config file
add-dirs-ro = /Users/test/ro1, /Users/test/ro2
add-dirs = /Users/test/rw

enable = chromium-headless, cloud-credentials
append-profile = overrides.sb
`
		cfg, err := ParseSafehouseFile(content)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !reflect.DeepEqual(cfg.AddDirsRO, []string{"/Users/test/ro1", "/Users/test/ro2"}) {
			t.Errorf("got AddDirsRO %v", cfg.AddDirsRO)
		}
		if !reflect.DeepEqual(cfg.AddDirs, []string{"/Users/test/rw"}) {
			t.Errorf("got AddDirs %v", cfg.AddDirs)
		}
		if !reflect.DeepEqual(cfg.Enables, []string{"chromium-headless", "cloud-credentials"}) {
			t.Errorf("got Enables %v", cfg.Enables)
		}
		if !reflect.DeepEqual(cfg.AppendProfiles, []string{"overrides.sb"}) {
			t.Errorf("got AppendProfiles %v", cfg.AppendProfiles)
		}
	})

	t.Run("unknown key refuses", func(t *testing.T) {
		content := `add-dirs-ro = /tmp
custom-key = foo
`
		_, err := ParseSafehouseFile(content)
		if err == nil {
			t.Fatalf("expected refusal for unknown key, got nil")
		}
		refusal, ok := err.(*RefusalError)
		if !ok || !strings.Contains(refusal.Message, "unknown key \"custom-key\"") {
			t.Errorf("expected RefusalError naming custom-key, got %v", err)
		}
	})

	t.Run("malformed line refuses", func(t *testing.T) {
		content := `add-dirs-ro = /tmp
this is not key value
`
		_, err := ParseSafehouseFile(content)
		if err == nil {
			t.Fatalf("expected refusal for malformed line, got nil")
		}
		refusal, ok := err.(*RefusalError)
		if !ok || !strings.Contains(refusal.Message, "malformed line") {
			t.Errorf("expected RefusalError naming malformed line, got %v", err)
		}
	})
}

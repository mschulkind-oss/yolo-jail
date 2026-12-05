package compat

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseSandVaultArgv(t *testing.T) {
	t.Run("basic command with session flag and args", func(t *testing.T) {
		argv := []string{"-b", "claude", "--", "--model", "sonnet"}
		inv, err := ParseSandVaultArgv(argv, "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !inv.Flags.Browser {
			t.Errorf("expected Browser=true")
		}
		if inv.Command != "claude" {
			t.Errorf("got command %q, want claude", inv.Command)
		}
		if !reflect.DeepEqual(inv.Args, []string{"--model", "sonnet"}) {
			t.Errorf("got args %v, want [--model sonnet]", inv.Args)
		}
	})

	t.Run("command aliases normalized", func(t *testing.T) {
		aliases := []struct {
			raw  string
			norm string
		}{
			{"cl", "claude"},
			{"co", "codex"},
			{"o", "opencode"},
			{"p", "pi"},
			{"s", "shell"},
			{"g", "gemini"},
			{"m", "muse"},
		}
		for _, a := range aliases {
			inv, err := ParseSandVaultArgv([]string{a.raw}, "")
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", a.raw, err)
			}
			if inv.Command != a.norm {
				t.Errorf("alias %q normalized to %q, want %q", a.raw, inv.Command, a.norm)
			}
		}
	})

	t.Run("SANDVAULT_ARGS prepended with xargs quoting", func(t *testing.T) {
		env := `-b --endpoint 'http://localhost:8080/v1' -vv`
		argv := []string{"claude", "--", "prompt"}
		inv, err := ParseSandVaultArgv(argv, env)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !inv.Flags.Browser {
			t.Errorf("expected Browser=true")
		}
		if inv.Flags.Endpoint != "http://localhost:8080/v1" {
			t.Errorf("got Endpoint %q, want http://localhost:8080/v1", inv.Flags.Endpoint)
		}
		if inv.Flags.Verbosity != 2 {
			t.Errorf("got Verbosity %d, want 2", inv.Flags.Verbosity)
		}
		if inv.Command != "claude" {
			t.Errorf("got command %q, want claude", inv.Command)
		}
		if !reflect.DeepEqual(inv.Args, []string{"prompt"}) {
			t.Errorf("got args %v, want [prompt]", inv.Args)
		}
	})

	t.Run("build and uninstall refuse", func(t *testing.T) {
		for _, cmd := range []string{"build", "b", "uninstall", "u"} {
			_, err := ParseSandVaultArgv([]string{cmd}, "")
			if err == nil {
				t.Fatalf("expected refusal for command %q, got nil", cmd)
			}
			refusal, ok := err.(*RefusalError)
			if !ok || !strings.Contains(refusal.Message, "maintenance command") {
				t.Errorf("for %q, expected RefusalError naming maintenance command, got %v", cmd, err)
			}
		}
	})

	t.Run("-c / --clone refuses", func(t *testing.T) {
		_, err := ParseSandVaultArgv([]string{"-c", "claude"}, "")
		if err == nil {
			t.Fatalf("expected refusal for -c/--clone, got nil")
		}
		refusal, ok := err.(*RefusalError)
		if !ok || !strings.Contains(refusal.Message, "--clone was removed") {
			t.Errorf("expected RefusalError naming clone, got %v", err)
		}
	})

	t.Run("skip-permissions flags stripped", func(t *testing.T) {
		argv := []string{"claude", "--", "--dangerously-skip-permissions", "--yolo", "run"}
		inv, err := ParseSandVaultArgv(argv, "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !reflect.DeepEqual(inv.Args, []string{"run"}) {
			t.Errorf("got args %v, want [run]", inv.Args)
		}
	})
}

func TestValidateSandVaultWorkspace(t *testing.T) {
	const user = "alice"
	validShared := "/Users/Shared/sv-alice/myrepo"

	t.Run("valid workspace inside shared area", func(t *testing.T) {
		if err := ValidateSandVaultWorkspace(validShared, user, ""); err != nil {
			t.Errorf("unexpected error for %s: %v", validShared, err)
		}
	})

	t.Run("workspace outside shared area refuses", func(t *testing.T) {
		outside := "/Users/alice/projects/myrepo"
		err := ValidateSandVaultWorkspace(outside, user, "")
		if err == nil {
			t.Fatalf("expected refusal for outside directory %s, got nil", outside)
		}
		refusal, ok := err.(*RefusalError)
		if !ok || !strings.Contains(refusal.Message, "outside the SandVault shared area") {
			t.Errorf("expected RefusalError, got %v", err)
		}
	})

	t.Run("requested path differing from current directory refuses", func(t *testing.T) {
		err := ValidateSandVaultWorkspace(validShared, user, "/Users/Shared/sv-alice/otherrepo")
		if err == nil {
			t.Fatalf("expected refusal when requested path != current dir, got nil")
		}
		refusal, ok := err.(*RefusalError)
		if !ok || !strings.Contains(refusal.Message, "different from the current directory") {
			t.Errorf("expected RefusalError, got %v", err)
		}
	})
}

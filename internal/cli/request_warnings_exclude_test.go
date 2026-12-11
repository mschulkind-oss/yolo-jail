package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRequestSummarizesPersonalTomlWarnings(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.git]\nalways = [\"fetch\"]\non_request = [\"push\"]\n\n[allow.github]\nalways = [\"read\"]\n")
	userDir := filepath.Dir(fx.userConfig)
	// Include personal.toml and put a model-gap warning in personal.toml
	// (a selected bedrock model without price facts triggers a preexisting + ConfigCheck warning).
	userCfg := "packs = [\"git\", \"github\", \"claude\", \"bedrock\"]\ninclude_if_found = [\"personal.toml\"]\n\n[allow.git]\nalways = [\"fetch\"]\non_request = [\"push\"]\n\n[allow.github]\nalways = [\"read\"]\n"
	if err := os.WriteFile(fx.userConfig, []byte(userCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	personalCfg := "[active_provider]\ndefault = \"bedrock\"\n\n[providers.bedrock.models.\"global.anthropic.claude-haiku-5-5\"]\nname = \"Haiku 5.5\"\ncontext = 1000000\n"
	if err := os.WriteFile(filepath.Join(userDir, "personal.toml"), []byte(personalCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	// Verify `yolo config check` still reports the personal.toml warning directly.
	checkRC, checkOut, checkErrs := captureStd(t, func() int { return runConfigCheck([]string{}, os.Stdout, os.Stderr) })
	if checkRC != 0 {
		t.Fatalf("yolo config check failed: rc=%d\nout:\n%s\nerr:\n%s", checkRC, checkOut, checkErrs)
	}
	if !strings.Contains(checkOut, "personal.toml") {
		t.Fatalf("expected yolo config check to report personal.toml warning, got:\n%s", checkOut)
	}

	// `yolo request --dry-run` suppresses the wall of personal.toml warnings on stderr.
	dryRC, dryOut, dryErrs := captureStd(t, func() int {
		return registry["request"]([]string{"request", "git", "push", "main", "--dry-run"})
	})
	if dryRC != 0 {
		t.Fatalf("request --dry-run failed: rc=%d\nout:\n%s\nerr:\n%s", dryRC, dryOut, dryErrs)
	}
	if strings.Contains(dryErrs, "claude-haiku-5-5") || strings.Contains(dryErrs, "no authored price facts") {
		t.Errorf("request --dry-run leaked personal.toml warning details to stderr:\n%s", dryErrs)
	}

	// Real `yolo request` summarizes personal.toml warnings instead of printing details.
	rc, out, errs := captureStd(t, func() int {
		return registry["request"]([]string{"request", "git", "push", "main"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	if strings.Contains(out, "claude-haiku-5-5") || strings.Contains(out, "no authored price facts") {
		t.Errorf("yolo request leaked personal.toml warning details to stdout:\n%s", out)
	}
	if strings.Contains(errs, "claude-haiku-5-5") || strings.Contains(errs, "no authored price facts") {
		t.Errorf("yolo request leaked personal.toml warning details to stderr:\n%s", errs)
	}
	if !strings.Contains(out, "unrelated personal.toml") {
		t.Errorf("expected summary of suppressed personal.toml warnings in stdout:\n%s", out)
	}
	if !strings.Contains(errs, "unrelated personal.toml") {
		t.Errorf("expected summary of omitted personal.toml warnings in stderr:\n%s", errs)
	}
}

func TestRequestOffersGitInfoExcludeWhenCreatingProjectConfig(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.git]\nalways = [\"fetch\"]\non_request = [\"push\", \"new_branches\"]\n\n[allow.github]\nalways = [\"read\"]\n")
	wsDir := filepath.Dir(fx.project)
	if err := os.Remove(fx.project); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-C", wsDir, "init", "-q")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %v\n%s", err, out)
	}
	excludePath := filepath.Join(wsDir, ".git", "info", "exclude")
	excludeBefore, err := os.ReadFile(excludePath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	// First request creates yolo-jail.toml and offers .git/info/exclude without editing it.
	rc, out, errs := captureStd(t, func() int {
		return registry["request"]([]string{"request", "git", "push", "main"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	if !strings.Contains(out, ".git/info/exclude") || !strings.Contains(out, "/yolo-jail.toml") {
		t.Errorf("expected .git/info/exclude guidance when creating yolo-jail.toml:\n%s", out)
	}
	excludeAfter, err := os.ReadFile(excludePath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if string(excludeAfter) != string(excludeBefore) {
		t.Errorf("yolo request modified .git/info/exclude:\nbefore: %q\nafter:  %q", excludeBefore, excludeAfter)
	}

	// Second request updates existing yolo-jail.toml and does not repeat the creation note.
	rc2, out2, errs2 := captureStd(t, func() int {
		return registry["request"]([]string{"request", "git", "new_branches"})
	})
	assertPublicPostWriteCheck(t, rc2, out2, errs2)
	if strings.Contains(out2, ".git/info/exclude") {
		t.Errorf("unexpected .git/info/exclude note when yolo-jail.toml already existed:\n%s", out2)
	}
}

func TestRequestSkipsGitInfoExcludeNoteWhenAlreadyIgnored(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "[allow.git]\nalways = [\"fetch\"]\non_request = [\"push\"]\n\n[allow.github]\nalways = [\"read\"]\n")
	wsDir := filepath.Dir(fx.project)
	if err := os.Remove(fx.project); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-C", wsDir, "init", "-q")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %v\n%s", err, out)
	}
	excludePath := filepath.Join(wsDir, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(excludePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(excludePath, []byte("/yolo-jail.toml\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rc, out, errs := captureStd(t, func() int {
		return registry["request"]([]string{"request", "git", "push", "main"})
	})
	assertPublicPostWriteCheck(t, rc, out, errs)
	if strings.Contains(out, ".git/info/exclude") {
		t.Errorf("unexpected .git/info/exclude note when already ignored:\n%s", out)
	}
}

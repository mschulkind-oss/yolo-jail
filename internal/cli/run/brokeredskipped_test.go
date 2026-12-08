package run

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/testconfig"
)

// brokeredskipped_test.go pins, through the launch's own config read and gate (and so `yolo
// config apply`'s, which runs both: liveapply.go), that a project broker request outside the
// user's ceiling is said, with `yolo allow <source> on_request <capability>` alone on its line
// and `yolo config apply` after it (docs/reference/config/user-config.md#what-a-jail-may-do-with-your-logins). Before the fix the owner of
// this repository approved `requests.github.runs` at the gate, was told nothing,
// and a later dispatch from the jail still asked.

func skippedBrokerOptions(t *testing.T) (*Options, *bytes.Buffer) {
	t.Helper()
	user := testconfig.User(t, "packs = [\"git\", \"github\"]\n\n[allow.github]\nalways = [\"read\"]\n")
	ws := testconfig.Workspace(t, "[requests.github]\n"+
		"runs = [\"release-request.yml\", \"nightly-macos.yml\"]\n"+
		"approve_runs = [\"github-actions[bot]\"]\n")
	if err := os.MkdirAll(filepath.Join(ws.Root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws.Root, ".git", "config"),
		[]byte("[remote \"origin\"]\n\turl = https://github.com/acme/repo.git\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	o := &Options{Workspace: ws.Root, Stdout: &buf, Stderr: &buf,
		IsTTYStdin: func() bool { return false }, IsTTYStdout: func() bool { return false },
		IsTTYStderr: func() bool { return false }, Getenv: os.Getenv}
	t.Setenv("HOME", user.Root)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_WORKSPACE", "")
	loopholes.ResetPackModules()
	t.Cleanup(loopholes.ResetPackModules)
	return o, &buf
}

func lineIs(out, want string) bool {
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}

func TestTheLaunchSaysABrokerRequestOutsideTheCeilingIsSkipped(t *testing.T) {
	o, buf := skippedBrokerOptions(t)
	merged, ok := o.loadAndValidateConfig()
	if !ok {
		t.Fatalf("a skipped request refused the launch:\n%s", buf.String())
	}
	// On a launch or `yolo config apply` with pending gate changes, loadAndValidateConfig does not
	// duplicate the skipped-request warnings that the gate will show.
	if strings.Contains(buf.String(), "This project asks to use") {
		t.Fatalf("loadAndValidateConfig duplicated skipped-request warnings before the gate:\n%s", buf.String())
	}

	// The gate, with no terminal to ask on, refuses showing the grouped lines once.
	buf.Reset()
	if o.checkConfigChanges(merged, "podman") {
		t.Fatalf("an unapproved workspace config passed a non-interactive gate:\n%s", buf.String())
	}
	got := buf.String()
	for _, want := range []string{"Host access this project asks for that your config does not allow:",
		"yolo allow github on_request runs", "yolo allow github on_request approve_runs", "yolo config apply"} {
		if !lineIs(got, want) {
			t.Fatalf("the gate's refusal lacks the line %q:\n%s", want, got)
		}
	}
	if count := strings.Count(got, "yolo allow github on_request runs"); count != 1 {
		t.Fatalf("runs allow command appeared %d times, want 1:\n%s", count, got)
	}
	if count := strings.Count(got, "yolo config apply"); count != 1 {
		t.Fatalf("yolo config apply appeared %d times, want 1:\n%s", count, got)
	}

	// Once the workspace config is approved, the gate no longer prompts, so runConfigGate surfaces
	// the grouped warning once.
	o.AcceptConfigChanges = true
	buf.Reset()
	if !o.checkConfigChanges(merged, "podman") {
		t.Fatalf("AcceptConfigChanges failed:\n%s", buf.String())
	}
	o.AcceptConfigChanges = false
	buf.Reset()
	if !o.checkConfigChanges(merged, "podman") {
		t.Fatalf("already-approved workspace failed:\n%s", buf.String())
	}
	got = buf.String()
	for _, want := range []string{"yolo allow github on_request runs", "yolo allow github on_request approve_runs", "yolo config apply"} {
		if !lineIs(got, want) {
			t.Fatalf("already-approved gate lacks the line %q:\n%s", want, got)
		}
	}
	if count := strings.Count(got, "This project asks to use github"); count != 1 {
		t.Fatalf("already-approved warning repeated boilerplate %d times, want 1:\n%s", count, got)
	}
}

func TestConfigApplyDeduplicatesMultiCapabilityDisallowedRequests(t *testing.T) {
	user := testconfig.User(t, "packs = [\"git\", \"github\"]\n\n[allow.github]\nalways = [\"read\"]\n")
	ws := testconfig.Workspace(t, "[requests.github]\n"+
		"create_pr = true\n"+
		"runs = [\"release.yml\"]\n"+
		"approve_runs = [\"github-actions[bot]\"]\n"+
		"[requests.github.working_set]\n"+
		"approve_prs = true\n"+
		"[requests.github.all]\n"+
		"comment_issues = true\n"+
		"edit_issues = true\n")
	if err := os.MkdirAll(filepath.Join(ws.Root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws.Root, ".git", "config"),
		[]byte("[remote \"origin\"]\n\turl = https://github.com/acme/repo.git\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	o := &Options{Workspace: ws.Root, Stdout: &buf, Stderr: &buf,
		Stdin:      strings.NewReader("n\n"),
		IsTTYStdin: func() bool { return true }, IsTTYStdout: func() bool { return false },
		IsTTYStderr: func() bool { return false }, Getenv: os.Getenv}
	t.Setenv("HOME", user.Root)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_WORKSPACE", "")
	loopholes.ResetPackModules()
	t.Cleanup(loopholes.ResetPackModules)

	merged, ok := o.loadAndValidateConfig()
	if !ok {
		t.Fatalf("loadAndValidateConfig failed:\n%s", buf.String())
	}
	hooks := &gateHooks{apply: true}
	if o.runConfigGate(merged, "podman", hooks) {
		t.Fatalf("expected n to decline:\n%s", buf.String())
	}
	got := buf.String()
	if strings.Contains(got, "This project asks to use") {
		t.Fatalf("apply output duplicated pre-gate warnings:\n%s", got)
	}
	if count := strings.Count(got, "Host access this project asks for that your config does not allow:"); count != 1 {
		t.Fatalf("gate heading count = %d, want 1:\n%s", count, got)
	}
	if count := strings.Count(got, "not allowed on request by your config"); count != 1 {
		t.Fatalf("boilerplate sentence count = %d, want 1:\n%s", count, got)
	}
	for _, capName := range []string{"create_pr", "runs", "approve_runs", "working_set.approve_prs", "all.comment_issues", "all.edit_issues"} {
		want := "yolo allow github on_request " + capName
		if !lineIs(got, want) {
			t.Fatalf("apply output missing %q:\n%s", want, got)
		}
		if count := strings.Count(got, want); count != 1 {
			t.Fatalf("allow command %q appeared %d times, want 1:\n%s", want, count, got)
		}
	}
}

package cli

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
)

// stubApplyJailLaunch replaces the launch `yolo apply` runs at the jail notch with one that
// counts its calls and returns rc, so a test sees the verb reach it without a container.
func stubApplyJailLaunch(t *testing.T, rc int) *int {
	t.Helper()
	calls := 0
	prev := applyJailLaunch
	applyJailLaunch = func(string) int { calls++; return rc }
	t.Cleanup(func() { applyJailLaunch = prev })
	return &calls
}

// TestApplyAtJailRunsTheLaunchsReadinessAct pins JR-D1 (docs/reference/program-readiness.md):
// at the jail notch `yolo apply` IS the launch `yolo -- true` performs, which installs every
// program a selected pack declares (OQ-JR1), and its status is that launch's. It used to be a
// pointer that said the launch installs nothing; the line it prints now says what the launch
// does, attach included, since an attach is the one launch that installs nothing.
func TestApplyAtJailRunsTheLaunchsReadinessAct(t *testing.T) {
	_, repo := withHomeAndCwd(t)
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{}`)
	calls := stubApplyJailLaunch(t, 78)

	var out, errw bytes.Buffer
	if rc := applyMain([]string{"--setup", "podman-self"}, &out, &errw, false, nil); rc != 78 {
		t.Errorf("apply --setup podman-self rc = %d, want the launch's own status (78)\nstdout:\n%s\nstderr:\n%s",
			rc, out.String(), errw.String())
	}
	if *calls != 1 {
		t.Fatalf("apply --setup podman-self ran the launch %d times, want once", *calls)
	}
	got := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{"readiness act", "`yolo -- true`", "installs every program they declare",
		"builds the image (on a container runtime; macos-user has none)", "attached to instead, and that installs nothing",
		// macos-user's stage does not run the readiness act yet (JR-D2): the line must not promise it there.
		"on macos-user each installs the first time it is run"} {
		if !strings.Contains(got, want) {
			t.Errorf("apply --setup podman-self does not say %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "NOT installed by the launch") {
		t.Errorf("apply --setup podman-self still says the launch installs no program:\n%s", got)
	}
}

// --dry-run at the jail notch launches nothing and prints the description the launch would
// provision.
func TestApplyAtJailDryRunLaunchesNothing(t *testing.T) {
	_, repo := withHomeAndCwd(t)
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{}`)
	calls := stubApplyJailLaunch(t, 1)

	var out, errw bytes.Buffer
	if rc := applyMain([]string{"--setup", "podman-self", "--dry-run"}, &out, &errw, false, nil); rc != 0 {
		t.Fatalf("apply --setup podman-self --dry-run rc = %d\nstdout:\n%s\nstderr:\n%s", rc, out.String(), errw.String())
	}
	if *calls != 0 {
		t.Errorf("--dry-run launched a jail")
	}
	if !strings.Contains(out.String(), "nothing is launched") {
		t.Errorf("--dry-run does not say it launched nothing:\n%s", out.String())
	}
}

// THE SEAM'S PRODUCTION VALUE is `yolo -- true`: run's own pipeline, with `true` as the command.
// A test that stubbed the seam and stopped there would pass for a verb that launched anything.
func TestApplyJailLaunchIsYoloDashDashTrue(t *testing.T) {
	_, repo := withHomeAndCwd(t)
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{}`)
	var seen run.Options
	launched := 0
	prev := launchRunPipeline
	launchRunPipeline = func(o run.Options) int { seen = o; launched++; return 0 }
	t.Cleanup(func() { launchRunPipeline = prev })

	if rc := applyJailLaunch(""); rc != 0 || launched != 1 {
		t.Fatalf("applyJailLaunch rc=%d, launched %d time(s); want the run pipeline once", rc, launched)
	}
	if !slices.Equal(seen.Args, []string{"true"}) {
		t.Errorf("the launch's command is %q, want exactly [true]", seen.Args)
	}
	if seen.SetupName != "" {
		t.Errorf("a bare apply's launch names setup %q, want none: it selects as `yolo -- true` does", seen.SetupName)
	}
}

// `--setup podman-self` IS THE SETUP THE LAUNCH RUNS. The launch selects its own setup unless it
// is told otherwise (run.resolveSetup), so a verb that dropped the flag provisioned whatever the
// config selected, or refused a `confinement: host` config naming the key the user had
// overridden. Driven through applyMain with the run pipeline substituted, so the assertion is
// downstream of the flag's whole path: the verb's parse, applyJailLaunch, runRun's parse.
func TestApplyAtJailCarriesTheFlagIntoTheLaunch(t *testing.T) {
	_, repo := withHomeAndCwd(t)
	writeFile(t, filepath.Join(repo, "yolo-jail.jsonc"), `{"confinement": "host"}`)
	var seen run.Options
	launched := 0
	prev := launchRunPipeline
	launchRunPipeline = func(o run.Options) int { seen = o; launched++; return 0 }
	t.Cleanup(func() { launchRunPipeline = prev })

	var out, errw bytes.Buffer
	if rc := applyMain([]string{"--setup", "podman-self"}, &out, &errw, false, nil); rc != 0 || launched != 1 {
		t.Fatalf("apply --setup podman-self rc=%d, launched %d time(s)\nstdout:\n%s\nstderr:\n%s",
			rc, launched, out.String(), errw.String())
	}
	if seen.SetupName != "podman-self" {
		t.Errorf("the launch's setup is %q, want podman-self: it would select its own and refuse", seen.SetupName)
	}
}

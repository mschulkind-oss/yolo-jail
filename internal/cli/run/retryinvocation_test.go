package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/patchrecovery"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/provision"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

func TestLaunchRetryInvocationReachesTheJailAndImageRefusal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	o, _ := pastaHostOptions(t, "/ws", home, false)
	o.Invocation = []string{"-p", "a profile", "--", "bash", "-lc", "printf '%s' \"$HOME\""}
	o.Getenv = func(string) string { return "" }
	want := shquote.Join(append([]string{filepath.Base(os.Args[0])}, o.Invocation...))
	wsState := t.TempDir()
	argv := o.assembleRunCmd(relocationInput(t, "podman", wsState, nil))
	if got, ok := envValue(argv, paths.LaunchInvocationEnv); ok {
		t.Fatalf("jail retry hint rides the environment as %q; it must be the mounted file", got)
	}
	if data, err := os.ReadFile(filepath.Join(wsState, paths.LaunchInvocationFileName)); err != nil || string(data) != want {
		t.Fatalf("jail retry hint file = %q (err %v); want %q", data, err, want)
	}
	if got := o.imageLoadOptions(jsonx.NewOrderedMap(), "podman", "/repo", storePackagesPlan{}).Invocation; got != want {
		t.Fatalf("image retry = %q, want %q", got, want)
	}
	hatches := o.retryHatches([]patchrecovery.Hatch{{Env: paths.AllowMissingProgramsEnv, Value: "1", Label: "start without it"}})
	text := patchrecovery.Section(patchrecovery.StartAnyway, hatches, false)
	if !strings.Contains(text, "  start without it:\n  "+paths.AllowMissingProgramsEnv+"=1 "+want+"\n") {
		t.Fatalf("retry not independently copyable: %s", text)
	}
}

func TestProvisioningRefusalShowsTheHostWorkspaceLog(t *testing.T) {
	f := newStageFixture(t, provision.RefusedStatus)
	workspace := filepath.Join(f.home, "host workspace '$%s'")
	o := Options{Workspace: workspace, Getenv: func(string) string { return "" }}
	rc, _, stderr := f.runFirstSession(t, o.provisionStage, "echo SHOULD_NOT_RUN")
	if rc != provision.StageRefusedStatus {
		t.Fatalf("rc=%d: %s", rc, stderr)
	}
	if !strings.Contains(stderr, "log: "+provision.StartupLog(workspace)) {
		t.Fatalf("refusal does not show literal host path: %s", stderr)
	}
	if strings.Contains(stderr, "log: /workspace/.yolo/logs/startup.log") {
		t.Fatalf("host stderr exposed container path: %s", stderr)
	}
	if _, err := os.Stat(f.log); err != nil {
		t.Fatalf("stage did not write its in-jail log: %v", err)
	}
}

func TestMacosUserLaunchForwardsDisplayInvocation(t *testing.T) {
	r := runMacosUserSlot(t, func(o *Options) { o.Invocation = []string{"-p", "a profile", "--", "tool"} })
	want := shquote.Join([]string{filepath.Base(os.Args[0]), "-p", "a profile", "--", "tool"})
	if !r.ran {
		t.Fatalf("backend not reached: %s", r.out)
	}
	got, ok := r.env.Get(paths.LaunchInvocationEnv)
	if !ok || got != want {
		t.Fatalf("Mac launch invocation = %v, present=%v, want %q", got, ok, want)
	}
}

package run

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// scopeKeyRepo is the repository a named `[repos.outside]` table asks for in these tests.
const scopeKeyRepo = "acme/outside"

// namedRepoApplyFixture is the github broker of TestANamedRepositoryIsApprovedAtTheGateAndReachesTheBroker
// with a running jail, an empty effective-config baseline, and a workspace whose `[repos.outside]` table
// is the change the apply sees. The live scope file it returns is the caller's to set.
func namedRepoApplyFixture(t *testing.T) (o *Options, buf *strings.Builder) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the fixture daemon is /bin/cp")
	}
	o, buf, marker := brokeredFixtureBlock(t, true,
		`{"source": "github", "remote_host": "github.com", "read_capability": "read"}`)
	mod := filepath.Join(t.TempDir(), "github-broker")
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name": "github-broker", "transport": "loopback-tls", "lifecycle": "spawned",
	  "host_daemon": {"cmd": ["/bin/cp", "{repository_scope}", "` + marker + `"], "publishes": "socket"},
	  "brokered": {"source": "github", "remote_host": "github.com", "read_capability": "read"}}`
	if err := os.WriteFile(filepath.Join(mod, "manifest.jsonc"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	loopholes.SetPackModules([]loopholes.PackModule{{Dir: mod, Pack: "github", HostExecApproved: true}})
	if err := os.RemoveAll(filepath.Join(o.Workspace, ".git")); err != nil {
		t.Fatal(err)
	}
	userDir := filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail")
	if err := os.RemoveAll(userDir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(userDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, paths.UserConfigTOMLName),
		[]byte("[allow.github]\nalways = [\"read\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(o.Workspace, config.WorkspaceTOMLConfigName),
		[]byte("[repos.outside]\nrepo = \"github.com/"+scopeKeyRepo+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.WriteWorkspaceBootBaseline(o.Workspace, "podman-self", jsonx.NewOrderedMap()); err != nil {
		t.Fatal(err)
	}
	return o, buf
}

// namedRepoLaunchConfig is the config the launch composed for this workspace, as the gate reads it
// (gateReadIsLoaded compares the same two values): what liveApply is handed.
func namedRepoLaunchConfig(t *testing.T, o *Options) *jsonx.OrderedMap {
	t.Helper()
	read, err := config.ReadWorkspaceForGate(o.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	composed, err := config.ComposeWithWorkspaceReadAndTrial(o.Workspace, read.Config, o.TrialLayer)
	if err != nil {
		t.Fatal(err)
	}
	return config.AfterBrokerSwitchCarry(o.Workspace, composed)
}

// foldedInBaseline reports whether key is in the effective-config record of the workspace.
func foldedInBaseline(t *testing.T, o *Options, key string) bool {
	t.Helper()
	boot, ok, _ := config.ReadWorkspaceBootBaseline(o.Workspace, "podman-self")
	if !ok {
		t.Fatal("no effective-config record")
	}
	_, has := boot.Get(key)
	return has
}

// namedRepoApply runs the apply for the named-repository change with the answer, the live scope
// file, and the scope step the test sets, and returns the exit code and the repositories the step
// wrote (nil when it wrote none).
func namedRepoApply(t *testing.T, answerWith string, live bool, step error) (rc int, replaced []string, buf *strings.Builder, o *Options) {
	t.Helper()
	o, buf = namedRepoApplyFixture(t)
	answer(o, answerWith)
	swapSeam(t, &liveScopeFilesSeam, func(_ context.Context, source, _, _ string) ([]liveScopeFile, error) {
		if source != "github" {
			return nil, nil
		}
		return []liveScopeFile{{Path: "/scope/1", LiveScope: live, File: brokerscope.File{Source: "github"}}}, nil
	})
	swapSeam(t, &replaceScopeAccessSeam, func(_ context.Context, _ string, _ brokerscope.File, repos []string, _ []brokerscope.Grant, _ []brokerscope.ApprovedRemote) error {
		replaced = repos
		return step
	})
	rc = o.liveApply(namedRepoLaunchConfig(t, o), "podman", "yolo-ws", nil, applyMode{running: true})
	return rc, replaced, buf, o
}

// TestANamedRepoChangeAppliesAndFoldsWhenTheScopeStepSucceeds is c6's applied and folded case for
// `repos`: the broker's scope file takes the approved repository, and the key folds.
func TestANamedRepoChangeAppliesAndFoldsWhenTheScopeStepSucceeds(t *testing.T) {
	rc, replaced, buf, o := namedRepoApply(t, "y", true, nil)
	if rc != 0 {
		t.Fatalf("rc = %d, want 0\n%s", rc, buf.String())
	}
	if !slices.Equal(replaced, []string{scopeKeyRepo}) {
		t.Errorf("the scope file took %v, want [%s]", replaced, scopeKeyRepo)
	}
	if !foldedInBaseline(t, o, "repos") {
		t.Errorf("repos did not fold into the effective-config record:\n%s", buf.String())
	}
}

// TestANamedRepoWideningAnsweredNWritesNothing is c6's widening case: a N answer leaves the scope
// file alone and folds nothing.
func TestANamedRepoWideningAnsweredNWritesNothing(t *testing.T) {
	_, replaced, buf, o := namedRepoApply(t, "n", true, nil)
	if replaced != nil {
		t.Errorf("a declined widening rewrote the scope file with %v", replaced)
	}
	if foldedInBaseline(t, o, "repos") {
		t.Errorf("a declined widening folded repos:\n%s", buf.String())
	}
}

// TestANamedRepoWithoutAProofWaitsForRestart is c6's missing-proof case: the broker has not proved it
// can take live scope, so the scope file keeps its bytes, repos stays at the next restart, and the
// apply exits 3.
func TestANamedRepoWithoutAProofWaitsForRestart(t *testing.T) {
	rc, replaced, buf, o := namedRepoApply(t, "y", false, nil)
	if rc != 3 {
		t.Fatalf("rc = %d, want 3\n%s", rc, buf.String())
	}
	if replaced != nil {
		t.Errorf("an unproved broker's scope file was rewritten with %v", replaced)
	}
	if foldedInBaseline(t, o, "repos") {
		t.Errorf("repos folded without a proof:\n%s", buf.String())
	}
}

// TestANamedRepoWhoseScopeStepFailsIsNotFolded is c6's failing-step case: the scope step fails while
// it runs, so repos is not folded even though its plan line said applied now, and the apply exits 3.
func TestANamedRepoWhoseScopeStepFailsIsNotFolded(t *testing.T) {
	rc, _, buf, o := namedRepoApply(t, "y", true, errors.New("write refused"))
	if rc != 3 {
		t.Fatalf("rc = %d, want 3\n%s", rc, buf.String())
	}
	if foldedInBaseline(t, o, "repos") {
		t.Errorf("repos folded after its scope step failed:\n%s", buf.String())
	}
}

// TestANamedRepoWhoseSourceCannotBeReadWaitsForRestart is the hold for a source the apply cannot read:
// its scope files are unreadable, so the apply cannot prove the scope step is safe. repos stays at the
// next restart (not folded on its planned applied-now line), the scope file keeps its bytes, and the
// apply exits 3. It does not exercise the older-broker hold in blockOlderAskApply, which needs a call
// broker source (this fixture's github source is brokered).
func TestANamedRepoWhoseSourceCannotBeReadWaitsForRestart(t *testing.T) {
	o, buf := namedRepoApplyFixture(t)
	answer(o, "y")
	swapSeam(t, &liveScopeFilesSeam, func(_ context.Context, source, _, _ string) ([]liveScopeFile, error) {
		if source != "github" {
			return nil, nil
		}
		return nil, errors.New("scope files cannot be read")
	})
	var replaced []string
	swapSeam(t, &replaceScopeAccessSeam, func(_ context.Context, _ string, _ brokerscope.File, repos []string, _ []brokerscope.Grant, _ []brokerscope.ApprovedRemote) error {
		replaced = repos
		return nil
	})
	rc := o.liveApply(namedRepoLaunchConfig(t, o), "podman", "yolo-ws", nil, applyMode{running: true})
	if rc != 3 {
		t.Fatalf("rc = %d, want 3\n%s", rc, buf.String())
	}
	if replaced != nil {
		t.Errorf("an unreadable source's scope file was rewritten with %v", replaced)
	}
	if foldedInBaseline(t, o, "repos") {
		t.Errorf("repos folded past an unreadable source:\n%s", buf.String())
	}
}

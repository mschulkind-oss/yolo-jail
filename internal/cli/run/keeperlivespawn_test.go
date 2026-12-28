package run

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// THE PRODUCTION SPAWNER, with a real daemon: it starts one supervised broker through the launch's own
// path, publishes in the live directory alone, serves over pinned TLS, and a cancel is acknowledged
// only with the process and the staged files gone.
func TestTheKeeperSpawnsAndEndsARealLiveBroker(t *testing.T) {
	isolatePackModules(t)
	redirectState(t)
	name := offSwitchName
	mod := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"` + name + `","transport":"loopback-tls","lifecycle":"spawned","host_daemon":{"cmd":["` + os.Args[0] +
		`","-front-upstream-child","line","{socket}"],"publishes":"socket"}}`
	if err := os.WriteFile(filepath.Join(mod, "manifest.jsonc"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	loopholes.SetPackModules([]loopholes.PackModule{{Dir: mod, HostExecApproved: true}})
	plan := &keeperPlan{Workspace: t.TempDir(), Cname: "yolo-live-spawn", Runtime: "podman", RunCmd: []string{"podman", "run"}}
	k := newKeeper(plan, KeeperSeams{}, nil, nil, nil, nil)
	dir := paths.LiveBrokersDir(plan.Cname)
	if err := resetLiveBrokersDir(dir); err != nil {
		t.Fatal(err)
	}
	l := newKeeperLive(dir, k.spawnLiveBroker)
	l.activateBudget = time.Minute
	r := l.activate(context.Background(), reqA, liveSpec(name, `{}`))
	if !r.OK || !r.Created {
		t.Fatalf("activate = %+v", r)
	}
	inst := l.active[name].inst
	conn, err := svcendpoint.DialLocal(l.endpointFile(name), 20*time.Second)
	if err != nil {
		t.Fatalf("the published endpoint does not serve: %v", err)
	}
	_ = conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if c := l.cancelActivation(ctx, name, reqA); !c.OK || c.Status != liveStatusDeactivated {
		t.Fatalf("cancel = %+v", c)
	}
	// Already proven gone: a stop with no time left still answers yes, once its channel is closed.
	if err := inst.stop(ctx); err != nil {
		t.Errorf("the acknowledged stop was not complete: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("the live directory still holds %v", entries)
	}
	if _, err := os.Lstat(filepath.Dir(paths.LiveBrokerStagingDir(plan.Cname, reqA))); err == nil {
		t.Error("the staged files outlived the acknowledged cancel")
	}
	// The jail's own loophole record decides what runs: a name it does not have starts nothing.
	if r := l.activate(context.Background(), reqB, liveSpec("nothere", `{}`)); r.OK || !strings.Contains(r.Error, "without the pack") {
		t.Errorf("an unknown broker = %+v", r)
	}
}

// liveCallBrokerFixture is a call-broker the production spawner can start live: a pack module
// with a call_broker declaration, a classifier, and a `yolo` on PATH that runs this test binary's
// internal daemon dispatch (TestMain). delivered is the gate's captured asks for it, or nil for none.
func liveCallBrokerFixture(t *testing.T, delivered bool) (liveBrokerSpec, *keeperPlan) {
	t.Helper()
	isolatePackModules(t)
	redirectState(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	module := filepath.Join(root, "loopholes", "tasks")
	if err := os.MkdirAll(module, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"tasks","transport":"loopback-tls","access":"read tasks","call_broker":{"source":"tasks","front":"cli","program":"tasks","classifier":["{program:classifier}"],"scope":{"roots":"declared"},"resource":[{"type":"project"}],"cell":[{"name":"update","tables":["all"],"default":{"all":false}}]},"grants":[{"kind":"read","text":"read tasks"}]}`
	if err := os.WriteFile(filepath.Join(module, "manifest.jsonc"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	pack := "name = \"fixture\"\n[[program]]\nbin = \"classifier\"\nvia = \"pack\"\nfrom = \"tools/classifier\"\nrun = \"classifier\"\n[[loophole]]\nfrom = \"loopholes/tasks\"\n"
	if err := os.WriteFile(filepath.Join(root, "pack.toml"), []byte(pack), 0o644); err != nil {
		t.Fatal(err)
	}
	classifier := filepath.Join(root, "tools", "classifier", "classifier")
	if err := os.MkdirAll(filepath.Dir(classifier), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(classifier, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	loopholes.SetPackModules([]loopholes.PackModule{{Dir: module, Pack: "fixture", PackRoot: root, HostExecApproved: true}})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	shim := t.TempDir()
	if err := os.WriteFile(filepath.Join(shim, "yolo"), []byte("#!/bin/sh\nexec '"+exe+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The declared program is the loophole's own CLI, pinned from PATH at start.
	if err := os.WriteFile(filepath.Join(shim, "tasks"), []byte("#!/bin/sh\nprintf 'done\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	allow := mustPolicyJSON(t, `{"allow":{"tasks":{"on_request":["all.update"]}}}`)
	var decl *loopholedecl.CallBroker
	for _, lp := range loopholes.NewHostSet(nil).All() {
		if lp.Name == "tasks" {
			decl = lp.CallBroker
		}
	}
	if decl == nil {
		t.Fatal("the call-broker declaration was not discovered")
	}
	cells, err := config.EffectiveCallBrokerCells("tasks", decl, allow, mustPolicyJSON(t, `{"requests":{"tasks":{"all":{"update":"ask"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	spec := liveBrokerSpec{Name: "tasks", Config: []byte(`{"allow":{"tasks":{"on_request":["all.update"]}}}`),
		Scopes:         map[string][]config.ScopeRepo{"tasks": {{Repo: "team:ENG"}}},
		Cells:          map[string]map[string]config.CallBrokerCellPolicy{"tasks": cells},
		LoopholeGrants: map[string]map[string]config.LoopholeGrantStanding{"tasks": {"read": {Standing: config.LoopholeGrantGranted}}}}
	if delivered {
		spec.Delivered = map[string]brokerscope.DeliveredAsks{"tasks": {
			Requests: json.RawMessage(`{"source":{"all":{"update":"ask"}}}`), Scopes: json.RawMessage(`{}`),
			PackRead: json.RawMessage(`null`), Model: "legacy/1"}}
	}
	// The daemon serves the directory it starts in, so the jail's workspace is that directory.
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(workspace)
	plan := &keeperPlan{Workspace: workspace, Cname: "yolo-live-callbroker", Runtime: "podman", RunCmd: []string{"podman", "run"}, Pin: sharedTestPin}
	return spec, plan
}

// A call-broker the keeper starts live gets a /3 launch input and policy snapshot sequence 1 from the
// approvals in its activate-broker request, through the production spawner.
func TestTheKeeperStartsALiveCallBrokerFromASnapshot(t *testing.T) {
	spec, plan := liveCallBrokerFixture(t, true)
	k := newKeeper(plan, KeeperSeams{}, nil, nil, nil, nil)
	dir := paths.LiveBrokersDir(plan.Cname)
	if err := resetLiveBrokersDir(dir); err != nil {
		t.Fatal(err)
	}
	l := newKeeperLive(dir, k.spawnLiveBroker)
	l.activateBudget = time.Minute
	r := l.activate(context.Background(), reqA, spec)
	if !r.OK || !r.Created {
		t.Fatalf("activate = %+v", r)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = l.cancelActivation(ctx, spec.Name, reqA)
	})
	raw, err := os.ReadFile(filepath.Join(loopholes.StateDirFor(spec.Name), "replicas", plan.Cname+".json"))
	if err != nil {
		t.Fatalf("no launch input was published: %v", err)
	}
	var in CallBrokerLaunchInput
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	if in.Version != callbrokerinput.SnapshotLaunchVersion {
		t.Fatalf("launch input version = %q, want %q", in.Version, callbrokerinput.SnapshotLaunchVersion)
	}
	sf, err := brokerscope.ReadFile(in.ScopeFile)
	if err != nil || sf.PolicySnapshot == nil {
		t.Fatalf("scope file carries no policy snapshot: %v", err)
	}
	ref := sf.PolicySnapshot
	got, err := brokerscope.ReadPolicy(sf, ref.DeclarationHash, ref.InputDigest)
	if err != nil || got.Sequence != 1 || len(got.Roots) != 1 || got.Roots[0] != "team:ENG" {
		t.Fatalf("snapshot = %+v, err %v", got, err)
	}
}

// A call-broker request with no captured asks starts nothing and leaves no launch input.
func TestTheKeeperStartsNothingForACallBrokerWithoutCapturedAsks(t *testing.T) {
	spec, plan := liveCallBrokerFixture(t, false)
	k := newKeeper(plan, KeeperSeams{}, nil, nil, nil, nil)
	dir := paths.LiveBrokersDir(plan.Cname)
	if err := resetLiveBrokersDir(dir); err != nil {
		t.Fatal(err)
	}
	l := newKeeperLive(dir, k.spawnLiveBroker)
	l.activateBudget = time.Minute
	if r := l.activate(context.Background(), reqA, spec); r.OK {
		t.Fatalf("a call-broker without captured asks was activated: %+v", r)
	}
	if _, ok := l.active[spec.Name]; ok {
		t.Fatal("a call-broker without captured asks is running")
	}
	if _, err := os.Lstat(filepath.Join(loopholes.StateDirFor(spec.Name), "replicas", plan.Cname+".json")); !os.IsNotExist(err) {
		t.Fatalf("a launch input was written without captured asks: %v", err)
	}
}

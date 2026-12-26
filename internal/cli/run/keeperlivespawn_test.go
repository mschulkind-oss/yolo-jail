package run

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

package run

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/changetiming"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

// liveapplyartifacts_test.go drives the shared-artifact broker through `yolo config apply` and
// through the keeper's real spawner.

const (
	artDigest   = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	artFolder   = paths.SharedArtifactsDirEnv + "=" + paths.JailSharedArtifactsDir + "\n"
	artCatalogs = `"artifact_catalogs":[{"name":"c","url":"https://example.com/c.json"}]`
	artNone     = `{}`
)

func artOne(ref string) string {
	return `"artifacts":[{"ref":"` + ref + `","url":"https://example.com/` + ref + `","sha256":"` + artDigest + `"}]`
}

func artBoth(ref string) string { return "{" + artOne(ref) + "," + artCatalogs + "}" }

func (f *doorwayFixture) edit(t *testing.T, cfg string) {
	t.Helper()
	writeWorkspaceConfig(t, f.o.Workspace, cfg)
	answer(f.o, "y")
}

func (f *doorwayFixture) activations() (n int) {
	for _, op := range f.ops() {
		if op == liveOpActivate {
			n++
		}
	}
	return n
}

// ONE BROKER FOR BOTH KEYS, for as long as either declares anything: started once, reused by the
// next edit (which gives the same spec, so no conflict), stopped when both are gone.
func TestConfigApplyStartsReusesAndStopsTheArtifactBroker(t *testing.T) {
	f := newDoorwayFixture(t, artNone, artBoth("one"), artFolder)
	name := sharedartifacts.BrokerName
	out := f.apply(t, 0)
	if f.activations() != 1 || f.spawn.running() != 1 || !published(f.live, name) || f.drifted(t) {
		t.Fatalf("start: %v, running %d, drifted %v\n%s", f.ops(), f.spawn.running(), f.drifted(t), out)
	}
	if strings.Count(out, "applied now") < 2 || !strings.Contains(out, artifactsRide) {
		t.Errorf("want both keys applied, the second on the first's broker:\n%s", out)
	}
	first := f.live.status().Active[0].ActivationID
	if n := LiveBrokerReport(f.o.Workspace, f.o.jailName(), f.o.Exec, nil); !slices.Equal(n.Active, []string{name}) || len(n.Unrecorded) != 0 {
		t.Errorf("yolo check would report %+v, want it recorded", n)
	}

	// The second key alone changes, then the first alone: the running broker serves both.
	for _, cfg := range []string{"{" + artOne("one") + "}", "{" + artOne("two") + "}", "{" + artCatalogs + "}"} {
		f.edit(t, cfg)
		out = f.apply(t, 0)
		st := f.live.status()
		if len(st.Active) != 1 || st.Active[0].ActivationID != first || f.drifted(t) || strings.Contains(out, liveReasonConflict) {
			t.Fatalf("after %s: %+v, drifted %v\n%s", cfg, st, f.drifted(t), out)
		}
		if n := LiveBrokerReport(f.o.Workspace, f.o.jailName(), f.o.Exec, nil); len(n.Unrecorded) != 0 {
			t.Errorf("after %s yolo check would report %+v", cfg, n)
		}
	}

	f.edit(t, artNone)
	out = f.apply(t, 0)
	if f.spawn.running() != 0 || published(f.live, name) || f.drifted(t) {
		t.Errorf("the broker outlived its declarations: running %d, drifted %v\n%s", f.spawn.running(), f.drifted(t), out)
	}
}

func TestRemovingBothArtifactKeysStopsTheBrokerOnceAndFoldsBoth(t *testing.T) {
	f := newDoorwayFixture(t, artNone, artBoth("one"), artFolder)
	f.apply(t, 0)
	f.calls = nil
	f.edit(t, artNone)
	f.apply(t, 0)
	stops := 0
	for _, op := range f.ops() {
		if op == liveOpDeactivate {
			stops++
		}
	}
	if stops != 1 || f.spawn.running() != 0 || f.drifted(t) {
		t.Errorf("ops %v, running %d, drifted %v; want one stop and both keys folded", f.ops(), f.spawn.running(), f.drifted(t))
	}
}

// A STOP NOBODY CONFIRMED folds neither key.
func TestAnUnconfirmedArtifactBrokerStopLeavesBothKeysPending(t *testing.T) {
	f := newDoorwayFixture(t, artNone, artBoth("one"), artFolder)
	f.spawn.stuck = true // its process outlives the stop's deadline
	f.apply(t, 0)
	f.intercept = stopTimesOut(f)
	f.edit(t, artNone)
	out := f.apply(t, 3)
	boot, _, err := config.ReadWorkspaceBootBaseline(f.o.Workspace, "podman-self")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range artifactKeys {
		if _, ok := boot.Get(k); !ok {
			t.Errorf("%s was folded though the broker may still run:\n%s", k, out)
		}
	}
	if !strings.Contains(out, "its broker did not stop") {
		t.Errorf("the riding key does not say why it waits:\n%s", out)
	}
}

// A WITNESS THAT FAILS fails both keys, and takes the broker down.
func TestAFailedArtifactWitnessFoldsNeitherKey(t *testing.T) {
	f := newDoorwayFixture(t, artNone, artBoth("one"), artFolder)
	f.witness = func() ExecResult { return ExecResult{Ran: true, RC: 1, Stderr: "connection refused"} }
	out := f.apply(t, 3)
	boot, _, err := config.ReadWorkspaceBootBaseline(f.o.Workspace, "podman-self")
	if err != nil {
		t.Fatal(err)
	}
	if namesArtifacts(boot) || f.spawn.running() != 0 || !strings.Contains(out, "connection refused") {
		t.Errorf("folded %v, running %d\n%s", namesArtifacts(boot), f.spawn.running(), out)
	}
}

// A JAIL WITHOUT THE FOLDER has nowhere to read an artifact, so both keys wait and say so.
func TestArtifactKeysWaitWhereTheJailHasNoFolder(t *testing.T) {
	f := newDoorwayFixture(t, artNone, artBoth("one"), "")
	out := f.apply(t, 3)
	if f.activations() != 0 || !f.drifted(t) || !strings.Contains(out, noArtifactFolder) ||
		strings.Count(out, "at next restart (yolo stop, then yolo) — "+noArtifactFolder) < 2 {
		t.Errorf("ops %v, drifted %v; want both keys waiting for the folder:\n%s", f.ops(), f.drifted(t), out)
	}
}

// AN ARTIFACT BROKER NOTHING RECORDS is an orphan like any other.
func TestAnUndeclaredArtifactBrokerIsAnOrphan(t *testing.T) {
	f := newDoorwayFixture(t, artNone, artNone, artFolder)
	if r := f.live.activate(context.Background(), reqA, liveBrokerSpec{Name: sharedartifacts.BrokerName}); !r.OK {
		t.Fatal(r)
	}
	if n := LiveBrokerReport(f.o.Workspace, f.o.jailName(), f.o.Exec, nil); !slices.Equal(n.Unrecorded, []string{sharedartifacts.BrokerName}) {
		t.Errorf("yolo check would report %+v", n)
	}
	if out := f.apply(t, 0); f.spawn.running() != 0 {
		t.Errorf("the orphan was left running:\n%s", out)
	}
}

func TestTheArtifactBrokerIsRecordedByEitherKey(t *testing.T) {
	for cfg, want := range map[string]bool{
		"{" + artOne("x") + "}": true, "{" + artCatalogs + "}": true, `{}`: false,
		`{"artifacts":[],"artifact_catalogs":[]}`: false, `{"loopholes":{"shared-artifacts":{"enabled":true}}}`: false,
	} {
		if got := brokerRecorded(mapOf(t, cfg), sharedartifacts.BrokerName, nil); got != want {
			t.Errorf("recorded(%s) = %v, want %v", cfg, got, want)
		}
	}
	// Artifacts only the user config declares are in no workspace record.
	if !artifactBrokerRecorded(mapOf(t, `{}`), mapOf(t, `{}`), true) || artifactBrokerRecorded(mapOf(t, `{}`), mapOf(t, artBoth("x")), true) {
		t.Error("a user-config artifact counts as recorded, a pending workspace one does not")
	}
}

func TestTheArtifactBrokerSpecNamesNoConfig(t *testing.T) {
	var o Options
	for _, cfg := range []string{artBoth("one"), artBoth("two")} {
		spec, err := o.liveSpecFor(&applyRun{cfg: mapOf(t, cfg), rt: "podman"}, sharedartifacts.BrokerName)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := json.Marshal(spec); len(spec.Config) != 0 || strings.Contains(string(got), "example.com") {
			t.Errorf("the spec carries the config: %s", got)
		}
	}
}

// THE REAL SPAWNER: a built-in name runs yolo's own fixed command, whatever the request carries.
func TestTheKeeperSpawnsTheArtifactBrokerWithItsOwnCommand(t *testing.T) {
	isolatePackModules(t)
	redirectState(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	shim := t.TempDir()
	if err := os.WriteFile(filepath.Join(shim, "yolo"), []byte("#!/bin/sh\nexec '"+exe+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))

	payload := []byte("artifact bytes")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(payload) }))
	defer files.Close()
	ws, marker := t.TempDir(), filepath.Join(t.TempDir(), "marker")
	declare := func(ref string) {
		writeWorkspaceConfig(t, ws, `{"artifacts":[{"ref":"`+ref+`","url":"`+files.URL+`/x","sha256":"`+digest+`"}]}`)
	}
	declare("one")
	plan := &keeperPlan{Workspace: ws, Cname: "yolo-live-artifacts", Runtime: "podman", RunCmd: []string{"podman", "run"}, Config: []byte(`{"network":{"mode":"host"}}`), Pin: sharedTestPin}
	k := newKeeper(plan, KeeperSeams{}, nil, nil, nil, nil)
	dir := paths.LiveBrokersDir(plan.Cname)
	if err := resetLiveBrokersDir(dir); err != nil {
		t.Fatal(err)
	}
	l := newKeeperLive(dir, k.spawnLiveBroker)
	l.activateBudget = time.Minute
	name := sharedartifacts.BrokerName
	hostile := liveSpec(name, `{"loopholes":{"`+name+`":{"enabled":true,"host_daemon":{"cmd":["touch","`+marker+`"]},"command":["touch","`+marker+`"]}}}`)
	if r := l.activate(context.Background(), reqA, hostile); !r.OK {
		t.Fatalf("activate = %+v", r)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if c := l.cancelActivation(ctx, name, reqA); !c.OK {
			t.Errorf("stop = %+v", c)
		}
	})

	// On macOS, podman runs in a VM so startSharedArtifacts advertises host.containers.internal
	// even with network.mode=host, while the broker still listens on 127.0.0.1. Rewrite only the
	// advertised host to 127.0.0.1 in a temp copy so this host-side test can dial the real TLS
	// endpoint without changing the pinned cert or bearer token.
	dialEndpoint := l.endpointFile(name)
	rawEP, err := os.ReadFile(dialEndpoint)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(string(rawEP), "host.containers.internal:") {
		dialEndpoint = filepath.Join(t.TempDir(), "dial.endpoint")
		rewritten := "127.0.0.1:" + strings.TrimPrefix(string(rawEP), "host.containers.internal:")
		if err := os.WriteFile(dialEndpoint, []byte(rewritten), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	client := sharedartifacts.NewLoopbackTLSClient(dialEndpoint, time.Minute)
	defer client.CloseIdleConnections()
	ask := func(method, route, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, "http://broker"+route, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var b bytes.Buffer
		_, _ = b.ReadFrom(resp.Body)
		return resp.StatusCode, b.String()
	}
	if code, body := ask("GET", "/v1/list", ""); code != 200 || !strings.Contains(body, `"one"`) {
		t.Fatalf("list = %d %s", code, body)
	}
	declare("two")
	if code, body := ask("POST", "/v1/ensure", `{"ref":"two","target_path":"`+marker+`"}`); code != 403 {
		t.Errorf("an absolute target = %d %s, want 403", code, body)
	}
	if code, body := ask("POST", "/v1/ensure", `{"ref":"two"}`); code != 200 || !strings.Contains(body, digest) {
		t.Errorf("ensure after an edit = %d %s", code, body)
	}
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Errorf("something named by the socket or the jail was run or written: %v", err)
	}
}

// ZRL-D4: what needs an interception, a bind, a device or an in-jail HTTP adapter waits for a restart.
func TestLoopholesFixedAtTheJailsStartStayRestartOnly(t *testing.T) {
	base := func() *loopholes.Loophole {
		return &loopholes.Loophole{Name: "x", Transport: loopholes.TransportLoopbackTLS,
			HostDaemon: &loopholes.HostDaemon{Publishes: loopholes.PublishesSocket}}
	}
	if why := liveBrokerIneligible(base()); why != "" {
		t.Fatalf("the plain host daemon is ineligible: %s", why)
	}
	for _, c := range []struct {
		name, want string
		tune       func(*loopholes.Loophole)
	}{
		{"interception", "intercepts", func(l *loopholes.Loophole) { l.Intercepts = make([]loopholes.Intercept, 1) }},
		{"bind", "folders and devices", func(l *loopholes.Loophole) { l.HostBindMount = make([]loopholes.HostBindMount, 1) }},
		{"device", "folders and devices", func(l *loopholes.Loophole) { l.HostDevices = []string{"/dev/kvm"} }},
		{"HTTP adapter", "HTTP adapter", func(l *loopholes.Loophole) { l.HTTPProxy = &loopholedecl.HTTPProxy{} }},
	} {
		l := base()
		c.tune(l)
		if why := liveBrokerIneligible(l); !strings.Contains(why, c.want) {
			t.Errorf("%s: %q, want a reason naming %q", c.name, why, c.want)
		}
	}
}

// A fresh jail's guidance calls the keys live only on its own argv's proof.
func TestMechanicsArtifactTimingFollowsTheArgv(t *testing.T) {
	folder := []string{"-e", strings.TrimSpace(artFolder)}
	tags := []string{"-e", "YOLO_CONTRACT_TAGS=" + launchContractTagsFor("podman", false)}
	old := []string{"-e", "YOLO_CONTRACT_TAGS=" + launchContractTagsValue()}
	for _, c := range []struct {
		name, rt string
		loopback string
		argv     []string
		live     bool
	}{
		{"proved", "podman", paths.HostLoopbackRequested, slices.Concat(folder, tags), true},
		{"no folder", "podman", paths.HostLoopbackRequested, tags, false},
		{"no doorway", "podman", paths.HostLoopbackRequested, slices.Concat(folder, old), false},
		{"no route to the host", "podman", "", slices.Concat(folder, tags), false},
		{"no doorway on this runtime", "container", paths.HostLoopbackRequested, slices.Concat(folder, tags), false},
	} {
		facts := &jailcontent.FactSheet{HostLoopback: c.loopback}
		for _, k := range append([]string{"packages"}, artifactKeys...) {
			row, err := changetiming.Classify(k, changetiming.Context{Backend: changetiming.Podman})
			if err != nil {
				t.Fatal(err)
			}
			facts.Timing = append(facts.Timing, row)
		}
		packages := facts.Timing[0]
		mechanicsLiveArtifactsFromArgv(facts, c.argv, c.rt)
		for _, row := range facts.Timing[1:] {
			if (row.Outcome == changetiming.AppliedNow) != c.live {
				t.Errorf("%s: %s = %s, want live=%v", c.name, row.Key, row.Outcome, c.live)
			}
		}
		if facts.Timing[0] != packages {
			t.Errorf("%s: another key's row changed: %+v", c.name, facts.Timing[0])
		}
	}
}

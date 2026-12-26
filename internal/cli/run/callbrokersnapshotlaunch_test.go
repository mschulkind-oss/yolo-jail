package run

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
)

// readCommittedPolicy is the snapshot the scope file of o's launch of name commits to, read as
// the broker reads it: bound to the declaration and to the digest of the exact input bytes.
func readCommittedPolicy(t *testing.T, o *Options, name string, input []byte) brokerscope.PolicySnapshot {
	t.Helper()
	sf, err := brokerscope.ReadFile(o.scopeFiles[name])
	if err != nil {
		t.Fatal(err)
	}
	return readPolicyOf(t, sf, input)
}

func readPolicyOf(t *testing.T, sf brokerscope.File, input []byte) brokerscope.PolicySnapshot {
	t.Helper()
	var in CallBrokerLaunchInput
	if err := json.Unmarshal(input, &in); err != nil {
		t.Fatal(err)
	}
	snap, err := brokerscope.ReadPolicy(sf, in.DeclarationHash, callbrokerinput.InputDigest(input))
	if err != nil {
		t.Fatalf("the launch's scope file names no readable policy snapshot: %v", err)
	}
	return snap
}

// snapshotLaunch is one call broker ready for the launch's own host-service start, with the
// approvals a gate would have left. The launch's pinned yolo is a stand-in daemon: it copies the
// launch input it was handed, and the scope file that input names, as they are when it starts,
// then leaves a marker.
type snapshotLaunch struct {
	o                     *Options
	set                   loopholes.Set
	name, cname           string
	private               string
	output                *strings.Builder
	marker, input, scopes string
}

func newSnapshotLaunch(t *testing.T) *snapshotLaunch {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	module := filepath.Join(root, "loopholes", "tasks")
	if err := os.MkdirAll(module, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"tasks","transport":"loopback-tls","access":"read tasks","call_broker":{"source":"tasks","front":"cli","program":"tasks","classifier":["yolo","internal","call-broker-classify","tasks"],"scope":{"roots":"declared"},"resource":[{"type":"project"}],"cell":[{"name":"update","tables":["all"],"default":{"all":false}}]},"grants":[{"kind":"read","text":"read tasks"}]}`
	if err := os.WriteFile(filepath.Join(module, "manifest.jsonc"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &snapshotLaunch{name: "tasks", cname: "snapshot-launch", private: filepath.Join(t.TempDir(), "state"), output: &strings.Builder{}}
	f.set = loopholes.NewSet(loopholes.DiscoverOptions{PackModules: []loopholes.PackModule{{Dir: module, Pack: "fixture", PackRoot: root, HostExecApproved: true}}})
	enabled := f.set.Enabled()
	if len(enabled) != 1 || enabled[0].CallBroker == nil {
		t.Fatalf("selected broker not discovered: %+v", enabled)
	}
	lp := enabled[0]
	if err := os.Mkdir(f.private, 0o700); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	mounts := assembledPrivateFixtureMounts(t, workspace, f.cname)
	previous := loopholes.StateDirFor
	loopholes.StateDirFor = func(name string) string {
		if name == f.name {
			return f.private
		}
		return previous(name)
	}
	t.Cleanup(func() { loopholes.StateDirFor = previous })
	policy, err := config.EffectiveCallBrokerCells("tasks", lp.CallBroker,
		mustPolicyJSON(t, `{"allow":{"tasks":{"on_request":["all.update"]}}}`),
		mustPolicyJSON(t, `{"requests":{"tasks":{"all":{"update":"ask"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	f.o = &Options{Workspace: workspace, Stderr: f.output, launchInputMountArgv: mounts, ServiceReadyTimeout: time.Second}
	fillDefaults(f.o)
	f.o.recordApprovedScopes(map[string][]config.ScopeRepo{f.name: {{Repo: "team:ENG"}}}, nil, nil,
		map[string][]config.DefaultCallRoot{f.name: {{Resource: "team:ENG"}, {Resource: "team:PUBLIC"}}})
	f.o.callBrokerCells = map[string]map[string]config.CallBrokerCellPolicy{f.name: policy}
	f.o.approvedLoopholeGrants = map[string]map[string]config.LoopholeGrantStanding{f.name: {"read": {Standing: config.LoopholeGrantGranted}}}
	asks, err := callbrokerinput.CaptureDelivered("tasks", lp.Pack, "scoped/1", mustPolicyJSON(t,
		`{"requests":{"tasks":{"all":{"update":"ask"}},"fixture":{"read":true}},"scopes":{"eng":{"source":"tasks","resource":"team:ENG","requests":{"all":{"update":false}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	f.o.callBrokerDelivered = map[string]brokerscope.DeliveredAsks{f.name: asks}
	f.o.settingsPrepared = true
	f.o.settingsPlan = &preparedLoopholeSettings{candidates: []*loopholes.Loophole{lp},
		bytes: map[string][]byte{f.name: []byte("{}")}, checked: map[string]bool{f.name: false}}

	seen := t.TempDir()
	f.marker, f.input, f.scopes = filepath.Join(seen, "spawned"), filepath.Join(seen, "input"), filepath.Join(seen, "scope")
	script := `#!/bin/sh
while [ $# -gt 1 ]; do
  if [ "$1" = --launch-input ]; then input=$2; fi
  shift
done
cp "$input" '` + f.input + `'
cp "$(sed -n 's/.*"scope_file":"\([^"]*\)".*/\1/p' "$input")" '` + f.scopes + `'
printf called > '` + f.marker + `'
exit 97
`
	pin := fixturePin(t, []byte(script))
	f.o.helperPin = &pin
	return f
}

func (f *snapshotLaunch) start() []loopholeDaemon {
	return f.o.startLoopholesMatching(f.set, f.cname, "podman", jsonx.NewOrderedMap(), func(name string) bool { return name == f.name })
}

// What the daemon finds when it starts: a /3 input with no workspace authority, and a scope file
// already committed to snapshot sequence 1 holding everything the gate approved.
func TestLaunchCommitsTheFirstPolicySnapshotBeforeItsCallBrokerStarts(t *testing.T) {
	f := newSnapshotLaunch(t)
	f.o.stopLoopholeProcesses(f.start())
	if _, err := os.Stat(f.marker); err != nil {
		t.Fatalf("the stand-in daemon left no marker, so its absence would prove nothing: %v\n%s", err, f.output)
	}
	input, err := os.ReadFile(f.input)
	if err != nil {
		t.Fatalf("the launch started no call broker: %v\n%s", err, f.output)
	}
	wantNoFrozenAuthority(t, input)
	raw, err := os.ReadFile(f.scopes)
	if err != nil {
		t.Fatal(err)
	}
	var sf brokerscope.File
	if err := json.Unmarshal(raw, &sf); err != nil {
		t.Fatal(err)
	}
	snap := readPolicyOf(t, sf, input)
	if snap.Sequence != 1 || snap.Model != "scoped/1" {
		t.Errorf("first snapshot is sequence %d, model %q; want 1, scoped/1", snap.Sequence, snap.Model)
	}
	if !reflect.DeepEqual(snap.Roots, []string{"team:ENG"}) || !reflect.DeepEqual(snap.DefaultReadOnlyRoots, []string{"team:PUBLIC"}) {
		t.Errorf("snapshot roots = %v, default roots = %v; want the approved ones, disjoint", snap.Roots, snap.DefaultReadOnlyRoots)
	}
	if snap.Asks.SourceRead != "true" || !sameDeliveredJSON(snap.Asks.Requests, json.RawMessage(`{"all":{"update":"ask"}}`)) {
		t.Errorf("snapshot asks: read %q, requests %s", snap.Asks.SourceRead, snap.Asks.Requests)
	}
	if len(snap.Asks.Scopes) != 1 || snap.Asks.Scopes[0].Alias != "eng" || snap.Asks.Scopes[0].Resource != "team:ENG" ||
		!sameDeliveredJSON(snap.Asks.Scopes[0].Requests, json.RawMessage(`{"all":{"update":false}}`)) {
		t.Errorf("snapshot scoped asks = %+v", snap.Asks.Scopes)
	}
}

func TestLaunchWithoutItsFirstPolicySnapshotStartsNoCallBroker(t *testing.T) {
	for _, tc := range []struct {
		name, says string
		breakIt    func(*testing.T, *snapshotLaunch)
	}{
		{"commit fails", "fixture commit failure", func(t *testing.T, _ *snapshotLaunch) {
			swapSeam(t, &commitFirstPolicy, func(context.Context, string, brokerscope.File, func(brokerscope.File) (brokerscope.PolicySnapshot, error)) error {
				return errors.New("fixture commit failure")
			})
		}},
		{"no captured asks", "captured no workspace asks", func(_ *testing.T, f *snapshotLaunch) {
			delete(f.o.callBrokerDelivered, f.name)
		}},
		{"delivered asks refused", "delivered model unknown", func(_ *testing.T, f *snapshotLaunch) {
			asks := f.o.callBrokerDelivered[f.name]
			asks.Model = "unknown/9"
			f.o.callBrokerDelivered[f.name] = asks
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSnapshotLaunch(t)
			tc.breakIt(t, f)
			if handles := f.start(); len(handles) != 0 {
				t.Errorf("the launch kept %d host services", len(handles))
			}
			if got := f.output.String(); !strings.Contains(got, "cannot bind its private input and first policy") || !strings.Contains(got, tc.says) {
				t.Errorf("the refusal does not name its cause %q:\n%s", tc.says, got)
			}
			if _, err := os.Lstat(filepath.Join(f.private, "replicas", f.cname+".json")); !os.IsNotExist(err) {
				t.Errorf("a published input survived: %v", err)
			}
			if len(f.o.launchInputFiles) != 0 || len(f.o.launchInputOwners) != 0 || len(f.o.launchInputReports) != 0 {
				t.Errorf("launch-input ownership survived: files=%v owners=%v reports=%v", f.o.launchInputFiles, f.o.launchInputOwners, f.o.launchInputReports)
			}
			if _, err := os.Stat(f.marker); !os.IsNotExist(err) {
				t.Errorf("a call broker started with no committed policy: %v", err)
			}
			sf, err := brokerscope.ReadFile(f.o.scopeFiles[f.name])
			if err != nil || sf.PolicySnapshot != nil {
				t.Errorf("the scope file names a snapshot the launch did not complete: %+v, %v", sf.PolicySnapshot, err)
			}
		})
	}
}

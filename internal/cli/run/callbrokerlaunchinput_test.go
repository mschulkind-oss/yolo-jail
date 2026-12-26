package run

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
)

func mustPolicyJSON(t *testing.T, raw string) *jsonx.OrderedMap {
	t.Helper()
	value, err := jsonx.Decode([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return value.(*jsonx.OrderedMap)
}

// A selected staged pack, the gate's recorded scope, and the production launch-input
// publisher are used here. The pack has no manifest-supplied host daemon: core
// orders its selected daemon and publishes the carrier for that daemon alone.
func TestSelectedCallBrokerScopeUsesPrivateLaunchInputCarrier(t *testing.T) {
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
	executable := filepath.Join(root, "tools", "classifier", "classifier")
	if err := os.MkdirAll(filepath.Dir(executable), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	items := loopholes.Discover(loopholes.DiscoverOptions{PackModules: []loopholes.PackModule{{Dir: module, Pack: "fixture", PackRoot: root, HostExecApproved: true}}})
	if len(items) != 1 || items[0].CallBroker == nil {
		t.Fatalf("selected broker not discovered: %+v", items)
	}
	lp := items[0]
	selected := loopholes.NewSet(loopholes.DiscoverOptions{PackModules: []loopholes.PackModule{{Dir: module, Pack: "fixture", PackRoot: root, HostExecApproved: true}}})
	order, specs := hostDaemonOrder(selected, selected.Enabled(), jsonx.NewOrderedMap(), func(string) bool { return true })
	if len(order) != 1 || order[0] != lp.Name {
		t.Fatalf("selected call broker not started by production host daemon order: %v", order)
	}
	command := asAnyList(mapGet(specs[lp.Name], "command"))
	if !reflect.DeepEqual(command, []any{"yolo", "internal", "daemon", "call-broker", "--socket", "{socket}", "--launch-input", "{launch_input}"}) {
		t.Fatalf("selected core daemon argv: %v", command)
	}
	unselected := loopholes.NewSet(loopholes.DiscoverOptions{})
	if off, _ := hostDaemonOrder(unselected, unselected.Enabled(), jsonx.NewOrderedMap(), func(string) bool { return true }); len(off) != 0 {
		t.Fatalf("unselected broker acquired a daemon: %v", off)
	}
	if off, _ := hostDaemonOrder(selected, nil, jsonx.NewOrderedMap(), func(string) bool { return false }); len(off) != 0 {
		t.Fatalf("disabled broker acquired a daemon: %v", off)
	}
	// The declaration excludes host_daemon. Core supplies the daemon command,
	// never a pack-controlled one.
	if lp.HostDaemon != nil {
		t.Fatal("selected call broker supplied a host daemon")
	}
	private := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	mountArgv := assembledPrivateFixtureMounts(t, workspace, "pack-call-scope")
	previous := loopholes.StateDirFor
	loopholes.StateDirFor = func(name string) string {
		if name == lp.Name {
			return private
		}
		return previous(name)
	}
	t.Cleanup(func() { loopholes.StateDirFor = previous })
	var output strings.Builder
	o := &Options{Workspace: workspace, Stderr: &output, launchInputMountArgv: mountArgv}
	fillDefaults(o)
	o.recordApprovedScopes(map[string][]config.ScopeRepo{lp.Name: {{Repo: "team:ENG"}}}, nil, nil)
	policy, err := config.EffectiveCallBrokerCells(lp.CallBroker.Source, lp.CallBroker,
		mustPolicyJSON(t, `{"allow":{"tasks":{"on_request":["all.update"]}}}`),
		mustPolicyJSON(t, `{"requests":{"tasks":{"all":{"update":"ask"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	o.callBrokerCells = map[string]map[string]config.CallBrokerCellPolicy{lp.Name: policy}
	o.approvedLoopholeGrants = map[string]map[string]config.LoopholeGrantStanding{lp.Name: {"read": {Standing: config.LoopholeGrantGranted}}}
	// This test skips the config gate, so it supplies what the gate captures.
	o.callBrokerDelivered = map[string]brokerscope.DeliveredAsks{lp.Name: {Requests: json.RawMessage(`{"source":{"all":{"update":"ask"}}}`),
		Scopes: json.RawMessage(`{}`), PackRead: json.RawMessage(`null`), Model: "legacy/1"}}
	replicas := filepath.Join(private, "replicas")
	publishedPath := filepath.Join(replicas, "pack-call-scope.json")
	previousBind := bindCallInput
	t.Cleanup(func() { bindCallInput = previousBind })
	bindCalled := false
	bindCallInput = func(string, brokerscope.File, string) error {
		bindCalled = true
		return errors.New("fixture bind failure")
	}
	o.settingsPrepared = true
	o.settingsPlan = &preparedLoopholeSettings{
		candidates: []*loopholes.Loophole{lp},
		bytes:      map[string][]byte{lp.Name: []byte("{}")},
		checked:    map[string]bool{lp.Name: false},
	}
	spawnMarker := filepath.Join(t.TempDir(), "call-broker-spawned")
	// A host daemon runs from the launch's pin, never from PATH: without one no daemon could start
	// and the marker's absence would prove nothing.
	pin := fixturePin(t, []byte("#!/bin/sh\nprintf called > "+spawnMarker+"\nexit 97\n"))
	o.helperPin = &pin
	o.ServiceReadyTimeout = time.Second
	handles := o.startLoopholesMatching(selected, "pack-call-scope", "podman", jsonx.NewOrderedMap(), func(name string) bool {
		return name == lp.Name
	})
	if len(handles) != 0 || !bindCalled {
		t.Fatalf("selected host-service caller did not reach failed input bind: handles=%d bindCalled=%t output=%s", len(handles), bindCalled, output.String())
	}
	if _, err := os.Lstat(publishedPath); !os.IsNotExist(err) {
		t.Fatalf("failed bind left a published input: %v", err)
	}
	if len(o.launchInputFiles) != 0 || len(o.launchInputOwners) != 0 || len(o.launchInputReports) != 0 {
		t.Fatalf("failed bind left launch-input ownership maps: files=%v owners=%v reports=%v", o.launchInputFiles, o.launchInputOwners, o.launchInputReports)
	}
	if _, err := os.Stat(spawnMarker); !os.IsNotExist(err) {
		t.Fatalf("host daemon spawned after failed input binding: %v", err)
	}
	if len(o.settingsSnapshots) != 0 {
		t.Fatalf("selected host-service caller retained settings snapshots: %v", o.settingsSnapshots)
	}
	unbound, err := brokerscope.ReadFile(o.scopeFiles[lp.Name])
	if err != nil || unbound.CallInput != "" {
		t.Fatalf("failed bind changed the selected scope: %+v, %v", unbound, err)
	}
	grantBody, err := loopholegrant.Merge([]byte("{}"), loopholegrant.Block{Pack: lp.Pack, Workspace: workspace,
		Container: "pack-call-scope", PID: os.Getpid(), Kinds: map[string]loopholegrant.Kind{"read": {Standing: loopholegrant.Granted}}})
	if err != nil {
		t.Fatal(err)
	}
	grantPath := filepath.Join(private, "grant-test.json")
	if err := os.WriteFile(grantPath, grantBody, 0o600); err != nil {
		t.Fatal(err)
	}
	o.settingsSnapshots = map[string]*ownedSettingsSnapshot{lp.Name: {path: grantPath}}
	bindCallInput = func(_ string, _ brokerscope.File, input string) error {
		replacement := input + ".replacement"
		if err := os.WriteFile(replacement, []byte("replacement"), 0o600); err != nil {
			return err
		}
		if err := os.Rename(replacement, input); err != nil {
			return err
		}
		return errors.New("fixture bind failure after replacement")
	}
	if o.writeLaunchInput(lp, "pack-call-scope") {
		t.Fatal("publisher accepted a failed bind after a replacement")
	}
	if got, err := os.ReadFile(publishedPath); err != nil || string(got) != "replacement" {
		t.Fatalf("failed-bind cleanup removed or changed the replacement: %q, %v", got, err)
	}
	if len(o.launchInputFiles) != 0 || len(o.launchInputOwners) != 0 || len(o.launchInputReports) != 0 {
		t.Fatalf("failed replacement bind left launch-input ownership maps: files=%v owners=%v reports=%v", o.launchInputFiles, o.launchInputOwners, o.launchInputReports)
	}
	if err := os.Remove(publishedPath); err != nil {
		t.Fatal(err)
	}
	bindCallInput = previousBind
	if !o.writeLaunchInput(lp, "pack-call-scope") {
		t.Fatalf("production publisher refused: %s", output.String())
	}
	path := o.launchInputFiles[lp.Name]
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("published permissions: %s", info.Mode())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got CallBrokerLaunchInput
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Lookups != nil {
		t.Fatalf("a classifier with no declared lookups must publish the same nil form the host rereads, got %#v", got.Lookups)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("#!/bin/sh\nexit 0\n")))
	if got.Source != "tasks" || got.ProgramIdentities["classifier"].SHA256 != hash || len(got.Cells) != 1 {
		t.Fatalf("incomplete selected launch input: %+v", got)
	}
	// The approved read grant is in o.approvedLoopholeGrants, and still no read approval, root or
	// cell decision is in the input: the committed snapshot is the only carrier.
	wantNoFrozenAuthority(t, raw)
	snap := readCommittedPolicy(t, o, lp.Name, raw)
	if snap.Sequence != 1 || !reflect.DeepEqual(snap.Roots, []string{"team:ENG"}) || len(snap.DefaultReadOnlyRoots) != 0 ||
		!sameDeliveredJSON(snap.Asks.Requests, json.RawMessage(`{"all":{"update":"ask"}}`)) {
		t.Fatalf("committed policy is not the approved one: %+v", snap)
	}
	if strings.Contains(string(raw), "credential_paths") || strings.Contains(string(raw), "env_from_host") {
		t.Fatalf("credential configuration leaked into input")
	}
	// Whatever the gate said about the read grant, the input is the same: no standing, granted or
	// withheld, may reach the broker frozen.
	for name, standing := range map[string]config.LoopholeGrantStanding{
		"granted":  {Standing: config.LoopholeGrantGranted},
		"withheld": {Standing: config.LoopholeGrantNotAllowed, Withheld: true},
	} {
		in, err := selectedCallBrokerLaunchInput(lp, o.approvedScopes, o.callBrokerCells,
			map[string]map[string]config.LoopholeGrantStanding{lp.Name: {"read": standing}}, config.AuthServiceGrantResult{}, "")
		if err != nil {
			t.Fatalf("%s read grant: %v", name, err)
		}
		data, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("%s read grant: %v", name, err)
		}
		wantNoFrozenAuthority(t, data)
	}
	delete(o.approvedScopes, lp.Name)
	if o.writeLaunchInput(lp, "another-launch") {
		t.Fatal("no gate-approved scope must refuse publication")
	}
	o.approvedScopes[lp.Name] = []config.ScopeRepo{{Repo: "team:ENG"}}
	delete(o.callBrokerCells, lp.Name)
	if o.writeLaunchInput(lp, "another-launch") {
		t.Fatal("no frozen effective cells must refuse publication")
	}
	o.callBrokerCells[lp.Name] = policy
	lp.Source = loopholes.SourceConfig
	if o.writeLaunchInput(lp, "another-launch") {
		t.Fatal("unselected config loophole must refuse production input")
	}
	lp.Source = loopholes.SourcePack
	delete(lp.CallBroker.ProgramIdentities, "classifier")
	if o.writeLaunchInput(lp, "another-launch") {
		t.Fatal("missing selected staged classifier identity must refuse production input")
	}
}

// TestSelectedCallBrokerLaunchInputCarriesJoins pins that the declared joins_working_set rides
// the private launch input, with its resource pin, so the host daemon can extract and follow.
func TestSelectedCallBrokerLaunchInputCarriesJoins(t *testing.T) {
	joins := []loopholedecl.CallBrokerJoin{{Cell: "trigger", Resource: "pipeline"}, {FollowSource: "git", FollowFact: "branch"}}
	lp := &loopholes.Loophole{Name: "tasks", Pack: "fixture", Source: loopholes.SourcePack, Enabled: true,
		CallBroker: &loopholedecl.CallBroker{Source: "tasks", Front: "cli", Program: "tasks", Classifier: []string{"classify"},
			Resources: []loopholedecl.CallBrokerResource{{Type: "pipeline"}}, Joins: joins}}
	input, err := selectedCallBrokerLaunchInput(lp, map[string][]config.ScopeRepo{"tasks": nil}, map[string]map[string]config.CallBrokerCellPolicy{"tasks": {}}, nil, config.AuthServiceGrantResult{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(input.Joins, joins) {
		t.Fatalf("launch input joins = %+v, want %+v", input.Joins, joins)
	}
	input.Joins[0].Cell = "mutated"
	if joins[0].Cell != "trigger" {
		t.Fatal("launch input aliases the declaration's joins")
	}
}

// The auth-service grant set and its host-only approval-record path are frozen by the selected
// builder itself (GS-D4), not patched onto the launch file afterwards: a caller that gets the
// selected input must already hold both fields.
func TestSelectedCallBrokerLaunchInputFreezesAuthServiceGrant(t *testing.T) {
	lp := &loopholes.Loophole{Name: "tasks", Pack: "fixture", Source: loopholes.SourcePack, Enabled: true,
		CallBroker: &loopholedecl.CallBroker{Source: "tasks", Front: "cli", Program: "tasks", Classifier: []string{"classify"}}}
	granted := config.AuthServiceGrantResult{Granted: []string{"github"}}
	input, err := selectedCallBrokerLaunchInput(lp, map[string][]config.ScopeRepo{"tasks": nil}, map[string]map[string]config.CallBrokerCellPolicy{"tasks": {}}, nil, granted, "/host/approvals/x.auth-services.json")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(input.GrantedAuthServices, []string{"github"}) || input.AuthServiceApprovalPath != "/host/approvals/x.auth-services.json" {
		t.Fatalf("selected input did not freeze the auth-service grant: %+v", input)
	}
	granted.Granted[0] = "mutated"
	if input.GrantedAuthServices[0] != "github" {
		t.Fatal("selected input aliases the grant result")
	}
	none, err := selectedCallBrokerLaunchInput(lp, map[string][]config.ScopeRepo{"tasks": nil}, map[string]map[string]config.CallBrokerCellPolicy{"tasks": {}}, nil, config.AuthServiceGrantResult{}, "")
	if err != nil || len(none.GrantedAuthServices) != 0 {
		t.Fatalf("default-off workspace received grants: %+v, %v", none, err)
	}
}

package run

// attachadditions_test.go pins adding a profile-served daemon to a running jail
// (docs/design/attach-daemon-activation.md) at its two call sites: the launch assembly that freezes
// what may be added, and attachExisting, against a stand-in for the jail's supervisor.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/supervisor"
)

const (
	relayListen = "127.0.0.1:18461"
	additionJID = "launch-0123456789abcdef"
	additionJC  = "yolo-ws-abcd1234"
)

// relayManifest is a loophole that is one in-jail daemon and nothing else. extra adds keys.
func relayManifest(name, extra string) string {
	return `{"name": "` + name + `", "description": "a relay inside the jail", "transport": "none"` + extra + `,
		"jail_daemon": {"cmd": ["relay-fixture", "--listen", "{listen}"], "listen": "` + relayListen + `",
			"restart": "on-failure", "caller_token": true}}`
}

// relayPack is a pack with the loophole manifest and a pointer to it that only the zai profile gets.
func relayPack(t *testing.T, name, manifest string) *packload.Pack {
	t.Helper()
	root := filepath.Join(t.TempDir(), name)
	mod := filepath.Join(root, "loopholes", name)
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		filepath.Join(mod, "manifest.jsonc"): manifest,
		filepath.Join(root, "pack.json"): `{"name": "` + name + `", "contributes": [
			{"kind": "loophole", "from": "loopholes/` + name + `"},
			{"kind": "env", "profile": "zai", "served_by": "` + name + `",
			 "vars": {"RELAY_URL": "http://{listen}/x", "RELAY_TOKEN": "{caller_token}"}}]}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p, problems := packload.LoadDir(root, name)
	if len(problems) > 0 {
		t.Fatalf("loading the fixture pack: %v", problems)
	}
	return p
}

// frozenByLaunch is the additions and contract tags a real launch assembly of packs freezes.
func frozenByLaunch(t *testing.T, packs []*packload.Pack, tune func(*Options)) (additions, tags string) {
	t.Helper()
	argv := zaiLaunchAssembled(t, packs, bareConfig(), newConfig("ZAI_API_KEY", "unit"), func(o *Options) {
		loopholes.SetPackModules(packLoopholeModules(packs))
		if tune != nil {
			tune(o)
		}
	}).argv
	for i, a := range argv {
		if i == 0 || argv[i-1] != "-e" {
			continue
		}
		if v, ok := strings.CutPrefix(a, paths.JailDaemonAdditionsEnv+"="); ok {
			additions = v
		}
		if v, ok := strings.CutPrefix(a, entrypoint.ContractTagsEnv+"="); ok {
			tags = v
		}
	}
	return additions, tags
}

// THE LAUNCH FREEZES WHAT AN ATTACH CAN ADD, and only that: a daemon whose other half this launch
// did not start, or that an attach may never add, is left for the restart path.
func TestALaunchFreezesOnlyTheDaemonsAnAttachCanAdd(t *testing.T) {
	selected := func(o *Options) { o.UseProfiles = map[string]string{"claude": "zai"} }
	for _, tc := range []struct {
		what, manifest string
		tune           func(*Options)
		want           bool
	}{
		{"an in-jail daemon no agent selected", relayManifest("relay", ""), nil, true},
		{"one this launch starts itself", relayManifest("relay", ""), selected, false},
		{"one with a host daemon", relayManifest("relay", `, "host_daemon": {"cmd": ["true"], "publishes": "socket"}`), nil, false},
		{"an http_proxy adapter", `{"name": "relay", "description": "d", "transport": "loopback-tls", "settings": {
			"url": {"type": "string", "scope": "user"}, "token_file": {"type": "string", "scope": "user"},
			"allowed_routes": {"type": "string_list", "scope": "user"},
			"allowed_methods": {"type": "string_list", "scope": "user"}},
			"http_proxy": {"listen": "` + relayListen + `", "caller_token": true}}`, nil, false},
	} {
		t.Run(tc.what, func(t *testing.T) {
			packs := append(zaiSelected(t), relayPack(t, "relay", tc.manifest))
			t.Cleanup(loopholes.SnapshotPackModules())
			loopholes.SetPackModules(packLoopholeModules(packs))
			if _, ok := loopholes.NewHostSet(loopholes.LaunchBlock(newConfig())).Lookup("relay"); !ok {
				t.Fatal("fixture bug: the loophole does not load, so its absence would prove nothing")
			}
			raw, tags := frozenByLaunch(t, packs, tc.tune)
			if !slices.Contains(strings.Split(tags, ","), contractDaemonAdditions) {
				t.Errorf("the launch does not advertise %s: %s", contractDaemonAdditions, tags)
			}
			list, _, err := supervisor.ParseAdditions(raw, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.want {
				if len(list) != 0 {
					t.Fatalf("the launch froze %s as addable", raw)
				}
				return
			}
			if len(list) != 1 || list[0].Name != "relay" || list[0].Listen != relayListen || !list[0].CallerToken {
				t.Fatalf("the launch froze %q, want the relay at its declared address", raw)
			}
			if !slices.Contains(list[0].Cmd, "{listen}") {
				t.Errorf("the frozen command lost its address token: %v", list[0].Cmd)
			}
		})
	}
	if tags := launchContractTagsFor("podman", true); strings.Contains(tags, contractDaemonAdditions) {
		t.Errorf("a sealed launch, which runs no daemon, advertises additions: %s", tags)
	}
}

// Two daemons that declare one address cannot both be reserved, so neither is promised.
func TestDaemonsSharingADeclaredAddressAreNotAddable(t *testing.T) {
	packs := append(zaiSelected(t), relayPack(t, "relay", relayManifest("relay", "")),
		relayPack(t, "relay-two", relayManifest("relay-two", "")))
	if raw, _ := frozenByLaunch(t, packs, nil); raw != "" {
		t.Errorf("the launch froze %s", raw)
	}
}

// additionJail is one running jail: its frozen environment, its workspace, and its supervisor.
type additionJail struct {
	t         *testing.T
	home, ws  string
	env       string
	packs     []*packload.Pack
	state     string // the relay's
	address   string // what prepare settles
	ops       []string
	commit    func(supervisor.ControlRequest) *supervisor.ControlReply // nil commits ready
	onCommit  func(*Options, supervisor.ControlRequest)
	reachable bool
	onRelease func(*Options)
}

func newAdditionJail(t *testing.T) *additionJail {
	t.Helper()
	packs := append(zaiSelected(t), relayPack(t, "relay", relayManifest("relay", "")))
	raw, _ := frozenByLaunch(t, packs, nil)
	if raw == "" {
		t.Fatal("fixture bug: the launch froze no addition")
	}
	j := &additionJail{t: t, home: t.TempDir(), ws: t.TempDir(), packs: packs,
		state: supervisor.StateEligible, address: "127.0.0.1:41007", reachable: true}
	j.env = "YOLO_VERSION=9.9.9-test\n" + podmanSetupNetworkEnv + paths.ReadOnlyContextMountsEnv + "=[]\n" +
		entrypoint.ContractTagsEnv + "=" + launchContractTagsFor("podman", false) + "\n" +
		paths.LaunchIDEnv + "=" + additionJID + "\n" + paths.JailDaemonAdditionsEnv + "=" + raw + "\n"
	return j
}

func (j *additionJail) answer(o *Options, req supervisor.ControlRequest) supervisor.ControlReply {
	j.ops = append(j.ops, req.Op)
	row := supervisor.DaemonStatus{Name: "relay", State: j.state, Log: "/home/agent/relay-fixture.log"}
	if j.state == supervisor.StateReady {
		row.Address = j.address
	}
	r := supervisor.ControlReply{Version: supervisor.ControlVersion, Instance: additionJID, OK: true, Handle: req.Handle}
	switch req.Op {
	case supervisor.OpPrepare:
		if req.Instance != additionJID || !slices.Equal(req.Daemons, []string{"relay"}) {
			j.t.Errorf("prepare asked %+v", req)
		}
		r.Handle, row.State, row.Address = "handle-1", supervisor.StatePrepared, j.address
	case supervisor.OpCommit:
		if j.onCommit != nil {
			j.onCommit(o, req)
		}
		if j.commit != nil {
			return *j.commit(req)
		}
		j.state = supervisor.StateReady
		row.State, row.Address = j.state, j.address
	}
	r.Daemons = []supervisor.DaemonStatus{row}
	return r
}

// enter is one attach. It returns the launcher's exit, whether the session was executed, and what
// was printed.
func (j *additionJail) enter(profile string, tune func(*Options)) (rc int, execed bool, out string, o *Options) {
	t := j.t
	t.Helper()
	t.Setenv("HOME", j.home)
	emptyLoopholeDirs(t)
	loopholes.SetPackModules(packLoopholeModules(j.packs))
	o = goldenOptions(j.ws, j.home)
	selectRuntimeSetup(o, "podman")
	o.Setup = setup.MustBuiltIn("podman-self")
	var stderr bytes.Buffer
	o.Stdout, o.Stderr = discardBuf(), &stderr
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		if len(argv) > 1 && argv[1] == "inspect" {
			return ExecResult{Ran: true, Stdout: podmanInspectFixture(j.env)}
		}
		return ExecResult{}
	}
	if profile != "" {
		o.UseProfiles = map[string]string{"claude": profile}
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "launch.lock"))
	if err != nil {
		t.Fatal(err)
	}
	lock := &workspaceLock{f: f}
	o.launchLock = lock
	now := time.Unix(1000, 0)
	o.daemonControl = daemonControl{
		now:   func() time.Time { return now },
		sleep: func(d time.Duration) { now = now.Add(d) },
		exec: func(argv []string, stdin []byte, _ time.Duration) ExecResult {
			if want := []string{"supervise-control"}; !slices.Equal(argv[len(argv)-1:], want) || !slices.Contains(argv, additionJC) {
				t.Errorf("the control exec is %v", argv)
			}
			if o.sessionLock == nil || lock.isClosed() {
				t.Error("the supervisor was asked before the session was counted, or without the launch lock")
			}
			if !j.reachable {
				return ExecResult{Ran: true, RC: 3}
			}
			var req supervisor.ControlRequest
			if err := json.Unmarshal(stdin, &req); err != nil {
				t.Errorf("the request does not parse: %v", err)
			}
			reply, _ := json.Marshal(j.answer(o, req))
			rc := 0
			if strings.Contains(string(reply), `"ok":false`) {
				rc = 1
			}
			return ExecResult{Ran: true, RC: rc, Stdout: string(reply)}
		},
	}
	if tune != nil {
		tune(o)
	}
	channel := channelFor(t, o, bareConfig(), j.packs, newConfig("ZAI_API_KEY", "unit"))
	// The exec ends at a stand-in runtime first on PATH; the PATH goes back for the next entry.
	bin, ran := t.TempDir(), filepath.Join(t.TempDir(), "execed")
	// A shell builtin, since PATH holds nothing but this directory.
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte("#!/bin/sh\n: > "+shquote.Quote(ran)+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("PATH")
	t.Setenv("PATH", bin)
	rc, _ = o.attachExisting(additionJC, "podman", "true", bareConfig(),
		stagedPacks{root: "/ctx/packs", packs: j.packs}, channel, false, func() {
			if j.onRelease != nil {
				j.onRelease(o)
			}
			lock.Close()
		})
	t.Setenv("PATH", path)
	_, statErr := os.Stat(ran)
	execed = statErr == nil
	if !lock.isClosed() {
		t.Error("the attach returned with the launch lock held")
	}
	o.releaseSessionLock()
	return rc, execed, stderr.String(), o
}

func (j *additionJail) record(o *Options) recordedDaemon {
	j.t.Helper()
	rec, err := readDaemonRecord(o.homeDir(), "podman", additionJID)
	if err != nil {
		j.t.Fatal(err)
	}
	return rec.daemons["relay"]
}

func (j *additionJail) claudeFile(o *Options) string {
	b, _ := os.ReadFile(filepath.Join(o.homeDir(), agentEnvStateDir, "claude.sh"))
	return string(b)
}

// THE ADDITION, in order: the supervisor's own status, a reservation, the snapshot and record on
// disk before commit. A later entry gets the same identity, also after one that deselected it.
func TestAnAttachAddsAnEligibleDaemonAndLaterOnesReuseIt(t *testing.T) {
	j := newAdditionJail(t)
	var recorded recordedDaemon
	j.onCommit = func(o *Options, req supervisor.ControlRequest) {
		recorded = j.record(o)
		if recorded.Address != j.address || recorded.Token == "" {
			t.Error("the record does not hold the daemon's identity at commit")
		}
		snap := filepath.Join(o.homeDir(), snapshotBase("podman"), entrypoint.SessionSnapshotsSubdir, req.Snapshot, "yolo-user-env.sh")
		body, err := os.ReadFile(snap)
		if err != nil {
			t.Errorf("no snapshot to start from at commit: %v", err)
		}
		if entrypoint.ParseScopedCallerTokens(body)[paths.ServiceCallerTokenEnv("relay")] != recorded.Token {
			t.Error("the snapshot carries another token than the record")
		}
	}
	rc, execed, out, o := j.enter("zai", nil)
	if rc != 0 || !execed {
		t.Fatalf("the attach did not enter: rc %d, execed %v\n%s", rc, execed, out)
	}
	if want := []string{"status", "prepare", "commit"}; !slices.Equal(j.ops, want) {
		t.Fatalf("the supervisor was asked %v, want %v", j.ops, want)
	}
	if strings.Contains(out, recorded.Token) {
		t.Error("the launcher printed the caller token")
	}
	first := j.claudeFile(o)
	if !strings.Contains(first, "http://"+j.address+"/x") || !strings.Contains(first, recorded.Token) {
		t.Errorf("claude's file does not point at the added daemon")
	}

	j.ops = nil
	if rc, execed, out, o = j.enter("", nil); rc != 0 || !execed || len(j.ops) != 0 {
		t.Fatalf("an entry that needs no daemon: rc %d, execed %v, asked %v\n%s", rc, execed, j.ops, out)
	}
	if j.record(o) != recorded {
		t.Error("deselecting the profile changed the record")
	}
	if rc, execed, out, o = j.enter("zai", nil); rc != 0 || !execed {
		t.Fatalf("the later attach did not enter: rc %d\n%s", rc, out)
	}
	if want := []string{"status"}; !slices.Equal(j.ops, want) {
		t.Errorf("a ready daemon cost %v, want %v", j.ops, want)
	}
	if j.record(o) != recorded || j.claudeFile(o) != first {
		t.Error("the later attach did not reuse the daemon's token and address")
	}

	clearAgentEnvFiles(o.homeDir(), "podman")
	if _, err := os.Stat(filepath.Join(o.homeDir(), daemonRecordPath("podman"))); !os.IsNotExist(err) {
		t.Errorf("the known-gone cleanup left the record: %v", err)
	}
}

// AN ENTRY THAT ADDS NOTHING has its snapshot on disk by the time the launch lock is released.
func TestAnAttachPinsItsSnapshotBeforeTheLockGoes(t *testing.T) {
	j := newAdditionJail(t)
	pinned := -1
	j.onRelease = func(o *Options) {
		found, _ := filepath.Glob(filepath.Join(o.homeDir(), snapshotBase("podman"),
			entrypoint.SessionSnapshotsSubdir, "*", "yolo-user-env.sh"))
		pinned = len(found)
	}
	if rc, execed, out, _ := j.enter("", nil); rc != 0 || !execed || len(j.ops) != 0 {
		t.Fatalf("rc %d, execed %v, asked %v\n%s", rc, execed, j.ops, out)
	}
	if pinned != 1 {
		t.Errorf("%d snapshots were on disk when the lock was released, want this entry's one", pinned)
	}
}

// A JAIL WITHOUT THE TAG keeps the restart-or-refuse path, whatever else it froze.
func TestAnAttachToAJailWithoutTheTagAsksItNothing(t *testing.T) {
	j := newAdditionJail(t)
	j.env = strings.Replace(j.env, ","+contractDaemonAdditions, "", 1)
	rc, execed, out, _ := j.enter("zai", nil)
	if rc != 1 || execed || len(j.ops) != 0 {
		t.Fatalf("rc %d, execed %v, asked %v\n%s", rc, execed, j.ops, out)
	}
	if !strings.Contains(out, AllowAttachSkewEnv) || !strings.Contains(out, `"relay" jail daemon`) {
		t.Errorf("not the attach-skew refusal:\n%s", out)
	}
}

func notReadyReply(supervisor.ControlRequest) *supervisor.ControlReply {
	return &supervisor.ControlReply{Version: supervisor.ControlVersion, Instance: additionJID, Handle: "handle-1",
		Daemons: []supervisor.DaemonStatus{{Name: "relay", State: supervisor.StateFailed, Error: "exit status 7",
			Log: "/home/agent/relay-fixture.log"}},
		Failure: &supervisor.ControlFailure{Code: supervisor.CodeNotReady, Message: "not ready"}}
}

// A FAILED ADDITION refuses this entry alone and names the daemon and its log; the hatch enters
// with the same failure printed.
func TestAFailedAdditionRefusesThisEntryOnly(t *testing.T) {
	for _, hatch := range []bool{false, true} {
		j := newAdditionJail(t)
		j.commit = notReadyReply
		rc, execed, out, o := j.enter("zai", func(o *Options) {
			o.Progress = immediate
			if hatch {
				o.Getenv = func(k string) string {
					if k == paths.AllowUnreachableServicesEnv {
						return "1"
					}
					return ""
				}
			}
		})
		if execed != hatch || (rc == 0) != hatch {
			t.Fatalf("hatch %v: rc %d, execed %v\n%s", hatch, rc, execed, out)
		}
		if strings.Contains(out, "Checking the relay service in the running jail: ready") {
			t.Errorf("hatch %v: a failed activation reported ready:\n%s", hatch, out)
		}
		for _, want := range []string{"relay", "exit status 7", "/home/agent/relay-fixture.log", paths.AllowUnreachableServicesEnv} {
			if !strings.Contains(out, want) {
				t.Errorf("hatch %v: the report does not name %q:\n%s", hatch, want, out)
			}
		}
		// A retry must offer the daemon the identity it was committed with.
		if j.record(o).Token == "" {
			t.Errorf("hatch %v: the failed addition's identity was forgotten", hatch)
		}
	}
}

// Activation is gated before its first control request. An attach that could not register its
// session keeps the existing warning-only behavior until it reaches the addition transaction,
// which must then refuse without asking the supervisor.
func TestAnUncountedAdditionDoesNotAskTheSupervisor(t *testing.T) {
	var stderr bytes.Buffer
	asked := 0
	a := &attachAddition{
		o: &Options{Stderr: &stderr},
		ctl: daemonControl{exec: func([]string, []byte, time.Duration) ExecResult {
			asked++
			return ExecResult{Ran: true}
		}},
		want: []supervisor.Addition{{Spec: supervisor.Spec{Name: "relay"}}},
	}
	out := a.run(nil)
	if !out.refused || asked != 0 {
		t.Fatalf("unregistered transaction: refused %v, control requests %d", out.refused, asked)
	}
	if got := stderr.String(); !strings.Contains(got, "could not lock this workspace and register this session") {
		t.Fatalf("the refusal did not name the missing activation hold:\n%s", got)
	}
}

// NOTHING IS WRITTEN OR STARTED for an entry whose supervisor does not answer, and the hatch, which
// is for a daemon that is not ready, does not cover it.
func TestAnUnansweredSupervisorRefusesTheEntry(t *testing.T) {
	j := newAdditionJail(t)
	j.reachable = false
	rc, execed, out, o := j.enter("zai", func(o *Options) {
		o.Getenv = func(k string) string {
			if k == paths.AllowUnreachableServicesEnv {
				return "1"
			}
			return ""
		}
	})
	if rc != 1 || execed || !strings.Contains(out, "does not answer") {
		t.Fatalf("rc %d, execed %v\n%s", rc, execed, out)
	}
	if j.record(o).Name != "" || j.claudeFile(o) != "" {
		t.Error("the refused entry wrote the running jail's files")
	}
}

// A REFUSED COMMIT gives the reservation back and takes this entry's snapshot with it.
func TestARefusedCommitCancelsTheReservation(t *testing.T) {
	j := newAdditionJail(t)
	j.commit = func(supervisor.ControlRequest) *supervisor.ControlReply {
		return &supervisor.ControlReply{Version: supervisor.ControlVersion, Instance: additionJID,
			Failure: &supervisor.ControlFailure{Code: supervisor.CodeSnapshot, Message: "the snapshot is not usable"}}
	}
	rc, execed, out, o := j.enter("zai", nil)
	if rc != 1 || execed || !strings.Contains(out, "the snapshot is not usable") {
		t.Fatalf("rc %d, execed %v\n%s", rc, execed, out)
	}
	if left := filesUnder(t, filepath.Join(o.homeDir(), snapshotBase("podman"), entrypoint.SessionSnapshotsSubdir)); len(left) != 0 {
		t.Errorf("the refused entry left its snapshot: %v", left)
	}
	if want := []string{"status", "prepare", "commit", "cancel"}; !slices.Equal(j.ops, want) {
		t.Errorf("the supervisor was asked %v, want %v", j.ops, want)
	}
}

// THE RECORD ONLY GROWS: another identity for a recorded daemon is refused, another jail's record
// says nothing about this one, and a damaged one is an error rather than an empty record.
func TestTheDaemonRecordNeverChangesAnEntry(t *testing.T) {
	ws := t.TempDir()
	a := recordedDaemon{Name: "relay", Listen: relayListen, Address: "127.0.0.1:41007", Token: strings.Repeat("a", 64)}
	rec, err := readDaemonRecord(ws, "podman", "one")
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.add([]recordedDaemon{a}); err != nil {
		t.Fatal(err)
	}
	if err := rec.write(ws, "podman"); err != nil {
		t.Fatal(err)
	}
	other := a
	other.Address = "127.0.0.1:41008"
	if err := rec.add([]recordedDaemon{{Name: "new"}, other}); err == nil {
		t.Error("a recorded address was replaced")
	}
	if len(rec.daemons) != 1 || rec.daemons["relay"] != a {
		t.Error("a refused addition changed the record")
	}
	if got, err := readDaemonRecord(ws, "podman", "two"); err != nil || len(got.daemons) != 0 {
		t.Errorf("another jail read this record as its own: %d entries, %v", len(got.daemons), err)
	}
	path := filepath.Join(ws, daemonRecordPath("podman"))
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the record holds tokens and must be 0600: %v, %v", info, err)
	}
	body, _ := os.ReadFile(path)
	if err := os.WriteFile(path, bytes.Replace(body, []byte(`"name"`), []byte(`"nome"`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readDaemonRecord(ws, "podman", "one"); err == nil {
		t.Error("a damaged record read as a good one")
	}
}

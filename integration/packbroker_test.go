package integration

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokeridentity"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// These tests prove the pack-broker mechanism end to end with only synthetic parts: the
// independent fixture packs under testdata/pack-broker-{cli,http}, the host fixture service
// built from tools/broker-fixture, and the real host daemon (`yolo internal daemon
// call-broker`), real front, real classifier process and real `yolo approve`. No public
// service, account or credential is involved, and no agent is started.
//
// Two things are deliberately NOT claimed here, and docs/design/pack-brokers-http-plan.md owns both:
// a launched jail (nothing here starts a container, so a nested jail's blindness to
// reachability and rootless paths does not apply), and a core HTTP executor reaching the
// fixture (core's HTTP executor dials an HTTPS DNS origin, and the fixture is plain loopback
// HTTP, so the HTTP front is proven up to a refused or failed send, never a fixture write).

const packBrokerPackName = "fixture-pack"

type packBrokerFixture struct {
	t        *testing.T
	bin      string // built tools/broker-fixture
	stateDir string
	token    string // the synthetic client credential: host-only
	adminKey string
	signKey  []byte
	hostBin  string
}

// startPackBrokerFixture builds the fixture service from source, starts it on host loopback
// with a private state directory, seeds it, and registers its teardown.
func startPackBrokerFixture(t *testing.T) *packBrokerFixture {
	t.Helper()
	root, err := os.MkdirTemp(testtmp.ShortDir(), "pbf-")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "fixture")
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	build := exec.Command("go", "build", "-mod=vendor", "-o", bin, "./tools/broker-fixture")
	build.Dir = repoRoot
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build tools/broker-fixture: %v\n%s", err, out)
	}
	f := &packBrokerFixture{t: t, bin: bin, stateDir: filepath.Join(root, "state"), hostBin: filepath.Join(root, "host-bin")}
	for _, dir := range []string{f.stateDir, f.hostBin} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command(bin, "start", "--state-dir", f.stateDir).CombinedOutput(); err != nil {
		t.Fatalf("start fixture: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command(bin, "stop", "--state-dir", f.stateDir).Run() })
	if out, err := exec.Command(bin, "seed", "--state-dir", f.stateDir).CombinedOutput(); err != nil {
		t.Fatalf("seed fixture: %v\n%s", err, out)
	}
	var private struct {
		ClientToken string `json:"synthetic_client_token"`
		AdminToken  string `json:"synthetic_host_admin_token"`
	}
	raw, err := os.ReadFile(filepath.Join(f.stateDir, "private.json"))
	if err != nil || json.Unmarshal(raw, &private) != nil || private.ClientToken == "" {
		t.Fatalf("fixture credentials: %v", err)
	}
	f.token, f.adminKey = private.ClientToken, private.AdminToken
	if f.signKey, err = os.ReadFile(filepath.Join(f.stateDir, "synthetic-signing-key")); err != nil {
		t.Fatal(err)
	}
	// The host program core runs for the fixture CLI front: the fixture's own client, named
	// fixturectl. `whoami` prints the credential it was given, so the redaction guard has
	// something to redact; it is the only command that does.
	wrapper := "#!/bin/sh\nif [ \"$1\" = whoami ]; then echo \"credential=$FIXTURE_CLIENT_TOKEN\"; exit 0; fi\nexec " +
		bin + " client --state-dir \"$FIXTURE_STATE_DIR\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(f.hostBin, "fixturectl"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

// inspect is the fixture's own record: its items and its write log.
func (f *packBrokerFixture) inspect() (items map[string]string, writes int) {
	f.t.Helper()
	out, err := exec.Command(f.bin, "inspect", "--state-dir", f.stateDir).Output()
	if err != nil {
		f.t.Fatalf("inspect fixture: %v", err)
	}
	var state struct {
		Items  []struct{ ID, State string }
		Writes []json.RawMessage
	}
	if err := json.Unmarshal(out, &state); err != nil {
		f.t.Fatalf("inspect output %q: %v", out, err)
	}
	items = map[string]string{}
	for _, it := range state.Items {
		items[it.ID] = it.State
	}
	return items, len(state.Writes)
}

// stagePack copies one testdata pack into the user-scope local pack directory and delivers
// the freshly built fixture binary beside the pack's two wrapper scripts. It returns the
// staged pack root.
func (f *packBrokerFixture) stagePack(kind string) string {
	f.t.Helper()
	dest := filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail", "packs", packBrokerPackName+"-"+kind)
	if _, err := os.Stat(dest); err == nil {
		return dest // a second broker of the same pack in one test shares the staged copy
	}
	if err := os.CopyFS(dest, os.DirFS(filepath.Join(repoRoot, "integration", "testdata", "pack-broker-"+kind))); err != nil {
		f.t.Fatal(err)
	}
	data, err := os.ReadFile(f.bin)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "tools", "broker-fixture"), data, 0o755); err != nil {
		f.t.Fatal(err)
	}
	return dest
}

func TestPackBrokerConformance(t *testing.T) {
	requireJail(t)
	f := startPackBrokerFixture(t)
	for _, kind := range []string{"cli", "http"} {
		t.Run(kind, func(t *testing.T) {
			packBrokerHome(t, "")
			root := (&packBrokerFixture{t: t, bin: f.bin}).stagePack(kind)
			r := runYoloCLI(t, t.TempDir(), "pack", "conformance", "--json", "--root", "alpha", root)
			if r.rc != 0 {
				t.Fatalf("yolo pack conformance rc=%d:\n%s", r.rc, r.combined())
			}
			var report struct {
				Loopholes []struct {
					Loophole string
					Front    string
					Cases    []struct {
						Name            string
						EvaluateVerdict string `json:"evaluate_verdict"`
						ActVerdict      string `json:"act_verdict"`
					}
					Lookups []struct{ Classified string }
				}
			}
			if err := json.Unmarshal([]byte(r.stdout[strings.Index(r.stdout, "{"):]), &report); err != nil {
				t.Fatalf("report is not JSON: %v\n%s", err, r.stdout)
			}
			if len(report.Loopholes) != 2 {
				t.Fatalf("both loopholes of the pack must be checked: %+v", report)
			}
			verdicts := map[string]string{}
			for _, lh := range report.Loopholes {
				for _, c := range lh.Cases {
					if c.EvaluateVerdict != c.ActVerdict {
						t.Errorf("%s/%s: evaluate %q and act %q disagree", lh.Loophole, c.Name, c.EvaluateVerdict, c.ActVerdict)
					}
					verdicts[kind+"/"+lh.Loophole+"/"+c.Name] = c.ActVerdict
				}
			}
			want := map[string]string{
				"cli/fixture-cli/read-alpha-item":                                 "runs",
				"cli/fixture-cli/change-item-state":                               "asks",
				"cli/fixture-cli/reject-host-path":                                "refused",
				"cli/fixture-cli-signed/change-item-state":                        "asks",
				"http/fixture-http/named-operation-and-alias":                     "runs",
				"http/fixture-http/single-write":                                  "asks",
				"http/fixture-http/multi-write":                                   "asks",
				"http/fixture-http/reject-unknown-field-before-write":             "refused",
				"http/fixture-http/reject-subscription":                           "refused",
				"http/fixture-http/reject-ambiguous-operations":                   "refused",
				"http/fixture-http/multi-write-reaching-beta-is-outside-the-root": "refused",
				"http/fixture-signed-call/multi-write":                            "asks",
			}
			for name, verdict := range want {
				if got, ok := verdicts[name]; ok && got != verdict {
					t.Errorf("%s: verdict %q, want %q", name, got, verdict)
				} else if !ok && strings.HasPrefix(name, kind+"/") {
					t.Errorf("%s: no verdict in the report: %v", name, verdicts)
				}
			}
			if kind == "cli" {
				for _, lh := range report.Loopholes {
					if lh.Loophole == "fixture-cli" && (len(lh.Lookups) != 1 || lh.Lookups[0].Classified != "read") {
						t.Errorf("the declared lookup must classify as a read: %+v", lh.Lookups)
					}
				}
			}
		})
	}
}

// packBrokerHome isolates HOME and writes a user config selecting the staged pack. The
// selection is added after the pack is staged, so config is written by the caller of
// stagePack through writePackBrokerConfig.
func packBrokerHome(t *testing.T, extra string) {
	t.Helper()
	packHome(t, `{"agent_updates": false}`)
	root := filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail")
	if err := os.Remove(filepath.Join(root, "config.jsonc")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte("agent_updates = false\n"+extra), 0o600); err != nil {
		t.Fatal(err)
	}
}

// packBrokerCeiling is the user's ceiling for one source: its write cell may be requested of the
// human, never run unasked. Without it a write is refused outright.
func packBrokerCeiling(source string) string {
	return "\n[allow." + source + "]\non_request = [\"all.update_items\", \"working_set.update_items\"]\n"
}

// packBrokerRig is one running broker: the host daemon process, the authenticated front, and
// the live approval store and audit log.
type packBrokerRig struct {
	t         *testing.T
	fx        *packBrokerFixture
	source    string
	front     string
	moduleDir string
	endpoint  string
	store     *brokerstore.Store
	auditPath string
	hostEnv   []string
	daemonLog string
	exited    chan struct{}
	outputs   []string // everything the jail-side client printed
	stop      func()
}

type packBrokerOptions struct {
	kind     string // "cli" or "http"
	loophole string
	roots    []string
	hostEnv  []string
}

func startPackBroker(t *testing.T, fx *packBrokerFixture, o packBrokerOptions) *packBrokerRig {
	t.Helper()
	short, err := os.MkdirTemp(testtmp.ShortDir(), "pbr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	home := os.Getenv("HOME")
	fx.stagePack(o.kind)
	// The declaration comes from the same selected-pack reader the daemon re-reads on every call.
	packs, complete := config.UserScopeSelectedPacks()
	if !complete {
		t.Fatalf("pack selection incomplete: %+v", packs)
	}
	var (
		decl      *loopholedecl.Manifest
		moduleNm  string
		packName  string
		packRoot  string
		moduleDir string
	)
	for _, pack := range packs {
		modules, refusals, warnings, err := packload.ReadableLoopholeModules(pack)
		if err != nil || len(refusals)+len(warnings) != 0 {
			t.Fatalf("read %s: %v %v %v", pack.Name, err, refusals, warnings)
		}
		for _, m := range modules {
			if m.Decl != nil && m.Decl.CallBroker != nil && m.Name == o.loophole {
				decl, moduleNm, packName, packRoot, moduleDir = m.Decl, m.Name, pack.Name, pack.Root, m.Dir
			}
		}
	}
	if decl == nil {
		t.Fatalf("selected packs declare no call-broker loophole %q", o.loophole)
	}
	b := decl.CallBroker
	identities, err := callbrokeridentity.Resolve(packRoot, packName, moduleDir, b)
	if err != nil {
		t.Fatal(err)
	}
	roots := o.roots
	if roots == nil {
		roots = []string{"alpha"}
	}
	ask := config.CallBrokerTablePolicy{Request: "ask", Ceiling: "ask", Decision: "ask"}
	effective := map[string]config.CallBrokerCellPolicy{"update_items": {Tables: map[string]config.CallBrokerTablePolicy{"all": ask, "working_set": ask}}}
	input := callbrokerinput.Launch{Version: "yolo.call-broker-launch/2", Loophole: moduleNm, Pack: packName,
		DeclarationHash: callbrokerinput.DeclarationHash(b), Source: b.Source, Front: b.Front, Program: b.Program,
		Classifier: b.Classifier, Executor: b.Executor, HostEnvNames: slices.Clone(b.EnvFromHost),
		ProgramIdentities: identities, Roots: roots, Resources: b.Resources, Cells: b.Cells, EffectiveCells: effective,
		Lookups: b.Lookups, ReadStanding: true, ReadGrantStanding: "granted", FrontJailID: "launch"}
	if b.Front == "http" {
		input.HTTPBinding = &config.ApprovedCallBrokerHTTP{Pack: input.Pack, Source: input.Source, DeclarationHash: input.DeclarationHash,
			HTTP: *b.HTTP, ReadOverPost: slices.Clone(b.ReadOverPost)}
	}
	// The host scope and grant, as a launch records them.
	scope := brokerscope.File{Source: input.Source, PID: os.Getpid(), Container: "pack-broker-fixture", Workspace: home,
		Form: brokerscope.FormCallRoot, Repos: slices.Clone(roots)}
	if scope.LaunchID, err = brokerscope.NewLaunchID(); err != nil {
		t.Fatal(err)
	}
	scopePath, err := brokerscope.Write(scope)
	if err != nil {
		t.Fatal(err)
	}
	input.ScopeFile = scopePath
	block := loopholegrant.Block{Pack: input.Pack, Workspace: home, Container: scope.Container, PID: scope.PID, LaunchID: scope.LaunchID,
		Kinds: map[string]loopholegrant.Kind{"read": {Standing: loopholegrant.Granted, Text: "read"}}}
	grantData, err := loopholegrant.Merge([]byte("{}"), block)
	if err != nil {
		t.Fatal(err)
	}
	stateDir := loopholes.StateDirFor(moduleNm)
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	grantPath := filepath.Join(stateDir, "settings-test.json")
	if err := os.WriteFile(grantPath, grantData, 0o600); err != nil {
		t.Fatal(err)
	}
	input.GrantFile = grantPath
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	inputPath := filepath.Join(short, "selected.json")
	if err := os.WriteFile(inputPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := brokerscope.BindCallInput(scopePath, scope, inputPath); err != nil {
		t.Fatal(err)
	}

	hostEnv := append([]string{"HOME=" + home, "XDG_CONFIG_HOME=", "USER=fixture",
		"PATH=" + fx.hostBin + string(os.PathListSeparator) + filepath.Dir(yoloBin) + string(os.PathListSeparator) + os.Getenv("PATH"),
		"YOLO_NO_AUTO_IMAGE_REAP=1", "YOLO_NO_UPDATE_CHECK=1"}, o.hostEnv...)
	r := &packBrokerRig{t: t, fx: fx, source: b.Source, front: b.Front, moduleDir: moduleDir, hostEnv: hostEnv,
		auditPath: paths.BrokerAuditLog(), daemonLog: filepath.Join(short, "daemon.log"), exited: make(chan struct{})}
	r.store = &brokerstore.Store{Dir: paths.BrokerSourceDir(b.Source), Source: b.Source}

	socket := filepath.Join(short, "broker.sock")
	logFile, err := os.Create(r.daemonLog)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(yoloBin, "internal", "daemon", "call-broker", "--socket", socket, "--launch-input", inputPath)
	cmd.Dir, cmd.Env, cmd.Stderr, cmd.Stdout = home, hostEnv, logFile, logFile
	// Registered before the stop below, so it runs after it: the daemon's own detached writers.
	awaitDetachedWriters(t, cmd.Dir, launchHome(cmd.Env))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = cmd.Wait(); _ = logFile.Close(); close(r.exited) }()
	var stopOnce sync.Once
	r.stop = func() {
		stopOnce.Do(func() {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			select {
			case <-r.exited:
			case <-time.After(30 * time.Second):
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				<-r.exited
			}
		})
	}
	// A test defers stop() so the daemon ends before the detached-writer wait registered above
	// (the wait covers every host launch, and a live daemon would hold it for its full bound);
	// this cleanup is only the backstop for a test that forgot.
	t.Cleanup(r.stop)
	// The daemon's bind is the readiness event; an early exit is a failure with its log.
	deadline := time.After(120 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		select {
		case <-r.exited:
			t.Fatalf("call-broker daemon exited before serving:\n%s", r.log())
		case <-deadline:
			t.Fatalf("call-broker daemon never bound its socket:\n%s", r.log())
		case <-time.After(20 * time.Millisecond):
		}
	}
	endpointDir := filepath.Join(short, "launch")
	if err := os.Mkdir(endpointDir, 0o700); err != nil {
		t.Fatal(err)
	}
	r.endpoint = filepath.Join(endpointDir, moduleNm+".endpoint")
	stop := make(chan struct{})
	frontDone := make(chan error, 1)
	go func() { frontDone <- svcendpoint.ServeFront(r.endpoint, "127.0.0.1", socket, stop) }()
	t.Cleanup(func() { close(stop); <-frontDone })
	for !svcendpoint.Probe(r.endpoint) {
		select {
		case err := <-frontDone:
			t.Fatalf("front stopped: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
	return r
}

func (r *packBrokerRig) log() string {
	data, _ := os.ReadFile(r.daemonLog)
	return string(data)
}

// call is the jail's CLI client: callbroker.ForwardCLI, the function the generated
// `fixturectl` shim execs, with the launch-published endpoint as its only input.
func (r *packBrokerRig) call(op, stdin string, argv ...string) (int, string) {
	r.t.Helper()
	var out bytes.Buffer
	key := paths.ServiceEnvVarPrefix + paths.ServiceEnvSlug(r.moduleName()) + paths.ServiceEnvVarSuffix
	rc := callbroker.ForwardCLI(r.moduleName(), op, argv, strings.NewReader(stdin), &out, &out, func(name string) string {
		if name == key {
			return r.endpoint
		}
		return ""
	})
	r.outputs = append(r.outputs, out.String())
	return rc, out.String()
}

type packBrokerCall struct {
	rc  int
	out string
}

// callAsync starts a call that may hold for the human's answer and delivers its result once.
func (r *packBrokerRig) callAsync(op, stdin string, argv ...string) <-chan packBrokerCall {
	done := make(chan packBrokerCall, 1)
	var out bytes.Buffer
	key := paths.ServiceEnvVarPrefix + paths.ServiceEnvSlug(r.moduleName()) + paths.ServiceEnvVarSuffix
	go func() {
		rc := callbroker.ForwardCLI(r.moduleName(), op, argv, strings.NewReader(stdin), &out, &out, func(name string) string {
			if name == key {
				return r.endpoint
			}
			return ""
		})
		done <- packBrokerCall{rc, out.String()}
	}()
	return done
}

// waitHolding returns when the named request is pending: the held call has filed it.
func (r *packBrokerRig) waitHolding(id string) {
	r.t.Helper()
	r.waitFor("request "+id, func() bool {
		for _, q := range r.pending() {
			if q.ID == id {
				return true
			}
		}
		return false
	})
}

// waitNewPending returns the one pending request a held call filed.
func (r *packBrokerRig) waitNewPending() brokerstore.Request {
	r.t.Helper()
	var found brokerstore.Request
	r.waitFor("a new pending request", func() bool {
		if p := r.pending(); len(p) == 1 {
			found = p[0]
			return true
		}
		return false
	})
	return found
}

// waitFor polls a store condition; the generous guard only turns a hang into a failure, and
// no assertion depends on how long the condition took.
func (r *packBrokerRig) waitFor(what string, ready func() bool) {
	r.t.Helper()
	guard := time.After(60 * time.Second)
	for !ready() {
		select {
		case <-guard:
			r.t.Fatalf("%s never appeared:\n%s", what, r.log())
		case <-r.exited:
			r.t.Fatalf("daemon exited while waiting for %s:\n%s", what, r.log())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (r *packBrokerRig) moduleName() string { return filepath.Base(r.moduleDir) }

// host runs a host-side yolo verb as the human at the keyboard would.
func (r *packBrokerRig) host(args ...string) (string, int) {
	r.t.Helper()
	cmd := exec.Command(yoloBin, args...)
	cmd.Dir, cmd.Env = os.Getenv("HOME"), r.hostEnv
	awaitDetachedWriters(r.t, cmd.Dir, launchHome(cmd.Env))
	out, err := cmd.CombinedOutput()
	rc := 0
	if exit, ok := err.(*exec.ExitError); ok {
		rc = exit.ExitCode()
	} else if err != nil {
		r.t.Fatal(err)
	}
	return string(out), rc
}

func (r *packBrokerRig) pending() []brokerstore.Request {
	r.t.Helper()
	snap, err := r.store.Snapshot()
	if err != nil {
		r.t.Fatal(err)
	}
	var out []brokerstore.Request
	for _, q := range snap.Requests {
		if q.State == "pending" {
			out = append(out, q)
		}
	}
	return out
}

func (r *packBrokerRig) audit() string {
	data, _ := os.ReadFile(r.auditPath)
	return string(data)
}

func TestPackBrokerCLIEndToEnd(t *testing.T) {
	requireJail(t)
	fx := startPackBrokerFixture(t)
	packBrokerHome(t, "packs = [\"local/"+packBrokerPackName+"-cli\"]\n"+packBrokerCeiling("local-tasks-cli"))
	r := startPackBroker(t, fx, packBrokerOptions{kind: "cli", loophole: "fixture-cli",
		hostEnv: []string{"FIXTURE_STATE_DIR=" + fx.stateDir, "FIXTURE_CLIENT_TOKEN=" + fx.token}})
	defer r.stop()

	// Each state is unique to this run: a denied command is quiet for ten minutes per launch, so a
	// repeated run of this test must not meet the previous run's denial of the same command.
	suffix := filepath.Base(filepath.Dir(fx.bin))
	done, reviewed := "done-"+suffix, "reviewed-"+suffix

	// A read in the root runs through the real classifier and the core executor, and returns
	// the fixture's data.
	if rc, out := r.call("act", "", "get", "a1"); rc != 0 || !strings.Contains(out, `"a1"`) || !strings.Contains(out, `"alpha"`) {
		t.Fatalf("read a1: rc=%d out=%q\n%s", rc, out, r.log())
	}
	// A read outside the declared root is refused by core before any host program runs.
	if rc, out := r.call("act", "", "get", "b1"); rc != 64 || strings.Contains(out, `"beta"`) {
		t.Fatalf("read b1 outside the root: rc=%d out=%q", rc, out)
	}
	// Classifier refusals: a host path, an unknown command.
	for _, argv := range [][]string{{"get", "a1", "--output", "/tmp/result"}, {"list"}, {"update", "zz", "done"}} {
		if rc, out := r.call("act", "", argv...); rc != 64 {
			t.Errorf("%v: rc=%d out=%q, want a refusal", argv, rc, out)
		}
	}
	if items, writes := fx.inspect(); writes != 0 {
		t.Fatalf("reads and refusals changed fixture state: %v writes=%d", items, writes)
	}

	// Raw output: host CLI stdout is relayed verbatim without hidden redaction.
	if rc, out := r.call("act", "", "whoami"); rc != 0 || !strings.Contains(out, "credential="+fx.token) {
		t.Fatalf("whoami: rc=%d out=%q", rc, out)
	}

	// Predict: evaluate says what act would do and changes nothing, in both directions.
	if rc, out := r.call("evaluate", "", "get", "a1"); rc != 0 || !strings.Contains(strings.ToLower(out), "run") {
		t.Fatalf("predict read: rc=%d out=%q", rc, out)
	}
	rc, out := r.call("evaluate", "", "update", "a1", done)
	if rc == 0 && !strings.Contains(strings.ToLower(out), "ask") || len(r.pending()) != 0 {
		t.Fatalf("predict write: rc=%d out=%q pending=%d", rc, out, len(r.pending()))
	}

	// Pre-ask files the request without running anything and without waiting.
	rc, out = r.call("ask", "", "update", "a1", done)
	pending := r.pending()
	if len(pending) != 1 || !strings.Contains(out, pending[0].ID) {
		t.Fatalf("pre-ask: rc=%d out=%q pending=%+v\n%s", rc, out, pending, r.log())
	}
	if _, writes := fx.inspect(); writes != 0 {
		t.Fatalf("a filed request ran the write: %d", writes)
	}

	// The human sees the request and denies it with a note while an act is held for the answer;
	// the held call returns the note to the jail and the write never runs.
	view, vrc := r.host("approve", "--json")
	if vrc != 0 || !strings.Contains(view, pending[0].ID) {
		t.Fatalf("yolo approve --json rc=%d:\n%s", vrc, view)
	}
	held := r.callAsync("act", "", "update", "a1", done)
	r.waitHolding(pending[0].ID)
	if out, rc := r.host("approve", pending[0].ID, "--deny", "--note", "use the review state instead"); rc != 0 {
		t.Fatalf("deny: rc=%d\n%s", rc, out)
	}
	if got := <-held; got.rc == 0 || !strings.Contains(got.out, "use the review state instead") {
		t.Fatalf("the denied act must carry the note: rc=%d out=%q\n%s", got.rc, got.out, r.log())
	}
	if _, writes := fx.inspect(); writes != 0 {
		t.Fatalf("a denied request ran the write: %d", writes)
	}

	// Approve once: the held act continues in place, runs exactly one write, and the allowance is spent.
	held = r.callAsync("act", "", "update", "a1", reviewed)
	second := r.waitNewPending()
	if out, rc := r.host("approve", second.ID); rc != 0 {
		t.Fatalf("approve: rc=%d\n%s", rc, out)
	}
	if got := <-held; got.rc != 0 || !strings.Contains(got.out, reviewed) {
		t.Fatalf("approved act: rc=%d out=%q\n%s", got.rc, got.out, r.log())
	}
	items, writes := fx.inspect()
	if items["a1"] != reviewed || writes != 1 {
		t.Fatalf("approved write: items=%v writes=%d", items, writes)
	}
	// The allowance was spent: the same call asks again (pre-ask, so it does not hold) and writes nothing.
	if rc, out := r.call("ask", "", "update", "a1", reviewed); len(r.pending()) != 1 {
		t.Fatalf("a spent Allow-once did not ask again: rc=%d out=%q pending=%d", rc, out, len(r.pending()))
	}
	if _, writes := fx.inspect(); writes != 1 {
		t.Fatalf("the spent allowance ran again: %d writes", writes)
	}

	// Audit: the host record names the calls and holds no credential.
	audit := r.audit()
	if len(audit) == 0 || strings.Contains(audit, fx.token) || !strings.Contains(audit, "local-tasks-cli") {
		t.Fatalf("audit log empty, unattributed or leaking (%d bytes)", len(audit))
	}
	for i, out := range r.outputs {
		// The explicit whoami subcommand above prints the credential to verify verbatim stdout passthrough;
		// no other broker output (refusals, evaluate, ask, approve) may contain the host credential.
		if out == "credential="+fx.token+"\n" {
			continue
		}
		if strings.Contains(out, fx.token) {
			t.Errorf("jail-visible output %d contains the host credential: %q", i, out)
		}
	}
}

func TestPackBrokerSignedExecutorEndToEnd(t *testing.T) {
	requireJail(t)
	fx := startPackBrokerFixture(t)
	packBrokerHome(t, "packs = [\"local/"+packBrokerPackName+"-cli\"]\n"+packBrokerCeiling("local-tasks-signed"))
	r := startPackBroker(t, fx, packBrokerOptions{kind: "cli", loophole: "fixture-cli-signed",
		hostEnv: []string{"FIXTURE_STATE_DIR=" + fx.stateDir}})
	defer r.stop()
	rc, out := r.call("act", "", "get", "a1")
	if rc != 0 || !strings.Contains(out, `"a1"`) {
		t.Fatalf("signed read: rc=%d out=%q\n%s", rc, out, r.log())
	}
	mac := hmac.New(sha256.New, fx.signKey)
	mac.Write([]byte("get\x00a1"))
	want := "signed:" + hex.EncodeToString(mac.Sum(nil))
	if !strings.Contains(out, want) || strings.Contains(out, string(fx.signKey)) {
		t.Fatalf("the pack executor's signature is missing or the key leaked: %q", out)
	}
	// A signed write still asks first: the executor is a different way to run, not a way around approval.
	if rc, _ := r.call("act", "", "update", "a1", "done"); rc == 0 {
		t.Fatal("an unapproved signed write ran")
	}
	if _, writes := fx.inspect(); writes != 0 {
		t.Fatalf("an unapproved signed write reached the fixture: %d", writes)
	}
}

// httpCall sends one HTTP front frame through the authenticated launch front, the way the
// jail-side HTTP adapter does, and returns the exit status and the host's answer.
func (r *packBrokerRig) httpCall(op, query, body string) (int, string) {
	r.t.Helper()
	conn, err := svcendpoint.Dial(r.endpoint, 30*time.Second)
	if err != nil {
		r.t.Fatal(err)
	}
	defer conn.Close()
	call := callbroker.HTTPCall{Method: "POST", Path: "/graphql", Query: query, BodyPresent: true, Body: []byte(body)}
	payload, err := json.Marshal(map[string]any{"op": op, "http": call, "jail_id": "forged"})
	if err != nil {
		r.t.Fatal(err)
	}
	if err := frameproto.WriteRequest(conn, payload); err != nil {
		r.t.Fatal(err)
	}
	var out strings.Builder
	for {
		frame, err := frameproto.ReadFrame(conn)
		if err != nil {
			r.t.Fatalf("front closed: %v\n%s", err, r.log())
		}
		if frame.StreamID == frameproto.StreamExit {
			rc, err := frameproto.ExitCode(frame.Payload)
			if err != nil {
				r.t.Fatal(err)
			}
			r.outputs = append(r.outputs, out.String())
			return rc, out.String()
		}
		out.Write(frame.Payload)
	}
}

func TestPackBrokerHTTPEndToEnd(t *testing.T) {
	requireJail(t)
	fx := startPackBrokerFixture(t)
	packBrokerHome(t, "packs = [\"local/"+packBrokerPackName+"-http\"]\n"+packBrokerCeiling("local-tasks-http")+packBrokerCeiling("local-tasks-signed-http"))
	r := startPackBroker(t, fx, packBrokerOptions{kind: "http", loophole: "fixture-http",
		hostEnv: []string{"FIXTURE_CLIENT_TOKEN=" + fx.token}})
	defer r.stop()

	const (
		read    = `query Other { item(id:"b1") { id } } query ReadAlpha { a: project(id:"alpha") { items { id state } } }`
		write   = `mutation Update { updateWorkItem(id:"a1", state:"done") { id state } }`
		multi   = `mutation Both { x: updateWorkItem(id:"a1", state:"done") { id } y: updateWorkItem(id:"a1", state:"reviewed") { id } }`
		unknown = `mutation Update { updateWorkItem(id:"a1", state:"done") { mystery } }`
		subscr  = `subscription Watch { item(id:"a1") { id } }`
		ambig   = `query A { item(id:"a1") { id } } query B { item(id:"b1") { id } }`
		outBeta = `mutation Both { x: updateWorkItem(id:"a1", state:"done") { id } y: updateWorkItem(id:"b1", state:"done") { id } }`
	)
	lower := strings.ToLower
	// Predict: the real classifier, through the real front, picks the named operation of a
	// multi-operation document and the standing read runs.
	if rc, out := r.httpCall("evaluate", "operationName=ReadAlpha", read); rc != 0 || !strings.Contains(lower(out), `"runs"`) {
		t.Fatalf("named read predicted: rc=%d out=%q\n%s", rc, out, r.log())
	}
	// Classifier refusals, and a write document reaching outside the root, are refused on
	// predict and on act, each before any host send.
	for name, body := range map[string]string{"unknown field": unknown, "subscription": subscr, "ambiguous": ambig, "outside the root": outBeta} {
		if rc, out := r.httpCall("evaluate", "", body); !strings.Contains(lower(out), "refused") {
			t.Errorf("%s was not refused on predict: rc=%d out=%q", name, rc, out)
		}
		if rc, out := r.httpCall("act", "", body); rc == 0 {
			t.Errorf("%s ran on act: %q", name, out)
		}
	}
	// A write, single or multi, fails closed: its parent chain cannot be verified without a
	// credentialed native GET, and core's HTTP executor dials only an HTTPS DNS origin, which the
	// plain-loopback fixture is not. Nothing is filed for the human, nothing is sent.
	for name, body := range map[string]string{"single write": write, "multi write": multi} {
		rc, out := r.httpCall("evaluate", "", body)
		if !strings.Contains(lower(out), "refused") || !strings.Contains(lower(out), "confirm which project this write belongs to") {
			t.Errorf("%s: want a fail-closed ancestry refusal, rc=%d out=%q", name, rc, out)
		}
		if rc, out := r.httpCall("ask", "", body); len(r.pending()) != 0 {
			t.Errorf("%s filed a request for a call that cannot run: rc=%d out=%q", name, rc, out)
		}
		if rc, out := r.httpCall("act", "", body); rc == 0 {
			t.Errorf("%s ran on act: %q", name, out)
		}
	}
	// The standing read's act cannot reach the plain-HTTP fixture either: the send to the HTTPS
	// origin is not transmitted, and the fixture records nothing.
	if rc, out := r.httpCall("act", "operationName=ReadAlpha", read); rc == 0 {
		t.Fatalf("a send to an unreachable HTTPS origin reported success: %q", out)
	}
	if items, writes := fx.inspect(); writes != 0 || items["a1"] == "done" {
		t.Fatalf("an HTTP call reached the plain-HTTP fixture: items=%v writes=%d", items, writes)
	}
	// The host credential never reached any jail-visible output or the audit log.
	for i, out := range r.outputs {
		if strings.Contains(out, fx.token) {
			t.Errorf("jail-visible output %d contains the host credential: %q", i, out)
		}
	}
	if audit := r.audit(); len(audit) == 0 || strings.Contains(audit, fx.token) {
		t.Fatalf("audit log empty or leaking (%d bytes)", len(audit))
	}

	// The signed-call loophole names a custom signer. Core has no signer protocol for HTTP, so
	// its act is refused naming that, and the signer program never starts (it exits 70 if run).
	signed := startPackBroker(t, fx, packBrokerOptions{kind: "http", loophole: "fixture-signed-call",
		hostEnv: []string{"FIXTURE_CLIENT_TOKEN=" + fx.token}})
	defer signed.stop()
	rc, out := signed.httpCall("act", "operationName=ReadAlpha", read)
	if rc == 0 || !strings.Contains(lower(out), "signs itself") {
		t.Fatalf("the custom signer path must be refused by name: rc=%d out=%q\n%s", rc, out, signed.log())
	}
	if _, writes := fx.inspect(); writes != 0 {
		t.Fatalf("the signed HTTP loophole wrote to the fixture: %d", writes)
	}
}

package launchservice

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/agentenv"
	"github.com/mschulkind-oss/yolo-jail/internal/helperpin"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// helperEnv makes this test binary act as a host half (or an agent) when it is the child: TestMain
// reads it before any test runs. The parent sets it with t.Setenv, which the child inherits.
const helperEnv = "LAUNCHSERVICE_TEST_HELPER"

func TestMain(m *testing.M) {
	switch mode := os.Getenv(helperEnv); {
	case mode == "":
		release := testtmp.Isolate()
		os.Exit(release(m.Run()))
	case strings.HasPrefix(mode, "agent:"):
		os.Exit(fakeAgent(strings.TrimPrefix(mode, "agent:")))
	case strings.HasPrefix(mode, "doorway:"):
		os.Exit(fakeDoorway(strings.TrimPrefix(mode, "doorway:")))
	default:
		os.Exit(fakeHostHalf(mode))
	}
}

// fakeHostHalf is a host half in miniature: it reads its input, binds the address the input
// names, answers the readiness pipe, and serves until SIGTERM or its launch's lifeline ends.
func fakeHostHalf(mode string) int {
	in, err := ReadInput(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	ready := os.NewFile(3, "ready")
	if mode == "serve-jail" {
		// Record what the child was handed, then serve like "serve".
		fmt.Fprintf(os.Stdout, "helper-jail=%q\n", os.Getenv(helperpin.EnvJail))
		mode = "serve"
	}
	if mode == "fail" {
		fmt.Fprintf(ready, "failed %s the upstream key is missing\n", in.Service)
		return 1
	}
	if mode == "silent-exit" {
		return 1
	}
	ln, err := net.Listen("tcp", in.Env["ADDR"])
	if err != nil {
		fmt.Fprintf(ready, "failed %s %v\n", in.Service, err)
		return 1
	}
	defer ln.Close()
	if mode == "ignore-term" {
		signalIgnore()
	}
	fmt.Fprintf(ready, "ready %s\n", in.Service)
	_ = ready.Close()
	ctx, cancel := Lifeline(context.Background(), os.Getenv)
	defer cancel()
	term := make(chan os.Signal, 1)
	notifyTerm(term)
	select {
	case <-ctx.Done():
	case <-term:
	}
	return 0
}

func fakeAgent(mode string) int {
	switch mode {
	case "exit3":
		return 3
	case "kill-self":
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		time.Sleep(time.Second)
		return 0
	default: // "sleep": until a signal kills it
		time.Sleep(30 * time.Second)
		return 0
	}
}

// halfPin is the pin selfAsHostHalf made: a copy of this test binary, which testPlan (and
// planWithHalfPin) give every plan, so a service execd from it is a test binary acting as a host half.
var halfPin *helperpin.Pin

// selfAsHostHalf pins a copy of this test binary for the plans the test builds.
func selfAsHostHalf(t *testing.T) {
	t.Helper()
	halfPin = pinnedCopy(t)
	t.Cleanup(func() { halfPin = nil })
}

func testPlan(t *testing.T) (*Plan, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return &Plan{Pin: halfPin, Declared: Declared{Service: "svc", Pack: "p", Cmd: []string{"yolo", "internal", "daemon", "svc"}},
		TokenEnv: paths.ServiceCallerTokenEnv("svc"), Token: strings.Repeat("ab", 32),
		Moved: map[string]string{"127.0.0.1:1": addr}}, addr
}

func dials(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
	if err == nil {
		_ = c.Close()
	}
	return err == nil
}

func waitGone(t *testing.T, r *Running, within time.Duration) {
	t.Helper()
	select {
	case <-r.Done():
	case <-time.After(within):
		t.Fatalf("the service (pid %d) was still running %s later", r.PID(), within)
	}
}

// Start returns once the service reports it is listening, hands it its input in a 0600 file (the
// caller token among it, never on the argv), and Stop ends it.
func TestStartWaitsForReadinessAndStopEndsTheService(t *testing.T) {
	selfAsHostHalf(t)
	t.Setenv(helperEnv, "serve")
	plan, addr := testPlan(t)
	r, err := Start(plan, map[string]string{"ADDR": addr})
	if err != nil {
		t.Fatal(err)
	}
	if !dials(addr) {
		t.Fatal("Start returned before the service was listening")
	}
	for _, a := range r.Argv {
		if strings.Contains(a, plan.Token) {
			t.Errorf("the caller token is on the service's argv: %q", r.Argv)
		}
	}
	r.Stop()
	waitGone(t, r, time.Second)
	if dials(addr) {
		t.Error("the service still listens after Stop")
	}
	if _, err := os.Stat(r.dir); !os.IsNotExist(err) {
		t.Errorf("the input directory %s outlived the service", r.dir)
	}
}

// A launch that dies without cleanup takes its service with it: the lifeline's EOF alone ends it,
// with no signal sent (§4.4 item 4's bound).
func TestAServiceEndsWhenItsLaunchIsGone(t *testing.T) {
	selfAsHostHalf(t)
	t.Setenv(helperEnv, "serve")
	plan, addr := testPlan(t)
	r, err := Start(plan, map[string]string{"ADDR": addr})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	_ = r.current().lifeline.Close() // what the kernel does when the launch process dies
	waitGone(t, r, 5*time.Second)
}

// A service that fails, or exits before it is listening, refuses the launch, naming the service,
// its argv and its log.
func TestAServiceThatDoesNotStartIsNamed(t *testing.T) {
	selfAsHostHalf(t)
	for _, mode := range []string{"fail", "silent-exit"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv(helperEnv, mode)
			plan, addr := testPlan(t)
			_, err := Start(plan, map[string]string{"ADDR": addr})
			if err == nil {
				t.Fatal("Start succeeded for a service that never listened")
			}
			for _, want := range []string{`"svc"`, "internal daemon svc", LogPath("svc")} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal must name %q: %v", want, err)
				}
			}
			if mode == "fail" && !strings.Contains(err.Error(), "the upstream key is missing") {
				t.Errorf("the service's own reason is lost: %v", err)
			}
		})
	}
}

// A service that ignores SIGTERM is killed after the grace.
func TestStopKillsAServiceThatIgnoresTerm(t *testing.T) {
	selfAsHostHalf(t)
	t.Setenv(helperEnv, "ignore-term")
	old := StopGrace
	StopGrace = 200 * time.Millisecond
	t.Cleanup(func() { StopGrace = old })
	plan, addr := testPlan(t)
	r, err := Start(plan, map[string]string{"ADDR": addr})
	if err != nil {
		t.Fatal(err)
	}
	// Keep the lifeline open, so only the signals can end it.
	p := r.current()
	lifeline := p.lifeline
	p.lifeline = os.NewFile(^uintptr(0), "none")
	r.Stop()
	_ = lifeline.Close()
	waitGone(t, r, time.Second)
}

// runAgent runs this test binary as the agent in mode, with one live service, and reports the
// status and whether the service was gone when RunAgent returned.
func runAgent(t *testing.T, mode string, signals chan os.Signal) (int, *Running) {
	t.Helper()
	selfAsHostHalf(t)
	t.Setenv(helperEnv, "serve")
	plan, addr := testPlan(t)
	r, err := Start(plan, map[string]string{"ADDR": addr})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	exe, _ := os.Executable()
	environ := append(os.Environ(), helperEnv+"=agent:"+mode)
	var stderr strings.Builder
	rc := RunAgent(exe, []string{"claude"}, environ, nil, nil, &stderr, []*Running{r}, signals, "yolo host: ")
	select {
	case <-r.Done():
	default:
		t.Errorf("RunAgent returned with the service (pid %d) still running", r.PID())
	}
	if strings.Contains(stderr.String(), "exited") {
		t.Errorf("a service stopped by its launch was reported as dying mid-session: %s", stderr.String())
	}
	return rc, r
}

// The agent's status is the launch's, and the service is stopped once the agent exits.
func TestRunAgentStopsTheServiceWhenTheAgentExits(t *testing.T) {
	if rc, _ := runAgent(t, "exit3", nil); rc != 3 {
		t.Errorf("rc = %d, want the agent's 3", rc)
	}
}

// An agent killed by a signal is 128 plus the signal, and the service still stops.
func TestRunAgentStopsTheServiceWhenTheAgentDiesOfASignal(t *testing.T) {
	if rc, _ := runAgent(t, "kill-self", nil); rc != 128+int(syscall.SIGKILL) {
		t.Errorf("rc = %d, want %d", rc, 128+int(syscall.SIGKILL))
	}
}

// A SIGTERM to the launch is forwarded to the agent, whose death ends the service; a SIGINT is
// absorbed, since a terminal already delivered it to the agent's process group.
func TestRunAgentForwardsTermToTheAgent(t *testing.T) {
	signals := make(chan os.Signal, 2)
	signals <- syscall.SIGINT
	go func() { time.Sleep(300 * time.Millisecond); signals <- syscall.SIGTERM }()
	if rc, _ := runAgent(t, "sleep", signals); rc != 128+int(syscall.SIGTERM) {
		t.Errorf("rc = %d, want %d: the forwarded SIGTERM ended the agent", rc, 128+int(syscall.SIGTERM))
	}
}

// A SERVICE THAT DIES BEFORE ITS LAUNCH SUPERVISES IT IS NAMED, AND NOT RESTARTED: nothing was
// watching it when it died, so its sockets went free with it, and Supervise says so once, with
// its exit and its log, instead of staying silent.
func TestAServiceDeadBeforeItIsSupervisedIsNamedAndNotRestarted(t *testing.T) {
	selfAsHostHalf(t)
	t.Setenv(helperEnv, "serve")
	plan, addr := testPlan(t)
	r, err := Start(plan, map[string]string{"ADDR": addr})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	_ = syscall.Kill(r.PID(), syscall.SIGKILL)
	waitGone(t, r, 2*time.Second)
	var stderr lockedBuilder
	r.Supervise("claude", &stderr, "yolo host: ")
	for _, want := range []string{`yolo host: the "svc" service (pack "p") exited (killed by SIGKILL) before claude started`,
		"not restarted", r.Log} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("the line must say %q: %q", want, stderr.String())
		}
	}
}

// packFrom loads a pack from a manifest written to a temp dir.
func packFrom(t *testing.T, name, manifest string, official bool) *packload.Pack {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	p, probs := packload.LoadDir(dir, name)
	if p == nil || len(probs) > 0 {
		t.Fatalf("load %s: %v", name, probs)
	}
	p.Official = official
	return p
}

// localPack is packFrom's pack as config.ResolvePack loads a file:// entry: not one yolo ships,
// and Local.
func localPack(t *testing.T, name, manifest string) *packload.Pack {
	t.Helper()
	p := packFrom(t, name, manifest, false)
	p.Local = true
	return p
}

const bridgeManifest = `{"name": "wire-bridge", "contributes": [
  {"kind": "adapter", "adapts": {"from": "openai", "to": "anthropic"}, "address": "http://127.0.0.1:8214"},
  {"kind": "adapter", "adapts": {"from": "openai-responses", "to": "anthropic"}, "address": "http://127.0.0.1:8215"},
  {"kind": "service", "name": "wire-bridge", "endpoint": "wire-bridge.endpoint",
   "jail_daemon": {"cmd": ["yolo-jaild", "wire-bridge"]},
   "host_daemon": {"cmd": %s}}]}`

// An official or a LOCAL pack's host half runs; a FETCHED pack of the same name, declaring the
// same service, is refused BY NAME (OQ-HS4, HS-D27), with the next step: a local checkout of it.
func TestAdmitRefusesAFetchedPacksHostHalfByName(t *testing.T) {
	manifest := fmt.Sprintf(bridgeManifest, `["yolo", "internal", "daemon", "wire-bridge"]`)
	fetched := packFrom(t, "wire-bridge", manifest, false)
	_, err := Admit([]*packload.Pack{fetched}, "wire-bridge")
	if err == nil {
		t.Fatal("a fetched pack's host half was admitted")
	}
	for _, want := range []string{`service "wire-bridge"`, `pack "wire-bridge"`, "downloaded",
		"not one yolo ships", "select a local copy of the pack by its file:// path"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal must say %q: %v", want, err)
		}
	}
	official := packFrom(t, "wire-bridge", manifest, true)
	d, err := Admit([]*packload.Pack{official}, "wire-bridge")
	if err != nil || strings.Join(d.Cmd, " ") != "yolo internal daemon wire-bridge" {
		t.Fatalf("the official pack's host half: %+v, %v", d, err)
	}
	local := localPack(t, "wire-bridge", manifest)
	if d, err := Admit([]*packload.Pack{local}, "wire-bridge"); err != nil || d.Pack != "wire-bridge" ||
		strings.Join(d.Cmd, " ") != "yolo internal daemon wire-bridge" {
		t.Errorf("a local pack's host half, which only the user's own config selects, is refused: %+v, %v", d, err)
	}
	// The later pack holds the service, and its origin decides: a fetched one later than the
	// official is refused, a local one later than a fetched one is admitted.
	if _, err := Admit([]*packload.Pack{official, fetched}, "wire-bridge"); err == nil {
		t.Error("a fetched pack holding the service by the later-wins rule was admitted")
	}
	if _, err := Admit([]*packload.Pack{fetched, local}, "wire-bridge"); err != nil {
		t.Errorf("a local pack holding the service by the later-wins rule was refused: %v", err)
	}
}

// THE SERVICE'S RESTART POLICY RIDES THE ADMISSION: Admit carries the held service's
// `jail_daemon.restart` (HS-D28), "" when it declares none, which supervision reads as on-failure.
func TestAdmitCarriesTheServicesRestartPolicy(t *testing.T) {
	p := packFrom(t, "acme", `{"contributes": [{"kind": "service", "name": "acme-svc",
		"jail_daemon": {"cmd": ["acme-svc"], "restart": "no"},
		"host_daemon": {"cmd": ["yolo", "internal", "daemon", "acme-svc"]}},
		{"kind": "service", "name": "acme-worker", "host_daemon": {"cmd": ["yolo", "internal", "daemon", "acme-worker"]}}]}`, true)
	if d, err := Admit([]*packload.Pack{p}, "acme-svc"); err != nil || d.Restart != "no" {
		t.Errorf("Admit(acme-svc) = %+v, %v; want its declared restart \"no\"", d, err)
	}
	if d, err := Admit([]*packload.Pack{p}, "acme-worker"); err != nil || d.Restart != "" {
		t.Errorf("Admit(acme-worker) = %+v, %v; want no restart policy for a host-only service", d, err)
	}
}

// A host half must name `yolo`, and a service with no host half is named as such.
func TestAdmitRefusesAnArgvThatIsNotYoloAndAMissingHalf(t *testing.T) {
	odd := packFrom(t, "wire-bridge", fmt.Sprintf(bridgeManifest, `["/bin/sh", "-c", "true"]`), true)
	if _, err := Admit([]*packload.Pack{odd}, "wire-bridge"); err == nil || !strings.Contains(err.Error(), "must start `yolo`") {
		t.Errorf("a non-yolo argv: %v", err)
	}
	half := packFrom(t, "b", `{"contributes": [{"kind": "service", "name": "b", "jail_daemon": {"cmd": ["yolo-jaild", "b"]}}]}`, true)
	if _, err := Admit([]*packload.Pack{half}, "b"); err == nil || !strings.Contains(err.Error(), "declares no host half") {
		t.Errorf("a service with no host half: %v", err)
	}
}

// THE DISCLOSURE NAMES THE ROUTES THE AGENTS WERE POINTED AT (HS-D24): PointedAt reads each
// agent's provider environment, the derive's output, and names only the plan's addresses a value
// of it names. The composed provider table names every address the plan moved, so a pointer
// read out of the agent's whole environment (which carries the three wire tables since FT-D2)
// disclosed a route the service never opened. A port that only prefixes another is not named by
// it, a nil delivery counts for nothing, and a plan no agent was pointed into names every
// address rather than none.
func TestPointedAtNamesOnlyTheAddressesTheAgentsShapeNames(t *testing.T) {
	p := &Plan{Moved: map[string]string{"127.0.0.1:8214": "127.0.0.1:4313", "127.0.0.1:8215": "127.0.0.1:38913"}}
	claude := &packload.AgentDelivery{Agent: "claude", Shape: []agentenv.Var{
		{Key: "ANTHROPIC_BASE_URL", Value: "http://127.0.0.1:38913"},
		{Key: "ANTHROPIC_AUTH_TOKEN", Value: "tok"},
	}}
	if got := p.PointedAt(claude, nil); len(got) != 1 || got[0] != "127.0.0.1:38913" {
		t.Errorf("PointedAt(claude) = %v, want the one address claude's ANTHROPIC_BASE_URL names", got)
	}
	prefix := &packload.AgentDelivery{Agent: "copilot", Shape: []agentenv.Var{
		{Key: "COPILOT_PROVIDER_BASE_URL", Value: "http://127.0.0.1:43137"},
	}}
	if got := p.PointedAt(prefix); len(got) != 2 {
		t.Errorf("PointedAt(a port 127.0.0.1:4313 only prefixes) = %v, want every address, as for none named", got)
	}
	both := &packload.AgentDelivery{Agent: "copilot", Shape: []agentenv.Var{
		{Key: "COPILOT_PROVIDER_BASE_URL", Value: "http://127.0.0.1:4313/v1"},
	}}
	if got := p.PointedAt(claude, both); len(got) != 2 || got[0] != "127.0.0.1:38913" || got[1] != "127.0.0.1:4313" {
		t.Errorf("PointedAt(claude, copilot) = %v, want both agents' addresses, sorted", got)
	}
	if got := p.PointedAt(); len(got) != 2 {
		t.Errorf("PointedAt() = %v, want every address when no agent's environment names one", got)
	}
}

// NewPlan moves every address the service's adaptations declare to a port of its own, and the
// served set composes those addresses, so two launches never share a port.
func TestNewPlanMovesEveryDeclaredAddress(t *testing.T) {
	p := packFrom(t, "wire-bridge", fmt.Sprintf(bridgeManifest, `["yolo", "internal", "daemon", "wire-bridge"]`), true)
	d, err := Admit([]*packload.Pack{p}, "wire-bridge")
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewPlan([]*packload.Pack{p}, d)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewPlan([]*packload.Pack{p}, d)
	for _, hp := range []string{"127.0.0.1:8214", "127.0.0.1:8215"} {
		to := a.Moved[hp]
		if to == "" || to == hp || !strings.HasPrefix(to, "127.0.0.1:") {
			t.Errorf("%s moved to %q", hp, to)
		}
	}
	if a.Token == b.Token || len(a.Token) != 64 {
		t.Errorf("each launch mints its own 256-bit token: %q %q", a.Token, b.Token)
	}
	served := Served([]*Plan{a})
	if !served.Serves("wire-bridge") || served.ServedURL("http://127.0.0.1:8215") != "http://"+a.Moved["127.0.0.1:8215"] {
		t.Errorf("the served set does not compose the picked address")
	}
	if got := WithoutOverrides(map[string]string{"openai-responses->anthropic": "http://127.0.0.1:9999",
		"x->y": "http://h"}, []*packload.Pack{p}, []string{"wire-bridge"}); len(got) != 1 || got["x->y"] == "" {
		t.Errorf("the service's own overrides must be dropped, others kept: %v", got)
	}
}

// viaBridgeManifest is bridgeManifest with the service's via address, as packs/wire-bridge
// declares it, and a second service of the same pack that declares none.
const viaBridgeManifest = `{"name": "wire-bridge", "contributes": [
  {"kind": "adapter", "adapts": {"from": "openai", "to": "anthropic"}, "address": "http://127.0.0.1:8214"},
  {"kind": "service", "name": "wire-bridge", "endpoint": "wire-bridge.endpoint", "via_address": "http://127.0.0.1:8216",
   "jail_daemon": {"cmd": ["yolo-jaild", "wire-bridge"]},
   "host_daemon": {"cmd": ["yolo", "internal", "daemon", "wire-bridge"]}},
  {"kind": "service", "name": "wire-bridge-helper",
   "host_daemon": {"cmd": ["yolo", "internal", "daemon", "wire-bridge-helper"]}}]}`

// THE PLAN RESERVES THE VIA ADDRESS (docs/reference/host-notch-services.md HS-D30): NewPlan moves the
// service's declared `via_address` to a port of this launch's beside its adaptations, holds it from
// the pick (no other listener can be given it), and the served set rebinds a via base to it, so a
// profile's via names the port the host half listens on. Before it a macos-user launch that planned
// the bridge for an adapter pairing left another agent's via at 127.0.0.1:8216, which nothing
// reserved or served. Another service of the same pack, which serves no via, reserves none.
func TestNewPlanReservesTheServicesViaAddress(t *testing.T) {
	p := packFrom(t, "wire-bridge", viaBridgeManifest, true)
	packs := []*packload.Pack{p}
	d, err := Admit(packs, "wire-bridge")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := NewPlan(packs, d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plan.Release)
	picked := plan.Moved["127.0.0.1:8216"]
	if picked == "" || picked == "127.0.0.1:8216" || !strings.HasPrefix(picked, "127.0.0.1:") {
		t.Fatalf("the via address moved to %q, want a port this launch picked: %v", picked, plan.Moved)
	}
	if other, err := net.Listen("tcp", picked); err == nil {
		_ = other.Close()
		t.Errorf("another listener was given %s, the port the plan picked for the via address", picked)
	}
	if got := Served([]*Plan{plan}).ServedURL("http://127.0.0.1:8216"); got != "http://"+picked {
		t.Errorf("the served set rebinds the via base to %q, want http://%s", got, picked)
	}
	helper, err := Admit(packs, "wire-bridge-helper")
	if err != nil {
		t.Fatal(err)
	}
	hp, err := NewPlan(packs, helper)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hp.Release)
	if _, moved := hp.Moved["127.0.0.1:8216"]; moved {
		t.Errorf("a service that serves no via reserved the pack's via address: %v", hp.Moved)
	}
}

// A VIA ROUTE THE AGENT'S CONFIG FILE CARRIES IS A ROUTE THE PLAN NAMES (RoutedAt, RoutesAny): pi's
// via URL lives in its models.json, which no delivery's Shape holds, so the plan's address it
// names is named by the via URL; a URL on a port the address only prefixes is not.
func TestRoutedAtNamesTheAddressAViaURLNames(t *testing.T) {
	p := &Plan{Moved: map[string]string{"127.0.0.1:8214": "127.0.0.1:4313", "127.0.0.1:8216": "127.0.0.1:38913"}}
	if got := p.RoutedAt([]string{"http://127.0.0.1:38913/agent/pi"}); len(got) != 1 || got[0] != "127.0.0.1:38913" {
		t.Errorf("RoutedAt(pi's via URL) = %v, want the via address alone", got)
	}
	if !p.RoutesAny([]string{"http://127.0.0.1:38913/agent/pi"}) {
		t.Error("RoutesAny(pi's via URL) = false, want true")
	}
	if p.RoutesAny([]string{"http://127.0.0.1:43137/agent/pi"}) {
		t.Error("RoutesAny counted a URL on a port 127.0.0.1:4313 only prefixes")
	}
	if p.RoutesAny(nil, &packload.AgentDelivery{Agent: "copilot"}) {
		t.Error("RoutesAny counted an agent whose Shape names no address of the plan")
	}
}

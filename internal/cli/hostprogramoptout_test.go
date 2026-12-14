package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/hostpath"
	"github.com/mschulkind-oss/yolo-jail/internal/launchservice"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const optedOutProgram = `{"kind":"program","bin":"hubcli","via":"pack","from":"tools/hub","run":"hubcli"}`

func hostProgramOptoutFixture(t *testing.T, policy string, contributions ...string) (string, string) {
	t.Helper()
	_, briefing, cfgDest, _ := depGateFixtureWithConfig(t, contributions...)
	path := paths.UserConfigPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, strings.TrimSuffix(string(raw), "}")+`,"host_wrappers":false,"host_floor":`+policy+`}`)
	return briefing, cfgDest
}

// These commands must render a fresh host without installing a CLI intended only for jails.
func TestHostApplyAndCheckDepsRespectProgramFloorOptout(t *testing.T) {
	for _, policy := range []string{`false`, `{"gatepack":false}`, `{"*":false}`} {
		t.Run(policy, func(t *testing.T) {
			briefing, cfgDest := hostProgramOptoutFixture(t, policy, optedOutProgram)
			ran := watchInstalls(t, nil)
			for _, assert := range []bool{false, true} {
				rc, report := applyWith(t, assert, nil)
				if rc != 0 || strings.Contains(report, "MISSING") || strings.Contains(report, "Install it now") || strings.Contains(report, "not probed") {
					t.Errorf("host apply assert=%v rc=%d:\n%s", assert, rc, report)
				}
			}
			for _, dest := range []string{briefing, cfgDest} {
				if _, err := os.Stat(dest); err != nil {
					t.Errorf("apply did not render %s: %v", dest, err)
				}
			}
			rc, report := runCheckDepsT(t)
			if rc != 0 || strings.Contains(report, "MISSING") {
				t.Fatalf("check-deps rc=%d:\n%s", rc, report)
			}
			if len(*ran) != 0 {
				t.Fatalf("host installer ran: %v", *ran)
			}
			if _, err := os.Stat(filepath.Join(paths.HostFloorDir(), "bin", "hubcli")); !os.IsNotExist(err) {
				t.Fatalf("optout created host program: %v", err)
			}
		})
	}
}

func TestHostProgramFloorOptoutPreservesExplicitNeed(t *testing.T) {
	home, briefing, cfgDest, _ := depGateFixtureWithConfig(t, optedOutProgram, `{"kind":"program","bin":"requiredhost"}`)
	raw, _ := os.ReadFile(paths.UserConfigPath())
	writeFile(t, paths.UserConfigPath(), strings.TrimSuffix(string(raw), "}")+`,"host_floor":false,"host_wrappers":false}`)
	ran := watchInstalls(t, nil)
	rc, report := applyWith(t, true, nil)
	if rc != 1 || !strings.Contains(report, "requiredhost") || strings.Contains(report, "Install it now") {
		t.Fatalf("apply rc=%d:\n%s", rc, report)
	}
	wroteNothing(t, home, briefing, cfgDest, report)
	rc, report = runCheckDepsT(t)
	if rc != 1 || !strings.Contains(report, "requiredhost") {
		t.Fatalf("check-deps rc=%d:\n%s", rc, report)
	}
	if len(*ran) != 0 {
		t.Fatal(*ran)
	}
}

func TestHostProgramFloorOptoutStillValidatesRequestedNativeTarget(t *testing.T) {
	hostProgramOptoutFixture(t, `false`, optedOutProgram)
	ran := watchInstalls(t, nil)
	got := captureHostExec(t)
	var out bytes.Buffer
	rc := hostMain([]string{"--", "hubcli"}, io.Discard, &out, false, nil)
	if rc == 0 || got.target != "" || !strings.Contains(out.String(), "hubcli") {
		t.Fatalf("host target rc=%d exec=%s:\n%s", rc, got.target, out.String())
	}
	if len(*ran) != 0 {
		t.Fatal(*ran)
	}
}

func TestJailRunDoesNotAdmitProgramsThroughHostDependencyGate(t *testing.T) {
	hostProgramOptoutFixture(t, `false`, optedOutProgram)
	ran := watchInstalls(t, nil)
	prevProbe := hostDepProbe
	hostDepProbe = func(*packload.Pack, *hostpath.Launch) *hostDeps {
		t.Fatal("ordinary jail launch probed host program dependencies")
		return nil
	}
	t.Cleanup(func() { hostDepProbe = prevProbe })
	prev := launchRunPipeline
	called := false
	launchRunPipeline = func(o run.Options) int {
		called = true
		if strings.Join(o.Args, " ") != "hubcli --version" {
			t.Fatalf("jail argv: %v", o.Args)
		}
		return 0
	}
	t.Cleanup(func() { launchRunPipeline = prev })
	if rc := runRun([]string{"run", "--", "hubcli", "--version"}); rc != 0 || !called {
		t.Fatalf("runRun rc=%d called=%v", rc, called)
	}
	if len(*ran) != 0 {
		t.Fatal(*ran)
	}
}

// A host service must still use yolo's self executable; opting out cannot admit a native daemon.
func TestHostProgramFloorOptoutDoesNotChangeServiceExecutableAdmission(t *testing.T) {
	hostProgramOptoutFixture(t, `false`, optedOutProgram)
	p := &packload.Pack{Name: "local-service", Local: true, Decl: &packdecl.Manifest{}}
	for _, first := range []string{"hubcli", "yolo"} {
		p.Decl = &packdecl.Manifest{Contributes: []packdecl.Contribution{{Kind: packdecl.KindService, Name: "hub", HostDaemon: &packdecl.ServiceHostDaemon{Cmd: []string{first, "internal", "daemon", "hub"}}}}}
		got, err := launchservice.Admit([]*packload.Pack{p}, "hub")
		if first == "yolo" {
			if err != nil || got.Cmd[0] != "yolo" {
				t.Fatalf("self daemon not admitted: %+v %v", got, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "must start `yolo`") {
			t.Fatalf("native daemon admission changed: %v", err)
		}
	}
}

// Resolve the distributed pack from its store, not a developer checkout or a native install.
func TestHostProgramFloorOptoutWithFetchedPackAndNoLocalClone(t *testing.T) {
	repo := gitPackRepoWith(t, map[string]string{
		"pack.json":        `{"name":"hub","contributes":[` + optedOutProgram + `,` + gateConfigJSON + `]}`,
		"tools/hub/hubcli": "#!/bin/sh\nexit 0\n",
	})
	home := gitPackHome(t, "git+file://"+repo+"?ref=main", "")
	selectPacksWith(t, home, `{"source":"git+file://`+repo+`?ref=main","name":"hub"}`, `,"host_management":"own","host_floor":false,"host_wrappers":false`)
	installGitPack(t)
	// No origin checkout is needed after the pack has been fetched into yolo's store.
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}
	fakeBinDir(t, "apt")
	t.Setenv("YOLO_VERSION", "")
	os.Unsetenv("YOLO_VERSION")
	packs := selectConfiguredHostPacks().packs
	var fetched *packload.Pack
	for _, p := range packs {
		if p.Name == "hub" {
			fetched = p
		}
	}
	if fetched == nil || fetched.Local {
		t.Fatalf("fixture must resolve a fetched pack: %+v", packs)
	}
	if _, ok := hostLaunchPath().LookPath("hubcli"); ok == nil {
		t.Fatal("fixture unexpectedly has a native CLI")
	}
	ran := watchInstalls(t, nil)
	rc, report := applyWith(t, true, nil)
	if rc != 0 {
		t.Fatalf("host apply rc=%d:\n%s", rc, report)
	}
	if _, err := os.Stat(filepath.Join(home, ".gp", "settings.json")); err != nil {
		t.Fatalf("apply never rendered: %v", err)
	}
	rc, report = runCheckDepsT(t)
	if rc != 0 {
		t.Fatalf("check-deps rc=%d:\n%s", rc, report)
	}
	if len(*ran) != 0 {
		t.Fatal(*ran)
	}
}

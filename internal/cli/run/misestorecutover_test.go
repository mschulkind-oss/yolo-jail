//go:build linux

package run

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/storage"
)

func (o *Options) resolveLaunchMiseStore(rt string, out printer) (storage.MiseStoreResolution, error) {
	return o.resolveLaunchMiseStoreWithLive(rt, out, runtime.LiveSet{}, false)
}

func (o *Options) warnAttachMiseStoreMismatch(rt, cname string, out printer) {
	o.warnAttachMiseStoreMismatchWithMounts(rt, cname, "", false, out)
}

func evalTmpDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func setupRunMiseStoreHome(t *testing.T, toml string) string {
	t.Helper()
	home := evalTmpDir(t)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	if toml != "" {
		p := filepath.Join(home, ".config", "yolo-jail", "config.toml")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(toml), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func podmanFactsForRootless(rootless bool) *podmanFacts {
	f := &podmanFacts{parsed: true}
	f.info.Host.Security.Rootless = &rootless
	return f
}

func fakePodmanExec(psOut string, psErr error, inspectOut map[string]string) func([]string, string, []string, time.Duration) ExecResult {
	return func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		if len(argv) > 1 && argv[1] == "ps" {
			if psErr != nil {
				return ExecResult{Stderr: psErr.Error(), RC: 1, Ran: true}
			}
			return ExecResult{Stdout: psOut, Ran: true}
		}
		if len(argv) >= 5 && argv[1] == "inspect" {
			if argv[2] == "--format" && strings.Contains(argv[3], "{{.Name}}") {
				var lines []string
				for _, cname := range argv[4:] {
					out, ok := inspectOut[cname]
					if !ok {
						return ExecResult{Stderr: "no such container: " + cname, RC: 1, Ran: true}
					}
					lines = append(lines, cname+"\t"+out)
				}
				return ExecResult{Stdout: strings.Join(lines, "\n") + "\n", Ran: true}
			}
			cname := argv[len(argv)-1]
			if out, ok := inspectOut[cname]; ok {
				return ExecResult{Stdout: out, Ran: true}
			}
			return ExecResult{Stderr: "no such container", RC: 1, Ran: true}
		}
		return ExecResult{Ran: true}
	}
}

func TestResolveLaunchMiseStoreRootlessAndSetupRefusals(t *testing.T) {
	ext := filepath.Join(evalTmpDir(t), "yolo mise store")
	if err := os.MkdirAll(ext, 0o755); err != nil {
		t.Fatal(err)
	}
	setupRunMiseStoreHome(t, `mise_store = "`+ext+`"`+"\n")
	ws := evalTmpDir(t)

	probe := func(string) (storage.MiseStoreMountIdentity, error) {
		return storage.MiseStoreMountIdentity{MountPoint: "/mnt/data", FSType: "ext4"}, nil
	}

	// Supported: Linux rootless Podman.
	o := NewDefaultOptions()
	o.Workspace = ws
	o.IsMacOS = false
	o.podmanFacts = podmanFactsForRootless(true)
	o.MiseStoreMountProbe = probe
	o.Exec = fakePodmanExec("", nil, nil)
	o.Getenv = func(string) string { return "" }
	res, err := o.resolveLaunchMiseStore("podman", printer{})
	if err != nil {
		t.Fatalf("Linux rootless Podman resolveLaunchMiseStore: %v", err)
	}
	if !res.External || res.Path != ext {
		t.Fatalf("got %+v, want External=true Path=%q", res, ext)
	}
	if _, err := os.Stat(paths.GlobalMise()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("GlobalMise must not be created when mise_store is set, stat err=%v", err)
	}

	// Refused: Linux rootful Podman.
	oRootful := NewDefaultOptions()
	oRootful.Workspace = ws
	oRootful.IsMacOS = false
	oRootful.podmanFacts = podmanFactsForRootless(false)
	oRootful.MiseStoreMountProbe = probe
	oRootful.Exec = fakePodmanExec("", nil, nil)
	oRootful.Getenv = func(string) string { return "" }
	if _, err := oRootful.resolveLaunchMiseStore("podman", printer{}); err == nil || !strings.Contains(err.Error(), "rootful Linux Podman") {
		t.Fatalf("rootful Podman must refuse, got %v", err)
	}

	// Refused: macOS Podman Machine.
	oMacPodman := NewDefaultOptions()
	oMacPodman.Workspace = ws
	oMacPodman.IsMacOS = true
	oMacPodman.Getenv = func(string) string { return "" }
	if _, err := oMacPodman.resolveLaunchMiseStore("podman", printer{}); err == nil || !strings.Contains(err.Error(), "macOS Podman Machine") {
		t.Fatalf("macOS Podman must refuse, got %v", err)
	}

	// Refused: Apple Container.
	oAC := NewDefaultOptions()
	oAC.Workspace = ws
	oAC.IsMacOS = true
	oAC.Getenv = func(string) string { return "" }
	if _, err := oAC.resolveLaunchMiseStore("container", printer{}); err == nil || !strings.Contains(err.Error(), "apple-container-self") {
		t.Fatalf("Apple Container must refuse, got %v", err)
	}

	// Refused: macos-user (seatbelt-self / seatbelt-yolo-account).
	oSeatbelt := NewDefaultOptions()
	oSeatbelt.Getenv = func(string) string { return "" }
	if msg := oSeatbelt.refuseUnsupportedMiseStore("seatbelt-self"); !strings.Contains(msg, "seatbelt-self") || !strings.Contains(msg, "yolo config unset --user mise_store") {
		t.Fatalf("seatbelt-self must refuse, got %q", msg)
	}

	// Nested jail keeps /mise even when mise_store is set.
	oNested := NewDefaultOptions()
	oNested.Getenv = func(k string) string {
		if k == "YOLO_VERSION" {
			return "0.99.0"
		}
		return ""
	}
	resNested, err := oNested.resolveLaunchMiseStore("podman", printer{})
	if err != nil || resNested.Path != "/mise" || resNested.External {
		t.Fatalf("nested launch got %+v, %v; want /mise, External=false", resNested, err)
	}

	// Sealed build is never refused by refuseUnsupportedMiseStore.
	oSealed := NewDefaultOptions()
	oSealed.Sealed = true
	oSealed.Getenv = func(string) string { return "" }
	if msg := oSealed.refuseUnsupportedMiseStore("seatbelt-self"); msg != "" {
		t.Fatalf("sealed build must not be refused, got %q", msg)
	}
}

func TestLiveMiseStoreCutoverRefusalAndAttachWarning(t *testing.T) {
	ext := evalTmpDir(t)
	setupRunMiseStoreHome(t, `mise_store = "`+ext+`"`+"\n")
	ws := evalTmpDir(t)
	probe := func(string) (storage.MiseStoreMountIdentity, error) {
		return storage.MiseStoreMountIdentity{MountPoint: "/mnt/data", FSType: "ext4"}, nil
	}

	// Live container still mounts default GlobalMise while config points at ext -> refuse!
	o := NewDefaultOptions()
	o.Workspace = ws
	o.podmanFacts = podmanFactsForRootless(true)
	o.MiseStoreMountProbe = probe
	o.Getenv = func(string) string { return "" }
	o.Exec = fakePodmanExec("yolo-old-1234 running\n", nil, map[string]string{
		"yolo-old-1234": `[{"Destination":"/mise","Source":"` + paths.GlobalMise() + `","Type":"bind"}]`,
	})
	if _, err := o.resolveLaunchMiseStore("podman", printer{}); err == nil ||
		!strings.Contains(err.Error(), "mise_store cutover refused") ||
		!strings.Contains(err.Error(), "yolo-old-1234") {
		t.Fatalf("expected live cutover refusal naming container, got %v", err)
	}

	// Podman query failure while explicit mise_store is active -> fail closed!
	oFail := NewDefaultOptions()
	oFail.Workspace = ws
	oFail.podmanFacts = podmanFactsForRootless(true)
	oFail.MiseStoreMountProbe = probe
	oFail.Getenv = func(string) string { return "" }
	oFail.Exec = fakePodmanExec("", errors.New("podman socket unavailable"), nil)
	if _, err := oFail.resolveLaunchMiseStore("podman", printer{}); err == nil ||
		!strings.Contains(err.Error(), "cannot check running yolo containers") {
		t.Fatalf("expected fail-closed refusal on podman query failure, got %v", err)
	}

	// Attach mismatch emits visible disclosure warning without refusing.
	var buf bytes.Buffer
	out := o.pr(&buf)
	o.warnAttachMiseStoreMismatch("podman", "yolo-old-1234", out)
	if !strings.Contains(buf.String(), "differs from configured mise_store") ||
		!strings.Contains(buf.String(), "yolo-old-1234") {
		t.Fatalf("expected attach mismatch warning, got %q", buf.String())
	}

	// Switching back to default (unset mise_store) while a live container still mounts ext -> refuse!
	if err := os.Remove(filepath.Join(os.Getenv("HOME"), ".config", "yolo-jail", "config.toml")); err != nil {
		t.Fatal(err)
	}
	oBack := NewDefaultOptions()
	oBack.Workspace = ws
	oBack.podmanFacts = podmanFactsForRootless(true)
	oBack.Getenv = func(string) string { return "" }
	oBack.Exec = fakePodmanExec("yolo-ext-9999 running\n", nil, map[string]string{
		"yolo-ext-9999": `[{"Destination":"/mise","Source":"` + ext + `","Type":"bind"}]`,
	})
	if _, err := oBack.resolveLaunchMiseStore("podman", printer{}); err == nil ||
		!strings.Contains(err.Error(), "mise_store cutover refused") ||
		!strings.Contains(err.Error(), "yolo-ext-9999") {
		t.Fatalf("expected reverse cutover refusal when switching back to default, got %v", err)
	}
}

func TestCheckLiveMiseStoreCutoverIgnoresSealedBuildMise(t *testing.T) {
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sealedMise := filepath.Join(ws, ".yolo", "build-mise")
	o := NewDefaultOptions()
	o.Exec = fakePodmanExec("yolo-npm-resolve-abc running\n", nil, map[string]string{
		"yolo-npm-resolve-abc": `[{"Destination":"/mise","Source":"` + sealedMise + `","Type":"bind"}]`,
	})
	mismatches, err := CheckLiveMiseStoreCutover("podman", target, true, o.pruneRunFunc())
	if err != nil {
		t.Fatalf("CheckLiveMiseStoreCutover returned error for sealed build: %v", err)
	}
	if len(mismatches) != 0 {
		t.Fatalf("expected sealed build /mise to be ignored, got %+v", mismatches)
	}
}

func TestCheckLiveMiseStoreCutoverBatchesInspectAcrossContainers(t *testing.T) {
	ws := evalTmpDir(t)
	target := evalTmpDir(t)
	other := evalTmpDir(t)
	sealedMise := filepath.Join(ws, ".yolo", "build-mise")

	inspectOut := map[string]string{
		"yolo-match-1":  `[{"Destination":"/mise","Source":"` + target + `","Type":"bind"}]`,
		"yolo-sealed-2": `[{"Destination":"/mise","Source":"` + sealedMise + `","Type":"bind"}]`,
		"yolo-other-3":  `[{"Destination":"/mise","Source":"` + other + `","Type":"bind"}]`,
	}

	var inspectCalls int
	var psCalls int
	o := NewDefaultOptions()
	baseExec := fakePodmanExec(
		"yolo-match-1 running\nyolo-sealed-2 running\nyolo-other-3 running\n",
		nil,
		inspectOut,
	)
	o.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
		if len(argv) > 1 && argv[1] == "ps" {
			psCalls++
		}
		if len(argv) > 1 && argv[1] == "inspect" {
			inspectCalls++
		}
		return baseExec(argv, dir, env, timeout)
	}

	// All matching + sealed build-mise -> 0 mismatches, 1 inspect call.
	liveMatching := runtime.LiveSet{
		Known: true,
		Names: map[string]struct{}{
			"yolo-match-1":  {},
			"yolo-sealed-2": {},
		},
	}
	mismatches, err := checkLiveMiseStoreCutoverWithLive("podman", target, true, o.pruneRunFunc(), liveMatching)
	if err != nil {
		t.Fatalf("checkLiveMiseStoreCutoverWithLive returned error: %v", err)
	}
	if len(mismatches) != 0 {
		t.Fatalf("expected no mismatches, got %+v", mismatches)
	}
	if inspectCalls != 1 {
		t.Fatalf("expected 1 batched podman inspect call, got %d", inspectCalls)
	}
	if psCalls != 0 {
		t.Fatalf("expected 0 podman ps calls when live set is pre-supplied, got %d", psCalls)
	}

	// Mix of matching, sealed build-mise, and mismatched container via CheckLiveMiseStoreCutover -> 1 inspect call, 1 mismatch.
	inspectCalls = 0
	mismatches, err = CheckLiveMiseStoreCutover("podman", target, true, o.pruneRunFunc())
	if err != nil {
		t.Fatalf("CheckLiveMiseStoreCutover returned error: %v", err)
	}
	if inspectCalls != 1 {
		t.Fatalf("expected 1 batched podman inspect call, got %d", inspectCalls)
	}
	if len(mismatches) != 1 || mismatches[0].Container != "yolo-other-3" || mismatches[0].LivePath != other {
		t.Fatalf("expected single mismatch for yolo-other-3 (%s), got %+v", other, mismatches)
	}
}

func TestCheckLiveMiseStoreCutoverBatchFallbackOnDisappearedContainer(t *testing.T) {
	target := evalTmpDir(t)
	other := evalTmpDir(t)

	// yolo-gone-1 was listed in ps/live, but disappeared before inspect.
	inspectOut := map[string]string{
		"yolo-live-2": `[{"Destination":"/mise","Source":"` + other + `","Type":"bind"}]`,
	}
	o := NewDefaultOptions()
	o.Exec = fakePodmanExec("", nil, inspectOut)

	live := runtime.LiveSet{
		Known: true,
		Names: map[string]struct{}{
			"yolo-gone-1": {},
			"yolo-live-2": {},
		},
	}

	// STR-D5: when externalOrPinned is true, a disappeared container fails closed.
	if _, err := checkLiveMiseStoreCutoverWithLive("podman", target, true, o.pruneRunFunc(), live); err == nil ||
		!strings.Contains(err.Error(), "cannot inspect /mise mount on running container yolo-gone-1") {
		t.Fatalf("expected fail-closed error for disappeared container, got %v", err)
	}

	// When externalOrPinned is false, fallback still inspects remaining containers and catches mismatches.
	mismatches, err := checkLiveMiseStoreCutoverWithLive("podman", target, false, o.pruneRunFunc(), live)
	if err != nil {
		t.Fatalf("expected no error when externalOrPinned=false, got %v", err)
	}
	if len(mismatches) != 1 || mismatches[0].Container != "yolo-live-2" {
		t.Fatalf("expected mismatch for yolo-live-2, got %+v", mismatches)
	}
}

func TestResolveLaunchMiseStoreWithLiveBatchesInspect(t *testing.T) {
	ext := evalTmpDir(t)
	setupRunMiseStoreHome(t, `mise_store = "`+ext+`"`+"\n")
	ws := evalTmpDir(t)
	probe := func(string) (storage.MiseStoreMountIdentity, error) {
		return storage.MiseStoreMountIdentity{MountPoint: "/mnt/data", FSType: "ext4"}, nil
	}

	var inspectCalls, psCalls int
	baseExec := fakePodmanExec("", nil, map[string]string{
		"yolo-a-1": `[{"Destination":"/mise","Source":"` + ext + `","Type":"bind"}]`,
		"yolo-b-2": `[{"Destination":"/mise","Source":"` + ext + `","Type":"bind"}]`,
	})
	o := NewDefaultOptions()
	o.Workspace = ws
	o.podmanFacts = podmanFactsForRootless(true)
	o.MiseStoreMountProbe = probe
	o.Getenv = func(string) string { return "" }
	o.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
		if len(argv) > 1 && argv[1] == "ps" {
			psCalls++
		}
		if len(argv) > 1 && argv[1] == "inspect" {
			inspectCalls++
		}
		return baseExec(argv, dir, env, timeout)
	}

	res, err := o.resolveLaunchMiseStoreWithLive("podman", printer{}, runtime.LiveSet{
		Known: true,
		Names: map[string]struct{}{
			"yolo-a-1": {},
			"yolo-b-2": {},
		},
	}, true)
	if err != nil {
		t.Fatalf("resolveLaunchMiseStoreWithLive returned error: %v", err)
	}
	if res.Path != ext || !res.External {
		t.Fatalf("got %+v, want External=true Path=%q", res, ext)
	}
	if psCalls != 0 {
		t.Fatalf("expected 0 ps calls with hasLive=true, got %d", psCalls)
	}
	if inspectCalls != 1 {
		t.Fatalf("expected 1 batched podman inspect call, got %d", inspectCalls)
	}
}

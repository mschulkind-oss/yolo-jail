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

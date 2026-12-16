package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/hostwrap"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestHostShareRefreshAtomicOnLaunchAndPreservesPreviousOnFailure(t *testing.T) {
	home := floortest.ResolvedTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	t.Chdir(t.TempDir())

	packDir := filepath.Join(floortest.ResolvedTemp(t), "sharepack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// host_wrapper = false -> shared without shim
	if err := os.WriteFile(filepath.Join(packDir, "pack.json"), []byte(`{"name":"sharepack","contributes":[
	  {"kind":"program","bin":"sharecli","via":"npm","package":"sharecli-pkg","host_wrapper":false}
	]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	userCfg(t, home, `{"host_management":"own","packs":["file://`+packDir+`"]}`)

	dist := floortest.NewDist(t)
	dist.Publish("sharecli-pkg", "1.0.0", "bin=sharecli")
	t.Setenv("npm_config_registry", dist.URL+"/npm/")

	origFloor := newHostFloor
	t.Cleanup(func() { newHostFloor = origFloor })
	newHostFloor = func(outWriter io.Writer, progs []hostfloor.Program) *hostfloor.Floor {
		return &hostfloor.Floor{
			Dir:  paths.HostFloorDir(),
			GOOS: dist.GOOS, GOARCH: dist.GOARCH,
			Node: hostfloor.NodeDist{
				BaseURL: dist.URL,
				Shipped: floortest.Shipped,
				Pinned:  map[string]string{dist.Platform: dist.SHA256},
			},
			Environ: append(os.Environ(), dist.Environ()...),
			Home:    home,
			Out:     outWriter,
		}
	}

	pack, probs := packload.LoadDir(packDir, "sharepack")
	if len(probs) > 0 {
		t.Fatalf("LoadDir: %v", probs)
	}
	packs := []*packload.Pack{pack}

	// First jail launch: stages sharecli atomically into host-floor/bin/sharecli.
	var stderr bytes.Buffer
	refreshHostSharedProgramsForLaunch(packs, nil, &stderr)

	launcher := filepath.Join(paths.HostFloorDir(), "bin", "sharecli")
	firstBytes, err := os.ReadFile(launcher)
	if err != nil {
		t.Fatalf("expected host-staged binary at %s: %v\nstderr:\n%s", launcher, err, stderr.String())
	}
	// Ensure no leftover temp files in host-floor/bin/.
	entries, err := os.ReadDir(filepath.Dir(launcher))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("leftover temp file in host-floor/bin: %s", e.Name())
		}
	}

	// Second jail launch where the build failed (delivered[bin].Key == ""):
	// previous host binary must remain untouched.
	stderr.Reset()
	refreshHostSharedProgramsForLaunch(packs, map[string]entrypoint.ForkDelivery{
		"sharecli": {Reason: "simulated build failure"},
	}, &stderr)

	afterFailBytes, err := os.ReadFile(launcher)
	if err != nil {
		t.Fatalf("expected previous host-staged binary to survive failed build: %v", err)
	}
	if string(afterFailBytes) != string(firstBytes) {
		t.Errorf("host-staged binary changed after failed build:\nbefore: %q\nafter:  %q", firstBytes, afterFailBytes)
	}

	// Third jail launch where Floor.Ensure fails mid-install:
	// previous host binary must remain untouched.
	newHostFloor = func(outWriter io.Writer, progs []hostfloor.Program) *hostfloor.Floor {
		return &hostfloor.Floor{
			Dir:  paths.HostFloorDir(),
			GOOS: dist.GOOS, GOARCH: dist.GOARCH,
			Node: hostfloor.NodeDist{
				BaseURL: "http://127.0.0.1:1",
				Shipped: floortest.Shipped,
				Pinned:  map[string]string{dist.Platform: dist.SHA256},
			},
			Environ:      []string{"npm_config_registry=http://127.0.0.1:1"},
			Home:         home,
			Out:          outWriter,
			ManualUpdate: true,
		}
	}
	dist.Publish("sharecli-pkg", "2.0.0", "bin=sharecli")
	stderr.Reset()
	refreshHostSharedProgramsForLaunch(packs, nil, &stderr)
	afterErrBytes, err := os.ReadFile(launcher)
	if err != nil {
		t.Fatalf("expected previous host-staged binary to survive Ensure error: %v", err)
	}
	if string(afterErrBytes) != string(firstBytes) {
		t.Errorf("host-staged binary changed after Ensure error")
	}
}

func TestHostStatusReportsSharingModesAndStaleShims(t *testing.T) {
	home := floortest.ResolvedTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	t.Chdir(t.TempDir())

	packDir := filepath.Join(floortest.ResolvedTemp(t), "statuspack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "pack.json"), []byte(`{"name":"statuspack","contributes":[
	  {"kind":"program","bin":"withshim","via":"npm","package":"withshim-pkg"},
	  {"kind":"program","bin":"withoutshim","via":"npm","package":"withoutshim-pkg","host_wrapper":false}
	]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	userCfg(t, home, `{"host_management":"own","packs":["file://`+packDir+`"]}`)

	// Seed a stale shim for withoutshim (mode is shared without shim) and an orphan shim.
	wrapDir := paths.WrapDirUnder(home)
	if err := os.MkdirAll(wrapDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wrapDir, "withoutshim"), []byte(hostwrap.BodyFor("/nonexistent/yolo", "withoutshim")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wrapDir, "orphancli"), []byte(hostwrap.BodyFor("/nonexistent/yolo", "orphancli")), 0o755); err != nil {
		t.Fatal(err)
	}

	var out, errw bytes.Buffer
	rc := hostMain([]string{"status"}, &out, &errw, false, nil)
	if rc != 0 {
		t.Fatalf("yolo host status rc = %d, stderr:\n%s", rc, errw.String())
	}
	got := out.String()
	for _, want := range []string{
		"withshim (statuspack): shared with shim (default:",
		"withoutshim (statuspack): shared without shim (manifest flag: host_wrapper = false)",
		"stale shim",
		"orphancli",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("yolo host status missing %q\nfull output:\n%s", want, got)
		}
	}

	// Verify not shared mode when host_floor excludes the pack and host_wrapper = false.
	pack2Dir := filepath.Join(floortest.ResolvedTemp(t), "nosharepack")
	if err := os.MkdirAll(pack2Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack2Dir, "pack.json"), []byte(`{"name":"nosharepack","contributes":[
	  {"kind":"program","bin":"nosharecli","via":"npm","package":"noshare-pkg","host_wrapper":false}
	]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	userCfg(t, home, `{"host_management":"own","host_floor":{"nosharepack":false},"packs":["file://`+pack2Dir+`"]}`)

	out.Reset()
	errw.Reset()
	if rc := hostMain([]string{"status"}, &out, &errw, false, nil); rc != 0 {
		t.Fatalf("yolo host status (not shared) rc = %d, stderr:\n%s", rc, errw.String())
	}
	if !strings.Contains(out.String(), "nosharecli (nosharepack): not shared (user map: host_floor.nosharepack = false)") {
		t.Errorf("expected not shared mode with user map reason, got:\n%s", out.String())
	}
}

package check

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/hostwrap"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestHostFloorReportsSharingModeAndStaleShim(t *testing.T) {
	home := floortest.ResolvedTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	os.Unsetenv("YOLO_VERSION")

	cfg := filepath.Join(home, ".config", "yolo-jail", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("host_management = \"own\"\n[host_floor]\nnosharepack = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	packDir := filepath.Join(floortest.ResolvedTemp(t), "sharepack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "pack.json"), []byte(`{"name":"sharepack","contributes":[
	  {"kind":"program","bin":"withshim","via":"npm","package":"withshim-pkg"},
	  {"kind":"program","bin":"withoutshim","via":"npm","package":"withoutshim-pkg","host_wrapper":false}
	]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p1, probs := packload.LoadDir(packDir, "sharepack")
	if len(probs) > 0 {
		t.Fatalf("LoadDir sharepack: %v", probs)
	}

	pack2Dir := filepath.Join(floortest.ResolvedTemp(t), "nosharepack")
	if err := os.MkdirAll(pack2Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack2Dir, "pack.json"), []byte(`{"name":"nosharepack","contributes":[
	  {"kind":"program","bin":"nosharecli","via":"npm","package":"noshare-pkg","host_wrapper":false}
	]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p2, probs := packload.LoadDir(pack2Dir, "nosharepack")
	if len(probs) > 0 {
		t.Fatalf("LoadDir nosharepack: %v", probs)
	}

	// Place a stale shim for withoutshim in bin/wrap/.
	wrapDir := paths.WrapDirUnder(home)
	if err := os.MkdirAll(wrapDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wrapDir, "withoutshim"), []byte(hostwrap.BodyFor("/nonexistent/yolo", "withoutshim")), 0o755); err != nil {
		t.Fatal(err)
	}

	dist := floortest.NewDist(t)
	floor := &hostfloor.Floor{
		Dir: paths.HostFloorDir(), GOOS: dist.GOOS, GOARCH: dist.GOARCH,
		Node: hostfloor.NodeDist{BaseURL: dist.URL, Shipped: floortest.Shipped,
			Pinned: map[string]string{dist.Platform: dist.SHA256}},
		Environ: append(os.Environ(), dist.Environ()...),
		Home:    home,
		Root:    checkLoaderRoot(t),
		Include: func(pack string) bool { return pack != "nosharepack" },
	}

	o := &Options{Getenv: func(k string) string {
		if k == "PATH" {
			return "/usr/bin:/bin"
		}
		return ""
	}}
	o.selectedPacks, o.selectedPacksKnown = []*packload.Pack{p1, p2}, true
	o.HostFloor = func([]hostfloor.Program) *hostfloor.Floor { return floor }

	var buf bytes.Buffer
	r := newReporter(&buf, false)
	o.sectionHostFloor(r)

	out := buf.String()
	for _, want := range []string{
		"withshim: sharing mode: shared with shim (default:",
		"withoutshim: sharing mode: shared without shim (manifest flag: host_wrapper = false)",
		"nosharecli: sharing mode: not shared (user map: host_floor.nosharepack = false)",
		"withoutshim: stale shim at",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("sectionHostFloor missing %q\nfull output:\n%s", want, out)
		}
	}
	if r.warned == 0 {
		t.Errorf("expected stale shim warning, got warned=0\n%s", out)
	}
}

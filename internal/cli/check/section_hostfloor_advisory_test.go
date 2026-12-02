package check

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// section_hostfloor_advisory_test.go pins docs/reference/mcp-configuration.md MC-D1's host-side
// advisory minimum version warnings in sectionHostFloor (both floor-managed and PATH-managed).

func advisoryFloorFixture(t *testing.T, userConfig, publishedVersion string) (*Options, *hostfloor.Floor, *floortest.Dist, string) {
	t.Helper()
	home := floortest.ResolvedTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	os.Unsetenv("YOLO_VERSION")

	cfg := filepath.Join(home, ".config", "yolo-jail", "config.jsonc")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte(userConfig), 0o644); err != nil {
		t.Fatal(err)
	}

	packDir := filepath.Join(floortest.ResolvedTemp(t), "pi-fixture")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	const manifest = `
name = "pi-fixture"
advisory_min_versions = { pi = { version = "0.99.0", reason = "older pi releases have no built-in MCP client reading ~/.pi/agent/mcp.json" } }

[[program]]
bin = "pi"
via = "npm"
package = "@earendil-works/pi-coding-agent"
probe_args = ["--version", "-v"]
`
	if err := os.WriteFile(filepath.Join(packDir, "pack.toml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	pack, problems := packload.LoadDir(packDir, "pi-fixture")
	if len(problems) > 0 {
		t.Fatalf("fixture pack: %v", problems)
	}

	handBin := filepath.Join(home, "bin")
	if err := os.MkdirAll(handBin, 0o755); err != nil {
		t.Fatal(err)
	}
	pathPi := filepath.Join(handBin, "pi")
	if err := os.WriteFile(pathPi, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	dist := floortest.NewDist(t)
	if publishedVersion != "" {
		dist.Publish("@earendil-works/pi-coding-agent", publishedVersion, "bin=pi")
	}
	root := checkLoaderRoot(t)
	floor := &hostfloor.Floor{
		Dir: paths.HostFloorDir(), GOOS: dist.GOOS, GOARCH: dist.GOARCH,
		Node: hostfloor.NodeDist{BaseURL: dist.URL, Shipped: floortest.Shipped,
			Pinned: map[string]string{dist.Platform: dist.SHA256}},
		Environ: append(os.Environ(), dist.Environ()...),
		Home:    home,
		Root:    root,
	}
	o := &Options{Getenv: func(k string) string {
		if k == "PATH" {
			return handBin + string(os.PathListSeparator) + "/usr/bin:/bin"
		}
		return ""
	}}
	o.selectedPacks, o.selectedPacksKnown = []*packload.Pack{pack}, true
	o.HostFloor = func([]hostfloor.Program) *hostfloor.Floor { return floor }
	return o, floor, dist, pathPi
}

func TestSectionHostFloorWarnsWhenFloorCopyBelowAdvisoryMinVersion(t *testing.T) {
	t.Run("below advisory floor under host_management own", func(t *testing.T) {
		o, floor, _, _ := advisoryFloorFixture(t, `{"host_management":"own"}`, "0.98.0")
		prog := hostfloor.Program{Pack: "pi-fixture", Install: o.selectedPacks[0].Decl.InstallContributions()[0]}
		if _, _, err := floor.Ensure(context.Background(), prog); err != nil {
			t.Fatalf("Ensure: %v", err)
		}

		var buf bytes.Buffer
		r := newReporter(&buf, false)
		o.sectionHostFloor(r)
		got := buf.String()

		if r.warned != 1 || r.failed != 0 {
			t.Fatalf("warned=%d failed=%d, want 1/0:\n%s", r.warned, r.failed, got)
		}
		for _, want := range []string{
			"0.98.0",
			"0.99.0",
			"no built-in MCP client",
			"yolo host -- pi",
			"yolo host apply --assert",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("missing %q in output:\n%s", want, got)
			}
		}
	})

	t.Run("below advisory floor under default host_management", func(t *testing.T) {
		o, floor, _, _ := advisoryFloorFixture(t, `{}`, "0.98.5")
		prog := hostfloor.Program{Pack: "pi-fixture", Install: o.selectedPacks[0].Decl.InstallContributions()[0]}
		if _, _, err := floor.Ensure(context.Background(), prog); err != nil {
			t.Fatalf("Ensure: %v", err)
		}

		var buf bytes.Buffer
		r := newReporter(&buf, false)
		o.sectionHostFloor(r)
		got := buf.String()

		if r.warned != 1 || r.failed != 0 {
			t.Fatalf("warned=%d failed=%d, want 1/0:\n%s", r.warned, r.failed, got)
		}
		if !strings.Contains(got, "yolo host -- pi") {
			t.Errorf("missing update command in output:\n%s", got)
		}
	})

	t.Run("at advisory floor is silent", func(t *testing.T) {
		o, floor, _, _ := advisoryFloorFixture(t, `{"host_management":"own"}`, "0.99.0")
		prog := hostfloor.Program{Pack: "pi-fixture", Install: o.selectedPacks[0].Decl.InstallContributions()[0]}
		if _, _, err := floor.Ensure(context.Background(), prog); err != nil {
			t.Fatalf("Ensure: %v", err)
		}

		var buf bytes.Buffer
		r := newReporter(&buf, false)
		o.sectionHostFloor(r)
		if r.warned != 0 {
			t.Fatalf("at advisory floor should not warn, got warned=%d:\n%s", r.warned, buf.String())
		}
	})

	t.Run("above advisory floor is silent", func(t *testing.T) {
		o, floor, _, _ := advisoryFloorFixture(t, `{"host_management":"own"}`, "0.100.2")
		prog := hostfloor.Program{Pack: "pi-fixture", Install: o.selectedPacks[0].Decl.InstallContributions()[0]}
		if _, _, err := floor.Ensure(context.Background(), prog); err != nil {
			t.Fatalf("Ensure: %v", err)
		}

		var buf bytes.Buffer
		r := newReporter(&buf, false)
		o.sectionHostFloor(r)
		if r.warned != 0 {
			t.Fatalf("above advisory floor should not warn, got warned=%d:\n%s", r.warned, buf.String())
		}
	})
}

func TestSectionHostFloorWarnsWhenPathCopyBelowAdvisoryMinVersion(t *testing.T) {
	t.Run("PATH copy below advisory floor warns with npm install -g", func(t *testing.T) {
		o, floor, _, pathPi := advisoryFloorFixture(t, `{}`, "")
		floor.Include = func(string) bool { return false } // outside the floor

		var gotArgv []string
		o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
			gotArgv = append([]string(nil), argv...)
			return ExecResult{Ran: true, RC: 0, Stdout: "pi 0.98.0\n"}
		}

		var buf bytes.Buffer
		r := newReporter(&buf, false)
		o.sectionHostFloor(r)
		got := buf.String()

		if len(gotArgv) != 2 || gotArgv[0] != pathPi || gotArgv[1] != "--version" {
			t.Fatalf("Exec argv = %q, want [%s --version]", gotArgv, pathPi)
		}
		if r.warned != 1 || r.failed != 0 {
			t.Fatalf("warned=%d failed=%d, want 1/0:\n%s", r.warned, r.failed, got)
		}
		for _, want := range []string{
			"0.98.0",
			"0.99.0",
			"no built-in MCP client",
			"npm install -g @earendil-works/pi-coding-agent@latest",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("missing %q in output:\n%s", want, got)
			}
		}
	})

	t.Run("PATH copy at or above advisory floor is silent", func(t *testing.T) {
		o, floor, _, _ := advisoryFloorFixture(t, `{}`, "")
		floor.Include = func(string) bool { return false }
		o.Exec = func([]string, string, []string, time.Duration) ExecResult {
			return ExecResult{Ran: true, RC: 0, Stdout: "0.99.2\n"}
		}

		var buf bytes.Buffer
		r := newReporter(&buf, false)
		o.sectionHostFloor(r)
		if r.warned != 0 {
			t.Fatalf("expected silent when PATH copy meets floor, got warned=%d:\n%s", r.warned, buf.String())
		}
	})

	t.Run("PATH copy probe timeout, error, or unparseable is silent", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			res  ExecResult
		}{
			{"timeout", ExecResult{Ran: true, Timeout: true}},
			{"nonzero exit", ExecResult{Ran: true, RC: 1, Stdout: "0.50.0"}},
			{"unparseable", ExecResult{Ran: true, RC: 0, Stdout: "commit 111111111111\n"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				o, floor, _, _ := advisoryFloorFixture(t, `{}`, "")
				floor.Include = func(string) bool { return false }
				o.Exec = func([]string, string, []string, time.Duration) ExecResult { return tc.res }

				var buf bytes.Buffer
				r := newReporter(&buf, false)
				o.sectionHostFloor(r)
				if r.warned != 0 {
					t.Fatalf("expected silent on %s, got warned=%d:\n%s", tc.name, r.warned, buf.String())
				}
			})
		}
	})

	t.Run("PATH copy absent does not probe or warn", func(t *testing.T) {
		o, floor, _, pathPi := advisoryFloorFixture(t, `{}`, "")
		floor.Include = func(string) bool { return false }
		if err := os.Remove(pathPi); err != nil {
			t.Fatal(err)
		}
		probed := false
		o.Exec = func([]string, string, []string, time.Duration) ExecResult {
			probed = true
			return ExecResult{Ran: true, RC: 0, Stdout: "0.50.0"}
		}

		var buf bytes.Buffer
		r := newReporter(&buf, false)
		o.sectionHostFloor(r)
		if probed {
			t.Fatal("Exec was called even though pi is absent from PATH")
		}
		if r.warned != 0 {
			t.Fatalf("expected silent when absent from PATH, got warned=%d:\n%s", r.warned, buf.String())
		}
	})
}

func TestShippedPiPackDeclaresAdvisoryMinVersionAndRetire(t *testing.T) {
	p := shippedPiPack(t)
	installs, _ := p.HonoredInstalls()
	var found bool
	for _, in := range installs {
		if in.Bin == "pi" {
			found = true
			if in.AdvisoryMinVersion == nil {
				t.Fatal("shipped pi pack declares no advisory_min_versions entry for pi")
			}
			if in.AdvisoryMinVersion.Version != "0.99.0" {
				t.Errorf("pi advisory_min_versions.version = %q, want 0.99.0", in.AdvisoryMinVersion.Version)
			}
			if strings.TrimSpace(in.AdvisoryMinVersion.Reason) == "" {
				t.Error("pi advisory_min_versions.reason is empty")
			}
		}
	}
	if !found {
		t.Fatal("shipped pi pack declares no pi program")
	}
}

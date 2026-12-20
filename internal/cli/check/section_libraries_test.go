package check

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/reporoot"
)

func TestClassifyPackageLibraries(t *testing.T) {
	entries := []packageLibrary{
		{Package: "zbar", StorePath: "/nix/store/zbar-lib", Soname: "libzbar.so"},
		{Package: "zbar", StorePath: "/nix/store/zbar-lib", Soname: "libzbar.so"},
		{Package: "zlib", StorePath: "/nix/store/user-zlib", Soname: "libz.so.1"},
		{Package: "foo", StorePath: "/nix/store/foo", Soname: "libfoo.so"},
	}
	got := classifyPackageLibraries(entries, map[string]string{"libzbar.so": "/nix/store/zbar-lib/lib/libzbar.so", "libz.so.1": "/nix/store/core-zlib/lib/libz.so.1"})
	want := []string{"linked", "shadowed", "missing"}
	var statuses []string
	for _, finding := range got {
		statuses = append(statuses, finding.Status)
	}
	if !reflect.DeepEqual(statuses, want) {
		t.Fatalf("classifications = %+v", got)
	}
	// A common path prefix is not ownership of the selected output.
	if got := classifyPackageLibraries(entries[:1], map[string]string{"libzbar.so": "/nix/store/zbar-lib-other/lib/libzbar.so"}); got[0].Status != "shadowed" {
		t.Fatal(got)
	}
}

func librarySnapshot(t *testing.T, root string) []string {
	t.Helper()
	var snapshot []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		target := ""
		body := ""
		if info.Mode()&os.ModeSymlink != 0 {
			target, err = os.Readlink(path)
		} else if info.Mode().IsRegular() {
			var b []byte
			b, err = os.ReadFile(path)
			body = string(b)
		}
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		snapshot = append(snapshot, fmt.Sprintf("%s %s %d %d %s %q", rel, info.Mode(), info.Size(), info.ModTime().UnixNano(), target, body))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func libraryFixture(t *testing.T) (run.PackageLibraries, string) {
	t.Helper()
	root := canonicalTempDir(t)
	result := run.PackageLibraries{FarmPath: filepath.Join(root, "image")}
	for _, pkg := range []string{"zbar", "zlib", "foo", "coreutils", "gtk4.dev"} {
		path := filepath.Join(root, pkg)
		must(t, os.MkdirAll(path, 0755))
		result.Outputs = append(result.Outputs, run.PackageLibraryOutput{Package: pkg, StorePath: path})
		if pkg == "coreutils" {
			must(t, os.MkdirAll(filepath.Join(path, "bin"), 0755))
			must(t, os.WriteFile(filepath.Join(path, "bin", "coreutils"), []byte("binary fixture"), 0755))
			continue
		}
		if pkg == "gtk4.dev" {
			must(t, os.MkdirAll(filepath.Join(path, "lib", "pkgconfig"), 0755))
			must(t, os.WriteFile(filepath.Join(path, "lib", "pkgconfig", "gtk4.pc"), []byte("headers-only fixture"), 0644))
			continue
		}
		must(t, os.MkdirAll(filepath.Join(path, "lib"), 0755))
		must(t, os.WriteFile(filepath.Join(path, "lib", "lib"+pkg+".so"), []byte("fixture"), 0644))
	}
	must(t, os.MkdirAll(filepath.Join(result.FarmPath, "lib"), 0755))
	must(t, os.Symlink(filepath.Join(root, "zbar", "lib", "libzbar.so"), filepath.Join(result.FarmPath, "lib", "libzbar.so")))
	must(t, os.Symlink("/nix/store/core/lib/libzlib.so", filepath.Join(result.FarmPath, "lib", "libzlib.so")))
	result.Outputs = append(result.Outputs, result.Outputs[0])
	return result, root
}

func libraryCheckOptions(t *testing.T, out *bytes.Buffer, root string) Options {
	t.Helper()
	o := baseOptions(t, out)
	o.RepoRoot = func() (reporoot.Resolution, bool) {
		return reporoot.Resolution{Root: root, Source: reporoot.FromEnv}, true
	}
	o.PathExists = func(string) bool { return true }
	o.Getenv = func(k string) string {
		if k == "YOLO_VERSION" {
			return "test"
		}
		return ""
	}
	o.LookPath = func(name string) (string, bool) {
		switch name {
		case "podman", "nix", "python3":
			return "/bin/" + name, true
		}
		return "", false
	}
	podmanAnswers(&o, ExecResult{Ran: true, Stdout: "{}"})
	o.Exec = fakeExec(map[string]ExecResult{"podman --version": {Ran: true, Stdout: "podman version 5.0.0"}, "nix --version": {Ran: true, Stdout: "nix (Nix) 2.30.0"}, "nix config show": {Ran: true}, "python3": {Ran: true, Stdout: "ok"}, "podman images": {Ran: true}, "podman ps": {Ran: true}})
	// The actual config file pins the production call site, not just the section helper.
	must(t, os.WriteFile(filepath.Join(o.Workspace, "yolo-jail.toml"), []byte("[install]\nnix = [\"zbar\", \"zlib\", \"foo\", \"coreutils\", \"gtk4.dev\", \"zbar\"]\n"), 0644))
	o.MiseNode = func() string { return "" }
	o.BuildImage = func(string, []any) (string, []string) { t.Fatal("--no-build invoked a build"); return "", nil }
	return o
}

func TestCheckPackageLibraries(t *testing.T) {
	result, root := libraryFixture(t)
	before := librarySnapshot(t, root)
	cfg := jsonx.NewOrderedMap()
	install := jsonx.NewOrderedMap()
	install.Set("nix", []any{"zbar", "zlib", "foo", "coreutils", "gtk4.dev", "zbar"})
	cfg.Set("install", install)
	for _, format := range []string{"text", "json"} {
		var out bytes.Buffer
		o := libraryCheckOptions(t, &out, root)
		o.Format = format
		called := 0
		o.ResolvePackageLibraries = func(repo string, pkgs []any) (run.PackageLibraries, error) {
			called++
			if repo != root || len(pkgs) != 6 {
				t.Fatalf("resolver args: %q %v", repo, pkgs)
			}
			return result, nil
		}
		if rc := Check(o); rc != 0 {
			t.Fatalf("warnings changed exit to %d:\n%s", rc, &out)
		}
		if called != 1 {
			t.Fatalf("resolver called %d times", called)
		}
		if format == "json" {
			var report Report
			must(t, json.Unmarshal(out.Bytes(), &report))
			var findings []Finding
			for _, f := range report.Findings {
				if f.Section == "Package libraries" {
					findings = append(findings, f)
				}
			}
			if len(findings) != 2 || findings[0].Status != "warn" || findings[1].Status != "warn" || findings[0].Note == "" || !strings.Contains(findings[0].Message, "zlib") || !strings.Contains(findings[0].Message, "/nix/store/core/lib/libzlib.so") || !strings.Contains(findings[1].Message, "libfoo.so") {
				t.Fatalf("findings: %+v", findings)
			}
			t.Logf("JSON warnings: %s", out.String())
		} else {
			if !strings.Contains(out.String(), "shadowed") || !strings.Contains(out.String(), "missing from /lib") {
				t.Fatal(out.String())
			}
			t.Log(out.String())
		}
	}
	if after := librarySnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("diagnostic mutated directory:\nbefore %v\nafter %v", before, after)
	}
	t.Logf("zero mutation: %d directory snapshot entries unchanged", len(before))
	for _, kind := range []string{"resolution", "manifest"} {
		t.Run(kind+" error", func(t *testing.T) {
			o := Options{ResolvePackageLibraries: func(string, []any) (run.PackageLibraries, error) {
				if kind == "resolution" {
					return run.PackageLibraries{}, errors.New("resolution failed")
				}
				return run.PackageLibraries{FarmPath: filepath.Join(root, "zbar", "lib", "libzbar.so")}, nil
			}}
			var out bytes.Buffer
			r := newReporter(&out, false)
			o.sectionPackageLibraries(r, cfg, root, false)
			if r.failed != 1 || r.warned != 0 {
				t.Fatalf("error severity: %+v %s", r.report(), &out)
			}
		})
	}
}

func TestCheckPackageLibrariesNoBuildMissingImage(t *testing.T) {
	root := canonicalTempDir(t)
	before := librarySnapshot(t, root)
	var out bytes.Buffer
	o := libraryCheckOptions(t, &out, root)
	o.Format = "json"
	called := false
	o.ResolvePackageLibraries = func(string, []any) (run.PackageLibraries, error) {
		called = true
		return run.PackageLibraries{FarmPath: filepath.Join(root, "absent"), Outputs: []run.PackageLibraryOutput{{Package: "zbar", StorePath: filepath.Join(root, "also-absent")}}}, nil
	}
	if rc := Check(o); rc != 0 {
		t.Fatalf("absent image exit=%d: %s", rc, &out)
	}
	if !called {
		t.Fatal("library section was not called")
	}
	var report Report
	must(t, json.Unmarshal(out.Bytes(), &report))
	var findings []Finding
	for _, f := range report.Findings {
		if f.Section == "Package libraries" {
			findings = append(findings, f)
		}
	}
	if len(findings) != 1 || findings[0].Status != "skip" || strings.Contains(out.String(), "missing from /lib") {
		t.Fatalf("absent image findings: %+v", findings)
	}
	if after := librarySnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("mutated absent image: %v -> %v", before, after)
	}
	t.Logf("absent image JSON: %+v", findings[0])
}

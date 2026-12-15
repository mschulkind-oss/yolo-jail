package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestInJailDescribePackLsAndProgramsSurfaceCaptureBuilds(t *testing.T) {
	home, repo := withHomeAndCwd(t)
	t.Setenv("YOLO_VERSION", "9.9.9-test")
	t.Setenv("YOLO_WORKSPACE", repo)

	packDir := filepath.Join(home, "packs", "forkpack")
	writeFile(t, filepath.Join(packDir, "pack.json"), `{"name":"forkpack","contributes":[
	  {"kind":"program","bin":"tool","via":"source","source":"git+https://example.invalid/tool?ref=main","build":"make install","produces":[".local/bin/tool"]}
	]}`)
	writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"), `{
	  "packs": [{"source": "file://`+packDir+`", "name": "forkpack"}]
	}`)

	packRoot := t.TempDir()
	writeFile(t, filepath.Join(packRoot, "forkpack", "pack.json"), `{"name":"forkpack","contributes":[
	  {"kind":"program","bin":"tool","via":"npm","package":"tool"}
	]}`)
	t.Setenv("YOLO_PACK_ROOT", packRoot)
	t.Cleanup(packload.OverrideSkewTolerance(false))

	builds := []jailcontent.CaptureBuildStatus{
		{
			Key:             "forkpack/tool",
			Pack:            "forkpack",
			Name:            "tool",
			Kind:            "patched-fork",
			Source:          "git+https://example.invalid/tool?ref=main",
			ActiveSHA:       "2222222222222222222222222222222222222222",
			ActiveLabel:     "v1.1.0 (22222222) + 1 patch",
			RequestedSHA:    "3333333333333333333333333333333333333333",
			RequestedLabel:  "v1.2.0 (33333333)",
			Status:          "cached-good",
			Hatch:           "YOLO_USE_CACHED_GOOD",
			BuildLog:        filepath.Join(repo, ".yolo", "logs", "build-forkpack-tool.log"),
			BuildLogSummary: "make exited 2",
		},
	}
	if err := jailcontent.WriteCaptureBuilds(repo, builds); err != nil {
		t.Fatalf("WriteCaptureBuilds: %v", err)
	}

	t.Run("describe_human_and_json", func(t *testing.T) {
		var out, errw bytes.Buffer
		if rc := describeMain(nil, &out, &errw, false); rc != 0 {
			t.Fatalf("describe rc=%d: %s", rc, errw.String())
		}
		human := out.String()
		for _, want := range []string{"forkpack/tool", "cached-good (YOLO_USE_CACHED_GOOD)", "22222222", "33333333", "make exited 2"} {
			if !strings.Contains(human, want) {
				t.Errorf("in-jail describe missing %q:\n%s", want, human)
			}
		}

		out.Reset()
		errw.Reset()
		if rc := describeMain([]string{"--json"}, &out, &errw, false); rc != 0 {
			t.Fatalf("describe --json rc=%d: %s", rc, errw.String())
		}
		var doc struct {
			CaptureBuilds []jailcontent.CaptureBuildStatus `json:"capture_builds"`
		}
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatalf("describe --json unmarshal: %v\n%s", err, out.String())
		}
		fb := findBuildStatus(t, doc.CaptureBuilds, "forkpack/tool")
		if fb.Status != "cached-good" || fb.ActiveSHA != "2222222222222222222222222222222222222222" ||
			fb.RequestedSHA != "3333333333333333333333333333333333333333" || fb.Hatch != "YOLO_USE_CACHED_GOOD" {
			t.Errorf("in-jail describe --json capture_builds = %+v", fb)
		}
	})

	t.Run("pack_ls_human_and_json", func(t *testing.T) {
		var out, errw bytes.Buffer
		if rc := packMain([]string{"ls"}, &out, &errw, false); rc != 0 {
			t.Fatalf("pack ls rc=%d: %s", rc, errw.String())
		}
		human := out.String()
		for _, want := range []string{"forkpack/tool", "cached-good (YOLO_USE_CACHED_GOOD)", "22222222", "33333333"} {
			if !strings.Contains(human, want) {
				t.Errorf("in-jail pack ls missing %q:\n%s", want, human)
			}
		}

		out.Reset()
		errw.Reset()
		if rc := packMain([]string{"ls", "--json"}, &out, &errw, false); rc != 0 {
			t.Fatalf("pack ls --json rc=%d: %s", rc, errw.String())
		}
		var doc packLsJSON
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatalf("pack ls --json unmarshal: %v\n%s", err, out.String())
		}
		fb := findBuildStatus(t, doc.CaptureBuilds, "forkpack/tool")
		if fb.Status != "cached-good" || fb.ActiveSHA != "2222222222222222222222222222222222222222" {
			t.Errorf("in-jail pack ls --json capture_builds = %+v", fb)
		}
	})

	t.Run("programs_ls", func(t *testing.T) {
		var out, errw bytes.Buffer
		if rc := programsMain([]string{"ls"}, &out, &errw, false); rc != 0 {
			t.Fatalf("programs ls rc=%d: %s", rc, errw.String())
		}
		human := out.String()
		for _, want := range []string{"forkpack/tool", "cached-good (YOLO_USE_CACHED_GOOD)", "22222222", "33333333"} {
			if !strings.Contains(human, want) {
				t.Errorf("in-jail programs ls missing %q:\n%s", want, human)
			}
		}
	})
}

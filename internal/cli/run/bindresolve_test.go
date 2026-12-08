package run

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/nixroots"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

func symlinkedWorkspaceFixture(t *testing.T) (realDir, linkDir, realWS, linkWS, home string) {
	t.Helper()
	root := resolveSymlinks(t.TempDir())
	realDir = filepath.Join(root, "real")
	linkDir = filepath.Join(root, "link")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	realWS = filepath.Join(realDir, "project")
	linkWS = filepath.Join(linkDir, "project")
	if err := os.MkdirAll(filepath.Join(realWS, ".yolo", "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	home = resolveSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	return realDir, linkDir, realWS, linkWS, home
}

func volumeSpecs(argv []string) []string {
	var specs []string
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "-v" || argv[i] == "--volume" {
			specs = append(specs, argv[i+1])
			i++
		}
	}
	return specs
}

func TestAssembleRunCmdResolvesSymlinkedBindSources(t *testing.T) {
	for _, rt := range []string{"podman", "container"} {
		t.Run(rt, func(t *testing.T) {
			realDir, linkDir, realWS, linkWS, home := symlinkedWorkspaceFixture(t)
			emptyLoopholeDirs(t)

			linkWSState := filepath.Join(linkWS, ".yolo", "home")
			realWSState := filepath.Join(realWS, ".yolo", "home")
			missingLeafUnderLink := filepath.Join(linkDir, "missing-parent", "missing-leaf")
			resolvedMissingLeaf := filepath.Join(realDir, "missing-parent", "missing-leaf")

			o := goldenOptions(linkWS, home)
			o.IsMacOS = true
			o.Stderr = &bytes.Buffer{}

			in := relocationInput(t, rt, linkWSState, nil)
			in.cname = runtime.FromResolved(realWS)
			in.scratchID = "sc1"
			in.homeSkeleton = missingLeafUnderLink
			in.agentsPath = filepath.Join(linkWS, ".yolo", "agents")
			if rt == "container" {
				in.miseStore = prune.MiseVolumeName(in.cname)
			}

			argv := o.assembleRunCmd(in)
			if o.Workspace != linkWS {
				t.Fatalf("o.Workspace mutated: got %q, want %q", o.Workspace, linkWS)
			}

			specs := volumeSpecs(argv)

			wantWS := realWS + ":/workspace"
			if !slices.Contains(specs, wantWS) {
				t.Errorf("workspace bind = %v, want %q", specs, wantWS)
			}

			// Missing leaf beneath a symlinked parent: agentsPath (.yolo/agents/skills-claude)
			// does not exist on disk on either backend, and homeSkeleton does not exist on podman.
			wantMissingAgents := filepath.Join(realWS, ".yolo", "agents", "skills-claude") + ":/home/agent/.claude/skills:ro"
			if !slices.Contains(specs, wantMissingAgents) {
				t.Errorf("missing-leaf bind under symlinked parent not resolved: got %v, want %q", specs, wantMissingAgents)
			}
			if rt == "podman" {
				wantSkeleton := resolvedMissingLeaf + ":/home/agent:ro"
				if !slices.Contains(specs, wantSkeleton) {
					t.Errorf("missing-leaf homeSkeleton bind not resolved: got %v, want %q", specs, wantSkeleton)
				}
			}

			// Every .yolo bind source must use the resolved workspace path, never the symlinked one.
			sawYoloBind := false
			for _, spec := range specs {
				parts := strings.Split(spec, ":")
				if len(parts) < 2 {
					continue
				}
				src := parts[0]
				if strings.HasPrefix(src, linkWSState) || strings.HasPrefix(src, linkWS+"/") {
					t.Errorf("bind spec %q still uses symlinked workspace path %q", spec, linkWS)
				}
				if strings.HasPrefix(src, realWSState) {
					sawYoloBind = true
				}
			}
			if !sawYoloBind {
				t.Errorf("expected at least one .yolo bind source under %q, got %v", realWSState, specs)
			}

			// Named volumes and mount options must be preserved unchanged.
			if rt == "podman" {
				if !slices.Contains(specs, miseStoreVolume+":/mise") {
					t.Errorf("named volume %q not preserved: %v", miseStoreVolume+":/mise", specs)
				}
				foundScratch := false
				for _, spec := range specs {
					if strings.Contains(spec, ".scratch.") {
						foundScratch = true
						break
					}
				}
				if !foundScratch {
					t.Errorf("expected yolo-scratch-* named volume in %v", specs)
				}
			} else {
				wantDisk := prune.MiseVolumeName(in.cname) + ":/mise"
				if !slices.Contains(specs, wantDisk) {
					t.Errorf("named volume %q not preserved: %v", wantDisk, specs)
				}
			}
		})
	}
}

func TestAssembleRunCmdHostPathMapSeesResolvedBindSources(t *testing.T) {
	_, _, realWS, linkWS, home := symlinkedWorkspaceFixture(t)
	emptyLoopholeDirs(t)

	o := goldenOptions(linkWS, home)
	o.IsMacOS = false
	o.PathExists = func(p string) bool {
		return p == hostNixSocket || p == hostNixStore
	}
	in := relocationInput(t, "podman", filepath.Join(linkWS, ".yolo", "home"), nil)

	argv := o.assembleRunCmd(in)
	rawMap, ok := envValue(argv, nixroots.MapEnv)
	if !ok {
		t.Fatalf("expected %s env var in argv", nixroots.MapEnv)
	}
	m, err := nixroots.ParseHostMap(rawMap)
	if err != nil {
		t.Fatalf("ParseHostMap(%q): %v", rawMap, err)
	}
	got, ok := m.Translate("/workspace")
	if !ok || got != realWS {
		t.Fatalf("HostMap.Translate(/workspace) = (%q, %v), want (%q, true)", got, ok, realWS)
	}
}

func TestAssembleRunCmdPreservesWorkspaceSpellingInUserFacingMessages(t *testing.T) {
	_, _, _, linkWS, home := symlinkedWorkspaceFixture(t)
	emptyLoopholeDirs(t)

	var stderr bytes.Buffer
	o := goldenOptions(linkWS, home)
	o.Stderr = &stderr

	cfg := jsonx.NewOrderedMap()
	cfg.Set("workspace_readonly", []any{"../outside"})
	in := relocationInput(t, "podman", filepath.Join(linkWS, ".yolo", "home"), nil)
	in.cfg = cfg

	_ = o.assembleRunCmd(in)
	if o.Workspace != linkWS {
		t.Fatalf("o.Workspace = %q, want %q", o.Workspace, linkWS)
	}
}

func TestMechanicsHostFileBackingsClassifiesSymlinkedOriginalHostSource(t *testing.T) {
	realDir, linkDir, _, linkWS, home := symlinkedWorkspaceFixture(t)
	emptyLoopholeDirs(t)

	realSecret := filepath.Join(realDir, "secret.txt")
	linkSecret := filepath.Join(linkDir, "secret.txt")
	if err := os.WriteFile(realSecret, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	entry := config.HostFileEntry{
		Path:   ".secret",
		Source: linkSecret,
		Mode:   "0600",
	}

	linkWSState := filepath.Join(linkWS, ".yolo", "home")
	o := goldenOptions(linkWS, home)
	in := relocationInput(t, "podman", linkWSState, nil)
	in.hostFiles = []config.HostFileEntry{entry}

	argv := o.assembleRunCmd(in)

	wantBind := realSecret + ":" + hostUserCtxDir + "/" + entry.Slug() + ":ro"
	if !slices.Contains(volumeSpecs(argv), wantBind) {
		t.Fatalf("expected resolved host file bind %q in %v", wantBind, volumeSpecs(argv))
	}

	facts := &jailcontent.FactSheet{
		Paths: []jailcontent.PathFact{
			{Path: filepath.ToSlash(filepath.Join(jailHome, entry.Path))},
		},
	}
	mechanicsHostFileBackings(facts, []config.HostFileEntry{entry}, argv, "podman", linkWSState)

	got := facts.Paths[0]
	if got.Delivery != "read-only bind from original host source" {
		t.Errorf("Delivery = %q, want %q", got.Delivery, "read-only bind from original host source")
	}
	if got.OriginalSource != linkSecret {
		t.Errorf("OriginalSource = %q, want %q", got.OriginalSource, linkSecret)
	}
	if got.BackingSource != realSecret {
		t.Errorf("BackingSource = %q, want %q", got.BackingSource, realSecret)
	}
}

func TestResolveRunCmdBindSourcesFlagsAndMounts(t *testing.T) {
	root := resolveSymlinks(t.TempDir())
	realDir := filepath.Join(root, "real")
	linkDir := filepath.Join(root, "link")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	realFile := filepath.Join(realDir, "file.txt")
	if err := os.WriteFile(realFile, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkFile := filepath.Join(linkDir, "file.txt")
	linkMissing := filepath.Join(linkDir, "no-such-dir", "leaf")
	realMissing := filepath.Join(realDir, "no-such-dir", "leaf")

	argv := []string{
		"-v", linkDir + ":/workspace",
		"--volume", linkFile + ":/file:ro,Z",
		"--volume=" + linkMissing + ":/missing:rw",
		"-v", "yolo-mise-store:/mise",
		"-v", "yolo-mise-abc123:/mise",
		"-v", "yolo-scratch-launch1:/tmp",
		"-v", "/anon-vol",
		"--tmpfs", "/run/tmp:rw,size=64m",
		"--mount", "type=bind,source=" + linkDir + ",target=/bind1,readonly",
		"--mount=type=bind,src=" + linkMissing + ",dst=/bind2",
		"--mount", "type=volume,source=yolo-mise-store,target=/mise",
		"--mount", "type=tmpfs,target=/tmp",
	}

	resolveRunCmdBindSources(argv)

	want := []string{
		"-v", realDir + ":/workspace",
		"--volume", realFile + ":/file:ro,Z",
		"--volume=" + realMissing + ":/missing:rw",
		"-v", "yolo-mise-store:/mise",
		"-v", "yolo-mise-abc123:/mise",
		"-v", "yolo-scratch-launch1:/tmp",
		"-v", "/anon-vol",
		"--tmpfs", "/run/tmp:rw,size=64m",
		"--mount", "type=bind,source=" + realDir + ",target=/bind1,readonly",
		"--mount=type=bind,src=" + realMissing + ",dst=/bind2",
		"--mount", "type=volume,source=yolo-mise-store,target=/mise",
		"--mount", "type=tmpfs,target=/tmp",
	}
	if !slices.Equal(argv, want) {
		t.Fatalf("argv mismatch:\n got: %v\nwant: %v", argv, want)
	}
}

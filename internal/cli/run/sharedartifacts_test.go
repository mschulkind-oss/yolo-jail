package run

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestSharedArtifactsMountPlanningAndSeatbeltGrant(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval temp dir: %v", err)
	}
	home := filepath.Join(dir, "home")
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	ws := filepath.Join(dir, "ws")

	cfgWithArtifact := jsonx.NewOrderedMap()
	art := jsonx.NewOrderedMap()
	art.Set("ref", "imagenet-mini")
	art.Set("url", "https://example.com/imagenet-mini.tar.gz")
	art.Set("sha256", strings.Repeat("a", 64))
	cfgWithArtifact.Set("artifacts", []any{art})

	wantDefaultRoot := paths.SharedArtifactsDirUnder(home)
	wantMount := wantDefaultRoot + ":" + paths.JailSharedArtifactsDir + ":ro"
	wantEnv := paths.SharedArtifactsDirEnv + "=" + paths.JailSharedArtifactsDir

	for _, rt := range []string{"podman", "container"} {
		t.Run(rt+"-configured", func(t *testing.T) {
			var stderr bytes.Buffer
			o := goldenOptions(ws, home)
			o.Stderr = &stderr
			in := &assembleInput{
				cfg:          cfgWithArtifact,
				rt:           rt,
				cname:        "yolo-test-artifacts",
				wsState:      filepath.Join(dir, "ws-state"),
				homeSkeleton: filepath.Join(dir, "home-skel"),
				imageRef:     goldenImageRef,
			}
			argv := o.assembleRunCmd(in)
			if in.assemblyErr != nil {
				t.Fatalf("assembleRunCmd failed: %v", in.assemblyErr)
			}
			if !slices.Contains(argv, wantMount) {
				t.Errorf("argv missing shared artifacts :ro mount %q: %v", wantMount, argv)
			}
			if !slices.Contains(argv, wantEnv) {
				t.Errorf("argv missing %q: %v", wantEnv, argv)
			}
		})
	}

	t.Run("unconfigured-omits-mount", func(t *testing.T) {
		var stderr bytes.Buffer
		o := goldenOptions(ws, home)
		o.Stderr = &stderr
		in := &assembleInput{
			cfg:          jsonx.NewOrderedMap(),
			rt:           "podman",
			cname:        "yolo-test-no-artifacts",
			wsState:      filepath.Join(dir, "ws-state"),
			homeSkeleton: filepath.Join(dir, "home-skel"),
			imageRef:     goldenImageRef,
		}
		argv := o.assembleRunCmd(in)
		if in.assemblyErr != nil {
			t.Fatalf("assembleRunCmd failed: %v", in.assemblyErr)
		}
		if slices.Contains(argv, wantMount) {
			t.Errorf("unconfigured launch unexpectedly emitted %q", wantMount)
		}
		if slices.Contains(argv, wantEnv) {
			t.Errorf("unconfigured launch unexpectedly emitted %q", wantEnv)
		}
	})

	t.Run("sealed-omits-mount", func(t *testing.T) {
		var stderr bytes.Buffer
		o := goldenOptions(ws, home)
		o.Stderr = &stderr
		in := &assembleInput{
			cfg:          cfgWithArtifact,
			rt:           "podman",
			cname:        "yolo-test-sealed-artifacts",
			wsState:      filepath.Join(dir, "ws-state"),
			homeSkeleton: filepath.Join(dir, "home-skel"),
			imageRef:     goldenImageRef,
			sealed:       true,
		}
		argv := o.assembleRunCmd(in)
		if in.assemblyErr != nil {
			t.Fatalf("assembleRunCmd failed: %v", in.assemblyErr)
		}
		if slices.Contains(argv, wantMount) {
			t.Errorf("sealed launch unexpectedly emitted %q", wantMount)
		}
	})

	t.Run("seatbelt-ro-grant", func(t *testing.T) {
		plan := planSharedArtifacts(cfgWithArtifact, wantDefaultRoot)
		plan.FastRoot = filepath.Join(dir, "fast-artifacts")
		reads := plan.seatbeltReadPaths()
		if len(reads) != 2 {
			t.Fatalf("seatbeltReadPaths = %v, want 2 paths", reads)
		}
		profile := macosuser.DenyDefaultProfile(macosuser.ProfileParams{
			Workspace:           ws,
			Home:                filepath.Join(dir, "sb-home"),
			HostHome:            home,
			SandboxTmp:          filepath.Join(dir, "sb-tmp"),
			SharedArtifactReads: reads,
		})
		if !strings.Contains(profile, "#seatbelt-test-id:shared-artifacts-read-allow#") {
			t.Fatalf("Seatbelt profile missing shared-artifacts-read-allow block:\n%s", profile)
		}
		if !strings.Contains(profile, `(subpath "`+wantDefaultRoot+`")`) {
			t.Errorf("Seatbelt profile missing default tier subpath %q", wantDefaultRoot)
		}
		if strings.Contains(profile, "allow file-read* file-write*\n    (subpath \""+wantDefaultRoot+"\"") {
			t.Errorf("Seatbelt profile must never grant write access to shared artifacts")
		}
	})
}

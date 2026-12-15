package integration

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// This runs under -short: the fixture must pass the outer load locks independently
// while still asking for one content ref at the inner copy lock. All runtime and
// Nix IO is injected; only a private temporary HOME is written.
func TestImageCopyLockLaunchFixtureUsesIndependentLoadKeysForOneContentRef(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := os.MkdirAll(paths.BuildDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(t.TempDir(), "image.json")
	if err := os.WriteFile(manifest, []byte(`{"version":1,"layers":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	identity := "sha256:" + strings.Repeat("a", 64)
	keys := map[string]bool{}
	var sharedRef string
	for i := range 3 {
		ambient := ""
		for _, entry := range copyLockLaunchEnv(i) {
			if value, ok := strings.CutPrefix(entry, "YOLO_EXTRA_PACKAGES="); ok {
				ambient = value
			}
		}
		if ambient != "" {
			var packages []any
			if err := json.Unmarshal([]byte(ambient), &packages); err != nil || len(packages) != 0 {
				t.Fatalf("launch %d: packages = %q, want an empty JSON list", i, ambient)
			}
		}
		var out bytes.Buffer
		var key string
		loadHeld, copyReached, copied := false, false, false
		res := image.AutoLoadImage(image.AutoLoadOptions{
			Runtime: "podman", RepoRoot: t.TempDir(), Out: &out,
			AmbientExtraPackages: ambient,
			EvalIdentity:         func(string) (string, bool) { return identity, true },
			LookupEnv:            func(string) (string, bool) { return "", false },
			Run:                  func([]string) (int, bool) { return 1, true },
			LockImageLoad: func(k string) func() {
				key, loadHeld = k, true
				return func() { loadHeld = false }
			},
			BuildStorePath: func(string, []any, string) (string, []string) { return manifest, nil },
			BuildCopier:    func(string) (string, []string) { return "/unused/copier", nil },
			PresentDigests: func() map[string]struct{} { return nil },
			StoreFacts:     func() image.PodmanStoreFacts { return image.PodmanStoreFacts{Rootless: image.RootlessNo} },
			LockImageCopy: func() func() {
				copyReached = true
				if !loadHeld {
					t.Error("copy lock reached without holding the outer load lock")
				}
				return func() {}
			},
			LayerCopy: func(path, dest string, _ []string) (image.CopyReport, bool) {
				copied = true
				if path != manifest {
					t.Errorf("copied %q, want shared manifest %q", path, manifest)
				}
				return image.CopyReport{}, true
			},
		})
		if !res.OK || !copyReached || !copied || loadHeld {
			t.Fatalf("launch %d did not complete the copy pipeline: %+v\n%s", i, res, &out)
		}
		if key == "" || keys[key] {
			t.Errorf("launch %d shares outer image-load key %q; it would queue before reaching the held copy lock", i, key)
		}
		keys[key] = true
		if i == 0 {
			sharedRef = res.Ref
		} else if res.Ref != sharedRef {
			t.Errorf("launch %d wants %q, not shared content ref %q", i, res.Ref, sharedRef)
		}
	}
}

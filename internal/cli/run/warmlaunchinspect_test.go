package run

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// A whole warm launch, through Run and the real image loader, evaluates its image's identity once and
// inspects the image once. The runtime is a podman script on PATH that logs each `image inspect`, so an
// inspect made by any step of the launch is counted, not only the image step's.
func TestAWarmLaunchThroughRunInspectsItsImageOnce(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	t.Setenv("YOLO_EXTRA_PACKAGES", "")
	countingImageLoads(t, "") // an empty memo and a restored loader
	imageAutoLoad = image.AutoLoadImage

	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "inspects")
	for name, body := range map[string]string{
		"podman":    "#!/bin/sh\nif [ \"$1 $2\" = \"image inspect\" ]; then echo \"$3\" >> '" + log + "'; fi\nexit 0\n",
		"nix-store": "#!/bin/sh\nexit 0\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)

	identity := "sha256:" + strings.Repeat("ab", 32)
	if err := os.MkdirAll(paths.BuildDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := image.RecordStockStorePath(paths.BuildDir(), identity, "/nix/store/sealtest-image"); err != nil {
		t.Fatal(err)
	}
	evals := 0
	prevEval := identityEval
	identityEval = func(context.Context, string) (string, bool) {
		evals++
		return identity, true
	}
	t.Cleanup(func() { identityEval = prevEval })

	var out, errOut bytes.Buffer
	o := dispatchOptions(t, t.TempDir(), "podman", &out, &errOut, nil)
	o.autoLoad = nil // the real loader
	repo, _ := o.RepoRoot()
	o.PathExists = func(p string) bool {
		return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint")
	}
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		return ExecResult{Ran: true, RC: 0}
	}
	_ = Run(*o)

	if !strings.Contains(errOut.String(), "Image build skipped: ") {
		t.Fatalf("the launch did not take the warm image:\n%s", errOut.String())
	}
	body, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(body)); len(got) != 1 {
		t.Errorf("one warm launch inspected its image %d times (%q), want once", len(got), got)
	}
	if evals != 1 {
		t.Errorf("one warm launch evaluated its image's identity %d times, want once", evals)
	}
}

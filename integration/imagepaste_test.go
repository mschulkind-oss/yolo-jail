package integration

import (
	"runtime"
	"strings"
	"testing"
)

// TestLaunchDisclosesImagePasteState pins docs/reference/image-paste.md#disclosure-and-failure-paths:
// every Linux container launch emits the non-suppressible `image paste:` disclosure line.
// Deleting the prepareImagePaste call site in internal/cli/run/run.go fails this test.
func TestLaunchDisclosesImagePasteState(t *testing.T) {
	requireJail(t)
	if runtime.GOOS != "linux" {
		t.Skip("paste arm is Linux-only until the darwin proxy port lands")
	}
	dir := writeProject(t, `{}`)
	res := runYolo(t, dir, `true`)
	if res.rc != 0 {
		t.Fatalf("yolo run failed (exit %d):\nstdout:\n%s\nstderr:\n%s", res.rc, res.stdout, res.stderr)
	}
	if !strings.Contains(res.stderr, "image paste:") {
		t.Errorf("launch stderr missing `image paste:` disclosure line:\n%s", res.stderr)
	}
}

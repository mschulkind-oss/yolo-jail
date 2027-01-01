package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// interruptRunProgramNPM runs runProgramNPM with args and delivers a real SIGINT once h's grandchild runs.
// The interrupt goes through runProgramNPM's own signal.NotifyContext; the test ignores SIGINT until then so
// a removed handler fails by timeout rather than by killing the test binary.
func interruptRunProgramNPM(t *testing.T, h procgrouptest.Holder, dir string, args []string) {
	t.Helper()
	t.Setenv(entrypoint.SealedBuildEnv, "1")
	t.Setenv("HOME", dir)
	signal.Ignore(os.Interrupt)
	t.Cleanup(func() { signal.Reset(os.Interrupt) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = runProgramNPM(args, io.Discard)
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) }, done)
}

// writeFakeImage writes the image identity file the runtime observation reads, and points npmCaptureImagePath at it.
func writeFakeImage(t *testing.T, dir string) {
	t.Helper()
	image := filepath.Join(dir, "image")
	if err := os.WriteFile(image, []byte("image\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := npmCaptureImagePath
	npmCaptureImagePath = image
	t.Cleanup(func() { npmCaptureImagePath = old })
}

// TestInterruptOfRunProgramNPMProbeEndsItsGrandchild: the runtime probe (node -p) runs inside runProgramNPM.
// The fake node holds the FIFO and never answers, so the probe is still running when the interrupt arrives.
func TestInterruptOfRunProgramNPMProbeEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	node := filepath.Join(dir, "node")
	holdingScript(t, node, h.Path, "")
	writeFakeImage(t, dir)
	oldNode := npmCaptureNode
	npmCaptureNode = func(context.Context, string, string, string, io.Writer) (string, error) { return node, nil }
	t.Cleanup(func() { npmCaptureNode = oldNode })
	raw, err := json.Marshal(npmCaptureInput{Owner: "o", Bin: "b", Package: "left-pad@1.0.0", NodeFloor: "22"})
	if err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "input.json")
	if err := os.WriteFile(in, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	interruptRunProgramNPM(t, h, dir, []string{"resolve", in, filepath.Join(dir, "out")})
}

// TestInterruptOfRunProgramNPMMiseEndsItsGrandchild: the Node floor is resolved by mise install inside
// runProgramNPM. The real mise runner runs against a fake mise that holds the FIFO. The trust check is
// replaced only because the host has no build-image CA bundle; the mise runner is the production one.
func TestInterruptOfRunProgramNPMMiseEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	mise := filepath.Join(dir, "mise")
	holdingScript(t, mise, h.Path, "")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeFakeImage(t, dir)
	oldNode := npmCaptureNode
	npmCaptureNode = func(ctx context.Context, home, floor, userConfig string, w io.Writer) (string, error) {
		return npmCaptureNodeWithIO(ctx, home, floor, userConfig, w, npmCaptureNodeIO{
			trustStorePath:   npmCaptureTrustStorePath,
			validateTrust:    func(string) error { return nil },
			resolveNodeFloor: func(string) string { return "" },
			lookPath:         exec.LookPath,
			runCommand:       npmCaptureRunProcess,
		})
	}
	t.Cleanup(func() { npmCaptureNode = oldNode })
	raw, err := json.Marshal(npmCaptureInput{Owner: "o", Bin: "b", Package: "left-pad@1.0.0", NodeFloor: "22"})
	if err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "input.json")
	if err := os.WriteFile(in, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	interruptRunProgramNPM(t, h, dir, []string{"resolve", in, filepath.Join(dir, "out")})
}

// TestInterruptOfRunProgramNPMCIEndsItsGrandchild: the sealed install runs npm ci inside runProgramNPM. The
// fake node answers the runtime probe with the resolution's runtime; the fake npm holds the FIFO during ci.
func TestInterruptOfRunProgramNPMCIEndsItsGrandchild(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("the fake runtime probe reports linux/amd64")
	}
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	node := filepath.Join(dir, "node")
	holdingScript(t, node, h.Path, `if [ "$1" = -p ]; then echo '{"node":"v22.0.0","abi":"127","platform":"linux","arch":"x64"}'; exit 0; fi`+"\n")
	npm := filepath.Join(dir, "npm")
	holdingScript(t, npm, h.Path, `if [ "$1" = --version ]; then echo 10.0.0; exit 0; fi`+"\n")
	writeFakeImage(t, dir)
	binary, err := os.ReadFile(node)
	if err != nil {
		t.Fatal(err)
	}
	oldNode := npmCaptureNode
	npmCaptureNode = func(context.Context, string, string, string, io.Writer) (string, error) { return node, nil }
	t.Cleanup(func() { npmCaptureNode = oldNode })
	const resolved, integrity = "https://registry.npmjs.org/left-pad/-/left-pad-1.0.0.tgz", "sha512-left"
	lock := map[string]any{"lockfileVersion": 3, "packages": map[string]any{
		"":                      map[string]any{"private": true, "dependencies": map[string]string{"left-pad": "1.0.0"}},
		"node_modules/left-pad": map[string]any{"version": "1.0.0", "resolved": resolved, "integrity": integrity, "bin": map[string]string{"b": "bin/b.js"}},
	}}
	lockBytes, err := json.Marshal(lock)
	if err != nil {
		t.Fatal(err)
	}
	r := npmCaptureResolution{
		Input:   npmCaptureInput{Owner: "o", Bin: "b", Package: "left-pad@1.0.0", NodeFloor: "22"},
		Runtime: npmCaptureRuntime{Image: "image", Node: "v22.0.0", NodeDigest: npmCaptureHash(binary), NPM: "10.0.0", Platform: "linux/amd64", ABI: "127", TrustStore: npmCaptureTrustStore},
		Lock:    lockBytes, Release: "1.0.0", Source: resolved + "|" + integrity, BinPath: "bin/b.js",
		Dependencies: []string{"node_modules/left-pad=1.0.0|" + resolved + "|" + integrity},
	}
	inputs, err := r.inputs()
	if err != nil {
		t.Fatal(err)
	}
	identity, err := inputs.Identity()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "resolution.json")
	if err := os.WriteFile(in, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	interruptRunProgramNPM(t, h, dir, []string{"install", in, identity})
}

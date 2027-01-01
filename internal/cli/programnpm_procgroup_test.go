package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// holdingScript is a fake program whose grandchild holds the FIFO at holder open until the group ends.
// body runs first and may exit, so a program can answer a probe before it reaches the held step.
func holdingScript(t *testing.T, path, holder, body string) {
	t.Helper()
	script := "#!/bin/sh\n" + body + "sleep 600 3>'" + holder + "' & wait\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// awaitGrandchildEnd cancels and then waits for the grandchild's FIFO to reach EOF, which happens only
// when every holder has exited. Started proves the grandchild ran before the cancel.
func awaitGrandchildEnd(t *testing.T, h procgrouptest.Holder, cancel context.CancelFunc, done <-chan struct{}) {
	t.Helper()
	select {
	case <-h.Started:
	case <-time.After(30 * time.Second):
		t.Fatal("the fake program never started its grandchild")
	}
	cancel()
	select {
	case <-h.Ended:
	case <-time.After(30 * time.Second):
		t.Fatal("cancelling the npm child left its grandchild running")
	}
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the npm entry point did not return after cancel")
	}
}

// TestCancelledNPMProbeEndsItsGrandchild: the runtime probe (node -p) is a covered child; cancelling
// its context must end the node process's grandchild.
func TestCancelledNPMProbeEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	node := filepath.Join(dir, "node")
	holdingScript(t, node, h.Path, "")
	image := filepath.Join(dir, "image")
	if err := os.WriteFile(image, []byte("image\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := npmCaptureImagePath
	npmCaptureImagePath = image
	defer func() { npmCaptureImagePath = old }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = observeNPMCaptureRuntimeWithConfig(ctx, dir, node, dir)
	}()
	awaitGrandchildEnd(t, h, cancel, done)
}

// TestCancelledNPMInstallEndsItsGrandchild: resolveNPMCapture runs `npm install` with procgroup.Command.
// The fake node answers the runtime probe and the fake npm holds the FIFO during install. Cancelling the
// entry point must end npm's grandchild.
func TestCancelledNPMInstallEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	node := filepath.Join(dir, "node")
	holdingScript(t, node, h.Path, `if [ "$1" = -p ]; then echo '{"node":"v22.0.0","abi":"127","platform":"linux","arch":"x64"}'; exit 0; fi`+"\n")
	npm := filepath.Join(dir, "npm")
	holdingScript(t, npm, h.Path, `if [ "$1" = --version ]; then echo 10.0.0; exit 0; fi`+"\n")
	image := filepath.Join(dir, "image")
	if err := os.WriteFile(image, []byte("image\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldImage, oldNode := npmCaptureImagePath, npmCaptureNode
	npmCaptureImagePath = image
	npmCaptureNode = func(context.Context, string, string, string, io.Writer) (string, error) { return node, nil }
	defer func() { npmCaptureImagePath, npmCaptureNode = oldImage, oldNode }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = resolveNPMCapture(ctx, npmCaptureInput{Owner: "o", Bin: "b", Package: "left-pad@1.0.0", NodeFloor: "22"}, filepath.Join(dir, "work"), dir, io.Discard)
	}()
	awaitGrandchildEnd(t, h, cancel, done)
}

// TestCancelledMiseRunnerEndsItsGrandchild: npmCaptureNode's mise runner (npmCaptureRunProcess) is a
// covered child. Cancelling its context must end the grandchild that mise started.
func TestCancelledMiseRunnerEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	mise := filepath.Join(dir, "mise")
	holdingScript(t, mise, h.Path, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = npmCaptureRunProcess(ctx, mise, []string{"install", "node@22"}, nil, io.Discard, io.Discard)
	}()
	awaitGrandchildEnd(t, h, cancel, done)
}

// TestCancelledNPMCIEndsItsGrandchild: npm ci (npmCaptureCI) is a covered child. Cancelling its context
// must end the grandchild that npm started.
func TestCancelledNPMCIEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	npm := filepath.Join(dir, "npm")
	holdingScript(t, npm, h.Path, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = npmCaptureCI(ctx, npm, dir, nil, io.Discard)
	}()
	awaitGrandchildEnd(t, h, cancel, done)
}

// TestInterruptOfRunProgramNPMEndsItsGrandchild delivers a real interrupt to the process, so it goes
// through runProgramNPM's own signal.NotifyContext. Removing that NotifyContext leaves the interrupt
// unhandled: the fake npm's grandchild then outlives the command and this test fails.
func TestInterruptOfRunProgramNPMEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	h := procgrouptest.NewHolder(t)
	node := filepath.Join(dir, "node")
	holdingScript(t, node, h.Path, `if [ "$1" = -p ]; then echo '{"node":"v22.0.0","abi":"127","platform":"linux","arch":"x64"}'; exit 0; fi`+"\n")
	npm := filepath.Join(dir, "npm")
	holdingScript(t, npm, h.Path, `if [ "$1" = --version ]; then echo 10.0.0; exit 0; fi`+"\n")
	image := filepath.Join(dir, "image")
	if err := os.WriteFile(image, []byte("image\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldImage, oldNode := npmCaptureImagePath, npmCaptureNode
	npmCaptureImagePath = image
	npmCaptureNode = func(context.Context, string, string, string, io.Writer) (string, error) { return node, nil }
	defer func() { npmCaptureImagePath, npmCaptureNode = oldImage, oldNode }()
	t.Setenv(entrypoint.SealedBuildEnv, "1")
	t.Setenv("HOME", dir)
	raw, err := json.Marshal(npmCaptureInput{Owner: "o", Bin: "b", Package: "left-pad@1.0.0", NodeFloor: "22"})
	if err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "input.json")
	if err := os.WriteFile(in, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	// Ignored until runProgramNPM registers its own handler; an unhandled interrupt would kill the test binary.
	signal.Ignore(os.Interrupt)
	defer signal.Reset(os.Interrupt)
	done := make(chan int, 1)
	go func() { done <- runProgramNPM([]string{"resolve", in, filepath.Join(dir, "out")}, io.Discard) }()
	select {
	case <-h.Started:
	case <-time.After(30 * time.Second):
		t.Fatal("the fake npm never started its grandchild")
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.Ended:
	case <-time.After(30 * time.Second):
		t.Fatal("an interrupt of runProgramNPM left its grandchild running")
	}
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("runProgramNPM did not return after the interrupt")
	}
}

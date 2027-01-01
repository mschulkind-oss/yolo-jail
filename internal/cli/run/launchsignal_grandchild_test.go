package run

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/awsauth"
	"github.com/mschulkind-oss/yolo-jail/internal/gitbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
	"github.com/mschulkind-oss/yolo-jail/internal/tapprograms"
)

const (
	grandchildEndChildEnv = "YOLO_RUN_GRANDCHILD_END_CHILD"
	grandchildEndProgEnv  = "YOLO_RUN_GRANDCHILD_END_PROG"
)

// grandchildEndChildren are the four children a launch runs that the stop must end with their
// grandchildren (docs/design/goldfish-compliance.md §4.5.1): brew, the import git, the aws model-list
// fetch and the replay git. Each name selects its production run in the child below.
var grandchildEndChildren = []string{"brew", "importgit", "aws", "replaygit"}

// TestASignalToALaunchEndsEachChildsGrandchild runs each covered child in a child process under the
// fresh launch's signal arm (armLaunchSignalsWith, which ends the launch through nixchildren.Stop),
// with a grandchild that ignores SIGINT and SIGTERM. Two cases per child: a SIGINT to the launch
// alone, and a SIGTERM to the launch alone. Each case waits for the grandchild to end.
func TestASignalToALaunchEndsEachChildsGrandchild(t *testing.T) {
	if which := os.Getenv(grandchildEndChildEnv); which != "" {
		// The launch's own arm; its exit is os.Exit, which ends this child with 128+N.
		armLaunchSignalsWith(nil, os.Exit)
		runGrandchildEndChild(which, os.Getenv(grandchildEndProgEnv))
		// The child's production run returned; the signal's teardown ends the process.
		select {}
	}
	for _, which := range grandchildEndChildren {
		for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
			t.Run(fmt.Sprintf("%s/%s", which, sig), func(t *testing.T) {
				h := procgrouptest.NewHolder(t)
				prog := filepath.Join(t.TempDir(), "child")
				// The shell is the child's group leader; its sleep ignores INT (an async job's
				// inherited disposition) and TERM, so only a kill of the group ends it.
				script := fmt.Sprintf("#!/bin/sh\nsh -c 'trap \"\" TERM; exec sleep 600 3>\"%s\"' &\nwait\n", h.Path)
				if err := os.WriteFile(prog, []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command(os.Args[0], "-test.run=^TestASignalToALaunchEndsEachChildsGrandchild$")
				cmd.Env = append(os.Environ(), grandchildEndChildEnv+"="+which, grandchildEndProgEnv+"="+prog)
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				done := make(chan struct{})
				var waitErr error
				go func() {
					defer close(done)
					waitErr = cmd.Wait()
				}()
				t.Cleanup(func() { _ = cmd.Process.Kill() })
				procgrouptest.AwaitGrandchildEnd(t, h, func() {
					if err := cmd.Process.Signal(sig); err != nil {
						t.Fatal(err)
					}
				}, done)
				// The launch ends with 128+N, the status a signal's arm ends a launch with.
				var ee *exec.ExitError
				if !errors.As(waitErr, &ee) || ee.ExitCode() != 128+int(sig) {
					t.Fatalf("the launch ended with %v, want exit status %d", waitErr, 128+int(sig))
				}
			})
		}
	}
}

// runGrandchildEndChild runs one covered child's production run against prog, the fake program.
func runGrandchildEndChild(which, prog string) {
	ctx := context.Background()
	switch which {
	case "brew":
		tapprograms.RunCmdForTesting(ctx, prog, nil, nil)
	case "importgit":
		_, _ = gitbroker.RunImportGitForTesting(ctx, prog, nil)
	case "aws":
		_ = awsauth.ExecRunner()(ctx, []string{prog})
	case "replaygit":
		_ = packsrc.GitRunForTesting(ctx, prog)
	}
}

package packsrc

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestInterruptOfReplayGitEndsItsGrandchild: scratch.gitRun runs git under the budget's context, which
// nothing cancels here. A real SIGINT, sent once the grandchild runs, must end it. Ignoring SIGINT in the
// test makes a removed handler fail by timeout rather than by killing the test binary.
func TestInterruptOfReplayGitEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	h := procgrouptest.NewHolder(t)
	git := filepath.Join(dir, "git")
	procgrouptest.WriteProgram(t, git, h, "")
	sc := &scratch{gitBin: git, repo: repo, b: budget{ctx: context.Background()}}
	signal.Ignore(os.Interrupt)
	t.Cleanup(func() { signal.Reset(os.Interrupt) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = sc.gitRun("", nil, nil, "rev-parse", "HEAD")
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) }, done)
}

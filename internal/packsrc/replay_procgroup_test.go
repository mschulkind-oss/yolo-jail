package packsrc

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestCancelledReplayGitEndsItsGrandchild: scratch.gitRun runs git with procgroup.Command under the
// budget's context. Cancelling that context must end the grandchild git started.
func TestCancelledReplayGitEndsItsGrandchild(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	h := procgrouptest.NewHolder(t)
	git := filepath.Join(dir, "git")
	procgrouptest.WriteProgram(t, git, h, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc := &scratch{gitBin: git, repo: repo, b: budget{ctx: ctx}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = sc.gitRun("", nil, nil, "rev-parse", "HEAD")
	}()
	procgrouptest.AwaitGrandchildEnd(t, h, cancel, done)
}

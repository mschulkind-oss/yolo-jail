package cli

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestPreparationOutputRecipeEditCancelsPausedChild(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := readyForABackgroundAdvance(t)
	pf.agentUpdates(t, `{"treepool":"next-launch"}`)
	stubPreparationWorkerStart(t)
	started, cancelled := make(chan struct{}), make(chan struct{})
	var once, cancelOnce sync.Once
	pf.child = func(ctx context.Context, _ forkBuild) int {
		once.Do(func() { close(started) })
		<-ctx.Done()
		cancelOnce.Do(func() { close(cancelled) }) // a stale child may be started again before the tick records the edit
		return 1
	}
	_, _ = pf.launch(t, "podman", nil)
	before, _ := readPreparationSnapshot(poolKeyA)
	ctx, stop := context.WithCancel(context.Background())
	ticks := make(chan time.Time)
	done := make(chan error, 1)
	go func() { done <- runPreparationScheduler(ctx, ticks, io.Discard) }()
	ticks <- pf.now
	select {
	case <-started:
	case <-time.After(eventGuard):
		stop()
		<-done
		t.Fatal("child never started")
	}
	manifest := filepath.Join(pf.packs, "treepool", "pack.json")
	b, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, manifest, strings.ReplaceAll(string(b), `"source":`, `"produces":["different-output"],"source":`))
	ticks <- pf.now
	select {
	case <-cancelled:
	case <-time.After(eventGuard):
		stop()
		<-done
		t.Fatal("output-only recipe edit did not cancel stale child")
	}
	// TWO OBSERVERS CANCEL THE CHILD: the scheduler's tick refresh, and the shared worker's demand
	// monitor, which polls every sharedDemandPoll and may see the edit first. So the cancel does not
	// mean the tick has recorded the new generation yet; stopping the scheduler then cuts that refresh
	// short. Wait for the record the tick writes, then stop.
	var state preparationState
	var i int
	deadline := time.Now().Add(eventGuard)
	for {
		state, err = loadPreparationState()
		i = preparationRecordIndex(state, poolKeyA, "podman", patchedTestPlatform)
		if err == nil && i >= 0 && state.Subscriptions[i].Generation > before.Generation || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	<-done
	if err != nil || i < 0 || state.Subscriptions[i].Generation <= before.Generation || state.Subscriptions[i].ServingEntry != "" {
		t.Fatalf("stale admission survived recipe edit: before=%+v state=%+v err=%v", before, state, err)
	}
	if retained := state.Subscriptions[i].Retained; retained == nil || retained.Generation != before.Generation {
		t.Fatalf("old diagnostic was relabelled with the new generation: %+v", state.Subscriptions[i])
	}
}

func TestPreparationScopedFilteredSnapshotsRetireOnlyOwnedCopies(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)
	manifest := filepath.Join(pf.home, ".config", "yolo-jail", "config.jsonc")
	b, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, manifest, strings.Replace(string(b), `"name":"treepool"`, `"name":"treepool","exclude":["unused"]`, 1))
	records := []preparationRecord{{Key: poolKeyA, Runtime: "podman", Platform: patchedTestPlatform}}
	unrelated, _, err := packload.ProcessPackDir(packstage.Spec{Root: t.TempDir()}, "unrelated-reader", "", "")
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := os.ReadDir(packload.ProcessTreeLocation())
	if err != nil {
		t.Fatal(err)
	}
	previous := map[string]bool{}
	for _, entry := range baseline {
		previous[entry.Name()] = true
	}
	for i := 0; i < 8; i++ {
		current, release, err := scopedPreparationTrees(context.Background(), records)
		if err != nil {
			release()
			t.Fatal(err)
		}
		f := current[poolKeyA+"\x00podman\x00"+patchedTestPlatform]
		if _, err := f.ReadSeries(); err != nil {
			release()
			t.Fatal(err)
		}
		release()
		if _, err := os.Stat(unrelated); err != nil {
			t.Fatalf("scope removed another reader's tree: %v", err)
		}
	}
	entries, err := os.ReadDir(packload.ProcessTreeLocation())
	if err != nil {
		t.Fatal(err)
	}
	// Selection may retain one shared filtered view; eight preparation scopes must
	// not retain eight generations or any of their leased temporary scratch trees.
	added := 0
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tmp-") {
			t.Fatalf("scoped scratch retained: %s", entry.Name())
		}
		if !previous[entry.Name()] {
			added++
		}
	}
	if added > 1 {
		t.Fatalf("retained %d new trees for one content key", added)
	}
}

func TestPreparationScopedWorkingTreeSnapshotsRetireOwnedCopies(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	base := t.TempDir()
	t.Setenv("HOME", base)
	t.Setenv("XDG_DATA_HOME", filepath.Join(base, "data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	clone := filepath.Join(base, "local-pack-clone")
	packDir := filepath.Join(clone, "yolo-packs")
	writeFile(t, filepath.Join(packDir, "pack.toml"), "name = \"localwt\"\n")
	gitCmd := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = clone
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	gitCmd("init", "-b", "main")
	gitCmd("remote", "add", "origin", "https://github.com/example/localwt.git")
	gitCmd("config", "user.email", "test@example.com")
	gitCmd("config", "user.name", "Test")
	gitCmd("add", ".")
	gitCmd("-c", "commit.gpgsign=false", "commit", "-m", "init")
	writeFile(t, filepath.Join(packDir, "dirty.txt"), "uncommitted")

	store := &packsrc.Store{Dir: paths.PacksDir()}
	if err := store.SaveLocalCopyRecord(packsrc.LocalCopyDecision{
		Name: "localwt", Ref: "main", Clone: clone, Copy: packsrc.CopyWorkingTree, LocalDirty: true,
	}); err != nil {
		t.Fatal(err)
	}

	entry := config.PackEntry{
		Source:     "git+https://github.com/example/localwt.git?ref=main",
		Subdir:     "yolo-packs",
		Name:       "localwt",
		Local:      clone,
		LocalDirty: true,
	}

	unrelated, _, err := packload.ProcessPackDir(packstage.Spec{Root: t.TempDir()}, "unrelated-wt-reader", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		resolver, release := preparationScopedResolver(context.Background())
		p, err := resolver(entry)
		if err != nil {
			release()
			t.Fatalf("iteration %d: resolver(localwt): %v", i, err)
		}
		if p == nil || p.Name != "localwt" {
			release()
			t.Fatalf("iteration %d: unexpected pack %+v", i, p)
		}
		snapDir := p.Root
		if _, err := os.Stat(snapDir); err != nil {
			release()
			t.Fatalf("iteration %d: snapshot %s missing before release: %v", i, snapDir, err)
		}
		snapParent := filepath.Dir(snapDir)
		release()
		if _, err := os.Stat(snapDir); !os.IsNotExist(err) {
			t.Fatalf("iteration %d: release retained working-tree snapshot %s (err=%v)", i, snapDir, err)
		}
		if strings.HasPrefix(filepath.Base(snapParent), ".tmp-snapshot-") {
			if _, err := os.Stat(snapParent); !os.IsNotExist(err) {
				t.Fatalf("iteration %d: release retained working-tree snapshot temp dir %s (err=%v)", i, snapParent, err)
			}
		}
		if _, err := os.Stat(unrelated); err != nil {
			t.Fatalf("release removed unrelated process pack dir: %v", err)
		}
	}
}

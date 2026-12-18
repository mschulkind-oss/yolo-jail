package cli

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
)

// lockWaitPanelWriter releases the other launch's lock only after its wait is visible.
// This drives the real Acquire callback without a sleep or a scheduling deadline.
type lockWaitPanelWriter struct {
	release func()
	once    sync.Once
}

func (w *lockWaitPanelWriter) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "○") && strings.Contains(string(p), "waiting for pid") {
		w.once.Do(w.release)
	}
	return len(p), nil
}

func lockWaitBuildReport(t *testing.T, f packload.Fork, w io.Writer) (*poolItem, *buildRun) {
	t.Helper()
	cfg := progress.Config{Live: true, Immediate: true, Plain: true,
		Width: func() int { return 240 }, Height: func() int { return 24 }}
	p := newBuildPool(w, cfg, false, "", "podman", 0, 0, &run.ActInterrupt{})
	p.addFork(f, nil)
	p.panel = cfg.StartPanel(w)
	t.Cleanup(p.panel.Done)
	it := p.items[0]
	it.panelItem = p.panel.AddItem(f.ShortLabel(), "")
	b := p.report.begin(buildStart{fork: f, what: "test revision", shortReason: "first build", line: f.Build}, it)
	t.Cleanup(b.closeLog)
	return it, b
}

func TestBuildReportLockWaitChangesBootingPanelToWaiting(t *testing.T) {
	it, b := lockWaitBuildReport(t, packload.Fork{Pack: "forkpack", Bin: "probetool"}, io.Discard)
	if got := it.panelItem.SummaryLine(); !strings.Contains(got, "● forkpack/probetool  first build  booting build jail") {
		t.Fatalf("initial panel is not active and booting: %s", got)
	}
	detail := "waiting for pid 123's build of it, at most 20m0s"
	b.phase(detail)
	if got := it.panelItem.SummaryLine(); !strings.Contains(got, "○ forkpack/probetool  waiting ("+detail+")") || strings.Contains(got, "booting") {
		t.Errorf("lock wait is not visibly waiting on the other build: %s", got)
	}
	// Even a run that previously booted must leave that state while waiting on another build.
	b.ready()
	b.phase(detail)
	if b.booted {
		t.Error("lock wait kept the previous jail's booted state")
	}
}

func TestBuildReportLockWaitReusesWinner(t *testing.T) {
	for _, afterLock := range []bool{false, true} {
		t.Run(fmt.Sprintf("afterLock=%t", afterLock), func(t *testing.T) {
			f := forkBuildHome(t)
			b := forkBuild{Fork: f, Commit: forkTestCommit, Platform: "linux/arm64"}
			var out, errw bytes.Buffer
			var winner *capture.Entry
			if afterLock {
				winner = &capture.Entry{Key: "winner"}
			} else {
				withFakeCaptureJail(t, fakeBuildJail(t, new(run.Options), probetoolBuilt))
				var err error
				winner, err = buildForkLocked(b, &out, &errw)
				if err != nil {
					t.Fatalf("building winner: %v\n%s", err, errw.String())
				}
			}
			withFakeCaptureJail(t, func(run.Options) int { t.Error("waiter started another build jail"); return 1 })
			holder, err := pidlock.Acquire(b.lockPath(), pidlock.NoWait, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Release()
			w := &lockWaitPanelWriter{release: holder.Release}
			it, report := lockWaitBuildReport(t, f, w)
			mode := buildMode{run: report, lock: pidlock.Mode{Wait: true, Bound: 30 * time.Second}}
			if afterLock {
				mode.afterLock = func() (*capture.Entry, error, bool) { return winner, nil, true }
			}
			entry, err := buildFork(b, mode, &out, &errw, false)
			if err != nil || entry == nil || entry.Key != winner.Key {
				t.Fatalf("waiter did not take the winner: entry=%v err=%v\n%s", entry, err, errw.String())
			}
			report.done("using the winner")
			it.end()
			if got := it.panelItem.SummaryLine(); !strings.Contains(got, "✓ forkpack/probetool  reused") || strings.Contains(got, "built") {
				t.Errorf("waiter did not complete as reused: %s", got)
			}
			if got := it.pool.panel.SummaryLine(); !strings.Contains(got, "1 reused") || strings.Contains(got, "built") {
				t.Errorf("pool counted reuse as a build: %s", got)
			}
		})
	}
}

func TestBuildReportLockWaitRestoresBootingForNewJail(t *testing.T) {
	f := forkBuildHome(t)
	b := forkBuild{Fork: f, Commit: forkTestCommit, Platform: "linux/arm64"}
	holder, err := pidlock.Acquire(b.lockPath(), pidlock.NoWait, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	w := &lockWaitPanelWriter{release: holder.Release}
	it, report := lockWaitBuildReport(t, f, w)
	fake := fakeBuildJail(t, new(run.Options), probetoolBuilt)
	runs := 0
	withFakeCaptureJail(t, func(o run.Options) int {
		runs++
		got := it.panelItem.SummaryLine()
		if !strings.Contains(got, "● forkpack/probetool  first build  booting build jail") || strings.Contains(got, "waiting") {
			t.Errorf("new build jail did not restore active booting state: %s", got)
		}
		return fake(o)
	})
	entry, err := buildFork(b, buildMode{run: report, lock: pidlock.Mode{Wait: true, Bound: 30 * time.Second}}, io.Discard, io.Discard, false)
	if err != nil || entry == nil || runs != 1 {
		t.Fatalf("waiter did not build after acquiring lock: entry=%v err=%v runs=%d", entry, err, runs)
	}
	report.done("built after waiting")
	it.end()
	if got := it.pool.panel.SummaryLine(); !strings.Contains(got, "1 built") || strings.Contains(got, "reused") {
		t.Errorf("new build counted as reused: %s", got)
	}
}

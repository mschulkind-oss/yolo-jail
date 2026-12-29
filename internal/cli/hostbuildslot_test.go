package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// hostSlotSeams points the slot pool at dir with cpus CPUs and a retry the test fires by hand.
func hostSlotSeams(t *testing.T, dir string, cpus int) chan time.Time {
	t.Helper()
	t.Setenv("YOLO_MAX_HOST_BUILDS", "")
	retry := make(chan time.Time)
	oldDir, oldRetry := hostBuildSlotDir, hostBuildSlotRetry
	hostBuildSlotDir = func() string { return dir }
	hostBuildSlotRetry = func() <-chan time.Time { return retry }
	t.Cleanup(func() { hostBuildSlotDir, hostBuildSlotRetry = oldDir, oldRetry })
	standInCPUs(t, cpus)
	return retry
}

type slotFrames struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *slotFrames) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *slotFrames) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func (l *slotFrames) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.b.Reset()
}

func TestHostBuildSlotCapsHoldersAtK(t *testing.T) {
	retry := hostSlotSeams(t, t.TempDir(), 4) // podman: K = 2
	k := run.SlotBuildJailsOn("podman", 4)
	var releases []func()
	for i := 0; i < k; i++ {
		rel, err := acquireHostBuildSlot("podman", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, rel)
	}
	waiting := make(chan int, 1)
	got := make(chan func(), 1)
	go func() {
		rel, err := acquireHostBuildSlot("podman", nil, func(k int) { waiting <- k })
		if err != nil {
			t.Error(err)
		}
		got <- rel
	}()
	if n := <-waiting; n != k {
		t.Fatalf("wait reported K=%d, want %d", n, k)
	}
	select {
	case <-got:
		t.Fatal("a slot was granted beyond K")
	default:
	}
	releases[0]()
	var rel func()
	for {
		select {
		case rel = <-got:
			goto freed
		case retry <- time.Time{}:
		}
	}
freed:
	rel()
	for _, r := range releases[1:] {
		r()
	}
}

func TestHostBuildSlotWaitHonorsCancel(t *testing.T) {
	hostSlotSeams(t, t.TempDir(), 2) // K = 1
	rel, err := acquireHostBuildSlot("podman", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rel()
	cancel := make(chan struct{})
	errc := make(chan error, 1)
	waiting := make(chan struct{})
	go func() {
		_, err := acquireHostBuildSlot("podman", cancel, func(int) { close(waiting) })
		errc <- err
	}()
	<-waiting
	close(cancel)
	if err := <-errc; !errors.Is(err, errHostBuildSlotCancelled) {
		t.Fatalf("err = %v, want cancelled", err)
	}
}

func TestHostBuildSlotRuntimesAndDirsDoNotContend(t *testing.T) {
	dir := t.TempDir()
	hostSlotSeams(t, dir, 2) // K = 1 on podman, 1 on container
	a, err := acquireHostBuildSlot("podman", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a()
	b, err := acquireHostBuildSlot("container", nil, nil)
	if err != nil {
		t.Fatalf("a different runtime contended: %v", err)
	}
	defer b()
	for _, name := range []string{"build-slot-podman-0.lock", "build-slot-container-0.lock"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Error(err)
		}
	}
	other := t.TempDir()
	hostBuildSlotDir = func() string { return other }
	c, err := acquireHostBuildSlot("podman", nil, nil)
	if err != nil {
		t.Fatalf("a different state directory contended: %v", err)
	}
	c()
}

func TestHostBuildSlotUnwritableDirFailsOpenWithOneWarning(t *testing.T) {
	file := filepath.Join(t.TempDir(), "notadir")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	hostSlotSeams(t, filepath.Join(file, "locks"), 2)
	hostBuildSlotWarned = sync.Once{}
	var out strings.Builder
	pr := richtext.Printer{W: &out}
	for i := 0; i < 2; i++ {
		rel, ok := holdHostBuildSlot(packload.Fork{Pack: "p", Bin: "b"}, buildMode{runtime: "podman"}, pr)
		if !ok {
			t.Fatal("a broken lock directory refused the build")
		}
		rel()
	}
	if n := strings.Count(out.String(), "host build slots are unavailable"); n != 1 {
		t.Fatalf("warned %d times, want once:\n%s", n, out.String())
	}
}

// The wait text replaces the build's phase; once the slot is granted the build's own state and its
// "in its build jail" phase must be visible again, not left as the wait.
func TestHostBuildSlotWaitRestoresBuildJailPhase(t *testing.T) {
	retry := hostSlotSeams(t, t.TempDir(), 2) // K = 1
	holder, err := acquireHostBuildSlot("podman", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := packload.Fork{Pack: "forkpack", Bin: "probetool"}
	frames := &slotFrames{}
	it, b := lockWaitBuildReport(t, f, frames)
	mode := buildMode{runtime: "podman", run: b}
	b.phase(buildJailPhase)
	type result struct {
		release func()
		ok      bool
	}
	done := make(chan result, 1)
	go func() {
		rel, ok := holdHostBuildSlot(f, mode, richtext.Printer{})
		done <- result{rel, ok}
	}()
	// The waiting panel is visible while the slot is held by another build.
	retry <- time.Time{}
	if got := it.panelItem.SummaryLine(); !strings.Contains(got, "waiting for a host build slot (1/1 busy)") {
		t.Fatalf("wait not shown: %s", got)
	}
	frames.reset()
	holder()
	var r result
	for {
		select {
		case r = <-done:
			goto acquired
		case retry <- time.Time{}:
		}
	}
acquired:
	if !r.ok {
		t.Fatal("slot refused")
	}
	defer r.release()
	if got := it.panelItem.SummaryLine(); strings.Contains(got, "waiting") {
		t.Errorf("the panel still shows the wait: %s", got)
	}
	it.pool.panel.Tick()
	if got := frames.String(); !strings.Contains(got, buildJailPhase) || strings.Contains(got, "waiting for a host build slot") {
		t.Errorf("after the wait the progress line does not show %q: %q", buildJailPhase, got)
	}
}

func TestHostBuildSlotDefaultCapAtTwo(t *testing.T) {
	retry := hostSlotSeams(t, t.TempDir(), 12) // 12 CPUs would be 4 without the cap; default caps at 2
	var releases []func()
	for i := 0; i < 2; i++ {
		rel, err := acquireHostBuildSlot("podman", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, rel)
	}
	waiting := make(chan int, 1)
	got := make(chan func(), 1)
	go func() {
		rel, err := acquireHostBuildSlot("podman", nil, func(k int) { waiting <- k })
		if err != nil {
			t.Error(err)
		}
		got <- rel
	}()
	select {
	case n := <-waiting:
		if n != 2 {
			t.Fatalf("wait reported K=%d, want 2", n)
		}
	case rel := <-got:
		rel()
		for _, r := range releases {
			r()
		}
		t.Fatal("a 3rd host build slot was granted on a 12-CPU host, want default cap of 2")
	}
	releases[0]()
	var rel func()
	for {
		select {
		case rel = <-got:
			goto freed
		case retry <- time.Time{}:
		}
	}
freed:
	rel()
	for _, r := range releases[1:] {
		r()
	}
}

func TestHostBuildSlotEnvOverride(t *testing.T) {
	t.Run("YOLO_MAX_HOST_BUILDS raises cap above default", func(t *testing.T) {
		hostSlotSeams(t, t.TempDir(), 12)
		t.Setenv("YOLO_MAX_HOST_BUILDS", "3")
		var releases []func()
		for i := 0; i < 3; i++ {
			rel, err := acquireHostBuildSlot("podman", nil, func(int) {
				t.Errorf("slot %d waited unexpectedly with YOLO_MAX_HOST_BUILDS=3", i)
			})
			if err != nil {
				t.Fatal(err)
			}
			releases = append(releases, rel)
		}
		for _, r := range releases {
			r()
		}
	})
	t.Run("YOLO_MAX_HOST_BUILDS lowers cap to 1", func(t *testing.T) {
		hostSlotSeams(t, t.TempDir(), 12)
		t.Setenv("YOLO_MAX_HOST_BUILDS", "1")
		rel, err := acquireHostBuildSlot("podman", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer rel()
		cancel := make(chan struct{})
		waiting := make(chan int, 1)
		done := make(chan error, 1)
		go func() {
			_, err := acquireHostBuildSlot("podman", cancel, func(k int) { waiting <- k })
			done <- err
		}()
		select {
		case k := <-waiting:
			if k != 1 {
				t.Fatalf("wait reported K=%d, want 1", k)
			}
			close(cancel)
			<-done
		case err := <-done:
			t.Fatalf("2nd slot did not wait with YOLO_MAX_HOST_BUILDS=1 (err=%v)", err)
		}
	})
	t.Run("invalid YOLO_MAX_HOST_BUILDS falls back to default cap", func(t *testing.T) {
		for _, bad := range []string{"0", "-2", "notanumber"} {
			t.Run(bad, func(t *testing.T) {
				hostSlotSeams(t, t.TempDir(), 12)
				t.Setenv("YOLO_MAX_HOST_BUILDS", bad)
				var releases []func()
				for i := 0; i < 2; i++ {
					rel, err := acquireHostBuildSlot("podman", nil, nil)
					if err != nil {
						t.Fatal(err)
					}
					releases = append(releases, rel)
				}
				defer func() {
					for _, r := range releases {
						r()
					}
				}()
				cancel := make(chan struct{})
				waiting := make(chan int, 1)
				done := make(chan error, 1)
				go func() {
					_, err := acquireHostBuildSlot("podman", cancel, func(k int) { waiting <- k })
					done <- err
				}()
				select {
				case k := <-waiting:
					if k != 2 {
						t.Fatalf("wait reported K=%d, want 2", k)
					}
					close(cancel)
					<-done
				case err := <-done:
					t.Fatalf("3rd slot did not wait with invalid YOLO_MAX_HOST_BUILDS=%q (err=%v)", bad, err)
				}
			})
		}
	})
	t.Run("non-side-by-side runtime ignores override", func(t *testing.T) {
		hostSlotSeams(t, t.TempDir(), 12)
		t.Setenv("YOLO_MAX_HOST_BUILDS", "4")
		rel, err := acquireHostBuildSlot("container", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer rel()
		cancel := make(chan struct{})
		waiting := make(chan int, 1)
		done := make(chan error, 1)
		go func() {
			_, err := acquireHostBuildSlot("container", cancel, func(k int) { waiting <- k })
			done <- err
		}()
		select {
		case k := <-waiting:
			if k != 1 {
				t.Fatalf("wait reported K=%d, want 1", k)
			}
			close(cancel)
			<-done
		case err := <-done:
			t.Fatalf("2nd container slot did not wait (err=%v)", err)
		}
	})
}

func TestHostBuildSlotAtForkBuildCallSite(t *testing.T) {
	src, err := os.ReadFile("forkbuild.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	take, jail, reclaim := strings.Index(s, "holdHostBuildSlot(f, mode, pr)"), strings.Index(s, "rc := runJail(staging, b, streams)"), strings.LastIndex(s, "forkBuildWorkspaceReclaimable(admitCtx")
	if take < 0 || jail < 0 || reclaim < 0 || take > jail || jail > reclaim || !strings.Contains(s[take:jail], "defer releaseHostSlot()") {
		t.Fatal("buildForkUnderLock must take the host slot before runJail and hold it (defer) through reclaim")
	}
}

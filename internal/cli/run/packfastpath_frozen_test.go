package run

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

// packfastpath_frozen_test.go pins P6's launch fast path at the run call site: a warm launch whose
// packs are all commit-pinned and held does no refresh work, while a branch pack is refreshed
// every launch (LPC-D1). The store's policy is pinned in internal/packsrc/launchfrozen_test.go.

// refreshOnce runs one launch-time refresh and returns the span names it emitted.
func refreshOnce(t *testing.T) []string {
	t.Helper()
	var events []perf.Event
	perfLog := perf.New(nil, func(e perf.Event) { events = append(events, e) })
	refreshConfiguredPacks(func(string) {}, func(string) {}, perfLog, nil)
	var names []string
	for _, e := range events {
		if e.Kind == perf.KindStart {
			names = append(names, e.Name)
		}
	}
	return names
}

func TestRefreshPacksFastPathSkipsAHeldCommitPin(t *testing.T) {
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	sha := strings.TrimSpace(gitOut(t, repo, "rev-parse", "HEAD"))
	writeUserPacks(t, home, `[{"name": "gp", "source": "git+file://`+repo+`?ref=`+sha+`"}]`)

	first := refreshOnce(t)
	assertNamed(t, first, "refresh.fetch_step", true)
	assertNamed(t, first, "launch.pack_refresh_outcome", true)

	second := refreshOnce(t)
	assertNamed(t, second, "refresh.load_lock", false)
	assertNamed(t, second, "refresh.fetch_step", false)
	assertNamed(t, second, "launch.pack_refresh_outcome", true)
}

func TestRefreshPacksFastPathNeverSkipsABranchPack(t *testing.T) {
	home := hostRefreshEnv(t)
	repo := refreshGitRepo(t)
	writeUserPacks(t, home, `[{"name": "gp", "source": "git+file://`+repo+`?ref=main"}]`)

	refreshOnce(t)
	second := refreshOnce(t)
	assertNamed(t, second, "refresh.load_lock", true)
}

func assertNamed(t *testing.T, names []string, name string, want bool) {
	t.Helper()
	found := false
	for _, n := range names {
		if n == name {
			found = true
		}
	}
	if found != want {
		t.Errorf("span %q present=%v, want %v (spans: %v)", name, found, want, names)
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out.String()
}

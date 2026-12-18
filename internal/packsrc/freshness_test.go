package packsrc

import (
	"testing"
	"time"
)

func TestLaunchCheckPolicyIsUnifiedZeroCooldown(t *testing.T) {
	p := LaunchCheckPolicy()
	if p.Throttle != 0 {
		t.Fatalf("LaunchCheckPolicy().Throttle = %v, want 0 (no cooldown)", p.Throttle)
	}
	if p.Deadline != PackCheckDeadline {
		t.Fatalf("LaunchCheckPolicy().Deadline = %v, want PackCheckDeadline (%v)", p.Deadline, PackCheckDeadline)
	}

	// Pin the real Refresh path: a second launch 1 second after the first probes the remote
	// via ls-remote and picks up a newly pushed commit immediately, with zero wait.
	f := newRefreshFixture(t)
	git, ran, reset := recordingGit(t)
	f.store.Git = git
	c1 := f.head(t)
	pack := RefreshPack{Name: "p", Source: f.source("main")}
	opts := RefreshOptions{Now: func() time.Time { return f.now }, Throttle: p.Throttle}
	if _, err := f.store.Refresh([]RefreshPack{pack}, opts); err != nil {
		t.Fatal(err)
	}

	commitFile(t, f.repo, "two", "2")
	reset()
	f.now = f.now.Add(time.Second)
	outs, err := f.store.Refresh([]RefreshPack{pack}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !outs[0].Fetched || outs[0].Commit == c1 || ran("ls-remote") != 1 || ran("fetch") != 1 {
		t.Fatalf("second launch 1s later with LaunchCheckPolicy: %+v ls-remote=%d fetch=%d, want immediate probe + fetch",
			outs[0], ran("ls-remote"), ran("fetch"))
	}

	// Pin the patched-fork / patch_branch launchCheckDue path with the exact same policy:
	// a clean check 1 second ago is immediately due again on the next fresh launch.
	in := CheckInputs{Repo: "r", Ref: "main", PatchBranch: "git+file:///pb?ref=patch/pi"}
	r := &CheckRecord{CheckedAt: 100, Read: in, Check: &CheckFound{RefKind: "branch"}}
	if due, _ := launchCheckDue(r, in, time.Unix(101, 0), p.Throttle); !due {
		t.Fatalf("launchCheckDue 1s later with LaunchCheckPolicy = false, want true")
	}
}

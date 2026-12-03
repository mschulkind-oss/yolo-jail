package packsrc

// unrelatedhistory_test.go pins the ruling of 2026-12-01 (docs/reference/local-pack-clones.md#LPC-D18): a clone or
// patch branch that shares NO history with its remote's tip (the remote's history was replaced) keeps today's
// copy choice, but its line says so and names the update, never the force-push.

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// replaceOriginHistory force-pushes a NEW ROOT to main: origin's history is replaced, sharing no commit with
// any clone made before (the 2026-12-01 tillr case).
func (f *localCopyFixture) replaceOriginHistory(t *testing.T) {
	t.Helper()
	gitIn(t, f.pusher, "checkout", "-q", "--orphan", "fresh")
	gitIn(t, f.pusher, "rm", "-rfq", ".")
	commitFile(t, f.pusher, "pack.json", `{"name":"p","replaced":true}`)
	commitFile(t, f.pusher, "more.md", "more")
	gitIn(t, f.pusher, "push", "-q", "--force", "origin", "fresh:main")
}

func TestAClonesWithNoSharedHistoryWithOriginIsReportedNotForcePushed(t *testing.T) {
	for _, dirty := range []bool{false, true} {
		f := newLocalCopyFixture(t)
		f.launch(t, f.source, f.clone)
		commitFile(t, f.clone, "mine.md", "mine")
		if dirty {
			write(t, filepath.Join(f.clone, "wip.md"), "wip")
		}
		f.replaceOriginHistory(t)
		o := f.launch(t, f.source, f.clone)
		d := o.Local
		if d == nil || d.Copy != CopyWorkingTree || d.Relation != relUnrelated || !d.Warn {
			t.Fatalf("dirty=%v decision = %+v, want the working tree, unrelated, warned", dirty, d)
		}
		line, _ := o.LocalLine()
		q := shquote.QuoteDisplay(f.clone)
		for _, want := range []string{"shares no history with origin", "origin's history was replaced",
			"mv " + q + " " + q + ".old && git clone file://" + f.bare + " " + q,
			"git -C " + q + " fetch -- origin main && git -C " + q + " reset --hard origin/main",
			"git pull refuses unrelated histories"} {
			if !strings.Contains(line, want) {
				t.Errorf("dirty=%v line %q lacks %q", dirty, line, want)
			}
		}
		if strings.Contains(line, "force") {
			t.Errorf("dirty=%v the line offers a force-push over origin's replaced history: %q", dirty, line)
		}
	}
}

func TestAPatchBranchSharingNoHistoryWithTheRemoteIsReportedNotForcePushed(t *testing.T) {
	f := newCheckoutFixture(t)
	local := f.localMine(t, "origin/mine", 1)
	f.launch(t)
	gitIn(t, f.pusher, "checkout", "-q", "--orphan", "fresh")
	gitIn(t, f.pusher, "rm", "-rfq", ".")
	commitFile(t, f.pusher, "f.txt", thirtyLines(map[int]string{3: "three"}))
	gitIn(t, f.pusher, "push", "-q", "--force", "origin", "fresh:mine")
	f.now = f.now.Add(2 * time.Minute)
	r := f.launch(t).Record.PatchBranch
	if r.Commit != local || r.Copy != "local" || !r.Unrelated || !r.Loud() {
		t.Fatalf("resolved = %+v, want the local %s, unrelated, loud", r, local)
	}
	q := shquote.Quote(f.machine)
	wantLine(t, r, f.now, "shares no history with origin", "origin's history was replaced",
		"`git -C "+q+" fetch -- origin mine` then `git -C "+q+" branch -f -- mine origin/mine`")
	if line := r.Line(f.now); strings.Contains(line, "force") {
		t.Errorf("the line offers a force-push: %q", line)
	}
}

package gitbroker

import (
	"github.com/mschulkind-oss/yolo-jail/internal/gitproto"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

// A push request's headline counts its refs and names the remote, never a ref: a ref name
// is the agent's text, so it is in Refs alone, and a remote that is not safe to show
// unescaped is not named.
func TestPushAboutCountsTheRefsAndNamesOnlyASafeRemote(t *testing.T) {
	refs := []string{"refs/heads/feat/skip-<T>-check", "refs/heads/ma\u200bin"}
	a := pushAbout("github.com/o/r", nil, refs)
	if a.Action != brokerstore.ActionPush || a.Target != "github.com/o/r" || a.Headline != "push 2 refs to github.com/o/r" || !slices.Equal(a.Refs, refs) {
		t.Fatalf("%+v", a)
	}
	if a := pushAbout("github.com/o/r", nil, refs[:1]); a.Headline != "push 1 ref to github.com/o/r" {
		t.Fatalf("%+v", a)
	}
	if a := pushAbout("https://h/o/r?a=1&b=<x>", nil, refs); a.Target != "a git remote" || a.Headline != "push 2 refs to a git remote" {
		t.Fatalf("%+v", a)
	}
}

// A push request's headline marks a new branch, an update that may be a force push (the
// broker never sees the objects, so it cannot tell), a deletion, and refs of the same push
// that need no approval and go through with it.
func TestPushAboutMarksNewBranchesUpdatesAndRefsThatRideAlong(t *testing.T) {
	const z, a, b = "0000000000000000000000000000000000000000", "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"
	cmds := []gitproto.Command{{Old: z, New: a, Ref: "refs/heads/new"}, {Old: a, New: b, Ref: "refs/heads/old"},
		{Old: a, New: z, Ref: "refs/heads/gone"}, {Old: a, New: b, Ref: "refs/heads/covered"}}
	for _, c := range []struct {
		needs []string
		want  string
	}{
		{[]string{"refs/heads/new"}, "push 1 ref to github.com/o/r (1 new branch, 3 other refs need no approval and go with it)"},
		{[]string{"refs/heads/old"}, "push 1 ref to github.com/o/r (1 update that may be a force push, 3 other refs need no approval and go with it)"},
		{[]string{"refs/heads/gone", "refs/heads/old", "refs/heads/new", "refs/heads/covered"}, "push 4 refs to github.com/o/r (1 new branch, 2 updates that may be force pushes, 1 deletion)"},
	} {
		got := pushAbout("github.com/o/r", cmds, c.needs)
		if got.Headline != c.want || !brokerstore.SafeLabel(got.Headline) {
			t.Fatalf("%v: %q, want %q", c.needs, got.Headline, c.want)
		}
	}
	one := []gitproto.Command{{Old: z, New: a, Ref: "refs/heads/new"}, {Old: a, New: b, Ref: "refs/heads/x"}}
	if h := pushAbout("github.com/o/r", one, []string{"refs/heads/new"}).Headline; !strings.Contains(h, "1 other ref needs no approval and goes with it") {
		t.Fatal(h)
	}
}

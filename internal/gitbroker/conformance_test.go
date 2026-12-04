package gitbroker

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	kit "github.com/mschulkind-oss/yolo-jail/internal/callbrokerconformance"
	"github.com/mschulkind-oss/yolo-jail/internal/gitproto"
)

// conformanceGit is the native git adapter for the common callbrokerconformance state script:
// the real broker behind the real git remote helper for acts, the host access protocol for
// evaluate and ask, and the real approval store. The write is a push of one commit to main;
// "different input" is a push of another commit, so the digest the approval binds changes.
type conformanceGit struct {
	f         *fixture
	old, a, b string
	writes    int
}

func newConformanceGit(t *testing.T, o fixtureOpts) *conformanceGit {
	t.Helper()
	o.sshBody = "tee"
	f := newFixtureOpts(t, o)
	c := &conformanceGit{f: f, old: f.upstreamRef("refs/heads/main")}
	f.commit("approved")
	c.a = mustGit(t, f.ws, "rev-parse", "HEAD")
	f.commit("different")
	c.b = mustGit(t, f.ws, "rev-parse", "HEAD")
	return c
}

// target is the commit the call's stdin names: the approved one, or the changed one.
func (c *conformanceGit) target(call kit.Call) string {
	if string(call.Stdin) == "different\n" {
		return c.b
	}
	return c.a
}

func (c *conformanceGit) proposal(call kit.Call) gitproto.PushProposal {
	return gitproto.PushProposal{Service: serviceReceivePack, URL: c.f.broker.bound.Repos[0],
		Commands: []gitproto.Command{{Old: c.old, New: c.target(call), Ref: "refs/heads/main"}}, PushOptions: []string{}}
}

func (c *conformanceGit) counts(t *testing.T) kit.Counts {
	t.Helper()
	requests, grants, err := ApprovalStore().List()
	if err != nil {
		t.Fatal(err)
	}
	got := kit.Counts{Writes: c.writes}
	for _, r := range requests {
		if r.State == "pending" {
			got.Pending++
		}
	}
	for _, g := range grants {
		got.GrantUses += g.Uses
	}
	return got
}

func (c *conformanceGit) call(t *testing.T, op string, call kit.Call) (kit.Observation, error) {
	t.Helper()
	if op != "act" {
		answer := hostProposal(t, c.f, op, c.proposal(call))
		raw, _ := json.Marshal(answer)
		v, _ := answer["verdict"].(string)
		return kit.Observation{Verdict: v, Output: string(raw), Counts: c.counts(t)}, nil
	}
	if call.Argv[0] == "ls-remote" {
		out, err := c.f.git(call.Argv...)
		o := kit.Observation{Output: out}
		if err == nil {
			o.Verdict = "runs"
		}
		o.Counts = c.counts(t)
		return o, err
	}
	// Every push starts from the same upstream main, so a replay is a real second push.
	mustGit(t, c.f.bare, "update-ref", "refs/heads/main", c.old)
	out, err := c.f.git("push", "origin", c.target(call)+":refs/heads/main")
	o := kit.Observation{Output: out}
	switch {
	case err == nil:
		o.Verdict = "runs"
		c.writes++
	case strings.Contains(out, "(needs approval: r-"):
		o.Verdict, err = "asks", nil
	default:
		o.Verdict, err = "refused", nil
	}
	o.Counts = c.counts(t)
	return o, err
}

func (c *conformanceGit) approve(t *testing.T) (kit.Observation, error) {
	t.Helper()
	requests, _, err := ApprovalStore().List()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range requests {
		if r.State == "pending" {
			if _, err := ApprovalStore().Decide(r.ID, "pending", brokerstore.Decision{}); err != nil {
				return kit.Observation{}, err
			}
			return kit.Observation{Verdict: "approved", Counts: c.counts(t)}, nil
		}
	}
	t.Fatal("no actual pending request")
	return kit.Observation{}, nil
}

func TestConformanceGitLifecycle(t *testing.T) {
	c := newConformanceGit(t, fixtureOpts{})
	if err := kit.CheckLifecycle(context.Background(), kit.Adapter{
		Call:       func(_ context.Context, op string, call kit.Call) (kit.Observation, error) { return c.call(t, op, call) },
		Approve:    func(context.Context) (kit.Observation, error) { return c.approve(t) },
		Read:       kit.Call{Argv: []string{"ls-remote", "origin", "refs/heads/main"}},
		Write:      kit.Call{Argv: []string{"push"}, Stdin: []byte("approved\n")},
		ReadOutput: "refs/heads/main",
	}); err != nil {
		t.Fatal(err)
	}
	// Only the approved exact push moved main; the changed push and the replay were refused
	// against a main put back to its base before each push.
	if c.writes != 1 || c.f.upstreamRef("refs/heads/main") != c.old {
		t.Fatalf("ran %d pushes, main %s want 1 push and base %s", c.writes, c.f.upstreamRef("refs/heads/main"), c.old)
	}
}

// Source-specific refusals and the inert case: a proposal for an unapproved URL is refused
// before the upstream is contacted, and a workspace whose selected pack grants no read is
// refused for every operation. Neither files a request or touches the remote.
func TestConformanceGitRefusalsAndInert(t *testing.T) {
	c := newConformanceGit(t, fixtureOpts{})
	call := func(_ context.Context, call kit.Call) (kit.Observation, error) {
		p := c.proposal(call)
		p.URL = "git@unapproved.test:o/r.git"
		answer := hostProposal(t, c.f, "ask", p)
		raw, _ := json.Marshal(answer)
		v, _ := answer["verdict"].(string)
		return kit.Observation{Verdict: v, Output: string(raw), Counts: c.counts(t)}, nil
	}
	if err := kit.CheckRefusals(context.Background(), call, kit.Counts{}, []kit.Refusal{{Name: "unapproved URL", Call: kit.Call{Argv: []string{"push"}, Stdin: []byte("approved\n")}}}); err != nil {
		t.Fatal(err)
	}
	if c.f.sshRan() {
		t.Fatal("a refused proposal contacted the upstream")
	}
	inert := newConformanceGit(t, fixtureOpts{noRead: true})
	for _, op := range []string{"evaluate", "ask"} {
		o, err := inert.call(t, op, kit.Call{Argv: []string{"push"}, Stdin: []byte("approved\n")})
		if err != nil || o.Verdict != "refused" || o.Counts != (kit.Counts{}) || inert.f.sshRan() {
			t.Fatalf("%s without a read grant: %+v %v", op, o, err)
		}
	}
}

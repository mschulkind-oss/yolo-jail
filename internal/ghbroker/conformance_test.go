package ghbroker

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	kit "github.com/mschulkind-oss/yolo-jail/internal/callbrokerconformance"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// conformanceGH is the native GitHub adapter for the common callbrokerconformance state
// script: the real Broker through ServeContext, a fake host gh Runner for reads and an execute hook
// that counts every write, and the real approval store.
type conformanceGH struct {
	b      *Broker
	writes atomic.Int32
	jail   string
}

const conformanceGHReadOutput = "ran pr view --repo=o/r 1"
const conformanceGHSecret = "ghp_conformance_synthetic_token"

func newConformanceGH(t *testing.T) *conformanceGH {
	t.Helper()
	b, _ := windowFixture(t)
	// Reads run through the Runner (a fake host gh that echoes what it ran); writes through execute.
	b.runner = newRunnerFixture(t, "2.101.0", nil).r
	f := &conformanceGH{b: b, jail: paths.JailShortHash(b.authority.scope.Container)}
	b.execute = func(_ context.Context, argv []string, _ []byte, out, _ func([]byte)) RunResult {
		if len(argv) == 2 && argv[0] == "api" && strings.HasPrefix(argv[1], "repos/") && strings.Contains(argv[1], "/issues/") {
			out([]byte(`{"number":1,"pull_request":{}}`))
			return RunResult{Exit: 0}
		}
		f.writes.Add(1)
		return RunResult{Exit: 0}
	}
	return f
}

func (f *conformanceGH) counts(t *testing.T) kit.Counts {
	t.Helper()
	requests, grants, err := f.b.store.List()
	if err != nil {
		t.Fatal(err)
	}
	got := kit.Counts{Writes: int(f.writes.Load())}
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

func conformanceGHRequest(call kit.Call, op string) Request {
	r := Request{Argv: call.Argv, Repo: "o/r", Stdin: call.Stdin, StdinSent: call.Stdin != nil}
	if op != "act" {
		r.Op, r.Version, r.Mode = op, AccessProtocolVersion, op
	}
	return r
}

func (f *conformanceGH) call(t *testing.T, op string, call kit.Call) (kit.Observation, error) {
	t.Helper()
	var stdout, stderr strings.Builder
	code := f.b.ServeContext(context.Background(), conformanceGHRequest(call, op), f.jail,
		func(p []byte) { stdout.Write(p) }, func(p []byte) { stderr.Write(p) })
	o := kit.Observation{Output: stdout.String() + stderr.String(), Counts: f.counts(t)}
	switch {
	case op != "act":
		var v evaluation
		if err := json.Unmarshal([]byte(stdout.String()), &v); err != nil {
			return o, fmt.Errorf("%s answer: %w", op, err)
		}
		o.Verdict = v.Verdict
		if code != 0 {
			return o, fmt.Errorf("%s exit %d", op, code)
		}
	case code == 0:
		o.Verdict = "runs"
	case code == ExitTempFail:
		o.Verdict = "asks"
	case code == ExitUsage || code == ExitNoPerm:
		o.Verdict = "refused"
	default:
		return o, fmt.Errorf("unexpected exit %d: %s", code, o.Output)
	}
	return o, nil
}

func (f *conformanceGH) approve(t *testing.T) (kit.Observation, error) {
	t.Helper()
	requests, _, err := f.b.store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range requests {
		if r.State == "pending" {
			if _, err := f.b.store.Decide(r.ID, "pending", brokerstore.Decision{}); err != nil {
				return kit.Observation{}, err
			}
			return kit.Observation{Verdict: "approved", Counts: f.counts(t)}, nil
		}
	}
	t.Fatal("no actual pending request")
	return kit.Observation{}, nil
}

func TestConformanceGitHubLifecycle(t *testing.T) {
	f := newConformanceGH(t)
	if err := kit.CheckLifecycle(context.Background(), kit.Adapter{
		Call:       func(_ context.Context, op string, c kit.Call) (kit.Observation, error) { return f.call(t, op, c) },
		Approve:    func(context.Context) (kit.Observation, error) { return f.approve(t) },
		Read:       kit.Call{Argv: []string{"pr", "view", "1", "-R", "o/r"}},
		Write:      kit.Call{Argv: []string{"pr", "comment", "1", "--body-file", "-"}, Stdin: []byte("hello\n")},
		ReadOutput: conformanceGHReadOutput,
		Secrets:    []string{conformanceGHSecret},
	}); err != nil {
		t.Fatal(err)
	}
	if f.writes.Load() != 1 {
		t.Fatalf("host gh ran %d writes, want exactly the one approved", f.writes.Load())
	}
}

// Source-specific refusals and the inert case: out-of-scope repositories and unreviewed
// grammar refuse before any request or effect, and an evaluate of a write never files one.
func TestConformanceGitHubRefusalsAndInert(t *testing.T) {
	f := newConformanceGH(t)
	call := func(_ context.Context, c kit.Call) (kit.Observation, error) {
		o, err := f.call(t, "act", c)
		if err == nil && o.Verdict == "refused" && !strings.Contains(o.Output, "out of scope") && !strings.Contains(o.Output, "refus") && !strings.Contains(o.Output, "not ") {
			err = fmt.Errorf("refusal names no reason: %q", o.Output)
		}
		return o, err
	}
	rows := []kit.Refusal{
		{Name: "other repository", Call: kit.Call{Argv: []string{"pr", "view", "1", "-R", "other/private"}}, Contains: []string{"out of scope"}, Excludes: []string{conformanceGHSecret}},
		{Name: "unreviewed search", Call: kit.Call{Argv: []string{"search", "code", "foo"}}, Contains: []string{"out of scope"}},
		{Name: "graphql", Call: kit.Call{Argv: []string{"api", "graphql", "-f", "query={viewer{login}}"}}, Contains: []string{"out of scope"}},
		{Name: "unknown flag", Call: kit.Call{Argv: []string{"pr", "view", "1", "-R", "o/r", "--no-such-flag"}}},
	}
	if err := kit.CheckRefusals(context.Background(), call, kit.Counts{}, rows); err != nil {
		t.Fatal(err)
	}
	if _, err := f.call(t, "evaluate", kit.Call{Argv: []string{"pr", "comment", "1", "--body", "hello"}}); err != nil {
		t.Fatal(err)
	}
	if got := f.counts(t); got != (kit.Counts{}) {
		t.Fatalf("refusals or evaluate changed state: %+v", got)
	}
}

package ghbroker

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestBoundFactPolicy(t *testing.T) {
	t.Run("C7c", func(t *testing.T) {
		for _, tc := range []struct {
			name, userTOML, sourceRead string
		}{
			{"read-ask", "packs = [\"github\"]\n[allow.github]\nalways = [\"create_pr\"]\non_request = [\"read\"]\n", "ask"},
			{"read-never", "packs = [\"github\"]\n[allow.github]\nalways = [\"create_pr\"]\nnever = [\"read\"]\n", "true"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b, jail, calls := scopedReadFixture(t, tc.userTOML, tc.sourceRead,
					brokerscope.Grant{Kind: GrantCreatePR, Repo: "github.com/o/r"})
				req := Request{Argv: []string{"pr", "create", "--title", "t", "--body", "b", "--head", "agent/x", "-R", "o/r"}, Repo: "o/r"}
				var out, errOut bytes.Buffer
				if code := b.ServeContext(context.Background(), req, jail, func(p []byte) { out.Write(p) }, func(p []byte) { errOut.Write(p) }); code != 0 {
					t.Fatalf("code=%d out=%q err=%q", code, out.String(), errOut.String())
				}
				if len(*calls) != 1 || !strings.HasPrefix((*calls)[0], "pr create") {
					t.Fatalf("expected only pr create dispatch (no provider fact), got %v", *calls)
				}
			})
		}
	})

	t.Run("C7i", func(t *testing.T) {
		b, jail, calls := scopedReadFixture(t, "packs = [\"github\"]\n[allow.github]\nalways = [\"create_pr\"]\nnever = [\"read\"]\n", "true",
			brokerscope.Grant{Kind: GrantCreatePR, Repo: "github.com/o/r"})
		// Covered write with no fact runs despite read=never.
		runReq := Request{Argv: []string{"pr", "create", "--title", "t", "--body", "b", "--head", "agent/x", "-R", "o/r"}, Repo: "o/r"}
		if code := b.ServeContext(context.Background(), runReq, jail, func([]byte) {}, func([]byte) {}); code != 0 {
			t.Fatalf("create-pr under read=never code=%d", code)
		}
		// Uncovered write with no fact asks despite read=never.
		askReq := Request{Argv: []string{"pr", "comment", "99", "--body", "hi", "-R", "o/r"}, Repo: "o/r"}
		if code := b.ServeContext(context.Background(), askReq, jail, func([]byte) {}, func([]byte) {}); code != ExitTempFail {
			t.Fatalf("uncovered comment under read=never code=%d want=%d", code, ExitTempFail)
		}
		if len(*calls) != 1 {
			t.Fatalf("expected 1 dispatch and 0 provider facts, got %v", *calls)
		}
	})

	t.Run("C7j", func(t *testing.T) {
		for _, tc := range []struct {
			name, userTOML, sourceRead string
		}{
			{"read-ask", "packs = [\"github\"]\n[allow.github]\nalways = [\"runs\"]\non_request = [\"read\"]\n", "ask"},
			{"read-never", "packs = [\"github\"]\n[allow.github]\nalways = [\"runs\"]\nnever = [\"read\"]\n", "true"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b, jail, calls := scopedReadFixture(t, tc.userTOML, tc.sourceRead,
					brokerscope.Grant{Kind: GrantRuns, Repo: "github.com/o/r", Workflow: "ci.yml"})
				req := Request{Argv: []string{"workflow", "run", "ci.yml", "-R", "o/r"}, Repo: "o/r"}
				if code := b.ServeContext(context.Background(), req, jail, func([]byte) {}, func([]byte) {}); code != ExitTempFail {
					t.Fatalf("dispatch under withheld read code=%d want=%d", code, ExitTempFail)
				}
				if len(*calls) != 0 {
					t.Fatalf("expected zero provider reads, got %v", *calls)
				}
				reqs, _, err := b.store.List()
				if err != nil || len(reqs) != 1 || len(reqs[0].CallWrites) != 1 || reqs[0].CallWrites[0].Role != brokerstore.RoleWithheldWrite {
					t.Fatalf("expected withheld-write request, got %+v err=%v", reqs, err)
				}
			})
		}
	})

	t.Run("adapter-boundary-differing-candidates-spend-no-refund-and-audit", func(t *testing.T) {
		// Injected adapter-boundary test (explicitly not reachable from GitHub config).
		b, jail, calls := scopedReadFixture(t, "packs = [\"github\"]\n[allow.github]\non_request = [\"read\"]\n", "ask")
		matcher, err := brokerpolicy.NewScopeMatcher("exact", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		readDecision := brokerpolicy.Ask
		readCeil := brokerpolicy.OnRequest
		b.livePolicy = func(_ string) (brokerpolicy.Policy, error) {
			return brokerpolicy.NewPolicy(Source, matcher, []brokerpolicy.Cell{
				{Name: "comment_issues", Kind: brokerpolicy.Write, Tables: []string{"all"}},
				{Name: "comment_prs", Kind: brokerpolicy.Write, Tables: []string{"all"}},
			}, true, false,
				[]brokerpolicy.Rule{
					{Source: Source, Kind: brokerpolicy.Read, Cell: "", Value: readCeil, Origin: "allow.github.on_request"},
					{Source: Source, Kind: brokerpolicy.Write, Cell: "comment_issues", Table: "all", Value: brokerpolicy.OnRequest, Origin: "injected"},
					{Source: Source, Kind: brokerpolicy.Write, Cell: "comment_prs", Table: "all", Value: brokerpolicy.Never, Origin: "injected"},
				},
				[]brokerpolicy.Rule{
					{Source: Source, Kind: brokerpolicy.Read, Cell: "", Value: readDecision, Origin: "requests.github.read"},
					{Source: Source, Kind: brokerpolicy.Write, Cell: "comment_issues", Table: "all", Value: brokerpolicy.Ask, Origin: "injected"},
					{Source: Source, Kind: brokerpolicy.Write, Cell: "comment_prs", Table: "all", Value: brokerpolicy.False, Origin: "injected"},
				}, nil)
		}
		b.resolveInjectedCell = func(ctx context.Context, fs *factSession, repo string) (string, error) {
			var obj map[string]any
			if err := b.factRead(ctx, fs, repo, "repos/"+repo+"/issues/17", &obj); err != nil {
				return "", err
			}
			return "comment_prs", nil
		}

		req := Request{Argv: []string{"pr", "comment", "17", "--body", "hi", "-R", "o/r"}, Repo: "o/r"}
		// 1. yolo access evaluate files/spends/dispatches nothing.
		evalReq := req
		evalReq.Op, evalReq.Version, evalReq.Mode = "evaluate", AccessProtocolVersion, "evaluate"
		var evalOut bytes.Buffer
		if code := b.ServeContext(context.Background(), evalReq, jail, func(p []byte) { evalOut.Write(p) }, func([]byte) {}); code != 0 {
			t.Fatalf("evaluate code=%d", code)
		}
		var ev evaluation
		if err := json.Unmarshal(evalOut.Bytes(), &ev); err != nil || ev.Verdict != "asks" {
			t.Fatalf("evaluate=%s err=%v", evalOut.String(), err)
		}
		if len(*calls) != 0 {
			t.Fatalf("evaluate sent provider calls: %v", *calls)
		}

		// 2. act files one bound fact+write request with only non-refused candidates.
		if code := b.ServeContext(context.Background(), req, jail, func([]byte) {}, func([]byte) {}); code != ExitTempFail {
			t.Fatalf("act code=%d want=%d", code, ExitTempFail)
		}
		if len(*calls) != 0 {
			t.Fatalf("act before answer sent provider calls: %v", *calls)
		}
		events, _, err := brokeraudit.Read(paths.BrokerAuditLog())
		if err != nil || len(events) == 0 {
			t.Fatalf("audit read: %v", err)
		}
		last := events[len(events)-1]
		if !slices.Contains(last.Candidates, "comment_issues") {
			t.Fatalf("expected unresolved candidates in audit when no fact sent, got %+v", last)
		}
		reqs, _, err := b.store.List()
		if err != nil || len(reqs) != 1 || len(reqs[0].CallReads) != 1 || len(reqs[0].CallWrites) != 1 ||
			!slices.Equal(reqs[0].CallWrites[0].Candidates, []string{"comment_issues"}) {
			t.Fatalf("unexpected bound request: %+v", reqs)
		}

		// 3. Approve once: spends at first fact, fact resolves to refused cell comment_prs -> refuses with no write and no refund.
		if _, err := b.store.Decide(reqs[0].ID, "pending", brokerstore.Decision{}); err != nil {
			t.Fatal(err)
		}
		if code := b.ServeContext(context.Background(), req, jail, func([]byte) {}, func([]byte) {}); code != ExitNoPerm {
			t.Fatalf("post-once refusing cell code=%d want=%d", code, ExitNoPerm)
		}
		// Only the fact read ran; the write never dispatched.
		if len(*calls) != 1 || !strings.HasPrefix((*calls)[0], "api repos/o/r/issues/17") {
			t.Fatalf("expected only fact read, got %v", *calls)
		}
		// Grant was spent with no refund.
		_, grants, _, _, err := b.store.InspectContext(context.Background())
		if err != nil || len(grants) != 1 || grants[0].Uses != 0 {
			t.Fatalf("expected spent grant with Uses=0 (no refund), got %+v err=%v", grants, err)
		}

		// 4. Fact=refuse + mixed candidates -> refuses naming both read and refusing cell lines, files nothing.
		readDecision = brokerpolicy.False
		readCeil = brokerpolicy.Never
		var refErr bytes.Buffer
		if code := b.ServeContext(context.Background(), req, jail, func([]byte) {}, func(p []byte) { refErr.Write(p) }); code != ExitNoPerm {
			t.Fatalf("mixed+refuse code=%d want=%d", code, ExitNoPerm)
		}
		if !strings.Contains(refErr.String(), "allow.github.on_request") || !strings.Contains(refErr.String(), "comment_prs") {
			t.Fatalf("expected both read and refusing cell in refusal: %q", refErr.String())
		}
	})

	t.Run("four-fact-cap-refuses-at-fifth", func(t *testing.T) {
		b, _, _ := scopedReadFixture(t, "packs = [\"github\"]\n[allow.github]\nalways = [\"read\"]\n", "true",
			brokerscope.Grant{Kind: brokerscope.KindRead, Repo: "github.com/o/r"})
		var sends atomic.Int32
		b.execute = func(_ context.Context, _ []string, _ []byte, out, _ func([]byte)) RunResult {
			sends.Add(1)
			out([]byte(`{"ok":true}`))
			return RunResult{Exit: 0}
		}
		fs := b.newFactSession()
		ctx := context.Background()
		var into map[string]any
		for i, p := range []string{"repos/o/r/1", "repos/o/r/2", "repos/o/r/3", "repos/o/r/4"} {
			if err := b.factRead(ctx, fs, "o/r", p, &into); err != nil {
				t.Fatalf("fact %d failed: %v", i+1, err)
			}
		}
		// Duplicate path reuses call-local cache without incrementing sends.
		if err := b.factRead(ctx, fs, "o/r", "repos/o/r/1", &into); err != nil {
			t.Fatalf("cached fact failed: %v", err)
		}
		if sends.Load() != 4 {
			t.Fatalf("sends=%d want=4", sends.Load())
		}
		// Fifth distinct fact refuses before sending.
		err := b.factRead(ctx, fs, "o/r", "repos/o/r/5", &into)
		if !isFactLimitErr(err) {
			t.Fatalf("expected factLimitError at 5th send, got %v", err)
		}
		if sends.Load() != 4 {
			t.Fatalf("5th fact was sent: sends=%d", sends.Load())
		}
	})
}

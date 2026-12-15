package ghbroker

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func serveHandoverBatch(b *Broker, repo string, numbers []int) (int, string, string) {
	var out, errOut bytes.Buffer
	code := b.ServeContext(context.Background(), Request{Op: OpWorkingSetRequest, Version: AccessProtocolVersion, Repo: repo, Numbers: numbers},
		paths.JailShortHash(b.authority.scope.Container), func(p []byte) { out.Write(p) }, func(p []byte) { errOut.Write(p) })
	return code, out.String(), errOut.String()
}

func TestHandoverBatchWireOpIsParsedAndStrict(t *testing.T) {
	parse := func(raw string) Request {
		decoded, err := jsonx.Decode([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return requestFrom(&hostservice.Session{Request: decoded.(*jsonx.OrderedMap)})
	}
	req := parse(`{"access":{"op":"working-set-request","version":1,"repo":"o/r","numbers":[43,46,47,48,49]}}`)
	if req.Invalid != "" || req.Op != OpWorkingSetRequest || req.Repo != "o/r" || len(req.Numbers) != 5 {
		t.Fatalf("valid batch hand-over frame rejected: %+v", req)
	}
	for _, raw := range []string{
		`{"access":{"op":"working-set-request","version":1,"numbers":[]}}`,
		`{"access":{"op":"working-set-request","version":1,"numbers":[43,0]}}`,
		`{"access":{"op":"working-set-request","version":1,"numbers":["43"]}}`,
		`{"access":{"op":"working-set-request","version":1,"number":43,"numbers":[46,47]}}`,
	} {
		if req := parse(raw); req.Invalid == "" {
			t.Fatalf("invalid batch hand-over frame accepted: %s", raw)
		}
	}
}

func TestHandoverBatchFilesOneRequestAndAdmitsAllPRs(t *testing.T) {
	b, gh := handoverFixture(t)
	code, out, msg := serveHandoverBatch(b, "", []int{43, 46, 47, 48, 49})
	if code != 0 {
		t.Fatalf("batch hand-over: code %d: out=%q err=%q", code, out, msg)
	}
	if gh.reads != 5 || gh.writes() != 0 {
		t.Fatalf("reads %d, writes %d: expected 5 reads and 0 writes", gh.reads, gh.writes())
	}
	reqs := pending(t, b)
	if len(reqs) != 1 {
		t.Fatalf("expected 1 batch request, got %d: %+v", len(reqs), reqs)
	}
	q := reqs[0]
	if q.Set != SetWorkingSet || q.Repo != "o/r" {
		t.Fatalf("unexpected request: %+v", q)
	}
	if _, err := b.store.Revalidate(q); err != nil {
		t.Fatalf("revalidate batch hand-over: %v", err)
	}
	entries, err := b.store.DecideWorking(q.ID, brokerstore.Decision{Add: true})
	if err != nil {
		t.Fatalf("DecideWorking: %v", err)
	}
	if len(entries) != 5 {
		t.Fatalf("expected 5 working-set entries, got %d: %+v", len(entries), entries)
	}
	for _, n := range []string{"43", "46", "47", "48", "49"} {
		if code, msg := serveGH(b, "pr", "comment", n, "--body", "lgtm"); code != 0 {
			t.Fatalf("comment on batch-admitted PR #%s failed: code %d: %s", n, code, msg)
		}
	}
}

func TestHandoverBatchRefusesMergedPRWithoutFiling(t *testing.T) {
	b, gh := handoverFixture(t)
	gh.merged = true
	code, _, msg := serveHandoverBatch(b, "", []int{43, 46})
	if code != ExitUsage || !strings.Contains(msg, "merged") || !strings.Contains(msg, "Next:") {
		t.Fatalf("merged batch item: code %d, msg=%q", code, msg)
	}
	if len(pending(t, b)) != 0 {
		t.Fatalf("merged batch item filed a request: %+v", pending(t, b))
	}
}

func reviewRequestedBroker(t *testing.T, requestedReviewers ...string) (*Broker, *hostGHFake) {
	t.Helper()
	b, gh := workingSetBroker(t)
	orig := b.execute
	b.execute = func(ctx context.Context, argv []string, stdin []byte, stdout, stderr func([]byte)) RunResult {
		if len(argv) >= 2 && argv[0] == "auth" && argv[1] == "status" {
			stdout([]byte(`{"hosts":{"github.com":[{"state":"success","active":true,"host":"github.com","login":"me"}]}}`))
			return RunResult{Exit: 0}
		}
		if len(argv) >= 2 && argv[0] == "api" && strings.HasPrefix(argv[1], "repos/o/r/pulls/") {
			var reviewers []map[string]string
			for _, login := range requestedReviewers {
				reviewers = append(reviewers, map[string]string{"login": login})
			}
			state := "open"
			if gh.closed || gh.merged {
				state = "closed"
			}
			payload, _ := json.Marshal(map[string]any{
				"number":              43,
				"state":               state,
				"merged":              gh.merged,
				"requested_reviewers": reviewers,
			})
			stdout(payload)
			return RunResult{Exit: 0}
		}
		return orig(ctx, argv, stdin, stdout, stderr)
	}
	return b, gh
}

func TestReviewRequestedCellsAllowRequestedReviewerAndFailClosedOtherwise(t *testing.T) {
	// Case 1: host login "me" is a requested reviewer, and review_requested.comment_prs + edit_prs are true,
	// while review_requested.approve_prs is not granted.
	b, gh := reviewRequestedBroker(t, "me")
	withCells(t, b, [2]string{"review_requested.comment_prs", "true"}, [2]string{"review_requested.edit_prs", "true"})

	if code, msg := serveGH(b, "pr", "comment", "43", "--body", "nit"); code != 0 {
		t.Fatalf("review_requested comment failed: code %d: %s", code, msg)
	}
	if code, msg := serveGH(b, "pr", "review", "43", "--request-changes", "--body", "fix"); code != 0 {
		t.Fatalf("review_requested request-changes failed: code %d: %s", code, msg)
	}
	if code, msg := serveGH(b, "pr", "review", "43", "--approve"); code != ExitTempFail {
		t.Fatalf("review_requested approve without grant should ask: code %d: %s", code, msg)
	}

	// Case 2: host login "me" is NOT a requested reviewer -> comment and edit must ask (fail closed).
	b2, gh2 := reviewRequestedBroker(t, "someone-else")
	withCells(t, b2, [2]string{"review_requested.comment_prs", "true"}, [2]string{"review_requested.approve_prs", "true"})
	if code, msg := serveGH(b2, "pr", "comment", "43", "--body", "nit"); code != ExitTempFail || gh2.writes() != 0 {
		t.Fatalf("non-requested reviewer ran comment unasked: code %d, writes %d: %s", code, gh2.writes(), msg)
	}
	if code, msg := serveGH(b2, "pr", "review", "43", "--approve"); code != ExitTempFail || gh2.writes() != 0 {
		t.Fatalf("non-requested reviewer ran approve unasked: code %d, writes %d: %s", code, gh2.writes(), msg)
	}
	_ = gh
}

func TestReviewRequestedApproveRunsWhenGrantedAndRefusesWhenFalse(t *testing.T) {
	b, _ := reviewRequestedBroker(t, "ME") // case-insensitive login match
	withCells(t, b, [2]string{"review_requested.approve_prs", "true"})
	if code, msg := serveGH(b, "pr", "review", "43", "--approve"); code != 0 {
		t.Fatalf("review_requested approve failed: code %d: %s", code, msg)
	}

	bFalse, ghFalse := reviewRequestedBroker(t, "me")
	withCells(t, bFalse, [2]string{"review_requested.approve_prs", "false"})
	code, msg := serveGH(bFalse, "pr", "review", "43", "--approve")
	if code != ExitNoPerm || ghFalse.writes() != 0 || !strings.Contains(msg, "requests.github.review_requested.approve_prs") {
		t.Fatalf("review_requested=false should refuse and file nothing: code %d, writes %d, msg=%q", code, ghFalse.writes(), msg)
	}
	if len(pending(t, bFalse)) != 0 {
		t.Fatalf("review_requested=false filed a request: %+v", pending(t, bFalse))
	}
}

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/ghbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/gitbroker"
)

const testEmptyStdinDigest = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

var testPickPolicy = brokerstore.Policy{Window: 15 * time.Minute, MaxWindow: 24 * time.Hour, Uses: 10}

func newTestPickStore(t *testing.T, source string, revalidate bool, withEntries bool) *brokerstore.Store {
	t.Helper()
	s := &brokerstore.Store{Dir: t.TempDir(), Source: source, ApprovalStatus: "selected"}
	if revalidate {
		s.Revalidate = func(_ brokerstore.Request) (brokerstore.Policy, error) {
			return testPickPolicy, nil
		}
	}
	if withEntries {
		s.Entries = func(q brokerstore.Request) ([]brokerstore.WorkingEntry, error) {
			return []brokerstore.WorkingEntry{{Workspace: q.Workspace, Repo: q.Repo, Kind: "branch", Resource: "refs/heads/main"}}, nil
		}
	}
	return s
}

func TestApproveJSONAnswersPerSource(t *testing.T) {
	gitStore := newTestPickStore(t, gitbroker.Source, true, true)
	ghOnceStore := newTestPickStore(t, ghbroker.Source, true, false)
	denyOnlyStore := newTestPickStore(t, "custom-pack", false, false)

	fileReq := func(s *brokerstore.Store, jail, set string) brokerstore.Request {
		t.Helper()
		q, err := s.File(brokerstore.Request{
			Jail:        jail,
			Start:       "2026-12-02T12:00:00Z",
			Workspace:   "/ws/proj",
			Set:         set,
			Argv:        []string{"cmd", "arg"},
			Repo:        "owner/repo",
			StdinDigest: testEmptyStdinDigest,
			Policy:      testPickPolicy,
		})
		if err != nil {
			t.Fatalf("File: %v", err)
		}
		return q
	}

	qGit := fileReq(gitStore, "jail1111", "push")
	qGH := fileReq(ghOnceStore, "jail1111", "write")
	qDeny := fileReq(denyOnlyStore, "jail1111", "call")

	stores := []*brokerstore.Store{gitStore, ghOnceStore, denyOnlyStore}
	var out, errs bytes.Buffer
	rc := approveAllWithDiagnostics(context.Background(), []string{"--json"}, false, stores, nil, &out, &errs)
	if rc != 0 {
		t.Fatalf("approve --json rc = %d, stderr = %q", rc, errs.String())
	}
	var state brokerstore.StateView
	if err := json.Unmarshal(out.Bytes(), &state); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	byID := map[string][]string{}
	for _, r := range state.Requests {
		byID[r.ID] = r.Answers
	}
	if !slices.Equal(byID[qGit.ID], []string{"once", "for", "deny"}) {
		t.Errorf("git answers = %q, want [once for deny]", byID[qGit.ID])
	}
	if !slices.Equal(byID[qGH.ID], []string{"once", "deny"}) {
		t.Errorf("allow-once-only gh answers = %q, want [once deny]", byID[qGH.ID])
	}
	if !slices.Equal(byID[qDeny.ID], []string{"deny"}) {
		t.Errorf("deny-only answers = %q, want [deny]", byID[qDeny.ID])
	}
}

func TestApprovePickFlagValidationAndNonTerminalRefusal(t *testing.T) {
	s := newTestPickStore(t, gitbroker.Source, true, true)
	stores := []*brokerstore.Store{s}

	t.Run("jail_and_pane_mutually_exclusive", func(t *testing.T) {
		var out, errs bytes.Buffer
		rc := approveAllWithDiagnostics(context.Background(), []string{"--pick", "--jail", "a", "--pane", "b"}, false, stores, nil, &out, &errs)
		if rc != approveExitUsage {
			t.Fatalf("rc = %d, want %d", rc, approveExitUsage)
		}
		if !strings.Contains(errs.String(), "yolo approve --pick: pass --jail or --pane, not both") {
			t.Errorf("stderr = %q", errs.String())
		}
	})

	t.Run("jail_without_pick", func(t *testing.T) {
		var out, errs bytes.Buffer
		rc := approveAllWithDiagnostics(context.Background(), []string{"--jail", "a"}, false, stores, nil, &out, &errs)
		if rc != approveExitUsage {
			t.Fatalf("rc = %d, want %d", rc, approveExitUsage)
		}
	})

	t.Run("non_terminal_refusal", func(t *testing.T) {
		var out, errs bytes.Buffer
		deps := approvePickDeps{
			in:      strings.NewReader(""),
			out:     &out,
			errs:    &errs,
			isTTY:   func() bool { return false },
			makeRaw: func() (func(), error) { return func() {}, nil },
		}
		rc := approvePickWithDeps(context.Background(), stores, "", "", deps)
		if rc != approveExitUsage {
			t.Fatalf("rc = %d, want %d", rc, approveExitUsage)
		}
		if !strings.Contains(errs.String(), "yolo approve --pick needs a terminal; use yolo approve r-<id>") {
			t.Errorf("stderr = %q", errs.String())
		}
	})
}

func TestApprovePickScriptedKeysAndAnswersGating(t *testing.T) {
	gitStore := newTestPickStore(t, gitbroker.Source, true, true)
	ghOnceStore := newTestPickStore(t, ghbroker.Source, true, false)

	q1, err := gitStore.File(brokerstore.Request{
		Jail:          "abcd1234",
		Start:         "2026-12-02T12:00:00Z",
		Workspace:     "/ws/app",
		Set:           "push",
		Argv:          []string{"git-receive-pack", "000000000000 111111111111 refs/heads/main"},
		Repo:          "owner/app",
		NeedsApproval: []string{"refs/heads/main"},
		StdinDigest:   testEmptyStdinDigest,
		Policy:        testPickPolicy,
	})
	if err != nil {
		t.Fatal(err)
	}
	q2, err := ghOnceStore.File(brokerstore.Request{
		Jail:        "abcd1234",
		Start:       "2026-12-02T12:00:00Z",
		Workspace:   "/ws/app",
		Set:         "write",
		Argv:        []string{"gh", "pr", "merge"},
		Repo:        "owner/app",
		StdinDigest: testEmptyStdinDigest,
		Policy:      testPickPolicy,
	})
	if err != nil {
		t.Fatal(err)
	}

	stores := []*brokerstore.Store{gitStore, ghOnceStore}
	var focusedPane string
	var out, errs bytes.Buffer

	// Scripted keys:
	// 1. 'j' moves to q2 (allow-once-only: "for" absent)
	// 2. 'f' must be ignored because q2 omits "for"
	// 3. 'd' denies q2
	// 4. 'g' focuses asking pane for q1
	// 5. 'o' allows q1 once
	// 6. 'q' quits from the empty waiting screen
	keys := "jfdgoq"
	deps := approvePickDeps{
		in:      strings.NewReader(keys),
		out:     &out,
		errs:    &errs,
		isTTY:   func() bool { return true },
		makeRaw: func() (func(), error) { return func() {}, nil },
		herdr: herdrDeps{
			runCmd: func(_ context.Context, _ string, args ...string) ([]byte, []byte, error) {
				if len(args) >= 2 && args[0] == "pane" && args[1] == "list" {
					return []byte(`[{"id":"w1:p7","tokens":{"yolo_jail":"abcd1234"}}]`), nil, nil
				}
				if len(args) == 3 && args[0] == "agent" && args[1] == "focus" {
					focusedPane = args[2]
					return []byte(`{}`), nil, nil
				}
				return nil, nil, errors.New("unexpected herdr call")
			},
		},
		decide: func(ctx context.Context, args []string, o, e io.Writer) int {
			return approveAllWithDiagnostics(ctx, args, false, stores, nil, o, e)
		},
	}

	rc := approvePickWithDeps(context.Background(), stores, "", "", deps)
	if rc != 0 {
		t.Fatalf("rc = %d, stderr = %q", rc, errs.String())
	}
	if focusedPane != "w1:p7" {
		t.Errorf("focused pane = %q, want w1:p7", focusedPane)
	}
	if !strings.Contains(out.String(), "no pending requests (waiting; q to close)") {
		t.Errorf("expected empty-queue waiting message in rendered output")
	}

	snap1, _ := gitStore.Snapshot()
	if len(snap1.Requests) != 1 || snap1.Requests[0].ID != q1.ID || snap1.Requests[0].State != "allowed" {
		t.Errorf("q1 state = %+v, want allowed", snap1.Requests)
	}
	snap2, _ := ghOnceStore.Snapshot()
	if len(snap2.Requests) != 1 || snap2.Requests[0].ID != q2.ID || snap2.Requests[0].State != "denied" {
		t.Errorf("q2 state = %+v, want denied", snap2.Requests)
	}
}

func TestApprovePickDurationPromptDefaultAndCancel(t *testing.T) {
	s := newTestPickStore(t, gitbroker.Source, true, true)
	q, err := s.File(brokerstore.Request{
		Jail:        "abcd1234",
		Start:       "2026-12-02T12:00:00Z",
		Workspace:   "/ws/app",
		Set:         "push",
		Argv:        []string{"git-receive-pack", "000000000000 111111111111 refs/heads/main"},
		Repo:        "owner/app",
		StdinDigest: testEmptyStdinDigest,
		Policy:      testPickPolicy,
	})
	if err != nil {
		t.Fatal(err)
	}
	stores := []*brokerstore.Store{s}
	var decidedArgs [][]string
	var out, errs bytes.Buffer

	// Press 'f', type "30m", press Esc (cancels), then press 'f', press Enter (empty -> default 15m), then 'q'.
	deps := approvePickDeps{
		in:      strings.NewReader("f30m\x1bf\rq"),
		out:     &out,
		errs:    &errs,
		isTTY:   func() bool { return true },
		makeRaw: func() (func(), error) { return func() {}, nil },
		decide: func(ctx context.Context, args []string, o, e io.Writer) int {
			decidedArgs = append(decidedArgs, append([]string(nil), args...))
			return approveAllWithDiagnostics(ctx, args, false, stores, nil, o, e)
		},
	}

	if rc := approvePickWithDeps(context.Background(), stores, "", "", deps); rc != 0 {
		t.Fatalf("rc = %d", rc)
	}
	want := [][]string{{q.ID, "--for", "15m"}}
	if len(decidedArgs) != 1 || !slices.Equal(decidedArgs[0], want[0]) {
		t.Fatalf("decidedArgs = %q, want %q", decidedArgs, want)
	}
}

func TestApprovePickPaneFilterAndFallback(t *testing.T) {
	s := newTestPickStore(t, gitbroker.Source, true, true)
	qA, err := s.File(brokerstore.Request{Jail: "jailaaaa", Start: "2026-12-02T12:00:00Z", Workspace: "/ws/a", Set: "push", Argv: []string{"cmd"}, Repo: "o/a", StdinDigest: testEmptyStdinDigest, Policy: testPickPolicy})
	if err != nil {
		t.Fatal(err)
	}
	qB, err := s.File(brokerstore.Request{Jail: "jailbbbb", Start: "2026-12-02T12:00:00Z", Workspace: "/ws/b", Set: "push", Argv: []string{"cmd"}, Repo: "o/b", StdinDigest: testEmptyStdinDigest, Policy: testPickPolicy})
	if err != nil {
		t.Fatal(err)
	}
	stores := []*brokerstore.Store{s}

	t.Run("pane_with_token_filters", func(t *testing.T) {
		var out, errs bytes.Buffer
		deps := approvePickDeps{
			in:      strings.NewReader("q"),
			out:     &out,
			errs:    &errs,
			isTTY:   func() bool { return true },
			makeRaw: func() (func(), error) { return func() {}, nil },
			herdr: herdrDeps{
				runCmd: func(_ context.Context, _ string, _ ...string) ([]byte, []byte, error) {
					return []byte(`{"id":"w1:p2","tokens":{"yolo_jail":"jailaaaa"}}`), nil, nil
				},
			},
		}
		if rc := approvePickWithDeps(context.Background(), stores, "", "w1:p2", deps); rc != 0 {
			t.Fatalf("rc = %d", rc)
		}
		if !strings.Contains(out.String(), qA.ID) || strings.Contains(out.String(), qB.ID) {
			t.Errorf("filtered output should show only %s, not %s:\n%s", qA.ID, qB.ID, out.String())
		}
	})

	t.Run("pane_without_token_opens_unfiltered_with_banner", func(t *testing.T) {
		var out, errs bytes.Buffer
		deps := approvePickDeps{
			in:      strings.NewReader("q"),
			out:     &out,
			errs:    &errs,
			isTTY:   func() bool { return true },
			makeRaw: func() (func(), error) { return func() {}, nil },
			herdr: herdrDeps{
				runCmd: func(_ context.Context, _ string, _ ...string) ([]byte, []byte, error) {
					return []byte(`{"id":"w1:p9","tokens":{}}`), nil, nil
				},
			},
		}
		if rc := approvePickWithDeps(context.Background(), stores, "", "w1:p9", deps); rc != 0 {
			t.Fatalf("rc = %d", rc)
		}
		if !strings.Contains(out.String(), "pane w1:p9 runs no jail yolo knows; showing every request") {
			t.Errorf("missing fallback banner:\n%s", out.String())
		}
		if !strings.Contains(out.String(), qA.ID) || !strings.Contains(out.String(), qB.ID) {
			t.Errorf("expected both %s and %s in unfiltered output:\n%s", qA.ID, qB.ID, out.String())
		}
	})
}

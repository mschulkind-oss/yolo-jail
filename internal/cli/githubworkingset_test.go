package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/ghbroker"
)

// githubworkingset_test.go pins the working set's verbs (docs/design/github-write-scopes.md §3,
// GW-D82, OQ-GW9, OQ-GW10): the agent's request, the host's plain approve, list and remove.

func TestRequestWorkingSetSendsTheWireOpAndWritesNoConfig(t *testing.T) {
	type call struct {
		repo string
		n    int
	}
	var calls []call
	oldFwd, oldJail := workingSetRequestFwd, requestInJail
	t.Cleanup(func() { workingSetRequestFwd, requestInJail = oldFwd, oldJail })
	workingSetRequestFwd = func(repo string, n int, _ ghbroker.ForwardEnv) int {
		calls = append(calls, call{repo, n})
		return 0
	}
	requestInJail = func() bool { return true }
	for args, want := range map[string]call{"70": {"", 70}, "#70": {"", 70}, "acme/infra#70": {"acme/infra", 70}} {
		calls = nil
		var out, errs bytes.Buffer
		if rc := requestRunIn(t.TempDir(), []string{"github", "working-set", args}, &out, &errs); rc != 0 || len(calls) != 1 || calls[0] != want {
			t.Fatalf("%q: rc %d calls %v: %s%s", args, rc, calls, out.String(), errs.String())
		}
	}
	for _, bad := range []string{"", "acme/infra", "x", "0", "-1", "acme/infra#"} {
		calls = nil
		var out, errs bytes.Buffer
		args := []string{"github", "working-set"}
		if bad != "" {
			args = append(args, bad)
		}
		if rc := requestRunIn(t.TempDir(), args, &out, &errs); rc == 0 || len(calls) != 0 {
			t.Fatalf("%q was sent: rc %d calls %v", bad, rc, calls)
		}
	}
	// Outside a jail nothing is sent, and the refusal names the next step.
	requestInJail = func() bool { return false }
	calls = nil
	var out, errs bytes.Buffer
	if rc := requestRunIn(t.TempDir(), []string{"github", "working-set", "70"}, &out, &errs); rc == 0 || len(calls) != 0 || !strings.Contains(errs.String(), "Next:") {
		t.Fatalf("host request: rc %d calls %v: %s", rc, calls, errs.String())
	}
}

func handoverStore(t *testing.T) (*brokerstore.Store, brokerstore.Request) {
	t.Helper()
	s := &brokerstore.Store{Dir: t.TempDir(), Source: ghbroker.Source, Entries: ghbroker.RequestEntries,
		Revalidate: func(q brokerstore.Request) (brokerstore.Policy, error) { return q.Policy, nil }}
	q, err := s.File(brokerstore.Request{Jail: "j", Start: "s", Workspace: "/code/app", Repo: "o/r", Set: ghbroker.SetWorkingSet,
		Argv: []string{"working-set", "add", "issue", "o/r#70"}, StdinDigest: "d",
		About:  brokerstore.About{Action: brokerstore.ActionWorkingSet, Title: `"flaky nightly" (opened by kurt)`, Cells: []string{"working_set.comment_issues", "working_set.edit_issues"}},
		Policy: brokerstore.Policy{Window: 15 * time.Minute, MaxWindow: time.Hour, Uses: 1}})
	if err != nil {
		t.Fatal(err)
	}
	return s, q
}

func TestPlainApproveAddsAHandedOverItem(t *testing.T) {
	s, q := handoverStore(t)
	var out, errs bytes.Buffer
	if rc := approveMain(context.Background(), []string{q.ID}, false, s, &out, &errs); rc != 0 {
		t.Fatalf("plain approve: rc %d: %s%s", rc, out.String(), errs.String())
	}
	snap, _ := s.Snapshot()
	if len(snap.Working) != 1 {
		t.Fatalf("working set %+v", snap.Working)
	}
	e := snap.Working[0]
	if e.By != "human" || e.Kind != brokerstore.WorkingIssue || e.Resource != "#70" || e.Repo != "github.com/o/r" || e.Timed() || e.Workspace != "/code/app" {
		t.Fatalf("entry %+v", e)
	}
	if !strings.Contains(out.String(), "joined the working set") {
		t.Fatalf("outcome: %s", out.String())
	}
	if len(snap.Grants) != 0 {
		t.Fatalf("a hand-over recorded a command grant: %+v", snap.Grants)
	}
}

func TestApproveRefusesForAndAddOnAHandOver(t *testing.T) {
	s, q := handoverStore(t)
	for _, flags := range [][]string{{"--for", "15m"}, {"--add"}, {"--remember"}} {
		var out, errs bytes.Buffer
		rc := approveMain(context.Background(), append([]string{q.ID}, flags...), false, s, &out, &errs)
		if rc == 0 {
			t.Fatalf("%v answered the request: %s", flags, out.String())
		}
		if flags[0] == "--for" && (!strings.Contains(errs.String(), "yolo approve "+q.ID) || !strings.Contains(errs.String(), "Nothing was decided")) {
			t.Fatalf("--for refusal names no next step: %s", errs.String())
		}
	}
	if snap, _ := s.Snapshot(); len(snap.Working) != 0 || snap.Requests[0].State != "pending" {
		t.Fatalf("a refused answer decided the request: %+v", snap)
	}
	// --deny still denies, through the ordinary path.
	var out, errs bytes.Buffer
	if rc := approveMain(context.Background(), []string{q.ID, "--deny"}, false, s, &out, &errs); rc != 0 {
		t.Fatalf("deny: rc %d: %s", rc, errs.String())
	}
	if snap, _ := s.Snapshot(); len(snap.Working) != 0 {
		t.Fatalf("deny added the item: %+v", snap.Working)
	}
}

func TestApproveListShowsAHandOverApprovalLine(t *testing.T) {
	_, q := handoverStore(t)
	var out bytes.Buffer
	printHandoverRequest(&out, q)
	for _, want := range []string{"add issue o/r#70", "flaky nightly", "opened by kurt", "to the working set of o/r", "there the agent may, unasked: comment, edit"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("approval line lacks %q:\n%s", want, out.String())
		}
	}
}

func TestGithubWorkingSetListsAndRemoves(t *testing.T) {
	s := &brokerstore.Store{Dir: t.TempDir(), Source: ghbroker.Source}
	for _, e := range []brokerstore.WorkingEntry{
		{Workspace: "/code/app", Repo: "github.com/o/r", Kind: brokerstore.WorkingPR, Resource: "#41", By: "create-pr"},
		{Workspace: "/code/app", Repo: "github.com/o/r", Kind: brokerstore.WorkingIssue, Resource: "#70", By: "human"},
		{Workspace: "/code/app", Repo: "github.com/o/r", Kind: brokerstore.WorkingMerge, Resource: "#41", By: "human", Expires: time.Now().Add(time.Hour)},
	} {
		if _, _, err := s.AddWorking(e); err != nil {
			t.Fatal(err)
		}
	}
	var out, errs bytes.Buffer
	if rc := githubWorkingSetRun([]string{"working-set"}, s, "/code/app", &out, &errs); rc != 0 {
		t.Fatalf("list: rc %d: %s", rc, errs.String())
	}
	got := out.String()
	for _, want := range []string{"pr o/r#41", "created by the agent under a create-pr grant", "issue o/r#70", "handed over (approved by you)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("list lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "merge") {
		t.Fatalf("a timed grant is listed as a member:\n%s", got)
	}

	out.Reset()
	errs.Reset()
	if rc := githubWorkingSetRun([]string{"working-set", "remove", "70"}, s, "/code/app", &out, &errs); rc != 0 || !strings.Contains(out.String(), "Removed o/r#70") {
		t.Fatalf("remove: rc %d: %s%s", rc, out.String(), errs.String())
	}
	members, _ := workingSetMembers(s)
	if len(members) != 1 || members[0].Resource != "#41" {
		t.Fatalf("members after remove: %+v", members)
	}
	snap, _ := s.Snapshot()
	for _, w := range snap.Working {
		if w.Resource == "#70" && w.EndReason != brokerstore.EndRevoked {
			t.Fatalf("removed entry ended as %q", w.EndReason)
		}
	}
	// The timed grant on #41 is untouched; an unknown item and another workspace refuse with a next step.
	for _, args := range [][]string{{"working-set", "remove", "99"}, {"working-set", "remove", "o/r#70"}} {
		errs.Reset()
		if rc := githubWorkingSetRun(args, s, "/code/app", &out, &errs); rc == 0 || !strings.Contains(errs.String(), "Next:") {
			t.Fatalf("%v: rc %d: %s", args, rc, errs.String())
		}
	}
	if rc := githubWorkingSetRun([]string{"working-set", "remove", "41"}, s, "/elsewhere", &out, &errs); rc == 0 {
		t.Fatal("removed another workspace's item")
	}
}

func TestRequestWorkingSetRefusesLocalAndAsk(t *testing.T) {
	called := false
	oldFwd, oldJail := workingSetRequestFwd, requestInJail
	t.Cleanup(func() { workingSetRequestFwd, requestInJail = oldFwd, oldJail })
	workingSetRequestFwd = func(string, int, ghbroker.ForwardEnv) int { called = true; return 0 }
	requestInJail = func() bool { return true }
	for _, flag := range []string{"--local", "--ask"} {
		ws := t.TempDir()
		var out, errs bytes.Buffer
		rc := requestRunIn(ws, []string{"github", "working-set", "70", flag}, &out, &errs)
		if rc != 2 || called {
			t.Fatalf("%s: rc %d called %v", flag, rc, called)
		}
		for _, want := range []string{"writes no config file", "yolo request github working-set <item>"} {
			if !strings.Contains(errs.String(), want) {
				t.Fatalf("%s: refusal lacks %q: %q", flag, want, errs.String())
			}
		}
		if _, err := os.Stat(filepath.Join(ws, "yolo-jail.local.toml")); err == nil {
			t.Fatalf("%s wrote a config file", flag)
		}
	}
}

func TestRequestWorkingSetBatchAndMixedRepoRefusal(t *testing.T) {
	var gotRepo string
	var gotNums []int
	oldBatch, oldJail := workingSetBatchRequestFwd, requestInJail
	t.Cleanup(func() { workingSetBatchRequestFwd, requestInJail = oldBatch, oldJail })
	workingSetBatchRequestFwd = func(repo string, numbers []int, _ ghbroker.ForwardEnv) int {
		gotRepo = repo
		gotNums = append([]int(nil), numbers...)
		return 0
	}
	requestInJail = func() bool { return true }

	var out, errs bytes.Buffer
	rc := requestRunIn(t.TempDir(), []string{"github", "working-set", "43", "46", "47", "48", "49", "46"}, &out, &errs)
	if rc != 0 || gotRepo != "" || len(gotNums) != 5 || gotNums[0] != 43 || gotNums[4] != 49 {
		t.Fatalf("batch request: rc=%d repo=%q nums=%v errs=%q", rc, gotRepo, gotNums, errs.String())
	}

	gotNums = nil
	rc = requestRunIn(t.TempDir(), []string{"github", "working-set", "o/r#43", "o/r#46"}, &out, &errs)
	if rc != 0 || gotRepo != "o/r" || len(gotNums) != 2 {
		t.Fatalf("batch repo request: rc=%d repo=%q nums=%v errs=%q", rc, gotRepo, gotNums, errs.String())
	}

	// Mixing repositories or bare + qualified items refuses with an actionable Next message.
	for _, args := range [][]string{
		{"github", "working-set", "o/r1#43", "o/r2#46"},
		{"github", "working-set", "o/r#43", "46"},
	} {
		gotNums = nil
		errs.Reset()
		rc = requestRunIn(t.TempDir(), args, &out, &errs)
		if rc != 2 || gotNums != nil || !strings.Contains(errs.String(), "Next:") {
			t.Fatalf("%v: expected rc=2 with Next:, got rc=%d nums=%v errs=%q", args, rc, gotNums, errs.String())
		}
	}
}

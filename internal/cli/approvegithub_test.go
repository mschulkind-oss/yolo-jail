package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokercore"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/ghbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// TestApproveGitHubForCLI drives `yolo approve <id> --for <duration>` over the GitHub store as
// the CLI opens it (docs/design/boundary-broker.md §6.4, BB-D79, BB-D80, BB-D92): --for records
// a timed entry on the request's resource, a lasting entry a human added with the removed
// `--add` (github-write-scopes.md OQ-GW2, GW-D34) is still listed beside it and ended by
// --revoke, and the answers that cannot apply (--for session, --for on a write naming no PR
// number) are refused naming the one that does.
func TestApproveGitHubForCLI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	selectConfig := selectApprovePacks(t, home, "github")
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_USER_LAYER", "")
	sf := brokerscope.File{Source: ghbroker.Source, LaunchID: "registry-gh-for", PID: os.Getpid(), Container: "registry-gh-for-jail",
		Workspace: "/fixture", Repos: []string{"o/r"}, Grants: []brokerscope.Grant{{Kind: brokerscope.KindRead, Repo: "*"}}}
	path, err := brokerscope.Write(sf)
	if err != nil {
		t.Fatal(err)
	}
	const start = "0123456789abcdef0123456789abcdef"
	_, lease, err := brokercore.BindLease(ghbroker.Source, path, sf, start)
	if err != nil {
		t.Fatal(err)
	}
	defer brokercore.CloseLease(ghbroker.Source, lease)

	s := ghbroker.ApprovalStore()
	file := func(argv ...string) brokerstore.Request {
		t.Helper()
		// The broker files the argv of its second parse, as Authority.Classify does.
		d := ghbroker.Classify(argv, "o/r", ghbroker.NewScope(sf.Repos))
		d = ghbroker.Classify(d.Argv, "o/r", ghbroker.NewScope(sf.Repos))
		if d.Outcome != ghbroker.OutcomeWindowed {
			t.Fatalf("%v is not a write: %+v", argv, d)
		}
		policy, err := ghbroker.ApprovalAuthority(brokerstore.Request{LaunchID: sf.LaunchID, Start: start, Workspace: sf.Workspace,
			Jail: paths.JailShortHash(sf.Container), Argv: d.Argv, Repo: strings.Join(d.Repos, ","), Set: d.Set})
		if err != nil {
			t.Fatal(err)
		}
		q, err := s.File(brokerstore.Request{Jail: paths.JailShortHash(sf.Container), Start: start, Workspace: sf.Workspace,
			LaunchID: sf.LaunchID, Argv: d.Argv, Repo: strings.Join(d.Repos, ","), Set: d.Set, StdinDigest: "stdin", Policy: policy})
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	run := func(args ...string) (int, string, string) {
		return captureStd(t, func() int { return registry["approve"](append([]string{"approve"}, args...)) })
	}

	// A lasting entry a human added before --add was removed: the store keeps it, as it kept
	// every such answer, and the CLI still lists and revokes it.
	// A comment's answer is cell-keyed and never joins the working set for good (GW-D10), so
	// the store refuses --add for it; the lasting entry is written as it was before the removal.
	legacy := file("pr", "comment", "12", "--body", "x")
	if _, err := s.DecideWorking(legacy.ID, brokerstore.Decision{Add: true}); err == nil {
		t.Fatal("--add was accepted for a cell-keyed comment answer")
	}
	if _, _, err := s.AddWorking(brokerstore.WorkingEntry{Workspace: "/fixture", Repo: "github.com/o/r",
		Kind: brokerstore.WorkingPR, Resource: "#12", By: "human"}); err != nil {
		t.Fatal(err)
	}
	e, ok, err := s.LiveWorkingKind("/fixture", "github.com/o/r", "#12", brokerstore.WorkingPR)
	if err != nil || !ok || e.Timed() || e.By != "human" {
		t.Fatalf("legacy --add entry %+v %v %v", e, ok, err)
	}

	// --for: a timed merge grant; session is refused for a merge.
	merge := file("pr", "merge", "12", "--squash")
	var rc int
	var out, errs string
	if rc, _, errs = run(merge.ID, "--for", "session"); rc != approveExitPolicy || !strings.Contains(errs, "--for 15m") {
		t.Fatalf("--for session: rc %d %q", rc, errs)
	}
	rc, out, errs = run(merge.ID, "--for", "15m")
	if rc != 0 || !strings.Contains(out, "Allowed "+merge.ID+": merge_prs on o/r#12, unasked, for a while.") || !strings.Contains(out, "every jail of /fixture") {
		t.Fatalf("--for on a merge: rc %d\n%s%s", rc, out, errs)
	}
	if _, gs, err := s.List(); err != nil || len(gs) != 0 {
		t.Fatalf("--for recorded a command grant: %+v %v", gs, err)
	}

	// A write naming no PR number takes Allow once alone.
	branchSel := file("pr", "comment", "agent/x", "--body", "x")
	if rc, _, errs = run(branchSel.ID, "--for", "15m"); rc != approveExitPolicy || !strings.Contains(errs, "names no PR or issue by number") {
		t.Fatalf("--for on an unresolved write: rc %d %q", rc, errs)
	}

	// The listing shows both entries as the git source's do.
	rc, out, _ = run()
	if rc != 0 || !strings.Contains(out, e.ID+"  working set  github") || !strings.Contains(out, "pr #12") ||
		!strings.Contains(out, "cell:merge_prs #12") || !strings.Contains(out, "allowed until ") {
		t.Fatalf("listing: rc %d\n%s", rc, out)
	}

	// --revoke ends the PR's entry.
	if rc, out, errs = run("--revoke", e.ID); rc != 0 {
		t.Fatalf("--revoke: rc %d\n%s%s", rc, out, errs)
	}
	if _, ok, _ := s.LiveWorkingKind("/fixture", "github.com/o/r", "#12", brokerstore.WorkingPR); ok {
		t.Fatal("a revoked entry stayed live")
	}

	// A still-live broker lease cannot restore a removed pack's approval authority.
	writeApprovePackFile(t, selectConfig, `{"packs":[]}`)
	for _, flags := range [][]string{{}, {"--for", "15m"}} {
		q := file("pr", "comment", "13", "--body", "x")
		args := append([]string{q.ID}, flags...)
		if rc, _, errs := run(args...); rc != approveExitNotConfirmed || !strings.Contains(errs, "no active core approval authority") {
			t.Fatalf("removed GitHub source accepted %v: rc=%d stderr=%s", flags, rc, errs)
		}
	}
	denyPending := func() {
		t.Helper()
		requests, _, err := s.List()
		if err != nil {
			t.Fatal(err)
		}
		for _, request := range requests {
			if request.State == "pending" {
				if rc, _, errs := run(request.ID, "--deny"); rc != 0 {
					t.Fatalf("clean pending request %s: rc=%d stderr=%s", request.ID, rc, errs)
				}
			}
		}
	}
	denyPending()
	for _, aliasName := range []string{"custom-pack", ghbroker.Source} {
		selectApprovalAliasPack(t, home, ghbroker.Source, aliasName)
		assertSelectedAliasIsVisibleDenyOnly(t, ghbroker.Source)
		prNumbers := []string{"14", "15", "16"}
		if aliasName == ghbroker.Source {
			prNumbers = []string{"24", "25", "26"}
		}
		q := file("pr", "merge", prNumbers[0])
		if rc, _, errs := run(q.ID); rc != approveExitNotConfirmed || !strings.Contains(errs, "no active core approval authority") {
			t.Fatalf("custom selected pack %q restored live-lease GitHub authority: rc=%d stderr=%s", aliasName, rc, errs)
		}
		if rc, _, errs := run(q.ID, "--deny"); rc != 0 {
			t.Fatalf("deny alias request %s: rc=%d stderr=%s", q.ID, rc, errs)
		}
		for i, flags := range [][]string{{"--for", "15m"}} {
			q = file("pr", "merge", prNumbers[i+1])
			args := append([]string{q.ID}, flags...)
			if rc, _, errs := run(args...); rc != approveExitNotConfirmed || !strings.Contains(errs, "no active core approval authority") {
				t.Fatalf("custom selected pack %q restored GitHub hook authority for %v: rc=%d stderr=%s", aliasName, flags, rc, errs)
			}
			if rc, _, errs := run(q.ID, "--deny"); rc != 0 {
				t.Fatalf("deny alias hook request %s: rc=%d stderr=%s", q.ID, rc, errs)
			}
		}
	}
}

// TestApproveGitHubWithoutTheEntriesHookRefusesFor pins the fence in approveAll: a GitHub
// store with no per-resource hook refuses --for, naming Allow once, and never falls through to
// a whole-set grant.
func TestApproveGitHubWithoutTheEntriesHookRefusesFor(t *testing.T) {
	s := &brokerstore.Store{Dir: t.TempDir(), Source: ghbroker.Source,
		Revalidate: func(q brokerstore.Request) (brokerstore.Policy, error) { return q.Policy, nil }}
	q, err := s.File(brokerstore.Request{Jail: "j", Start: "s", Workspace: "/code/app", Argv: []string{"pr", "comment", "1", "--body", "x"},
		Repo: "o/r", StdinDigest: "stdin", Set: "read-write", Policy: brokerstore.Policy{Window: 15 * time.Minute, MaxWindow: time.Hour, Uses: 25}})
	if err != nil {
		t.Fatal(err)
	}
	for flag, args := range map[string][]string{"--for": {q.ID, "--for", "15m"}} {
		var out, errs bytes.Buffer
		rc := approveAll(context.Background(), args, false, []*brokerstore.Store{s}, &out, &errs)
		want := "yolo approve: " + flag + " is not available for GitHub writes. Next: run `yolo approve " + q.ID + "` with no flags to Allow once."
		if rc != approveExitPolicy || !strings.Contains(errs.String(), want) {
			t.Fatalf("%v: rc %d, out %q, err %q (want %q)", args, rc, out.String(), errs.String(), want)
		}
	}
	if _, grants, err := s.List(); err != nil || len(grants) != 0 {
		t.Fatalf("a refused answer granted: %+v %v", grants, err)
	}
}

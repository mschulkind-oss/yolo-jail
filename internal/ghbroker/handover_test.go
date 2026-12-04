package ghbroker

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// handover_test.go pins the hand-over request (docs/design/github-write-scopes.md §3, GW-D82,
// OQ-GW9, OQ-GW10): the wire op, the single read of the item, the filed SetWorkingSet request,
// its revalidation, the plain approve that adds the item, and an item leaving on close.

func serveHandover(b *Broker, repo string, n int) (int, string, string) {
	var out, errOut bytes.Buffer
	code := b.ServeContext(context.Background(), Request{Op: OpWorkingSetRequest, Version: AccessProtocolVersion, Repo: repo, Number: n},
		paths.JailShortHash(b.authority.scope.Container), func(p []byte) { out.Write(p) }, func(p []byte) { errOut.Write(p) })
	return code, out.String(), errOut.String()
}

func handoverFixture(t *testing.T) (*Broker, *hostGHFake) {
	b, gh := workingSetBroker(t)
	b.store.Entries = RequestEntries
	gh.title, gh.opener = "flaky nightly on darwin", "kurt"
	return b, gh
}

func TestHandoverWireOpIsParsedAndStrict(t *testing.T) {
	parse := func(raw string) Request {
		decoded, err := jsonx.Decode([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return requestFrom(&hostservice.Session{Request: decoded.(*jsonx.OrderedMap)})
	}
	req := parse(`{"access":{"op":"working-set-request","version":1,"repo":"o/r","number":70}}`)
	if req.Invalid != "" || req.Op != OpWorkingSetRequest || req.Number != 70 || req.Repo != "o/r" {
		t.Fatalf("a valid hand-over frame: %+v", req)
	}
	for _, raw := range []string{
		`{"access":{"op":"working-set-request","version":1}}`,
		`{"access":{"op":"working-set-request","version":1,"number":0}}`,
		`{"access":{"op":"working-set-request","version":1,"number":"70"}}`,
		`{"access":{"op":"working-set-request","version":1,"number":70,"argv":["pr","merge","70"]}}`,
		`{"access":{"op":"working-set-request","version":2,"number":70}}`,
	} {
		if req := parse(raw); req.Invalid == "" {
			t.Fatalf("an invalid hand-over frame was accepted: %s", raw)
		}
	}
	if req := parse(`{"access":{"op":"status","version":1,"number":70}}`); req.Invalid == "" {
		t.Fatal("number was accepted on status")
	}
}

func TestHandoverFilesARequestFromOneRead(t *testing.T) {
	b, gh := handoverFixture(t)
	code, out, msg := serveHandover(b, "", 70)
	if code != 0 {
		t.Fatalf("hand-over: code %d: %s", code, msg)
	}
	if gh.reads != 1 || gh.writes() != 0 {
		t.Fatalf("reads %d, writes %d: the item is read once and nothing is written", gh.reads, gh.writes())
	}
	reqs := pending(t, b)
	if len(reqs) != 1 {
		t.Fatalf("requests: %+v", reqs)
	}
	q := reqs[0]
	if q.Set != SetWorkingSet || q.Repo != "o/r" || strings.Join(q.Argv, " ") != "working-set add pr o/r#70" {
		t.Fatalf("request %+v", q)
	}
	if !strings.Contains(q.About.Title, "flaky nightly on darwin") || !strings.Contains(q.About.Title, "opened by kurt") {
		t.Fatalf("title and opener: %q", q.About.Title)
	}
	if strings.Join(q.About.Cells, ",") != "working_set.comment_prs,working_set.edit_prs" {
		t.Fatalf("cells %v", q.About.Cells)
	}
	for _, want := range []string{"add pr o/r#70", "to the working set of o/r", "there the agent may, unasked: comment, edit", "yolo approve " + q.ID} {
		if !strings.Contains(out, want) {
			t.Fatalf("approval line lacks %q:\n%s", want, out)
		}
	}
	lines := HandoverLines(q)
	if len(lines) != 2 || !strings.Contains(lines[0], "flaky nightly on darwin") {
		t.Fatalf("approval lines %v", lines)
	}
}

func TestHandoverOfAnIssueNamesItsOwnCells(t *testing.T) {
	b, gh := handoverFixture(t)
	gh.issue = true
	if code, _, msg := serveHandover(b, "o/r", 5); code != 0 {
		t.Fatalf("code %d: %s", code, msg)
	}
	q := pending(t, b)[0]
	if strings.Join(q.Argv, " ") != "working-set add issue o/r#5" || strings.Join(q.About.Cells, ",") != "working_set.comment_issues,working_set.edit_issues" {
		t.Fatalf("issue hand-over %+v", q)
	}
}

func TestHandoverRefusesWhatItCannotRepresent(t *testing.T) {
	b, gh := handoverFixture(t)
	gh.closed = true
	if code, _, msg := serveHandover(b, "o/r", 70); code != ExitUsage || !strings.Contains(msg, "is closed") {
		t.Fatalf("closed item: code %d: %s", code, msg)
	}
	gh.closed, gh.merged = false, true
	if code, _, msg := serveHandover(b, "o/r", 70); code != ExitUsage || !strings.Contains(msg, "is merged") {
		t.Fatalf("merged item: code %d: %s", code, msg)
	}
	gh.merged, gh.readExit = false, 1
	if code, _, msg := serveHandover(b, "o/r", 70); code == 0 || !strings.Contains(msg, "nothing was requested") {
		t.Fatalf("unreadable item: code %d: %s", code, msg)
	}
	if code, _, msg := serveHandover(b, "x/y", 70); code != ExitUsage || !strings.Contains(msg, "outside this jail's repository scope") {
		t.Fatalf("out-of-scope repository: code %d: %s", code, msg)
	}
	if n := len(pending(t, b)); n != 0 {
		t.Fatalf("a refused hand-over filed %d request(s)", n)
	}
}

func TestPlainApproveAddsTheItemAndItsWritesRunUnasked(t *testing.T) {
	b, gh := handoverFixture(t)
	if code, _, msg := serveHandover(b, "", 70); code != 0 {
		t.Fatalf("code %d: %s", code, msg)
	}
	q := pending(t, b)[0]
	entries, err := b.store.DecideWorking(q.ID, brokerstore.Decision{Add: true})
	if err != nil || len(entries) != 1 {
		t.Fatalf("approve: %+v %v", entries, err)
	}
	e := entries[0]
	if e.By != "human" || e.Kind != brokerstore.WorkingPR || e.Resource != "#70" || e.Repo != "github.com/o/r" || e.Timed() {
		t.Fatalf("entry %+v", e)
	}
	if code, msg := serveGH(b, "pr", "comment", "70", "--body", "x"); code != 0 || gh.writes() != 1 {
		t.Fatalf("a comment on the handed-over PR: code %d, writes %d: %s", code, gh.writes(), msg)
	}
	// A second request for a member reports membership and files nothing.
	code, out, _ := serveHandover(b, "", 70)
	if code != 0 || !strings.Contains(out, "already in this workspace's working set") || len(pending(t, b)) != 0 {
		t.Fatalf("re-request: code %d: %s", code, out)
	}
}

func TestHandoverRevalidationRefusesDriftedCellsAndScope(t *testing.T) {
	b, _ := handoverFixture(t)
	if code, _, msg := serveHandover(b, "", 70); code != 0 {
		t.Fatalf("code %d: %s", code, msg)
	}
	q := pending(t, b)[0]
	if _, err := b.authority.Revalidate(q); err != nil {
		t.Fatalf("a fresh request failed revalidation: %v", err)
	}
	drifted := q
	drifted.About.Cells = []string{"working_set.comment_prs"}
	if _, err := b.authority.Revalidate(drifted); err == nil || !strings.Contains(err.Error(), "cells changed") {
		t.Fatalf("drifted cells: %v", err)
	}
	other := q
	other.Repo, other.Argv = "x/y", handoverArgv("pr", "x/y", 70)
	if _, err := b.authority.Revalidate(other); err == nil || !strings.Contains(err.Error(), "scope") {
		t.Fatalf("out-of-scope repository: %v", err)
	}
	forged := q
	forged.Argv = []string{"working-set", "add", "pr", "o/r#0"}
	if _, err := b.authority.Revalidate(forged); err == nil {
		t.Fatal("a malformed descriptor revalidated")
	}
	foreign := q
	foreign.Workspace = "/elsewhere"
	if _, err := b.authority.Revalidate(foreign); err == nil {
		t.Fatal("another workspace's request revalidated")
	}
}

func TestHandoverArgvRoundTrips(t *testing.T) {
	kind, repo, n, ok := parseHandoverArgv(handoverArgv("issue", "o/r", 12))
	if !ok || kind != "issue" || repo != "o/r" || n != 12 {
		t.Fatalf("round trip: %q %q %d %v", kind, repo, n, ok)
	}
	for _, argv := range [][]string{nil, {"working-set", "add", "pr"}, {"working-set", "add", "tag", "o/r#1"}, {"working-set", "add", "pr", "o/r#01"}, {"gh", "add", "pr", "o/r#1"}} {
		if _, _, _, ok := parseHandoverArgv(argv); ok {
			t.Fatalf("%v parsed", argv)
		}
	}
}

func TestAnItemLeavesTheWorkingSetOnClose(t *testing.T) {
	b, gh := workingSetBroker(t)
	add := func(n string) {
		if _, _, err := b.store.AddWorking(brokerstore.WorkingEntry{Workspace: b.workspace, Repo: "github.com/o/r",
			Kind: brokerstore.WorkingPR, Resource: "#" + n, By: "human"}); err != nil {
			t.Fatal(err)
		}
	}
	live := func(n string) bool {
		_, ok, _ := b.store.LiveWorkingKind(b.workspace, "github.com/o/r", "#"+n, brokerstore.WorkingPR)
		return ok
	}
	// A close through the broker runs, then ends the entry.
	add("7")
	if code, msg := serveGH(b, "pr", "close", "7"); code != 0 || gh.writes() != 1 {
		t.Fatalf("pr close: code %d, writes %d: %s", code, gh.writes(), msg)
	}
	if live("7") {
		t.Fatal("a closed PR stayed in the working set")
	}
	// A close the broker did not see is read at the next write, which asks.
	add("8")
	gh.closed = true
	code, msg := serveGH(b, "pr", "comment", "8", "--body", "late")
	if code != ExitTempFail || gh.writes() != 1 || !strings.Contains(msg, "is closed") {
		t.Fatalf("a comment on a closed PR: code %d, writes %d: %s", code, gh.writes(), msg)
	}
	if live("8") {
		t.Fatal("a PR read as closed stayed in the working set")
	}
	var ended string
	snap, _ := b.store.Snapshot()
	for _, w := range snap.Working {
		if w.Resource == "#8" {
			ended = w.EndReason
		}
	}
	if ended != brokerstore.EndClosed {
		t.Fatalf("end reason %q", ended)
	}
}

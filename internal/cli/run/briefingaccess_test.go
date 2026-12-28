package run

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// The gate's remote names reach the scope file the broker is handed through the keeper's plan
// file and the real spawn, and an edit of the workspace's remote after the y changes nothing.
func TestApprovedRemotesReachTheScopeFileThroughTheKeeperAndTheSpawn(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the fixture daemon is /bin/cp")
	}
	o, buf, marker := brokeredFixtureGrants(t)
	o.AcceptConfigChanges = true
	if !o.checkConfigChanges(gbOn(), "podman") {
		t.Fatalf("an accepted gate refused:\n%s", buf.String())
	}
	plan, err := o.keeperPlanFor(jsonx.NewOrderedMap(), "podman", "yolo-brief", stagedPacks{}, nil, nil, nil, "", "",
		[]string{"podman", "run"}, &assembleInput{})
	if err != nil {
		t.Fatal(err)
	}
	path, err := writeKeeperPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	read, err := readKeeperPlan(path)
	if err != nil {
		t.Fatal(err)
	}
	k := newKeeper(read, KeeperSeams{}, nil, nil, nil, nil)
	if err := os.WriteFile(filepath.Join(o.Workspace, ".git", "config"),
		[]byte("[remote \"origin\"]\n\turl = git@github.com:o/elsewhere.git\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	o.approvedScopes, o.approvedGrants, o.approvedRemotes = k.o.approvedScopes, k.o.approvedGrants, k.o.approvedRemotes
	set := loopholes.NewHostSet(loopholes.LaunchBlock(gbOn()))
	handles := o.startLoopholesMatching(set, "yolo-brief", "podman", gbOn(), func(string) bool { return true })
	t.Cleanup(func() { o.stopLoopholes(handles, hostServiceSocketsDir("yolo-brief", false), "", "") })
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("no scope file handed: %v\n%s", err, buf.String())
	}
	var f brokerscope.File
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	want := []brokerscope.ApprovedRemote{{Name: "origin", Repo: "git@github.com:o/r.git"}}
	if !reflect.DeepEqual(f.ApprovedRemotes, want) {
		t.Fatalf("scope file holds remotes %+v, want %+v", f.ApprovedRemotes, want)
	}
}

func briefingKnown() map[string]BriefingAccessSource {
	return map[string]BriefingAccessSource{
		"git":    {Source: "git", Pack: "git", Brokered: loopholedecl.Brokered{Source: "git", RemoteHost: "*"}},
		"github": {Source: "github", Pack: "gh", Brokered: loopholedecl.Brokered{Source: "github", RemoteHost: "github.com"}},
	}
}

func liveScope(t *testing.T, f brokerscope.File) string {
	t.Helper()
	id, err := brokerscope.NewLaunchID()
	if err != nil {
		t.Fatal(err)
	}
	f.LaunchID, f.PID, f.BrokerPID = id, os.Getpid(), os.Getpid()
	path, err := brokerscope.Write(f)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func briefingHome(t *testing.T) {
	t.Helper()
	isolatePackModules(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	writeUserConfigOf(t, grantKindsConfig("git", "create-branch", "branch"))
}

func TestAttachBriefingAccessProjectsLiveScopesAndTheWorkingSet(t *testing.T) {
	briefingHome(t)
	const ws, cname = "/work/a", "yolo-a"
	liveScope(t, brokerscope.File{Source: "git", Container: cname, Workspace: ws, Form: brokerscope.FormRemoteURL,
		Repos: []string{"https://github.com/o/r", "git@github.com:o/r.git", "https://github.com/o/z", "https://github.com/o/other"},
		ApprovedRemotes: []brokerscope.ApprovedRemote{
			{Name: "origin", Repo: "https://github.com/o/r"}, {Name: "origin", Repo: "git@github.com:o/r.git"},
			{Name: "split", Repo: "https://github.com/o/r"}, {Name: "split", Repo: "https://github.com/o/z"},
		},
		Grants: []brokerscope.Grant{
			{Kind: "read", Repo: brokerscope.AnyRepo},
			{Kind: "create-branch", Repo: "github.com/o/z"},
			{Kind: "branch", Repo: brokerscope.AnyRepo, Branch: "main"},
		}})
	store := &brokerstore.Store{Dir: paths.BrokerSourceDir("git"), Source: "git"}
	add := func(workspace, ref string) string {
		e, _, err := store.AddWorking(brokerstore.WorkingEntry{Workspace: workspace, Repo: "github.com/o/r", Resource: ref, By: "create-branch"})
		if err != nil {
			t.Fatal(err)
		}
		return e.ID
	}
	add(ws, "refs/heads/agent/x")
	add(ws, "refs/heads/main")
	add("/work/b", "refs/heads/theirs")
	if err := store.EndWorking(add(ws, "refs/heads/gone"), brokerstore.EndRevoked); err != nil {
		t.Fatal(err)
	}
	got, err := attachBriefingAccess(context.Background(), briefingKnown(), map[string]bool{"git": true}, cname, ws)
	if err != nil {
		t.Fatal(err)
	}
	main := []luahook.BriefingBranch{{Name: "main", Why: "declared"}}
	want := map[string]luahook.BriefingAccess{
		"git": {Running: true,
			Remotes: map[string]string{"origin": "github.com/o/r"},
			Repos: map[string]luahook.BriefingRepo{
				"github.com/o/r":     {Read: true, PushBranches: []luahook.BriefingBranch{{Name: "agent/x", Why: "created"}, {Name: "main", Why: "declared"}}},
				"github.com/o/z":     {Read: true, PushNewBranches: true, PushBranches: main},
				"github.com/o/other": {Read: true, PushBranches: main},
			}},
		"github": {WhyNot: "the gh pack is not selected", Remotes: map[string]string{}, Repos: map[string]luahook.BriefingRepo{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("facts:\n got %+v\nwant %+v", got, want)
	}

	// A kind the user config no longer allows is not effective, whatever the file holds.
	writeUserConfigOf(t, jsonx.NewOrderedMap())
	got, err = attachBriefingAccess(context.Background(), briefingKnown(), map[string]bool{"git": true}, cname, ws)
	if err != nil {
		t.Fatal(err)
	}
	if z := got["git"].Repos["github.com/o/z"]; z.PushNewBranches || len(z.PushBranches) != 0 {
		t.Fatalf("disallowed kinds still effective: %+v", z)
	}
}

func TestAttachBriefingAccessReadFailures(t *testing.T) {
	briefingHome(t)
	const ws, cname = "/work/a", "yolo-a"
	selected := map[string]bool{"git": true}
	read := func() (map[string]luahook.BriefingAccess, error) {
		return attachBriefingAccess(context.Background(), briefingKnown(), selected, cname, ws)
	}
	got, err := read()
	if err != nil || got["git"].Running || got["git"].WhyNot != whyNotBrokerDown {
		t.Fatalf("no scope file: %+v %v", got["git"], err)
	}
	path := liveScope(t, brokerscope.File{Source: "git", Container: cname, Workspace: ws, Repos: []string{}})
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = read()
	if err != nil || got["git"].Running || got["git"].WhyNot != whyNotScopeUnreadable {
		t.Fatalf("unreadable scope: %+v %v", got["git"], err)
	}
	// Scope discovery and the working store are not the exception: they fail the operation.
	working := filepath.Join(paths.BrokerSourceDir("git"), "working")
	if err := os.WriteFile(filepath.Join(working, "w-bad.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := read(); err == nil {
		t.Fatalf("a damaged working store was not fatal: %+v", got)
	}
	if err := os.Remove(filepath.Join(working, "w-bad.json")); err != nil {
		t.Fatal(err)
	}
	scopes := filepath.Dir(path)
	if err := os.RemoveAll(scopes); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scopes, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := read(); err == nil {
		t.Fatalf("failed scope discovery was not fatal: %+v", got)
	}
}

// A readable scope file beside an unreadable one of the same jail is not authoritative: the
// broker is reported not running, its scope could not be read.
func TestAttachBriefingAccessMixedReadableAndUnreadableScope(t *testing.T) {
	briefingHome(t)
	const ws, cname = "/work/mixed", "yolo-mixed"
	selected := map[string]bool{"git": true}
	good := liveScope(t, brokerscope.File{Source: "git", Container: cname, Workspace: ws, Repos: []string{}})
	bad := liveScope(t, brokerscope.File{Source: "git", Container: cname, Workspace: ws, Repos: []string{}})
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(good); err != nil {
		t.Fatal(err)
	}
	got, err := attachBriefingAccess(context.Background(), briefingKnown(), selected, cname, ws)
	if err != nil || got["git"].Running || got["git"].WhyNot != whyNotScopeUnreadable {
		t.Fatalf("mixed scope: %+v %v", got["git"], err)
	}
}

func TestFreshBriefingAccessComesFromTheGateAndTheStartedBrokers(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("spawns a host process")
	}
	briefingHome(t)
	lp := func(name, source, host string) *loopholes.Loophole {
		return &loopholes.Loophole{Name: name, Brokered: &loopholedecl.Brokered{Source: source, RemoteHost: host}}
	}
	o := &Options{}
	o.approvedScopes = map[string][]config.ScopeRepo{"github-broker": {{Repo: "O/R"}, {Repo: "o/*"}}}
	o.approvedGrants = map[string][]brokerscope.Grant{
		"github-broker": {{Kind: "read", Repo: "o/r"}},
		// A grant beside no approved scope is not applied access.
		"git-broker": {{Kind: "read", Repo: brokerscope.AnyRepo}},
	}
	brokered := []*loopholes.Loophole{lp("github-broker", "github", "github.com"), lp("git-broker", "git", "*")}
	scopes := o.approvedAccessScopes(brokered)
	if len(scopes) != 2 || scopes[0].Source != "git" || len(scopes[0].Grants) != 0 {
		t.Fatalf("scopes %+v", scopes)
	}

	// The real starter: github-broker's daemon starts, git-broker's executable does not exist.
	var output strings.Builder
	dir := t.TempDir()
	marker := filepath.Join(dir, "daemon.marker")
	ok := fmt.Sprintf(`{
  "name": "github-broker",
  "settings": {"profile": {"type": "string", "default": "default-profile"}},
  "host_daemon": {"cmd": [%q, "-settings-snapshot-daemon", "{socket}", "{settings}", %q], "publishes": "socket"}
}`, os.Args[0], marker)
	bad := `{
  "name": "git-broker",
  "settings": {"profile": {"type": "string", "default": "default-profile"}},
  "host_daemon": {"cmd": ["/no/such/yolo-briefing-fixture-daemon", "{socket}"], "publishes": "socket"}
}`
	okMod, badMod := filepath.Join(dir, "github-broker"), filepath.Join(dir, "git-broker")
	for mod, body := range map[string]string{okMod: ok, badMod: bad} {
		if err := os.MkdirAll(mod, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mod, "manifest.jsonc"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	set := loopholes.NewSet(loopholes.DiscoverOptions{PackModules: []loopholes.PackModule{
		{Dir: okMod, HostExecApproved: true}, {Dir: badMod, HostExecApproved: true}}})
	so, _ := lifecycleOptions(t, 3*time.Second)
	so.Stdout, so.Stderr = &output, &output
	cname := "yolo-briefing-start-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	handles := so.startLoopholesMatching(set, cname, "podman", nil, func(string) bool { return true })
	t.Cleanup(func() {
		so.stopLoopholes(handles, hostServiceSocketsDir(cname, false), cname, "podman")
		_ = os.RemoveAll(hostServiceSocketsDir(cname, false))
	})
	if len(handles) != 1 || handles[0].name != "github-broker" {
		t.Fatalf("started %+v, want only github-broker; output:\n%s", handles, output.String())
	}

	selected := map[string]bool{"git": true, "gh": true}
	facts := briefingAccessFacts(briefingAccessInput{Known: briefingKnown(), Selected: selected, Scopes: scopes,
		Dispositions: briefingBrokerDispositions(scopes, handles, nil)})
	gh := facts["github"]
	if !gh.Running || !reflect.DeepEqual(gh.Repos, map[string]luahook.BriefingRepo{"github.com/o/r": {Read: true}}) {
		t.Fatalf("github %+v", gh)
	}
	if git := facts["git"]; git.Running || git.WhyNot != whyNotBrokerDown {
		t.Fatalf("git %+v", git)
	}
	// Planned but never started is not running.
	if d := briefingBrokerDispositions(scopes, nil, nil)["github"]; d.Running || d.WhyNot != whyNotBrokerDown {
		t.Fatalf("unstarted %+v", d)
	}
}

func TestBriefingReadsAreCheckedAgainstEveryDeclaredSource(t *testing.T) {
	known, err := BriefingAccessSources(briefingSourcePacks(nil))
	if err != nil {
		t.Fatal(err)
	}
	git, ok := known["git"]
	if !ok || git.Brokered.RemoteHost != "*" {
		t.Fatalf("shipped git source missing: %+v", known)
	}
	producer := func(source string, optional bool) packdecl.Contribution {
		body, _ := json.Marshal(map[string]any{"kind": "briefing", "derive": "x",
			"reads": []any{map[string]any{"access": source, "optional": optional}}})
		var c packdecl.Contribution
		if err := json.Unmarshal(body, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	err = checkBriefingReads("house", producer("gti", true), known, nil)
	if err == nil || !strings.Contains(err.Error(), `did you mean "git"?`) {
		t.Fatalf("typo: %v", err)
	}
	err = checkBriefingReads("house", producer("git", false), known, nil)
	if err == nil || !strings.Contains(err.Error(), "yolo pack add "+git.Pack) {
		t.Fatalf("unselected required read: %v", err)
	}
	if err := checkBriefingReads("house", producer("git", true), known, nil); err != nil {
		t.Fatalf("optional unselected read: %v", err)
	}
	var gitPack *packload.Pack
	for _, p := range packload.Embedded() {
		if p.Name == git.Pack {
			gitPack = p
		}
	}
	other := *gitPack
	other.Name = "git-twin"
	if _, err := BriefingAccessSources([]*packload.Pack{gitPack, &other}); err == nil {
		t.Fatal("two owners of one source were accepted")
	}
}

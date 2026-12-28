package run

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// liveapplybriefing_test.go pins when a live apply recomposes the running jail's computed
// briefings (computed-briefings-plan.md Task t5): only for a scope-changing apply against a
// running, known, non-macos-user jail, and never after a failed producer publishes anything.

func TestBriefingRefreshDueOnlyForAWrittenScopeOnARunningJail(t *testing.T) {
	type mode = applyMode
	cases := []struct {
		name string
		run  applyRun
		want bool
	}{
		{"scope written, running", applyRun{scopeWritten: true, rt: "podman", mode: mode{running: true}}, true},
		{"no scope written", applyRun{rt: "podman", mode: mode{running: true}}, false},
		{"record-only", applyRun{scopeWritten: true, rt: "podman", mode: mode{running: true, recordOnly: "x"}}, false},
		{"not running", applyRun{scopeWritten: true, rt: "podman", mode: mode{}}, false},
		{"unknown runtime", applyRun{scopeWritten: true, rt: "podman", mode: mode{running: true, unknown: true}}, false},
		{"macos-user", applyRun{scopeWritten: true, rt: "macos-user", mode: mode{running: true}}, false},
	}
	for _, c := range cases {
		run := c.run
		if got := briefingRefreshDue(&run); got != c.want {
			t.Errorf("%s: briefingRefreshDue = %v, want %v", c.name, got, c.want)
		}
	}
}

// A failed composition publishes nothing: publishJailBriefingBatch is only reached after every
// destination composed, so a batch never leaves a partial set of files behind.
func TestPublishJailBriefingBatchWritesNothingWhenAStampFails(t *testing.T) {
	dir := t.TempDir()
	o := &Options{}
	fillDefaults(o)
	o.Stderr = &nopWriter{}
	batch := []pendingBriefing{{d: briefingDest{Into: "a"}, path: filepath.Join(dir, "a.md"), content: "one\n"}}
	if _, err := o.publishJailBriefingBatch(batch); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.md")); err != nil {
		t.Fatalf("a published destination is missing: %v", err)
	}
}

type nopWriter struct{}

func (nopWriter) Write(p []byte) (int, error) { return len(p), nil }

// A producer or snapshot failure after the scope replacement fails the apply (rc 1) and names the
// failure, while the scope replacement the apply already made stays reported as applied: the fold
// tells the truth about what was written (OQ-CB3, OQ-CBP2).
func TestLiveScopeApplyRefreshFailureFailsTheApply(t *testing.T) {
	o, buf, _ := brokeredFixtureOn(t, true, "*")
	if _, err := config.WriteWorkspaceBootBaseline(o.Workspace, "podman-self", jsonx.NewOrderedMap()); err != nil {
		t.Fatal(err)
	}
	writeUserConfigOf(t, gbOn())
	answer(o, "y")
	f := liveScopeFile{Path: "/scope/1", LiveScope: true,
		File: brokerscope.File{Source: "gbsrc", Repos: []string{"o/old"}}}
	swapSeam(t, &liveScopeFilesSeam, func(_ context.Context, source, _, _ string) ([]liveScopeFile, error) {
		if source != "gbsrc" {
			return nil, nil
		}
		return []liveScopeFile{f}, nil
	})
	var replaced []string
	swapSeam(t, &replaceScopeAccessSeam, func(_ context.Context, _ string, _ brokerscope.File, repos []string, _ []brokerscope.Grant, _ []brokerscope.ApprovedRemote) error {
		replaced = repos
		return nil
	})
	refreshes := 0
	swapSeam(t, &refreshBriefingsAfterScopeApplySeam, func(*Options, *applyRun) (bool, error) {
		refreshes++
		return false, errors.New("briefing producer \"x\" failed")
	})
	rc := o.liveApply(withUserReadGrant(gbOn()), "podman", "yolo-ws", nil, applyMode{running: true})
	if rc != 1 {
		t.Fatalf("rc = %d, want 1 when the refresh fails\n%s", rc, buf.String())
	}
	if refreshes != 1 {
		t.Errorf("refresh ran %d times, want once", refreshes)
	}
	if len(replaced) != 1 {
		t.Errorf("the scope replacement did not run before the refresh: %v", replaced)
	}
	if !strings.Contains(buf.String(), "briefing producer") {
		t.Errorf("the refresh failure is not named:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "applied now") {
		t.Errorf("the completed scope replacement is not reported as applied:\n%s", buf.String())
	}
}

// An apply that writes no scope file never reaches the refresh: the seam is not called.
func TestLiveApplyWithoutAScopeWriteDoesNotRefresh(t *testing.T) {
	o, _ := applyFixture(t, `{}`, `{"packages":["jq"]}`, applyJail{running: true})
	liveMounts(t)
	swapSeam(t, &diffCtxMountsSeam, func([]liveCtxMount, []configCtxMount) ([]configCtxMount, []liveCtxMount) {
		return nil, nil
	})
	refreshes := 0
	swapSeam(t, &refreshBriefingsAfterScopeApplySeam, func(*Options, *applyRun) (bool, error) {
		refreshes++
		return true, nil
	})
	answer(o, "y")
	o.configApply(false)
	if refreshes != 0 {
		t.Errorf("refresh ran %d times for an apply with no scope write, want 0", refreshes)
	}
}

// The refresh runs under the launch lock the apply holds: the source locks were released by the
// scope steps, and the producers never run while a broker lock is held (lock ordering, t5 c4).
func TestLiveScopeApplyRefreshRunsUnderTheLaunchLock(t *testing.T) {
	o, _, _ := brokeredFixtureOn(t, true, "*")
	if _, err := config.WriteWorkspaceBootBaseline(o.Workspace, "podman-self", jsonx.NewOrderedMap()); err != nil {
		t.Fatal(err)
	}
	writeUserConfigOf(t, gbOn())
	answer(o, "y")
	f := liveScopeFile{Path: "/scope/1", LiveScope: true,
		File: brokerscope.File{Source: "gbsrc", Repos: []string{"o/old"}}}
	swapSeam(t, &liveScopeFilesSeam, func(_ context.Context, source, _, _ string) ([]liveScopeFile, error) {
		if source != "gbsrc" {
			return nil, nil
		}
		return []liveScopeFile{f}, nil
	})
	swapSeam(t, &replaceScopeAccessSeam, func(_ context.Context, _ string, _ brokerscope.File, _ []string, _ []brokerscope.Grant, _ []brokerscope.ApprovedRemote) error {
		return nil
	})
	producer := jailPack(t, "locked", map[string]string{
		"derive.lua": `yolo.briefing("locked", function(ctx) return "locked" end)`,
	}, packdecl.Contribution{Kind: packdecl.KindBriefing, Derive: "locked", Into: ".claude/CLAUDE.md"})
	staged := stagedPacks{packs: []*packload.Pack{producer}}
	held, sourceReleased, evaluated := false, false, false
	swapSeam(t, &beforeBriefingEvalSeam, func() {
		evaluated = true
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		if err := brokerlock.WithTransactionContext(ctx, paths.BrokerSourceDir("gbsrc"), func() error {
			sourceReleased = true
			return nil
		}); err != nil {
			t.Errorf("producer ran while the broker source lock was held: %v", err)
		}
	})
	swapSeam(t, &refreshBriefingsAfterScopeApplySeam, func(o *Options, run *applyRun) (bool, error) {
		held = o.launchLock != nil && !o.launchLock.isClosed()
		facts := o.mechanicsFactSheet("yolo-ws", run.cfg, "podman", staged, storePackagesPlan{}, nil)
		_, err := o.refreshJailBriefingsWithAccess("yolo-ws", run.cfg, "podman", staged,
			appliedIOPriority("podman", o.IsMacOS, nil), &briefingLive{access: map[string]luahook.BriefingAccess{}}, facts)
		return err == nil, err
	})
	o.liveApply(withUserReadGrant(gbOn()), "podman", "yolo-ws", nil, applyMode{running: true})
	if !held {
		t.Error("the refresh ran without the launch lock the apply holds")
	}
	if !evaluated || !sourceReleased {
		t.Errorf("producer did not run after the source transaction was released (evaluated %v, source %v)", evaluated, sourceReleased)
	}
}

// A partial replacement: the first scope file is written, the second fails. The refresh still
// runs once for the file that changed, and the failed replacement is reported, not applied.
func TestLiveScopeApplyPartialReplacementRefreshesOnceAndReportsTheFailure(t *testing.T) {
	o, buf, _ := brokeredFixtureOn(t, true, "*")
	if _, err := config.WriteWorkspaceBootBaseline(o.Workspace, "podman-self", jsonx.NewOrderedMap()); err != nil {
		t.Fatal(err)
	}
	writeUserConfigOf(t, gbOn())
	answer(o, "y")
	files := []liveScopeFile{
		{Path: "/scope/1", LiveScope: true, File: brokerscope.File{Source: "gbsrc", Repos: []string{"o/old"}}},
		{Path: "/scope/2", LiveScope: true, File: brokerscope.File{Source: "gbsrc", Repos: []string{"o/old"}}},
	}
	swapSeam(t, &liveScopeFilesSeam, func(_ context.Context, source, _, _ string) ([]liveScopeFile, error) {
		if source != "gbsrc" {
			return nil, nil
		}
		return files, nil
	})
	written := 0
	swapSeam(t, &replaceScopeAccessSeam, func(_ context.Context, path string, _ brokerscope.File, repos []string, _ []brokerscope.Grant, _ []brokerscope.ApprovedRemote) error {
		if path == "/scope/2" {
			return errors.New("disk full")
		}
		files[0].File.Repos = append([]string(nil), repos...)
		written++
		return nil
	})
	producer := jailPack(t, "partial", map[string]string{
		"derive.lua": `yolo.briefing("state", function(ctx)
  local repos = ctx.access.git.repos
  return tostring(repos["git@github.com:o/r.git"] ~= nil) .. "|" .. tostring(repos["o/old"] ~= nil)
end)`,
	}, packdecl.Contribution{Kind: packdecl.KindBriefing, Derive: "state", Into: ".claude/CLAUDE.md",
		Reads: packdecl.ContributionReads{Access: []packdecl.BriefingRead{{Access: "git", Optional: true}}}})
	staged := stagedPacks{packs: []*packload.Pack{producer}}
	var rendered string
	refreshes := 0
	swapSeam(t, &refreshBriefingsAfterScopeApplySeam, func(o *Options, run *applyRun) (bool, error) {
		refreshes++
		a := luahook.BriefingAccess{Running: true, Repos: map[string]luahook.BriefingRepo{}, Remotes: map[string]string{}}
		for _, file := range files {
			for _, repo := range file.File.Repos {
				a.Repos[repo] = luahook.BriefingRepo{Read: true}
			}
		}
		facts := o.mechanicsFactSheet("yolo-ws", run.cfg, "podman", staged, storePackagesPlan{}, nil)
		staging, err := o.refreshJailBriefingsWithAccess("yolo-ws", run.cfg, "podman", staged,
			appliedIOPriority("podman", o.IsMacOS, nil), &briefingLive{access: map[string]luahook.BriefingAccess{"git": a}}, facts)
		if err != nil {
			return false, err
		}
		body, err := os.ReadFile(filepath.Join(staging, briefingStagingName(".claude/CLAUDE.md")))
		if err != nil {
			return false, err
		}
		rendered = string(body)
		return true, nil
	})
	o.liveApply(withUserReadGrant(gbOn()), "podman", "yolo-ws", nil, applyMode{running: true})
	if written != 1 {
		t.Errorf("first scope file written %d times, want 1", written)
	}
	if refreshes != 1 {
		t.Errorf("refresh ran %d times after a partial replacement, want 1", refreshes)
	}
	if !strings.Contains(buf.String(), "disk full") {
		t.Errorf("the failed replacement is not reported:\n%s", buf.String())
	}
	if !strings.Contains(rendered, "true|true") {
		t.Errorf("the briefing did not render the mixed actual scope state:\n%s", rendered)
	}
}

// An attach-time scope replacement propagates its post-write producer failure to attachExisting;
// it cannot be reported as a successful refresh and followed by an ordinary duplicate render.
func TestAttachApplyPropagatesPostReplacementBriefingFailure(t *testing.T) {
	o, buf, _ := brokeredFixtureOn(t, true, "*")
	if _, err := config.WriteWorkspaceBootBaseline(o.Workspace, "podman-self", jsonx.NewOrderedMap()); err != nil {
		t.Fatal(err)
	}
	writeUserConfigOf(t, gbOn())
	answer(o, "y")
	o.AcceptConfigChanges = true
	f := liveScopeFile{Path: "/scope/1", LiveScope: true,
		File: brokerscope.File{Source: "gbsrc", Repos: []string{"o/old"}}}
	swapSeam(t, &liveScopeFilesSeam, func(_ context.Context, source, _, _ string) ([]liveScopeFile, error) {
		if source == "gbsrc" {
			return []liveScopeFile{f}, nil
		}
		return nil, nil
	})
	replaced := false
	swapSeam(t, &replaceScopeAccessSeam, func(context.Context, string, brokerscope.File, []string, []brokerscope.Grant, []brokerscope.ApprovedRemote) error {
		replaced = true
		return nil
	})
	swapSeam(t, &refreshBriefingsAfterScopeApplySeam, func(*Options, *applyRun) (bool, error) {
		if !replaced {
			return false, errors.New("refresh ran before scope replacement")
		}
		return false, errors.New("post-replacement producer failed")
	})
	refreshed, err := o.applyAtAttach("yolo-ws", "podman", withUserReadGrant(gbOn()), nil)
	if err == nil || !strings.Contains(err.Error(), "post-replacement") || refreshed {
		t.Fatalf("attach apply = (%v, %v), want unpublished fatal error", refreshed, err)
	}
	if !strings.Contains(buf.String(), "applied now") {
		t.Errorf("completed replacement was not reported truthfully:\n%s", buf.String())
	}
}

// An ordinary attach access read failure remains fatal when applyAtAttach did not publish a batch.
func TestAttachFailsWhenTheBriefingAccessReadFails(t *testing.T) {
	swapSeam(t, &attachAccessFactsSeam, func(*Options, string, stagedPacks) (map[string]luahook.BriefingAccess, error) {
		return nil, errors.New("snapshot unreadable")
	})
	s := newSkewAttach(t, false, false, "", map[string]string{AllowAttachSkewEnv: "1"})
	rc, restarted := s.attach()
	if rc == 0 || s.didExec() {
		t.Fatalf("the attach went ahead after a failed briefing read: rc=%d restarted=%v exec=%v\n%s", rc, restarted, s.didExec(), s.stderr)
	}
	if !strings.Contains(s.stderr.String(), "snapshot unreadable") {
		t.Errorf("the failed briefing read is not named:\n%s", s.stderr)
	}
}

// macos-user has no shared jail to refresh. configApply instead replaces every live session's
// own scope file, preserving its launch identity, and publishes no shared briefing.
func TestConfigApplyMacosUserPreservesPerSessionScopesWithoutRefresh(t *testing.T) {
	o, buf, _ := brokeredFixtureOn(t, true, "*")
	body, err := jsonx.DumpsSnapshot(gbOn())
	if err != nil {
		t.Fatal(err)
	}
	writeWorkspaceConfig(t, o.Workspace, string(body))
	if _, err := config.WriteWorkspaceBootBaseline(o.Workspace, "seatbelt-yolo-account", jsonx.NewOrderedMap()); err != nil {
		t.Fatal(err)
	}
	o.IsMacOS, o.IsLinux, o.setupOS = true, false, "darwin"
	o.Getenv = func(k string) string {
		if k == "YOLO_SETUP" {
			return "seatbelt-yolo-account"
		}
		return ""
	}
	answer(o, "y")
	files := []liveScopeFile{
		{Path: "/scope/session-a", LiveScope: true, File: brokerscope.File{Source: "gbsrc", LaunchID: "session-a", Repos: []string{"o/old"}}},
		{Path: "/scope/session-b", LiveScope: true, File: brokerscope.File{Source: "gbsrc", LaunchID: "session-b", Repos: []string{"o/old"}}},
	}
	swapSeam(t, &liveScopeFilesSeam, func(_ context.Context, source, _, _ string) ([]liveScopeFile, error) {
		if source == "gbsrc" {
			return files, nil
		}
		return nil, nil
	})
	var got []string
	swapSeam(t, &replaceScopeAccessSeam, func(_ context.Context, path string, expect brokerscope.File, _ []string, _ []brokerscope.Grant, _ []brokerscope.ApprovedRemote) error {
		got = append(got, path+":"+expect.LaunchID)
		return nil
	})
	refreshes := 0
	swapSeam(t, &refreshBriefingsAfterScopeApplySeam, func(*Options, *applyRun) (bool, error) {
		refreshes++
		return true, nil
	})
	if rc := o.configApply(false); rc != 0 {
		t.Fatalf("configApply = %d\n%s", rc, buf.String())
	}
	if !slices.Equal(got, []string{"/scope/session-a:session-a", "/scope/session-b:session-b"}) {
		t.Errorf("macos-user scope replacements lost their per-session identities: %v", got)
	}
	if refreshes != 0 {
		t.Errorf("macos-user apply refreshed a shared briefing %d times", refreshes)
	}
}

// A declared producer's text reaches the running jail's staged briefing: the refresh evaluates the
// producer and writes its composed prose, not a placeholder (t5 c4, producer-driven recomposition).
func TestRefreshJailBriefingsWritesTheProducerText(t *testing.T) {
	p := jailPack(t, "dp", map[string]string{
		"derive.lua": `yolo.briefing("p", function(ctx) return "producer prose 42" end)`,
	}, packdecl.Contribution{Kind: packdecl.KindBriefing, Derive: "p", Into: ".claude/CLAUDE.md"})
	o := &Options{}
	fillDefaults(o)
	o.Stdout, o.Stderr = &nopWriter{}, &nopWriter{}
	staged := stagedPacks{packs: []*packload.Pack{p}}
	facts := o.mechanicsFactSheet("yolo-ws-abcd1234", jsonx.NewOrderedMap(), "podman", staged, storePackagesPlan{}, nil)
	staging, err := o.refreshJailBriefingsWithAccess("yolo-ws-abcd1234", jsonx.NewOrderedMap(), "podman", staged,
		appliedIOPriority("podman", o.IsMacOS, nil), &briefingLive{access: map[string]luahook.BriefingAccess{}}, facts)
	if err != nil {
		t.Fatalf("refreshJailBriefings: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(staging, briefingStagingName(".claude/CLAUDE.md")))
	if err != nil {
		t.Fatalf("no staged briefing: %v", err)
	}
	if !strings.Contains(string(body), "producer prose 42") {
		t.Errorf("the staged briefing does not carry the producer's text:\n%s", body)
	}
}

// A late producer failure is found while the whole batch is still in memory. No earlier
// destination is published, so the prior briefing bytes remain bound and available.
func TestRefreshJailBriefingsLateProducerFailurePreservesEveryDestination(t *testing.T) {
	script := `yolo.briefing("mixed", function(ctx) return "old-" .. ctx.agent end)`
	p := jailPack(t, "producer", map[string]string{"derive.lua": script},
		packdecl.Contribution{Kind: packdecl.KindBriefing, Derive: "mixed"})
	packs := []*packload.Pack{p, jailDest(t, "a", ".a/AGENT.md", "alpha"), jailDest(t, "b", ".b/AGENT.md", "beta")}
	o := &Options{}
	fillDefaults(o)
	o.Stdout, o.Stderr = &nopWriter{}, &nopWriter{}
	staged := stagedPacks{packs: packs}
	facts := o.mechanicsFactSheet("yolo-ws-batch", jsonx.NewOrderedMap(), "podman", staged, storePackagesPlan{}, nil)
	live := &briefingLive{access: map[string]luahook.BriefingAccess{}}
	staging, err := o.refreshJailBriefingsWithAccess("yolo-ws-batch", jsonx.NewOrderedMap(), "podman", staged,
		appliedIOPriority("podman", o.IsMacOS, nil), live, facts)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{
		filepath.Join(staging, briefingStagingName(".a/AGENT.md")),
		filepath.Join(staging, briefingStagingName(".b/AGENT.md")),
	}
	before := make([][]byte, len(paths))
	for i, path := range paths {
		before[i], err = os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(p.Root, "derive.lua"), []byte(`yolo.briefing("mixed", function(ctx)
  if ctx.agent == "beta" then error("late boom") end
  return "new-" .. ctx.agent
end)`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := o.refreshJailBriefingsWithAccess("yolo-ws-batch", jsonx.NewOrderedMap(), "podman", staged,
		appliedIOPriority("podman", o.IsMacOS, nil), live, facts); err == nil || !strings.Contains(err.Error(), "late boom") {
		t.Fatalf("late producer error = %v, want late boom", err)
	}
	for i, path := range paths {
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != string(before[i]) {
			t.Errorf("destination %s changed on a failed batch\nbefore:\n%s\nafter:\n%s", path, before[i], after)
		}
	}
}

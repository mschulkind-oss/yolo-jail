package run

// attacheffective_test.go pins what an attach renders its briefing and skills from (ZRL-D12,
// docs/design/zero-restart-live-operation.md §2.5 and §7 "Attach briefings follow the effective
// config"). Every case but the table's goes through attachExisting, with the attach's own gate.

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/ioprio"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// TestAttachBriefingConfigTable is the design's table, row by row.
func TestAttachBriefingConfigTable(t *testing.T) {
	keys := append(append([]string{"packages", "resources", "mounts", "providers"}, userTextBriefingKeys...), sessionBriefingKeys...)
	of := func(v string) *jsonx.OrderedMap {
		m := jsonx.NewOrderedMap()
		for _, k := range keys {
			m.Set(k, v)
		}
		return m
	}
	want := func(key string, user, session bool) string {
		for _, k := range userTextBriefingKeys {
			if k == key && user {
				return "user"
			}
		}
		for _, k := range sessionBriefingKeys {
			if k == key && session {
				return "session"
			}
		}
		return "record"
	}
	for _, user := range []bool{true, false} {
		for _, session := range []bool{true, false} {
			var u, s *jsonx.OrderedMap
			if user {
				u = of("user")
			}
			if session {
				s = of("session")
			}
			merged := of("record")
			got := attachBriefingConfig(merged, u, s)
			for _, k := range keys {
				if g := cfgStr(got, k); g != want(k, user, session) {
					t.Errorf("user=%v session=%v: %s = %q, want %q", user, session, k, g, want(k, user, session))
				}
			}
			if cfgStr(merged, "security") != "record" || cfgStr(merged, "agents_md_extra") != "record" {
				t.Error("the record's map was changed")
			}
		}
	}
	// A key the source no longer sets is gone, not left at the record's value.
	got := attachBriefingConfig(of("record"), jsonx.NewOrderedMap(), jsonx.NewOrderedMap())
	for _, k := range append(append([]string{}, userTextBriefingKeys...), sessionBriefingKeys...) {
		if _, present := got.Get(k); present {
			t.Errorf("%s was removed from its source and is still rendered", k)
		}
	}
	if cfgStr(got, "packages") != "record" {
		t.Error("a restart-only key left the record's value")
	}
}

const (
	effectiveCname = "yolo-ws-effective"
	effectiveToken = "tok-effective"
	effectiveUser  = `{"agents_md_extra":"USER-TEXT","resources":{"memory":"4g"},"security":{"blocked_tools":["usertool"]}}`
)

// effectiveJail is a running jail launched from a workspace and user config, with the records its
// launch wrote, that a test attaches to.
type effectiveJail struct {
	t     *testing.T
	rt    string
	base  Options
	home  string
	packs []*packload.Pack
	env   string
}

// newEffectiveJail launches the jail from user and boot. sheet writes podman's launch snapshot.
func newEffectiveJail(t *testing.T, rt, user, boot string) *effectiveJail {
	t.Helper()
	skillGlobalsRestored(t)
	jailcontent.SetPackSkillDirs(nil)
	jailcontent.SetPackSkillTargets(nil)
	o, buf, _ := resourcesFixture(t, boot, boot, "")
	o.IsTTYStdin = func() bool { return false }
	j := &effectiveJail{t: t, rt: rt, home: os.Getenv("HOME"), packs: claudePackFixture(t),
		env: currentJailEnv + config.EffectiveConfigTokenEnv + "=" + effectiveToken + "\n"}
	o.Setup = setup.MustBuiltIn("podman-self")
	if rt == "container" {
		o.Setup = setup.MustBuiltIn("apple-container-self")
		j.env = strings.ReplaceAll(j.env, setup.EnvVar+"=podman-self", setup.EnvVar+"=apple-container-self")
	} else {
		j.env += ctxMountsTokenEnv + "=" + effectiveToken + "\n"
	}
	j.writeUser(user)
	merged, ok := o.loadAndValidateConfig()
	if !ok {
		t.Fatalf("the launch config did not load:\n%s", buf.String())
	}
	staged := stagedPacks{root: "/ctx/packs", packs: j.packs}
	adoptPackRecords(j.packs)
	if rt == "podman" {
		launch := *o
		facts := launch.mechanicsFactSheet(effectiveCname, merged, rt, staged, storePackagesPlan{}, nil)
		if _, err := launch.refreshJailBriefings(effectiveCname, merged, rt, staged, ioprio.Normal, facts); err != nil {
			t.Fatal(err)
		}
		if err := writeMechanicsApplied(effectiveCname, effectiveToken, facts); err != nil {
			t.Fatal(err)
		}
		if err := writeCtxMountRecord(effectiveCname, effectiveToken, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := config.WriteEffectiveConfigRecord(effectiveCname, effectiveToken, mapOf(t, boot), merged); err != nil {
		t.Fatal(err)
	}
	if _, err := config.WriteWorkspaceBootBaseline(o.Workspace, o.setupName(), mapOf(t, boot)); err != nil {
		t.Fatal(err)
	}
	writeCurrentKeeperRecord(t, effectiveCname, keeperRecord{Started: time.Now(), Workspace: o.Workspace, Runtime: rt, MCPTeardownKnown: true})
	inner, ac := o.Exec, acRuntime(t, j.env)
	o.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
		switch {
		case rt == "container" && len(argv) > 1 && argv[1] == "inspect":
			return ac(argv, dir, env, timeout)
		case rt == "podman" && len(argv) > 1 && argv[1] == "inspect":
			return ExecResult{Ran: true, Stdout: podmanInspectFixture(j.env)}
		}
		res := inner(argv, dir, env, timeout)
		if !res.Ran && len(argv) > 1 && argv[0] == rt && argv[1] == "exec" {
			return ExecResult{Ran: true} // a live forward step
		}
		return res
	}
	j.base = *o
	// PATH holds nothing but the runtime the attach execs.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, rt), []byte("#!/bin/sh\n: > '"+filepath.Join(bin, "execed")+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return j
}

func (j *effectiveJail) writeUser(body string) { writeUserConfigBody(j.t, j.home, body) }

// attach enters the jail as one new invocation, answering its gate with ans ("" is no terminal),
// and returns the briefing the session reads and what the attach printed.
func (j *effectiveJail) attach(ans string) (briefing, said string) {
	j.t.Helper()
	o := j.base
	var stderr bytes.Buffer
	o.Stdout, o.Stderr = &bytes.Buffer{}, &stderr
	o.IsTTYStdin = func() bool { return false }
	if ans != "" {
		answer(&o, ans)
	}
	cfg, ok := o.loadAndValidateConfig()
	if !ok {
		j.t.Fatalf("the attach's config did not load:\n%s", stderr.String())
	}
	channel := channelFor(j.t, &o, cfg, j.packs, emptyEnv())
	rc, restarted := o.attachExisting(effectiveCname, j.rt, "true", cfg,
		stagedPacks{root: "/ctx/packs", packs: j.packs}, channel, false, nil)
	o.releaseSessionLock()
	if rc != 0 || restarted {
		j.t.Fatalf("attach = (%d, %v), want it to go ahead:\n%s", rc, restarted, stderr.String())
	}
	if o.attachEffective != nil {
		j.t.Error("the effective config outlived the briefing refresh")
	}
	return stagedBriefing(j.t), stderr.String()
}

// stagedDir is where the jail's briefings and skills are staged.
func stagedDir() string {
	return filepath.Dir(filepath.Dir(config.EffectiveConfigRecordPath(effectiveCname)))
}

// stagedBriefing is what the session reads: the briefing, and the limits topic it points at, which
// is where the resource limits are. An Apple Container attach leaves the topics as last staged, and
// these jails staged none.
func stagedBriefing(t *testing.T) string {
	t.Helper()
	var text strings.Builder
	for _, path := range []string{briefingStagingName(claudeBriefingDest),
		filepath.Join(jailcontent.SkillStagingName("claude"), "jail-mechanics", "topics", "limits.md")} {
		body, err := os.ReadFile(filepath.Join(stagedDir(), path))
		if err != nil && !(os.IsNotExist(err) && filepath.Base(path) == "limits.md") {
			t.Fatal(err)
		}
		text.Write(body)
	}
	return text.String()
}

func (j *effectiveJail) workspace(body string) { writeWorkspaceConfig(j.t, j.base.Workspace, body) }

// wantBriefing fails for each of has the text lacks and each of not it carries.
func wantBriefing(t *testing.T, text, said string, has, not []string) {
	t.Helper()
	for _, s := range has {
		if !strings.Contains(text, s) {
			t.Errorf("the briefing lacks %q\n--- attach said ---\n%s\n--- briefing ---\n%s", s, said, text)
		}
	}
	for _, s := range not {
		if strings.Contains(text, s) {
			t.Errorf("the briefing carries %q\n--- attach said ---\n%s", s, said)
		}
	}
}

func TestAttachBriefingShowsAppliedWorkspaceChangesAndKeepsTheUsers(t *testing.T) {
	j := newEffectiveJail(t, "podman", effectiveUser, `{}`)
	j.workspace(`{"agents_md_extra":"WORKSPACE-TEXT","security":{"blocked_tools":["wstool"]},` +
		`"resources":{"cpus":3},"network":{"forward_host_ports":[9417]}}`)
	text, said := j.attach("y")
	// usertool and memory are set only in the user config.
	wantBriefing(t, text, said, []string{"WORKSPACE-TEXT", "wstool", "usertool", "cpus=3", "memory=4g", "9417"}, []string{"USER-TEXT"})

	// The next plain attach still shows them, from the record alone.
	text, said = j.attach("")
	wantBriefing(t, text, said, []string{"WORKSPACE-TEXT", "wstool", "usertool", "cpus=3", "memory=4g", "9417"}, nil)
	o := j.base
	facts, ok := readMechanicsApplied(effectiveCname, strings.Split(j.env, "\n"))
	if !ok || facts.AppliedAgentsMDExtra != "WORKSPACE-TEXT" {
		t.Errorf("the saved sheet's text = %q (ok %v), want the applied one", facts.AppliedAgentsMDExtra, ok)
	}

	// Removing the applied workspace value brings the user's text back, in the saved sheet too. The
	// cpus limit stays, since removing one waits for a restart.
	j.workspace(`{"resources":{"cpus":3}}`)
	text, said = j.attach("y")
	wantBriefing(t, text, said, []string{"USER-TEXT", "usertool"}, []string{"WORKSPACE-TEXT", "wstool", "9417"})
	if facts, ok = readMechanicsApplied(effectiveCname, strings.Split(j.env, "\n")); !ok || facts.AppliedAgentsMDExtra != "USER-TEXT" {
		t.Errorf("after the removal the saved sheet's text = %q (ok %v), want the user's\n%s", facts.AppliedAgentsMDExtra, ok, said)
	}
	if _, drifted, _, err := config.WorkspaceConfigDrift(o.Workspace, o.setupName()); err != nil || drifted {
		t.Errorf("the applied changes still drift: %v %v\n%s", drifted, err, said)
	}
}

func TestAttachBriefingLeavesOutPendingEdits(t *testing.T) {
	j := newEffectiveJail(t, "podman", effectiveUser, `{"agents_md_extra":"APPROVED-TEXT"}`)
	pending := []string{"DECLINED-TEXT", "memory=7g", "8123", "5432"}
	// Restart-only in the user config (no apply folds one), and unapproved in the workspace's.
	j.writeUser(strings.Replace(effectiveUser, "4g", "7g", 1))
	j.workspace(`{"agents_md_extra":"DECLINED-TEXT","network":{"ports":["8123:8123"],"forward_host_ports":[5432]}}`)
	for _, ans := range []string{"", "n"} {
		text, said := j.attach(ans)
		wantBriefing(t, text, said, []string{"APPROVED-TEXT", "memory=4g"}, pending)
		if strings.Contains(said, "may describe changes this jail does not have") {
			t.Errorf("an attach with a trusted record printed the no-record line:\n%s", said)
		}
	}
	// Approved, a published port still waits for a restart.
	text, said := j.attach("y")
	wantBriefing(t, text, said, []string{"DECLINED-TEXT", "memory=4g"}, []string{"8123", "memory=7g"})
}

func TestAttachBriefingTakesAUserTextEditWithNoApply(t *testing.T) {
	j := newEffectiveJail(t, "podman", effectiveUser, `{}`)
	j.writeUser(strings.Replace(effectiveUser, "USER-TEXT", "EDITED-USER-TEXT", 1))
	text, said := j.attach("")
	wantBriefing(t, text, said, []string{"EDITED-USER-TEXT"}, nil)
}

func TestAttachBriefingIgnoresTheRecordsAJailCanWrite(t *testing.T) {
	j := newEffectiveJail(t, "podman", effectiveUser, `{"agents_md_extra":"APPROVED-TEXT"}`)
	before, _ := j.attach("")
	forged := `{"agents_md_extra":"FORGED","resources":{"memory":"99g"},"security":{"blocked_tools":["forgedtool"]}}`
	for _, path := range []string{config.WorkspaceConfigBootPath(j.base.Workspace, j.base.setupName()),
		filepath.Join(filepath.Dir(config.WorkspaceConfigBootPath(j.base.Workspace, j.base.setupName())), "config-assembled.json")} {
		if err := os.WriteFile(path, []byte(forged), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	after, said := j.attach("")
	if after != before {
		t.Errorf("a file the jail can write changed the briefing:\n%s\n--- before ---\n%s\n--- after ---\n%s", said, before, after)
	}
}

// A record with another token is no record: the attach renders as it always did and goes ahead, and
// one line says the briefing may be ahead of the jail when something is pending.
func TestAttachWithoutATrustedRecordRendersAsBefore(t *testing.T) {
	const line = "may describe changes this jail does not have; run `yolo stop`, then `yolo`"
	j := newEffectiveJail(t, "podman", effectiveUser, `{"agents_md_extra":"LAUNCH-TEXT"}`)
	if err := config.WriteEffectiveConfigRecord(effectiveCname, "another-token", mapOf(t, `{"agents_md_extra":"STALE"}`),
		mapOf(t, `{"agents_md_extra":"STALE"}`)); err != nil {
		t.Fatal(err)
	}
	text, said := j.attach("")
	wantBriefing(t, text, said, []string{"LAUNCH-TEXT"}, []string{"STALE"})
	if strings.Contains(said, line) {
		t.Errorf("nothing is pending, and the attach said the briefing may be ahead:\n%s", said)
	}
	j.workspace(`{"agents_md_extra":"LAUNCH-TEXT","packages":["jq"]}`)
	text, said = j.attach("")
	wantBriefing(t, text, said, []string{"LAUNCH-TEXT"}, []string{"STALE"})
	if strings.Count(said, line) != 1 {
		t.Errorf("the attach must say once that the briefing may be ahead of the jail:\n%s", said)
	}
}

func TestAttachWithAFailedRecordWriteLeavesTheKeyPending(t *testing.T) {
	j := newEffectiveJail(t, "podman", effectiveUser, `{"agents_md_extra":"OLD-TEXT"}`)
	j.workspace(`{"agents_md_extra":"NEW-TEXT"}`)
	restore := config.FailEffectiveConfigWritesForTest(errors.New("disk full"))
	defer restore()
	text, said := j.attach("y")
	wantBriefing(t, text, said, []string{"OLD-TEXT"}, []string{"NEW-TEXT"})
	keys, err := config.WorkspaceConfigDriftKeys(j.base.Workspace, j.base.setupName())
	if err != nil || len(keys) != 1 || keys[0] != "agents_md_extra" {
		t.Errorf("drift lists %v (%v), want agents_md_extra", keys, err)
	}
	// With the fault cleared, the next attach's apply folds it.
	restore()
	text, said = j.attach("y")
	wantBriefing(t, text, said, []string{"NEW-TEXT"}, []string{"OLD-TEXT"})
}

// The session keys follow the channel: a jail that takes no session inputs keeps the record's.
func TestAttachBriefingSessionKeysFollowTheChannel(t *testing.T) {
	edited := strings.Replace(effectiveUser, "usertool", "editedtool", 1)
	j := newEffectiveJail(t, "podman", effectiveUser, `{}`)
	j.writeUser(edited)
	text, said := j.attach("")
	wantBriefing(t, text, said, []string{"editedtool"}, []string{"usertool"})

	var tags []string
	for _, tag := range strings.Fields(strings.ReplaceAll(launchContractTagsValue(), ",", " ")) {
		if tag != contractSessionInputs {
			tags = append(tags, tag)
		}
	}
	sep := ","
	if !strings.Contains(launchContractTagsValue(), ",") {
		sep = " "
	}
	j.env = strings.Replace(j.env, entrypoint.ContractTagsEnv+"="+launchContractTagsValue(),
		entrypoint.ContractTagsEnv+"="+strings.Join(tags, sep), 1)
	text, said = j.attach("")
	wantBriefing(t, text, said, []string{"usertool"}, []string{"editedtool"})
}

// A user config that no longer composes leaves the user text at the record's value, with a warning.
func TestAttachBriefingWarnsWhenTheUserConfigDoesNotCompose(t *testing.T) {
	j := newEffectiveJail(t, "podman", effectiveUser, `{}`)
	o := j.base
	var stderr bytes.Buffer
	o.Stdout, o.Stderr = &bytes.Buffer{}, &stderr
	cfg, _ := o.loadAndValidateConfig()
	channel := channelFor(t, &o, cfg, j.packs, emptyEnv())
	j.writeUser(`{"agents_md_extra": `) // broken after the launch's own load
	rc, _ := o.attachExisting(effectiveCname, "podman", "true", cfg,
		stagedPacks{root: "/ctx/packs", packs: j.packs}, channel, false, nil)
	o.releaseSessionLock()
	if rc != 0 {
		t.Fatalf("rc = %d\n%s", rc, stderr.String())
	}
	if !strings.Contains(stderr.String(), "could not read today's user config for this session's briefing") {
		t.Errorf("the attach did not warn:\n%s", stderr.String())
	}
	wantBriefing(t, stagedBriefing(t), stderr.String(), []string{"USER-TEXT", "4g"}, nil)
}

// The Apple Container path has no launch sheet, and renders the text, the workspace skills and the
// skill imports from the record; without a trusted one it leaves them out, as before.
func TestAppleContainerAttachRendersTextAndSkillsFromTheRecord(t *testing.T) {
	imports, err := jsonx.DumpsSnapshot(importLaunchConfig())
	if err != nil {
		t.Fatal(err)
	}
	gitPath := os.Getenv("PATH")
	j := newEffectiveJail(t, "container", effectiveUser, imports)
	attachPath := os.Getenv("PATH")
	t.Setenv("PATH", gitPath)
	store, commit := prepareRunImportStore(t, j.base.Workspace)
	if err := store.WriteResolution(runImportResolution(config.SkillImports(importLaunchConfig())[0], commit)); err != nil {
		t.Fatal(err)
	}
	// The projection runs git, and the attach execs the fake runtime.
	t.Setenv("PATH", attachPath+string(os.PathListSeparator)+gitPath)
	skill := filepath.Join(j.base.Workspace, ".agents", "skills", "project-note", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skill, []byte("project skill\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	staged := func(name string) bool {
		_, err := os.Stat(filepath.Join(stagedDir(),
			jailcontent.SkillStagingName("claude"), name, "SKILL.md"))
		return err == nil
	}

	text, said := j.attach("")
	wantBriefing(t, text, said, []string{"USER-TEXT", "usertool"}, nil)
	if !staged("project-note") || !staged("review") {
		t.Errorf("workspace skill staged=%v, imported skill staged=%v, want both\n%s", staged("project-note"), staged("review"), said)
	}

	if err := os.Remove(config.EffectiveConfigRecordPath(effectiveCname)); err != nil {
		t.Fatal(err)
	}
	text, said = j.attach("")
	wantBriefing(t, text, said, []string{"usertool"}, []string{"USER-TEXT"})
	if staged("project-note") || staged("review") {
		t.Errorf("an attach with no trusted record rendered workspace skills\n%s", said)
	}
}

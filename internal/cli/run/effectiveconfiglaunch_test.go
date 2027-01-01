package run

import (
	"bytes"
	"context"
	"errors"
	"go/ast"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/skillimports"
)

// effectiveSnapshot is a map's canonical snapshot, for comparing record maps with fixtures.
func effectiveSnapshot(t *testing.T, m *jsonx.OrderedMap) string {
	t.Helper()
	s, err := config.SnapshotJSON(m)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestLaunchWritesTheEffectiveConfigRecordWithItsToken pins the launch call site (ZRL-D12): a fresh
// podman or Apple Container launch writes the record beside config-boot.json, holding the workspace
// config and the merged config it launched with, and returns the token the container gets.
func TestLaunchWritesTheEffectiveConfigRecordWithItsToken(t *testing.T) {
	for _, rt := range []string{"podman", "container"} {
		t.Run(rt, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			ws := t.TempDir()
			writeWorkspaceConfig(t, ws, `{"agents_md_extra": "workspace text"}`)
			var buf bytes.Buffer
			o := &Options{Workspace: ws, Stderr: &buf, Stdout: &buf}
			const cname = "yolo-ws-effcfg1"
			merged := mapOf(t, `{"agents_md_extra": "workspace text", "agents": ["claude"]}`)

			tok := o.writeEffectiveConfigRecord(rt, cname, merged)
			if tok == "" {
				t.Fatalf("a fresh %s launch returned no token; output: %s", rt, buf.String())
			}
			gotWS, gotMG, ok := config.ReadEffectiveConfigRecord(cname, tok)
			if !ok {
				t.Fatal("the record must answer for the token the launch returned")
			}
			if got, want := effectiveSnapshot(t, gotWS), effectiveSnapshot(t, mapOf(t, `{"agents_md_extra": "workspace text"}`)); got != want {
				t.Errorf("record workspace map = %s, want the workspace config %s", got, want)
			}
			if got, want := effectiveSnapshot(t, gotMG), effectiveSnapshot(t, merged); got != want {
				t.Errorf("record merged map = %s, want the launch's merged config %s", got, want)
			}
			if _, _, ok := config.ReadEffectiveConfigRecord(cname, "another-token"); ok {
				t.Error("a different token must not read the record")
			}
		})
	}
}

// TestLaunchWritesNoEffectiveConfigRecordWhereItDoesNotBelong: macos-user and sealed launches write
// no record and hand the container no token.
func TestLaunchWritesNoEffectiveConfigRecordWhereItDoesNotBelong(t *testing.T) {
	cases := []struct {
		name   string
		rt     string
		sealed bool
	}{
		{"macos-user", "macos-user", false},
		{"sealed podman", "podman", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			ws := t.TempDir()
			writeWorkspaceConfig(t, ws, `{}`)
			var buf bytes.Buffer
			o := &Options{Workspace: ws, Stderr: &buf, Stdout: &buf, Sealed: tc.sealed}
			const cname = "yolo-ws-nocfg1"
			if tok := o.writeEffectiveConfigRecord(tc.rt, cname, mapOf(t, `{}`)); tok != "" {
				t.Errorf("token = %q, want none", tok)
			}
			if _, err := os.Stat(config.EffectiveConfigRecordPath(cname)); !os.IsNotExist(err) {
				t.Errorf("a record was written for %s: stat err = %v", tc.name, err)
			}
		})
	}
}

// TestAssembledArgvCarriesTheEffectiveConfigToken pins the argv call site: the token is frozen into
// the container as YOLO_EFFECTIVE_CONFIG_TOKEN, and a sealed launch's argv carries none.
func TestAssembledArgvCarriesTheEffectiveConfigToken(t *testing.T) {
	const want = config.EffectiveConfigTokenEnv + "=tok-argv"
	argvWith := func(sealed bool) []string {
		emptyLoopholeDirs(t)
		home := t.TempDir()
		ws := t.TempDir()
		o := goldenOptions(ws, home)
		var buf bytes.Buffer
		o.Stderr, o.Stdout = &buf, &buf
		return o.assembleRunCmd(&assembleInput{
			cfg:                  mapOf(t, `{}`),
			rt:                   "podman",
			cname:                "yolo-ws-argv1",
			packs:                claudePackFixture(t),
			agentsPath:           "/agents/yolo-ws-argv1",
			wsState:              "/ws/.yolo/home",
			miseStore:            "/mise-store",
			yoloVersion:          "9.9.9-test",
			mountTargets:         map[string]struct{}{},
			effectiveConfigToken: "tok-argv",
			sealed:               sealed,
		})
	}
	if !containsArg(argvWith(false), want) {
		t.Errorf("unsealed argv lacks %s", want)
	}
	if containsArg(argvWith(true), want) {
		t.Errorf("sealed argv carries %s", want)
	}
}

// TestFoldKeepsTheUserConfigsPartOfAMergedTable: a workspace fold takes the workspace value at the
// applied path and the merged value from the gate's config, so the user config's sibling keys in the
// same table survive in the record.
func TestFoldKeepsTheUserConfigsPartOfAMergedTable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	const cname = "jail-table"
	const token = "tok-table"
	if _, err := config.WriteWorkspaceBootBaseline(ws, "podman-self", mapOf(t, `{"security":{"blocked_tools":[]}}`)); err != nil {
		t.Fatal(err)
	}
	launchMerged := mapOf(t, `{"security":{"blocked_tools":[],"user_part":"kept"}}`)
	if err := config.WriteEffectiveConfigRecord(cname, token, mapOf(t, `{"security":{"blocked_tools":[]}}`), launchMerged); err != nil {
		t.Fatal(err)
	}
	current := mapOf(t, `{"security":{"blocked_tools":["curl"]}}`)
	gateMerged := mapOf(t, `{"security":{"blocked_tools":["curl"],"user_part":"kept"}}`)
	o := &Options{Workspace: ws}
	o.foldApplied(&applyRun{rt: "podman", cname: cname, mode: applyMode{running: true}, current: current, cfg: gateMerged,
		envLines: []string{config.EffectiveConfigTokenEnv + "=" + token}},
		[]applyChange{{kind: changeKey, key: "security.blocked_tools", outcome: outcomeAppliedNow}})
	gotWS, gotMG, ok := config.ReadEffectiveConfigRecord(cname, token)
	if !ok {
		t.Fatal("the record must still be trusted after the fold")
	}
	if got, want := effectiveSnapshot(t, gotMG), effectiveSnapshot(t, gateMerged); got != want {
		t.Errorf("record merged map = %s, want the gate's merged config %s (the user part must survive)", got, want)
	}
	if got, want := effectiveSnapshot(t, gotWS), effectiveSnapshot(t, mapOf(t, `{"security":{"blocked_tools":["curl"]}}`)); got != want {
		t.Errorf("record workspace map = %s, want %s", got, want)
	}
}

// TestFoldWithAWrongTokenLeavesTheRecordAlone: a token that does not match the record's trusts
// nothing, so the record keeps its value and the apply folds only the drift baseline, as for a jail
// with no record.
func TestFoldWithAWrongTokenLeavesTheRecordAlone(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	const cname = "jail-wrongtok"
	if _, err := config.WriteWorkspaceBootBaseline(ws, "podman-self", mapOf(t, `{"agents_md_extra":"old"}`)); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteEffectiveConfigRecord(cname, "tok-real", mapOf(t, `{"agents_md_extra":"old"}`), mapOf(t, `{"agents_md_extra":"old"}`)); err != nil {
		t.Fatal(err)
	}
	current := mapOf(t, `{"agents_md_extra":"new"}`)
	o := &Options{Workspace: ws}
	folded := o.foldApplied(&applyRun{rt: "podman", cname: cname, mode: applyMode{running: true}, current: current, cfg: current,
		envLines: []string{config.EffectiveConfigTokenEnv + "=tok-wrong"}},
		[]applyChange{{kind: changeKey, key: "agents_md_extra", outcome: outcomeAppliedNow}})
	if len(folded) != 1 {
		t.Fatalf("folded %d keys, want 1: the baseline still folds for a jail without a trusted record", len(folded))
	}
	gotWS, _, ok := config.ReadEffectiveConfigRecord(cname, "tok-real")
	if !ok {
		t.Fatal("the real token must still read the record")
	}
	if got, want := effectiveSnapshot(t, gotWS), effectiveSnapshot(t, mapOf(t, `{"agents_md_extra":"old"}`)); got != want {
		t.Errorf("record workspace map = %s, want it untouched at %s", got, want)
	}
}

// TestFailedRecordWriteFoldsNeitherFile: when the record cannot be written, the path is folded in
// neither file, apply names the failure, and the drift baseline still differs from the workspace.
func TestFailedRecordWriteFoldsNeitherFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	const cname = "jail-writefail"
	const token = "tok-writefail"
	if _, err := config.WriteWorkspaceBootBaseline(ws, "podman-self", mapOf(t, `{"agents_md_extra":"old"}`)); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteEffectiveConfigRecord(cname, token, mapOf(t, `{"agents_md_extra":"old"}`), mapOf(t, `{"agents_md_extra":"old"}`)); err != nil {
		t.Fatal(err)
	}
	restore := config.FailEffectiveConfigWritesForTest(errors.New("disk full"))
	defer restore()
	var buf bytes.Buffer
	current := mapOf(t, `{"agents_md_extra":"new"}`)
	o := &Options{Workspace: ws, Stderr: &buf, Stdout: &buf}
	folded := o.foldApplied(&applyRun{rt: "podman", cname: cname, mode: applyMode{running: true}, current: current, cfg: current,
		envLines: []string{config.EffectiveConfigTokenEnv + "=" + token}},
		[]applyChange{{kind: changeKey, key: "agents_md_extra", outcome: outcomeAppliedNow}})
	if len(folded) != 0 {
		t.Errorf("folded %d keys after a failed record write, want none", len(folded))
	}
	if !strings.Contains(buf.String(), "disk full") || !strings.Contains(buf.String(), "config apply") {
		t.Errorf("apply did not warn with the failure and the retry; output: %q", buf.String())
	}
	boot, _, err := config.ReadWorkspaceBootBaseline(ws, "podman-self")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := effectiveSnapshot(t, boot), effectiveSnapshot(t, mapOf(t, `{"agents_md_extra":"old"}`)); got != want {
		t.Errorf("config-boot.json = %s, want it unfolded at %s so drift still lists the path", got, want)
	}
	gotWS, _, ok := config.ReadEffectiveConfigRecord(cname, token)
	if !ok {
		t.Fatal("the record must still be readable")
	}
	if got, want := effectiveSnapshot(t, gotWS), effectiveSnapshot(t, mapOf(t, `{"agents_md_extra":"old"}`)); got != want {
		t.Errorf("record workspace map = %s, want it unfolded at %s", got, want)
	}
}

// TestFreshLaunchWritesTheRecordAndPassesItsToken pins the launch call sites (ZRL-D12). A launch needs
// a container runtime to run, so this walks runContainer's source, as TestFreshLaunchCallsTheConfigArtifactWriter
// does: the record is written into effectiveConfigToken, and the assembleInput literal hands that
// token on. Deleting either leaves the container without a record or token, and this fails.
func TestFreshLaunchWritesTheRecordAndPassesItsToken(t *testing.T) {
	fn := methodDecl(t, "run.go", "runContainer")
	var writes, handsOn bool
	ast.Inspect(fn, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			if len(x.Lhs) == 1 && len(x.Rhs) == 1 && effectiveTokenIdent(x.Lhs[0]) == "effectiveConfigToken" {
				if call, ok := x.Rhs[0].(*ast.CallExpr); ok {
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "writeEffectiveConfigRecord" {
						writes = true
					}
				}
			}
		case *ast.KeyValueExpr:
			if effectiveTokenIdent(x.Key) == "effectiveConfigToken" && effectiveTokenIdent(x.Value) == "effectiveConfigToken" {
				handsOn = true
			}
		}
		return true
	})
	if !writes {
		t.Error("runContainer no longer assigns effectiveConfigToken from writeEffectiveConfigRecord: a fresh launch writes no record and freezes no token")
	}
	if !handsOn {
		t.Error("runContainer's assembleInput no longer receives effectiveConfigToken: the container gets no YOLO_EFFECTIVE_CONFIG_TOKEN")
	}
}

func effectiveTokenIdent(e ast.Expr) string {
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// effectiveImportsJSON is a workspace config that adds one skill import: the change an apply's gate
// asks about when it is a skill_imports change.
const effectiveImportsEntry = `"skill_imports":{"acme":{"git":"https://example.test/acme/skills","ref":"main","path":"skills"}}`

// effectiveImportsJSON is effectiveImportsEntry as a whole workspace config.
const effectiveImportsJSON = "{" + effectiveImportsEntry + "}"

// importResolveProbe records what the import resolver saw: how many times it ran, whether its context
// carried the step deadline, and whether the jail's record already held skill_imports at that moment.
type importResolveProbe struct {
	calls           int
	withinBudget    bool
	recordHadImport bool
}

// swapImportResolver makes every import resolution fail as "no broker-authorized commit" and records
// what the resolver saw in p, so a test can name the failure and check the order.
func swapImportResolver(t *testing.T, cname, token string, p *importResolveProbe) {
	t.Helper()
	swapSeam(t, &resolveSkillImportForLaunch, func(ctx context.Context, _ *skillimports.Store, _ config.SkillImport,
		_ skillimports.Authority, _ time.Time) (skillimports.LaunchSelection, error) {
		p.calls++
		if d, ok := ctx.Deadline(); ok && time.Until(d) <= applyStepDeadline {
			p.withinBudget = true
		}
		if ws, _, ok := config.ReadEffectiveConfigRecord(cname, token); ok {
			_, p.recordHadImport = ws.Get("skill_imports")
		}
		return skillimports.LaunchSelection{Err: errors.New("no broker-authorized commit")}, errors.New("no broker-authorized commit")
	})
}

// TestConfigApplyResolvesAnApprovedImportBeforeItsFold drives the import through configApply, the
// command's call site: the approved skill_imports change resolves under the step deadline before the
// record folds it, and the import that cannot resolve is named and withheld without stopping the fold.
func TestConfigApplyResolvesAnApprovedImportBeforeItsFold(t *testing.T) {
	const token = "tok-imports"
	o, buf := applyFixture(t, `{}`, effectiveImportsJSON,
		applyJail{running: true, env: config.EffectiveConfigTokenEnv + "=" + token})
	cname := o.jailName()
	if err := config.WriteEffectiveConfigRecord(cname, token, mapOf(t, `{}`), mapOf(t, `{}`)); err != nil {
		t.Fatal(err)
	}
	var p importResolveProbe
	swapImportResolver(t, cname, token, &p)
	answer(o, "y")
	if rc := o.configApply(false); rc != 0 {
		t.Fatalf("rc = %d, want 0 (a withheld import does not stop the apply)\n%s", rc, buf.String())
	}
	if p.calls != 1 {
		t.Fatalf("the import resolved %d times, want once\n%s", p.calls, buf.String())
	}
	if !p.withinBudget {
		t.Error("the import resolution did not run under the apply's step deadline")
	}
	if p.recordHadImport {
		t.Error("the record already held skill_imports when the import resolved; resolution must come before the fold")
	}
	if !strings.Contains(buf.String(), "was withheld") {
		t.Errorf("the withheld import was not named:\n%s", buf.String())
	}
	ws, _, ok := config.ReadEffectiveConfigRecord(cname, token)
	if !ok {
		t.Fatal("the record must still be trusted after the fold")
	}
	if _, folded := ws.Get("skill_imports"); !folded {
		t.Error("the record does not hold the applied skill_imports change: a withheld import stopped the fold")
	}
	if _, drifted, ok, err := config.WorkspaceConfigDrift(o.Workspace, "podman-self"); err != nil || !ok || drifted {
		t.Errorf("after the apply drift must list nothing: drifted=%v ok=%v err=%v", drifted, ok, err)
	}
}

// TestAttachResolvesAnImportItsOwnGateApproved drives the attach through applyAtAttach: an attach whose
// own gate approved a skill_imports change resolves it, as a config apply does.
func TestAttachResolvesAnImportItsOwnGateApproved(t *testing.T) {
	const token = "tok-attach-import"
	o, buf := applyFixture(t, `{}`, effectiveImportsJSON, applyJail{running: true})
	cname := o.jailName()
	var p importResolveProbe
	swapImportResolver(t, cname, token, &p)
	answer(o, "y")
	merged, ok := o.loadAndValidateConfig()
	if !ok {
		t.Fatal(buf.String())
	}
	o.applyAtAttach(cname, "podman", merged, []string{config.EffectiveConfigTokenEnv + "=" + token})
	if p.calls != 1 {
		t.Fatalf("an attach that approved a skill_imports change resolved %d imports, want 1\n%s", p.calls, buf.String())
	}
	if !strings.Contains(buf.String(), "was withheld") {
		t.Errorf("the withheld import was not named:\n%s", buf.String())
	}
}

// TestAttachNeverResolvesAnImportItsGateDidNotApprove keeps the attach rule: an attach whose gate
// approved no skill_imports change never refreshes imports, even when an import is configured.
func TestAttachNeverResolvesAnImportItsGateDidNotApprove(t *testing.T) {
	const token = "tok-attach-none"
	o, buf := applyFixture(t, `{"agents_md_extra":"one",`+effectiveImportsEntry+`}`,
		`{"agents_md_extra":"two",`+effectiveImportsEntry+`}`, applyJail{running: true})
	cname := o.jailName()
	var p importResolveProbe
	swapImportResolver(t, cname, token, &p)
	answer(o, "y")
	merged, ok := o.loadAndValidateConfig()
	if !ok {
		t.Fatal(buf.String())
	}
	o.applyAtAttach(cname, "podman", merged, []string{config.EffectiveConfigTokenEnv + "=" + token})
	if p.calls != 0 {
		t.Errorf("an attach that approved no skill_imports change resolved %d imports, want none", p.calls)
	}
}

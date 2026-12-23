package macosuser

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

const (
	testSessionID  = "0123456789abcdef"
	testUserTmp    = "/private/var/folders/ab/xyz/T"
	testSessionTmp = testUserTmp + "/yolo-01234567"
	testAccountTmp = "/private/var/folders/zz/acct/T"
)

// sessionTmpPlan is a plan whose session env names an endpoint in a session's host-services dir,
// as the run pipeline's macos-user arm publishes one, built in the given mode.
func sessionTmpPlan(t *testing.T, mode Mode, env *jsonx.OrderedMap) RunPlan {
	t.Helper()
	return sessionTmpPlanWith(t, mode, env, nil)
}

// sessionTmpPlanWith is sessionTmpPlan with the session edited first.
func sessionTmpPlanWith(t *testing.T, mode Mode, env *jsonx.OrderedMap, edit func(*PlanSession)) RunPlan {
	t.Helper()
	if env == nil {
		env = jsonx.NewOrderedMap()
		env.Set("YOLO_SERVICE_CLAUDE_OAUTH_BROKER_ENDPOINT", testServicesDir+"/claude-oauth-broker.endpoint")
	}
	session := PlanSession{ID: testSessionID, Mode: mode}
	if mode == ModeSelf {
		session.HostHome, session.HostUser, session.DarwinUserTempDir = "/Users/you", "you", testUserTmp+"/"
	} else {
		session.DarwinUserTempDir = testAccountTmp + "/" // the account's own (MMP-D29)
	}
	if edit != nil {
		edit(&session)
	}
	return BuildRunPlanWithDaemons("/Users/you/code/alpha", jsonx.NewOrderedMap(), nil, []string{"claude"},
		"/usr/local/bin/yolo", "", HomeOverlay{}, HostContext{}, env, nil, nil,
		JailDaemons{}, FloorStage{}, session)
}

// MMP-D17: the run-as-you session gets a short TMPDIR of its own under the user's temp dir, and
// tmux's and zsh's own variables point into it. Removing any of the three env lines, the
// creation, or the removal fails this.
func TestSelfModeSessionHasItsOwnTmpdir(t *testing.T) {
	if got := SessionTmpDir(testUserTmp+"/", testSessionID); got != testSessionTmp {
		t.Fatalf("SessionTmpDir = %q, want %q", got, testSessionTmp)
	}
	plan := sessionTmpPlan(t, ModeSelf, nil)
	if plan.SessionTmpDir != testSessionTmp {
		t.Fatalf("plan.SessionTmpDir = %q, want %q", plan.SessionTmpDir, testSessionTmp)
	}
	for key, want := range map[string]string{"TMPDIR": testSessionTmp, "TMUX_TMPDIR": testSessionTmp,
		"TMPPREFIX": testSessionTmp + "/zsh", "OVERMIND_SOCKET": testSessionTmp + "/overmind.sock"} {
		if v, ok := sandboxEnvFileValue(plan.EnvFileContent, key); !ok || v != want {
			t.Errorf("the session env file sets %s=%q (present %v), want %q", key, v, ok, want)
		}
	}
	create := []string{mkdirBin, "-m", "0700", testSessionTmp}
	if !slices.ContainsFunc(plan.StageCommands, func(c []string) bool { return slices.Equal(c, create) }) {
		t.Errorf("no stage command makes the session's temp dir: %v", plan.StageCommands)
	}
	if !slices.ContainsFunc(plan.SessionTmpRemoveCommands, func(c []string) bool {
		return slices.Equal(c, []string{rmBin, "-rf", testSessionTmp})
	}) {
		t.Errorf("the session's temp dir is not removed when it ends: %v", plan.SessionTmpRemoveCommands)
	}
	// The profile treats it as the launch's own TMPDIR: read-write, and a unix-socket root.
	for _, want := range []string{`(allow file-read* file-write* (subpath "` + testSessionTmp + `"))`,
		`(local unix-socket (subpath "` + testSessionTmp + `"))`, `(remote unix-socket (subpath "` + testSessionTmp + `"))`} {
		if !strings.Contains(plan.Seatbelt, want) {
			t.Errorf("the self-mode profile lacks %s", want)
		}
	}
	if problems := PlanInvariants(plan); len(problems) != 0 {
		t.Errorf("problems:\n  %s", strings.Join(problems, "\n  "))
	}
	// A unix socket's path is capped at 104 bytes; tmux's under this dir must fit.
	if n := len(testSessionTmp + "/tmux-501/default"); n >= 104 {
		t.Errorf("tmux's socket path under the session TMPDIR is %d bytes", n)
	}
}

// A TMPDIR an env layer of the user's set is kept, and tmux and zsh follow it.
func TestSelfModeSessionTmpdirKeepsAComposedTmpdir(t *testing.T) {
	env := jsonx.NewOrderedMap()
	env.Set("TMPDIR", "/Users/you/code/alpha/.tmp/")
	plan := sessionTmpPlan(t, ModeSelf, env)
	for key, want := range map[string]string{"TMPDIR": "/Users/you/code/alpha/.tmp",
		"TMUX_TMPDIR": "/Users/you/code/alpha/.tmp", "TMPPREFIX": "/Users/you/code/alpha/.tmp/zsh"} {
		if v, _ := sandboxEnvFileValue(plan.EnvFileContent, key); v != want {
			t.Errorf("%s = %q, want %q", key, v, want)
		}
	}
}

// MMP-D15: the self-mode profile grants the session's host-services dir that an endpoint
// variable names, by exact path; a sibling session's dir is not named. Deleting the derivation
// (sessionServicesDirs) or its call fails this.
func TestSelfModeProfileGrantsTheSessionServicesDir(t *testing.T) {
	plan := sessionTmpPlan(t, ModeSelf, nil)
	at := strings.Index(plan.Seatbelt, "#seatbelt-test-id:"+ServicesDirReadAllowID+"#")
	if at < 0 || !strings.Contains(plan.Seatbelt[at:], `(subpath "`+testServicesDir+`")`) {
		t.Fatalf("the self-mode profile does not grant the session's services dir %s", testServicesDir)
	}
	if strings.Contains(plan.Seatbelt, "yolo-host-services-1a2b3c4d-other") {
		t.Error("a sibling session's dir is granted")
	}
	// Only session dirs: an endpoint elsewhere, or a container jail's dir, grants nothing.
	env := jsonx.NewOrderedMap()
	env.Set("YOLO_SERVICE_A_ENDPOINT", "/private/tmp/yolo-host-services-1a2b3c4d/a.endpoint")
	env.Set("YOLO_SERVICE_B_ENDPOINT", "/Users/you/b.endpoint")
	env.Set("NOT_AN_ENDPOINT", testServicesDir+"/c.endpoint")
	if dirs := sessionServicesDirs(env); len(dirs) != 0 {
		t.Errorf("sessionServicesDirs granted non-session dirs: %v", dirs)
	}
	env.Set("YOLO_SERVICE_D_ENDPOINT", testServicesDir+"/d.endpoint")
	env.Set("YOLO_SERVICE_E_ENDPOINT", testServicesDir+"/e.endpoint")
	if dirs := sessionServicesDirs(env); !slices.Equal(dirs, []string{testServicesDir}) {
		t.Errorf("sessionServicesDirs = %v, want one %s", dirs, testServicesDir)
	}
}

// THE LAUNCH MAKES AND REMOVES IT: a self-mode launch runs the creation before the agent and the
// removal after it. Deleting the stage step in BuildRunPlanWithDaemons or the teardown's remove in
// RunMacosUser fails this.
func TestASelfModeLaunchMakesAndRemovesItsTmpdir(t *testing.T) {
	var runs []string
	// The fixture runs the stage commands for real. Resolved where it is minted: the launch resolves
	// the per-user temp dir, and macOS's t.TempDir() is under the /var -> /private/var symlink.
	userTmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, _, out, _ := runPackTreeLaunch(t, 0, nil, func(d *Deps, o *Options) {
		o.Mode, o.HostHome, o.HostUser = ModeSelf, "/Users/you", "you"
		d.SandboxUserExists = func() bool { return false }
		d.RunAsGrant = func() bool { return false }
		d.DarwinUserTempDir = func() string { return userTmp + "/" }
		inner, agent := d.Run, d.RunWithProxy
		d.Run = func(argv []string) int {
			runs = append(runs, strings.Join(argv, " "))
			if inner != nil {
				return inner(argv)
			}
			return 0
		}
		d.RunWithProxy = func(argv []string) int {
			runs = append(runs, "AGENT")
			return agent(argv)
		}
	})
	wantTmp := physicalVarPath(userTmp)
	mk, ag, rm := -1, -1, -1
	for i, r := range runs {
		switch {
		case strings.HasPrefix(r, mkdirBin+" -m 0700 "+wantTmp+"/yolo-"):
			mk = i
		case r == "AGENT":
			ag = i
		case strings.HasPrefix(r, rmBin+" -rf "+wantTmp+"/yolo-"):
			rm = i
		}
	}
	if mk < 0 || ag < 0 || rm < 0 || mk > ag || ag > rm {
		t.Errorf("want mkdir (%d) before the agent (%d) before rm -rf (%d):\n  %s\n%s",
			mk, ag, rm, strings.Join(runs, "\n  "), out.String())
	}
}

// OQ-MM8 (MMP-D18): a run-as-you launch whose user set the hatch says the shared /tmp is open,
// and one without it says nothing. Read through a real launch, so deleting Options.SharedTmp's
// handoff to the plan, or the disclosure call, fails this.
func TestASelfModeLaunchDisclosesTheSharedTmpHatch(t *testing.T) {
	for _, hatch := range []bool{true, false} {
		userTmp, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		_, _, out, _ := runPackTreeLaunch(t, 0, nil, func(d *Deps, o *Options) {
			o.Mode, o.HostHome, o.HostUser, o.SharedTmp = ModeSelf, "/Users/you", "you", hatch
			d.SandboxUserExists = func() bool { return false }
			d.RunAsGrant = func() bool { return false }
			d.DarwinUserTempDir = func() string { return userTmp + "/" }
		})
		if got := strings.Contains(out.String(), "tmp: the shared /tmp is open"); got != hatch {
			t.Errorf("hatch %v: disclosure printed %v:\n%s", hatch, got, out.String())
		}
	}
}

// OQ-MM8 (MMP-D18), and MMP-D29 for the account mode: a plan in EITHER mode closes the shared
// /tmp, and the user's hatch (PlanSession.SharedTmp) opens it and is disclosed (MMP-D36).
// Removing the hatch in denyDefaultProfileParams, its disclosure, or putting TmpShared back for
// the account mode fails this.
func TestThePlanClosesTheSharedTmpUnlessTheHatchIsSet(t *testing.T) {
	for _, mode := range []Mode{ModeSelf, ModeAccount} {
		closed := sessionTmpPlan(t, mode, nil)
		if strings.Contains(closed.Seatbelt, SharedTmpAllowID) || closed.SharedTmp || sharedTmpDisclosure(closed) != "" {
			t.Errorf("%s: a plan with no hatch opens or discloses the shared /tmp", mode)
		}
		if !strings.Contains(closed.Seatbelt, "#seatbelt-test-id:"+UserTmpAllowID+"#") {
			t.Errorf("%s: the plan lost the running user's DARWIN_USER_TEMP_DIR grant", mode)
		}
		open := sessionTmpPlanWith(t, mode, nil, func(s *PlanSession) { s.SharedTmp = true })
		if !strings.Contains(open.Seatbelt, "#seatbelt-test-id:"+SharedTmpAllowID+"#") || !open.SharedTmp {
			t.Errorf("%s: the hatch did not open the shared /tmp in the profile", mode)
		}
		if !strings.Contains(open.Seatbelt, "#seatbelt-test-id:"+UserTmpAllowID+"#") {
			t.Errorf("%s: the hatch dropped the running user's DARWIN_USER_TEMP_DIR grant", mode)
		}
		if line := sharedTmpDisclosure(open); !strings.Contains(line, "macos_user_shared_tmp") {
			t.Errorf("%s: the hatch is not disclosed: %q", mode, line)
		}
	}
}

// The account mode's temp dirs (MMP-D29, MMP-D30, MMP-D36): no session TMPDIR (MMP-D17 stays
// self-only), the shared /tmp CLOSED in the deny-default profile it runs under (MMP-D25), and the
// account's own DARWIN_USER_TEMP_DIR granted, the profile's RunAsUser the account; tmux and zsh,
// which ignore TMPDIR and default to the closed /tmp, follow TMPDIR. Like every deny-default
// profile it carries the services grant, since its jail daemons' endpoints are under that dir.
func TestAccountModeClosesTheSharedTmpAndKeepsItsOwnTempDir(t *testing.T) {
	plan := sessionTmpPlan(t, ModeAccount, nil)
	if plan.SessionTmpDir != "" || len(plan.SessionTmpRemoveCommands) != 0 {
		t.Errorf("the account mode got a session TMPDIR: %q %v", plan.SessionTmpDir, plan.SessionTmpRemoveCommands)
	}
	// MMP-D30: TMPDIR names the account's own temp dir, the one the profile grants (the Mac run
	// of 2026-11-03 found it empty).
	if got, ok := sandboxEnvFileValue(plan.EnvFileContent, "TMPDIR"); !ok || got != testAccountTmp {
		t.Errorf("the account mode's TMPDIR = %q (set %v), want the account's own %q", got, ok, testAccountTmp)
	}
	// MMP-D36: tmux and zsh follow it, since their own default is the /tmp now closed. No
	// OVERMIND_SOCKET: the account's temp dir is every account-mode workspace's, and overmind's
	// own default is in the workspace.
	for key, want := range map[string]string{"TMUX_TMPDIR": testAccountTmp, "TMPPREFIX": testAccountTmp + "/zsh"} {
		if got, ok := sandboxEnvFileValue(plan.EnvFileContent, key); !ok || got != want {
			t.Errorf("the account mode's env file sets %s=%q (set %v), want %q", key, got, ok, want)
		}
	}
	if _, ok := sandboxEnvFileValue(plan.EnvFileContent, "OVERMIND_SOCKET"); ok {
		t.Error("the account mode's env file sets OVERMIND_SOCKET")
	}
	composed := jsonx.NewOrderedMap()
	composed.Set("TMPDIR", "/Users/Shared/mytmp")
	if got, _ := sandboxEnvFileValue(sessionTmpPlan(t, ModeAccount, composed).EnvFileContent, "TMPDIR"); got != "/Users/Shared/mytmp" {
		t.Errorf("a composed TMPDIR was replaced in the account mode: %q", got)
	}
	unknown := sessionTmpPlanWith(t, ModeAccount, nil, func(s *PlanSession) { s.DarwinUserTempDir = "" })
	for _, key := range []string{"TMPDIR", "TMUX_TMPDIR", "TMPPREFIX"} {
		if _, ok := sandboxEnvFileValue(unknown.EnvFileContent, key); ok {
			t.Errorf("the account mode set %s from a temp dir it could not resolve", key)
		}
	}
	if strings.Contains(plan.Seatbelt, "#seatbelt-test-id:"+SharedTmpAllowID+"#") {
		t.Error("the account mode's profile opens the shared /tmp with no hatch (MMP-D29)")
	}
	if !strings.Contains(plan.Seatbelt, "#seatbelt-test-id:"+UserTmpAllowID+"#") ||
		!strings.Contains(plan.Seatbelt, sbplStr(testAccountTmp)) {
		t.Error("the account mode's profile does not grant the account's DARWIN_USER_TEMP_DIR")
	}
	if strings.Contains(plan.Seatbelt, testUserTmp) {
		t.Error("the account mode's profile grants a temp dir that is not the account's")
	}
	if !strings.Contains(plan.Seatbelt, ServicesDirReadAllowID) {
		t.Error("the account mode's profile lacks the services grant")
	}
	if plan.SharedTmp {
		t.Error("the account mode reports the hatch it was not given")
	}
}

// MMP-D29: the account mode's temp dir is the ACCOUNT's, asked through the sudo rule
// (AccountUserTempDirArgv) and resolved to its physical /private/var spelling; the run-as-you
// mode's is yours. Through buildPlan, so it fails if the orchestrator stops asking the account or
// stops handing the answer to the profile.
func TestTheAccountModeGrantsTheAccountsOwnTempDir(t *testing.T) {
	argv := AccountUserTempDirArgv()
	if problems := RunAsArgvProblems("account temp dir", argv); len(problems) > 0 {
		t.Errorf("the account temp-dir probe does not cross through the rule: %v", problems)
	}
	if argv[0] != "/usr/bin/sudo" || !containsArg(argv, "--user="+SandboxUser) ||
		!slices.Equal(argv[len(argv)-2:], []string{"/usr/bin/getconf", "DARWIN_USER_TEMP_DIR"}) {
		t.Errorf("the account temp-dir probe is not `getconf DARWIN_USER_TEMP_DIR` as %s: %v", SandboxUser, argv)
	}

	d := mockDeps(nil)
	d.DarwinUserTempDir = func() string { return "/private/var/folders/me/mine/T/" }
	d.AccountUserTempDir = func() string { return "/var/folders/zz/acct/T/\n" }
	if got := d.darwinUserTempDir(ModeAccount); got != testAccountTmp {
		t.Errorf("the account mode's temp dir = %q, want the account's physical %q", got, testAccountTmp)
	}
	if got := d.darwinUserTempDir(ModeSelf); got != "/private/var/folders/me/mine/T" {
		t.Errorf("the run-as-you mode's temp dir = %q, want yours", got)
	}
	d.AccountUserTempDir = nil
	if got := d.darwinUserTempDir(ModeAccount); got != "" {
		t.Errorf("with no account probe the account mode's temp dir = %q, want none", got)
	}

	d = mockDeps(nil)
	d.AccountUserTempDir = func() string { return testAccountTmp + "/" }
	plan := buildPlan(d, newOpts("/Users/Shared/proj"), nil)
	if !strings.Contains(profileBlock(plan.Seatbelt, UserTmpAllowID), sbplStr(testAccountTmp)) {
		t.Errorf("the account-mode launch's profile does not grant the account's temp dir %s:\n%s",
			testAccountTmp, profileBlock(plan.Seatbelt, UserTmpAllowID))
	}
	// MMP-D29: the account-mode launch closes the shared /tmp, and the user's hatch, handed in
	// through Options.SharedTmp as cli hands it, opens it (MMP-D36).
	if strings.Contains(plan.Seatbelt, "#seatbelt-test-id:"+SharedTmpAllowID+"#") || plan.SharedTmp {
		t.Error("the account-mode launch's profile opens the shared /tmp with no hatch (MMP-D29)")
	}
	hatch := newOpts("/Users/Shared/proj")
	hatch.SharedTmp = true
	if opened := buildPlan(d, hatch, nil); !strings.Contains(opened.Seatbelt, "#seatbelt-test-id:"+SharedTmpAllowID+"#") ||
		!opened.SharedTmp {
		t.Error("the hatch did not reach the account-mode launch's profile (MMP-D36)")
	}
}

// MMP-D21: the bootstrap is told the sandbox's TMPDIR, since its env is `env -i`'s closed list
// and the profile it runs under closes the shared /tmp: the session's in self mode, the account's
// own temp dir in the account mode (MMP-D36), none when the account's could not be resolved.
func TestTheBootstrapGetsTheSandboxTmpdir(t *testing.T) {
	if plan := sessionTmpPlan(t, ModeSelf, nil); !containsArg(plan.BootstrapArgv, "TMPDIR="+testSessionTmp) {
		t.Errorf("the self-mode bootstrap is not given TMPDIR=%s: %v", testSessionTmp, plan.BootstrapArgv)
	}
	if plan := sessionTmpPlan(t, ModeAccount, nil); !containsArg(plan.BootstrapArgv, "TMPDIR="+testAccountTmp) {
		t.Errorf("the account-mode bootstrap is not given TMPDIR=%s: %v", testAccountTmp, plan.BootstrapArgv)
	}
	unknown := sessionTmpPlanWith(t, ModeAccount, nil, func(s *PlanSession) { s.DarwinUserTempDir = "" })
	if slices.ContainsFunc(unknown.BootstrapArgv, func(w string) bool { return strings.HasPrefix(w, "TMPDIR=") }) {
		t.Error("the account-mode bootstrap was given a TMPDIR it could not resolve")
	}
}

// MMP-D20: a TMPDIR the user's env composes outside every root the profile grants
// refuses the launch, naming the fix; one inside a root, or under /tmp with the hatch, does not.
// Deleting the refusal from PlanInvariants fails this.
func TestThePlanRefusesAComposedTmpdirTheProfileDoesNotGrant(t *testing.T) {
	plan := func(tmpdir string, hatch bool) RunPlan {
		env := jsonx.NewOrderedMap()
		env.Set("TMPDIR", tmpdir)
		return sessionTmpPlanWith(t, ModeSelf, env, func(s *PlanSession) { s.SharedTmp = hatch })
	}
	refused := func(p RunPlan) string {
		for _, msg := range PlanInvariants(p) {
			if strings.Contains(msg, "TMPDIR=") {
				return msg
			}
		}
		return ""
	}
	for _, tc := range []struct {
		tmpdir string
		hatch  bool
		want   string // a fragment of the refusal, or "" for none
	}{
		{"/Users/you/code/alpha/.tmp", false, ""},
		{testUserTmp + "/mine", false, ""},
		{"/var/folders/ab/xyz/T/mine", false, ""},
		{"/tmp/mine", true, ""},
		{"/Users/you/tmp", false, "Remove the TMPDIR override"},
		{"/tmp/mine", false, "`yolo config set macos_user_shared_tmp true --user`"},
		{"relative/tmp", false, "Remove the TMPDIR override"},
	} {
		got := refused(plan(tc.tmpdir, tc.hatch))
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("TMPDIR=%s hatch %v: refusal %q, want one containing %q", tc.tmpdir, tc.hatch, got, tc.want)
		}
	}
	// The account mode checks the same way against its own roots (MMP-D36): its profile closes
	// the shared /tmp too (MMP-D29), so a composed TMPDIR there would fail every temp file.
	accountPlan := func(tmpdir string, hatch bool) RunPlan {
		env := jsonx.NewOrderedMap()
		env.Set("TMPDIR", tmpdir)
		return sessionTmpPlanWith(t, ModeAccount, env, func(s *PlanSession) { s.SharedTmp = hatch })
	}
	for _, tc := range []struct {
		tmpdir string
		hatch  bool
		want   string
	}{
		{"/Users/you/code/alpha/.tmp", false, ""},
		{testAccountTmp + "/mine", false, ""},
		{"/tmp/mine", true, ""},
		{"/Users/you/tmp", false, "Remove the TMPDIR override"},
		{testUserTmp + "/mine", false, "Remove the TMPDIR override"},
		{"/tmp/mine", false, "`yolo config set macos_user_shared_tmp true --user`"},
	} {
		got := refused(accountPlan(tc.tmpdir, tc.hatch))
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("account mode TMPDIR=%s hatch %v: refusal %q, want one containing %q", tc.tmpdir, tc.hatch, got, tc.want)
		}
	}
}

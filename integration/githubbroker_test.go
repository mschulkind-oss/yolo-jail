package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

// THE GITHUB BROKER, END TO END (docs/design/boundary-broker.md §11 step 1, §12).
//
// A real jail selecting the `github` pack, whose user config grants read access to every
// workspace (docs/design/boundary-broker.md BB-D105), runs a
// bare `gh` — which the pack's `intercept` contribution routes to `yolo gh` — and the host
// broker runs the host's `gh`. Nothing reaches GitHub: the host's `gh` here is a FAKE on
// the launcher's PATH, which the per-jail daemon inherits, and which prints the argv it was
// handed and records it in a log the test reads back.
//
// What the chain proves, link by link: the launch read the workspace's remotes and the
// approval record's scope part held them (a `yolo check --accept-config-changes` recorded
// it, so the launch itself passes no flag); the spawn handed the daemon that launch's scope
// file; the jail's `gh` reached the broker; a read ran the host gh with the canonical argv;
// a refused command and an out-of-scope one never reached the host gh; and every call is one
// `yolo audit` line. Production write approval is exercised through the real service front and
// host CLI in internal/cli/ghbrokerapproval_test.go, using fake host executables.
//
// > [!WARNING]
// > Under podman-in-podman the CLI forces `--net=host`, the one mode in which a
// > loopback-forwarding bug cannot reproduce (reachability_test.go's header). A green nested
// > run proves the chain is WIRED; only a real jail on a rootless host, or CI, proves the hop.
//
// podman here: Apple Container is inert for every loopback-tls loophole, and macos-user has a
// case of its own on a Mac, TestMacosUserGitHubBrokerRunsAReadAgainstTheHostGH
// (macosusergithubbroker_test.go), with no green run recorded yet. Both run the one script and
// the one checker below (githubBrokerReadScript, assertGitHubBrokerRead).

const fakeGHToken = "gho_yoloIntegrationFakeToken0123456789"

// githubReadGrant is the user config's read grant for every workspace (BB-D107).
const githubReadGrant = `{"kind": "read", "repo": "*"}`

// githubBrokerFixture is one prepared workspace: a git checkout whose origin is on
// github.com, a user config selecting the pack and granting read access to every workspace, a
// private state dir, and a fake host `gh` first on the launcher's PATH.
type githubBrokerFixture struct {
	dir     string
	opts    []runOption
	argvLog string
	// env is opts' launcher environment as KEY=VALUE pairs, for startYoloBackground.
	env []string
}

func newGitHubBrokerFixture(t *testing.T) githubBrokerFixture {
	t.Helper()
	requireJail(t)
	if rt := detectRuntime(); rt != "podman" {
		t.Skipf("the github-broker chain needs podman, and this runtime is %q", rt)
	}
	dir := writeProject(t, `{}`)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ()))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("remote", "add", "origin", "https://github.com/yolo-it/app.git")
	// The pack and the read grant in the user config: selecting the pack starts the broker and
	// grants nothing, and the read grant joins at the scope approval (BB-D104, BB-D107).
	packHome(t, `{"packs": ["github"], "brokered": {"github": {"grants": [`+githubReadGrant+`]}}}`)
	macArchivePrivateState(t)

	bin := t.TempDir()
	argvLog := writeFakeHostGH(t, bin)
	env := []string{
		"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"YOLO_NO_AUTO_IMAGE_REAP=1",
	}
	return githubBrokerFixture{dir: dir, argvLog: argvLog, env: env, opts: []runOption{withEnv(env...)}}
}

// writeFakeHostGH writes the stand-in for the host's gh into bin, which the caller puts first on
// the launcher's PATH, and returns the log it appends every argv it was handed to. Nothing it
// does reaches GitHub.
//
// It answers the version the classifier was measured against, a token for the broker's one
// start-up read (redaction), and an echo of every other argv with its cwd and the two gh
// variables. `leak` prints the token, to prove the redaction backstop end to end. The broker's
// own `auth status --hostname github.com --active --json hosts` gets gh's JSON for a login whose
// token source is a host path and whose scopes are the host's (BB-D65).
func writeFakeHostGH(t *testing.T, bin string) string {
	t.Helper()
	argvLog := filepath.Join(bin, "argv.log")
	script := "#!/bin/sh\n" +
		"echo \"$*\" >> '" + argvLog + "'\n" +
		"case \"$1\" in\n" +
		"  --version) echo 'gh version 2.101.0 (yolo integration fake)'; exit 0 ;;\n" +
		"  auth) if [ \"$2\" = token ]; then echo '" + fakeGHToken + "'; exit 0; fi ;;\n" +
		"esac\n" +
		"case \"$*\" in\n" +
		"  'auth status --hostname github.com --active --json hosts') echo '{\"hosts\":{\"github.com\":[{\"state\":\"success\",\"active\":true,\"host\":\"github.com\",\"login\":\"yolo-it-user\",\"tokenSource\":\"" + bin + "/hosts.yml\",\"scopes\":\"gist, read:org, repo\",\"gitProtocol\":\"https\"}]}}'; exit 0 ;;\n" +
		"  *leak*) echo \"fake gh ran: $* " + fakeGHToken + "\"; exit 0 ;;\n" +
		"esac\n" +
		"echo \"fake gh ran: $*\"\n" +
		"echo \"cwd=$(pwd) GH_HOST=$GH_HOST GH_TOKEN=${GH_TOKEN:-unset}\"\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return argvLog
}

// recordScope approves the workspace's current remotes from the host, as a human would with
// `yolo check --accept-config-changes`, and fails unless the check says it recorded want.
//
// THE RECORDING IS ASSERTED FIRST, AND ON ITS OWN. The check's exit code covers every section,
// and one of them grades every running jail on the machine; when that section failed on
// another run's jail, the test used to report "did not record" beside the very line saying it
// had. A [FAIL] naming another container is set aside here as TestYoloCheckValidConfig sets it
// aside (foreignJailFails); any other failure still fails the test, with its own message.
func (fx githubBrokerFixture) recordScope(t *testing.T, want string) {
	t.Helper()
	r := runCommand(t, fx.dir, []string{"check", "--no-build", config.AcceptConfigChangesFlag},
		append(fx.opts, withHostSemantics())...)
	if line := "github-broker repository scope recorded: " + want; !strings.Contains(r.combined(), line) {
		t.Fatalf("yolo check --accept-config-changes did not record %q:\nrc %d\n%s", line, r.rc, r.combined())
	}
	if r.rc != 0 {
		own, foreign := foreignJailFails(r.stdout, jailName(fx.dir))
		if r.rc != 1 || len(own) > 0 || len(foreign) == 0 {
			t.Fatalf("yolo check --accept-config-changes recorded the scope and then exited %d:\n%s",
				r.rc, r.combined())
		}
		t.Logf("`yolo check` recorded the scope and exited 1 on %d [FAIL] row(s), every one about "+
			"ANOTHER jail on this machine:\n%s", len(foreign), strings.Join(foreign, "\n"))
	}
}

// withForeignJail puts a fake `podman` first on the fixture's launcher PATH that reports one
// more running yolo jail than the runtime does, and returns the fixture using it, that jail's
// name and its workspace. No second container is started.
//
// The jail it adds is what another workspace's running jail looks like from the host when that
// workspace's config selected no github-broker: its host-services directory exists, because
// every container launch makes one, and holds no github-broker endpoint. Every other podman
// call passes through to the real one; a call naming the added jail answers only the
// workspace lookup `yolo check` makes and fails the rest, as a runtime would for a container
// it does not have.
func (fx githubBrokerFixture) withForeignJail(t *testing.T) (githubBrokerFixture, string, string) {
	t.Helper()
	realPodman, err := exec.LookPath("podman")
	if err != nil {
		t.Fatalf("finding the real podman: %v", err)
	}
	// Named from this test's workspace, so an overlapping run adds a jail of its own rather
	// than sharing (and removing) this one's directory.
	sum := sha256.Sum256([]byte(fx.dir))
	foreign := "yolo-foreign-" + hex.EncodeToString(sum[:4])
	otherWorkspace := t.TempDir()

	// The check runs in a child `yolo`, whose host-singleton directory is the default one.
	svcDir := paths.HostServicesDir(foreign, goruntime.GOOS == "darwin")
	if err := os.MkdirAll(svcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(svcDir) })

	bin := t.TempDir()
	script := "#!/bin/sh\n" +
		"real=" + shquote.Quote(realPodman) + "\n" +
		"foreign=" + shquote.Quote(foreign) + "\n" +
		"if [ \"$1\" = ps ]; then\n" +
		"  case \"$*\" in\n" +
		"    *'name=^yolo-'*)\n" +
		"      \"$real\" \"$@\" || exit $?\n" +
		"      case \"$*\" in\n" +
		"        *RunningFor*) printf '%s\\t%s\\n' \"$foreign\" 'About a minute ago' ;;\n" +
		"        *) printf '%s\\n' \"$foreign\" ;;\n" +
		"      esac\n" +
		"      exit 0 ;;\n" +
		"  esac\n" +
		"fi\n" +
		"for a in \"$@\"; do\n" +
		"  [ \"$a\" = \"$foreign\" ] || continue\n" +
		"  case \"$*\" in\n" +
		"    inspect*Config.Env*) printf 'YOLO_HOST_DIR=%s\\n' " + shquote.Quote(otherWorkspace) + "; exit 0 ;;\n" +
		"  esac\n" +
		"  echo \"Error: no container with name or ID \\\"$foreign\\\" found\" >&2\n" +
		"  exit 125\n" +
		"done\n" +
		"exec \"$real\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	var env []string
	for _, kv := range fx.env {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			kv = "PATH=" + bin + string(os.PathListSeparator) + p
		}
		env = append(env, kv)
	}
	fx.env, fx.opts = env, []runOption{withEnv(env...)}
	return fx, foreign, otherWorkspace
}

// addRemote adds a remote to the fixture's checkout.
func (fx githubBrokerFixture) addRemote(t *testing.T, name, url string) {
	t.Helper()
	cmd := exec.Command("git", "remote", "add", name, url)
	cmd.Dir = fx.dir
	cmd.Env = testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ()))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("adding remote %s: %v\n%s", name, err, out)
	}
}

// scopeFiles counts the launches' scope files on the host.
func scopeFiles(t *testing.T) int {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Join(paths.GlobalStorageUnder(os.Getenv("HOME")), "broker", "github", "scope"))
	n := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			n++
		}
	}
	return n
}

// brokerDaemonLog is the host daemon's log, for a failure message.
func brokerDaemonLog(t *testing.T) string {
	t.Helper()
	p := filepath.Join(paths.GlobalStorageUnder(os.Getenv("HOME")), "logs", "host-service-github-broker.log")
	b, err := os.ReadFile(p)
	if err != nil {
		return "\n(no host daemon log at " + p + ": " + err.Error() + ")"
	}
	return "\n--- " + p + " ---\n" + string(b)
}

// ghScript runs each gh command in the jail and prints its exit code after a marker, so one
// launch measures them all.
func ghScript(cmds ...string) string {
	var b strings.Builder
	for i, c := range cmds {
		b.WriteString(c + "; echo \"RC" + string(rune('A'+i)) + "=$?\"\n")
	}
	return b.String()
}

func TestGitHubBrokerRunsAReadAgainstTheHostGH(t *testing.T) {
	fx := newGitHubBrokerFixture(t)

	// The HOST check records the scope part, where a launch here would start the broker
	// (BB-D30) — so the launch below passes no --accept-config-changes and still starts.
	fx.recordScope(t, "yolo-it/app")

	r := runCommand(t, fx.dir, []string{"run", "--", "bash", "-lc", githubBrokerReadScript()}, fx.opts...)
	// The fixture's state dir is private (macArchivePrivateState), so every audit line and
	// scope file it holds is this test's: no workspace filter.
	assertGitHubBrokerRead(t, r, fx.dir, fx.argvLog, "")
}

// githubBrokerReadScript is the jail half of the read test, one launch measuring every case:
// each gh command's exit code lands after an RC<letter>= marker (ghScript).
// assertGitHubBrokerRead reads its output, on podman and on macos-user.
func githubBrokerReadScript() string {
	return ghScript(
		"gh pr view 32",                          // A: a read, repository from origin
		"gh pr list -R yolo-it/app --state all",  // B: a read, explicit -R
		"gh auth token",                          // C: refused
		"gh pr view 1 -R other/private",          // D: out of scope
		"gh api repos/yolo-it/app/leak",          // E: a read whose output carries the token
		"type gh",                                // F: gh resolves to the intercept
		"gh pr view 32 --json title --jq .title", // G: a filter runs on the host (BB-D64)
		"gh auth status",                         // H: the broker answers it (BB-D65)
		`head -4 "$(command -v gh)"`,             // I: the shim says it is a forwarder (BB-D67)
	)
}

// gh accepts flags around positional targets. Check the exact dispatched command and
// argument multiset without making flag placement part of the broker contract.
func fakeGHDispatched(out, command string) bool {
	want := strings.Fields(command)
	for _, line := range strings.Split(out, "\n") {
		args, ok := strings.CutPrefix(line, "fake gh ran: ")
		if !ok {
			continue
		}
		got := strings.Fields(args)
		if len(got) != len(want) || len(got) < 2 || got[0] != want[0] || got[1] != want[1] {
			continue
		}
		counts := map[string]int{}
		for _, arg := range want[2:] {
			counts[arg]++
		}
		for _, arg := range got[2:] {
			counts[arg]--
		}
		matched := true
		for _, count := range counts {
			if count != 0 {
				matched = false
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func TestFakeGHDispatchedChecksExactCommandAndArguments(t *testing.T) {
	const want = "pr view 32 --repo=yolo-it/app"
	for _, tc := range []struct {
		args    string
		matches bool
	}{
		{"pr view 32 --repo=yolo-it/app", true},
		{"pr view --repo=yolo-it/app 32", true},
		{"pr view 32", false},
		{"pr view --repo=yolo-up/lib 32", false},
		{"pr view --repo=yolo-it/app 33", false},
		{"pr comment --repo=yolo-it/app 32", false},
		{"pr view --repo=yolo-it/app 32 --web", false},
		{"pr view --repo=yolo-it/app --repo=yolo-it/app", false},
	} {
		t.Run(tc.args, func(t *testing.T) {
			if got := fakeGHDispatched("fake gh ran: "+tc.args, want); got != tc.matches {
				t.Fatalf("match=%v, want %v", got, tc.matches)
			}
		})
	}
}

// assertGitHubBrokerRead is everything the read test asserts about one launch, from dir, that
// ran githubBrokerReadScript against a host whose gh is writeFakeHostGH's, logging to argvLog.
//
// workspace narrows the host's audit log to that workspace's lines, for a launch whose state
// dir other tests of the run also write (macos-user's); "" reads every line, for a fixture whose
// state dir is its own. Either way the launch's scope file must be gone, and every scope file
// in the dir is counted, since a test run launches serially.
func assertGitHubBrokerRead(t *testing.T, r result, dir, argvLog, workspace string) {
	t.Helper()
	if r.rc != 0 {
		t.Fatalf("the launch failed: rc %d\n%s%s", r.rc, r.combined(), brokerDaemonLog(t))
	}
	out := r.stdout
	want := map[string]string{"RCA": "0", "RCB": "0", "RCC": "64", "RCD": "64", "RCE": "0", "RCF": "0", "RCG": "0",
		"RCH": "0", "RCI": "0"}
	for k, v := range want {
		if got := kvLine(out, k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if t.Failed() {
		t.Fatalf("exit codes:\n%s%s", r.combined(), brokerDaemonLog(t))
	}
	// A read ran the host gh with the canonical argv, the repository made explicit, in an
	// empty broker-owned directory, with GH_HOST pinned and no token in its environment.
	for _, s := range []string{
		"fake gh ran: pr view 32 --repo=yolo-it/app",
		"fake gh ran: pr list --repo=yolo-it/app --state=all",
		"GH_HOST=github.com GH_TOKEN=unset",
		"/broker/github/run/",
	} {
		if !strings.Contains(out, s) && !(strings.HasPrefix(s, "fake gh ran: ") && fakeGHDispatched(out, strings.TrimPrefix(s, "fake gh ran: "))) {
			t.Errorf("stdout lacks %q:\n%s", s, out)
		}
	}
	if strings.Contains(r.combined(), fakeGHToken) {
		t.Errorf("the host token crossed into the jail:\n%s", r.combined())
	}
	if !strings.Contains(out, "[redacted by yolo]") {
		t.Errorf("the token in E's output was not redacted:\n%s", out)
	}
	if !strings.Contains(out, "block/gh") {
		t.Errorf("`type gh` did not resolve to the intercept in the block dir:\n%s", out)
	}
	// G, H and I: the filter reached the host gh in the canonical argv; the broker's own
	// answer to `auth status` names the login and the scope and none of the host's facts;
	// the shim's first lines say what it is.
	for _, s := range []string{
		"fake gh ran: pr view --json=title --jq=.title 32 --repo=yolo-it/app",
		"Logged in to github.com account yolo-it-user through yolo's github-broker; the token stays on the host",
		"Repositories this jail can use: yolo-it/app",
		"# NOT A BLOCKER: this gh is pack github's forwarder (a yolo intercept).",
	} {
		if !strings.Contains(out, s) && !(strings.HasPrefix(s, "fake gh ran: ") && fakeGHDispatched(out, strings.TrimPrefix(s, "fake gh ran: "))) {
			t.Errorf("stdout lacks %q:\n%s", s, out)
		}
	}
	// H's own output: what the jail printed between G's exit code and H's.
	if g, h := strings.Index(out, "RCG="), strings.Index(out, "RCH="); g >= 0 && h > g {
		status := out[g:h]
		for _, host := range []string{"hosts.yml", "read:org", argvLog} {
			if strings.Contains(status, host) {
				t.Errorf("`gh auth status` in the jail carried the host's %q:\n%s", host, status)
			}
		}
	} else {
		t.Errorf("no RCG= and RCH= markers to find `gh auth status`'s output by:\n%s", out)
	}

	// The host gh saw the reads and the broker's own start-up reads, and nothing else.
	logged, _ := os.ReadFile(argvLog)
	for _, line := range strings.Split(strings.TrimSpace(string(logged)), "\n") {
		switch {
		case line == "--version", line == "auth token --hostname github.com",
			line == "auth status --hostname github.com --active --json hosts",
			fakeGHDispatched("fake gh ran: "+line, "pr view 32 --repo=yolo-it/app"), fakeGHDispatched("fake gh ran: "+line, "pr view --json=title --jq=.title 32 --repo=yolo-it/app"),
			strings.HasPrefix(line, "pr list"), strings.HasPrefix(line, "api repos/yolo-it/app/leak"):
		default:
			t.Errorf("the host gh was run with %q, which the broker must never run", line)
		}
	}

	// Every call is one audit line on the host, and `yolo audit` reads them.
	events, _, err := brokeraudit.Read(filepath.Join(paths.GlobalStorageUnder(os.Getenv("HOME")), "broker", "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var sets, seen []string
	for _, e := range events {
		seen = append(seen, e.Workspace)
		if workspace != "" && e.Workspace != workspace {
			continue
		}
		sets = append(sets, e.Set+"/"+e.Outcome)
	}
	for _, s := range []string{"read-only/ran", "refused/refused", "out-of-scope/refused"} {
		if !strings.Contains(strings.Join(sets, " "), s) {
			t.Errorf("no %s audit line for workspace %q; have %v (the log's workspaces: %v)",
				s, workspace, sets, seen)
		}
	}
	args := []string{"audit", "--json", "--set", "read-only"}
	if workspace != "" {
		args = append(args, "--workspace", workspace)
	}
	a := runCommand(t, dir, args, withHostSemantics())
	var n int
	for _, line := range strings.Split(strings.TrimSpace(a.stdout), "\n") {
		var e brokeraudit.Event
		if json.Unmarshal([]byte(line), &e) == nil && e.Set == "read-only" {
			n++
			if e.Jail == "" || e.Jail == "unknown" {
				t.Errorf("an audit line without the preamble's jail id: %s", line)
			}
		}
	}
	if n != 5 {
		t.Errorf("yolo %s listed %d calls, want 5:\n%s", strings.Join(args, " "), n, a.combined())
	}

	// The launch's scope file went with its daemon.
	scopeDir := filepath.Join(paths.GlobalStorageUnder(os.Getenv("HOME")), "broker", "github", "scope")
	if entries, _ := os.ReadDir(scopeDir); len(entries) != 0 {
		t.Errorf("a scope file outlived its launch: %v", entries)
	}
}

// TestGitHubBrokerRecordsTheScopeBesideAnotherWorkspacesJail is the regression for the flake
// in the test above, reproduced 2026-09-29: `yolo check --accept-config-changes` recorded the
// scope and exited 1, because its per-jail liveness section expected this workspace's
// github-broker endpoint from EVERY running jail, and another run's jail — whose workspace had
// not selected the loophole — had published none. The same shape reaches a user running
// `yolo check` in one workspace while another workspace's jail runs.
//
// The other jail is a fake one (withForeignJail), so the test needs no second container and
// does not depend on one being up. It asserts the whole verdict strictly: a [SKIP] for the
// other jail, naming its workspace, no [FAIL] about it, and exit 0 unless some REAL foreign
// jail's row accounts for it.
func TestGitHubBrokerRecordsTheScopeBesideAnotherWorkspacesJail(t *testing.T) {
	fx, foreign, otherWorkspace := newGitHubBrokerFixture(t).withForeignJail(t)

	r := runCommand(t, fx.dir, []string{"check", "--no-build", config.AcceptConfigChangesFlag},
		append(fx.opts, withHostSemantics())...)
	out := r.combined()
	if line := "github-broker repository scope recorded: yolo-it/app"; !strings.Contains(out, line) {
		t.Fatalf("the check did not record %q:\nrc %d\n%s", line, r.rc, out)
	}
	// The fake runtime reached the check: the Running Jails block lists the added jail.
	if !strings.Contains(out, foreign+" -> "+otherWorkspace) {
		t.Fatalf("the fake podman's jail %s is not in the check's jail list, so nothing below "+
			"measures the liveness section:\n%s", foreign, out)
	}
	skip := "[SKIP] loophole github-broker @ " + foreign +
		": not graded from this workspace (another workspace's jail: " + otherWorkspace + ")"
	if !strings.Contains(out, skip) {
		t.Errorf("no row %q:\n%s", skip, out)
	}
	for _, line := range strings.Split(r.stdout, "\n") {
		if strings.Contains(line, "[FAIL]") && strings.Contains(line, foreign) {
			t.Errorf("another workspace's jail was graded against this workspace's loopholes: %s", line)
		}
	}
	if r.rc != 0 {
		own, others := foreignJailFails(r.stdout, jailName(fx.dir))
		if r.rc != 1 || len(own) > 0 || len(others) == 0 {
			t.Fatalf("expected rc 0, got %d\n%s", r.rc, out)
		}
		t.Logf("`yolo check` exited 1 on %d [FAIL] row(s) about other jails on this machine:\n%s",
			len(others), strings.Join(others, "\n"))
	}
}

// §12 done criterion 9: a remote added since the approval is not in scope until a fresh
// launch's diff is approved. With no terminal the launch refuses, naming the scope block,
// the git config file and --accept-config-changes; approved, the new repository is readable.
func TestGitHubBrokerScopeChangeIsApprovedAtTheNextFreshLaunch(t *testing.T) {
	fx := newGitHubBrokerFixture(t)
	// The first approval, which the rest of the test is a change against. A check that
	// recorded nothing would leave both remotes reading as added, and the refusal below
	// would still name the new one, so the recording itself is asserted.
	fx.recordScope(t, "yolo-it/app")
	fx.addRemote(t, "upstream", "git@github.com:yolo-up/lib.git")

	r := runCommand(t, fx.dir, []string{"run", "--", "true"}, fx.opts...)
	if r.rc == 0 {
		t.Fatalf("a launch whose scope changed started with no approval:\n%s", r.combined())
	}
	for _, s := range []string{"repository scope", "yolo-up/lib", `remote "upstream"`, "added",
		filepath.Join(fx.dir, ".git", "config"), "--accept-config-changes"} {
		if !strings.Contains(r.combined(), s) {
			t.Errorf("the refusal does not name %q:\n%s", s, r.combined())
		}
	}
	// The approved remote is context, not news: the block marks it unchanged.
	origin := false
	for _, line := range strings.Split(r.combined(), "\n") {
		if strings.Contains(line, "yolo-it/app") && strings.Contains(line, `remote "origin"`) {
			origin = true
			if !strings.Contains(line, "unchanged") || strings.Contains(line, "added") {
				t.Errorf("the approved origin is not shown as unchanged: %q", line)
			}
		}
	}
	if !origin {
		t.Errorf("the refusal's scope block has no row for the approved origin:\n%s", r.combined())
	}

	r = runYolo(t, fx.dir, ghScript("gh pr view 1 -R yolo-up/lib"), fx.opts...)
	if r.rc != 0 || kvLine(r.stdout, "RCA") != "0" {
		t.Fatalf("an approved remote was not readable: rc %d\n%s%s", r.rc, r.combined(), brokerDaemonLog(t))
	}
}

// OQ-BB7 and BB-D32: an ATTACH reads no remotes, never refuses over the scope, and joins the
// broker the fresh launch started, whose scope stays what that launch approved. A remote
// added while the jail runs is out of scope until the next fresh launch shows it, and the
// launch's scope file goes with the launch, not with the attach.
func TestGitHubBrokerAnAttachKeepsTheRunningScope(t *testing.T) {
	fx := newGitHubBrokerFixture(t)
	fx.recordScope(t, "yolo-it/app")

	const release = "release-github-attach"
	first := startYoloBackground(t, "first", fx.dir,
		`echo FIRST-UP-$((40+2)); for _ in $(seq 1 600); do [ -f /workspace/`+release+` ] && break; sleep 0.5; done`,
		fx.env...)
	t.Cleanup(func() { _ = os.WriteFile(filepath.Join(fx.dir, release), []byte("go\n"), 0o644) })
	// The ANSWER, not the mention: the boot echoes the command before bash runs it, so the
	// sync point is the arithmetic only bash can do.
	deadline := time.Now().Add(jailTimeout())
	for !strings.Contains(first.combined(), "FIRST-UP-42") {
		select {
		case err := <-first.done:
			t.Fatalf("the first launch exited (%v) before its session ran:\n%s%s", err, first.combined(),
				brokerDaemonLog(t))
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("the first session never ran within %s:\n%s", jailTimeout(), first.combined())
		}
		time.Sleep(50 * time.Millisecond)
	}
	awaitLaunchLockReleased(t, fx.dir, first)
	if n := scopeFiles(t); n != 1 {
		t.Fatalf("the running jail's launch left %d scope files, want 1", n)
	}

	fx.addRemote(t, "upstream", "git@github.com:yolo-up/lib.git")
	// No --accept-config-changes: an attach is never asked about the scope.
	r := runCommand(t, fx.dir, []string{"run", "--", "bash", "-lc",
		ghScript("gh pr view 1 -R yolo-up/lib", "gh pr view 2")}, fx.opts...)
	if r.rc != 0 {
		t.Fatalf("the attach failed: rc %d\n%s%s", r.rc, r.combined(), brokerDaemonLog(t))
	}
	if !strings.Contains(r.combined(), "Attaching to existing jail") {
		t.Fatalf("this was not an attach:\n%s", r.combined())
	}
	if strings.Contains(r.combined(), "yolo-up/lib  remote") || strings.Contains(r.combined(), "repository scope changed") {
		t.Errorf("the attach read the remotes or asked about the scope:\n%s", r.combined())
	}
	if got := kvLine(r.stdout, "RCA"); got != "64" {
		t.Errorf("a remote added mid-session answered %q, want 64 until a fresh launch approves it:\n%s",
			got, r.combined())
	}
	if got := kvLine(r.stdout, "RCB"); got != "0" || !fakeGHDispatched(r.stdout, "pr view 2 --repo=yolo-it/app") {
		t.Errorf("the approved origin answered %q:\n%s", got, r.combined())
	}
	if n := scopeFiles(t); n != 1 {
		t.Errorf("the attach changed the scope files: %d, want 1", n)
	}

	if err := os.WriteFile(filepath.Join(fx.dir, release), []byte("go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc := first.wait(t, jailTimeout()); rc != 0 {
		t.Fatalf("the first launch exited %d:\n%s", rc, first.combined())
	}
	if n := scopeFiles(t); n != 0 {
		t.Errorf("a scope file outlived its launch: %d left", n)
	}
}

// writeWorkspaceEntry rewrites the fixture workspace's yolo-jail.jsonc with a legacy
// `brokered.github.repos` entry listing repos (docs/reference/workspace-widening.md, The workspace entry). The
// fixture stays in that legacy JSONC spelling on purpose: it covers the compatibility window in
// which the old list is still read, while the broker's advice names the `[repos.<name>]` table.
// The pack selection and the loophole's switch are the user config's
// and the per-workspace file's, which this leaves alone.
func (fx githubBrokerFixture) writeWorkspaceEntry(t *testing.T, repos ...string) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"brokered": map[string]any{"github": map[string]any{"repos": repos}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx.dir, config.WorkspaceConfigName), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// The workspace entry end to end (docs/reference/workspace-widening.md; boundary-broker.md §12
// done criterion 17): a `brokered.github.repos` entry in the workspace config is a scope change
// the next fresh launch asks about, naming the config file as its source. With no terminal and
// no flag the launch refuses; with --accept-config-changes it prints the scope block, records
// the union, and the launch line names each repository and its source. The listed repository
// then reads like a remote's; one outside the scope is refused, telling the agent to request a
// named `[repos.<name>]` table with `yolo request repos <alias> <host>/<path>` and have the user
// approve it on the host; and an account-wide command is refused saying no `[repos.<name>]`
// table can add it. The entry never appears as JSON
// lines at the gate. This workspace's entry adds nothing to another workspace's scope, since
// each launch reads its own config.
func TestGitHubBrokerAWideningEntryAdmitsARepositoryForOneWorkspace(t *testing.T) {
	fx := newGitHubBrokerFixture(t)
	fx.recordScope(t, "yolo-it/app")
	fx.writeWorkspaceEntry(t, "yolo-lib/lib")

	r := runCommand(t, fx.dir, []string{"run", "--", "true"}, fx.opts...)
	if r.rc == 0 {
		t.Fatalf("a launch whose workspace entry changed started with no approval:\n%s", r.combined())
	}
	for _, s := range []string{"repository scope", "+ yolo-lib/lib", config.WorkspaceConfigName, "added",
		"github-broker: 1 added, 0 removed, 0 now read from a different place", "(brokered.github.repos)", "--accept-config-changes"} {
		if !strings.Contains(r.combined(), s) {
			t.Errorf("the refusal does not name %q:\n%s", s, r.combined())
		}
	}
	if got := config.ApprovedScope(fx.dir, "github"); strings.Join(got, ",") != "yolo-it/app" {
		t.Fatalf("a refused launch recorded the entry: %v", got)
	}

	r = runYolo(t, fx.dir, ghScript(
		"gh pr view 3 -R yolo-lib/lib", // A: the approved entry
		"gh pr view 4 -R yolo-other/x", // B: outside, says where to add it
		"gh search code foo",           // C: account-wide, no `[repos.<name>]` table can add it
	), fx.opts...)
	if r.rc != 0 {
		t.Fatalf("the launch failed: rc %d\n%s%s", r.rc, r.combined(), brokerDaemonLog(t))
	}
	out := r.combined()
	for _, want := range []string{"--accept-config-changes records it as approved", "+ yolo-lib/lib",
		`github-broker: scope for this workspace: yolo-it/app (remote "origin"), yolo-lib/lib (yolo-jail.jsonc)`} {
		if !strings.Contains(out, want) {
			t.Errorf("the launch did not say %q:\n%s", want, out)
		}
	}
	// The gate's half of the output, before the launch line: the broker's own refusal below it
	// spells the key for the agent, which is not the gate showing JSON.
	if gate, _, _ := strings.Cut(out, "github-broker: scope for this workspace:"); strings.Contains(gate, `"brokered"`) {
		t.Errorf("the entry reached the gate as JSON lines:\n%s", gate)
	}
	if got := config.ApprovedScope(fx.dir, "github"); strings.Join(got, ",") != "yolo-it/app,yolo-lib/lib" {
		t.Errorf("the approval holds %v, want the remote and the entry", got)
	}
	if got := kvLine(r.stdout, "RCA"); got != "0" || !strings.Contains(r.stdout, "fake gh ran: pr view --repo=yolo-lib/lib 3") {
		t.Errorf("the approved entry's repository answered %q:\n%s%s", got, out, brokerDaemonLog(t))
	}
	flat := strings.Join(strings.Fields(out), " ")
	if got := kvLine(r.stdout, "RCB"); got != "64" ||
		!strings.Contains(flat, "run `yolo request repos <alias> github.com/") ||
		!strings.Contains(flat, "ask the user to run `yolo config apply` on the host, in this workspace, and approve the repository scope there") {
		t.Errorf("a repository outside the scope answered %q, want 64 saying where to add it:\n%s", got, out)
	}
	if got := kvLine(r.stdout, "RCC"); got != "64" || !strings.Contains(out, "no `[repos.<name>]` table can add") {
		t.Errorf("an account-wide search answered %q, want 64 saying no `[repos.<name>]` table can add it:\n%s", got, out)
	}
}

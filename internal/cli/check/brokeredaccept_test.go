package check

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

// brokeredCheckHome is a host whose pack module gb brokers source gbsrc, run by
// runCheckOverConfigWith with the check on the host; prep also gets the home.
func brokeredCheckHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_USER_LAYER", "")
	mod := filepath.Join(t.TempDir(), "gb")
	must(t, os.MkdirAll(mod, 0o755))
	must(t, os.WriteFile(filepath.Join(mod, "manifest.jsonc"), []byte(`{"name": "gb", "transport": "loopback-tls",
	  "lifecycle": "spawned",
	  "host_daemon": {"cmd": ["/bin/true", "{socket}", "{repository_scope}"], "publishes": "socket"},
	  "brokered": {"source": "gbsrc", "remote_host": "github.com"}}`), 0o644))
	recordPackModule(t, mod, true)
	writeUserReadGrant(t, home)
	return home
}

// writeUserReadGrant writes the user config's read grant for gbsrc under home: without one, a
// broker source holds nothing and stays out of the gate (docs/design/boundary-broker.md BB-D110).
func writeUserReadGrant(t *testing.T, home string) {
	t.Helper()
	cfg := filepath.Join(home, ".config", "yolo-jail", "config.jsonc")
	must(t, os.MkdirAll(filepath.Dir(cfg), 0o755))
	must(t, os.WriteFile(cfg, []byte(`{"brokered": {"gbsrc": {"grants": [{"kind": "read", "repo": "*"}]}}}`), 0o644))
}

func onTheHost(o *Options) { o.Getenv = func(string) string { return "" } }

// resolvedDir is dir with its links resolved, as the check prints a path it resolved itself: on
// macOS t.TempDir() is under /var/folders, a link to /private/var/folders.
func resolvedDir(t *testing.T, dir string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(dir)
	must(t, err)
	return r
}

// `yolo check --accept-config-changes` reads the workspace's entry through the gate's own helper,
// shows the scope block and its count line before it records (WW-D20), records the union of the
// remotes and the entry, and says so (docs/reference/workspace-widening.md, The config-change gate and sources record).
func TestCheckAcceptShowsAndRecordsTheWorkspaceEntry(t *testing.T) {
	brokeredCheckHome(t)
	var ws string
	out := runCheckOverConfigWith(t, `{"brokered": {"gbsrc": {"repos": ["org/lib"]}}}`, false, func(w string) {
		ws = w
		must(t, os.MkdirAll(filepath.Join(w, ".git"), 0o755))
		must(t, os.WriteFile(filepath.Join(w, ".git", "config"),
			[]byte("[remote \"origin\"]\n\turl = https://github.com/o/r\n"), 0o644))
	}, func(o *Options) {
		o.AcceptConfigChanges = true
		onTheHost(o)
	})
	block := strings.Index(out, "Repository scope changed since the last approval; recording it as approved:")
	recorded := strings.Index(out, "Approved gb repository scope recorded: o/r, org/lib")
	if block < 0 || recorded < 0 || block > recorded {
		t.Fatalf("the check did not show the block before recording the union:\n%s", out)
	}
	for _, want := range []string{"+ org/lib", "gb: 2 repositories added"} {
		if !strings.Contains(out, want) {
			t.Errorf("the check's block lacks %q:\n%s", want, out)
		}
	}
	if got := config.ApprovedScope(ws, "gbsrc"); strings.Join(got, ",") != "o/r,org/lib" {
		t.Errorf("the record holds %v", got)
	}
}

// WW-D21, WW-D22: host `yolo check` prints every project's move out of the retired form, which
// no launch prints, and warns of a source no selected pack brokers, with its next step.
func TestCheckListsEveryProjectsMoveAndWarnsOfAnUnbrokeredSource(t *testing.T) {
	home := brokeredCheckHome(t)
	other := filepath.Join(home, "code", "secret-client")
	var ws string
	out := runCheckOverConfigWith(t, `{"brokered": {"githb": {"repos": []}}}`, false, func(w string) {
		ws = w
		key, _ := json.Marshal(w)
		cfg := filepath.Join(home, ".config", "yolo-jail", "config.jsonc")
		must(t, os.MkdirAll(filepath.Dir(cfg), 0o755))
		must(t, os.WriteFile(cfg, []byte(`{"brokered": {"gbsrc": {"workspaces": {`+string(key)+
			`: {"repos": ["org/lib"]}, "~/code/secret-client": {"repos": ["acme/private-roadmap"]}}}}}`), 0o644))
	}, onTheHost)
	for _, want := range []string{"config.brokered.gbsrc.workspaces: RETIRED",
		"Each project's move out of the retired `brokered.<source>.workspaces` key",
		ws + `: put "brokered": {"gbsrc": {"repos": ["org/lib"]}} in ` + filepath.Join(resolvedDir(t, ws), "yolo-jail.local.jsonc"),
		`~/code/secret-client: put "brokered": {"gbsrc": {"repos": ["acme/private-roadmap"]}} in ` +
			filepath.Join(other, "yolo-jail.local.jsonc"),
		`config.brokered.githb: no selected pack provides the source "githb", so this entry does nothing here`,
		"Check the spelling"} {
		if !strings.Contains(out, want) {
			t.Errorf("yolo check does not say %q:\n%s", want, out)
		}
	}
}

// WW-P3: host `yolo check` prints what the agent chose as text, written in an include the agent
// named: the include's parse error, which names it, and the merged config's warning and error that
// echo a value and a key.
func TestCheckPrintsTheAgentsConfigTextAsText(t *testing.T) {
	const evil = "x\x1b[2K\x1b]0;owned\ay.jsonc"
	for name, c := range map[string]struct{ body, want string }{
		"a parse error": {`{"packages": `, `x\x1b[2K\x1b]0;owned\ay.jsonc`},
		// An include that is a directory: skipped as not found (RC-D67), and the notice names
		// the path in its fact and again in its step, which no label escape reaches.
		"a read error": {"", `ay.jsonc is a directory, and a config file is expected there; include_if_found is best effort, so it was skipped`},
		"a warning":    {`{"devices": ["/dev/x\u001b]0;owned\u0007z"]}`, `may be skipped: /dev/x\x1b]0;owned\az`},
		"an error":     {`{"x\u001b]0;owned\u0007k": 1}`, `x\x1b]0;owned\ak: unknown key`},
	} {
		brokeredCheckHome(t)
		out := runCheckOverConfigWith(t, `{"include_if_found": ["x\u001b[2K\u001b]0;owned\u0007y.jsonc"]}`, false,
			func(w string) {
				if c.body == "" {
					must(t, os.Mkdir(filepath.Join(w, evil), 0o755))
					return
				}
				must(t, os.WriteFile(filepath.Join(w, evil), []byte(c.body), 0o644))
			}, onTheHost)
		if strings.ContainsAny(out, "\x1b\a") || !strings.Contains(out, c.want) {
			t.Errorf("%s: the agent's text did not reach the check's output as text (want %q):\n%q", name, c.want, out)
		}
	}
}

// TestCheckAcceptPrintsTheLaunchesOwnAcceptedLines pins parity (c2): `yolo check
// --accept-config-changes` shows the same card and count lines a launch's accepted report shows
// for the same change, because both print through run.ScopeChangeCardLines and
// run.ScopeChangeCountLines. The change is the one TestCheckAcceptShowsAndRecordsTheWorkspaceEntry
// records: the workspace's o/r remote and org/lib entry, added to a gb broker that held none.
func TestCheckAcceptPrintsTheLaunchesOwnAcceptedLines(t *testing.T) {
	brokeredCheckHome(t)
	out := runCheckOverConfigWith(t, `{"brokered": {"gbsrc": {"repos": ["org/lib"]}}}`, false, func(w string) {
		must(t, os.MkdirAll(filepath.Join(w, ".git"), 0o755))
		must(t, os.WriteFile(filepath.Join(w, ".git", "config"),
			[]byte("[remote \"origin\"]\n\turl = https://github.com/o/r\n"), 0o644))
	}, func(o *Options) {
		o.AcceptConfigChanges = true
		onTheHost(o)
	})
	rep := config.ChangeReport{
		ScopeChanged: true,
		ScopeChanges: &config.ScopeChangeSet{Brokers: []config.BrokerScopeChange{{
			Label:        "gb",
			ResourceKind: "repositories",
			Added: []config.ResourceDelta{
				{Target: "o/r", Origins: []config.ScopeOrigin{config.OriginGitRemote{Name: "origin", GitConfig: ".git/config"}}},
				{Target: "org/lib", Origins: []config.ScopeOrigin{config.OriginWorkspaceFile{File: "yolo-jail.jsonc", Key: "[brokered.gbsrc]"}}},
			},
		}}},
	}
	// The provenance lines carry this host's absolute paths and the check's own grant, which the
	// synthetic report cannot reproduce, so parity is pinned on the target and count lines both
	// surfaces print from the same change.
	var want []string
	for _, line := range append(run.ScopeChangeCardLines(rep, true), run.ScopeChangeCountLines(rep)...) {
		if strings.HasPrefix(strings.TrimSpace(line), "+ ") || strings.Contains(line, "repositories added") {
			want = append(want, line)
		}
	}
	if len(want) < 3 {
		t.Fatalf("the launch's accepted report lacks its target and count lines: %q", want)
	}
	for _, line := range want {
		if !strings.Contains(out, line) {
			t.Errorf("the check's accepted output lacks the launch's line %q:\n%s", line, out)
		}
	}
}

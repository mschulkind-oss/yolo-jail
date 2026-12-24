package run

import (
	"bytes"
	"go/ast"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

type approvalReader func([]byte) (int, error)

func (f approvalReader) Read(p []byte) (int, error) { return f(p) }

func TestRunEarlyConfigApprovalPrecedesSlowLaunchPhases(t *testing.T) {
	for _, rt := range []string{"podman", "macos-user"} {
		t.Run(rt, func(t *testing.T) {
			home := packHome(t)
			writeUserPacks(t, home, `[]`)
			ws := changedConfigWorkspace(t)
			before, _ := os.ReadFile(config.ApprovalSnapshotPath(ws))
			var stdout, stderr bytes.Buffer
			o := dispatchOptions(t, ws, rt, &stdout, &stderr, nil)
			o.IsTTYStdin = func() bool { return true }
			o.IsTTYStderr = func() bool { return true }
			o.MacosUserRun = func(*jsonx.OrderedMap, string, []string, []string, string, string, macosuser.HomeOverlay, macosuser.HostContext, bool, *jsonx.OrderedMap, []packload.BlockedTool, macosuser.JailDaemons) int {
				t.Fatal("declined approval reached native launcher")
				return 1
			}
			base := o.Exec
			probes := 0
			o.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
				if len(argv) > 1 && argv[0] == "podman" && argv[1] == "ps" {
					probes++
					return ExecResult{Ran: true, RC: 0}
				}
				return base(argv, dir, env, timeout)
			}
			asked := false
			o.Stdin = approvalReader(func(p []byte) (int, error) {
				asked = true
				// No per-launch tree (or pin/build preparation) exists at the actual question.
				trees, _ := filepath.Glob(filepath.Join(paths.AgentsDir(), "*", "pack-trees", "*"))
				if len(trees) > 0 {
					t.Errorf("approval followed pack staging: %v", trees)
				}
				locks, _ := filepath.Glob(filepath.Join(paths.GlobalStorage(), "locks", "*.lock"))
				for _, path := range locks {
					if rt == "macos-user" && !strings.Contains(filepath.Base(path), "-seatbelt-yolo-account.") {
						continue
					}
					if _, held, _ := probeWorkspaceLockHolder(path); held {
						t.Error("approval holds the launch lock")
					}
				}
				return copy(p, "n\n"), io.EOF
			})
			if rc := Run(*o); rc != 1 || !asked {
				t.Fatalf("rc=%d asked=%v\n%s", rc, asked, stderr.String())
			}
			if rt == "podman" && probes == 0 {
				t.Error("approval ran before the fresh/attach runtime answer")
			}
			after, _ := os.ReadFile(config.ApprovalSnapshotPath(ws))
			if !bytes.Equal(before, after) {
				t.Fatal("decline recorded approval")
			}
		})
	}
	// Pin the shared production caller, not just the helper: both backend paths cross this
	// gate before refresh, staging, pins, channel, grants and daemons.
	fn := funcDecl(t, "run.go", "Run")
	pos := map[string]token.Pos{}
	ast.Inspect(fn, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if s, ok := c.Fun.(*ast.SelectorExpr); ok {
				if pos[s.Sel.Name] == token.NoPos {
					pos[s.Sel.Name] = c.Pos()
				}
			}
		}
		return true
	})
	gate := pos["beginEarlyConfigApproval"]
	if gate == token.NoPos {
		t.Fatal("Run lost the early gate")
	}
	for _, name := range []string{"refreshPacks", "stageRunPacks", "resolveRunPacks", "noteForkPins", "arriveMacosUser", "launchChannel", "resolveJailGrant", "jailDaemonsFor"} {
		if pos[name] == token.NoPos || pos[name] < gate {
			t.Errorf("Run must gate before %s", name)
		}
	}
}

func TestEarlyConfigApprovalRechecksWorkspaceAndLocalPackBeforeRecording(t *testing.T) {
	for _, change := range []string{"workspace", "local pack"} {
		t.Run(change, func(t *testing.T) {
			home := packHome(t)
			writeUserPacks(t, home, `[]`)
			ws := changedConfigWorkspace(t)
			var stdout, stderr bytes.Buffer
			o := dispatchOptions(t, ws, "macos-user", &stdout, &stderr, nil)
			o.AcceptConfigChanges = true
			macosUserReached(o)
			cfg, err := config.LoadConfig(ws, true, nil)
			if err != nil {
				t.Fatal(err)
			}
			o.earlyApproval = &earlyConfigApproval{signatures: map[string]string{}, local: map[string]string{}}
			if !o.checkConfigChanges(cfg, "macos-user") {
				t.Fatalf("initial gate: %s", stderr.String())
			}
			if change == "workspace" {
				if err := os.WriteFile(filepath.Join(ws, config.WorkspaceConfigName), []byte(`{"packages":["changed"]}`), 0o644); err != nil {
					t.Fatal(err)
				}
			} else {
				o.earlyApproval.local["edited-local"] = "changed"
			}
			if change == "workspace" && o.recordEarlyConfigApproval(cfg, "macos-user", o.jailName(), nil) {
				t.Fatal("changed workspace recorded")
			}
			if change == "local pack" {
				// Declaration mode is checked immediately after stage, before the later commit.
				restore := loopholes.SnapshotPackModules()
				defer restore()
				if o.recheckEarlyConfigApproval(cfg, "macos-user", nil) {
					t.Fatal("changed local pack accepted")
				}
			}
			if !strings.Contains(stderr.String(), "Run `yolo` again") {
				t.Fatalf("missing recovery: %s", stderr.String())
			}
		})
	}
}

func TestPackGateSignaturesIncludeSelectedCallBrokerProgramIdentity(t *testing.T) {
	p := writeRealLoopholePack(t, "fixture", "tasks", `{"name":"tasks","call_broker":{"source":"tasks","front":"cli","program":"tasks","classifier":["{program:classifier}"],"scope":{"roots":"declared"},"resource":[{"type":"project"}],"cell":[{"name":"tasks","tables":["working_set"],"default":{"working_set":false}}]}}`)
	if err := os.Remove(filepath.Join(p.Root, "pack.json")); err != nil {
		t.Fatal(err)
	}
	body := "name = 'fixture'\n[[program]]\nbin = 'classifier'\nvia = 'pack'\nfrom = 'tools/classifier'\nrun = 'classifier'\n[[loophole]]\nfrom = 'loopholes/tasks'\n"
	if err := os.WriteFile(filepath.Join(p.Root, "pack.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(p.Root, "tools", "classifier", "classifier")
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, problems := packload.LoadDir(p.Root, "fixture")
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	before, _, err := packGateSignatures([]*packload.Pack{p}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	after, _, err := packGateSignatures([]*packload.Pack{p}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if before["fixture"] == after["fixture"] {
		t.Fatal("a classifier executable changed without changing the gate signature")
	}
}

// A git pack with a `local` clone defers the pre-refresh approval read: the clone's launch decision
// (LocalCopyDecision) is recorded by refresh, so the early read cannot see the declarations staging
// runs. The gate is then asked once, after refresh, with the declarations that will run.
func TestLocalClonePackDefersTheEarlyApprovalRead(t *testing.T) {
	home := packHome(t)
	clone := filepath.Join(t.TempDir(), "clone")
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "packs = [{ git = \"https://github.com/example/tillr\", ref = \"main\", local = \"" + clone + "\" }]\n"
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, nil)
	_, _, ready, err := o.offlineApprovalPacks()
	if err != nil {
		t.Fatalf("a local clone pack failed the early read: %v", err)
	}
	if ready {
		t.Fatal("a local clone pack read its pre-refresh declarations; the approval must defer to after refresh")
	}
}

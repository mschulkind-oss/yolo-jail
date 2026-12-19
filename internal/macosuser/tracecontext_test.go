package macosuser

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jailtrace"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/supervisor"
)

const testTraceParent = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"

func TestTraceContextLivesInSessionAndDaemonEnvFilesNotOrdinaryEnv(t *testing.T) {
	t.Run("explicit trace context reaches session and daemon env files only", func(t *testing.T) {
		ws := t.TempDir()
		cfg := jsonx.NewOrderedMap()
		sandboxEnv := jsonx.NewOrderedMap()
		sandboxEnv.Set(jailtrace.Env, testTraceParent)
		daemons := openAIAdapterDaemons("/src/bin")

		plan := BuildRunPlanWithStages(ws, cfg, []string{"claude"}, []string{"claude"},
			"/staged/yolo", "/staged/packs", HomeOverlay{}, HostContext{}, sandboxEnv,
			mockDarwin(), nil, daemons, FloorStage{}, ProgramReadinessStage{},
			PlanSession{ID: "0123456789abcdef"})

		if got, ok := sandboxEnvFileValue(plan.EnvFileContent, jailtrace.Env); !ok || got != testTraceParent {
			t.Errorf("session env file %s = %q (%v), want %q", jailtrace.Env, got, ok, testTraceParent)
		}
		if got, ok := sandboxEnvFileValue(plan.DaemonEnvFileContent, jailtrace.Env); !ok || got != testTraceParent {
			t.Errorf("daemon env file %s = %q (%v), want %q", jailtrace.Env, got, ok, testTraceParent)
		}
		if containsArgPrefix(plan.BootstrapArgv, jailtrace.Env+"=") {
			t.Errorf("BootstrapArgv carries %s in process env: %v", jailtrace.Env, plan.BootstrapArgv)
		}
		if containsArgPrefix(plan.LaunchArgv, jailtrace.Env+"=") {
			t.Errorf("LaunchArgv carries %s on argv: %v", jailtrace.Env, plan.LaunchArgv)
		}
		if containsArgPrefix(plan.JailDaemonArgv, jailtrace.Env+"=") {
			t.Errorf("JailDaemonArgv carries %s on argv: %v", jailtrace.Env, plan.JailDaemonArgv)
		}
	})

	t.Run("ambient process env never leaks into session env file via fake Deps", func(t *testing.T) {
		var rec []string
		deps := mockDeps(&rec)
		deps.Getenv = func(k string) string {
			if k == jailtrace.Env {
				return testTraceParent
			}
			return ""
		}
		env := MacosSandboxEnv(deps, jsonx.NewOrderedMap())
		if _, ok := env.Get(jailtrace.Env); ok {
			t.Errorf("MacosSandboxEnv forwarded ambient %s into sandbox env", jailtrace.Env)
		}

		ws, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		deps.Out = &out
		written := map[string]string{}
		deps.WriteHostFile = func(path, content string, _ os.FileMode) bool {
			written[path] = content
			return true
		}
		deps.RunWithProxy = func([]string) int { return 0 }
		deps.RemoveFile = func(string) bool { return true }
		supervisorStarted := false
		deps.StartBackground = func(argv []string) (Background, error) {
			supervisorStarted = true
			return Background{Stop: func() {}}, nil
		}
		deps.ReadFile = func(path string) (string, bool) {
			if path == entrypoint.BootPerfPath(ws) {
				return "0.100\thydrate_session_env\n0.250\tdarwin_home_layout\n", true
			}
			if strings.HasSuffix(path, "supervisor.log") && supervisorStarted {
				return supervisor.StartedLinePrefix + "openai-auth-broker (pid 4242)\n", true
			}
			return "", false
		}
		var events []perf.Event
		deps.Perf = perf.New(time.Now, func(e perf.Event) { events = append(events, e) })

		opts := Options{
			Workspace:   ws,
			Config:      jsonx.NewOrderedMap(),
			Agents:      []string{"claude"},
			AgentArgv:   []string{"claude"},
			RepoRoot:    "/opt/yolo-jail",
			JailDaemons: openAIAdapterDaemons("/src/bin"),
		}
		if rc := RunMacosUser(deps, opts); rc != 0 {
			t.Fatalf("RunMacosUser = %d:\n%s", rc, out.String())
		}
		for path, content := range written {
			if strings.HasSuffix(path, ".env") && SandboxEnvFileKeysInclude(content, jailtrace.Env) {
				t.Errorf("ambient %s leaked into %s:\n%s", jailtrace.Env, path, content)
			}
		}
		// boot-perf.log continues to be recorded alongside.
		sawBootStep := false
		for _, ev := range events {
			if ev.Name == "macos_user.bootstrap.darwin_home_layout" {
				sawBootStep = true
			}
		}
		if !sawBootStep {
			t.Errorf("boot-perf.log step macos_user.bootstrap.darwin_home_layout not recorded: %+v", events)
		}
	})

	t.Run("RunMacosUser writes explicit TraceContext into session and daemon env files", func(t *testing.T) {
		var rec []string
		deps := mockDeps(&rec)
		ws, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		deps.Out = &out
		deps.RunWithProxy = func([]string) int { return 0 }
		supervisorStarted := false
		deps.ReadFile = func(path string) (string, bool) {
			if strings.HasSuffix(path, "supervisor.log") && supervisorStarted {
				return supervisor.StartedLinePrefix + "openai-auth-broker (pid 4242)\n", true
			}
			return "", false
		}
		deps.StartBackground = func(argv []string) (Background, error) {
			supervisorStarted = true
			return Background{Stop: func() {}}, nil
		}
		written := map[string]string{}
		deps.WriteHostFile = func(path, content string, _ os.FileMode) bool {
			written[path] = content
			return true
		}
		opts := Options{
			Workspace:    ws,
			Config:       jsonx.NewOrderedMap(),
			Agents:       []string{"claude"},
			AgentArgv:    []string{"claude"},
			RepoRoot:     "/opt/yolo-jail",
			JailDaemons:  openAIAdapterDaemons("/src/bin"),
			TraceContext: testTraceParent,
		}
		if rc := RunMacosUser(deps, opts); rc != 0 {
			t.Fatalf("RunMacosUser = %d:\n%s", rc, out.String())
		}
		envFiles := 0
		for path, content := range written {
			if filepath.Ext(path) == ".env" {
				envFiles++
				if got, ok := sandboxEnvFileValue(content, jailtrace.Env); !ok || got != testTraceParent {
					t.Errorf("env file %s missing %s=%q (got %q, %v)", path, jailtrace.Env, testTraceParent, got, ok)
				}
			}
		}
		if envFiles != 2 {
			t.Errorf("expected 2 env files (session + daemon), got %d", envFiles)
		}
	})
}

func containsArgPrefix(argv []string, prefix string) bool {
	for _, a := range argv {
		if strings.HasPrefix(a, prefix) {
			return true
		}
	}
	return false
}

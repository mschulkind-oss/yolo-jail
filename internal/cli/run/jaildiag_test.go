package run

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// TestJailDiagEnvFollowsExplicitVerboseOnly pins DB-D1 and DB-D3 on the container argv:
// typed --verbose/-v (o.Verbose == true) translates to -e YOLO_JAIL_DIAG=1; inherited
// YOLO_VERBOSE=1 and --timing alone do not, and YOLO_VERBOSE itself never crosses (P5).
func TestJailDiagEnvFollowsExplicitVerboseOnly(t *testing.T) {
	wantPair := paths.JailDiagEnv + "=1"

	cases := []struct {
		name     string
		tweak    func(*Options)
		wantDiag bool
	}{
		{
			name:     "default",
			tweak:    func(*Options) {},
			wantDiag: false,
		},
		{
			name:     "typed --verbose",
			tweak:    func(o *Options) { o.Verbose = true },
			wantDiag: true,
		},
		{
			name:     "typed --timing only",
			tweak:    func(o *Options) { o.Timing = true },
			wantDiag: false,
		},
		{
			name: "inherited YOLO_VERBOSE=1",
			tweak: func(o *Options) {
				o.Getenv = func(k string) string {
					if k == paths.VerboseEnv {
						return "1"
					}
					return ""
				}
			},
			wantDiag: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			argv := assembleTimed(t, tc.tweak)
			hasDiag := slices.Contains(argv, wantPair)
			if hasDiag != tc.wantDiag {
				t.Errorf("argv contains %s = %v, want %v (argv=%v)", wantPair, hasDiag, tc.wantDiag, argv)
			}
			for _, arg := range argv {
				if strings.HasPrefix(arg, paths.VerboseEnv+"=") {
					t.Errorf("P5 violation: host %s crossed container boundary in %q", paths.VerboseEnv, arg)
				}
			}
		})
	}
}

// TestMacosUserJailDiagEnvFollowsExplicitVerboseOnly pins DB-D3 on the macos-user arm:
// typed --verbose sets YOLO_JAIL_DIAG=1 in launchEnv (which BuildRunPlan renders into the
// scrubbed sandbox env file), while inherited YOLO_VERBOSE=1 does not.
func TestMacosUserJailDiagEnvFollowsExplicitVerboseOnly(t *testing.T) {
	for _, tc := range []struct {
		name     string
		verbose  bool
		envVal   string
		wantDiag bool
	}{
		{name: "typed --verbose", verbose: true, wantDiag: true},
		{name: "inherited YOLO_VERBOSE=1", verbose: false, envVal: "1", wantDiag: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := packHome(t)
			writeUserConfigTOML(t, home, "packs = [\"claude\"]\n")
			ws := t.TempDir()
			t.Setenv(paths.VerboseEnv, tc.envVal)

			var stdout, stderr bytes.Buffer
			var gotEnv *jsonx.OrderedMap
			o := dispatchOptions(t, ws, "macos-user", &stdout, &stderr, nil)
			o.Verbose = tc.verbose
			o.MacosUserRun = func(cfg *jsonx.OrderedMap, workspace string, agents, agentArgv []string,
				repoRoot, packRoot string, overlay macosuser.HomeOverlay, hostCtx macosuser.HostContext,
				dryRun bool, launchEnv *jsonx.OrderedMap, blocked []packload.BlockedTool, jd macosuser.JailDaemons) int {
				gotEnv = launchEnv
				return 0
			}
			if rc := Run(*o); rc != 0 {
				t.Fatalf("Run returned %d\nstdout:\n%s\nstderr:\n%s", rc, stdout.String(), stderr.String())
			}
			val, ok := gotEnv.Get(paths.JailDiagEnv)
			gotDiag := ok && val == "1"
			if gotDiag != tc.wantDiag {
				t.Errorf("macos-user launchEnv[%s] = (%v, %v), want present=%v", paths.JailDiagEnv, val, ok, tc.wantDiag)
			}
			if _, leaked := gotEnv.Get(paths.VerboseEnv); leaked {
				t.Errorf("P5 violation: host %s leaked into macos-user launchEnv", paths.VerboseEnv)
			}
			// Verify BuildRunPlan renders YOLO_JAIL_DIAG=1 into the scrubbed sandbox env file.
			plan := macosuser.BuildRunPlan(ws, jsonx.NewOrderedMap(), nil, []string{"true"},
				"/usr/local/bin/yolo", "", macosuser.HomeOverlay{}, macosuser.HostContext{}, gotEnv, nil, nil)
			if got := macosuser.SandboxEnvFileSets(plan.EnvFileContent, paths.JailDiagEnv, "1"); got != tc.wantDiag {
				t.Errorf("SandboxEnvFileSets(%s=1) = %v, want %v", paths.JailDiagEnv, got, tc.wantDiag)
			}
		})
	}
}

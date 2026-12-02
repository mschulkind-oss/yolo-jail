package macosuser

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func buildTestAccountPlan(t *testing.T, unconfined bool) RunPlan {
	t.Helper()
	ws := "/Users/Shared/yolo-test-ws"
	selfExe := filepath.Join(t.TempDir(), "yolo")
	if err := os.WriteFile(selfExe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := jsonx.NewOrderedMap()
	cfg.Set("agents", []any{"claude"})
	cfg.Set("cache_relocations", map[string]any{"pip": "/Users/Shared/yolo-pip-cache"})

	sandboxEnv := jsonx.NewOrderedMap()
	sandboxEnv.Set("YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT", "/Users/Shared/yolo-services/wire.endpoint")

	daemonEnv := jsonx.NewOrderedMap()
	daemonEnv.Set("YOLO_JAIL_DAEMONS", `[{"name":"wire-bridge","cmd":["yolo-jaild","wire-bridge"]}]`)
	daemonEnv.Set("YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT", "/Users/Shared/yolo-services/wire.endpoint")

	daemons := JailDaemons{
		GuestBinSource: "/Users/Shared/yolo-guest-bins",
		Env:            daemonEnv,
	}
	floors := FloorStage{Unmet: []string{">=20"}}
	session := PlanSession{
		ID:                "0123456789abcdef",
		Setup:             "host-yolo-account",
		Mode:              ModeAccount,
		Unconfined:        unconfined,
		DarwinUserTempDir: "/var/folders/xx/yy/T",
	}
	return BuildRunPlanWithStages(
		ws, cfg, []string{"claude"}, []string{"claude", "--version"},
		selfExe, "", HomeOverlay{}, HostContext{Relocations: []CacheRelocation{{Subdir: "pip", Target: "/Users/Shared/yolo-pip-cache"}}},
		sandboxEnv, nil, []packload.BlockedTool{}, daemons, floors, ProgramReadinessStage{}, session,
	)
}

func stripSandboxExecPrefix(argv []string, profilePath string) []string {
	var out []string
	for i := 0; i < len(argv); i++ {
		if argv[i] == "/usr/bin/sandbox-exec" && i+2 < len(argv) && argv[i+1] == "-f" && argv[i+2] == profilePath {
			i += 2
			if i+1 < len(argv) && (argv[i+1] == "--") {
				i++
			} else if i+2 < len(argv) && argv[i+1] == "-D" {
				i += 2
			}
			continue
		}
		out = append(out, argv[i])
	}
	return out
}

func TestUnconfinedAccountPlanOmitsSandboxExecAndPassesInvariants(t *testing.T) {
	unconfined := buildTestAccountPlan(t, true)
	confined := buildTestAccountPlan(t, false)

	if !unconfined.Unconfined {
		t.Fatal("expected Unconfined=true")
	}
	if unconfined.ProfilePath != "" {
		t.Fatalf("ProfilePath = %q, want empty", unconfined.ProfilePath)
	}
	if unconfined.Seatbelt != "" {
		t.Fatalf("Seatbelt = %q, want empty", unconfined.Seatbelt)
	}
	if len(unconfined.ProfileRemoveCommands) != 0 {
		t.Fatalf("ProfileRemoveCommands = %v, want empty", unconfined.ProfileRemoveCommands)
	}

	if problems := PlanInvariants(unconfined); len(problems) > 0 {
		t.Fatalf("PlanInvariants(unconfined) failed:\n%s", strings.Join(problems, "\n"))
	}

	argvs := []struct {
		name string
		got  []string
		want []string
	}{
		{"LaunchArgv", unconfined.LaunchArgv, confined.LaunchArgv},
		{"BootstrapArgv", unconfined.BootstrapArgv, confined.BootstrapArgv},
		{"ProvisionArgv", unconfined.ProvisionArgv, confined.ProvisionArgv},
		{"JailDaemonArgv", unconfined.JailDaemonArgv, confined.JailDaemonArgv},
		{"ProbeArgv", unconfined.ProbeArgv, confined.ProbeArgv},
	}
	for _, a := range argvs {
		if len(a.got) == 0 {
			t.Fatalf("%s is empty", a.name)
		}
		if containsArg(a.got, "/usr/bin/sandbox-exec") {
			t.Errorf("%s contains /usr/bin/sandbox-exec: %v", a.name, a.got)
		}
		if !containsArg(a.got, "--user="+SandboxUser) {
			t.Errorf("%s lost sudo crossing (--user=%s): %v", a.name, SandboxUser, a.got)
		}
		stripped := stripSandboxExecPrefix(a.want, confined.ProfilePath)
		// LaunchArgv/ProvisionArgv/BootstrapArgv may embed Setup/Profile differences only via sandbox-exec prefix;
		// verify they match modulo the sandbox-exec prefix.
		if !slices.Equal(a.got, stripped) {
			t.Errorf("%s mismatch modulo sandbox-exec:\ngot:  %v\nwant: %v", a.name, a.got, stripped)
		}
	}

	if len(unconfined.CacheRelocationProbes) == 0 {
		t.Fatal("expected CacheRelocationProbes to be populated")
	}
	for i, p := range unconfined.CacheRelocationProbes {
		if containsArg(p.Argv, "/usr/bin/sandbox-exec") {
			t.Errorf("CacheRelocationProbes[%d] contains /usr/bin/sandbox-exec: %v", i, p.Argv)
		}
		stripped := stripSandboxExecPrefix(confined.CacheRelocationProbes[i].Argv, confined.ProfilePath)
		if !slices.Equal(p.Argv, stripped) {
			t.Errorf("CacheRelocationProbes[%d] mismatch modulo sandbox-exec:\ngot:  %v\nwant: %v", i, p.Argv, stripped)
		}
	}

	if got := seatbeltDisclosure(unconfined, false); !strings.Contains(got, "host-yolo-account runs the agent as the yolo account with no Seatbelt") {
		t.Errorf("seatbeltDisclosure = %q", got)
	}
}

func TestUnconfinedPlanInvariantsRejectBadShapes(t *testing.T) {
	base := buildTestAccountPlan(t, true)

	badMode := base
	badMode.RunAs.Mode = ModeSelf
	if probs := PlanInvariants(badMode); !hasProblem(probs, "account mode") {
		t.Errorf("expected account mode problem, got %v", probs)
	}

	badProfile := base
	badProfile.ProfilePath = "/tmp/x.sb"
	if probs := PlanInvariants(badProfile); !hasProblem(probs, "empty ProfilePath") {
		t.Errorf("expected empty ProfilePath problem, got %v", probs)
	}

	badSeatbelt := base
	badSeatbelt.Seatbelt = "(version 1)\n(deny default)\n"
	if probs := PlanInvariants(badSeatbelt); !hasProblem(probs, "empty Seatbelt") {
		t.Errorf("expected empty Seatbelt problem, got %v", probs)
	}

	badArgv := base
	badArgv.LaunchArgv = append([]string(nil), base.LaunchArgv...)
	badArgv.LaunchArgv = append(badArgv.LaunchArgv, "/usr/bin/sandbox-exec")
	if probs := PlanInvariants(badArgv); !hasProblem(probs, "must not invoke /usr/bin/sandbox-exec") {
		t.Errorf("expected sandbox-exec prohibition problem, got %v", probs)
	}
}

func TestUnmetLaunchPreconditionForUnconfinedSkipsSeatbelt(t *testing.T) {
	p := LaunchProbes{
		IsMacOS:           func() bool { return true },
		Geteuid:           func() int { return 1000 },
		Which:             func(name string) bool { return name != "sandbox-exec" },
		SandboxUserExists: func() bool { return true },
		PathIsDir:         func(string) bool { return true },
		RunBash:           func(string) int { return 0 },
		StagingRoot: func(string) StagingRootFacts {
			return StagingRootFacts{Exists: true, IsDir: true, UID: 1000, Mode: 0o755}
		},
		RunAsGrant: func() bool { return true },
	}
	if c, unmet := unmetLaunchPreconditionFor(p, "/Users/Shared/ws", false); !unmet || c.ID != PreconditionSeatbelt {
		t.Fatalf("confined: got (%v, %v), want PreconditionSeatbelt", c.ID, unmet)
	}
	if c, unmet := unmetLaunchPreconditionFor(p, "/Users/Shared/ws", true); unmet {
		t.Fatalf("unconfined: got unexpected unmet precondition %v", c.ID)
	}
}

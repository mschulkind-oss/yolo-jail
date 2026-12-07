package run

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

func TestTrialEnvPassDeliveredToContainerAndNotNested(t *testing.T) {
	_, ws := setupRunImportedEnv(t)
	t.Setenv("TRIAL_API_KEY", "super-secret-value")

	o := hostRunOptions(ws, &bytes.Buffer{})
	o.Setup = setup.Setup{Name: "podman-self", Confinement: setup.ConfinementPodman}
	o.TrialLayer = &config.TrialLayer{
		Workspace: ws,
		Tool:      "safehouse",
		TOML:      []byte("workspace = \"" + ws + "\"\npacks = [\"claude\"]\n"),
	}
	o.TrialEnvPass = map[string]string{
		"TRIAL_API_KEY": "super-secret-value",
	}

	in := assembleInput{
		cfg:         &jsonx.OrderedMap{},
		yoloVersion: "test",
	}
	envArgs := o.commonEnvBlock(&in, "bridge")

	hasTrialMarker := false
	hasTrialGrant := false
	for i := 0; i < len(envArgs)-1; i++ {
		if envArgs[i] == "-e" {
			if envArgs[i+1] == "YOLO_TRIAL_JAIL=safehouse" {
				hasTrialMarker = true
			}
			if envArgs[i+1] == "TRIAL_API_KEY=super-secret-value" {
				hasTrialGrant = true
			}
		}
	}
	if !hasTrialMarker {
		t.Errorf("expected -e YOLO_TRIAL_JAIL=safehouse in container env, got %v", envArgs)
	}
	if !hasTrialGrant {
		t.Errorf("expected -e TRIAL_API_KEY=super-secret-value in container env, got %v", envArgs)
	}

	// Nested launch (no TrialLayer, no TrialEnvPass) must not inherit TRIAL_API_KEY
	// even when it is present in the outer environment.
	oNested := hostRunOptions(ws, &bytes.Buffer{})
	oNested.Setup = setup.Setup{Name: "podman-self", Confinement: setup.ConfinementPodman}
	nestedEnvArgs := oNested.commonEnvBlock(&in, "bridge")
	for i := 0; i < len(nestedEnvArgs)-1; i++ {
		if nestedEnvArgs[i] == "-e" && (strings.HasPrefix(nestedEnvArgs[i+1], "TRIAL_API_KEY=") || strings.HasPrefix(nestedEnvArgs[i+1], "YOLO_TRIAL_JAIL=")) {
			t.Errorf("nested launch inherited trial env arg %q", nestedEnvArgs[i+1])
		}
	}
}

func TestPlainLaunchAttachToTrialJailSaysSoOnFirstLine(t *testing.T) {
	for _, tool := range []string{"safehouse", "sandvault"} {
		t.Run(tool, func(t *testing.T) {
			envLines := currentJailEnv + "YOLO_TRIAL_JAIL=" + tool + "\n"
			o, cfg, channel, stderr := attachFixture(t, envLines, nil, emptyEnv(), nil)
			_ = recordExecArgv(t)
			rc, restarted := o.attachExisting("yolo-ws-abcd1234", "podman", "bash", cfg,
				stagedPacks{}, channel, false, nil)
			if rc != 0 || restarted {
				t.Fatalf("attachExisting returned rc=%d restarted=%v\n%s", rc, restarted, stderr.String())
			}
			lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
			if len(lines) == 0 {
				t.Fatal("attachExisting produced no stderr output")
			}
			first := lines[0]
			if !strings.Contains(first, tool) || !strings.Contains(first, "trial") {
				t.Errorf("first line of attach output does not announce %s trial jail:\nfirst: %q\nall:\n%s",
					tool, first, stderr.String())
			}
			if !strings.Contains(first, "yolo import "+tool) || !strings.Contains(first, "yolo stop") {
				t.Errorf("first line should name `yolo import %s` and `yolo stop`, got:\n%q", tool, first)
			}
		})
	}
}

func TestTrialRefusesRunningJailInRunContainer(t *testing.T) {
	_, ws := setupRunImportedEnv(t)
	var stderr bytes.Buffer
	o := hostRunOptions(ws, &stderr)
	o.Setup = setup.Setup{Name: "podman-self", Confinement: setup.ConfinementPodman}
	o.TrialLayer = &config.TrialLayer{
		Workspace: ws,
		Tool:      "safehouse",
		TOML:      []byte("workspace = \"" + ws + "\"\npacks = [\"claude\"]\n"),
	}
	o.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
		// probeRunningContainer runs `podman ps -q --filter name=^<cname>$`
		if len(argv) >= 2 && argv[0] == "podman" && argv[1] == "ps" {
			return ExecResult{Stdout: "cid-running-123\n", RC: 0, Ran: true}
		}
		return ExecResult{RC: 0, Ran: true}
	}
	// Ensure .yolo/locks dir exists for holdLaunchLock
	if err := os.MkdirAll(filepath.Join(ws, ".yolo", "locks"), 0o755); err != nil {
		t.Fatal(err)
	}

	rc := o.runContainer(&jsonx.OrderedMap{}, "podman", "", "yolo-ws-trial-test", stagedPacks{}, []string{"claude"}, nil, nil)
	if rc == 0 {
		t.Fatalf("expected runContainer to refuse trial when jail is already running")
	}
	if !strings.Contains(stderr.String(), "yolo stop") {
		t.Errorf("expected refusal to name `yolo stop`, got:\n%s", stderr.String())
	}
}
